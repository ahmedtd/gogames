package biomech

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/ahmedtd/gogames/lib/anim"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// The stock walking-around animations (docs/animation.md, "The
// library"), made for the viewer's default woman by two generators:
// gaits (walking, running, backwards and sideways) and idles (standing).
// Set BIOMECH_GAITS to a directory to write them there
// (data/animations).

// poser poses a body by its parts: feet placed and the legs reaching
// them, the chest held, the head looking, the arms hung.
type poser struct {
	t      *testing.T
	m      *Model
	s      *mh.Skeleton
	root   int
	feet   [2]int
	sides  [2]string
	limbs  map[string]mh.Limb
	rest   []mh.Affine
	down   vec3.T // the rest feet onto the floor
	spine  []int
	center vec3.T // the root's head, the body's turns' centre
}

func newPoser(t *testing.T, m *Model) *poser {
	t.Helper()
	q := &poser{t: t, m: m, s: m.skel, root: m.Parts[0].Root, feet: [2]int{m.FootL, m.FootR}, sides: [2]string{".L", ".R"}, limbs: m.skel.Limbs()}
	q.rest = m.Solve(mh.Pose{}, vec3.T{})
	restLow := math.Inf(1)
	for _, f := range q.feet {
		for _, p := range m.Soles[f] {
			restLow = min(restLow, q.rest[m.Parts[f].Root].Apply(p)[1])
		}
	}
	q.down = vec3.T{0, m.Ground - restLow, 0}
	q.spine = []int{q.bone("spine05"), q.bone("spine04"), q.bone("spine03"), q.bone("spine02"), q.bone("spine01")}
	q.center = m.joints[q.s.Bones[q.root].HeadJoint]
	return q
}

func (q *poser) bone(n string) int {
	b := q.s.Bone(n)
	if b < 0 {
		q.t.Fatalf("no bone %s", n)
	}
	return b
}

// sole is a point of foot's sole posed by g: 0 the heel, 1 the toes'
// tips, 2 the ball (between its sides), 3 the middle.
func (q *poser) sole(g []mh.Affine, foot, i int) vec3.T {
	pts := q.m.Soles[foot]
	switch i {
	case 2:
		return g[q.m.Parts[foot].Root].Apply(vec3.MulVS(vec3.AddVV(pts[2], pts[3]), 0.5))
	case 3:
		return g[q.m.Parts[foot].Root].Apply(soleMiddle(pts))
	}
	return g[q.m.Parts[foot].Root].Apply(pts[i])
}

// foot is foot's transform from rest: turned by yaw degrees to its left
// about its sole's middle, moved by at (from where it stands at rest, on
// the floor), and turned down (or up, negative) by pitch degrees about a
// point of its sole (sole's).
func (q *poser) foot(foot, pivot int, yaw, pitch float64, at vec3.T) mh.Affine {
	p := q.sole(q.rest, foot, pivot)
	if yaw == 0 {
		to := vec3.AddVV(vec3.AddVV(p, q.down), at)
		return mh.RotateAbout(mh.AxisAngle(vec3.T{1, 0, 0}, pitch*deg), p).Then(mh.Affine{R: mat33.Identity(), T: vec3.SubVV(to, p)})
	}
	y := mh.AxisAngle(vec3.T{0, 1, 0}, yaw*deg)
	F := mh.RotateAbout(y, q.sole(q.rest, foot, 3)).Then(mh.Affine{R: mat33.Identity(), T: vec3.AddVV(q.down, at)})
	return F.Then(mh.RotateAbout(mh.AxisAngle(mat33.MulMV(y, vec3.T{1, 0, 0}), pitch*deg), F.Apply(p)))
}

// reach poses side's leg (0 left) so its foot is at F, the body moved
// by off after the bones; it returns how far (m) the ankle is from
// where F puts it.
func (q *poser) reach(p mh.Pose, side int, F mh.Affine, off vec3.T) float64 {
	foot := q.feet[side]
	l := q.limbs["leg"+q.sides[side]]
	q.m.lim.SetAngles(p, l.Lower, 10, 0, 0) // bent forward, to start
	fb := q.m.Parts[foot].Root
	ankle := vec3.SubVV(F.Apply(q.m.joints[q.s.Bones[fb].HeadJoint]), off)
	for range 3 {
		q.s.SolveLimb(q.m.joints, p, q.m.lim, l, ankle, false)
		g := q.m.Solve(p, vec3.T{})
		p[fb] = mat33.MulMM(mat33.Transpose(g[q.s.Bones[fb].Parent].R), F.R)
		q.m.lim.Clamp(p, fb)
	}
	g := q.m.Solve(p, vec3.T{})
	return vec3.SubVV(g[fb].Apply(q.m.joints[q.s.Bones[fb].HeadJoint]), ankle).Norm()
}

