// Package physics is a small rigid-body engine for ragdolls and simple
// props: capsules on static planes, joined by ball and hinge joints with
// arbitrary rotation limits and drives.
//
// It steps with extended position-based dynamics (XPBD; Macklin et al.,
// "Detailed Rigid Body Simulation with Extended Position Based Dynamics",
// 2020): each step is split into substeps that predict positions, project
// the joint and contact constraints onto them one at a time, derive
// velocities from the motion, and then correct velocities for friction,
// restitution and damping. Many short substeps with one pass each make
// stiff joint chains with uneven masses converge.
//
// Collision code is ported from Box3D where it exists there (see
// capsule.go).
package physics

import (
	"github.com/ahmedtd/gogames/lib/vmath/mat33"
	"github.com/ahmedtd/gogames/lib/vmath/quat"
	"github.com/ahmedtd/gogames/lib/vmath/vec3"
)

// World holds bodies, joints and static planes.
type World struct {
	Gravity vec3.T
	// Substeps per Step, and position passes over the constraints per
	// substep.
	Substeps, Iterations int
	Planes               []Plane
	// Friction is the Coulomb coefficient, static and dynamic; Restitution
	// the bounciness, for every contact.
	Friction, Restitution float64
	// ContactMargin is how far apart shapes may be and still get a
	// contact: it catches contacts that close within a substep.
	ContactMargin float64

	bodies    []*Body
	joints    []*Joint
	noCollide map[[2]int]int
	contacts  []contact
	// fixed stands in for the world in joints and plane contacts.
	fixed *Body
}

// NewWorld is an empty world with Earth gravity along -y.
func NewWorld() *World {
	return &World{
		Gravity:       vec3.T{0, -9.81, 0},
		Substeps:      40,
		Iterations:    2,
		Friction:      0.6,
		ContactMargin: 0.01,
		noCollide:     map[[2]int]int{},
		fixed:         &Body{Rot: quat.Identity(), index: -1},
	}
}

// AddBody adds b to the world.
func (w *World) AddBody(b *Body) {
	b.index = len(w.bodies)
	b.prevPos, b.prevRot = b.Pos, b.Rot
	b.updateInertia()
	w.bodies = append(w.bodies, b)
}

// Bodies are the world's bodies, in the order added.
func (w *World) Bodies() []*Body { return w.bodies }

// AddJoint adds j. Unless j.Collide is set, its two bodies stop colliding
// with each other.
func (w *World) AddJoint(j *Joint) {
	w.joints = append(w.joints, j)
	if !j.Collide && j.Parent != nil {
		w.DisableCollision(j.Parent, j.Child)
	}
}

// RemoveJoint removes j, if it is in the world.
func (w *World) RemoveJoint(j *Joint) {
	for i, x := range w.joints {
		if x == j {
			w.joints = append(w.joints[:i], w.joints[i+1:]...)
			if !j.Collide && j.Parent != nil {
				w.EnableCollision(j.Parent, j.Child)
			}
			return
		}
	}
}

func pairKey(a, b *Body) [2]int {
	if a.index > b.index {
		a, b = b, a
	}
	return [2]int{a.index, b.index}
}

// DisableCollision stops a and b colliding with each other. Calls nest:
// EnableCollision undoes one.
func (w *World) DisableCollision(a, b *Body) { w.noCollide[pairKey(a, b)]++ }

// EnableCollision undoes one DisableCollision.
func (w *World) EnableCollision(a, b *Body) {
	k := pairKey(a, b)
	if w.noCollide[k] <= 1 {
		delete(w.noCollide, k)
	} else {
		w.noCollide[k]--
	}
}

// Step advances the world by dt seconds.
func (w *World) Step(dt float64) {
	n := max(w.Substeps, 1)
	h := dt / float64(n)
	for range n {
		w.substep(h)
	}
}

func (w *World) substep(h float64) {
	for _, b := range w.bodies {
		b.prevPos, b.prevRot = b.Pos, b.Rot
		if b.Static() {
			continue
		}
		b.Vel = vec3.MulAdd(b.Vel, h, w.Gravity)
		b.Vel = vec3.MulVS(b.Vel, 1/(1+h*b.LinearDamping))
		b.AngVel = vec3.MulVS(b.AngVel, 1/(1+h*b.AngularDamping))
		b.Pos = vec3.MulAdd(b.Pos, h, b.Vel)
		b.Rot = quat.Integrate(b.Rot, vec3.MulVS(b.AngVel, h))
		b.updateInertia()
	}

	w.findContacts()
	for _, j := range w.joints {
		j.limitAxis, j.driveSpent = vec3.T{}, 0
	}
	for range max(w.Iterations, 1) {
		// Joints last: where a contact and a joint limit disagree, a
		// shallow penetration looks better than a broken joint.
		for i := range w.contacts {
			w.solveContact(&w.contacts[i], h)
		}
		for _, j := range w.joints {
			w.solveJoint(j, h)
		}
	}

	for _, b := range w.bodies {
		if b.Static() {
			continue
		}
		b.Vel = vec3.DivVS(vec3.SubVV(b.Pos, b.prevPos), h)
		dq := quat.Mul(b.Rot, quat.Conjugate(b.prevRot))
		if dq[3] < 0 {
			dq = quat.T{-dq[0], -dq[1], -dq[2], -dq[3]}
		}
		b.AngVel = vec3.MulVS(dq.Vec(), 2/h)
	}

	for i := range w.contacts {
		w.contactVelocity(&w.contacts[i], h)
	}
	for _, j := range w.joints {
		w.limitVelocity(j)
		w.jointDamping(j, h)
	}
}

