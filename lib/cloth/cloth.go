// Package cloth simulates coarse cloth for garments that hang free of the
// body, such as skirts: particles joined by distance constraints, solved by
// extended position-based dynamics (XPBD) in small substeps, colliding with
// capsules and planes, and held to a skinned target shape as far as the
// caller allows.
//
// Small substeps with one constraint pass each hold the cloth's lengths far
// better than a few big steps with many passes (Macklin et al., "Small
// Steps in Physics Simulation", 2019). Tethers, one per particle, keep it
// no further from its anchor than its rest distance down the cloth (Kim,
// Chentanez and Müller, "Long Range Attachments", 2012), so it doesn't
// stretch and bounce. Each particle is a sphere of the cloth's radius, so
// colliders don't slip between particles of a coarse grid.
//
// The target is where skinning puts each particle. A particle may be held
// to it: pinned (no inverse mass), kept within a distance of it, pulled
// towards it at a rate, and kept from going more than a depth behind it
// along its normal (the backstop). The caller sets the targets each frame
// and widens or narrows the holds with gameplay: a calm character's skirt
// stays near its authored shape, a thrown one's is free.
package cloth

import (
	"math"

	"github.com/ahmedtd/gogames/lib/physics"
	"github.com/ahmedtd/gogames/lib/vmath/vec3"
)

// releaseRings is how many constraints out from a contact holds let go.
const releaseRings = 2

// Constraint keeps two particles at a rest distance, with a compliance
// (inverse stiffness, in meters per newton; 0 is rigid) when stretched
// and another when squeezed: cloth buckles into folds a coarse grid
// can't hold, so it gives way far more easily than it stretches.
type Constraint struct {
	A, B       int32
	Rest       float64
	Compliance float64
	Squeeze    float64
}

// Tether keeps particle P no further than Len from particle Anchor.
type Tether struct {
	P, Anchor int32
	Len       float64
}

// Cloth is the simulated state and its settings. Fields may be changed
// between steps.
type Cloth struct {
	// X are the particles' positions; V their velocities.
	X, V []vec3.T
	// W is each particle's inverse mass. A particle with none is pinned
	// to its target.
	W []float64
	// Radius is each particle's collision radius, in meters.
	Radius float64

	// Constraints are solved in order, once a substep.
	Constraints []Constraint
	Tethers     []Tether

	// Target is where skinning puts each particle this frame, Normal the
	// skinned surface's outward normal there. Steps move the targets
	// smoothly from the last step's to these.
	Target, Normal []vec3.T
	// MaxDist is how far each particle may be from its target
	// (math.Inf(1): free).
	MaxDist []float64
	// Drive is the rate, per second, at which each particle is pulled
	// to its target: in a step of h it closes 1-exp(-Drive*h) of the gap.
	Drive []float64
	// Backstop is how far each particle may go behind its target, along
	// its normal (math.Inf(1): no backstop).
	Backstop []float64

	// Gravity is the acceleration, in m/s².
	Gravity vec3.T
	// Damping is the fraction of a particle's velocity lost per second.
	Damping float64
	// Friction is the coefficient of friction against colliders.
	Friction float64
	// Substeps is how many substeps a Step takes.
	Substeps int
	// HoldReturn is how fast, in m/s, a hold that gave way closes in
	// again. A particle touching a collider isn't held: its max distance
	// and backstop grow to let it be where the collider put it, and its
	// drive stops, so the hold never pulls it into the body; once it is
	// clear, the hold closes back at this speed instead of snapping it
	// back. A max distance the caller narrows (a drape held again after
	// a fall) closes in at this speed too, from where each particle is.
	HoldReturn float64

	// contact is whether each particle touched a collider last substep;
	// free whether its holds are let go (it, or a particle it is joined
	// to, touched one); give how far its holds have given way.
	contact, free []bool
	near          []bool
	give          []float64
	// lastMax is each particle's max distance last substep.
	lastMax []float64

	lastTarget   []vec3.T
	lastCapsules []physics.Capsule
	prev         []vec3.T
}

// Colliders are what the cloth collides with in a step.
type Colliders struct {
	// Capsules, in the same order every step: a capsule moves smoothly
	// from where it was last step to where it is now.
	Capsules []physics.Capsule
	Planes   []physics.Plane
}