// arm hangs side's arm: out from the side and forward (degrees, the
// shoulder's A and B), the elbow bent, the fingers curled into a loose
// fist (their middle joints by curl, the others and the thumb's less).
func (q *poser) arm(p mh.Pose, side int, out, forward, elbow, curl float64) {
	sd := q.sides[side]
	q.m.lim.SetAngles(p, q.bone("upperarm01"+sd), out, forward, 0)
	q.m.lim.SetAngles(p, q.bone("lowerarm01"+sd), elbow, 0, 0)
	if curl == 0 {
		return
	}
	for f := 2; f <= 5; f++ {
		for j, share := range []float64{0.7, 1, 0.6} {
			q.m.lim.SetAngles(p, q.bone(fmt.Sprintf("finger%d-%d%s", f, j+1, sd)), share*curl, 0, 0)
		}
	}
	q.m.lim.SetAngles(p, q.bone("finger1-2"+sd), 0.4*curl, 0, 0)
	q.m.lim.SetAngles(p, q.bone("finger1-3"+sd), 0.4*curl, 0, 0)
}

// chest holds the chest by the spine, its bend and turn shared over its
// bones: the shoulders' line tilted by tilt degrees (up to the left) and
// turned to the left by yaw, the spine bent forward by flex (back,
// negative) in all.
func (q *poser) chest(p mh.Pose, tilt, yaw, flex float64) {
	n := float64(len(q.spine))
	set := func(bend, twist float64) {
		for _, b := range q.spine {
			q.m.lim.SetAngles(p, b, flex/n, bend/n, twist/n)
		}
	}
	shoulders := func(bend, twist float64) (tl, yw float64) {
		set(bend, twist)
		g := q.m.Solve(p, vec3.T{})
		l := g[q.bone("upperarm01.L")].Apply(q.m.joints[q.s.Bones[q.bone("upperarm01.L")].HeadJoint])
		r := g[q.bone("upperarm01.R")].Apply(q.m.joints[q.s.Bones[q.bone("upperarm01.R")].HeadJoint])
		d := vec3.SubVV(l, r)
		return math.Atan2(d[1], d[0]) / deg, math.Atan2(-d[2], d[0]) / deg
	}
	bend, twist := 0.0, 0.0
	for range 3 {
		bend = bisect(func(b float64) float64 { tl, _ := shoulders(b, twist); return tl - tilt }, [2]float64{-40, 40})
		twist = bisect(func(tw float64) float64 { _, y := shoulders(bend, tw); return y - yaw }, [2]float64{-40, 40})
	}
	set(bend, twist)
}

// look turns the head, by the neck's twist and its own, to face yaw
// degrees to the left of ahead (+z), and tips it down by pitch.
func (q *poser) look(p mh.Pose, yaw, pitch float64) {
	neck, head := q.bone("neck01"), q.bone("head")
	set := func(tw float64) {
		q.m.lim.SetAngles(p, neck, 0, 0, 0.4*tw)
		q.m.lim.SetAngles(p, head, pitch, 0, 0.6*tw)
	}
	facing := func(tw float64) float64 {
		set(tw)
		f := mat33.MulMV(q.m.Solve(p, vec3.T{})[head].R, vec3.T{0, 0, 1})
		return math.Remainder(math.Atan2(f[0], f[2])/deg-yaw, 360)
	}
	set(bisect(facing, [2]float64{-58, 58}))
}

// turned is a pose and offset made facing ahead, turned yaw degrees to
// the left about the body's centre: the whole body, by its root.
func (q *poser) turned(p mh.Pose, off vec3.T, yaw float64) vec3.T {
	r := mh.AxisAngle(vec3.T{0, 1, 0}, yaw*deg)
	if b, ok := p[q.root]; ok {
		p[q.root] = mat33.MulMM(r, b)
	} else {
		p[q.root] = r
	}
	return mat33.MulMV(r, off)
}

