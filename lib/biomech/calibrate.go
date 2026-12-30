package biomech

import (
	"fmt"
	"math"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// A lift position: joint angles in degrees (A, B, twist), the same on
// both sides for a bone named without .L/.R.
type liftSpec struct {
	name   string
	joints map[string][3]float64
}

// liftSpecs are the clean and press's three hardest positions, held
// still: the bar at the shins (the pull from the floor), at the
// shoulders (the front rack, before the press), and locked out
// overhead. Each is stood on the floor, balanced, by Stand.
var liftSpecs = []liftSpec{
	{name: "bar at the shins", joints: map[string][3]float64{
		"upperleg01": {112, -8, 0}, "lowerleg01": {95, 0, 0},
		"upperarm01": {-40, 60, 0}, "lowerarm01": {-35, 0, 0},
		"spine04": {0, 0, 0}, "neck01": {-20, 0, 0},
	}},
	{name: "bar at the shoulders", joints: map[string][3]float64{
		"upperleg01": {8, -6, 0}, "lowerleg01": {10, 0, 0},
		"upperarm01": {0, 85, -40}, "lowerarm01": {115, 0, 0}, "wrist": {-60, 0, 0},
	}},
	{name: "bar overhead", joints: map[string][3]float64{
		"upperleg01": {0, -6, 0}, "spine04": {-6, 0, 0}, "spine02": {-8, 0, 0},
		"upperarm01": {25, 150, 0}, "lowerarm01": {-35, 0, 0},
	}},
}

// LiftPose is one of the lift's positions as Calibrate stands it.
type LiftPose struct {
	Name string
	Pose mh.Pose
	// Offset moves the body after the bones: down, onto the floor.
	Offset vec3.T
	Result Result
}

// LiftPoses are the lift's positions, stood and holding the body's Lift
// in both hands, with their dynamics at the model's Scale.
func (m *Model) LiftPoses() ([]LiftPose, error) {
	load := []Load{{Mass: m.Lift, Hands: BothHands}}
	var out []LiftPose
	for _, ls := range liftSpecs {
		pose, err := m.specPose(ls.joints)
		if err != nil {
			return nil, fmt.Errorf("biomech: lift position %s: %w", ls.name, err)
		}
		pose, off := m.Stand(pose, load)
		g := m.Solve(pose, off)
		out = append(out, LiftPose{Name: ls.name, Pose: pose, Offset: off, Result: m.Dynamics(g, g, g, 1, load)})
	}
	return out, nil
}

// specPose is a pose of joint angles in degrees (A, B, twist) by bone
// name, a name without .L or .R setting both sides.
func (m *Model) specPose(joints map[string][3]float64) (mh.Pose, error) {
	pose := mh.Pose{}
	for name, a := range joints {
		bones := []int{m.skel.Bone(name)}
		if bones[0] < 0 {
			bones = []int{m.skel.Bone(name + ".L"), m.skel.Bone(name + ".R")}
		}
		for _, b := range bones {
			if b < 0 {
				return nil, fmt.Errorf("no bone %s", name)
			}
			m.lim.SetAngles(pose, b, a[0], a[1], a[2])
		}
	}
	return pose, nil
}

// liftDynamics is how much harder the lift is done than held: the
// stock clean and press (data/animations/clean-and-press.anim), solved,
// takes this times the effort of its hardest position held still. Fitted
// to the viewer's default woman (TestCleanAndPress), whose hardest frame
// is the pull from the floor, as hard as holding its start: 1. Other
// bodies are within some percent. A solve takes seconds, too slow to
// calibrate each body by.
const liftDynamics = 1.00

// Calibrate sets Scale so that the clean and press, at the joints that
// limit a lift (Joint.Calibrated), takes the body's all: an effort of 1.
// It is worked out on the lift's three hardest positions held still,
// times liftDynamics for the doing.
func (m *Model) Calibrate() error {
	m.Scale = 1
	poses, err := m.LiftPoses()
	if err != nil {
		return err
	}
	worst := 0.0
	for _, lp := range poses {
		for j, e := range lp.Result.Effort {
			if m.Joints[j].Calibrated {
				worst = max(worst, e)
			}
		}
	}
	if worst <= 0 {
		return fmt.Errorf("biomech: the lift takes no effort")
	}
	m.Scale = worst * liftDynamics
	return nil
}

// Solve is the bone transforms of pose, moved by offset after the bones.
func (m *Model) Solve(pose mh.Pose, offset vec3.T) []mh.Affine {
	g := m.skel.Solve(m.joints, pose)
	if offset != (vec3.T{}) {
		t := mh.Affine{R: mat33.Identity(), T: offset}
		for i := range g {
			g[i] = g[i].Then(t)
		}
	}
	return g
}

// Stand puts a pose on the floor, standing still with loads in its
// hands: each foot turned flat (at the ankle), the whole body leaned
// (at its root) until its centre of mass, with the loads, is over the
// middle of its feet, then lowered until they meet the floor and moved
// so that its feet are where they stand at rest. It returns the pose and
// the offset to move it by.
func (m *Model) Stand(pose mh.Pose, loads []Load) (mh.Pose, vec3.T) {
	root := m.Parts[0].Root
	feetAt := func(g []mh.Affine) (low float64, mid vec3.T) {
		low = math.Inf(1)
		n := 0
		for _, f := range []int{m.FootL, m.FootR} {
			for _, sp := range m.Soles[f] {
				q := g[m.Parts[f].Root].Apply(sp)
				low = min(low, q[1])
				mid = vec3.AddVV(mid, q)
				n++
			}
		}
		return low, vec3.MulVS(mid, 1/float64(n))
	}
	_, rest := feetAt(m.Solve(mh.Pose{}, vec3.T{}))
	at := func(pitch float64) (mh.Pose, vec3.T, float64) {
		p := make(mh.Pose, len(pose))
		for b, r := range pose {
			p[b] = r
		}
		p[root] = mh.AxisAngle(vec3.T{1, 0, 0}, pitch*math.Pi/180)
		m.levelFeet(p)
		g := m.Solve(p, vec3.T{})
		low, mid := feetAt(g)
		com := vec3.MulVS(m.CenterOfMass(g), m.Mass)
		mass := m.Mass
		for _, l := range loads {
			for _, h := range m.loadHands(l) {
				share := l.Mass / float64(len(m.loadHands(l)))
				com = vec3.AddVV(com, vec3.MulVS(g[m.Parts[h].Root].Apply(m.Grips[h]), share))
				mass += share
			}
		}
		com = vec3.MulVS(com, 1/mass)
		return p, vec3.T{rest[0] - mid[0], m.Ground - low, rest[2] - mid[2]}, com[2] - mid[2]
	}
	lo, hi := -50.0, 50.0
	_, _, flo := at(lo)
	_, _, fhi := at(hi)
	if flo*fhi > 0 {
		// No balance in reach: the nearer end.
		pitch := lo
		if math.Abs(fhi) < math.Abs(flo) {
			pitch = hi
		}
		p, off, _ := at(pitch)
		return p, off
	}
	for range 40 {
		mid := (lo + hi) / 2
		_, _, f := at(mid)
		if (f > 0) == (fhi > 0) {
			hi = mid
		} else {
			lo = mid
		}
	}
	p, off, _ := at((lo + hi) / 2)
	return p, off
}

// loadHands are the hand parts holding l.
func (m *Model) loadHands(l Load) []int {
	switch l.Hands {
	case LeftHand:
		return []int{m.HandL}
	case RightHand:
		return []int{m.HandR}
	}
	return []int{m.HandL, m.HandR}
}

// levelFeet turns each foot at the ankle, within its limits, until its
// heel and toes are level and its sole's sides are.
func (m *Model) levelFeet(pose mh.Pose) {
	for _, f := range []int{m.FootL, m.FootR} {
		b := m.Parts[f].Root
		l := m.lim[b]
		sole := m.Soles[f]
		var a, bb float64
		if r, ok := pose[b]; ok {
			a, bb, _ = l.Angles(r)
		}
		// The foot turns about the ankle on the shin, which it doesn't
		// move: solve the rest once.
		delete(pose, b)
		parent := m.skel.Solve(m.joints, pose)[m.skel.Bones[b].Parent]
		ankle := m.joints[m.skel.Bones[b].HeadJoint]
		diff := func(a, bb float64, i, j int) float64 {
			g := mh.RotateAbout(l.Rotation(a, bb, 0), ankle).Then(parent)
			return g.Apply(sole[i])[1] - g.Apply(sole[j])[1]
		}
		for range 2 {
			a = bisect(func(x float64) float64 { return diff(x, bb, 1, 0) }, l.RangeA)
			bb = bisect(func(x float64) float64 { return diff(a, x, 2, 3) }, l.RangeB)
		}
		pose[b] = l.Clamp(l.Rotation(a, bb, 0))
	}
}

// bisect finds a zero of f in r, or the end nearer one.
func bisect(f func(float64) float64, r [2]float64) float64 {
	lo, hi := r[0], r[1]
	flo, fhi := f(lo), f(hi)
	if flo*fhi > 0 {
		if math.Abs(flo) < math.Abs(fhi) {
			return lo
		}
		return hi
	}
	for range 40 {
		mid := (lo + hi) / 2
		if fm := f(mid); (fm > 0) == (fhi > 0) {
			hi, fhi = mid, fm
		} else {
			lo = mid
		}
	}
	return (lo + hi) / 2
}
