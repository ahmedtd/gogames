package humanrig

import (
	"fmt"
	"math"

	"github.com/ahmedtd/gogames/lib/figure"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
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
	hold    mh.V3   // where a planted foot's ball is held, on the floor
	holdYaw float64 // and the yaw its ball is held at from the ankle
	off     mh.V3   // the ball's place from the motion's, on the floor
	yaw     float64 // the foot's turn from the motion's, about up
	step    float64 // time into a step, or -1
	stepOff mh.V3   // off and yaw when the step began
	stepYaw float64
	lift    float64 // the foot's height above the motion's, stepping
}

// Foot is how the last step placed a foot: whether it is planted (held
// where it is), whether it is stepping, and how far it is from where the
// motions alone put it, on the floor and turned about up.
type Foot struct {
	Planted, Stepping bool
	Off               mh.V3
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
func (r *Rig) toWorld(m mh.V3) mh.V3 {
	pl := r.Place()
	return pl.R.MulV(m.Sub(mh.V3{0, r.body.Ground, 0})).Add(pl.T)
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
func (r *Rig) plant(pose mh.Pose, off mh.V3, dt float64) {
	tn := &r.Tuning
	if !tn.LockFeet {
		for i := range r.feet {
			f := &r.feet[i]
			f.planted, f.off, f.yaw, f.step, f.lift = false, mh.V3{}, 0, -1, 0
		}
		r.stepped = -1
		return
	}
	s, joints := r.body.Skeleton, r.body.Joints
	g := s.Solve(joints, pose)
	at := func(b int) mh.V3 { return r.toWorld(g[b].Apply(joints[s.Bones[b].HeadJoint]).Add(off)) }
	flat := func(v mh.V3) mh.V3 { return mh.V3{v[0], 0, v[2]} }
	planted, standing := r.plantedFeet()

	var ball, ankle [2]mh.V3
	var yaw [2]float64
	// ahead is where a step of foot i lands, from the motion's foot: where
	// the idle will put it once the body has turned the rest of the way
	// (at most StepLead), about where the body stands.
	rest := clamp(wrap(r.want-r.heading), -tn.StepLead, tn.StepLead)
	turnRest := mh.AxisAngle(mh.V3{0, 1, 0}, rest)
	ahead := func(i int) (mh.V3, float64) {
		from := flat(ball[i].Sub(r.pos))
		return turnRest.MulV(from).Sub(from), rest
	}
	for i := range r.feet {
		f := &r.feet[i]
		ball[i], ankle[i] = at(f.ball), at(f.leg.End)
		// The yaw of the foot's side, which stays level as it pitches.
		yaw[i] = yawOf(r.Place().R.MulV(g[f.leg.End].R.MulV(mh.V3{1, 0, 0})))
		switch {
		case f.step >= 0:
			// A step goes on till it lands, whatever the motions say.
			f.step += dt
			u := min(f.step/tn.StepTime, 1)
			e := u * u * (3 - 2*u)
			lead, rest := ahead(i)
			f.off, f.yaw = f.stepOff.Scale(1-e).Add(lead.Scale(e)), f.stepYaw*(1-e)+rest*e
			f.lift = tn.StepHeight * math.Sin(math.Pi*u)
			if u >= 1 {
				f.step, f.lift = -1, 0
				f.planted = false // held afresh where it landed, next Step
			}
		case planted[i]:
			if !f.planted {
				f.planted = true
				f.hold = flat(ball[i].Add(f.off))
				f.holdYaw = yaw[i] + f.yaw
			}
			f.off = f.hold.Sub(flat(ball[i]))
			f.yaw = wrap(f.holdYaw - yaw[i])
			// Past its pivot and its stretch, it slides.
			if math.Abs(f.yaw) > tn.Pivot {
				f.yaw = math.Copysign(tn.Pivot, f.yaw)
				f.holdYaw = yaw[i] + f.yaw
			}
			if l := f.off.Len(); l > tn.Slide {
				f.off = f.off.Scale(tn.Slide / l)
				f.hold = flat(ball[i]).Add(f.off)
			}
		default:
			// In the air it comes to the motion's foot.
			f.planted = false
			k := math.Exp(-dt / tn.SwingTime)
			f.off, f.yaw = f.off.Scale(k), f.yaw*k
		}
	}

	// Standing, the foot furthest from where a step would put it steps
	// there, then the other after it if it is far off too.
	need := func(f *foot) float64 {
		i := 0
		if f == &r.feet[1] {
			i = 1
		}
		far := func(off mh.V3, yaw float64) float64 {
			return max(f.off.Sub(off).Len()/tn.StepDist, math.Abs(wrap(f.yaw-yaw))/tn.StepTurn)
		}
		// Near where the idle puts it now, or where a step would put it
		// (having stepped ahead into the turn), it is fine.
		lead, rest := ahead(i)
		return min(far(mh.V3{}, 0), far(lead, rest))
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
		if f.off.Len() < 1e-5 && math.Abs(f.yaw) < 1e-5 && f.lift == 0 {
			continue
		}
		turn := mh.AxisAngle(mh.V3{0, 1, 0}, f.yaw)
		to := ball[i].Add(f.off).Add(mh.V3{0, f.lift, 0}).Add(turn.MulV(ankle[i].Sub(ball[i])))
		footR := turn.Mul(g[f.leg.End].R)
		s.SolveLimb(joints, pose, nil, f.leg, r.toModel(to).Sub(off), false)
		g2 := s.Solve(joints, pose)
		pose[f.leg.End] = g2[s.Bones[f.leg.End].Parent].R.Transpose().Mul(footR)
		// A held foot the leg can't reach slides to where it reaches.
		if f.planted {
			g2 = s.Solve(joints, pose)
			got := r.toWorld(g2[f.ball].Apply(joints[s.Bones[f.ball].HeadJoint]).Add(off))
			if d := flat(ball[i].Add(f.off).Sub(got)); d.Len() > 0.002 {
				f.hold, f.off = f.hold.Sub(d), f.off.Sub(d)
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