// gait is a cycle of steps, walking or running, forwards, backwards or
// to the side, as the gait generator makes it: eight keys a round (each
// step's four poses), looping, travelling two steps a round. The feet
// are placed (feet: planted where they strike, rolling over and off
// them, and swinging through) and the legs reach them; the pelvis goes
// along evenly, rises and falls through the step (height), sways out
// over the stance foot, turns with the stride and drops a little on the
// side of the leg swinging. The chest keeps level and turns a little
// against the pelvis, and the arms swing against the legs. The feet's
// contacts are set: each planted from its strike until it leaves the
// floor.
type gait struct {
	name string
	// frames is the round's length at 30 frames a second; travel its two
	// steps (m), in the direction dir (degrees to the left of ahead: 180
	// backwards, 90 to the left).
	frames int
	travel float64
	dir    float64
	// hips (degrees to the left) turns the body from ahead, the stride
	// still going dir; feetYaw turns the feet (from ahead, too); look
	// keeps the head facing ahead.
	hips, feetYaw float64
	look          bool
	// feet are where a foot is at each eighth of its cycle, from its
	// strike (0) on.
	feet [8]gaitFoot
	// off is the last frame the left foot is planted, from its strike at
	// 0; the right's is half a round on.
	off int
	// inset is how far (m) in from where it stands at rest each foot is
	// planted, towards the line of travel.
	inset float64
	// height is the pelvis's height (m, from where it stands at rest) at
	// each step's four poses; over is the eighth at which it is over the
	// left foot.
	height [4]float64
	over   int
	// sway (m) is how far the pelvis goes out over the stance foot;
	// turn and drop (degrees) its turn with the stride and its drop on
	// the swinging side; lean (degrees) the body's forward lean; chest
	// (degrees) the chest's turn against the pelvis.
	sway, turn, drop, lean, chest float64
	// The arms: out from the sides and their swing forward and back
	// about forward (degrees, the shoulder's A and B; a swing negative
	// swings the arm forward with its own leg), and the elbow's bend,
	// more by elbowSwing as the arm swings forward.
	armOut, armSwing, armForward, elbow, elbowSwing float64
	// curl (degrees) curls the fingers.
	curl float64
}

// gaitFoot is where a foot is at an eighth of its cycle: turned up
// (negative) or down by pitch degrees about a point of its sole (pivot: 0
// the heel, 1 the toes' tips, 2 the ball), that point a fraction along of
// the way from where the foot is planted to where it is planted next (a
// round's travel on) and up off the floor.
type gaitFoot struct {
	pivot     int
	pitch     float64
	along, up float64
}

// walkGait is a woman's walk with a little hip swing: 1.1 m/s, two steps
// of 0.53 s a round, a cadence of 112 steps a minute.
var walkGait = gait{
	name: "walk", frames: 32, travel: 1.2,
	feet: [8]gaitFoot{
		{0, -10, 0, 0},       // contact: the heel strikes, the toes up
		{0, 0, 0, 0},         // down: flat, the weight coming on
		{0, 0, 0, 0},         // passing: flat, the other foot going by
		{2, 6, 0, 0},         // up: the heel rising
		{1, 18, 0, 0},        // the other's contact: on the toes, pushing off
		{1, 45, 0.03, 0.012}, // the toes just off
		{1, 22, 0.5, 0.025},  // passing the other, clear of the floor
		{0, -8, 0.86, 0.03},  // reaching forward to strike
	},
	off: 19,
	// Nearer one line than the hips' width, as a walk with a swing of
	// the hips is; lowest as the weight comes onto the leg, highest as
	// it rises over the foot.
	inset:  0.067,
	height: [4]float64{-0.048, -0.05, -0.022, -0.012},
	over:   2,
	sway:   0.025, turn: 5, drop: 6, lean: 3, chest: 2,
	armOut: -36, armSwing: 14, elbow: -18, elbowSwing: 10,
}

// runGait is a woman's run, a jog of 2.5 m/s: two strides of 1 m a
// round of 0.8 s, a cadence of 150 steps a minute, each foot down for a
// third of the round and both in the air between.
var runGait = gait{
	name: "run", frames: 24, travel: 2.0,
	feet: [8]gaitFoot{
		{0, -8, 0, 0},        // contact: striking just ahead, on the heel
		{0, 0, 0, 0},         // the weight on it, flat
		{2, 22, 0, 0},        // pushing off the ball
		{1, 45, 0.04, 0.06},  // just off, in the air
		{1, 75, 0.2, 0.28},   // the heel kicking up behind
		{1, 45, 0.38, 0.3},   // trailing behind, folded, swinging through
		{0, 5, 0.75, 0.17},   // the knee driving forward
		{0, -10, 0.93, 0.09}, // reaching down to strike
	},
	off: 8,
	// Landing nearly on one line. The pelvis bounces: down through the
	// stance (frames -0.5 to 8.5, 0.3 s) by half a sine, 6 cm, leaving at
	// the 0.65 m/s the flight's 0.13 s takes, and up 2 cm in the air.
	inset:  0.08,
	height: [4]float64{-0.041, -0.085, -0.062, -0.018},
	over:   1,
	sway:   0.012, turn: 7, drop: 3, lean: 7, chest: 4,
	armOut: -38, armForward: -8, armSwing: 25, elbow: 55, elbowSwing: 10,
	curl: 60,
}

