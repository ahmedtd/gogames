package biomech

// The solve (docs/animation.md, step 3): the motion between an
// animation's keys that takes the least effort.
//
// The unknowns are a correction to the keys' interpolation at every
// frame: the root's place (offset, heading, pitch and roll) and each of
// the mechanism's 15 joints' angles (three for a ball joint, one for a
// hinge), 43 a frame. A spine part's correction is shared among its
// vertebrae, so it bends rather than kinks.
//
// The cost is a sum of squares, each frame's:
//   - the effort: each joint's torque over its peak, about each axis,
//     with any limp span's strength;
//   - the push from nowhere (Result.Unsupported), weighted heavily: the
//     body must move as the floor and its muscles can move it;
//   - a planted foot's (or hand's) sole points sliding or lifting, any
//     sole or palm point under the floor, and any joint leaving its
//     limits;
//
// Where nothing is planted the body is in flight: only the push from
// nowhere would move its centre of mass off a parabola, so the solve
// makes it fly as gravity says.
//
// and the motion's: a little smoothness (the correction's
// accelerations), each key's miss by its stiffness, a Stop key's speed,
// and a hold (two Stop keys with one pose) sagging between its keys. An
// exact key's joints aren't unknowns at its frame.
//
// It is solved by Levenberg and Marquardt's method. A frame's costs
// depend only on it and its neighbours, so the Jacobian (by finite
// differences, frames worked out in parallel) is banded, and so is each
// step's system, solved by a banded Cholesky factorization: a loop's
// wrap-around adds a few corner terms, solved round by conjugate
// gradients with the band as preconditioner.

