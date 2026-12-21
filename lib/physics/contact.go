package physics

import (
	"math"

	"github.com/ahmedtd/gogames/lib/vmath/quat"
	"github.com/ahmedtd/gogames/lib/vmath/vec3"
)

// contact is one contact point between bodies a and b for one substep.
// The normal points from b to a: a is pushed along it.
type contact struct {
	a, b *Body
	// la and lb are the touching surface points in each body's frame.
	la, lb vec3.T
	normal vec3.T
	// lambda is the normal multiplier from the position pass; vnPre the
	// normal velocity before it.
	lambda, vnPre float64
	// rolling is the largest rolling-resistance torque per unit normal
	// force (see Body.RollingResistance).
	rolling float64
}

// findContacts collides every body pair and every body with the planes.
func (w *World) findContacts() {
	w.contacts = w.contacts[:0]
	shapes := make([]Capsule, len(w.bodies))
	lo := make([]vec3.T, len(w.bodies))
	hi := make([]vec3.T, len(w.bodies))
	for i, b := range w.bodies {
		if b.Capsule != nil {
			shapes[i] = b.Capsule.transform(b.Pos, b.Rot)
			lo[i], hi[i] = shapes[i].bounds()
		}
	}
	margin := w.ContactMargin
	for i, a := range w.bodies {
		if a.Capsule == nil {
			continue
		}
		for j := i + 1; j < len(w.bodies); j++ {
			b := w.bodies[j]
			if b.Capsule == nil || (a.Static() && b.Static()) || w.noCollide[[2]int{i, j}] > 0 {
				continue
			}
			if !overlaps(lo[i], hi[i], lo[j], hi[j], margin) {
				continue
			}
			// The manifold normal runs from a to b; contacts push a along
			// -normal.
			m := collideCapsules(shapes[i], shapes[j], margin)
			w.addContacts(a, b, m)
		}
		if a.Static() {
			continue
		}
		for _, p := range w.Planes {
			w.addContacts(a, w.fixed, collidePlane(shapes[i], p, margin))
		}
	}
}

func overlaps(alo, ahi, blo, bhi vec3.T, margin float64) bool {
	for k := range 3 {
		if alo[k] > bhi[k]+margin || blo[k] > ahi[k]+margin {
			return false
		}
	}
	return true
}

// addContacts records manifold m (normal from a to b) as contacts.
func (w *World) addContacts(a, b *Body, m manifold) {
	n := vec3.Neg(m.normal)
	for _, pt := range m.points[:m.count] {
		// The surfaces are sep apart along the A-to-B normal, around the
		// midpoint.
		half := pt.separation / 2
		sa := vec3.MulAdd(pt.point, half, n)
		sb := vec3.MulAdd(pt.point, -half, n)
		va, vb := a.PointVelocity(sa), b.PointVelocity(sb)
		w.contacts = append(w.contacts, contact{
			a: a, b: b,
			la: a.LocalPoint(sa), lb: b.LocalPoint(sb),
			normal:  n,
			vnPre:   vec3.IProd(n, vec3.SubVV(va, vb)),
			rolling: max(rollingOf(a), rollingOf(b)),
		})
	}
}

func rollingOf(b *Body) float64 {
	if b.Capsule == nil {
		return 0
	}
	return b.RollingResistance * b.Capsule.Radius
}

func (w *World) solveContact(c *contact, h float64) {
	a, b := c.a, c.b
	pa, pb := a.WorldPoint(c.la), b.WorldPoint(c.lb)
	depth := vec3.IProd(vec3.SubVV(pb, pa), c.normal)
	if depth <= 0 {
		return
	}
	c.lambda += applyPositional(a, b, vec3.MulVS(c.normal, depth), vec3.SubVV(pa, a.Pos), vec3.SubVV(pb, b.Pos), 0, h)

	// Static friction: undo the tangential slip of the contact points
	// this substep, while the force needed stays inside the friction cone.
	pa, pb = a.WorldPoint(c.la), b.WorldPoint(c.lb)
	prevA := vec3.AddVV(a.prevPos, quat.Rotate(a.prevRot, c.la))
	prevB := vec3.AddVV(b.prevPos, quat.Rotate(b.prevRot, c.lb))
	slip := vec3.SubVV(vec3.SubVV(pa, prevA), vec3.SubVV(pb, prevB))
	slip = vec3.MulAdd(slip, -vec3.IProd(slip, c.normal), c.normal)
	d := slip.Norm()
	if d < 1e-12 {
		return
	}
	t := vec3.DivVS(slip, d)
	ra, rb := vec3.SubVV(pa, a.Pos), vec3.SubVV(pb, b.Pos)
	wsum := a.invMassAt(t, ra) + b.invMassAt(t, rb)
	if wsum > 0 && d/wsum < w.Friction*c.lambda {
		applyPositional(a, b, vec3.Neg(slip), ra, rb, 0, h)
	}
}

// contactVelocity applies dynamic friction and restitution to a contact
// that pushed this substep.
func (w *World) contactVelocity(c *contact, h float64) {
	if c.lambda <= 0 {
		return
	}
	a, b := c.a, c.b
	pa, pb := a.WorldPoint(c.la), b.WorldPoint(c.lb)
	ra, rb := vec3.SubVV(pa, a.Pos), vec3.SubVV(pb, b.Pos)
	impulse := func(n vec3.T, dv float64) {
		if wsum := a.invMassAt(n, ra) + b.invMassAt(n, rb); wsum > 0 {
			imp := vec3.MulVS(n, dv/wsum)
			a.ApplyImpulse(imp, pa)
			b.ApplyImpulse(vec3.Neg(imp), pb)
		}
	}

	// Dynamic friction: an impulse against the sliding, at most mu times
	// the normal impulse lambda / h.
	v := vec3.SubVV(a.PointVelocity(pa), b.PointVelocity(pb))
	vt := vec3.MulAdd(v, -vec3.IProd(c.normal, v), c.normal)
	if l := vt.Norm(); l > 1e-12 {
		t := vec3.DivVS(vt, l)
		wsum := a.invMassAt(t, ra) + b.invMassAt(t, rb)
		if wsum > 0 {
			impulse(t, -min(l, w.Friction*c.lambda/h*wsum))
		}
	}

	// Restitution, except for slow contacts, which would jitter.
	v = vec3.SubVV(a.PointVelocity(pa), b.PointVelocity(pb))
	vn := vec3.IProd(c.normal, v)
	e := w.Restitution
	if math.Abs(c.vnPre) < 2*w.Gravity.Norm()*h {
		e = 0
	}
	impulse(c.normal, -vn+max(-e*c.vnPre, 0))

	// Rolling resistance: an angular impulse against the bodies' relative
	// turning, at most the normal impulse times c.rolling.
	if c.rolling > 0 {
		dw := vec3.SubVV(a.AngVel, b.AngVel)
		if l := dw.Norm(); l > 1e-12 {
			n := vec3.DivVS(dw, l)
			if wsum := vec3.IProd(n, vec3.AddVV(a.invInertiaMul(n), b.invInertiaMul(n))); wsum > 0 {
				removeRelativeSpin(a, b, n, min(l, c.rolling*c.lambda/h*wsum))
			}
		}
	}
}