// walkBackGait is a woman walking backwards, 0.75 m/s: shorter, slower
// steps than forwards (two of 0.4 m a round of 1.07 s), each foot
// reaching back and landing on its toes, rolling back onto the heel as
// the body goes back over it, and leaving the floor heel last, lifted
// by the knee; the arms swing less, forward with the leg that reaches
// back. Not the walk played backwards: the weight goes onto each foot
// as it lands and the push is off the heel.
var walkBackGait = gait{
	name: "walk-back", frames: 32, travel: 0.8, dir: 180,
	feet: [8]gaitFoot{
		{1, 14, 0, 0},        // contact: the toes land behind, the heel up
		{2, 4, 0, 0},         // the weight coming on, the heel lowering
		{0, 0, 0, 0},         // flat, the other foot going by
		{0, 0, 0, 0},         // flat, the body going back over it
		{0, -12, 0, 0},       // the other's contact: on the heel, the toes up
		{0, -8, 0.04, 0.015}, // the heel just off
		{0, 4, 0.5, 0.045},   // lifted by the knee, passing the other
		{1, 10, 0.88, 0.03},  // reaching back to land
	},
	off: 19,
	// The feet a little nearer one line; the pelvis lowest as the weight
	// comes on, highest over the foot, bobbing less than forwards.
	inset:  0.04,
	height: [4]float64{-0.035, -0.04, -0.02, -0.014},
	over:   2,
	sway:   0.02, turn: 3, drop: 4, lean: 2, chest: 1,
	armOut: -36, armSwing: -8, elbow: -12, elbowSwing: 8,
}

// strafeGait is a woman walking sideways to her left (dir 90; mirrored
// for her right): the hips and chest turned 30° to the left, the feet
// 45°, the strides going straight to the left and the head facing
// ahead. Steps of 0.45 m a round of 1.07 s, 0.84 m/s, rolling heel to
// toe less than forwards.
func strafeGait(name string, side float64) gait {
	return gait{
		name: name, frames: 32, travel: 0.9, dir: 90 * side,
		hips: 30 * side, feetYaw: 45 * side, look: true,
		feet: [8]gaitFoot{
			{0, -6, 0, 0},        // contact: the heel strikes
			{0, 0, 0, 0},         // flat, the weight coming on
			{0, 0, 0, 0},         // flat, the other foot going by
			{2, 5, 0, 0},         // the heel rising
			{1, 14, 0, 0},        // on the toes, pushing off
			{1, 30, 0.03, 0.015}, // just off
			{1, 12, 0.5, 0.035},  // passing the other
			{0, -5, 0.88, 0.03},  // reaching to strike
		},
		off: 19,
		// The feet's lines spread apart, so the leg crossing over passes
		// clear of the other.
		inset:  -0.04,
		height: [4]float64{-0.035, -0.04, -0.02, -0.014},
		over:   2,
		sway:   0.015, turn: 3, drop: 4, lean: 2,
		armOut: -36, armSwing: 6, elbow: -14, elbowSwing: 5,
	}
}

var (
	strafeLeftGait  = strafeGait("strafe-left", 1)
	strafeRightGait = strafeGait("strafe-right", -1)
)

