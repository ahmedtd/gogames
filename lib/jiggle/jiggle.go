// Package jiggle swings soft-tissue bones (the breasts and buttocks) after
// the body's motion, on top of an animation or a ragdoll.
//
// Each jiggle bone's tail is a point mass on a damped spring that pulls it
// toward where the animation puts the tail. The point stays at the bone's
// length from the bone's head, within a cone around the animated
// direction, and the bone turns about its head to point at it. Because
// the spring and its damping act on the point's motion relative to the
// animated tail, a body moving steadily carries the tissue along, and only
// changes of motion (a step, a hit, a fall) set it swinging.
//
// The rest shape already hangs under gravity, so gravity acts only as far
// as the body has turned from upright: a body lying on its back lets the
// breasts sag toward its sides and head, and an upright one doesn't move
// them.
package jiggle

import (
	"math"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// Spring is how one jiggle bone moves.
type Spring struct {
	// Frequency (Hz) is how fast the tissue swings back and forth.
	Frequency float64
	// DampingRatio is how quickly the swinging dies away: 1 settles
	// without overshooting, 0.2 swings several times.
	DampingRatio float64
	// MaxSwing (radians) bounds how far the bone turns from where the
	// animation points it.
	MaxSwing float64
	// Sag scales how far gravity pulls the tissue when the body turns from
	// upright: 0 ignores it, 1 is a point mass on the spring.
	Sag float64
}

// Breast returns a breast's spring for a body's breast size and firmness
// (MakeHuman's macro values, 0 to 1, 0.5 average): firmer breasts swing
// faster, less far and settle sooner, and bigger ones sag more.
func Breast(size, firmness float64) Spring {
	size, firmness = clamp01(size), clamp01(firmness)
	return Spring{
		Frequency:    1.6 + 2.0*firmness,
		DampingRatio: 0.12 + 0.2*firmness,
		MaxSwing:     (35 - 15*firmness) * math.Pi / 180,
		Sag:          0.6 + 0.8*size,
	}
}

// Glute returns a buttock's spring for a body's weight and muscle
// (MakeHuman's macro values, 0 to 1, 0.5 average): fat makes it swing
// slower and further, muscle firms it up.
func Glute(weight, muscle float64) Spring {
	weight, muscle = clamp01(weight), clamp01(muscle)
	firm := clamp01(0.5 + 0.5*muscle - 0.6*(weight-0.5))
	return Spring{
		Frequency:    2.2 + 2.6*firm,
		DampingRatio: 0.2 + 0.2*firm,
		MaxSwing:     (25 - 12*firm) * math.Pi / 180,
		Sag:          0.3 + 0.5*(1-firm),
	}
}

func clamp01(x float64) float64 { return min(max(x, 0), 1) }

// Bone is one jiggle bone.
type Bone struct {
	// Index is the bone's index in the skeleton.
	Index int
	Spring
}

// Bones returns the breast and glute bones of a skeleton with springs for
// the body's macro values.
func Bones(s *mh.Skeleton, m mh.Macro) []Bone {
	var out []Bone
	for _, side := range []string{"L", "R"} {
		if b := s.Bone("breast." + side); b >= 0 {
			out = append(out, Bone{Index: b, Spring: Breast(m.BreastSize, m.BreastFirmness)})
		}
		if b := s.Bone("glute." + side); b >= 0 {
			out = append(out, Bone{Index: b, Spring: Glute(m.Weight, m.Muscle)})
		}
	}
	return out
}

// Gravity is the default gravity, in the model's frame (y up), in m/s².
var Gravity = vec3.T{0, -9.81, 0}

// maxSubstep (s) bounds the integration step: the stiffest springs swing
// at a few hertz, so this keeps the integration accurate.
const maxSubstep = 1.0 / 480

// Sim swings a body's jiggle bones.
type Sim struct {
	skel  *mh.Skeleton
	bones []bone
	// Gravity is in the model's frame; it defaults to Gravity.
	Gravity vec3.T
	started bool
}

type bone struct {
	Bone
	restHead, restTail vec3.T
	length             float64
	// head and tail are the animated head and tail at the last step, and
	// vTail the tail's velocity; pos and vel the simulated tail.
	head, tail, vTail, pos, vel vec3.T
}

// New makes a simulation of the given bones. joints are the rest-pose
// joint positions of the body's shape.
func New(s *mh.Skeleton, joints []vec3.T, bones []Bone) *Sim {
	sim := &Sim{skel: s, Gravity: Gravity}
	for _, b := range bones {
		sb := s.Bones[b.Index]
		h, t := joints[sb.HeadJoint], joints[sb.TailJoint]
		sim.bones = append(sim.bones, bone{Bone: b, restHead: h, restTail: t, length: vec3.SubVV(t, h).Norm()})
	}
	return sim
}

// Reset puts the tissue at rest where the next Step's transforms put it:
// call it when the body jumps rather than moves, such as on a pose change.
func (s *Sim) Reset() { s.started = false }

// Step advances the tissue by dt seconds, following the animated bone
// transforms g (from Skeleton.Solve or a ragdoll), and turns the jiggle
// bones, and the bones below them, in g to match.
func (s *Sim) Step(g []mh.Affine, dt float64) {
	if !s.started || dt <= 0 {
		for i := range s.bones {
			b := &s.bones[i]
			b.head, b.tail = g[b.Index].Apply(b.restHead), g[b.Index].Apply(b.restTail)
			b.pos, b.vel, b.vTail = b.tail, vec3.T{}, vec3.T{}
		}
		s.started = true
		return
	}
	n := max(1, int(math.Ceil(dt/maxSubstep)))
	h := dt / float64(n)
	for i := range s.bones {
		b := &s.bones[i]
		head1, tail1 := g[b.Index].Apply(b.restHead), g[b.Index].Apply(b.restTail)
		// The pull of gravity beyond what the rest shape already holds:
		// gravity less the rest pose's gravity turned with the bone.
		sag := vec3.MulVS(vec3.SubVV(s.Gravity, mat33.MulMV(g[b.Index].R, s.Gravity)), b.Sag)
		w := 2 * math.Pi * b.Frequency
		vHead, vTail := vec3.MulVS(vec3.SubVV(head1, b.head), 1/dt), vec3.MulVS(vec3.SubVV(tail1, b.tail), 1/dt)
		for k := 1; k <= n; k++ {
			// Semi-implicit Euler on the spring, relative to the animated
			// tail at the substep's start; then the constraints at its
			// end.
			tail0 := lerp(b.tail, tail1, float64(k-1)/float64(n))
			acc := vec3.AddVV(vec3.AddVV(vec3.MulVS(vec3.SubVV(tail0, b.pos), w*w), vec3.MulVS(vec3.SubVV(vTail, b.vel), 2*b.DampingRatio*w)), sag)
			b.vel = vec3.AddVV(b.vel, vec3.MulVS(acc, h))
			b.pos = vec3.AddVV(b.pos, vec3.MulVS(b.vel, h))
			f := float64(k) / float64(n)
			b.constrain(lerp(b.head, head1, f), lerp(b.tail, tail1, f), vHead, vTail)
		}
		b.head, b.tail, b.vTail = head1, tail1, vTail
	}
	s.apply(g)
}

// Moving reports whether any tissue is away from where the animation puts
// it, or moving relative to it, by more than a fraction of a millimeter
// (per second).
func (s *Sim) Moving() bool {
	for _, b := range s.bones {
		if vec3.SubVV(b.pos, b.tail).Norm() > 1e-4 || vec3.SubVV(b.vel, b.vTail).Norm() > 1e-3 {
			return true
		}
	}
	return false
}

// constrain keeps the tail at the bone's length from the head, within the
// swing cone around the animated direction, and takes out the velocity
// that would leave either.
func (b *bone) constrain(head, tail, vHead, vTail vec3.T) {
	d := vec3.SubVV(b.pos, head)
	l := d.Norm()
	if l < 1e-12 {
		b.pos, b.vel = tail, vTail
		return
	}
	u := vec3.MulVS(d, 1/l)
	axis := vec3.Normalize(vec3.SubVV(tail, head))
	if c := vec3.IProd(u, axis); c < math.Cos(b.MaxSwing) {
		// Onto the cone's edge, in the plane of the axis and the tail.
		side := vec3.SubVV(u, vec3.MulVS(axis, c))
		if sl := side.Norm(); sl > 1e-12 {
			side = vec3.MulVS(side, 1/sl)
		} else {
			side = perpendicular(axis)
		}
		u = vec3.AddVV(vec3.MulVS(axis, math.Cos(b.MaxSwing)), vec3.MulVS(side, math.Sin(b.MaxSwing)))
		// Out of the cone moves the tail along its outward normal: stop
		// that, relative to the animated tail.
		out := vec3.SubVV(vec3.MulVS(side, math.Cos(b.MaxSwing)), vec3.MulVS(axis, math.Sin(b.MaxSwing)))
		if vo := vec3.IProd(vec3.SubVV(b.vel, vTail), out); vo > 0 {
			b.vel = vec3.SubVV(b.vel, vec3.MulVS(out, vo))
		}
	}
	b.pos = vec3.AddVV(head, vec3.MulVS(u, b.length))
	// No stretching: only the head's motion along the bone.
	b.vel = vec3.SubVV(b.vel, vec3.MulVS(u, vec3.IProd(vec3.SubVV(b.vel, vHead), u)))
}

// apply turns each jiggle bone about its head from the animated direction
// to the simulated one, and carries the bones below it along.
func (s *Sim) apply(g []mh.Affine) {
	delta := map[int]mh.Affine{}
	for i := range s.bones {
		b := &s.bones[i]
		r := mh.RotationBetween(vec3.SubVV(b.tail, b.head), vec3.SubVV(b.pos, b.head))
		delta[b.Index] = mh.RotateAbout(r, b.head)
	}
	// Bones are ordered parents first, so a parent's turn is known before
	// its children's.
	for i, sb := range s.skel.Bones {
		own, isJiggle := delta[i]
		inherited, fromParent := mh.Affine{}, false
		if sb.Parent >= 0 {
			inherited, fromParent = delta[sb.Parent]
		}
		switch {
		case fromParent && isJiggle:
			// Its own swing was found from the animated transforms, so
			// it comes before the parent's.
			delta[i] = own.Then(inherited)
		case fromParent:
			delta[i] = inherited
		case !isJiggle:
			continue
		}
		g[i] = g[i].Then(delta[i])
	}
}

func lerp(a, b vec3.T, f float64) vec3.T { return vec3.AddVV(a, vec3.MulVS(vec3.SubVV(b, a), f)) }

func perpendicular(a vec3.T) vec3.T {
	if math.Abs(a[0]) < 0.9 {
		return vec3.Normalize(vec3.CProd(a, vec3.T{1, 0, 0}))
	}
	return vec3.Normalize(vec3.CProd(a, vec3.T{0, 1, 0}))
}