import (
	"math"
	"runtime"
	"slices"
	"sync"

	"github.com/ahmedtd/gogames/lib/anim"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// The solve's weights and units: a residual of 1 costs as much as a
// joint at its all for a frame.
const (
	// supportWeight multiplies Result.Unsupported's parts (by
	// Settings.Support).
	supportWeight = 5
	// slipUnit is a planted sole point's slide in a frame (m) that
	// costs 1; floorUnit its depth under the floor.
	slipUnit  = 0.003
	floorUnit = 0.003
	// plantUnit is a planted foot's lowest point's height over the
	// floor (m) that costs 1: the solve brings a planted foot down to
	// it, where the floor can push on it.
	plantUnit = 0.01
	// limitUnit is a joint's angle past its limit (rad) that costs 1.
	limitUnit = 1 * deg
	// missAngle and missPlace are a key's miss that costs 1 at the
	// default stiffness: degrees of a joint, metres of the root's place.
	missAngle = 3 * deg
	missPlace = 0.03
	// stopAngle and stopPlace are the speed through a Stop key (per
	// frame) that costs 1.
	stopAngle = 0.5 * deg
	stopPlace = 0.005
	// smoothAngle and smoothPlace are the correction's acceleration
	// (rad/s², m/s²) that costs 1 (by Settings.Smoothness).
	smoothAngle = 100
	smoothPlace = 5
	// followAngle and followPlace are the departure from the keys'
	// interpolation, at any frame, that costs 1 (by Settings.Follow):
	// a light pull, so that what isn't keyed keeps its posture unless the
	// body has reason to change it, and doesn't sag to save a little
	// effort.
	followAngle = 20 * deg
	followPlace = 0.2
	// exactStop is an exact Stop key's stiffness against moving.
	exactStop = 100
	// fdStep is the finite differences' step (rad, m).
	fdStep = 1e-6
)

const deg = math.Pi / 180

// SolveOptions tune a solve.
type SolveOptions struct {
	// Workers work out the Jacobian; 0 means half the CPUs.
	Workers int
	// MaxIterations caps the steps; 0 means 40.
	MaxIterations int
	// Prev is a solve of an earlier version of the animation, to start
	// from: its corrections where its frames still are.
	Prev *Solution
	// Stop is asked between steps (and while working out the Jacobian);
	// true abandons the solve, which returns what it has.
	Stop func() bool
	// Progress is told of each step taken.
	Progress func(*Solution)
}

// Solution is a solved animation, for the body it was solved for.
type Solution struct {
	// Frames is the animation's length; Planted each limb's planted
	// frames (anim.Limbs' order), the animation's Contacts or proposed
	// from the keys (ProposeContacts); Flights the spans none is.
	Frames  int
	Planted [4][]bool
	Flights []Flight
	// Delta is each frame's correction to the interpolation, DOF values
	// each (see Pose).
	Delta [][]float64
	// Results are each frame's dynamics, solved.
	Results []Result
	// Misses are each key's miss, in the animation's key order.
	Misses []Miss
	// Worst is the worst frame (by Result.Worse) and WorstEffort its.
	Worst       int
	WorstEffort float64
	// Cost is the solve's cost, Iterations its steps, and Converged
	// whether it stopped for having nothing more to gain (not for its
	// iterations running out, or being stopped).
	Cost       float64
	Iterations int
	Converged  bool

	lay *layout
}

// Flight is a span of frames with nothing planted.
type Flight struct {
	// From and To are its first and last frames.
	From, To int
	// Rise is how far the centre of mass rises in it over where it
	// starts (m); Unsupported the worst push from nowhere in it, which a
	// flight as the keys have it may need (too long or short for its
	// height).
	Rise, Unsupported float64
}

// Seconds is the flight's time in the air, at rate frames a second:
// from the last frame planted to the first planted again.
func (f Flight) Seconds(rate float64) float64 { return float64(f.To-f.From+2) / rate }

// Miss is how far the solve missed a key.
type Miss struct {
	// Degrees is the worst joint's, and Joint it (-1: none, or the
	// root's orientation).
	Degrees float64
	Joint   int
	// Centimetres, for a key that places the body (keys the root), is
	// the farthest a hand or foot, or the root, was from the key's place.
	// A key of only some joints says nothing of where in the world its
	// hands are: the body may lean, say, to balance what they hold.
	Centimetres float64
}

// layout is the unknowns: per frame, the root's six then each joint's.
type layout struct {
	m    *Model
	clip *anim.Clip
	dofs []dof
	// first is each joint's first DOF.
	first []int
	// bones are those the dynamics see, parents first: the paths from
	// the root to each part's first bone.
	bones []int
	// chainOf is, for each of bones, 4 × its joint + its place in the
	// joint's chain, or -1.
	chainOf []int
	root    int
	loops   bool
}

// dof is one unknown of a frame.
type dof struct {
	joint int // -1: the root's place
	axis  int // the root: x, y, z, heading, pitch, roll; a joint: A, B, twist
	group string
	// chain are the bones it turns, sharing it.
	chain []int
}

// chains are the parts whose turn is shared among their bones.
var chains = map[string][]string{
	"spine04": {"spine04", "spine03"},
	"spine02": {"spine02", "spine01"},
}

func (m *Model) layout(clip *anim.Clip, loops bool) *layout {
	s := m.skel
	l := &layout{m: m, clip: clip, first: make([]int, len(m.Joints)), loops: loops}
	for b := range s.Bones {
		if s.Bones[b].Parent < 0 {
			l.root = b
			break
		}
	}
	for a := range 6 {
		l.dofs = append(l.dofs, dof{joint: -1, axis: a, group: anim.GroupRoot})
	}
	for j, jt := range m.Joints {
		p := &m.Parts[jt.Part]
		chain := []int{p.Root}
		if names, ok := chains[s.Bones[p.Root].Name]; ok {
			chain = chain[:0]
			for _, n := range names {
				chain = append(chain, s.Bone(n))
			}
		}
		l.first[j] = len(l.dofs)
		n := 3
		if jt.Hinge {
			n = 1
		}
		for a := range n {
			l.dofs = append(l.dofs, dof{joint: j, axis: a, group: anim.GroupOf(s, m.lim, p.Root), chain: chain})
		}
	}
	need := make([]bool, len(s.Bones))
	for _, p := range m.Parts {
		for b := p.Root; b >= 0 && !need[b]; b = s.Bones[b].Parent {
			need[b] = true
		}
	}
	for b := range s.Bones {
		if need[b] {
			l.bones = append(l.bones, b)
			l.chainOf = append(l.chainOf, -1)
		}
	}
	for j := range m.Joints {
		for c, b := range l.dofs[l.first[j]].chain {
			i := slices.Index(l.bones, b)
			if i < 0 {
				panic("biomech: a chain bone the dynamics don't see")
			}
			l.chainOf[i] = 4*j + c
		}
	}
	return l
}

// D is the unknowns a frame.
func (l *layout) D() int { return len(l.dofs) }

// apply sets the correction x on pose and the place: the root's
// orientation (in pose) and offset, each joint's chain's angles.
func (l *layout) apply(pose mh.Pose, root anim.Root, x []float64) vec3.T {
	lim := l.m.lim
	root.Pos[0] += x[0]
	root.Pos[1] += x[1]
	root.Pos[2] += x[2]
	root.Heading += x[3] / deg
	root.Pitch += x[4] / deg
	root.Roll += x[5] / deg
	pose[l.root] = root.Rotation()
	for j := range l.m.Joints {
		i := l.first[j]
		d := &l.dofs[i]
		var dx [3]float64
		for a := 0; i+a < len(l.dofs) && l.dofs[i+a].joint == j; a++ {
			dx[a] = x[i+a] / float64(len(d.chain))
		}
		if dx == ([3]float64{}) {
			continue
		}
		for _, b := range d.chain {
			var a, bb, tw float64
			if r, ok := pose[b]; ok {
				a, bb, tw = lim[b].Angles(r)
			}
			pose[b] = lim[b].Rotation(a+dx[0], bb+dx[1], tw+dx[2])
		}
	}
	return vec3.T(root.Pos)
}

// Pose is the solved pose at frame (fractional between frames: the
// corrections interpolated) and the body's offset, to apply after the
// bones.
func (s *Solution) Pose(frame float64) (mh.Pose, vec3.T) {
	return s.PoseOn(s.lay.clip, frame)
}

// PoseOn is Pose with the corrections on another clip's interpolation
// (of the same skeleton): an edited animation's, until it is solved
// again.
func (s *Solution) PoseOn(clip *anim.Clip, frame float64) (mh.Pose, vec3.T) {
	l := s.lay
	pose, root := clip.Sample(frame)
	n := len(s.Delta)
	if n == 0 {
		return pose, vec3.T(root.Pos)
	}
	f0 := math.Floor(frame)
	u := frame - f0
	at := func(f int) []float64 {
		if l.loops {
			f = ((f % n) + n) % n
		}
		return s.Delta[min(max(f, 0), n-1)]
	}
	a, b := at(int(f0)), at(int(f0)+1)
	x := make([]float64, len(a))
	for i := range x {
		x[i] = a[i] + u*(b[i]-a[i])
	}
	return pose, l.apply(pose, root, x)
}

// frameBase is a frame's interpolation, as the unknowns correct it.
type frameBase struct {
	pose mh.Pose
	root anim.Root
	// local are the base rotations of the layout's bones; angles each
	// joint's chain's bones' angles (by DOF index's joint, then chain).
	local  []mat33.T
	angles [][][3]float64
}

// problem is one solve.
type problem struct {
	m     *Model
	a     *anim.Animation
	lay   *layout
	n, d  int
	loops bool
	dt    float64
	base  []frameBase
	// frames are each frame's dynamics settings; loads its loads.
	frames  []Frame
	loads   [][]Load
	planted [4][]bool
	// fixed marks unknowns an exact key fixes.
	fixed []bool
	// lin are the cost's linear terms.
	lin []linRow
	// rows is the physics residuals a frame; wSupport the push from
	// nowhere's weight.
	rows     int
	wSupport float64
}

// linRow is a residual linear in the unknowns: Σ c·x[i].
type linRow struct {
	idx  []int
	coef []float64
}

// physRows are a frame's physics residuals: three effort axes a joint,
// the push from nowhere's six, two slide and one depth a sole or palm
// point, a planted limb's height, and two limit excesses a chain bone.
func (p *problem) physRows() int {
	n := 3*len(p.m.Joints) + 6
	for _, l := range p.m.Limbs() {
		n += 1 + 3*len(p.m.Soles[l])
	}
	for j := range p.m.Joints {
		n += 2 * len(p.lay.dofs[p.lay.first[j]].chain)
	}
	return n
}

// SolveAnimation solves an animation for the body: the motion through
// its keys that takes the least effort (see the comment at the top of
// this file). The animation should pass Check.
func (m *Model) SolveAnimation(a *anim.Animation, o SolveOptions) *Solution {
	clip := anim.Bind(a, m.skel, m.lim)
	lay := m.layout(clip, a.Loops)
	p := &problem{m: m, a: a, lay: lay, n: a.Frames, d: lay.D(), loops: a.Loops, dt: 1 / a.Rate}
	p.wSupport = supportWeight * anim.Or(a.Settings.Support)
	if a.Contacts != nil {
		p.planted = a.Contacts.Planted(a.Frames)
	} else {
		p.planted = ProposeContacts(m, a, clip)
	}
	p.setup()
	p.rows = p.physRows()
	x := make([]float64, p.n*p.d)
	if prev := o.Prev; prev != nil && prev.lay != nil && len(prev.Delta) > 0 && len(prev.Delta[0]) == p.d {
		for f := range min(p.n, len(prev.Delta)) {
			copy(x[f*p.d:(f+1)*p.d], prev.Delta[f])
		}
	}
	for i := range x {
		if p.fixed[i] {
			x[i] = 0
		}
	}
	workers := o.Workers
	if workers <= 0 {
		workers = max(1, runtime.NumCPU()/2)
	}
	maxIter := o.MaxIterations
	if maxIter <= 0 {
		maxIter = 40
	}
	stop := o.Stop
	if stop == nil {
		stop = func() bool { return false }
	}
	if o.Prev == nil {
		p.shootLimp(x)
	}
	return p.levenbergMarquardt(x, workers, maxIter, stop, o.Progress)
}

// setup works out the frames' interpolation, settings and the linear
// terms.
func (p *problem) setup() {
	m, a, lay := p.m, p.a, p.lay
	p.base = make([]frameBase, p.n)
	for f := range p.n {
		pose, root := lay.clip.Sample(float64(f))
		fb := frameBase{pose: pose, root: root, local: make([]mat33.T, len(lay.bones))}
		for i, b := range lay.bones {
			fb.local[i] = mat33.Identity()
			if r, ok := pose[b]; ok {
				fb.local[i] = r
			}
		}
		fb.angles = make([][][3]float64, len(m.Joints))
		for j := range m.Joints {
			for _, b := range lay.dofs[lay.first[j]].chain {
				var an [3]float64
				if r, ok := pose[b]; ok {
					an[0], an[1], an[2] = m.lim[b].Angles(r)
				}
				fb.angles[j] = append(fb.angles[j], an)
			}
		}
		p.base[f] = fb
	}
	p.frames = make([]Frame, p.n)
	p.loads = make([][]Load, p.n)
	for f := range p.n {
		var fr Frame
		for i := range fr.Planted {
			fr.Planted[i] = p.planted[i][f]
		}
		for j := range m.Joints {
			g := lay.dofs[lay.first[j]].group
			if st := a.StrengthAt(g, f); st != 1 {
				if fr.Strength == nil {
					fr.Strength = make([]float64, len(m.Joints))
					for k := range fr.Strength {
						fr.Strength[k] = 1
					}
				}
				fr.Strength[j] = st
			}
		}
		p.frames[f] = fr
		p.loads[f] = FrameLoads(a, f)
	}

	// The linear terms.
	p.fixed = make([]bool, p.n*p.d)
	smooth := anim.Or(a.Settings.Smoothness)
	dt2 := p.dt * p.dt
	for f := range p.n {
		fm, fp := p.nb(f-1), p.nb(f+1)
		for i, d := range lay.dofs {
			unit := float64(smoothAngle)
			if d.joint < 0 && d.axis < 3 {
				unit = smoothPlace
			}
			c := math.Sqrt(smooth) / (dt2 * unit)
			p.addLin([]int{fm*p.d + i, f*p.d + i, fp*p.d + i}, []float64{c, -2 * c, c})
		}
	}
	strengthOf := func(d dof, f int) float64 {
		if d.joint < 0 {
			return 1
		}
		return a.StrengthAt(d.group, f)
	}
	// The follow: a limp joint's as weak as its muscles.
	follow := anim.Or(a.Settings.Follow)
	for f := range p.n {
		for i, d := range lay.dofs {
			unit := followAngle
			if d.joint < 0 && d.axis < 3 {
				unit = followPlace
			}
			if w := follow * strengthOf(d, f); w > 0 {
				p.addLin([]int{f*p.d + i}, []float64{math.Sqrt(w) / unit})
			}
		}
	}
	sets := func(k *anim.Key, d dof) bool { return slices.Contains(k.Groups, d.group) }
	unitOf := func(d dof) (miss, stop float64) {
		if d.joint < 0 && d.axis < 3 {
			return missPlace, stopPlace
		}
		return missAngle, stopAngle
	}
	for ki := range a.Keys {
		k := &a.Keys[ki]
		f := k.Frame
		stiff := anim.Or(k.Stiffness)
		for i, d := range lay.dofs {
			if !sets(k, d) {
				continue
			}
			st := strengthOf(d, f)
			if st <= 0 {
				continue
			}
			miss, stopU := unitOf(d)
			if k.Exact && st >= 1 {
				p.fixed[f*p.d+i] = true
			} else {
				p.addLin([]int{f*p.d + i}, []float64{math.Sqrt(stiff*st) / miss})
			}
			if k.Motion == anim.MotionStop {
				w := stiff * st
				if k.Exact {
					w *= exactStop
				}
				c := math.Sqrt(w) / (2 * stopU)
				fm, fp := p.nb(f-1), p.nb(f+1)
				if fm != fp {
					p.addLin([]int{fp*p.d + i, fm*p.d + i}, []float64{c, -c})
				}
			}
		}
		// A hold: the next key a Stop with the same pose for the DOF.
		if k.Motion != anim.MotionStop || ki+1 >= len(a.Keys) {
			continue
		}
		k2 := &a.Keys[ki+1]
		if k2.Motion != anim.MotionStop {
			continue
		}
		stiff = min(stiff, anim.Or(k2.Stiffness))
		for i, d := range lay.dofs {
			if !sets(k, d) || !sets(k2, d) || !p.sameValue(k, k2, d) {
				continue
			}
			miss, _ := unitOf(d)
			for f := k.Frame + 1; f < k2.Frame; f++ {
				if st := strengthOf(d, f); st > 0 {
					p.addLin([]int{f*p.d + i}, []float64{math.Sqrt(stiff*st) / miss})
				}
			}
		}
	}
}

// sameValue reports whether two keys set a DOF alike.
func (p *problem) sameValue(k1, k2 *anim.Key, d dof) bool {
	if d.joint < 0 {
		return k1.Root == k2.Root
	}
	s := p.m.skel
	for _, b := range d.chain {
		if k1.Joints[s.Bones[b].Name] != k2.Joints[s.Bones[b].Name] {
			return false
		}
	}
	return true
}

func (p *problem) addLin(idx []int, coef []float64) {
	p.lin = append(p.lin, linRow{idx: idx, coef: coef})
}

// beside is g, the transforms of frame f+dir's index (nb's), as they
// are beside frame f: across the seam of a loop that travels, moved a
// round's travel on (or back).
func (p *problem) beside(f, dir int, g []mh.Affine) []mh.Affine {
	n := f + dir
	if !p.loops || p.a.Travel == ([3]float64{}) || (n >= 0 && n < p.n) {
		return g
	}
	t := vec3.T(p.a.Travel)
	if n < 0 {
		t = vec3.MulVS(t, -1)
	}
	out := make([]mh.Affine, len(g))
	for i, a := range g {
		out[i] = mh.Affine{R: a.R, T: vec3.AddVV(a.T, t)}
	}
	return out
}

// nb is frame f's index: across the seam of a loop, or held at the ends.
func (p *problem) nb(f int) int {
	if p.loops {
		return ((f % p.n) + p.n) % p.n
	}
	return min(max(f, 0), p.n-1)
}

// solveFrame is the bone transforms of frame f corrected by x (its
// DOFs), into g (the layout's bones only).
func (p *problem) solveFrame(f int, x []float64, g []mh.Affine) {
	lay, m := p.lay, p.m
	s := m.skel
	fb := &p.base[f]
	root := fb.root
	root.Heading += x[3] / deg
	root.Pitch += x[4] / deg
	root.Roll += x[5] / deg
	off := vec3.T{root.Pos[0] + x[0], root.Pos[1] + x[1], root.Pos[2] + x[2]}
	for i, b := range lay.bones {
		r := fb.local[i]
		if b == lay.root {
			r = root.Rotation()
		} else if jc := lay.chainOf[i]; jc >= 0 {
			j, c := jc/4, jc%4
			k := lay.first[j]
			n := float64(len(lay.dofs[k].chain))
			var dx [3]float64
			for a := 0; k+a < len(lay.dofs) && lay.dofs[k+a].joint == j; a++ {
				dx[a] = x[k+a] / n
			}
			if dx != ([3]float64{}) {
				an := fb.angles[j][c]
				r = m.lim[b].Rotation(an[0]+dx[0], an[1]+dx[1], an[2]+dx[2])
			}
		}
		local := mh.RotateAbout(r, m.joints[s.Bones[b].HeadJoint])
		if pb := s.Bones[b].Parent; pb >= 0 {
			g[b] = local.Then(g[pb])
		} else {
			g[b] = local
		}
	}
	// The offset, after the bones (now every parent has been used).
	for _, b := range lay.bones {
		g[b].T = vec3.AddVV(g[b].T, off)
	}
}

// physics is frame f's physics residuals into out, from the transforms
// of it and its neighbours and its DOFs x (for the limits); fr is its
// dynamics settings (its warm start updated).
func (p *problem) physics(f int, g0, g1, g2 []mh.Affine, x []float64, fr *Frame, out []float64) Result {
	m, lay := p.m, p.lay
	res := m.dynamics(g0, g1, g2, p.dt, p.loads[f], fr)
	k := 0
	for j := range m.Joints {
		r := res.axes[j]
		out[k], out[k+1], out[k+2] = r[0], r[1], r[2]
		k += 3
	}
	w := m.Mass * -Gravity[1]
	for a := range 3 {
		out[k+a] = p.wSupport * res.Residual[a] / (unsupportedForce * w)
		out[k+3+a] = p.wSupport * res.ResidualMoment[a] / (unsupportedBalance * w)
	}
	k += 6
	for fi, foot := range m.Limbs() {
		root := m.Parts[foot].Root
		low := math.Inf(1)
		for _, sp := range m.Soles[foot] {
			low = min(low, g1[root].Apply(sp)[1]-m.Ground)
		}
		out[k] = 0
		if fr.Planted[fi] {
			out[k] = max(0, low) / plantUnit
		}
		k++
		for _, sp := range m.Soles[foot] {
			q1 := g1[root].Apply(sp)
			h := q1[1] - m.Ground
			out[k], out[k+1] = 0, 0
			if fr.Planted[fi] {
				q0 := g0[root].Apply(sp)
				wt := min(1, max(0, 2-h/ContactHeight))
				out[k] = wt * (q1[0] - q0[0]) / slipUnit
				out[k+1] = wt * (q1[2] - q0[2]) / slipUnit
			}
			out[k+2] = max(0, -h) / floorUnit
			k += 3
		}
	}
	fb := &p.base[f]
	for j := range m.Joints {
		i := lay.first[j]
		chain := lay.dofs[i].chain
		var dx [3]float64
		for a := 0; i+a < len(lay.dofs) && lay.dofs[i+a].joint == j; a++ {
			dx[a] = x[i+a] / float64(len(chain))
		}
		for c, b := range chain {
			an := fb.angles[j][c]
			swing, twist := limitExcess(m.lim[b], an[0]+dx[0], an[1]+dx[1], an[2]+dx[2])
			out[k], out[k+1] = swing/limitUnit, twist/limitUnit
			k += 2
		}
	}
	return res
}

// limitExcess is how far angles are outside a limit (rad): the swing's
// (radially, for a ball joint's elliptical quadrants) and the twist's.
func limitExcess(l mh.Limit, a, b, tw float64) (swing, twist float64) {
	out := func(x float64, r [2]float64) float64 {
		switch {
		case x < r[0]:
			return x - r[0]
		case x > r[1]:
			return x - r[1]
		}
		return 0
	}
	if l.Kind == mh.Hinge {
		return out(a, l.RangeA), 0
	}
	twist = out(tw, l.Twist)
	ra, rb := l.RangeA[1], l.RangeB[1]
	if a < 0 {
		ra = -l.RangeA[0]
	}
	if b < 0 {
		rb = -l.RangeB[0]
	}
	ra, rb = max(ra, 1e-3), max(rb, 1e-3)
	rho := math.Hypot(a/ra, b/rb)
	if rho > 1 {
		swing = math.Hypot(a, b) * (1 - 1/rho)
	}
	return swing, twist
}

// state is the unknowns' transforms, residuals and dynamics.
type state struct {
	x      []float64
	g      [][]mh.Affine
	r      [][]float64
	res    []Result
	frames []Frame
	cost   float64
}

func (p *problem) eval(x []float64) *state {
	s := &state{x: x, g: make([][]mh.Affine, p.n), r: make([][]float64, p.n), res: make([]Result, p.n), frames: make([]Frame, p.n)}
	nb := len(p.m.skel.Bones)
	for f := range p.n {
		s.g[f] = make([]mh.Affine, nb)
		p.solveFrame(f, x[f*p.d:(f+1)*p.d], s.g[f])
	}
	for f := range p.n {
		s.frames[f] = p.frames[f]
		s.frames[f].warm = nil
		s.r[f] = make([]float64, p.rows)
		s.res[f] = p.physics(f, p.beside(f, -1, s.g[p.nb(f-1)]), s.g[f], p.beside(f, 1, s.g[p.nb(f+1)]), x[f*p.d:(f+1)*p.d], &s.frames[f], s.r[f])
	}
	for _, r := range s.r {
		for _, v := range r {
			s.cost += v * v
		}
	}
	for _, l := range p.lin {
		v := 0.0
		for k, i := range l.idx {
			v += l.coef[k] * x[i]
		}
		s.cost += v * v
	}
	return s
}

// jacobian is the physics residuals' Jacobian by finite differences:
// for each frame f, its rows' derivatives by the DOFs of each frame it
// depends on (cols[f], -1 for a repeat).
type jacobian struct {
	cols [][3]int
	blk  [][3][]float64 // rows × D, row-major
}

func (p *problem) jacobian(s *state, workers int, stop func() bool) *jacobian {
	J := &jacobian{cols: make([][3]int, p.n), blk: make([][3][]float64, p.n)}
	for f := range p.n {
		c := [3]int{p.nb(f - 1), f, p.nb(f + 1)}
		for k := range 3 {
			for q := range k {
				if c[q] == c[k] {
					c[k] = -1
				}
			}
			if c[k] >= 0 {
				J.blk[f][k] = make([]float64, p.rows*p.d)
			}
		}
		J.cols[f] = c
	}
	var wg sync.WaitGroup
	next := make(chan int)
	nb := len(p.m.skel.Bones)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			gp := make([]mh.Affine, nb)
			xp := make([]float64, p.d)
			out := make([]float64, p.rows)
			for c := range next {
				copy(xp, s.x[c*p.d:(c+1)*p.d])
				for i := range p.d {
					if p.fixed[c*p.d+i] {
						continue
					}
					xp[i] += fdStep
					p.solveFrame(c, xp, gp)
					touched := []int{p.nb(c - 1), c, p.nb(c + 1)}
					for ti, f := range touched {
						if slices.Index(touched[:ti], f) >= 0 {
							continue
						}
						slot := slices.Index(J.cols[f][:], c)
						if slot < 0 {
							continue
						}
						at := func(h int) []mh.Affine {
							if h == c {
								return gp
							}
							return s.g[h]
						}
						fr := s.frames[f]
						fr.warm = slices.Clone(s.frames[f].warm)
						xf := s.x[f*p.d : (f+1)*p.d]
						if f == c {
							xf = xp
						}
						p.physics(f, p.beside(f, -1, at(p.nb(f-1))), at(f), p.beside(f, 1, at(p.nb(f+1))), xf, &fr, out)
						b := J.blk[f][slot]
						if b == nil {
							continue
						}
						base := s.r[f]
						for r := range p.rows {
							b[r*p.d+i] = (out[r] - base[r]) / fdStep
						}
						// Repeats of a frame in f's neighbours (a short
						// loop, or the held ends) were folded into this
						// slot by the substitution.
					}
					xp[i] = s.x[c*p.d+i]
				}
			}
		}()
	}
	for c := range p.n {
		if stop() {
			break
		}
		next <- c
	}
	close(next)
	wg.Wait()
	return J
}