// make is the gait's animation for m's body. It is posed in the hips'
// frame (the stride going dir-hips from their ahead), then turned.
func (gt *gait) make(t *testing.T, m *Model) *anim.Animation {
	t.Helper()
	q := newPoser(t, m)
	rel := (gt.dir - gt.hips) * deg
	u := vec3.T{math.Sin(rel), 0, math.Cos(rel)} // along the stride
	// across it, to the body's left (going backwards, the stride's
	// right): the feet's inset and the pelvis's sway are to the side
	v := vec3.T{math.Cos(rel), 0, -math.Sin(rel)}
	if v[0] < 0 {
		v = vec3.MulVS(v, -1)
	}
	// Planted, the feet keep their rest places across the stride, not
	// along it (where they would make one step long and the next short).
	var across [2]vec3.T
	if rel != 0 {
		mid := vec3.MulVS(vec3.AddVV(q.sole(q.rest, q.feet[0], 3), q.sole(q.rest, q.feet[1], 3)), 0.5)
		for side, f := range q.feet {
			across[side] = vec3.MulVS(u, -vec3.IProd(vec3.SubVV(q.sole(q.rest, f, 3), mid), u))
		}
	}
	footYaw := gt.feetYaw - gt.hips

	pose := func(k int) (mh.Pose, vec3.T) {
		p := mh.Pose{}
		ph := float64(k) / 8 * 2 * math.Pi
		// The pelvis: over the left foot at its over, the right's a
		// step on; out over the stance foot; turned to the right as the
		// left leg strikes (heading turns it to its left), dropping on
		// the swinging side most just after each strike, and leaning
		// forward.
		off := vec3.AddVV(vec3.AddVV(vec3.MulVS(v, gt.sway*math.Cos(ph-math.Pi/2)), vec3.T{0, gt.height[k%4], 0}), vec3.MulVS(u, gt.travel*float64(k-gt.over)/8))
		heading := -gt.turn * math.Cos(ph)
		roll := -gt.drop * math.Cos(ph-0.2*2*math.Pi)
		p[q.root] = anim.Root{Heading: heading, Pitch: gt.lean, Roll: roll}.Rotation()
		for side := range 2 {
			k2 := (k + 4*side) % 8
			// The arms against the legs: the left forward as the right
			// leg is.
			sw := -math.Cos(float64(k2) / 8 * 2 * math.Pi)
			q.arm(p, side, gt.armOut, gt.armForward+gt.armSwing*sw, gt.elbow+gt.elbowSwing*max(sw*math.Copysign(1, gt.armSwing), 0), gt.curl)
		}
		// The chest level, turned a little against the pelvis.
		q.chest(p, 0, gt.chest*math.Cos(ph), 0)
		// The legs reach the feet: the left planted at 0 in the first
		// half of the round, the right a step on; each foot's plant is
		// the last it struck.
		for side, foot := range q.feet {
			k2 := (k + 4*side) % 8
			w := gt.feet[k2]
			at := vec3.AddVV(vec3.AddVV(vec3.MulVS(v, -gt.inset*float64(1-2*side)), vec3.MulVS(u, gt.travel*float64(k-k2)/8)), across[side])
			at = vec3.AddVV(vec3.AddVV(at, vec3.T{0, w.up, 0}), vec3.MulVS(u, w.along*gt.travel))
			q.reach(p, side, q.foot(foot, w.pivot, footYaw, w.pitch, at), off)
		}
		if gt.hips != 0 {
			off = q.turned(p, off, gt.hips)
		}
		if gt.look {
			q.look(p, 0, 0)
		}
		return p, off
	}

	n := gt.frames
	a := anim.New(gt.name, n)
	a.Loops = true
	tr := mat33.MulMV(mh.AxisAngle(vec3.T{0, 1, 0}, gt.hips*deg), vec3.MulVS(u, gt.travel))
	a.Travel = [3]float64{round4(tr[0]), round4(tr[1]), round4(tr[2])}
	for k := range 8 {
		p, off := pose(k)
		a.Insert(anim.KeyFrom(q.s, m.lim, k*n/8, anim.Groups, p, off))
	}
	// Planted from the strike to its leaving: the left from 0, the right
	// from half a round on (round the seam, if it is planted that long).
	a.Contacts = &anim.Contacts{Spans: []anim.Contact{{Limb: "foot.L", From: 0, To: gt.off}}}
	if r := n/2 + gt.off; r < n {
		a.Contacts.Spans = append(a.Contacts.Spans, anim.Contact{Limb: "foot.R", From: n / 2, To: r})
	} else {
		a.Contacts.Spans = append(a.Contacts.Spans, anim.Contact{Limb: "foot.R", From: n / 2, To: n - 1}, anim.Contact{Limb: "foot.R", From: 0, To: r - n})
	}
	return a
}

// round4 is x to a tenth of a millimetre, with no negative zero.
func round4(x float64) float64 { return math.Round(x*1e4)/1e4 + 0 }

// idle is standing in place, as the idle generator makes it: keys every
// so many frames, looping, the feet planted throughout a little turned
// out, the body breathing, shifting its weight and looking about by the
// curves given. With the weight on a foot the pelvis is over it, the
// other hip dropped and its knee easing; the shoulders tilt a little
// against the hips.
type idle struct {
	name          string
	frames, every int
	// weight is where the weight is at a frame: 1 on the left foot, -1
	// on the right, 0 on both; breath how full the lungs are (0 to 1);
	// look where the head looks (degrees to the left, and down).
	weight, breath func(f float64) float64
	look           func(f float64) (yaw, pitch float64)
	// shift (m) is how far the pelvis goes out over a foot with the
	// weight on it; drop (degrees) the other hip's drop.
	shift, drop float64
	// toeOut (degrees) turns each foot out.
	toeOut float64
	// The arms hang (as gait's).
	armOut, armForward, elbow, curl float64
}

// smooth is a smooth step between holds: v0 before t0, v1 after t1.
func smooth(t, t0, t1, v0, v1 float64) float64 {
	u := min(max((t-t0)/(t1-t0), 0), 1)
	return v0 + (v1-v0)*u*u*(3-2*u)
}