// applyPositional moves a by corr and b by -corr, shared by their
// generalized inverse masses at offsets ra and rb from their centers.
// compliance is the inverse stiffness (m/N); it returns the Lagrange
// multiplier, the impulse times h.
func applyPositional(a, b *Body, corr, ra, rb vec3.T, compliance, h float64) float64 {
	c := corr.Norm()
	if c < 1e-12 {
		return 0
	}
	n := vec3.DivVS(corr, c)
	wsum := a.invMassAt(n, ra) + b.invMassAt(n, rb) + compliance/(h*h)
	if wsum == 0 {
		return 0
	}
	lambda := c / wsum
	p := vec3.MulVS(n, lambda)
	a.displace(p, ra)
	b.displace(vec3.Neg(p), rb)
	return lambda
}

// applyPoint moves the point at offset ra on a by corr relative to the
// point at offset rb on b, solving all three axes together: a ball
// joint's anchor. compliance is the inverse stiffness (m/N).
func applyPoint(a, b *Body, corr, ra, rb vec3.T, compliance, h float64) {
	if corr.NormSquared() < 1e-24 {
		return
	}
	k := mat33.AddMM(a.pointInvMass(ra), b.pointInvMass(rb))
	k = mat33.AddMM(k, mat33.MulMS(mat33.Identity(), compliance/(h*h)))
	if k == (mat33.T{}) {
		return
	}
	p := mat33.MulMV(mat33.Inverse(k), corr)
	a.displace(p, ra)
	b.displace(vec3.Neg(p), rb)
}

// angularImpulse is the angular impulse (times h) that turns a by the
// rotation vector phi relative to b, shared by their inverse inertias:
// (Ia^-1 + Ib^-1) p = phi, solved on all three axes so that a long body
// turns about the axis asked for. It isn't applied.
func angularImpulse(a, b *Body, phi vec3.T, compliance, h float64) vec3.T {
	if phi.NormSquared() < 1e-24 {
		return vec3.T{}
	}
	k := mat33.AddMM(a.worldInvInertia(), b.worldInvInertia())
	k = mat33.AddMM(k, mat33.MulMS(mat33.Identity(), compliance/(h*h)))
	if k == (mat33.T{}) {
		return vec3.T{}
	}
	return mat33.MulMV(mat33.Inverse(k), phi)
}

// applyAngularNormal turns a by up to the rotation vector phi relative
// to b as one scalar constraint along phi: the projection onto a joint
// limit, whose boundary phi is normal to. Unlike applyAngular it leaves
// the bodies free to move along the boundary as their inertias have
// them; forcing that motion as well does work on them, and a ragdoll
// lying on the floor, its limits pressed, gains energy every substep.
func applyAngularNormal(a, b *Body, phi vec3.T, compliance, h float64) {
	theta := phi.Norm()
	if theta < 1e-12 {
		return
	}
	n := vec3.DivVS(phi, theta)
	wsum := vec3.IProd(n, vec3.AddVV(a.invInertiaMul(n), b.invInertiaMul(n))) + compliance/(h*h)
	if wsum <= 0 {
		return
	}
	p := vec3.MulVS(n, theta/wsum)
	a.turn(p)
	b.turn(vec3.Neg(p))
}

// RayHit is where a ray met a body.
type RayHit struct {
	Body     *Body
	Point    vec3.T
	Distance float64
}

// RayCast finds the first body the ray from origin along the unit vector
// dir meets within maxDist.
func (w *World) RayCast(origin, dir vec3.T, maxDist float64) (RayHit, bool) {
	best := RayHit{Distance: maxDist}
	found := false
	for _, b := range w.bodies {
		if b.Capsule == nil {
			continue
		}
		if t, ok := rayCapsule(b.Capsule.transform(b.Pos, b.Rot), origin, dir); ok && t < best.Distance {
			best = RayHit{Body: b, Point: vec3.MulAdd(origin, t, dir), Distance: t}
			found = true
		}
	}
	return best, found
}

// KineticEnergy is the total kinetic energy of the bodies (J).
func (w *World) KineticEnergy() float64 {
	e := 0.0
	for _, b := range w.bodies {
		if b.Static() {
			continue
		}
		e += 0.5 * b.Mass() * b.Vel.NormSquared()
		// 1/2 w . I w, in the body frame.
		wl := quat.InvRotate(b.Rot, b.AngVel)
		e += 0.5 * vec3.IProd(wl, mat33.MulMV(mat33.Inverse(b.InvInertia), wl))
	}
	return e
}