// limpBelow is the strength under which a joint is limp: its motion's
// first guess is what gravity and its parent make of it.
const limpBelow = 0.2

// shootLimp makes the first guess for the limp joints: frame by frame,
// the next frame's angles for which they need no torque now (a few
// Newton steps on their torques, the rest of the body following the
// interpolation), held within their limits.
func (p *problem) shootLimp(x []float64) {
	m, lay := p.m, p.lay
	nb := len(m.skel.Bones)
	g := [3][]mh.Affine{make([]mh.Affine, nb), make([]mh.Affine, nb), make([]mh.Affine, nb)}
	for f := 0; f+1 < p.n; f++ {
		fr := &p.frames[f]
		if fr.Strength == nil {
			continue
		}
		var joints, idx []int
		for j, st := range fr.Strength {
			if st < limpBelow {
				joints = append(joints, j)
				for i, d := range lay.dofs {
					if d.joint == j {
						idx = append(idx, i)
					}
				}
			}
		}
		if len(joints) == 0 {
			continue
		}
		prev, cur, next := x[p.nb(f-1)*p.d:][:p.d], x[f*p.d:][:p.d], x[(f+1)*p.d:][:p.d]
		// At constant speed, to start.
		for _, i := range idx {
			next[i] = 2*cur[i] - prev[i]
		}
		p.solveFrame(p.nb(f-1), prev, g[0])
		g[0] = p.beside(f, -1, g[0])
		p.solveFrame(f, cur, g[1])
		torques := func() []float64 {
			p.solveFrame(f+1, next, g[2])
			fc := Frame{Planted: fr.Planted}
			res := m.dynamics(g[0], g[1], g[2], p.dt, p.loads[f], &fc)
			var t []float64
			for _, j := range joints {
				r := res.axes[j]
				t = append(t, r[0], r[1], r[2])
			}
			return t
		}
		k := len(idx)
		for range 4 {
			t0 := torques()
			// The torques' derivatives by the next frame's angles.
			J := make([][]float64, len(t0))
			for r := range J {
				J[r] = make([]float64, k)
			}
			for c, i := range idx {
				next[i] += 1e-5
				t1 := torques()
				next[i] -= 1e-5
				for r := range t0 {
					J[r][c] = (t1[r] - t0[r]) / 1e-5
				}
			}
			// Least squares, a little damped: (JᵀJ + εI) dy = -Jᵀt.
			a := make([][]float64, k)
			for r := range a {
				a[r] = make([]float64, k+1)
				for c := range k {
					for q := range t0 {
						a[r][c] += J[q][r] * J[q][c]
					}
				}
				a[r][r] += 1e-9 + 1e-6*a[r][r]
				for q := range t0 {
					a[r][k] -= J[q][r] * t0[q]
				}
			}
			dy := solveDense(a)
			for c, i := range idx {
				next[i] += dy[c]
			}
		}
		// Within the limits: a joint swung past one stops there.
		fb := &p.base[f+1]
		for _, j := range joints {
			i := lay.first[j]
			chain := lay.dofs[i].chain
			n := float64(len(chain))
			for c, b := range chain {
				an := fb.angles[j][c]
				l := m.lim[b]
				for a := 0; i+a < len(lay.dofs) && lay.dofs[i+a].joint == j; a++ {
					r := [3][2]float64{l.RangeA, l.RangeB, l.Twist}[a]
					v := an[a] + next[i+a]/n
					next[i+a] = (min(max(v, r[0]), r[1]) - an[a]) * n
				}
			}
		}
	}
}

