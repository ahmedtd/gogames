package humanrig

import (
	"math"
	"testing"

	"github.com/ahmedtd/vmath/vec3"
)

// TestRuns: at full pace she runs, at the run's speed, the walk blended
// all the way into the run; she slows back through the walk to stop at
// the target; and her planted feet barely slide.
func TestRuns(t *testing.T) {
	var slid [2]float64
	for k, lock := range []bool{false, true} {
		r := testRig(t, 0)
		r.Tuning.LockFeet = lock
		r.SetPace(math.Inf(1))
		r.MoveTo(vec3.T{0, 0, 12})
		r.Focus(vec3.T{0, 1.5, 30})
		var top, run float64
		slid[k], _ = slide(r, 9, func(float64) {
			top, run = max(top, r.Velocity().Norm()), max(run, r.Blend().Run)
		})
		if !lock {
			continue
		}
		if vr := r.runSpeed(); top < 0.97*vr || top > 1.01*vr {
			t.Errorf("top speed %.2f m/s, want the run's %.2f", top, vr)
		}
		if run < 0.99 {
			t.Errorf("the walk ran at most %.2f, want all the way", run)
		}
		if d := vec3.SubVV(r.Position(), vec3.T{0, 0, 12}).Norm(); r.Moving() || d > r.Tuning.Arrive {
			t.Errorf("ended %.2f m from the target (moving %v)", d, r.Moving())
		}
		if b := r.Blend(); b.Idle < 0.99 || b.Run > 0 {
			t.Errorf("ended blended %+v, want the idle", b)
		}
	}
	t.Logf("slid %.3f m held, %.3f m not", slid[1], slid[0])
	if slid[1] > 0.1 || slid[1] > 0.1*slid[0] {
		t.Errorf("the planted feet slid %.3f m running (%.3f m not held), want under 0.1 m", slid[1], slid[0])
	}
}

// TestPace: the pace sets the walk's speed, and only going ahead runs:
// strafing and backing up go no faster than their own gaits.
func TestPace(t *testing.T) {
	for _, c := range []struct {
		name  string
		pace  float64
		focus vec3.T
		gait  Gait
	}{
		{"slow", 0.6, vec3.T{0, 1.5, 30}, Walk},
		{"strafe", math.Inf(1), vec3.T{-100, 1.5, 12}, StrafeLeft},
		{"back", math.Inf(1), vec3.T{0, 1.5, -10}, WalkBack},
	} {
		r := testRig(t, 0)
		r.SetPace(c.pace)
		r.MoveTo(vec3.T{0, 0, 12})
		r.Focus(c.focus)
		var top, run float64
		for range int(4 / dt) {
			r.Step(dt)
			top, run = max(top, r.Velocity().Norm()), max(run, r.Blend().Run)
		}
		want := min(c.pace, r.speed(c.gait))
		if g := r.Blend().Gait; g != c.gait {
			t.Errorf("%s: going by %s, want %s", c.name, g, c.gait)
		}
		if top > want*1.01 || top < want*0.95 || run > 0 {
			t.Errorf("%s: top speed %.2f m/s running %.2f, want %.2f walking", c.name, top, run, want)
		}
	}
}
