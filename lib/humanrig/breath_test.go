package humanrig

import (
	"math"
	"testing"

	"github.com/ahmedtd/vmath/vec3"
)

// TestExertion: standing she stays rested; walking tires her a little,
// running a lot, and she breathes faster for it; resting, she recovers
// more slowly than she tired.
func TestExertion(t *testing.T) {
	exertAfter := func(pace float64, to vec3.T, secs float64) *Rig {
		r := testRig(t, 0)
		r.SetPace(pace)
		if to.Norm() > 0 {
			r.MoveTo(to)
		}
		r.Focus(vec3.T{0, 1.5, 200})
		run(r, secs)
		return r
	}
	idle := exertAfter(0, vec3.T{}, 20).Breath()
	walk := exertAfter(0, vec3.T{0, 0, 40}, 20).Breath()
	r := exertAfter(math.Inf(1), vec3.T{0, 0, 80}, 20)
	ran := r.Breath()
	t.Logf("exertion: idle %.2f, walking %.2f, running %.2f", idle.Exertion, walk.Exertion, ran.Exertion)
	if idle.Exertion > 0.05 {
		t.Errorf("standing, exertion %.2f, want near 0", idle.Exertion)
	}
	if walk.Exertion < 0.15 || walk.Exertion > 0.35 {
		t.Errorf("walking, exertion %.2f, want about a quarter", walk.Exertion)
	}
	if ran.Exertion < 0.85 {
		t.Errorf("running, exertion %.2f, want near 1", ran.Exertion)
	}
	if !(idle.Rate < walk.Rate && walk.Rate < ran.Rate) {
		t.Errorf("breath rates %.2f, %.2f, %.2f standing, walking and running: want rising", idle.Rate, walk.Rate, ran.Rate)
	}
	// Stopped, after as long as it took to tire her to most of the way,
	// she has recovered less.
	r.Stop()
	run(r, 8)
	if e := r.Breath().Exertion; e < 0.5*ran.Exertion {
		t.Errorf("8 s after stopping, exertion %.2f from %.2f, want recovering slowly", e, ran.Exertion)
	}
}

// TestBreathMoves: each breath raises her shoulders, more breathing
// hard than at rest; breathing hard she opens her mouth, and at rest
// she doesn't.
func TestBreathMoves(t *testing.T) {
	// How much higher the breath puts her shoulder than the motions
	// alone do, at most, and how far it opens her jaw.
	sweep := func(exert float64) (rise, jaw float64) {
		var rs [2]*Rig
		for k := range rs {
			rs[k] = testRig(t, 0)
			rs[k].Tuning.ExertFall = math.Inf(1) // she stays as exerted
			rs[k].SetExertion(exert)
		}
		rs[1].Tuning.BreathChest, rs[1].Tuning.BreathShoulders, rs[1].Tuning.BreathJaw = 0, 0, 0
		s, joints := rs[0].body.Skeleton, rs[0].body.Joints
		sh := s.Bone("shoulder01.L")
		for range int(5 / dt) {
			var y [2]float64
			for k, r := range rs {
				pose, off := r.Step(dt)
				g := s.Solve(joints, pose)
				y[k] = vec3.AddVV(g[sh].Apply(joints[s.Bones[sh].HeadJoint]), off)[1]
				if k == 0 {
					if q, ok := pose[r.breath.jaw]; ok {
						jaw = max(jaw, math.Acos(clamp((q[0]+q[4]+q[8]-1)/2, -1, 1)))
					}
				}
			}
			rise = max(rise, y[0]-y[1])
		}
		return rise, jaw
	}
	restRise, restJaw := sweep(0)
	hardRise, hardJaw := sweep(1)
	t.Logf("shoulders rise %.1f mm at rest, %.1f mm spent; jaw %.1f°, %.1f°", restRise*1000, hardRise*1000, degOf(restJaw), degOf(hardJaw))
	if restRise < 0.001 || hardRise < 2*restRise {
		t.Errorf("shoulders rise %.1f mm at rest and %.1f mm spent, want a little and more than twice that", restRise*1000, hardRise*1000)
	}
	if restJaw > 0.5*deg || hardJaw < 4*deg {
		t.Errorf("jaw open %.1f° at rest and %.1f° spent, want shut and open", degOf(restJaw), degOf(hardJaw))
	}
}
