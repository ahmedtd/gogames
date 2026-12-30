package biomech

import (
	"math"
	"os"
	"sync"
	"testing"

	"github.com/ahmedtd/gogames/lib/anim"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/vec3"
)

var (
	once     sync.Once
	model    *mh.Model
	modelErr error
)

// testModel is the base body's model, as a woman.
func testModel(t *testing.T, o Options) *Model {
	t.Helper()
	once.Do(func() {
		var d string
		if d, modelErr = mh.FindDataDir(); modelErr == nil {
			model, modelErr = mh.Load(d)
		}
	})
	if modelErr != nil {
		t.Skip(modelErr)
	}
	s := model.Skeleton
	verts := model.Base.Verts[:model.BodyVerts]
	joints := s.JointPositions(model.Base.Verts)
	m, err := New(s, model.Base, verts, joints, s.Limits(joints), o)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func near(t *testing.T, what string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("%s = %.4g, want %.4g ± %.2g", what, got, want, tol)
	}
}

// TestModel: the body weighs what its volume says, its parts share it,
// and its feet have soles on the floor.
func TestModel(t *testing.T) {
	m := testModel(t, Options{Macro: mh.DefaultFemale()})
	if m.Mass < 45 || m.Mass > 75 {
		t.Errorf("mass %.1f kg", m.Mass)
	}
	var sum float64
	for _, p := range m.Parts {
		sum += p.Mass
	}
	near(t, "the parts' mass", sum, m.Mass, 1e-6)
	if len(m.Joints) != 15 {
		t.Errorf("%d joints, want 15", len(m.Joints))
	}
	for _, f := range []int{m.FootL, m.FootR} {
		for i, p := range m.Soles[f] {
			if p[1]-m.Ground > 0.015 {
				t.Errorf("%s sole point %d %.3f m above the floor", m.Parts[f].Name, i, p[1]-m.Ground)
			}
		}
		heel, toe := m.Soles[f][0], m.Soles[f][1]
		if l := toe[2] - heel[2]; l < 0.18 || l > 0.3 {
			t.Errorf("%s is %.3f m long", m.Parts[f].Name, l)
		}
	}
	t.Logf("%.1f kg; lifts %.0f kg; scale %.3f", m.Mass, m.Lift, m.Scale)
}

// TestStanding: a body standing still, balanced, is held up by the
// floor alone, the floor pushing up its weight, and its joints work
// little.
func TestStanding(t *testing.T) {
	m := testModel(t, Options{Macro: mh.DefaultFemale()})
	pose, off := m.Stand(mh.Pose{}, nil)
	g := m.Solve(pose, off)
	r := m.Dynamics(g, g, g, 1.0/30, nil)
	var up float64
	for _, c := range r.Contacts {
		up += c.Force[1]
	}
	w := m.Mass * 9.81
	near(t, "the floor's push", up, w, 0.01*w)
	if r.Unsupported > 0.05 {
		t.Errorf("unsupported %.3f standing still (residual %v, %v)", r.Unsupported, r.Residual, r.ResidualMoment)
	}
	if r.WorstEffort > 0.3 {
		t.Errorf("standing takes %.2f at %s", r.WorstEffort, m.Joints[r.Worst].Name)
	}
	if len(r.Support) < 4 {
		t.Errorf("support area of %d points", len(r.Support))
	}
}

// TestFlight: a body falling freely needs nothing; one hanging in the
// air needs a push from nowhere of its weight.
func TestFlight(t *testing.T) {
	m := testModel(t, Options{Macro: mh.DefaultFemale()})
	dt := 1.0 / 30
	at := func(y float64) []mh.Affine { return m.Solve(mh.Pose{}, vec3.T{0, y, 0}) }
	// Falling from 1 m: y = 1 - g t²/2 at t = 0.2 s and its neighbours.
	fall := func(t float64) float64 { return 1 - 9.81*t*t/2 }
	r := m.Dynamics(at(fall(0.2-dt)), at(fall(0.2)), at(fall(0.2+dt)), dt, nil)
	if len(r.Contacts) > 0 || r.Unsupported > 0.01 || r.WorstEffort > 0.01 {
		t.Errorf("falling: %d contacts, unsupported %.3f, effort %.3f", len(r.Contacts), r.Unsupported, r.WorstEffort)
	}
	// Hanging still 0.3 m up: a tenth of the weight is 1.
	r = m.Dynamics(at(0.3), at(0.3), at(0.3), dt, nil)
	near(t, "hanging, unsupported", r.Unsupported, 10, 0.5)
}

