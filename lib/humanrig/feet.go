package humanrig

import (
	"fmt"
	"math"

	"github.com/ahmedtd/gogames/lib/figure"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// The feet. The motions say when each foot is planted (their
// animations' contacts), and a planted foot stays where it was put: the
// motions alone would slide it, as the body turns over it, as the gaits
// blend, and as the stride shortens at low speed. A held foot is the
// motion's foot moved on the floor and turned about the up axis, its
// height and its roll still the motion's, and the leg reaching it by IK.
// It may pivot only so far, and stretch only so far, before it slides;
// standing, a foot left too far from where the idle would put it takes a
// step there instead.

// foot is one foot's state.
type foot struct {
	leg     mh.Limb
	ball    int // a bone whose head is the ball of the foot
	planted bool
	hold    vec3.T  // where a planted foot's ball is held, on the floor
	holdYaw float64 // and the yaw its ball is held at from the ankle
	off     vec3.T  // the ball's place from the motion's, on the floor
	yaw     float64 // the foot's turn from the motion's, about up
	step    float64 // time into a step, or -1
	stepOff vec3.T  // off and yaw when the step began
	stepYaw float64
	lift    float64 // the foot's height above the motion's, stepping
}

// Foot is how the last step placed a foot: whether it is planted (held
// where it is), whether it is stepping, and how far it is from where the
// motions alone put it, on the floor and turned about up.
type Foot struct {
	Planted, Stepping bool
	Off               vec3.T
	Yaw               float64
}

// Feet are the feet as the last step placed them: left, then right.
func (r *Rig) Feet() [2]Foot {
	var out [2]Foot
	for i, f := range r.feet {
		out[i] = Foot{Planted: f.planted, Stepping: f.step >= 0, Off: f.off, Yaw: f.yaw}
	}
	return out
}

// newFeet finds the legs and the balls of the feet.
func (r *Rig) newFeet() error {
	s := r.body.Skeleton
	limbs := s.Limbs()
	for i, side := range []string{"L", "R"} {
		f := &r.feet[i]
		f.leg = limbs["leg."+side]
		f.ball = s.Bone("toe3-1." + side)
		f.step = -1
		if f.leg.Upper < 0 || f.leg.Lower < 0 || f.leg.End < 0 || f.ball < 0 {
			return fmt.Errorf("humanrig: the skeleton has no %s leg and foot", side)
		}
	}
	return nil
}

// toWorld is model point m in the world.
func (r *Rig) toWorld(m vec3.T) vec3.T {
	pl := r.Place()
	return vec3.AddVV(mat33.MulMV(pl.R, vec3.SubVV(m, vec3.T{0, r.body.Ground, 0})), pl.T)
}

// plantedFeet is which feet the motions have planted now: the gait's
// (the heavier of the two blended, and the run's for a walk mostly
// running) while going, the idle's standing.
func (r *Rig) plantedFeet() (feet [2]bool, standing bool) {
	b := &r.blend
	if b.Idle > 0.9 {
		if p, ok := r.motions.Idle.Planted(r.idleT); ok {
			return p, true
		}
		return [2]bool{true, true}, true
	}
	g := Walk
	for k := range numGaits {
		if b.Gaits[k] > b.Gaits[g] {
			g = Gait(k)
		}
	}
	m := r.motions.Gaits[g]
	if g == Walk && b.Run > 0.5 {
		m = r.motions.Run
	}
	p, _ := m.Planted(r.phase * m.Seconds())
	return p, false
}

// plant holds the planted feet on pose, steps them standing, and reaches
// each leg for its foot.
func (r *Rig) plant(pose mh.Pose, off vec3.T, dt float64) {
	tn := &r.Tuning
	if !tn.LockFeet {
		for i := range r.feet {
			f := &r.feet[i]
			f.planted, f.off, f.yaw, f.step, f.lift = false, vec3.T{}, 0, -1, 0
		}
		r.stepped = -1
		return
	}
	s, joints := r.body.Skeleton, r.body.Joints
	g := s.Solve(joints, pose)
	at := func(b int) vec3.T { return r.toWorld(vec3.AddVV(g[b].Apply(joints[s.Bones[b].HeadJoint]), off)) }
	flat := func(v vec3.T) vec3.T { return vec3.T{v[0], 0, v[2]} }
	planted, standing := r.plantedFeet()

	var ball, ankle [2]vec3.T
	var yaw [2]float64
	// ahead is where a step of foot i lands, from the motion's foot: where
	// the idle will put it once the body has turned the rest of the way
	// (at most StepLead), about where the body stands.
	rest := clamp(wrap(r.want-r.heading), -tn.StepLead, tn.StepLead)
	turnRest := mh.AxisAngle(vec3.T{0, 1, 0}, rest)
	ahead := func(i int) (vec3.T, float64) {
		from := flat(vec3.SubVV(ball[i], r.pos))
		return vec3.SubVV(mat33.MulMV(turnRest, from), from), rest
	}
	for i := range r.feet {
		f := &r.feet[i]
		ball[i], ankle[i] = at(f.ball), at(f.leg.End)
		// The yaw of the foot's side, which stays level as it pitches.
		yaw[i] = yawOf(mat33.MulMV(r.Place().R, mat33.MulMV(g[f.leg.End].R, vec3.T{1, 0, 0})))
		switch {
		case f.step >= 0:
			// A step goes on till it lands, whatever the motions say.
			f.step += dt
			u := min(f.step/tn.StepTime, 1)
			e := u * u * (3 - 2*u)
			lead, rest := ahead(i)
			f.off, f.yaw = vec3.AddVV(vec3.MulVS(f.stepOff, 1-e), vec3.MulVS(lead, e)), f.stepYaw*(1-e)+rest*e
			f.lift = tn.StepHeight * math.Sin(math.Pi*u)
			if u >= 1 {
				f.step, f.lift = -1, 0
				f.planted = false // held afresh where it landed, next Step
			}
		case planted[i]:
			if !f.planted {
				f.planted = true
				f.hold = flat(vec3.AddVV(ball[i], f.off))
				f.holdYaw = yaw[i] + f.yaw
			}
			f.off = vec3.SubVV(f.hold, flat(ball[i]))
			f.yaw = wrap(f.holdYaw - yaw[i])
			// Past its pivot and its stretch, it slides.
			if math.Abs(f.yaw) > tn.Pivot {
				f.yaw = math.Copysign(tn.Pivot, f.yaw)
				f.holdYaw = yaw[i] + f.yaw
			}
			if l := f.off.Norm(); l > tn.Slide {
				f.off = vec3.MulVS(f.off, tn.Slide/l)
				f.hold = vec3.AddVV(flat(ball[i]), f.off)
			}
		default:
			// In the air it comes to the motion's foot.
			f.planted = false
			k := math.Exp(-dt / tn.SwingTime)
			f.off, f.yaw = vec3.MulVS(f.off, k), f.yaw*k
		}
	}

	// Standing, the foot furthest from where a step would put it steps
	// there, then the other after it if it is far off too.
	need := func(f *foot) float64 {
		i := 0
		if f == &r.feet[1] {
			i = 1
		}
		far := func(off vec3.T, yaw float64) float64 {
			return max(vec3.SubVV(f.off, off).Norm()/tn.StepDist, math.Abs(wrap(f.yaw-yaw))/tn.StepTurn)
		}
		// Near where the idle puts it now, or where a step would put it
		// (having stepped ahead into the turn), it is fine.
		lead, rest := ahead(i)
		return min(far(vec3.T{}, 0), far(lead, rest))
	}
	if standing && r.feet[0].step < 0 && r.feet[1].step < 0 {
		i := 0
		if need(&r.feet[1]) > need(&r.feet[0]) {
			i = 1
		}
		if n := need(&r.feet[i]); n > 1 || (r.stepped == 1-i && n > tn.StepAfter) {
			f := &r.feet[i]
			f.step, f.stepOff, f.stepYaw, f.planted = 0, f.off, f.yaw, false
			r.stepped = i
		} else if r.stepped >= 0 && need(&r.feet[1-r.stepped]) <= tn.StepAfter {
			r.stepped = -1
		}
	}

	// Reach each leg for its foot.
	for i := range r.feet {
		f := &r.feet[i]
		if f.off.Norm() < 1e-5 && math.Abs(f.yaw) < 1e-5 && f.lift == 0 {
			continue
		}
		turn := mh.AxisAngle(vec3.T{0, 1, 0}, f.yaw)
		to := vec3.AddVV(vec3.AddVV(vec3.AddVV(ball[i], f.off), vec3.T{0, f.lift, 0}), mat33.MulMV(turn, vec3.SubVV(ankle[i], ball[i])))
		footR := mat33.MulMM(turn, g[f.leg.End].R)
		s.SolveLimb(joints, pose, nil, f.leg, vec3.SubVV(r.toModel(to), off), false)
		g2 := s.Solve(joints, pose)
		pose[f.leg.End] = mat33.MulMM(mat33.Transpose(g2[s.Bones[f.leg.End].Parent].R), footR)
		// A held foot the leg can't reach slides to where it reaches.
		if f.planted {
			g2 = s.Solve(joints, pose)
			got := r.toWorld(vec3.AddVV(g2[f.ball].Apply(joints[s.Bones[f.ball].HeadJoint]), off))
			if d := flat(vec3.SubVV(vec3.AddVV(ball[i], f.off), got)); d.Norm() > 0.002 {
				f.hold, f.off = vec3.SubVV(f.hold, d), vec3.SubVV(f.off, d)
			}
		}
	}
}

// startPhase is where in gait m's round to set out from a stand, foot
// lead stepping first: the start of the double support before it lifts
// (0 if the contacts are not known).
func startPhase(m *figure.Motion, lead int) float64 {
	feet := m.Feet
	n := len(feet[0])
	both := func(f int) bool { f = (f%n + n) % n; return feet[0][f] && feet[1][f] }
	for f := range n {
		if feet[lead][f] && !feet[lead][(f+1)%n] && both(f) {
			for k := 0; k < n && both(f-1); k++ {
				f--
			}
			return float64((f%n+n)%n) / float64(n)
		}
	}
	return 0
}
