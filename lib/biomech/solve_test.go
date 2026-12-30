package biomech

import (
	"math"
	"testing"

	"github.com/ahmedtd/gogames/lib/anim"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/vec3"
)

// key is a key for groups with joint angles (A, B, twist) by bone name.
func key(frame int, groups []string, motion anim.Motion, joints map[string][3]float64) anim.Key {
	k := anim.Key{Frame: frame, Groups: groups, Motion: motion}
	for n, a := range joints {
		if k.Joints == nil {
			k.Joints = map[string]anim.Angles{}
		}
		k.Joints[n] = anim.Angles{A: a[0], B: a[1], Twist: a[2]}
	}
	return k
}

// solve solves a, after checking it.
func solve(t *testing.T, m *Model, a *anim.Animation, o SolveOptions) *Solution {
	t.Helper()
	if err := a.Check(m.skel, m.lim); err != nil {
		t.Fatal(err)
	}
	if o.Workers == 0 {
		o.Workers = 4
	}
	return m.SolveAnimation(a, o)
}

// interpolated is a's interpolation's dynamics (a solve stopped before
// its first step), with the contacts the solve proposes.
func interpolated(t *testing.T, m *Model, a *anim.Animation) *Solution {
	return solve(t, m, a, SolveOptions{Stop: func() bool { return true }})
}

// delta is the solve's correction at frame to joint j's axis, degrees.
func (s *Solution) delta(frame, j, axis int) float64 {
	return s.Delta[frame][s.lay.first[j]+axis] / deg
}

func (m *Model) joint(name string) int {
	for j, jt := range m.Joints {
		if jt.Name == name {
			return j
		}
	}
	return -1
}

// TestSolveStill: a body standing still stays as it is.
func TestSolveStill(t *testing.T) {
	m := testModel(t, Options{Macro: mh.DefaultFemale()})
	a := anim.New("still", 30)
	a.Keys = []anim.Key{key(0, anim.Groups, anim.MotionStop, nil)}
	s := solve(t, m, a, SolveOptions{})
	if !s.Converged {
		t.Errorf("not converged after %d steps", s.Iterations)
	}
	for f, d := range s.Delta {
		for i, v := range d {
			lim := 1.5 * deg
			if i < 3 {
				lim = 0.01
			}
			if math.Abs(v) > lim {
				t.Errorf("frame %d DOF %d moved %.4g", f, i, v)
			}
		}
	}
	for f, r := range s.Results {
		if r.Worse() > 0.3 {
			t.Errorf("frame %d: effort %.2f standing still", f, r.Worse())
		}
	}
	for fi := range 2 {
		for f, p := range s.Planted[fi] {
			if !p {
				t.Errorf("foot %d not planted at frame %d", fi, f)
			}
		}
	}
}

// carry raises both arms forward with a heavy load in the hands: the
// interpolation, standing as it was, tips forward.
func carry(load float64) *anim.Animation {
	a := anim.New("carry", 46)
	out := map[string][3]float64{"upperarm01.L": {0, 90, 0}, "upperarm01.R": {0, 90, 0}, "lowerarm01.L": {-30, 0, 0}, "lowerarm01.R": {-30, 0, 0}}
	arms := []string{"arm.L", "arm.R"}
	a.Keys = []anim.Key{
		key(0, anim.Groups, anim.MotionStop, nil),
		key(30, arms, anim.MotionStop, out),
		key(45, arms, anim.MotionStop, out),
	}
	a.Loads = []anim.Held{{Mass: load, Hands: anim.HandsBoth, From: 0, To: 45}}
	return a
}

