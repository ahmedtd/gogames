package physics

import (
	"github.com/ahmedtd/gogames/lib/vmath/mat33"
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

	// Drive, when set, pulls the relative rotation toward DriveTarget,
	// with inverse stiffness DriveCompliance (rad/(N m)): a motor for a
	// powered ragdoll.
	Drive           bool
	DriveTarget     quat.T
	DriveCompliance float64

	// Damping removes this fraction of the bodies' relative angular
	// velocity per second.
	Damping float64

	// Collide lets the two bodies collide with each other.
	Collide bool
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

// turnToward turns the child toward the relative rotation target.
func (w *World) turnToward(j *Joint, target quat.T, compliance, h float64) {
	p, c := w.parent(j), j.Child
	want := quat.Mul(p.Rot, target)
	phi := quat.RotationVector(quat.Mul(want, quat.Conjugate(c.Rot)))
	applyAngular(c, p, phi, compliance, h)
}

func (w *World) solveJoint(j *Joint, h float64) {
	p, c := w.parent(j), j.Child
	if j.Drive {
		w.turnToward(j, j.DriveTarget, j.DriveCompliance, h)
	}
	if j.Limit != nil {
		rel := w.RelativeRotation(j)
		if lim := j.Limit.Clamp(rel); 1-abs(quat.Dot(lim, rel)) > 1e-12 {
			w.turnToward(j, lim, 0, h)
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

func (w *World) jointDamping(j *Joint, h float64) {
	if j.Damping <= 0 {
		return
	}
	p, c := w.parent(j), j.Child
	dw := vec3.MulVS(vec3.SubVV(c.AngVel, p.AngVel), min(j.Damping*h, 1))
	k := mat33.AddMM(c.worldInvInertia(), p.worldInvInertia())
	if dw.NormSquared() < 1e-24 || k == (mat33.T{}) {
		return
	}
	imp := mat33.MulMV(mat33.Inverse(k), dw)
	c.AngVel = vec3.SubVV(c.AngVel, c.invInertiaMul(imp))
	p.AngVel = vec3.AddVV(p.AngVel, p.invInertiaMul(imp))
}