// solveDense solves the augmented system a (k rows of k+1) by Gaussian
// elimination with partial pivoting.
func solveDense(a [][]float64) []float64 {
	k := len(a)
	for col := range k {
		piv := col
		for r := col + 1; r < k; r++ {
			if math.Abs(a[r][col]) > math.Abs(a[piv][col]) {
				piv = r
			}
		}
		a[col], a[piv] = a[piv], a[col]
		if a[col][col] == 0 {
			continue
		}
		for r := col + 1; r < k; r++ {
			f := a[r][col] / a[col][col]
			for q := col; q <= k; q++ {
				a[r][q] -= f * a[col][q]
			}
		}
	}
	x := make([]float64, k)
	for r := k - 1; r >= 0; r-- {
		v := a[r][k]
		for q := r + 1; q < k; q++ {
			v -= a[r][q] * x[q]
		}
		if a[r][r] != 0 {
			x[r] = v / a[r][r]
		}
	}
	return x
}

// levenbergMarquardt minimizes the cost from x.
func (p *problem) levenbergMarquardt(x []float64, workers, maxIter int, stop func() bool, progress func(*Solution)) *Solution {
	s := p.eval(x)
	mu := 1e-3
	sol := p.solution(s, 0, false)
	small := 0
	for it := 1; it <= maxIter; it++ {
		if stop() {
			return sol
		}
		J := p.jacobian(s, workers, stop)
		if stop() {
			return sol
		}
		H, g := p.normal(J, s)
		accepted := false
		for range 12 {
			border := 0
			if p.loops {
				border = 2 * p.d
			}
			dx, ok := H.solve(g, mu, p.fixed, border)
			if !ok {
				mu *= 10
				continue
			}
			xn := make([]float64, len(x))
			for i := range x {
				xn[i] = s.x[i] - dx[i]
			}
			sn := p.eval(xn)
			if sn.cost < s.cost {
				gain := (s.cost - sn.cost) / max(s.cost, 1e-12)
				s = sn
				mu = max(mu/3, 1e-9)
				accepted = true
				if gain < 1e-3 {
					small++
				} else {
					small = 0
				}
				break
			}
			mu *= 4
		}
		sol = p.solution(s, it, false)
		if progress != nil {
			progress(sol)
		}
		if !accepted || small >= 2 {
			sol.Converged = true
			return sol
		}
	}
	return sol
}