// TestSolveBalance: the solve leans the body back to balance what its
// hands hold, where the interpolation would need a push from nowhere,
// and still hits the keys; the hold between two Stop keys holds.
func TestSolveBalance(t *testing.T) {
	m := testModel(t, Options{Macro: mh.DefaultFemale()})
	a := carry(30)
	in := interpolated(t, m, a)
	s := solve(t, m, a, SolveOptions{})
	worst := func(s *Solution) (u float64) {
		for _, r := range s.Results {
			u = max(u, r.Unsupported)
		}
		return u
	}
	if u := worst(in); u < 0.5 {
		t.Fatalf("the interpolation is unsupported by only %.2f", u)
	}
	if u, ui := worst(s), worst(in); u > 0.2*ui {
		t.Errorf("solved, unsupported by %.2f; interpolated, %.2f", u, ui)
	}
	if s.Delta[30][4] > -0.02 {
		t.Errorf("root pitch %.1f°, want a lean back", s.Delta[30][4]/deg)
	}
	for i, ms := range s.Misses {
		if ms.Degrees > 2.5 {
			t.Errorf("key at %d missed by %.2f° (joint %d)", a.Keys[i].Frame, ms.Degrees, ms.Joint)
		}
	}
	// The arms only key places nothing in the world.
	if s.Misses[1].Centimetres != 0 {
		t.Errorf("an arms key misses by %.1f cm", s.Misses[1].Centimetres)
	}
	for _, name := range []string{"upperarm.L", "upperarm.R"} {
		j := m.joint(name)
		for f := 31; f < 45; f++ {
			for ax := range 3 {
				if d := s.delta(f, j, ax); math.Abs(d) > 1 {
					t.Errorf("%s axis %d sags %.2f° in the hold at frame %d", name, ax, d, f)
				}
			}
		}
	}
}

// TestSolveExact: an exact key is hit exactly; a soft one is missed more
// than a stiff one.
func TestSolveExact(t *testing.T) {
	m := testModel(t, Options{Macro: mh.DefaultFemale()})
	a := carry(30)
	a.Keys[0].Exact = true
	s := solve(t, m, a, SolveOptions{})
	for i, v := range s.Delta[0] {
		if v != 0 {
			t.Errorf("exact key: DOF %d moved %.3g", i, v)
		}
	}
	if s.Misses[0].Degrees != 0 || s.Misses[0].Centimetres != 0 {
		t.Errorf("exact key missed by %+v", s.Misses[0])
	}
	stiff := solve(t, m, carry(30), SolveOptions{})
	a = carry(30)
	a.Keys[0].Stiffness = 0.02
	soft := solve(t, m, a, SolveOptions{})
	if soft.Misses[0].Degrees <= stiff.Misses[0].Degrees {
		t.Errorf("a soft key missed by %.2f°, a stiff one by %.2f°", soft.Misses[0].Degrees, stiff.Misses[0].Degrees)
	}
}

// TestSolveLimp: an arm gone limp falls, needing no torque, and its keys
// are ignored; before it goes limp, it holds.
func TestSolveLimp(t *testing.T) {
	m := testModel(t, Options{Macro: mh.DefaultFemale()})
	a := anim.New("limp", 46)
	raised := map[string][3]float64{"upperarm01.R": {80, 0, 0}}
	a.Keys = []anim.Key{key(0, anim.Groups, anim.MotionStop, raised), key(45, anim.Groups, anim.MotionStop, raised)}
	a.Limp = []anim.Limp{{Group: "arm.R", Strength: 0, From: 10, To: 45}}
	s := solve(t, m, a, SolveOptions{})
	j := m.joint("upperarm.R")
	for f := range 8 {
		if d := s.delta(f, j, 0); math.Abs(d) > 2 {
			t.Errorf("frame %d: the arm moved %.1f° before going limp", f, d)
		}
	}
	if d := s.delta(25, j, 0); d > -90 {
		t.Errorf("the limp arm fell only %.1f° by frame 25", -d)
	}
	for f := 12; f < 46; f++ {
		// Its torque: at full strength, the effort it takes.
		tau := s.Results[f].Torque[j]
		g := m.Solve(s.Pose(float64(f)))
		if e := m.Effort(j, tau, g); e > 0.05 {
			t.Errorf("frame %d: the limp shoulder gives %.0f%% of its full", f, 100*e)
		}
	}
}

