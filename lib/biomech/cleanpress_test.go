package biomech

import (
	"maps"
	"math"
	"os"
	"testing"

	"github.com/ahmedtd/gogames/lib/anim"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/vec3"
)

// cleanKeys are the stock clean and press's keys: angles in degrees by
// bone name (both sides for a name without .L or .R), each stood on the
// floor balanced with the bar (Stand) and its hips spread so the feet
// keep one stance.
var cleanKeys = []struct {
	frame  int
	motion anim.Motion
	joints map[string][3]float64
}{
	// At the bar, the bar at the shins.
	{0, anim.MotionStop, map[string][3]float64{
		"upperleg01": {112, 0, 0}, "lowerleg01": {95, 0, 0},
		"upperarm01": {-40, 60, 0}, "lowerarm01": {-35, 0, 0}, "neck01": {-20, 0, 0},
	}},
	// The bar past the knees.
	{24, "", map[string][3]float64{
		"upperleg01": {75, 0, 0}, "lowerleg01": {30, 0, 0},
		"upperarm01": {-40, 45, 0}, "lowerarm01": {-35, 0, 0}, "neck01": {-15, 0, 0},
	}},
	// Standing tall, the bar at the hips.
	{36, anim.MotionPass, map[string][3]float64{
		"upperleg01": {-5, 0, 0}, "lowerleg01": {3, 0, 0},
		"upperarm01": {-40, 10, 0}, "lowerarm01": {-35, 0, 0}, "clavicle": {15, 0, 0},
	}},
	// The high pull: elbows up and out, the bar close up the chest, the
	// body starting down under it.
	{43, "", map[string][3]float64{
		"upperleg01": {20, 0, 0}, "lowerleg01": {25, 0, 0},
		"upperarm01": {65, 25, 0}, "lowerarm01": {100, 0, 0}, "clavicle": {15, 0, 0},
	}},
	// Under the bar: caught on the shoulders in a quarter squat.
	{50, "", map[string][3]float64{
		"upperleg01": {45, 0, 0}, "lowerleg01": {60, 0, 0},
		"upperarm01": {0, 85, -40}, "lowerarm01": {115, 0, 0}, "wrist": {-60, 0, 0},
	}},
	// Stood up, the bar at the shoulders.
	{70, anim.MotionStop, map[string][3]float64{
		"upperleg01": {8, 0, 0}, "lowerleg01": {10, 0, 0},
		"upperarm01": {0, 85, -40}, "lowerarm01": {115, 0, 0}, "wrist": {-60, 0, 0},
	}},
	// Pressing: the bar past the face.
	{95, "", map[string][3]float64{
		"upperleg01": {4, 0, 0}, "lowerleg01": {5, 0, 0}, "spine04": {-8, 0, 0},
		"upperarm01": {10, 120, -20}, "lowerarm01": {60, 0, 0}, "wrist": {-30, 0, 0},
	}},
	// Locked out overhead, and held.
	{115, anim.MotionStop, map[string][3]float64{
		"upperleg01": {0, 0, 0}, "spine04": {-6, 0, 0}, "spine02": {-8, 0, 0},
		"upperarm01": {25, 150, 0}, "lowerarm01": {-35, 0, 0},
	}},
	{135, anim.MotionStop, map[string][3]float64{
		"upperleg01": {0, 0, 0}, "spine04": {-6, 0, 0}, "spine02": {-8, 0, 0},
		"upperarm01": {25, 150, 0}, "lowerarm01": {-35, 0, 0},
	}},
}