// normal is the step's system: JᵀJ (with the linear terms) and Jᵀr.
func (p *problem) normal(J *jacobian, s *state) (*bandSystem, []float64) {
	n, d := p.n*p.d, p.d
	H := newBand(n, 3*d-1)
	g := make([]float64, n)
	for f := range p.n {
		for a := range 3 {
			ca := J.cols[f][a]
			if ca < 0 {
				continue
			}
			A := J.blk[f][a]
			// g += Aᵀ r
			r := s.r[f]
			for row := range p.rows {
				if r[row] == 0 {
					continue
				}
				for i := range d {
					g[ca*d+i] += A[row*d+i] * r[row]
				}
			}
			for b := range 3 {
				cb := J.cols[f][b]
				if cb < 0 || cb < ca {
					continue
				}
				B := J.blk[f][b]
				// H[ca][cb] += Aᵀ B
				blk := make([]float64, d*d)
				for row := range p.rows {
					ar, br := A[row*d:(row+1)*d], B[row*d:(row+1)*d]
					for i, av := range ar {
						if av == 0 {
							continue
						}
						o := blk[i*d : (i+1)*d]
						for j, bv := range br {
							o[j] += av * bv
						}
					}
				}
				H.addBlock(ca*d, cb*d, d, blk, ca == cb)
			}
		}
	}
	for _, l := range p.lin {
		v := 0.0
		for k, i := range l.idx {
			v += l.coef[k] * s.x[i]
		}
		for k, i := range l.idx {
			g[i] += l.coef[k] * v
			for q, j := range l.idx {
				if i <= j {
					H.add(i, j, l.coef[k]*l.coef[q])
				}
			}
		}
	}
	return H, g
}