// TestSolveLoop: a loop's solve runs on smoothly across its seam, and a
// solve started from an earlier one's takes fewer steps.
func TestSolveLoop(t *testing.T) {
	m := testModel(t, Options{Macro: mh.DefaultFemale()})
	a := anim.New("sway", 60)
	a.Loops = true
	arms := []string{"arm.L", "arm.R"}
	a.Keys = []anim.Key{
		key(0, arms, "", map[string][3]float64{"upperarm01.L": {0, 60, 0}, "upperarm01.R": {0, -20, 0}}),
		key(30, arms, "", map[string][3]float64{"upperarm01.L": {0, -20, 0}, "upperarm01.R": {0, 60, 0}}),
	}
	s := solve(t, m, a, SolveOptions{})
	n := len(s.Delta)
	for i := range s.Delta[0] {
		seam := math.Abs(s.Delta[0][i] - s.Delta[n-1][i])
		step := 0.0
		for f := 1; f < n; f++ {
			step = max(step, math.Abs(s.Delta[f][i]-s.Delta[f-1][i]))
		}
		if seam > 1.5*step+1e-6 {
			t.Errorf("DOF %d jumps %.3g across the seam, at most %.3g elsewhere", i, seam, step)
		}
	}
	a.Keys[1].Joints["upperarm01.R"] = anim.Angles{B: 70}
	warm := solve(t, m, a, SolveOptions{Prev: s})
	cold := solve(t, m, a, SolveOptions{})
	if warm.Iterations >= cold.Iterations {
		t.Errorf("from the earlier solve, %d steps; from the interpolation, %d", warm.Iterations, cold.Iterations)
	}
	if warm.Cost > 1.05*cold.Cost {
		t.Errorf("from the earlier solve, cost %.3f; from the interpolation, %.3f", warm.Cost, cold.Cost)
	}
}

// TestSolveStop: a solve stopped at once gives the interpolation and its
// dynamics.
func TestSolveStop(t *testing.T) {
	m := testModel(t, Options{Macro: mh.DefaultFemale()})
	s := interpolated(t, m, carry(10))
	if s.Iterations != 0 || len(s.Results) != 46 {
		t.Fatalf("%d steps, %d frames", s.Iterations, len(s.Results))
	}
	for f, d := range s.Delta {
		for i, v := range d {
			if v != 0 {
				t.Fatalf("frame %d DOF %d: %g", f, i, v)
			}
		}
	}
	pose, off := s.Pose(30)
	want, root := anim.Bind(carry(10), m.skel, m.lim).Sample(30)
	if off != vec3.T(root.Pos) {
		t.Errorf("offset %v, want %v", off, root.Pos)
	}
	for b, r := range want {
		got := pose[b]
		for k := range r {
			if math.Abs(r[k]-got[k]) > 1e-9 {
				t.Errorf("bone %d off the interpolation: %v, want %v", b, got, r)
				break
			}
		}
	}
}

// TestProposeContacts: a foot lifted at a key isn't planted there or
// on the way; the other stays planted.
func TestProposeContacts(t *testing.T) {
	m := testModel(t, Options{Macro: mh.DefaultFemale()})
	a := anim.New("step", 31)
	a.Keys = []anim.Key{
		key(0, anim.Groups, anim.MotionStop, nil),
		key(15, []string{"leg.L"}, "", map[string][3]float64{"upperleg01.L": {50, 0, 0}, "lowerleg01.L": {80, 0, 0}}),
		key(30, anim.Groups, anim.MotionStop, nil),
	}
	pl := ProposeContacts(m, a, anim.Bind(a, m.skel, m.lim))
	for f := range 31 {
		if !pl[1][f] {
			t.Errorf("right foot not planted at frame %d", f)
		}
		up := f > 0 && f < 30
		if pl[0][f] == up {
			t.Errorf("left foot planted %v at frame %d", pl[0][f], f)
		}
	}
}
