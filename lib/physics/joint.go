package physics

import (
	"github.com/ahmedtd/gogames/lib/vmath/quat"
	"github.com/ahmedtd/gogames/lib/vmath/vec3"
)

// RotationLimit restricts a joint's rotation: Clamp returns the allowed
// rotation nearest rel, the child's rotation in its parent's frame
// (conj(parent.Rot) * child.Rot). A hinge is a limit that allows turns
// about one axis only.
type RotationLimit interface {
	Clamp(rel quat.T) quat.T
}

// DriveLimit caps a drive's torque, as muscles' strength does: MaxTorque
// is the most (N m) it may give turning the child about the world axis
// (a unit vector), +Inf for no cap.
type DriveLimit interface {
	MaxTorque(axis vec3.T) float64
}

// Joint pins a point of Child to a point of Parent (a ball joint), with
// an optional rotation limit and drive.
type Joint struct {
	// Parent is nil for a joint to the world.
	Parent, Child *Body
	// ParentAnchor and ChildAnchor are the pinned points in each body's
	// frame (world coordinates when Parent is nil).
	ParentAnchor, ChildAnchor vec3.T
	// Compliance is the anchor's inverse stiffness (m/N); 0 is rigid.
	Compliance float64

	Limit RotationLimit // nil: free
	// LimitCompliance softens the limit (rad/(N m)), like a ligament: 0
	// is a hard stop.
	LimitCompliance float64

	// Drive, when set, pulls the relative rotation toward DriveTarget,
	// with inverse stiffness DriveCompliance (rad/(N m)): a motor for a
	// powered ragdoll.
	Drive           bool
	DriveTarget     quat.T
	DriveCompliance float64
	// DriveLimit, if set, caps the drive's torque: past it the drive
	// pushes with all it has and falls short.
	DriveLimit DriveLimit

	// Damping removes this fraction of the bodies' relative angular
	// velocity per second.
	Damping float64

	// Collide lets the two bodies collide with each other.
	Collide bool

	// limitAxis is the direction of this substep's limit correction (zero
	// when the limit was not reached); driveSpent the drive's angular
	// impulse this substep, times the substep (N m s²), against its cap.
	limitAxis  vec3.T
	driveSpent float64
}

// RelativeRotation is the child's rotation in the parent's frame.
func (w *World) RelativeRotation(j *Joint) quat.T {
	return quat.Mul(quat.Conjugate(w.parent(j).Rot), j.Child.Rot)
}

func (w *World) parent(j *Joint) *Body {
	if j.Parent == nil {
		return w.fixed
	}
	return j.Parent
}

// AnchorError is the distance between the joint's two anchors.
func (w *World) AnchorError(j *Joint) float64 {
	p := w.parent(j)
	return vec3.SubVV(p.WorldPoint(j.ParentAnchor), j.Child.WorldPoint(j.ChildAnchor)).Norm()
}

// turnNeeded is the world-frame turn of the child that would bring the
// relative rotation to target.
func (w *World) turnNeeded(j *Joint, target quat.T) vec3.T {
	want := quat.Mul(w.parent(j).Rot, target)
	return quat.RotationVector(quat.Mul(want, quat.Conjugate(j.Child.Rot)))
}

func (w *World) solveJoint(j *Joint, h float64) {
	p, c := w.parent(j), j.Child
	if j.Drive {
		imp := angularImpulse(c, p, w.turnNeeded(j, j.DriveTarget), j.DriveCompliance, h)
		if l := imp.Norm(); l > 0 && j.DriveLimit != nil {
			// The cap is on the torque, |imp|/h², over the substep.
			budget := j.DriveLimit.MaxTorque(vec3.DivVS(imp, l))*h*h - j.driveSpent
			if budget < l {
				imp = vec3.MulVS(imp, max(budget, 0)/l)
			}
			j.driveSpent += imp.Norm()
		}
		c.turn(imp)
		p.turn(vec3.Neg(imp))
	}
	if j.Limit != nil {
		rel := w.RelativeRotation(j)
		if lim := j.Limit.Clamp(rel); 1-abs(quat.Dot(lim, rel)) > 1e-12 {
			if phi := w.turnNeeded(j, lim); phi.NormSquared() > 1e-24 {
				applyAngularNormal(c, p, phi, j.LimitCompliance, h)
				j.limitAxis = vec3.Normalize(phi)
			}
		}
	}
	pp := p.WorldPoint(j.ParentAnchor)
	pc := c.WorldPoint(j.ChildAnchor)
	applyPoint(c, p, vec3.SubVV(pp, pc), vec3.SubVV(pc, c.Pos), vec3.SubVV(pp, p.Pos), j.Compliance, h)
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}

// limitVelocity makes a joint stop inelastic. Projecting a limit that
// starts a substep slightly violated (other constraints leave it so)
// gives the bodies a velocity out of it, as if it had bounced: remove
// the relative turning along the correction, as contacts remove their
// normal velocity.
func (w *World) limitVelocity(j *Joint) {
	n := j.limitAxis
	if n == (vec3.T{}) {
		return
	}
	p, c := w.parent(j), j.Child
	removeRelativeSpin(c, p, n, vec3.IProd(vec3.SubVV(c.AngVel, p.AngVel), n))
}

// removeRelativeSpin changes a's spin relative to b by -s about unit n,
// with an impulse along n: an impulse along the velocity it removes only
// ever takes energy out.
func removeRelativeSpin(a, b *Body, n vec3.T, s float64) {
	wsum := vec3.IProd(n, vec3.AddVV(a.invInertiaMul(n), b.invInertiaMul(n)))
	if wsum <= 0 {
		return
	}
	imp := vec3.MulVS(n, s/wsum)
	a.AngVel = vec3.SubVV(a.AngVel, a.invInertiaMul(imp))
	b.AngVel = vec3.AddVV(b.AngVel, b.invInertiaMul(imp))
}

func (w *World) jointDamping(j *Joint, h float64) {
	if j.Damping <= 0 {
		return
	}
	p, c := w.parent(j), j.Child
	dw := vec3.MulVS(vec3.SubVV(c.AngVel, p.AngVel), min(j.Damping*h, 1))
	if l := dw.Norm(); l > 1e-12 {
		removeRelativeSpin(c, p, vec3.DivVS(dw, l), l)
	}
}