// solution is the state as a Solution.
func (p *problem) solution(s *state, it int, converged bool) *Solution {
	sol := &Solution{Frames: p.n, Planted: p.planted, Results: s.res, Cost: s.cost, Iterations: it, Converged: converged, lay: p.lay, Worst: -1}
	sol.Delta = make([][]float64, p.n)
	for f := range p.n {
		sol.Delta[f] = slices.Clone(s.x[f*p.d : (f+1)*p.d])
		if w := s.res[f].Worse(); w > sol.WorstEffort || sol.Worst < 0 {
			sol.Worst, sol.WorstEffort = f, w
		}
	}
	sol.Misses = p.misses(s)
	sol.Flights = flights(p.planted, s.res)
	return sol
}

// flights are the spans where nothing is planted, with the dynamics res
// in them. A loop's flight across its seam is two.
func flights(planted [4][]bool, res []Result) []Flight {
	n := len(res)
	up := func(f int) bool {
		for _, fp := range planted {
			if fp[f] {
				return false
			}
		}
		return true
	}
	var out []Flight
	for f := 0; f < n; f++ {
		if !up(f) {
			continue
		}
		e := f
		for e+1 < n && up(e+1) {
			e++
		}
		fl := Flight{From: f, To: e}
		start := res[max(f-1, 0)].COM[1]
		for g := f; g <= e; g++ {
			fl.Rise = max(fl.Rise, res[g].COM[1]-start)
			fl.Unsupported = max(fl.Unsupported, res[g].Unsupported)
		}
		out = append(out, fl)
		f = e
	}
	return out
}

