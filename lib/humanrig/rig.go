// Package humanrig is the middle of a figure's control: between a game's
// AI, which says where a figure should go and what it should attend to,
// and the motions and ragdoll that move its body. A Rig takes a move
// target and a focus, and each step works out the body's pose from its
// stock motions: it walks to the target with momentum (its speed and its
// turns limited), choosing to walk ahead, strafe or back up by where the
// focus is, so it can keep looking at it; and it looks at the focus by
// tiers, the eyes fast, then the head, then the torso, and the whole body
// turning when the rest can't reach. See docs/humanrig.md.
package humanrig

import (
	"fmt"
	"math"

	"github.com/ahmedtd/gogames/lib/figure"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// Body is the body a rig poses: its skeleton, the joints of its rest
// mesh, and the height of its rest feet's soles (the model's ground,
// which Figure.Step puts on the floor).
type Body struct {
	Skeleton *mh.Skeleton
	Joints   []vec3.T
	Ground   float64
}

// Gait is a way the rig moves: each is a looping motion that travels, and
// all go in step (the left foot striking at the start of a round, the
// right half a round on).
type Gait int

const (
	Walk Gait = iota
	StrafeLeft
	WalkBack
	StrafeRight
	numGaits
)

var gaitNames = [numGaits]string{"walk", "strafe-left", "walk-back", "strafe-right"}

func (g Gait) String() string { return gaitNames[g] }

// gaitDir is the way each gait goes, as a yaw (radians) to the left of
// the way the body faces.
var gaitDir = [numGaits]float64{0, math.Pi / 2, math.Pi, -math.Pi / 2}

// Motions are the stock motions a rig plays, bound to its body.
type Motions struct {
	// Idle loops in place, standing.
	Idle *figure.Motion
	// Gaits travel, by Gait.
	Gaits [numGaits]*figure.Motion
	// Run is the walk faster: a loop that travels ahead, in step with
	// the gaits, that the walk blends into as the pace rises past it.
	Run *figure.Motion
}

// MotionNames are the stock animations' names (in data/animations) a
// rig's motions are made from: the idle, the gaits in order, and the
// run.
var MotionNames = []string{"idle", "walk", "strafe-left", "walk-back", "strafe-right", "run"}

// Set puts the motion of the stock animation named in its place.
func (m *Motions) Set(name string, mo *figure.Motion) error {
	switch name {
	case "idle":
		m.Idle = mo
		return nil
	case "run":
		m.Run = mo
		return nil
	}
	for g, n := range gaitNames {
		if n == name {
			m.Gaits[g] = mo
			return nil
		}
	}
	return fmt.Errorf("humanrig: no motion %q", name)
}

// Tuning is how a rig moves and looks. Angles are in radians, times in
// seconds and lengths in meters.
type Tuning struct {
	// Accel is the most the body's velocity changes a second (m/s²), and
	// Decel how hard it slows on arrival.
	Accel, Decel float64
	// TurnRate is the fastest the body turns (rad/s) going, and
	// TurnInPlace standing (stepping round as it turns); TurnAccel how fast
	// that rate changes (rad/s²), and TurnGain how fast it closes on the
	// heading it wants (1/s).
	TurnRate, TurnInPlace, TurnAccel, TurnGain float64
	// Start is how far off the target must be to set out for it, and
	// Arrive how near it counts as there.
	Start, Arrive float64
	// Bias is how much each gait is disliked, as degrees of looking away
	// from the focus it is worth; Switch is how much better (the same
	// way) another gait must be to switch to it.
	Bias   [numGaits]float64
	Switch float64
	// TurnToFocus is how far the focus may be from the way the body faces
	// standing before it turns to face it, and Faced how near facing it
	// is enough.
	TurnToFocus, Faced float64
	// The tiers of attention: how far each may turn (Torso and Head
	// yaw; HeadUp and HeadDown pitch; Eyes yaw, EyesPitch pitch), how fast
	// each closes on its aim (the time constant), and how fast at most
	// (rad/s). HeadEasy is how far the head turns before the torso helps.
	Torso, Head, HeadUp, HeadDown, Eyes, EyesPitch, HeadEasy float64
	TorsoTime, HeadTime, EyesTime                            float64
	TorsoRate, HeadRate, EyesRate                            float64
	// LockFeet holds the planted feet (see feet.go). A held foot may
	// turn Pivot from the motion's and be Slide from it before it
	// slides. In the air it comes to the motion's foot with time constant
	// SwingTime. Standing, a foot steps when it is StepDist or StepTurn
	// from where the idle puts it, taking StepTime and lifting
	// StepHeight, to where the idle will put it once the body has turned
	// the rest of the way (at most StepLead of the turn ahead); and the
	// other follows if it is StepAfter of that far.
	LockFeet                        bool
	Pivot, Slide, SwingTime         float64
	StepDist, StepTurn              float64
	StepTime, StepHeight, StepAfter float64
	StepLead                        float64
	// Breathing (see breath.go). Activity is how fast the motions turn
	// her limbs and spine (rad/s, smoothed over ActivityTime) that is
	// full effort (effort goes as its square); exertion rises towards effort with time constant
	// ExertRise and falls with ExertFall. She takes BreathRest breaths a
	// second at rest and BreathHard spent, Inhale of each breathing in at
	// rest (half, spent), BreathDepth as deep at rest as spent. A full
	// breath arches the chest BreathChest and raises the shoulders
	// BreathShoulders; past JawFrom of exertion, the jaw opens up to
	// BreathJaw.
	Activity, ActivityTime                           float64
	ExertRise, ExertFall                             float64
	BreathRest, BreathHard, Inhale, BreathDepth      float64
	BreathChest, BreathShoulders, BreathJaw, JawFrom float64
}

const deg = math.Pi / 180

// DefaultTuning is a woman walking at an easy pace.
func DefaultTuning() Tuning {
	return Tuning{
		Accel: 1.6, Decel: 1.2,
		TurnRate: 160 * deg, TurnInPlace: 100 * deg, TurnAccel: 600 * deg, TurnGain: 5,
		Start: 0.3, Arrive: 0.06,
		Bias:        [numGaits]float64{0, 30, 50, 30},
		Switch:      15,
		TurnToFocus: 75 * deg, Faced: 5 * deg,
		Torso: 30 * deg, Head: 65 * deg, HeadUp: 35 * deg, HeadDown: 45 * deg,
		Eyes: 35 * deg, EyesPitch: 25 * deg, HeadEasy: 45 * deg,
		TorsoTime: 0.45, HeadTime: 0.18, EyesTime: 0.025,
		TorsoRate: 100 * deg, HeadRate: 300 * deg, EyesRate: 900 * deg,
		LockFeet: true, Pivot: 60 * deg, Slide: 0.35, SwingTime: 0.08,
		StepDist: 0.2, StepTurn: 45 * deg,
		StepTime: 0.35, StepHeight: 0.07, StepAfter: 0.3, StepLead: 75 * deg,
		Activity: 1.8, ActivityTime: 0.5, ExertRise: 6, ExertFall: 15,
		BreathRest: 0.25, BreathHard: 0.75, Inhale: 0.4, BreathDepth: 0.3,
		BreathChest: 4 * deg, BreathShoulders: 3 * deg, BreathJaw: 8 * deg, JawFrom: 0.4,
	}
}

// Rig moves and points one body. Its methods are not safe for concurrent
// use.
type Rig struct {
	Tuning Tuning

	body    Body
	motions Motions
	bones   struct {
		spine      []int
		spineShare []float64
		neck, head int
		eyes       [2]int
	}

	pos              vec3.T // on the floor (y 0)
	heading, turning float64
	want             float64 // the heading it is turning to
	vel              vec3.T
	move, focus      vec3.T
	hasMove          bool
	hasFocus         bool

	going   bool
	gait    Gait
	turnFor bool // turning on the spot to face the focus
	phase   float64
	idleT   float64
	pace    float64
	blend   Blend

	att Attention

	breath  breath
	feet    [2]foot
	stepped int // the foot that last stepped standing, while the other may follow; or -1
}

// Attention is where the tiers of attention are turned, from the pose
// the motions give: the torso's and the head's yaw (to the left) and the
// head's pitch (up), and each eye's yaw and their pitch, in the head.
type Attention struct {
	Torso, HeadYaw, HeadPitch float64
	EyeYaw                    [2]float64
	EyePitch                  float64
	// Off is how far (radians) the eyes' aim is from the focus when they
	// have turned.
	Off float64
}

// Blend is how the motions were mixed at the last step: the gaits'
// weights, then the idle's; how much of the walk's weight was the run's;
// and the gait chosen to go by.
type Blend struct {
	Gaits [numGaits]float64
	Idle  float64
	Run   float64
	Gait  Gait
}

// New is a rig for body b, standing at at (on the floor) facing heading
// (radians to the left of +z), playing motions m.
func New(b Body, m Motions, at vec3.T, heading float64) (*Rig, error) {
	r := &Rig{Tuning: DefaultTuning(), body: b, motions: m, heading: heading}
	r.pos = vec3.T{at[0], 0, at[2]}
	if err := r.check(); err != nil {
		return nil, err
	}
	s := b.Skeleton
	bone := func(n string) (int, error) {
		if i := s.Bone(n); i >= 0 {
			return i, nil
		}
		return 0, fmt.Errorf("humanrig: the skeleton has no bone %q", n)
	}
	var err error
	// The upper spine turns the torso, more of it higher.
	for _, sp := range []struct {
		n string
		w float64
	}{{"spine03", 0.25}, {"spine02", 0.35}, {"spine01", 0.4}} {
		i, err := bone(sp.n)
		if err != nil {
			return nil, err
		}
		r.bones.spine = append(r.bones.spine, i)
		r.bones.spineShare = append(r.bones.spineShare, sp.w)
	}
	if r.bones.neck, err = bone("neck01"); err != nil {
		return nil, err
	}
	if r.bones.head, err = bone("head"); err != nil {
		return nil, err
	}
	for i, n := range []string{"eye.L", "eye.R"} {
		if r.bones.eyes[i], err = bone(n); err != nil {
			return nil, err
		}
	}
	if err := r.newFeet(); err != nil {
		return nil, err
	}
	if err := r.newBreath(); err != nil {
		return nil, err
	}
	r.stepped = -1
	r.move = r.pos
	return r, nil
}

func (r *Rig) check() error {
	if r.motions.Idle == nil {
		return fmt.Errorf("humanrig: no idle motion")
	}
	travels := func(name string, m *figure.Motion) error {
		if m == nil {
			return fmt.Errorf("humanrig: no %s motion", name)
		}
		if !m.Loops || m.Travel.Norm() == 0 {
			return fmt.Errorf("humanrig: %s does not loop and travel", name)
		}
		return nil
	}
	for g, m := range r.motions.Gaits {
		if err := travels(Gait(g).String(), m); err != nil {
			return err
		}
	}
	if err := travels("run", r.motions.Run); err != nil {
		return err
	}
	if r.runSpeed() <= r.speed(Walk) {
		return fmt.Errorf("humanrig: the run is no faster than the walk")
	}
	return nil
}

// SetMotion swaps in the motion of the stock animation named (its solve
// finished, say).
func (r *Rig) SetMotion(name string, m *figure.Motion) error {
	ms := r.motions
	if err := ms.Set(name, m); err != nil {
		return err
	}
	old := r.motions
	r.motions = ms
	if err := r.check(); err != nil {
		r.motions = old
		return err
	}
	return nil
}

// MoveTo sets the point (on the floor) to walk to.
func (r *Rig) MoveTo(p vec3.T) { r.move, r.hasMove = vec3.T{p[0], 0, p[2]}, true }

// Stop drops the move target: the body slows to a stand where it is.
func (r *Rig) Stop() { r.hasMove = false }

// Focus sets the point to attend to.
func (r *Rig) Focus(p vec3.T) { r.focus, r.hasFocus = p, true }

// Unfocus drops the focus: the body looks where its motions do.
func (r *Rig) Unfocus() { r.hasFocus = false }

// Place is where the body is: its frame (its feet on the floor, facing
// +z) in the world, for Figure.Step.
func (r *Rig) Place() mh.Affine {
	return mh.Affine{R: mh.AxisAngle(vec3.T{0, 1, 0}, r.heading), T: r.pos}
}

// Position, Heading and Velocity are the body's place on the floor, the
// way it faces (radians to the left of +z) and its velocity.
func (r *Rig) Position() vec3.T { return r.pos }
func (r *Rig) Heading() float64 { return r.heading }
func (r *Rig) Velocity() vec3.T { return r.vel }

// Moving reports whether the body is going to its target.
func (r *Rig) Moving() bool { return r.going }

// Blend and Attention are how the last step mixed the motions and
// turned the attention.
func (r *Rig) Blend() Blend         { return r.blend }
func (r *Rig) Attention() Attention { return r.att }

// Step moves the body on dt seconds: it is the pose and the body's
// offset in the model's frame (for Figure.Posed), and Place is where
// that frame is now.
func (r *Rig) Step(dt float64) (mh.Pose, vec3.T) {
	r.locomote(dt)
	pose, off := r.motionPose(dt)
	r.exertion(pose, dt)
	r.plant(pose, off, dt)
	r.breathe(pose, dt)
	r.attend(pose, off, dt)
	return pose, off
}

// yawOf is the yaw of direction d (to the left of +z).
func yawOf(d vec3.T) float64 { return math.Atan2(d[0], d[2]) }

// wrap is angle a in (-π, π].
func wrap(a float64) float64 { return math.Remainder(a, 2*math.Pi) }

func clamp(x, lo, hi float64) float64 { return min(max(x, lo), hi) }

// along is the unit direction of yaw y on the floor.
func along(y float64) vec3.T { return vec3.T{math.Sin(y), 0, math.Cos(y)} }

// speed is gait g's speed in its motion (m/s).
func (r *Rig) speed(g Gait) float64 {
	m := r.motions.Gaits[g]
	return m.Travel.Norm() / m.Seconds()
}

// runSpeed is the run's speed in its motion (m/s).
func (r *Rig) runSpeed() float64 {
	m := r.motions.Run
	return m.Travel.Norm() / m.Seconds()
}

// SetPace sets the speed to go at (m/s): up to the run's ahead, and up
// to each other gait's own; 0 is the walk's.
func (r *Rig) SetPace(speed float64) { r.pace = max(speed, 0) }

// Pace is the speed it goes at, as SetPace set it (0, the walk's).
func (r *Rig) Pace() float64 { return r.pace }

// top is how fast gait g goes at the pace.
func (r *Rig) top(g Gait) float64 {
	p := r.pace
	if p == 0 {
		p = r.speed(Walk)
	}
	if g == Walk {
		return min(p, r.runSpeed())
	}
	return min(p, r.speed(g))
}

// locomote steers: the heading the body wants and the velocity it wants,
// each reached as fast as the tuning lets.
func (r *Rig) locomote(dt float64) {
	tn := &r.Tuning
	to := vec3.SubVV(r.move, r.pos)
	to[1] = 0
	dist := to.Norm()
	setOut := false
	switch {
	case !r.hasMove:
		r.going = false
	case !r.going && dist > tn.Start:
		r.going = true
		setOut = r.vel.Norm() < 0.05
	case r.going && dist < tn.Arrive:
		r.going = false
	}
	want := r.heading
	var wantV vec3.T
	if r.going {
		toYaw := yawOf(to)
		r.gait = r.chooseGait(toYaw)
		if setOut {
			// The foot on the side it goes to steps first.
			lead := 1
			if math.Sin(toYaw-r.heading) > 0.1 {
				lead = 0
			}
			r.phase = startPhase(r.motions.Gaits[r.gait], lead)
		}
		want = toYaw - gaitDir[r.gait]
		r.turnFor = false
		// Go the way the gait goes from the way the body faces now (it
		// arcs as the body turns), slower the further that is off the
		// target, and slowing to stop at it.
		dir := r.heading + gaitDir[r.gait]
		off := wrap(toYaw - dir)
		dir += clamp(off, -20*deg, 20*deg)
		s := min(r.top(r.gait), math.Sqrt(2*tn.Decel*max(dist-tn.Arrive/2, 0)))
		wantV = vec3.MulVS(along(dir), s*max(0, math.Cos(off)))
	} else if r.hasFocus {
		f := vec3.SubVV(r.focus, r.pos)
		e := wrap(yawOf(f) - r.heading)
		if math.Abs(e) > tn.TurnToFocus {
			r.turnFor = true
		}
		if r.turnFor {
			want = yawOf(f)
			if math.Abs(e) < tn.Faced {
				r.turnFor = false
			}
		}
	}
	// The heading: its rate of turn closes on what closes the heading,
	// within its own limits.
	r.want = want
	e := wrap(want - r.heading)
	most := tn.TurnRate
	if !r.going {
		most = tn.TurnInPlace
	}
	wantRate := clamp(e*tn.TurnGain, -most, most)
	r.turning += clamp(wantRate-r.turning, -tn.TurnAccel*dt, tn.TurnAccel*dt)
	r.heading = wrap(r.heading + r.turning*dt)
	// The velocity: momentum.
	dv := vec3.SubVV(wantV, r.vel)
	if l, most := dv.Norm(), tn.Accel*dt; l > most {
		dv = vec3.MulVS(dv, most/l)
	}
	r.vel = vec3.AddVV(r.vel, dv)
	r.pos = vec3.AddVV(r.pos, vec3.MulVS(r.vel, dt))
}

// chooseGait is the gait to go towards yaw toYaw by: the one that leaves
// the focus least far from the way the body faces, each gait's bias
// added, with a margin to switch.
func (r *Rig) chooseGait(toYaw float64) Gait {
	tn := &r.Tuning
	if !r.hasFocus {
		return Walk
	}
	fy := yawOf(vec3.SubVV(r.focus, r.pos))
	cost := func(g Gait) float64 {
		return math.Abs(wrap(fy-(toYaw-gaitDir[g])))/deg + tn.Bias[g]
	}
	best := r.gait
	if !r.going {
		best = Walk
	}
	bc := cost(best) - tn.Switch
	for g := range numGaits {
		if c := cost(g); c < bc {
			best, bc = g, c
		}
	}
	return best
}

// motionPose mixes the motions for the body's velocity: the two gaits
// either side of the way it goes (relative to the way it faces), in
// step, each in place, then that with the idle by how fast it goes.
func (r *Rig) motionPose(dt float64) (mh.Pose, vec3.T) {
	ms := &r.motions
	r.idleT += dt
	idle, idleOff := ms.Idle.At(r.idleT)
	// The velocity in the body's frame.
	c, s := math.Cos(r.heading), math.Sin(r.heading)
	v := r.vel
	lx, lz := c*v[0]-s*v[2], s*v[0]+c*v[2]
	sp := math.Hypot(lx, lz)
	r.blend = Blend{Gait: r.gait}
	if sp < 1e-4 {
		r.blend.Idle = 1
		return idle, idleOff
	}
	a := math.Mod(math.Atan2(lx, lz)/(math.Pi/2)+4, 4) // in quarter turns
	g0 := Gait(int(a) % 4)
	g1 := (g0 + 1) % numGaits
	u := a - math.Floor(a)
	u = u * u * (3 - 2*u)
	share := [numGaits]float64{}
	share[g0], share[g1] = 1-u, u
	full := r.speed(g0)*(1-u) + r.speed(g1)*u
	// Faster than the walk ahead, the walk's share runs, by as much as
	// makes up the speed.
	var run float64
	vw, vr := r.speed(Walk), r.runSpeed()
	if om := share[Walk]; om > 0 && sp > full {
		run = clamp((sp-full)/(om*(vr-vw)), 0, 1)
		full += om * run * (vr - vw)
	}
	w := clamp(sp/full, 0, 1)
	// The rounds go at their cadence; going slower shortens the stride,
	// by the idle's share.
	seconds := func(g Gait) float64 {
		if g == Walk {
			return ms.Gaits[Walk].Seconds()*(1-run) + ms.Run.Seconds()*run
		}
		return ms.Gaits[g].Seconds()
	}
	round := seconds(g0)*(1-u) + seconds(g1)*u
	r.phase = math.Mod(r.phase+dt/round, 1)
	inPlace := func(m *figure.Motion) (mh.Pose, vec3.T) {
		p, off := m.At(r.phase * m.Seconds())
		return p, vec3.SubVV(off, vec3.MulVS(m.Travel, r.phase))
	}
	at := func(g Gait) (mh.Pose, vec3.T) {
		p, off := inPlace(ms.Gaits[g])
		if g == Walk && run > 0 {
			rp, rOff := inPlace(ms.Run)
			p, off = figure.BlendPoses(p, off, rp, rOff, run)
		}
		return p, off
	}
	p0, o0 := at(g0)
	p1, o1 := at(g1)
	gp, gOff := figure.BlendPoses(p0, o0, p1, o1, u)
	r.blend.Gaits[g0] += (1 - u) * w
	r.blend.Gaits[g1] += u * w
	r.blend.Idle = 1 - w
	r.blend.Run = run
	return figure.BlendPoses(idle, idleOff, gp, gOff, w)
}

// approach moves x towards aim, closing with time constant tau but no
// faster than rate.
func approach(x, aim, dt, tau, rate float64) float64 {
	step := (aim - x) * (1 - math.Exp(-dt/tau))
	return x + clamp(step, -rate*dt, rate*dt)
}

// toModel is world point p in the model's frame.
func (r *Rig) toModel(p vec3.T) vec3.T {
	pl := r.Place()
	m := mat33.MulMV(mat33.Transpose(pl.R), vec3.SubVV(p, pl.T))
	return vec3.AddVV(m, vec3.T{0, r.body.Ground, 0})
}

// attend turns the torso, the head and the eyes on top of pose towards
// the focus, each tier from where it was.
func (r *Rig) attend(pose mh.Pose, off vec3.T, dt float64) {
	tn := &r.Tuning
	s, joints := r.body.Skeleton, r.body.Joints
	solve := func() []mh.Affine {
		g := s.Solve(joints, pose)
		for i := range g {
			g[i].T = vec3.AddVV(g[i].T, off)
		}
		return g
	}
	eyeAt := func(g []mh.Affine, i int) vec3.T {
		b := r.bones.eyes[i]
		return g[b].Apply(joints[s.Bones[b].HeadJoint])
	}
	g := solve()
	var aim [3]float64 // torso, head yaw, head pitch
	var focus vec3.T
	if r.hasFocus {
		focus = r.toModel(r.focus)
		mid := vec3.MulVS(vec3.AddVV(eyeAt(g, 0), eyeAt(g, 1)), 0.5)
		d := vec3.SubVV(focus, mid)
		fwd := mat33.MulMV(g[r.bones.head].R, vec3.T{0, 0, 1})
		e := wrap(yawOf(d) - yawOf(fwd))
		// Right behind, keep turning the way the head is.
		if math.Abs(e) > 0.8*math.Pi && e*r.att.HeadYaw < 0 {
			e -= math.Copysign(2*math.Pi, e)
		}
		pitch := math.Atan2(d[1], math.Hypot(d[0], d[2])) - math.Atan2(fwd[1], math.Hypot(fwd[0], fwd[2]))
		aim[0] = math.Copysign(clamp(math.Abs(e)-tn.HeadEasy, 0, tn.Torso), e)
		aim[1] = clamp(e-r.att.Torso, -tn.Head, tn.Head)
		aim[2] = clamp(pitch, -tn.HeadDown, tn.HeadUp)
	}
	a := &r.att
	a.Torso = approach(a.Torso, aim[0], dt, tn.TorsoTime, tn.TorsoRate)
	a.HeadYaw = approach(a.HeadYaw, aim[1], dt, tn.HeadTime, tn.HeadRate)
	a.HeadPitch = approach(a.HeadPitch, aim[2], dt, tn.HeadTime, tn.HeadRate)

	up := vec3.T{0, 1, 0}
	for k, b := range r.bones.spine {
		s.Rotate(joints, pose, b, up, a.Torso*r.bones.spineShare[k])
	}
	s.Rotate(joints, pose, r.bones.neck, up, 0.4*a.HeadYaw)
	s.Rotate(joints, pose, r.bones.head, up, 0.6*a.HeadYaw)
	// Up is about the head's left-to-right, the other way.
	g = solve()
	side := mat33.MulMV(g[r.bones.neck].R, vec3.T{1, 0, 0})
	s.Rotate(joints, pose, r.bones.neck, side, -0.4*a.HeadPitch)
	s.Rotate(joints, pose, r.bones.head, side, -0.6*a.HeadPitch)

	// The eyes take the rest, each from where it is.
	g = solve()
	hr := g[r.bones.head].R
	var eyeYaw [2]float64
	var eyePitch float64
	if r.hasFocus {
		for i := range 2 {
			d := mat33.MulMV(mat33.Transpose(hr), vec3.SubVV(focus, eyeAt(g, i)))
			eyeYaw[i] = clamp(math.Atan2(d[0], d[2]), -tn.Eyes, tn.Eyes)
			eyePitch += 0.5 * clamp(math.Atan2(d[1], math.Hypot(d[0], d[2])), -tn.EyesPitch, tn.EyesPitch)
		}
	}
	for i := range 2 {
		a.EyeYaw[i] = approach(a.EyeYaw[i], eyeYaw[i], dt, tn.EyesTime, tn.EyesRate)
	}
	a.EyePitch = approach(a.EyePitch, eyePitch, dt, tn.EyesTime, tn.EyesRate)
	hup, hside := mat33.MulMV(hr, up), mat33.MulMV(hr, vec3.T{1, 0, 0})
	for i, b := range r.bones.eyes {
		s.Rotate(joints, pose, b, hup, a.EyeYaw[i])
		s.Rotate(joints, pose, b, hside, -a.EyePitch)
	}
	a.Off = 0
	if r.hasFocus {
		g = solve()
		for i := range 2 {
			look := mat33.MulMV(g[r.bones.eyes[i]].R, vec3.T{0, 0, 1})
			d := vec3.Normalize(vec3.SubVV(focus, eyeAt(g, i)))
			a.Off = max(a.Off, math.Acos(clamp(vec3.IProd(look, d), -1, 1)))
		}
	}
}
