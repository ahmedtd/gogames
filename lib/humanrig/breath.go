package humanrig

import (
	"fmt"
	"math"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// Breathing. How hard she has been working is her exertion, from 0 at
// rest to 1 spent: it rises towards her effort, how fast the motions
// turn her limbs and spine (so running counts, and so would any other
// busy motion), and falls back more slowly once she rests. She breathes
// faster and deeper the more exerted she is. Each breath lifts the
// chest (the upper spine arching back and the breasts riding out with
// it) and the shoulders (the clavicles), and breathing hard she opens
// her mouth.

// breath is the rig's breathing state.
type breath struct {
	active             []int // the bones whose turning is effort
	chest              [2]int
	breasts, clavicles [2]int
	jaw                int

	last     mh.Pose // the motion pose at the last step
	activity float64 // how fast active bones turn, smoothed (rad/s)
	exert    float64
	phase    float64 // in the breath, from the start of an inhale
	value    float64 // how full the lungs are, 0 to 1
}

// Breath is how she breathes at the last step: her exertion (0 to 1),
// her activity (how fast the motions turn her limbs, rad/s), her rate
// (breaths a second), and how full her lungs are (0 to 1).
type Breath struct {
	Exertion, Activity, Rate, Fill float64
}

// Breath is how she breathed at the last step.
func (r *Rig) Breath() Breath {
	b := &r.breath
	return Breath{Exertion: b.exert, Activity: b.activity, Rate: r.breathRate(), Fill: b.value}
}

// SetExertion sets her exertion (0 to 1), as if she had been working
// that hard.
func (r *Rig) SetExertion(e float64) { r.breath.exert = clamp(e, 0, 1) }

func (r *Rig) newBreath() error {
	s := r.body.Skeleton
	b := &r.breath
	for _, n := range []string{
		"spine01", "spine02", "spine03", "spine04", "spine05",
		"upperleg01.L", "upperleg01.R", "lowerleg01.L", "lowerleg01.R",
		"upperarm01.L", "upperarm01.R", "lowerarm01.L", "lowerarm01.R",
	} {
		i := s.Bone(n)
		if i < 0 {
			return fmt.Errorf("humanrig: the skeleton has no bone %q", n)
		}
		b.active = append(b.active, i)
	}
	for k, n := range [][2]string{{"spine02", "spine01"}, {"breast.L", "breast.R"}, {"clavicle.L", "clavicle.R"}} {
		for i := range 2 {
			bone := s.Bone(n[i])
			if bone < 0 {
				return fmt.Errorf("humanrig: the skeleton has no bone %q", n[i])
			}
			[]*[2]int{&b.chest, &b.breasts, &b.clavicles}[k][i] = bone
		}
	}
	if b.jaw = s.Bone("jaw"); b.jaw < 0 {
		return fmt.Errorf("humanrig: the skeleton has no bone %q", "jaw")
	}
	return nil
}

// breathRate is how many breaths a second she takes, by her exertion.
func (r *Rig) breathRate() float64 {
	tn := &r.Tuning
	return tn.BreathRest + (tn.BreathHard-tn.BreathRest)*r.breath.exert
}

// exertion follows her effort from the motion pose, before the rig's
// own turns are put on it.
func (r *Rig) exertion(pose mh.Pose, dt float64) {
	tn := &r.Tuning
	b := &r.breath
	if b.last != nil && dt > 0 {
		var sum float64
		for _, i := range b.active {
			p, ok0 := b.last[i]
			q, ok1 := pose[i]
			if !ok0 {
				p = mat33.Identity()
			}
			if !ok1 {
				q = mat33.Identity()
			}
			d := mat33.MulMM(mat33.Transpose(p), q)
			sum += math.Acos(clamp((d[0]+d[4]+d[8]-1)/2, -1, 1))
		}
		speed := sum / float64(len(b.active)) / dt
		b.activity += (speed - b.activity) * (1 - math.Exp(-dt/tn.ActivityTime))
	}
	b.last = make(mh.Pose, len(b.active))
	for _, i := range b.active {
		if q, ok := pose[i]; ok {
			b.last[i] = q
		}
	}
	// Effort grows faster than activity: walking is a quarter of
	// running's.
	effort := clamp(b.activity/tn.Activity, 0, 1)
	effort *= effort
	tau := tn.ExertFall
	if effort > b.exert {
		tau = tn.ExertRise
	}
	b.exert += (effort - b.exert) * (1 - math.Exp(-dt/tau))
}

// breathe puts the breath on pose.
func (r *Rig) breathe(pose mh.Pose, dt float64) {
	tn := &r.Tuning
	b := &r.breath
	e := b.exert
	b.phase = math.Mod(b.phase+r.breathRate()*dt, 1)
	// Inhaling takes a smaller share of the breath at rest, about half
	// breathing hard.
	in := tn.Inhale + (0.5-tn.Inhale)*e
	ease := func(u float64) float64 { return u * u * (3 - 2*u) }
	if b.phase < in {
		b.value = ease(b.phase / in)
	} else {
		b.value = 1 - ease((b.phase-in)/(1-in))
	}
	depth := tn.BreathDepth + (1-tn.BreathDepth)*e
	v := b.value * depth

	s, joints := r.body.Skeleton, r.body.Joints
	g := s.Solve(joints, pose)
	side := func(bone int) vec3.T { return mat33.MulMV(g[s.Bones[bone].Parent].R, vec3.T{1, 0, 0}) }
	fwd := func(bone int) vec3.T { return mat33.MulMV(g[s.Bones[bone].Parent].R, vec3.T{0, 0, 1}) }
	// The chest arches back (up is about the left-to-right the other
	// way), and the breasts ride out with it.
	for _, c := range b.chest {
		s.Rotate(joints, pose, c, side(c), -0.5*tn.BreathChest*v)
	}
	for _, c := range b.breasts {
		s.Rotate(joints, pose, c, side(c), 0.5*tn.BreathChest*v)
	}
	// The shoulders rise, the left about forward and the right the
	// other way.
	for i, c := range b.clavicles {
		sign := 1.0
		if i == 1 {
			sign = -1
		}
		s.Rotate(joints, pose, c, fwd(c), sign*tn.BreathShoulders*v)
	}
	// Breathing hard she opens her mouth, wider as she breathes in.
	if open := clamp((e-tn.JawFrom)/(1-tn.JawFrom), 0, 1); open > 0 {
		s.Rotate(joints, pose, b.jaw, side(b.jaw), tn.BreathJaw*open*(0.4+0.6*b.value))
	}
}
