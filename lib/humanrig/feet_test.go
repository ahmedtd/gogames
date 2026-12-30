package humanrig

import (
	"math"
	"testing"

	"github.com/ahmedtd/vmath/vec3"
)

// slide runs rig r for secs, calling each before every step, and is how
// far the planted feet's balls slid on the floor, all told, and the most
// a leg fell short of its held foot.
func slide(r *Rig, secs float64, each func(t float64)) (slid, short float64) {
	s, joints := r.body.Skeleton, r.body.Joints
	var last [2]vec3.T
	var was [2]bool
	for k := range int(math.Round(secs / dt)) {
		if each != nil {
			each(float64(k) * dt)
		}
		pose, off := r.Step(dt)
		g := s.Solve(joints, pose)
		planted, _ := r.plantedFeet()
		for i, f := range r.feet {
			b := r.toWorld(vec3.AddVV(g[f.ball].Apply(joints[s.Bones[f.ball].HeadJoint]), off))
			b[1] = 0
			on := planted[i] && f.step < 0
			if on && was[i] {
				slid += vec3.SubVV(b, last[i]).Norm()
			}
			if on && f.planted {
				short = max(short, vec3.SubVV(b, f.hold).Norm())
			}
			last[i], was[i] = b, on
		}
	}
	return slid, short
}

// TestFeetStay: going ahead, turning as it goes, strafing, setting out
// and stopping, and turning on the spot, the planted feet barely slide,
// where the motions alone slide them a meter or more.
func TestFeetStay(t *testing.T) {
	for _, c := range []struct {
		name       string
		secs, most float64 // the most the feet may slide, all told (m)
		move       *vec3.T
		focus      vec3.T
	}{
		{"walk", 4, 0.08, &vec3.T{0, 0, 4}, vec3.T{0, 1.5, 10}},
		{"walk-turn", 5, 0.08, &vec3.T{3, 0, 1}, vec3.T{6, 1.5, 2}},
		{"strafe", 4, 0.04, &vec3.T{2, 0, 0}, vec3.T{0, 1.5, 5}},
		{"start-stop", 5, 0.06, &vec3.T{0, 0, 1}, vec3.T{0, 1.5, 10}},
		{"turn-spot", 3, 0.08, nil, vec3.T{0, 1.5, -3}},
	} {
		var slid [2]float64
		for k, lock := range []bool{false, true} {
			r := testRig(t, 0)
			r.Tuning.LockFeet = lock
			if c.move != nil {
				r.MoveTo(*c.move)
			}
			r.Focus(c.focus)
			var short float64
			slid[k], short = slide(r, c.secs, nil)
			if lock && short > 0.005 {
				t.Errorf("%s: a leg fell %.3f m short of its foot", c.name, short)
			}
		}
		t.Logf("%-10s slid %.3f m held, %.3f m not", c.name, slid[1], slid[0])
		if slid[1] > c.most || slid[1] > 0.1*slid[0] {
			t.Errorf("%s: the planted feet slid %.3f m (%.3f m not held), want under %.3f m", c.name, slid[1], slid[0], c.most)
		}
	}
}

// countSteps runs rig r for secs, calling each before every step, and
// is the steps the feet took, in order, failing if both step at once.
func countSteps(t *testing.T, r *Rig, secs float64, each func(t float64)) []int {
	t.Helper()
	var steps []int
	var was [2]bool
	for k := range int(math.Round(secs / dt)) {
		if each != nil {
			each(float64(k) * dt)
		}
		r.Step(dt)
		fs := r.Feet()
		for i, f := range fs {
			if f.Stepping && !was[i] {
				steps = append(steps, i)
			}
			was[i] = f.Stepping
		}
		if fs[0].Stepping && fs[1].Stepping {
			t.Fatal("both feet are stepping at once")
		}
	}
	return steps
}

// TestTurnSteps: turning about on the spot, the feet take a few large
// steps in turn, into the turn, and end planted near where the idle puts
// them, facing the focus.
func TestTurnSteps(t *testing.T) {
	r := testRig(t, 0)
	r.Focus(vec3.T{0, 1.5, -3})
	steps := countSteps(t, r, 3, nil)
	t.Logf("steps %v, heading %.0f°", steps, degOf(r.Heading()))
	if len(steps) < 2 || len(steps) > 4 {
		t.Errorf("%d steps to turn about, want 2 to 4", len(steps))
	}
	for k := 1; k < len(steps); k++ {
		if steps[k] == steps[k-1] {
			t.Errorf("steps %v: a foot stepped twice running", steps)
		}
	}
	if e := math.Abs(wrap(r.Heading() - math.Pi)); e > r.Tuning.Faced {
		t.Errorf("heading %.0f°, want 180°", degOf(r.Heading()))
	}
	tn := r.Tuning
	for i, f := range r.Feet() {
		if !f.Planted || f.Stepping || f.Off.Norm() > tn.StepAfter*tn.StepDist || math.Abs(f.Yaw) > tn.StepAfter*tn.StepTurn {
			t.Errorf("foot %d ends %+v, want planted near where the idle puts it", i, f)
		}
	}
}

// TestFollowSteps: following a focus round her, she steps round in a
// few large steps a turn, not many small ones.
func TestFollowSteps(t *testing.T) {
	r := testRig(t, 0)
	const rate = 45 * deg
	steps := countSteps(t, r, 2*math.Pi/rate, func(tt float64) {
		r.Focus(vec3.T{3 * math.Sin(rate*tt), 1.5, 3 * math.Cos(rate*tt)})
	})
	t.Logf("%d steps following the focus round", len(steps))
	if len(steps) < 4 || len(steps) > 10 {
		t.Errorf("%d steps following the focus round, want 4 to 10", len(steps))
	}
}

// TestStartPhase: setting out, the stock gaits start at the double
// support before the leading foot lifts.
func TestStartPhase(t *testing.T) {
	testRig(t, 0)
	for _, c := range []struct {
		lead int
		want float64
	}{{0, 0.5}, {1, 0}} {
		for g, m := range motions.Gaits {
			if got := startPhase(m, c.lead); got != c.want {
				t.Errorf("%s leading with foot %d: start phase %.3f, want %.3f", Gait(g), c.lead, got, c.want)
			}
		}
	}
}