// standSpread is the pose of joints (as specPose's) stood on the floor
// balanced holding loads (Stand), its hips spread (upperleg01's B) so the
// left foot is where it is at rest, as the stance of a motion stays.
func standSpread(t *testing.T, m *Model, joints map[string][3]float64, load []Load) (mh.Pose, vec3.T) {
	t.Helper()
	footX := func(g []mh.Affine) float64 { return g[m.Parts[m.FootL].Root].Apply(soleMiddle(m.Soles[m.FootL]))[0] }
	restX := footX(m.Solve(mh.Pose{}, vec3.T{}))
	at := func(spread float64) (mh.Pose, vec3.T) {
		j := maps.Clone(joints)
		h := j["upperleg01"]
		h[1] = spread
		j["upperleg01"] = h
		pose, err := m.specPose(j)
		if err != nil {
			t.Fatal(err)
		}
		return m.Stand(pose, load)
	}
	spread := bisect(func(b float64) float64 {
		pose, off := at(b)
		return footX(m.Solve(pose, off)) - restX
	}, [2]float64{-30, 25})
	return at(spread)
}

// cleanAndPress makes the stock clean and press for m's body, holding
// its Lift.
func cleanAndPress(t *testing.T, m *Model) *anim.Animation {
	t.Helper()
	load := []Load{{Mass: m.Lift, Hands: BothHands}}
	a := anim.New("clean and press", 136)
	for _, ck := range cleanKeys {
		pose, off := standSpread(t, m, ck.joints, load)
		k := anim.KeyFrom(m.skel, m.lim, ck.frame, anim.Groups, pose, off)
		k.Motion = ck.motion
		a.Insert(k)
	}
	a.Loads = []anim.Held{{Mass: math.Round(m.Lift), Hands: anim.HandsBoth, From: 0, To: a.Frames - 1}}
	return a
}

// TestCleanAndPress: the stock clean and press keeps its feet planted,
// and solved, holding the body's Lift, takes the body's all at its
// hardest frame (the calibration's liftDynamics). Its keys are stood for
// the viewer's default woman. Set BIOMECH_CLEAN_ANIM to a path to write
// the animation made from cleanKeys there.
func TestCleanAndPress(t *testing.T) {
	woman, man := mh.Values{"macrodetails/Gender": 0}, mh.Values{"macrodetails/Gender": 1}
	m := presetModel(t, woman, 0)
	if p := os.Getenv("BIOMECH_CLEAN_ANIM"); p != "" {
		if err := cleanAndPress(t, m).Save(p); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name string
		vals mh.Values
		lift float64
		tol  float64
		own  bool // keys stood for this body, not the stock file's
	}{
		{"the default woman", woman, 0, 0.03, false},
		// liftDynamics is fitted to the woman: other bodies' doing and
		// holding differ in their ratio by some percent (the man's lower
		// back has it easier, a strong woman's arms harder in the press).
		{"the default man", man, 0, 0.1, true},
		{"a woman twice as strong", woman, 2 * DefaultLift(presetMods.Macro(woman)), 0.1, false},
	}
	if testing.Short() {
		cases = cases[:1]
	}
	for _, c := range cases {
		m := presetModel(t, c.vals, c.lift)
		a, err := anim.Load("../../data/animations/clean-and-press.anim", m.skel, m.lim)
		if err != nil {
			t.Fatal(err)
		}
		if c.own {
			a = cleanAndPress(t, m)
		}
		a.Loads[0].Mass = m.Lift
		pl := ProposeContacts(m, a, anim.Bind(a, m.skel, m.lim))
		for fi := range 2 {
			for f, p := range pl[fi] {
				if !p {
					t.Fatalf("%s: foot %d not planted at frame %d", c.name, fi, f)
				}
			}
		}
		s := m.SolveAnimation(a, SolveOptions{})
		worst, wf, wj := 0.0, 0, ""
		for f, r := range s.Results {
			for j, e := range r.Effort {
				if m.Joints[j].Calibrated && e > worst {
					worst, wf, wj = e, f, m.Joints[j].Name
				}
			}
			if r.Unsupported > 0.1 {
				t.Errorf("%s: frame %d unsupported by %.2f", c.name, f, r.Unsupported)
			}
		}
		t.Logf("%s, %.0f kg: worst %.3f at frame %d (%s), %d steps", c.name, m.Lift, worst, wf, wj, s.Iterations)
		near(t, c.name+"'s hardest frame", worst, 1, c.tol)
	}
}
