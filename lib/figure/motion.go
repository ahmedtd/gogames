package figure

import (
	"fmt"
	"math"

	"github.com/ahmedtd/gogames/lib/anim"
	"github.com/ahmedtd/gogames/lib/biomech"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/gogames/lib/vmath/mat33"
	"github.com/ahmedtd/gogames/lib/vmath/quat"
)

// Motion is an animation as one body moves through it (a bake, bound to
// the skeleton): a pose at any time, blended between its frames.
type Motion struct {
	Name  string
	Rate  float64
	Loops bool
	bones []int
	turns [][]quat.T // by frame, then by bones
	place []mh.V3
}

// MotionOf binds bake b to skeleton s.
func MotionOf(s *mh.Skeleton, b *anim.Bake) (*Motion, error) {
	m := &Motion{Name: b.Name, Rate: b.Rate, Loops: b.Loops}
	for _, n := range b.Bones {
		i := s.Bone(n)
		if i < 0 {
			return nil, fmt.Errorf("bake %s: no bone %q", b.Name, n)
		}
		m.bones = append(m.bones, i)
	}
	for _, f := range b.Frames {
		ts := make([]quat.T, len(f.Turns))
		for i, q := range f.Turns {
			ts[i] = quat.Normalize(quat.T(q))
		}
		m.turns = append(m.turns, ts)
		m.place = append(m.place, mh.V3(f.Place))
	}
	return m, nil
}

// Seconds is the motion's length: to its last frame, or for a loop
// round to its first again.
func (m *Motion) Seconds() float64 {
	n := len(m.turns)
	if m.Loops {
		return float64(n) / m.Rate
	}
	return float64(n-1) / m.Rate
}

// At is the pose and the body's offset from its rest place at t seconds
// in: between frames, each bone's turn and the offset blend; a loop
// wraps round, and otherwise the ends hold.
func (m *Motion) At(t float64) (mh.Pose, mh.V3) {
	n := len(m.turns)
	f := t * m.Rate
	var i0, i1 int
	var u float64
	if m.Loops {
		f = math.Mod(f, float64(n))
		if f < 0 {
			f += float64(n)
		}
		i0 = int(math.Floor(f))
		i1, u = (i0+1)%n, f-float64(i0)
	} else {
		f = min(max(f, 0), float64(n-1))
		i0 = int(math.Floor(f))
		i1, u = min(i0+1, n-1), f-float64(i0)
	}
	pose := make(mh.Pose, len(m.bones))
	for k, b := range m.bones {
		pose[b] = toM3(nlerp(m.turns[i0][k], m.turns[i1][k], u))
	}
	a, c := m.place[i0], m.place[i1]
	return pose, a.Add(c.Sub(a).Scale(u))
}

// BlendPoses is a blended a fraction w of the way to b, with each
// one's offset: a bone posed in only one turns from rest in the other.
func BlendPoses(a mh.Pose, ap mh.V3, b mh.Pose, bp mh.V3, w float64) (mh.Pose, mh.V3) {
	out := make(mh.Pose, max(len(a), len(b)))
	id := quat.Identity()
	of := func(p mh.Pose, bone int) quat.T {
		if r, ok := p[bone]; ok {
			return fromM3(r)
		}
		return id
	}
	for bone := range a {
		out[bone] = toM3(nlerp(of(a, bone), of(b, bone), w))
	}
	for bone := range b {
		if _, ok := a[bone]; !ok {
			out[bone] = toM3(nlerp(id, of(b, bone), w))
		}
	}
	return out, ap.Add(bp.Sub(ap).Scale(w))
}

// nlerp blends quaternion a a fraction u of the way to b, the short way
// round.
func nlerp(a, b quat.T, u float64) quat.T {
	if quat.Dot(a, b) < 0 {
		b = quat.T{-b[0], -b[1], -b[2], -b[3]}
	}
	return quat.Normalize(quat.T{a[0] + u*(b[0]-a[0]), a[1] + u*(b[1]-a[1]), a[2] + u*(b[2]-a[2]), a[3] + u*(b[3]-a[3])})
}

func toM3(q quat.T) mh.M3   { return mh.M3(quat.Mat33(q)) }
func fromM3(r mh.M3) quat.T { return quat.FromMat33(mat33.T(r)) }

// Player plays motions one after another, fading each into the next.
type Player struct {
	cur, prev     *Motion
	t, prevT      float64
	fade, fadeFor float64
}