// breathing is a breath of period frames: in over the first 40%, out
// over the rest.
func breathing(period float64) func(float64) float64 {
	return func(f float64) float64 {
		u := math.Mod(f, period) / period
		if u < 0.4 {
			return 0.5 - 0.5*math.Cos(math.Pi*u/0.4)
		}
		return 0.5 + 0.5*math.Cos(math.Pi*(u-0.4)/0.6)
	}
}

func none(float64) float64 { return 0 }

var idles = []idle{
	// Standing, breathing: a breath every 4 s, the weight a little on
	// the left.
	{
		name: "idle", frames: 120, every: 12,
		weight: func(float64) float64 { return 0.25 }, breath: breathing(120),
		look:  func(float64) (float64, float64) { return 0, 0 },
		shift: 0.05, drop: 4, toeOut: 7,
		armOut: -42, armForward: 2, elbow: -10, curl: 15,
	},
	// Shifting the weight from foot to foot over 8 s, on each for a
	// while, breathing.
	{
		name: "idle-shift", frames: 240, every: 20,
		weight: func(f float64) float64 {
			if f < 150 {
				return smooth(f, 70, 110, 1, -1)
			}
			return smooth(f, 190, 230, -1, 1)
		},
		breath: breathing(120),
		look:   func(float64) (float64, float64) { return 0, 0 },
		shift:  0.05, drop: 4, toeOut: 7,
		armOut: -42, armForward: 2, elbow: -10, curl: 15,
	},
	// Looking about over 6 s: to the left, back, a glance to the right
	// and a little down, back; breathing.
	{
		name: "idle-look", frames: 180, every: 10,
		weight: func(float64) float64 { return -0.2 }, breath: breathing(90),
		look: func(f float64) (float64, float64) {
			switch {
			case f < 75:
				return smooth(f, 15, 40, 0, 40) - smooth(f, 60, 75, 0, 40), 0
			case f < 150:
				return -smooth(f, 90, 105, 0, 30) + smooth(f, 130, 150, 0, 30), smooth(f, 90, 105, 0, 8) - smooth(f, 130, 150, 0, 8)
			}
			return 0, 0
		},
		shift: 0.05, drop: 4, toeOut: 7,
		armOut: -42, armForward: 2, elbow: -10, curl: 15,
	},
}

// make is the idle's animation for m's body.
func (id *idle) make(t *testing.T, m *Model) *anim.Animation {
	t.Helper()
	q := newPoser(t, m)
	spineMid := []int{q.bone("spine03"), q.bone("spine02")}
	clavicles := []int{q.bone("clavicle.L"), q.bone("clavicle.R")}
	pose := func(f float64) (mh.Pose, vec3.T) {
		w, b := id.weight(f), id.breath(f)
		yaw, pitch := id.look(f)
		p := mh.Pose{}
		// The pelvis out over the foot the weight is on, the other hip
		// dropping, a little turned.
		p[q.root] = anim.Root{Heading: 2 * w, Pitch: 1, Roll: -id.drop * w}.Rotation()
		for side := range 2 {
			q.arm(p, side, id.armOut, id.armForward, id.elbow, id.curl)
		}
		// Breathing in, the chest rises: the back straightening, the
		// shoulders lifting; the shoulders tilt against the hips; the
		// chest turns a little with the look.
		q.chest(p, -1.5*w, 0.25*yaw, -3*b)
		for _, sb := range spineMid {
			a, bb, tw := m.lim[sb].Angles(p[sb])
			m.lim.SetAngles(p, sb, a/deg-1.5*b, bb/deg, tw/deg)
		}
		for _, c := range clavicles {
			m.lim.SetAngles(p, c, 2.5*b, 0, 0)
		}
		q.look(p, yaw, pitch)
		// The feet planted, turned out; the pelvis as high as the legs
		// reach them, the knees just soft.
		F := [2]mh.Affine{q.foot(q.feet[0], 3, id.toeOut, 0, vec3.T{}), q.foot(q.feet[1], 3, -id.toeOut, 0, vec3.T{})}
		at := func(h float64) vec3.T { return vec3.T{id.shift * w, h, 0} }
		miss := func(h float64) float64 {
			return max(q.reach(p, 0, F[0], at(h)), q.reach(p, 1, F[1], at(h))) - 0.001
		}
		h := bisect(miss, [2]float64{-0.1, 0.03}) - 0.006
		q.reach(p, 0, F[0], at(h))
		q.reach(p, 1, F[1], at(h))
		return p, at(h)
	}
	a := anim.New(id.name, id.frames)
	a.Loops = true
	for f := 0; f < id.frames; f += id.every {
		p, off := pose(float64(f))
		a.Insert(anim.KeyFrom(q.s, m.lim, f, anim.Groups, p, off))
	}
	a.Contacts = &anim.Contacts{Spans: []anim.Contact{{Limb: "foot.L", From: 0, To: id.frames - 1}, {Limb: "foot.R", From: 0, To: id.frames - 1}}}
	return a
}