// TestArmOut: holding an arm out sideways takes, at the shoulder, the
// arm's weight times its reach, about the axis that raises it.
func TestArmOut(t *testing.T) {
	m := testModel(t, Options{Macro: mh.DefaultFemale()})
	s := m.skel
	pose := mh.Pose{}
	m.lim.SetAngles(pose, s.Bone("upperarm01.L"), 40, 0, 0)
	m.lim.SetAngles(pose, s.Bone("lowerarm01.L"), -35, 0, 0)
	pose, off := m.Stand(pose, nil)
	g := m.Solve(pose, off)
	r := m.Dynamics(g, g, g, 1.0/30, nil)
	// The arm's parts' weight about the shoulder, by hand.
	var j int
	for k, jt := range m.Joints {
		if jt.Name == "upperarm.L" {
			j = k
		}
	}
	ua := m.Joints[j].Part
	pivot := g[m.Parts[ua].Root].Apply(m.Parts[ua].Pivot)
	var want vec3.T
	for _, name := range []string{"upperarm.L", "forearm.L", "hand.L"} {
		p := m.Parts[slicesIndex(m.Parts, name)]
		c := g[p.Root].Apply(p.Center)
		want = vec3.AddVV(want, vec3.CProd(vec3.SubVV(c, pivot), vec3.MulVS(Gravity, -p.Mass)))
	}
	got := r.Torque[j]
	if d := vec3.SubVV(got, want).Norm(); d > 0.02*want.Norm() {
		t.Errorf("shoulder torque %v, want %v", got, want)
	}
	a := m.JointTorque(j, got, g)
	if a[0] < 0.9*want.Norm() {
		t.Errorf("torque about the arm's raising axis %.2f of %.2f N·m: not raising it", a[0], want.Norm())
	}
	t.Logf("arm out: %.1f N·m, effort %.2f", want.Norm(), r.Effort[j])
}

// TestCalibration: the lift's hardest position, held balanced on the
// floor, takes the body's all but for the doing (liftDynamics); a
// stronger body finds it easier, and a man is stronger.
func TestCalibration(t *testing.T) {
	m := testModel(t, Options{Macro: mh.DefaultFemale()})
	poses, err := m.LiftPoses()
	if err != nil {
		t.Fatal(err)
	}
	worst := 0.0
	for _, lp := range poses {
		r := lp.Result
		for j, e := range r.Effort {
			if m.Joints[j].Calibrated {
				worst = max(worst, e)
			}
		}
		if r.Unsupported > 0.1 {
			t.Errorf("%s: unsupported %.2f (residual %v, %v)", lp.Name, r.Unsupported, r.Residual, r.ResidualMoment)
		}
		t.Logf("%s: worst %s %.2f", lp.Name, m.Joints[r.Worst].Name, r.WorstEffort)
	}
	near(t, "the hardest position's effort", worst, 1/liftDynamics, 1e-6)
	if m.Lift != FemaleLift {
		t.Errorf("default woman lifts %.1f kg, want %d", m.Lift, FemaleLift)
	}
	strong := testModel(t, Options{Macro: mh.DefaultFemale(), Lift: 2 * FemaleLift})
	if strong.Scale <= m.Scale {
		t.Errorf("twice the lift scales strength %.3f, not more than %.3f", strong.Scale, m.Scale)
	}
	man := mh.DefaultFemale()
	man.Gender = 1
	if l := DefaultLift(man); math.Abs(l-MaleLift) > 1e-9 {
		t.Errorf("default man lifts %.1f kg", l)
	}
	if dump := os.Getenv("BIOMECH_LIFT_ANIM"); dump != "" {
		writeLift(t, m, poses, dump)
	}
}

// writeLift writes the lift's positions as an animation, a key each 30
// frames, to look at in the viewer.
func writeLift(t *testing.T, m *Model, poses []LiftPose, path string) {
	s := m.skel
	a := anim.New("lift positions", 30*len(poses))
	for i, lp := range poses {
		k := anim.KeyFrom(s, m.lim, 30*i, anim.Groups, lp.Pose, lp.Offset)
		k.Motion = anim.MotionStop
		a.Insert(k)
	}
	if err := a.Save(path); err != nil {
		t.Fatal(err)
	}
}