// misses are the keys' misses in the state.
func (p *problem) misses(s *state) []Miss {
	m, lay := p.m, p.lay
	out := make([]Miss, len(p.a.Keys))
	nb := len(m.skel.Bones)
	gb := make([]mh.Affine, nb)
	zero := make([]float64, p.d)
	for ki, k := range p.a.Keys {
		f := k.Frame
		ms := Miss{Joint: -1}
		x := s.x[f*p.d : (f+1)*p.d]
		for i, d := range lay.dofs {
			if !slices.Contains(k.Groups, d.group) {
				continue
			}
			if d.joint < 0 && d.axis < 3 {
				ms.Centimetres = max(ms.Centimetres, math.Abs(x[i])*100)
				continue
			}
			if v := math.Abs(x[i]) / deg; v > ms.Degrees {
				ms.Degrees, ms.Joint = v, d.joint
				if d.joint < 0 {
					ms.Joint = -1
				}
			}
		}
		// The hands and feet, where the key places the body.
		if !slices.Contains(k.Groups, anim.GroupRoot) {
			out[ki] = ms
			continue
		}
		p.solveFrame(f, zero, gb)
		ends := []struct {
			part  int
			point vec3.T
		}{
			{m.HandL, m.Grips[m.HandL]}, {m.HandR, m.Grips[m.HandR]},
			{m.FootL, soleMiddle(m.Soles[m.FootL])}, {m.FootR, soleMiddle(m.Soles[m.FootR])},
		}
		for _, e := range ends {
			root := m.Parts[e.part].Root
			d := vec3.SubVV(s.g[f][root].Apply(e.point), gb[root].Apply(e.point)).Norm()
			ms.Centimetres = max(ms.Centimetres, d*100)
		}
		out[ki] = ms
	}
	return out
}

func soleMiddle(ps []vec3.T) vec3.T {
	var c vec3.T
	for _, q := range ps {
		c = vec3.AddVV(c, q)
	}
	return vec3.MulVS(c, 1/float64(len(ps)))
}

// FrameLoads are the loads an animation holds at frame.
func FrameLoads(a *anim.Animation, frame int) []Load {
	var out []Load
	for _, l := range a.LoadsAt(frame) {
		h := BothHands
		switch l.Hands {
		case anim.HandsLeft:
			h = LeftHand
		case anim.HandsRight:
			h = RightHand
		}
		out = append(out, Load{Mass: l.Mass, Hands: h})
	}
	return out
}

// PlantHeight is how near the floor (m) a limb's lowest sole or palm
// point is at a key for it to be planted there; plantDrift how far (m)
// it may move between two keys for it to stay planted between them.
const (
	PlantHeight = 0.03
	plantDrift  = 0.03
)

// ProposeContacts are each limb's planted frames (anim.Limbs' order:
// the feet, then the hands), from the keys: a foot or hand is planted at
// a key where it is on the floor (within PlantHeight), and between two
// keys where it is on the floor at both and has barely moved; before the
// first key and after the last (which hold), as at them. With no keys,
// the body stands: the feet are planted throughout.
func ProposeContacts(m *Model, a *anim.Animation, clip *anim.Clip) [4][]bool {
	var out [4][]bool
	n := a.Frames
	for i := range out {
		out[i] = make([]bool, n)
	}
	if len(a.Keys) == 0 {
		// The rest pose, standing.
		for i := range 2 {
			for f := range out[i] {
				out[i][f] = true
			}
		}
		return out
	}
	type at struct {
		down bool
		pos  vec3.T
	}
	limbs := m.Limbs()
	keys := make([][4]at, len(a.Keys))
	for ki, k := range a.Keys {
		pose, root := clip.Sample(float64(k.Frame))
		g := m.Solve(pose, vec3.T(root.Pos))
		for fi, foot := range limbs {
			low := math.Inf(1)
			var mid vec3.T
			for _, sp := range m.Soles[foot] {
				q := g[m.Parts[foot].Root].Apply(sp)
				low = min(low, q[1])
				mid = vec3.AddVV(mid, q)
			}
			keys[ki][fi] = at{down: low-m.Ground <= PlantHeight, pos: vec3.MulVS(mid, 1/float64(len(m.Soles[foot])))}
		}
	}
	for fi := range limbs {
		for ki, k := range a.Keys {
			if !keys[ki][fi].down {
				continue
			}
			out[fi][k.Frame] = true
			// To the next key (across the seam of a loop).
			nk := ki + 1
			last := nk >= len(a.Keys)
			if last && !a.Loops {
				for f := k.Frame; f < n; f++ {
					out[fi][f] = true
				}
				continue
			}
			if last {
				nk = 0
			}
			if !keys[nk][fi].down {
				continue
			}
			to := keys[nk][fi].pos
			if last { // the next round's, gone on by the travel
				to = vec3.AddVV(to, vec3.T(a.Travel))
			}
			d := vec3.SubVV(to, keys[ki][fi].pos)
			if math.Hypot(d[0], d[2]) > plantDrift {
				continue
			}
			end := a.Keys[nk].Frame
			if last {
				end += n
			}
			for f := k.Frame; f <= end; f++ {
				out[fi][f%n] = true
			}
		}
		if k := a.Keys[0]; !a.Loops && keys[0][fi].down {
			for f := 0; f <= k.Frame; f++ {
				out[fi][f] = true
			}
		}
	}
	return out
}

// bandSystem is a symmetric matrix: a band about its diagonal, half
// width w, and (for a loop's wrap-around) any entries outside it.
type bandSystem struct {
	n, w  int
	a     []float64 // a[i*(w+1)+k] is entry (i, i+k)
	extra map[[2]int]float64
}

func newBand(n, w int) *bandSystem {
	return &bandSystem{n: n, w: w, a: make([]float64, n*(w+1)), extra: map[[2]int]float64{}}
}

// add adds v to entry (i, j), i <= j (and so to (j, i)).
func (b *bandSystem) add(i, j int, v float64) {
	if i > j {
		i, j = j, i
	}
	if j-i <= b.w {
		b.a[i*(b.w+1)+j-i] += v
		return
	}
	b.extra[[2]int{i, j}] += v
}

