package physics

import (
	"github.com/ahmedtd/gogames/lib/vmath/mat33"
	"github.com/ahmedtd/gogames/lib/vmath/quat"
	"github.com/ahmedtd/gogames/lib/vmath/vec3"
)

// Body is a rigid body. Its frame's origin is its center of mass. A body
// with zero InvMass is static: nothing moves it.
type Body struct {
	Pos    vec3.T
	Rot    quat.T
	Vel    vec3.T // m/s
	AngVel vec3.T // rad/s, world frame

	InvMass float64
	// InvInertia is the inverse inertia tensor in the body frame.
	InvInertia mat33.T

	// Capsule is the body's collision shape in its frame, or nil.
	Capsule *Capsule

	// Damping removes this fraction of velocity per second.
	LinearDamping, AngularDamping float64
	// RollingResistance resists the body rolling and spinning on what it
	// touches: the largest resisting torque is this times the normal
	// force times the capsule's radius. A rigid ball rolls (0); soft
	// limbs barely do (0.3 or so).
	RollingResistance float64

	prevPos vec3.T
	prevRot quat.T
	// iw is the world-frame inverse inertia, refreshed once per substep:
	// the rotation changes too little within one to matter.
	iw    mat33.T
	index int
}

// NewCapsuleBody makes a body from a capsule given in world coordinates,
// with uniform density (kg/m^3). The body sits at the capsule's center,
// unrotated.
func NewCapsuleBody(c Capsule, density float64) *Body {
	m := c.Mass(density)
	b := &Body{Pos: m.Center, Rot: quat.Identity()}
	local := Capsule{
		P0:     vec3.SubVV(c.P0, m.Center),
		P1:     vec3.SubVV(c.P1, m.Center),
		Radius: c.Radius,
	}
	b.Capsule = &local
	b.SetMass(m.Mass, m.Inertia)
	return b
}

// SetMass sets the mass and the inertia tensor about the center of mass,
// in the body frame.
func (b *Body) SetMass(mass float64, inertia mat33.T) {
	if mass <= 0 {
		b.InvMass, b.InvInertia = 0, mat33.T{}
		return
	}
	b.InvMass = 1 / mass
	b.InvInertia = mat33.Inverse(inertia)
	b.updateInertia()
}

// Mass is the body's mass, 0 when static.
func (b *Body) Mass() float64 {
	if b.InvMass == 0 {
		return 0
	}
	return 1 / b.InvMass
}

// Static reports whether the body never moves.
func (b *Body) Static() bool { return b.InvMass == 0 }

// WorldPoint is a body-frame point in world coordinates.
func (b *Body) WorldPoint(p vec3.T) vec3.T { return vec3.AddVV(b.Pos, quat.Rotate(b.Rot, p)) }

// LocalPoint is a world point in the body frame.
func (b *Body) LocalPoint(p vec3.T) vec3.T { return quat.InvRotate(b.Rot, vec3.SubVV(p, b.Pos)) }

// PointVelocity is the velocity of the world point p moving with the body.
func (b *Body) PointVelocity(p vec3.T) vec3.T {
	return vec3.AddVV(b.Vel, vec3.CProd(b.AngVel, vec3.SubVV(p, b.Pos)))
}

// ApplyImpulse changes the body's velocity by an impulse (N s) at the
// world point p.
func (b *Body) ApplyImpulse(impulse, p vec3.T) {
	if b.InvMass == 0 {
		return
	}
	b.Vel = vec3.MulAdd(b.Vel, b.InvMass, impulse)
	b.AngVel = vec3.AddVV(b.AngVel, b.invInertiaMul(vec3.CProd(vec3.SubVV(p, b.Pos), impulse)))
}

// invInertiaMul applies the world-frame inverse inertia to v.
func (b *Body) invInertiaMul(v vec3.T) vec3.T {
	if b.InvMass == 0 {
		return vec3.T{}
	}
	return mat33.MulMV(b.iw, v)
}

// updateInertia refreshes the world-frame inverse inertia.
func (b *Body) updateInertia() {
	if b.InvMass == 0 {
		b.iw = mat33.T{}
		return
	}
	b.iw = mat33.Conjugate(quat.Mat33(b.Rot), b.InvInertia)
}

// invMassAt is the generalized inverse mass of the body for a push along
// unit n at offset r from its center: 1/m + (r x n) . I^-1 (r x n).
func (b *Body) invMassAt(n, r vec3.T) float64 {
	if b.InvMass == 0 {
		return 0
	}
	rn := vec3.CProd(r, n)
	return b.InvMass + vec3.IProd(rn, b.invInertiaMul(rn))
}

// worldInvInertia is the inverse inertia tensor in world axes.
func (b *Body) worldInvInertia() mat33.T { return b.iw }

// pointInvMass is the body's term in the 3x3 inverse effective mass of a
// point constraint at offset r: 1/m - [r]x I^-1 [r]x.
func (b *Body) pointInvMass(r vec3.T) mat33.T {
	if b.InvMass == 0 {
		return mat33.T{}
	}
	sk := mat33.Skew(r)
	return mat33.AddMM(mat33.MulMS(mat33.Identity(), b.InvMass), mat33.MulMS(mat33.MulMM(sk, mat33.MulMM(b.worldInvInertia(), sk)), -1))
}

// displace moves the body by a positional impulse p at offset r.
func (b *Body) displace(p, r vec3.T) {
	if b.InvMass == 0 {
		return
	}
	b.Pos = vec3.MulAdd(b.Pos, b.InvMass, p)
	b.Rot = quat.Integrate(b.Rot, b.invInertiaMul(vec3.CProd(r, p)))
}

// turn rotates the body by an angular positional impulse p.
func (b *Body) turn(p vec3.T) {
	if b.InvMass == 0 {
		return
	}
	b.Rot = quat.Integrate(b.Rot, b.invInertiaMul(p))
}