// TestLoad: a load held is pushed up by the floor too, and works the
// arms and back more.
func TestLoad(t *testing.T) {
	m := testModel(t, Options{Macro: mh.DefaultFemale()})
	s := m.skel
	pose := mh.Pose{}
	m.lim.SetAngles(pose, s.Bone("lowerarm01.L"), 60, 0, 0)
	m.lim.SetAngles(pose, s.Bone("lowerarm01.R"), 60, 0, 0)
	load := []Load{{Mass: 20, Hands: BothHands}}
	pose, off := m.Stand(pose, load)
	g := m.Solve(pose, off)
	free := m.Dynamics(g, g, g, 1.0/30, nil)
	held := m.Dynamics(g, g, g, 1.0/30, load)
	var up float64
	for _, c := range held.Contacts {
		up += c.Force[1]
	}
	w := (m.Mass + 20) * 9.81
	near(t, "the floor's push with the load", up, w, 0.01*w)
	if held.Unsupported > 0.05 {
		t.Errorf("unsupported %.3f holding the load, stood for it", held.Unsupported)
	}
	for j, jt := range m.Joints {
		switch jt.Name {
		case "forearm.L", "forearm.R", "abdomen":
			if held.Effort[j] <= free.Effort[j]+0.05 {
				t.Errorf("%s: effort %.2f holding 20 kg, %.2f without", jt.Name, held.Effort[j], free.Effort[j])
			}
		}
	}
	one := m.Dynamics(g, g, g, 1.0/30, []Load{{Mass: 20, Hands: LeftHand}})
	l, r := 0, 0
	for j, jt := range m.Joints {
		switch jt.Name {
		case "forearm.L":
			l = j
		case "forearm.R":
			r = j
		}
	}
	if one.Effort[l] <= one.Effort[r] {
		t.Errorf("a load in the left hand: left elbow %.2f, right %.2f", one.Effort[l], one.Effort[r])
	}
}

// TestSymmetry: a pose the same on both sides takes the same effort of
// each side's joints, about each axis.
func TestSymmetry(t *testing.T) {
	m := testModel(t, Options{Macro: mh.DefaultFemale()})
	s := m.skel
	pose := mh.Pose{}
	for _, side := range []string{".L", ".R"} {
		m.lim.SetAngles(pose, s.Bone("upperarm01"+side), 30, 40, 20)
		m.lim.SetAngles(pose, s.Bone("lowerarm01"+side), 70, 0, 0)
		m.lim.SetAngles(pose, s.Bone("wrist"+side), 20, 10, 0)
		m.lim.SetAngles(pose, s.Bone("upperleg01"+side), 30, -10, 10)
		m.lim.SetAngles(pose, s.Bone("lowerleg01"+side), 40, 0, 0)
	}
	pose, off := m.Stand(pose, nil)
	g := m.Solve(pose, off)
	r := m.Dynamics(g, g, g, 1.0/30, []Load{{Mass: 10}})
	for j, jt := range m.Joints {
		if len(jt.Name) < 2 || jt.Name[len(jt.Name)-2:] != ".L" {
			continue
		}
		k := slicesIndexJoint(m.Joints, jt.Name[:len(jt.Name)-2]+".R")
		a, b := m.JointTorque(j, r.Torque[j], g), m.JointTorque(k, r.Torque[k], g)
		for x := range 3 {
			if math.Abs(a[x]-b[x]) > 0.02*(1+math.Abs(a[x])) {
				t.Errorf("%s about axis %d: %.3f N·m on the left, %.3f on the right", jt.Name[:len(jt.Name)-2], x, a[x], b[x])
			}
		}
		near(t, jt.Name+" effort, left less right", r.Effort[j]-r.Effort[k], 0, 0.01)
	}
}

func slicesIndexJoint(js []Joint, name string) int {
	for i, j := range js {
		if j.Name == name {
			return i
		}
	}
	return -1
}

var (
	presetOnce sync.Once
	presetMods *mh.Modifiers
	presetErr  error
)

// presetModel is the model of a body morphed by the modifier values vals,
// as the viewer's presets make it (Gender 0 is its default woman), with
// its macro values.
func presetModel(t *testing.T, vals mh.Values, lift float64) *Model {
	t.Helper()
	testModel(t, Options{Macro: mh.DefaultFemale()})
	presetOnce.Do(func() {
		var d string
		if d, presetErr = mh.FindDataDir(); presetErr == nil {
			presetMods, presetErr = mh.LoadModifiers(d)
		}
	})
	if presetErr != nil {
		t.Skip(presetErr)
	}
	verts, err := model.Morph(presetMods.Targets(vals))
	if err != nil {
		t.Fatal(err)
	}
	s := model.Skeleton
	joints := s.JointPositions(verts)
	m, err := New(s, model.Base, verts[:model.BodyVerts], joints, s.Limits(joints), Options{Macro: presetMods.Macro(vals), Lift: lift})
	if err != nil {
		t.Fatal(err)
	}
	return m
}