// Play starts m from its start, the motion playing until now fading out
// over fade seconds.
func (p *Player) Play(m *Motion, fade float64) {
	if p.cur != nil && fade > 0 {
		p.prev, p.prevT = p.cur, p.t
		p.fade, p.fadeFor = 0, fade
	} else {
		p.prev = nil
	}
	p.cur, p.t = m, 0
}

// Swap replaces the motion playing with m at the same time into it (a
// solve of it finished, say), fading over fade seconds.
func (p *Player) Swap(m *Motion, fade float64) {
	t := p.t
	p.Play(m, fade)
	p.t = t
	if p.prev != nil {
		p.prevT = t
	}
}

// Motion is the motion playing, and Time how far into it.
func (p *Player) Motion() *Motion { return p.cur }
func (p *Player) Time() float64   { return p.t }

// Done reports whether the motion playing has played through: a loop
// at the end of a round.
func (p *Player) Done() bool { return p.cur == nil || p.t >= p.cur.Seconds() }

// Step moves the playback on dt seconds.
func (p *Player) Step(dt float64) {
	p.t += dt
	if p.prev != nil {
		p.prevT += dt
		p.fade += dt
		if p.fade >= p.fadeFor {
			p.prev = nil
		}
	}
}

// Pose is the pose and offset now: the motion playing's, faded in from
// the last's. Nothing playing is the rest pose.
func (p *Player) Pose() (mh.Pose, mh.V3) {
	if p.cur == nil {
		return mh.Pose{}, mh.V3{}
	}
	pose, place := p.cur.At(p.t)
	if p.prev == nil {
		return pose, place
	}
	pp, ppl := p.prev.At(p.prevT)
	w := p.fade / p.fadeFor
	return BlendPoses(pp, ppl, pose, place, w*w*(3-2*w))
}

// Mechanism is the figure's body as lib/biomech's model, for solving
// motions; it is made on first call.
func (f *Figure) Mechanism() (*biomech.Model, error) {
	f.mechOnce.Do(func() {
		m := f.a.Model
		f.mech, f.mechErr = biomech.New(m.Skeleton, m.Base, f.rest[:m.BodyVerts], f.joints, f.limits,
			biomech.Options{Macro: f.a.Mods.Macro(f.body), Lift: biomech.Lift(f.a.Mods, f.body)})
	})
	return f.mech, f.mechErr
}

// SolveMotion solves animation a for the figure's body (seconds; safe
// beside Step, on another goroutine), as a bake. With o.Stop always
// true, it is the keys' interpolation, at once.
func (f *Figure) SolveMotion(a *anim.Animation, o biomech.SolveOptions) (*anim.Bake, error) {
	if err := a.Check(f.Skeleton(), f.limits); err != nil {
		return nil, fmt.Errorf("%s: %w", a.Name, err)
	}
	m, err := f.Mechanism()
	if err != nil {
		return nil, err
	}
	return m.Bake(a, m.SolveAnimation(a, o), f.body), nil
}

// Interpolated is animation a's keys' interpolation, unsolved, as a
// motion: something to play while a solve runs.
func (f *Figure) Interpolated(a *anim.Animation) (*Motion, error) {
	b, err := f.SolveMotion(a, biomech.SolveOptions{Stop: func() bool { return true }})
	if err != nil {
		return nil, err
	}
	return MotionOf(f.Skeleton(), b)
}

// Fits reports whether bake b is of animation a as it is, solved for
// the figure's body.
func (f *Figure) Fits(b *anim.Bake, a *anim.Animation) bool {
	return b.Of == a.Fingerprint() && SameBody(f.a.Mods, f.body, b.Body)
}

// SameBody reports whether body values a and b make the same body for
// motion: every modifier, and the Strength slider, alike (the skin's
// tone doesn't move anything).
func SameBody(mods *mh.Modifiers, a, b mh.Values) bool {
	same := func(m *mh.Modifier) bool { return math.Abs(a.Value(m)-b.Value(m)) < 1e-9 }
	for i := range mods.List {
		if !same(&mods.List[i]) {
			return false
		}
	}
	return same(&biomech.StrengthSlider)
}

// Posed is the bone transforms of a pose with the body offset by place
// (a motion's), for Step.
func (f *Figure) Posed(pose mh.Pose, place mh.V3) []mh.Affine {
	g := f.Solve(pose)
	for i := range g {
		g[i].T = g[i].T.Add(place)
	}
	return g
}