// generated makes an animation for the viewer's default woman, writes
// it where BIOMECH_GAITS says, and solves it.
func generated(t *testing.T, make func(*testing.T, *Model) *anim.Animation) (*Model, *anim.Animation, *Solution) {
	t.Helper()
	woman := presetModel(t, mh.Values{"macrodetails/Gender": 0}, 0)
	a := make(t, woman)
	if d := os.Getenv("BIOMECH_GAITS"); d != "" {
		if err := a.Save(filepath.Join(d, a.Name+anim.Ext)); err != nil {
			t.Fatal(err)
		}
	}
	return woman, a, solve(t, woman, a, SolveOptions{})
}

// TestSolveWalk: the walk cycle solves with its feet planted where its
// keys put them, the floor alone holding the body up, nothing in the
// air, and its hardest frame an easy effort.
func TestSolveWalk(t *testing.T) {
	woman, a, s := generated(t, walkGait.make)
	if len(s.Flights) != 0 {
		t.Errorf("flights %+v in a walk", s.Flights)
	}
	// Pushing off, the calves work hard: about 0.6 in a walk.
	checkGait(t, woman, a, s, 0.7, 3, 5)
}

// TestSolveRun: the run cycle solves with two flights a round, the feet
// planted where its keys put them and the floor alone holding the body
// up when it is down.
func TestSolveRun(t *testing.T) {
	woman, a, s := generated(t, runGait.make)
	if len(s.Flights) != 2 {
		t.Fatalf("flights %+v, want two a round", s.Flights)
	}
	for _, fl := range s.Flights {
		t.Logf("flight %d to %d: %.2f s, rising %.1f cm, unsupported %.2f", fl.From, fl.To, fl.Seconds(a.Rate), fl.Rise*100, fl.Unsupported)
	}
	// Pushing off, the calves are near their all; and the swinging
	// foot, in the air, goes its own way a little.
	checkGait(t, woman, a, s, 1, 4, 7)
}

// TestSolveWalkBack: walking backwards goes backwards, never in the
// air, each foot landing on its toes.
func TestSolveWalkBack(t *testing.T) {
	woman, a, s := generated(t, walkBackGait.make)
	if a.Travel[2] > -0.7 || math.Abs(a.Travel[0]) > 1e-9 {
		t.Errorf("travel %v, want backwards", a.Travel)
	}
	if len(s.Flights) != 0 {
		t.Errorf("flights %+v in a walk", s.Flights)
	}
	// At each strike the toes are the lowest of the sole.
	q := newPoser(t, woman)
	for _, c := range []struct{ frame, side int }{{0, 0}, {a.Frames / 2, 1}} {
		pose, off := s.Pose(float64(c.frame))
		g := woman.Solve(pose, off)
		if h, t0 := q.sole(g, q.feet[c.side], 0)[1], q.sole(g, q.feet[c.side], 1)[1]; t0 >= h {
			t.Errorf("frame %d: the toes %.1f cm up, the heel %.1f cm, landing", c.frame, (t0-woman.Ground)*100, (h-woman.Ground)*100)
		}
	}
	checkGait(t, woman, a, s, 0.7, 3, 5)
}

// TestSolveStrafe: strafing goes to the side, the hips turned 30° to it,
// the planted feet 45° and the head facing ahead.
func TestSolveStrafe(t *testing.T) {
	for _, gt := range []gait{strafeLeftGait, strafeRightGait} {
		t.Run(gt.name, func(t *testing.T) {
			side := math.Copysign(1, gt.dir)
			woman, a, s := generated(t, gt.make)
			if a.Travel[0]*side < 0.85 || math.Abs(a.Travel[2]) > 1e-3 {
				t.Errorf("travel %v, want %.0f m to the side", a.Travel, side)
			}
			if len(s.Flights) != 0 {
				t.Errorf("flights %+v in a walk", s.Flights)
			}
			q := newPoser(t, woman)
			yawOf := func(r mat33.T, fwd vec3.T) float64 { f := mat33.MulMV(r, fwd); return math.Atan2(f[0], f[2]) / deg }
			restFoot := vec3.SubVV(q.sole(q.rest, q.feet[0], 1), q.sole(q.rest, q.feet[0], 0))
			for f := range a.Frames {
				pose, off := s.Pose(float64(f))
				g := woman.Solve(pose, off)
				if y := yawOf(g[q.root].R, vec3.T{0, 0, 1}); math.Abs(y-30*side) > 6 {
					t.Errorf("frame %d: the hips turned %.0f°", f, y)
				}
				if y := yawOf(g[q.bone("head")].R, vec3.T{0, 0, 1}); math.Abs(y) > 6 {
					t.Errorf("frame %d: the head turned %.0f° from ahead", f, y)
				}
				if f == a.Frames/4 { // the left foot flat, its weight on it
					d := mat33.MulMV(g[woman.Parts[woman.FootL].Root].R, restFoot)
					if y := math.Atan2(d[0], d[2])/deg - math.Atan2(restFoot[0], restFoot[2])/deg; math.Abs(y-45*side) > 6 {
						t.Errorf("frame %d: the left foot turned %.0f°", f, y)
					}
				}
			}
			// Stepping across the hips' ahead, the hips' sides work
			// hard.
			checkGait(t, woman, a, s, 0.9, 3, 5)
		})
	}
}