// Step advances the cloth by dt seconds against the colliders.
func (c *Cloth) Step(dt float64, col Colliders) {
	n := len(c.X)
	if n == 0 || dt <= 0 {
		return
	}
	subs := max(1, c.Substeps)
	h := dt / float64(subs)
	if c.prev == nil {
		c.prev = make([]vec3.T, n)
	}
	if c.contact == nil {
		c.contact = make([]bool, n)
		c.free = make([]bool, n)
		c.near = make([]bool, n)
		c.give = make([]float64, n)
	}
	if c.MaxDist != nil && c.lastMax == nil {
		c.lastMax = append([]float64(nil), c.MaxDist...)
	}
	if c.lastTarget == nil {
		c.lastTarget = append([]vec3.T(nil), c.Target...)
	}
	lastCaps := c.lastCapsules
	if len(lastCaps) != len(col.Capsules) {
		lastCaps = col.Capsules
	}
	caps := make([]physics.Capsule, len(col.Capsules))
	capsBefore := make([]physics.Capsule, len(col.Capsules))
	copy(caps, lastCaps)
	bound := make([]struct {
		mid vec3.T
		r2  float64
	}, len(col.Capsules))
	damp := max(0, 1-c.Damping*h)
	tgt := make([]vec3.T, n)
	for s := 1; s <= subs; s++ {
		f := float64(s) / float64(subs)
		for i := range n {
			tgt[i] = vec3.Lerp(c.lastTarget[i], c.Target[i], f)
		}
		copy(capsBefore, caps)
		for k, cp := range col.Capsules {
			caps[k] = physics.Capsule{
				P0:     vec3.Lerp(lastCaps[k].P0, cp.P0, f),
				P1:     vec3.Lerp(lastCaps[k].P1, cp.P1, f),
				Radius: cp.Radius,
			}
			// A sphere round it and the particles' radius, to skip it
			// cheaply.
			bound[k].mid = vec3.Lerp(caps[k].P0, caps[k].P1, 0.5)
			r := vec3.SubVV(caps[k].P1, caps[k].P0).Norm()/2 + cp.Radius + c.Radius
			bound[k].r2 = r * r
		}

		// Predict.
		for i := range n {
			c.prev[i] = c.X[i]
			if c.W[i] == 0 {
				c.X[i] = tgt[i]
				continue
			}
			c.V[i] = vec3.MulVS(vec3.MulAdd(c.V[i], h, c.Gravity), damp)
			c.X[i] = vec3.MulAdd(c.X[i], h, c.V[i])
			if c.Drive != nil && c.Drive[i] > 0 && !c.free[i] {
				c.X[i] = vec3.Lerp(c.X[i], tgt[i], 1-math.Exp(-c.Drive[i]*h))
			}
		}

		// Distances: one XPBD pass, its multipliers starting at zero each
		// substep.
		for _, k := range c.Constraints {
			wa, wb := c.W[k.A], c.W[k.B]
			if wa+wb == 0 {
				continue
			}
			d := vec3.SubVV(c.X[k.B], c.X[k.A])
			l := d.Norm()
			if l < 1e-12 {
				continue
			}
			alpha := k.Compliance
			if l < k.Rest {
				alpha = k.Squeeze
			}
			alpha /= h * h
			dl := -(l - k.Rest) / (wa + wb + alpha)
			nd := vec3.DivVS(d, l)
			c.X[k.A] = vec3.MulAdd(c.X[k.A], -wa*dl, nd)
			c.X[k.B] = vec3.MulAdd(c.X[k.B], wb*dl, nd)
		}

		// Tethers.
		for _, t := range c.Tethers {
			if c.W[t.P] == 0 {
				continue
			}
			d := vec3.SubVV(c.X[t.P], c.X[t.Anchor])
			if l := d.Norm(); l > t.Len {
				c.X[t.P] = vec3.MulAdd(c.X[t.Anchor], t.Len/l, d)
			}
		}

		// Holds to the target.
		for i := range n {
			if c.W[i] == 0 {
				continue
			}
			e := vec3.SubVV(c.X[i], tgt[i])
			if c.MaxDist != nil {
				if m := c.MaxDist[i]; m < c.lastMax[i] {
					// Narrowed: give way to where it is, as far as the
					// hold let it be, and close in from there.
					c.give[i] = max(c.give[i], min(e.Norm(), c.lastMax[i]+c.give[i])-m)
				}
				c.lastMax[i] = c.MaxDist[i]
			}
			if c.free[i] {
				// Give way to where the collider put it.
				need := 0.0
				if c.MaxDist != nil {
					need = e.Norm() - c.MaxDist[i]
				}
				if c.Backstop != nil {
					need = max(need, -vec3.IProd(e, c.Normal[i])-c.Backstop[i])
				}
				c.give[i] = max(c.give[i], need)
				continue
			}
			c.give[i] = max(0, c.give[i]-c.HoldReturn*h)
			if c.MaxDist != nil {
				if l, m := e.Norm(), c.MaxDist[i]+c.give[i]; l > m {
					c.X[i] = vec3.MulAdd(tgt[i], m/l, e)
				}
			}
			if c.Backstop != nil && !math.IsInf(c.Backstop[i], 1) {
				nn := c.Normal[i]
				b := c.Backstop[i] + c.give[i]
				if depth := vec3.IProd(vec3.SubVV(c.X[i], tgt[i]), nn); depth < -b {
					c.X[i] = vec3.MulAdd(c.X[i], -b-depth, nn)
				}
			}
		}

		// Collisions last, so they win.
		for i := range n {
			c.contact[i] = false
			if c.W[i] == 0 {
				continue
			}
			for k, cp := range caps {
				if vec3.SubVV(c.X[i], bound[k].mid).NormSquared() >= bound[k].r2 {
					continue
				}
				t := segmentParam(cp.P0, cp.P1, c.X[i])
				q := vec3.Lerp(cp.P0, cp.P1, t)
				d := vec3.SubVV(c.X[i], q)
				l := d.Norm()
				r := cp.Radius + c.Radius
				if l >= r {
					continue
				}
				var nd vec3.T
				if l > 1e-9 {
					nd = vec3.DivVS(d, l)
				} else if c.Normal != nil {
					nd = c.Normal[i]
				} else {
					nd = vec3.T{0, 1, 0}
				}
				c.X[i] = vec3.MulAdd(q, r, nd)
				c.contact[i] = true
				// The collider's motion over the substep at the contact.
				b := capsBefore[k]
				moved := vec3.SubVV(q, vec3.Lerp(b.P0, b.P1, t))
				c.friction(i, nd, r-l, moved)
			}
			for _, p := range col.Planes {
				d := vec3.IProd(p.Normal, c.X[i]) - p.Offset - c.Radius
				if d >= 0 {
					continue
				}
				c.X[i] = vec3.MulAdd(c.X[i], -d, p.Normal)
				c.friction(i, p.Normal, -d, vec3.T{})
			}
		}

		// A hold lets go round a contact, so the cloth there can move
		// away from the collider as a piece.
		copy(c.free, c.contact)
		for range releaseRings {
			copy(c.near, c.free)
			for _, k := range c.Constraints {
				if c.near[k.A] || c.near[k.B] {
					c.free[k.A], c.free[k.B] = true, true
				}
			}
		}

		// Velocities from the moves.
		for i := range n {
			if c.W[i] != 0 {
				c.V[i] = vec3.DivVS(vec3.SubVV(c.X[i], c.prev[i]), h)
			}
		}
	}
	c.lastTarget = append(c.lastTarget[:0], c.Target...)
	c.lastCapsules = append(c.lastCapsules[:0], col.Capsules...)
}

// friction takes away particle i's motion over the substep along the
// contact (normal nd, pushed out by pen), relative to the collider's
// (moved): all of it while it is under Friction times the push (sticking),
// that much of it otherwise (sliding).
func (c *Cloth) friction(i int, nd vec3.T, pen float64, moved vec3.T) {
	if c.Friction <= 0 {
		return
	}
	disp := vec3.SubVV(vec3.SubVV(c.X[i], c.prev[i]), moved)
	tan := vec3.MulAdd(disp, -vec3.IProd(disp, nd), nd)
	tl := tan.Norm()
	if tl < 1e-12 {
		return
	}
	limit := c.Friction * pen
	if tl <= limit {
		c.X[i] = vec3.SubVV(c.X[i], tan)
	} else {
		c.X[i] = vec3.MulAdd(c.X[i], -limit/tl, tan)
	}
}

// segmentParam is the parameter in [0, 1] of the point of segment a-b
// closest to q.
func segmentParam(a, b, q vec3.T) float64 {
	ab := vec3.SubVV(b, a)
	l2 := ab.NormSquared()
	if l2 == 0 {
		return 0
	}
	return min(1, max(0, vec3.IProd(vec3.SubVV(q, a), ab)/l2))
}