// addBlock adds the d×d block blk at (r0, c0); diag says it is a
// diagonal block, whose lower half is the upper's mirror.
func (b *bandSystem) addBlock(r0, c0, d int, blk []float64, diag bool) {
	for i := range d {
		for j := range d {
			if diag && j < i {
				continue
			}
			if v := blk[i*d+j]; v != 0 {
				b.add(r0+i, c0+j, v)
			}
		}
	}
}

// solve is the step (B + μ diag(B)) dx = g, with the fixed unknowns not
// moving, by the band's Cholesky factorization. Entries outside the band
// (a loop's, between its last frames and its first) couple only the
// first border unknowns with the rest: those are solved for by their
// Schur complement, a small dense system.
func (b *bandSystem) solve(g []float64, mu float64, fixed []bool, border int) ([]float64, bool) {
	n, w := b.n, b.w
	W := w + 1
	maxDiag := 0.0
	for i := range n {
		maxDiag = max(maxDiag, b.a[i*W])
	}
	u := slices.Clone(b.a)
	for i := range n {
		u[i*W] += mu * (b.a[i*W] + 1e-9*maxDiag + 1e-12)
	}
	rhs := slices.Clone(g)
	extra := b.extra
	for i := range n {
		if !fixed[i] {
			continue
		}
		for k := 0; k <= w && i+k < n; k++ {
			u[i*W+k] = 0
		}
		for k := 1; k <= w && i-k >= 0; k++ {
			u[(i-k)*W+k] = 0
		}
		u[i*W] = 1
		rhs[i] = 0
	}
	if len(extra) == 0 {
		border = 0
	}
	if border == 0 {
		if !bandCholesky(n, w, u) {
			return nil, false
		}
		bandSolve(n, w, u, rhs)
		return rhs, true
	}
	// The interior: unknowns border..n-1, a band of its own.
	ni := n - border
	ai := u[border*W:]
	// The coupling, interior by border: from the band and the extras.
	cpl := make([]float64, ni*border) // cpl[i*border+c]
	for c := range border {
		for k := 1; k <= w && c+k < n; k++ {
			if j := c + k; j >= border {
				cpl[(j-border)*border+c] = u[c*W+k]
			}
		}
	}
	for ij, v := range extra {
		i, j := ij[0], ij[1]
		if fixed[i] || fixed[j] {
			continue
		}
		if i >= border || j < border {
			panic("biomech: an entry outside the band not on the border")
		}
		cpl[(j-border)*border+i] += v
	}
	C := make([]float64, border*border)
	for c := range border {
		C[c*border+c] = u[c*W]
		for k := 1; k <= w && c+k < border; k++ {
			C[c*border+c+k] = u[c*W+k]
			C[(c+k)*border+c] = u[c*W+k]
		}
	}
	if !bandCholesky(ni, w, ai) {
		return nil, false
	}
	// X = A⁻¹ B, every column in one pass; S = C - Bᵀ X.
	X := slices.Clone(cpl)
	bandSolveMany(ni, w, ai, X, border)
	gi := slices.Clone(rhs[border:])
	bandSolve(ni, w, ai, gi)
	S := make([][]float64, border)
	for r := range border {
		S[r] = make([]float64, border+1)
		for c := range border {
			v := C[r*border+c]
			for i := range ni {
				v -= cpl[i*border+r] * X[i*border+c]
			}
			S[r][c] = v
		}
		v := rhs[r]
		for i := range ni {
			v -= cpl[i*border+r] * gi[i]
		}
		S[r][border] = v
	}
	y := solveDense(S)
	x := make([]float64, n)
	copy(x, y)
	for i := range ni {
		v := gi[i]
		for c := range border {
			v -= X[i*border+c] * y[c]
		}
		x[border+i] = v
	}
	return x, true
}

func dot(a, b []float64) float64 {
	s := 0.0
	for i := range a {
		s += a[i] * b[i]
	}
	return s
}

// bandCholesky factorizes a symmetric positive definite band matrix
// (upper storage, half width w) in place as UᵀU.
func bandCholesky(n, w int, a []float64) bool {
	W := w + 1
	for i := range n {
		s := a[i*W]
		for k := max(0, i-w); k < i; k++ {
			u := a[k*W+i-k]
			s -= u * u
		}
		if !(s > 0) {
			return false
		}
		d := math.Sqrt(s)
		a[i*W] = d
		for j := i + 1; j <= min(n-1, i+w); j++ {
			s := a[i*W+j-i]
			for k := max(0, j-w); k < i; k++ {
				s -= a[k*W+i-k] * a[k*W+j-k]
			}
			a[i*W+j-i] = s / d
		}
	}
	return true
}

// bandSolveMany solves UᵀU X = B in place for the m columns of X (row
// major, n × m), passing over U once each way.
func bandSolveMany(n, w int, u, x []float64, m int) {
	W := w + 1
	for i := range n {
		xi := x[i*m : (i+1)*m]
		for k := max(0, i-w); k < i; k++ {
			c := u[k*W+i-k]
			if c == 0 {
				continue
			}
			xk := x[k*m : (k+1)*m]
			for q := range xi {
				xi[q] -= c * xk[q]
			}
		}
		d := 1 / u[i*W]
		for q := range xi {
			xi[q] *= d
		}
	}
	for i := n - 1; i >= 0; i-- {
		xi := x[i*m : (i+1)*m]
		for j := i + 1; j <= min(n-1, i+w); j++ {
			c := u[i*W+j-i]
			if c == 0 {
				continue
			}
			xj := x[j*m : (j+1)*m]
			for q := range xi {
				xi[q] -= c * xj[q]
			}
		}
		d := 1 / u[i*W]
		for q := range xi {
			xi[q] *= d
		}
	}
}

// bandSolve solves UᵀU x = b in place.
func bandSolve(n, w int, u, x []float64) {
	W := w + 1
	for i := range n {
		s := x[i]
		for k := max(0, i-w); k < i; k++ {
			s -= u[k*W+i-k] * x[k]
		}
		x[i] = s / u[i*W]
	}
	for i := n - 1; i >= 0; i-- {
		s := x[i]
		for j := i + 1; j <= min(n-1, i+w); j++ {
			s -= u[i*W+j-i] * x[j]
		}
		x[i] = s / u[i*W]
	}
}