// TestSolveIdles: the idles stand in place, both feet planted
// throughout and the floor holding the body up, easily; the weight
// shifts from foot to foot in idle-shift, and the head turns in
// idle-look.
func TestSolveIdles(t *testing.T) {
	for _, id := range idles {
		t.Run(id.name, func(t *testing.T) {
			woman, a, s := generated(t, id.make)
			if a.Travel != ([3]float64{}) || len(s.Flights) != 0 {
				t.Errorf("travel %v, flights %+v", a.Travel, s.Flights)
			}
			lo, hi := math.Inf(1), math.Inf(-1)
			for f, r := range s.Results {
				if !s.Planted[0][f] || !s.Planted[1][f] {
					t.Errorf("frame %d: a foot not planted", f)
				}
				lo, hi = min(lo, r.COM[0]), max(hi, r.COM[0])
			}
			if id.name == "idle-shift" && hi-lo < 0.03 {
				t.Errorf("the centre of mass shifts %.1f cm side to side", (hi-lo)*100)
			}
			if id.name == "idle-look" {
				pose, off := s.Pose(50)
				f := mat33.MulMV(woman.Solve(pose, off)[woman.skel.Bone("head")].R, vec3.T{0, 0, 1})
				if y := math.Atan2(f[0], f[2]) / deg; y < 30 {
					t.Errorf("looking left, the head turned %.0f°", y)
				}
			}
			checkGait(t, woman, a, s, 0.4, 2, 3)
		})
	}
}

// checkGait checks a gait's solve: the floor holds the body up, the
// keys are met (within missDeg and missCM), the hardest frame takes at
// most effort, and planted feet stay put, across the seam too (a round's
// travel on, frame 0 follows the last).
func checkGait(t *testing.T, woman *Model, a *anim.Animation, s *Solution, effort, missDeg, missCM float64) {
	t.Helper()
	if err := a.Check(woman.skel, woman.lim); err != nil {
		t.Fatal(err)
	}
	for f, r := range s.Results {
		if r.Unsupported > 0.3 {
			t.Errorf("frame %d unsupported by %.2f", f, r.Unsupported)
		}
	}
	if s.WorstEffort > effort {
		t.Errorf("worst effort %.2f at frame %d", s.WorstEffort, s.Worst)
	}
	worstMiss, worstCM := 0.0, 0.0
	for i, ms := range s.Misses {
		worstMiss, worstCM = max(worstMiss, ms.Degrees), max(worstCM, ms.Centimetres)
		if ms.Degrees > missDeg || ms.Centimetres > missCM {
			t.Errorf("key %d missed by %.1f° and %.1f cm", i, ms.Degrees, ms.Centimetres)
		}
	}
	for fi, foot := range []int{woman.FootL, woman.FootR} {
		for f := range a.Frames {
			prev := (f + a.Frames - 1) % a.Frames
			if !s.Planted[fi][f] || !s.Planted[fi][prev] {
				continue
			}
			p0, o0 := s.Pose(float64(prev))
			p1, o1 := s.Pose(float64(f))
			if f == 0 {
				o0 = vec3.SubVV(o0, vec3.T(a.Travel))
			}
			g0, g1 := woman.Solve(p0, o0), woman.Solve(p1, o1)
			for _, sp := range woman.Soles[foot] {
				q0, q1 := g0[woman.Parts[foot].Root].Apply(sp), g1[woman.Parts[foot].Root].Apply(sp)
				if q1[1]-woman.Ground > ContactHeight {
					continue
				}
				if d := math.Hypot(q1[0]-q0[0], q1[2]-q0[2]); d > 0.01 {
					t.Errorf("frame %d: %s slips %.1f cm", f, woman.Parts[foot].Name, d*100)
				}
			}
		}
	}
	t.Logf("travel %v a round; %d steps; worst effort %.2f at frame %d; worst key miss %.1f°, %.1f cm", a.Travel, s.Iterations, s.WorstEffort, s.Worst, worstMiss, worstCM)
}
