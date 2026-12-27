package biomech

import (
	"fmt"
	"math"
	"os"
	"testing"

	"github.com/ahmedtd/gogames/lib/anim"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// gait is a cycle of steps, walking or running, as the gait generator
// makes it: eight keys a round (each step's four poses), looping,
// travelling forward two steps a round. The feet are placed (feet:
// planted where they strike, rolling onto the toes and off them, and
// swinging through) and the legs reach them; the pelvis goes forward
// evenly, rises and falls through the step (height), sways out over the
// stance foot, turns with the stride and drops a little on the side of
// the leg swinging. The chest keeps level and turns a little against the
// pelvis, and the arms swing against the legs. The feet's contacts are
// set: each planted from its strike until its toes leave the floor.
type gait struct {
	name string
	// frames is the round's length at 30 frames a second; travel its two
	// steps (m).
	frames int
	travel float64
	// feet are where a foot is at each eighth of its cycle, from its
	// strike (0) on.
	feet [8]gaitFoot
	// off is the last frame the left foot is planted, from its strike at
	// 0; the right's is half a round on.
	off int
	// inset is how far (m) in from where it stands at rest each foot is
	// planted.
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
	// about forward (degrees, the shoulder's A and B), and the elbow's
	// bend, more by elbowSwing as the arm swings forward.
	armOut, armSwing, armForward, elbow, elbowSwing float64
	// curl (degrees) bends the fingers into a loose fist: their middle
	// joints by it, the others and the thumb's less.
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

// make is the gait's animation for m's body.
func (gt *gait) make(t *testing.T, m *Model) *anim.Animation {
	t.Helper()
	s := m.skel
	bone := func(n string) int {
		b := s.Bone(n)
		if b < 0 {
			t.Fatalf("no bone %s", n)
		}
		return b
	}
	root := m.Parts[0].Root
	feet := [2]int{m.FootL, m.FootR}
	sides := [2]string{".L", ".R"}
	limbs := s.Limbs()
	rest := m.Solve(mh.Pose{}, mh.V3{})
	sole := func(g []mh.Affine, foot int, i int) mh.V3 {
		pts := m.Soles[foot]
		if i == 2 { // the ball: between its sides
			return g[m.Parts[foot].Root].Apply(pts[2].Add(pts[3]).Scale(0.5))
		}
		return g[m.Parts[foot].Root].Apply(pts[i])
	}
	// The rest feet stood on the floor.
	restLow := math.Inf(1)
	for _, f := range feet {
		for _, q := range m.Soles[f] {
			restLow = min(restLow, rest[m.Parts[f].Root].Apply(q)[1])
		}
	}
	down := mh.V3{0, m.Ground - restLow, 0}

	// footAt is foot's transform at phase k2 of its cycle, planted at
	// plant (its offset from rest along the floor) for the round.
	footAt := func(foot, k2 int, plant mh.V3) mh.Affine {
		w := gt.feet[k2]
		pivot := sole(rest, foot, w.pivot)
		at := pivot.Add(down).Add(plant).Add(mh.V3{0, w.up, w.along * gt.travel})
		return mh.RotateAbout(mh.AxisAngle(mh.V3{1, 0, 0}, w.pitch*deg), pivot).Then(mh.Affine{R: mh.Identity3(), T: at.Sub(pivot)})
	}

	pose := func(k int) (mh.Pose, mh.V3) {
		p := mh.Pose{}
		ph := float64(k) / 8 * 2 * math.Pi
		// The pelvis: over the left foot at its over, the right's a
		// step on; out over the stance foot; turned to the right as the
		// left leg strikes (heading turns it to its left), dropping on
		// the swinging side most just after each strike, and leaning
		// forward.
		off := mh.V3{gt.sway * math.Cos(ph-math.Pi/2), gt.height[k%4], gt.travel * float64(k-gt.over) / 8}
		heading := -gt.turn * math.Cos(ph)
		roll := -gt.drop * math.Cos(ph-0.2*2*math.Pi)
		p[root] = anim.Root{Heading: heading, Pitch: gt.lean, Roll: roll}.Rotation()
		for side := range 2 {
			k2 := (k + 4*side) % 8
			// The arms against the legs: the left forward as the right
			// leg is.
			sw := -math.Cos(float64(k2) / 8 * 2 * math.Pi)
			m.lim.SetAngles(p, bone("upperarm01"+sides[side]), gt.armOut, gt.armForward+gt.armSwing*sw, 0)
			m.lim.SetAngles(p, bone("lowerarm01"+sides[side]), gt.elbow+gt.elbowSwing*max(sw, 0), 0, 0)
			if gt.curl != 0 {
				for f := 2; f <= 5; f++ {
					for j, share := range []float64{0.7, 1, 0.6} {
						m.lim.SetAngles(p, bone(fmt.Sprintf("finger%d-%d%s", f, j+1, sides[side])), share*gt.curl, 0, 0)
					}
				}
				m.lim.SetAngles(p, bone("finger1-2"+sides[side]), 0.4*gt.curl, 0, 0)
				m.lim.SetAngles(p, bone("finger1-3"+sides[side]), 0.4*gt.curl, 0, 0)
			}
		}
		// The chest level, turned a little against the pelvis, by the
		// spine's bend and twist shared over its bones.
		spine := []int{bone("spine05"), bone("spine04"), bone("spine03"), bone("spine02"), bone("spine01")}
		set := func(bend, twist float64) {
			for _, b := range spine {
				m.lim.SetAngles(p, b, 0, bend/float64(len(spine)), twist/float64(len(spine)))
			}
		}
		shoulders := func(bend, twist float64) (tilt, yaw float64) {
			set(bend, twist)
			g := m.Solve(p, mh.V3{})
			l := g[bone("upperarm01.L")].Apply(m.joints[s.Bones[bone("upperarm01.L")].HeadJoint])
			r := g[bone("upperarm01.R")].Apply(m.joints[s.Bones[bone("upperarm01.R")].HeadJoint])
			d := l.Sub(r)
			return math.Atan2(d[1], d[0]) / deg, math.Atan2(-d[2], d[0]) / deg
		}
		want := gt.chest * math.Cos(ph) // turned to the left as the left leg strikes
		bend, twist := 0.0, 0.0
		for range 3 {
			bend = bisect(func(b float64) float64 { tl, _ := shoulders(b, twist); return tl }, [2]float64{-40, 40})
			twist = bisect(func(tw float64) float64 { _, y := shoulders(bend, tw); return y - want }, [2]float64{-40, 40})
		}
		set(bend, twist)
		// The legs reach the feet: the left planted at 0 in the first
		// half of the round, the right a step on; each foot's plant is
		// the last it struck.
		for side, foot := range feet {
			k2 := (k + 4*side) % 8
			plant := mh.V3{-gt.inset * float64(1-2*side), 0, gt.travel * float64(k-k2) / 8}
			F := footAt(foot, k2, plant)
			l := limbs["leg"+sides[side]]
			m.lim.SetAngles(p, l.Lower, 10, 0, 0) // bent forward, to start
			fb := m.Parts[foot].Root
			ankle := F.Apply(m.joints[s.Bones[fb].HeadJoint]).Sub(off)
			for range 3 {
				s.SolveLimb(m.joints, p, m.lim, l, ankle, false)
				g := m.Solve(p, mh.V3{})
				p[fb] = g[s.Bones[fb].Parent].R.Transpose().Mul(F.R)
				m.lim.Clamp(p, fb)
			}
		}
		return p, off
	}

	n := gt.frames
	a := anim.New(gt.name, n)
	a.Loops = true
	a.Travel = [3]float64{0, 0, gt.travel}
	for k := range 8 {
		p, off := pose(k)
		a.Insert(anim.KeyFrom(s, m.lim, k*n/8, anim.Groups, p, off))
	}
	// Planted from the strike to the toes' leaving: the left from 0,
	// the right from half a round on (round the seam, if it is planted
	// that long).
	a.Contacts = &anim.Contacts{Spans: []anim.Contact{{Limb: "foot.L", From: 0, To: gt.off}}}
	if r := n/2 + gt.off; r < n {
		a.Contacts.Spans = append(a.Contacts.Spans, anim.Contact{Limb: "foot.R", From: n / 2, To: r})
	} else {
		a.Contacts.Spans = append(a.Contacts.Spans, anim.Contact{Limb: "foot.R", From: n / 2, To: n - 1}, anim.Contact{Limb: "foot.R", From: 0, To: r - n})
	}
	return a
}

// TestSolveWalk: the walk cycle solves with its feet planted where its
// keys put them, the floor alone holding the body up, nothing in the
// air, and its hardest frame an easy effort.
//
// Set BIOMECH_WALK_ANIM to a path to write the walk, stood for the
// viewer's default woman, there (data/animations/walk.anim).
func TestSolveWalk(t *testing.T) {
	woman := presetModel(t, mh.Values{"macrodetails/Gender": 0}, 0)
	a := walkGait.make(t, woman)
	if p := os.Getenv("BIOMECH_WALK_ANIM"); p != "" {
		if err := a.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.Check(woman.skel, woman.lim); err != nil {
		t.Fatal(err)
	}
	s := solve(t, woman, a, SolveOptions{})
	if len(s.Flights) != 0 {
		t.Errorf("flights %+v in a walk", s.Flights)
	}
	// Pushing off, the calves work hard: about 0.6 in a walk.
	checkGait(t, woman, a, s, 0.7, 3, 5)
}

// TestSolveRun: the run cycle solves with two flights a round, the feet
// planted where its keys put them and the floor alone holding the body
// up when it is down.
//
// Set BIOMECH_RUN_ANIM to a path to write the run, stood for the
// viewer's default woman, there (data/animations/run.anim).
func TestSolveRun(t *testing.T) {
	woman := presetModel(t, mh.Values{"macrodetails/Gender": 0}, 0)
	a := runGait.make(t, woman)
	if p := os.Getenv("BIOMECH_RUN_ANIM"); p != "" {
		if err := a.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	s := solve(t, woman, a, SolveOptions{})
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

// checkGait checks a gait's solve: the floor holds the body up, the
// keys are met (within missDeg and missCM), the hardest frame takes at most
// effort, and planted
// feet stay put, across the seam too (a round's travel on, frame 0
// follows the last).
func checkGait(t *testing.T, woman *Model, a *anim.Animation, s *Solution, effort, missDeg, missCM float64) {
	t.Helper()
	for f, r := range s.Results {
		if r.Unsupported > 0.3 {
			t.Errorf("frame %d unsupported by %.2f", f, r.Unsupported)
		}
	}
	if s.WorstEffort > effort {
		t.Errorf("worst effort %.2f at frame %d", s.WorstEffort, s.Worst)
	}
	worstMiss := 0.0
	for i, ms := range s.Misses {
		worstMiss = max(worstMiss, ms.Degrees)
		if ms.Degrees > missDeg || ms.Centimetres > missCM {
			t.Errorf("key %d missed by %.1f° and %.1f cm", i, ms.Degrees, ms.Centimetres)
		}
	}
	// Planted, the feet stay put, across the seam too: a round's travel
	// on, frame 0 follows the last.
	for fi, foot := range []int{woman.FootL, woman.FootR} {
		for f := range a.Frames {
			prev := (f + a.Frames - 1) % a.Frames
			if !s.Planted[fi][f] || !s.Planted[fi][prev] {
				continue
			}
			p0, o0 := s.Pose(float64(prev))
			p1, o1 := s.Pose(float64(f))
			if f == 0 {
				o0 = o0.Sub(mh.V3(a.Travel))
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
	t.Logf("travel %.2f m a round; %d steps; worst effort %.2f at frame %d; worst key miss %.1f°", a.Travel[2], s.Iterations, s.WorstEffort, s.Worst, worstMiss)
}
