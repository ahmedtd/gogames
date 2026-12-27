package biomech

import (
	"math"
	"os"
	"testing"

	"github.com/ahmedtd/gogames/lib/anim"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// walkFrames is the cycle's length at 30 frames a second: two steps of
// 0.53 s, a cadence of 112 steps a minute; walkTravel its two steps (m),
// a walk of 1.1 m/s.
const (
	walkFrames = 32
	walkTravel = 1.2
)

// walkFoot is where a foot is at each eighth of its cycle, from its heel
// striking (0) through its toes leaving the floor (just past 1/2) and
// its swing: turned up (negative) or down by pitch degrees about a point
// of its sole (pivot: 0 the heel, 1 the toes' tips, 2 the ball), that
// point a fraction along of the way from where the foot is planted to
// where it is planted next (a round's travel on) and up off the floor.
type walkFoot struct {
	pivot     int
	pitch     float64
	along, up float64
}

var walkFeet = [8]walkFoot{
	{0, -10, 0, 0},       // contact: the heel strikes, the toes up
	{0, 0, 0, 0},         // down: flat, the weight coming on
	{0, 0, 0, 0},         // passing: flat, the other foot going by
	{2, 6, 0, 0},         // up: the heel rising
	{1, 18, 0, 0},        // the other's contact: on the toes, pushing off
	{1, 45, 0.03, 0.012}, // the toes just off
	{1, 22, 0.5, 0.025},  // passing the other, clear of the floor
	{0, -8, 0.86, 0.03},  // reaching forward to strike
}

// walkInset is how far (m) in from where it stands at rest each foot
// is planted: nearer one line than the hips' width, as a walk with a
// swing of the hips does.
const walkInset = 0.067

// walkHeight is the pelvis's height (m, from where it stands at rest)
// at each step's contact, down, passing and up poses: lowest as the
// weight comes onto the leg, highest as it rises over the foot.
var walkHeight = [4]float64{-0.048, -0.05, -0.022, -0.012}

// walk is a walk cycle for m's body, a woman's, with a little hip
// swing: eight keys a cycle (each step's contact, down, passing and up
// poses), looping, travelling forward two steps a round. The feet are
// placed (walkFeet: planted where they strike, rolling from the heel
// onto the ball and off the toes, and swinging through) and the legs
// reach them; the pelvis goes forward evenly, rises and falls through
// the step, sways out over the stance foot, turns with the stride and
// drops a little on the side of the leg swinging. The chest keeps level
// and turns a little against the pelvis, and the arms swing against the
// legs. The feet's contacts are set: each planted from its heel striking
// until its toes leave the floor.
func walk(t *testing.T, m *Model) *anim.Animation {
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
		w := walkFeet[k2]
		pivot := sole(rest, foot, w.pivot)
		at := pivot.Add(down).Add(plant).Add(mh.V3{0, w.up, w.along * walkTravel})
		return mh.RotateAbout(mh.AxisAngle(mh.V3{1, 0, 0}, w.pitch*deg), pivot).Then(mh.Affine{R: mh.Identity3(), T: at.Sub(pivot)})
	}

	pose := func(k int) (mh.Pose, mh.V3) {
		p := mh.Pose{}
		ph := float64(k) / 8 * 2 * math.Pi
		// The pelvis: over the left foot at the left's passing (k 2),
		// the right's a step on at 6; out over the stance foot; turned
		// to the right as the left leg strikes (heading turns it to its
		// left), dropping on the swinging side most just after each
		// strike, and leaning a little forward.
		off := mh.V3{0.025 * math.Cos(ph-math.Pi/2), walkHeight[k%4], walkTravel * float64(k-2) / 8}
		heading := -5 * math.Cos(ph)
		roll := -6 * math.Cos(ph-0.2*2*math.Pi)
		p[root] = anim.Root{Heading: heading, Pitch: 3, Roll: roll}.Rotation()
		for side := range 2 {
			k2 := (k + 4*side) % 8
			// The arms against the legs: the left forward as the right
			// leg is.
			sw := -math.Cos(float64(k2) / 8 * 2 * math.Pi)
			m.lim.SetAngles(p, bone("upperarm01"+sides[side]), -36, 14*sw, 0)
			m.lim.SetAngles(p, bone("lowerarm01"+sides[side]), -18+10*max(sw, 0), 0, 0)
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
		want := 2 * math.Cos(ph) // turned to the left as the left leg strikes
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
			plant := mh.V3{-walkInset * float64(1-2*side), 0, walkTravel * float64(k-k2) / 8}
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

	a := anim.New("walk", walkFrames)
	a.Loops = true
	a.Travel = [3]float64{0, 0, walkTravel}
	for k := range 8 {
		p, off := pose(k)
		a.Insert(anim.KeyFrom(s, m.lim, k*walkFrames/8, anim.Groups, p, off))
	}
	// Planted from the heel's strike to the toes' leaving, just past
	// the half: 0 to 19 for the left foot, 16 to 35 (round the seam) for
	// the right.
	off := walkFrames * 19 / 32
	a.Contacts = &anim.Contacts{Spans: []anim.Contact{
		{Limb: "foot.L", From: 0, To: off},
		{Limb: "foot.R", From: walkFrames / 2, To: walkFrames - 1},
		{Limb: "foot.R", From: 0, To: off - walkFrames/2},
	}}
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
	a := walk(t, woman)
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
	for f, r := range s.Results {
		if r.Unsupported > 0.3 {
			t.Errorf("frame %d unsupported by %.2f", f, r.Unsupported)
		}
	}
	// Pushing off, the calves work hard: about 0.6 in a walk.
	if s.WorstEffort > 0.7 {
		t.Errorf("worst effort %.2f at frame %d, for a walk", s.WorstEffort, s.Worst)
	}
	worstMiss := 0.0
	for i, ms := range s.Misses {
		worstMiss = max(worstMiss, ms.Degrees)
		if ms.Degrees > 3 || ms.Centimetres > 5 {
			t.Errorf("key %d missed by %.1f° and %.1f cm", i, ms.Degrees, ms.Centimetres)
		}
	}
	// Planted, the feet stay put, across the seam too: a round's travel
	// on, frame 0 follows frame 31.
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
