package biomech

import (
	"math"
	"os"
	"testing"

	"github.com/ahmedtd/gogames/lib/anim"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// handstand is the body upside down on its palms, arms overhead, the
// palms flat on the floor and its centre of mass over them.
func handstand(t *testing.T, m *Model) []mh.Affine {
	t.Helper()
	pose, err := m.specPose(map[string][3]float64{"upperleg01": {0, 0, 0}, "upperarm01": {25, 150, 0}, "lowerarm01": {-35, 0, 0}})
	if err != nil {
		t.Fatal(err)
	}
	// Each palm up (to face the floor once the body is turned over).
	up := vec3.T{0, 1, 0}
	for _, h := range []int{m.HandL, m.HandR} {
		root := m.Parts[h].Root
		n := mat33.MulMV(m.Solve(pose, vec3.T{})[root].R, m.palmN[h])
		if ax := vec3.CProd(n, up); ax.Norm() > 1e-9 {
			m.skel.Rotate(m.joints, pose, root, ax, math.Acos(min(max(vec3.IProd(n, up), -1), 1)))
		}
	}
	g := m.Solve(pose, vec3.T{})
	flip := mh.Affine{R: mat33.T{-1, 0, 0, 0, -1, 0, 0, 0, 1}}
	for i := range g {
		g[i] = g[i].Then(flip)
	}
	// Tilt it about the palms until its centre of mass is over them, the
	// palms turned flat on the floor again each time.
	about := func(r mat33.T, at vec3.T) mh.Affine { return mh.RotateAbout(r, at) }
	for range 6 {
		low, mid := math.Inf(1), vec3.T{}
		for _, h := range []int{m.HandL, m.HandR} {
			for _, q := range m.Soles[h] {
				p := g[m.Parts[h].Root].Apply(q)
				low = min(low, p[1])
				mid = vec3.AddVV(mid, vec3.MulVS(p, 1.0/8))
			}
		}
		drop := mh.Affine{R: mat33.Identity(), T: vec3.T{0, m.Ground - low, 0}}
		tilt := about(mh.RotationBetween(vec3.SubVV(m.CenterOfMass(g), mid), up), mid)
		for i := range g {
			g[i] = g[i].Then(tilt).Then(drop)
		}
		for _, h := range []int{m.HandL, m.HandR} {
			root := m.Parts[h].Root
			n := mat33.MulMV(g[root].R, m.palmN[h])
			wrist := g[root].Apply(m.joints[m.skel.Bones[root].HeadJoint])
			g[root] = g[root].Then(about(mh.RotationBetween(n, vec3.MulVS(up, -1)), wrist))
		}
	}
	return g
}

// TestPalms: the palms face the thighs at rest, their points are on
// the hands, and a handstand is held up by them: the floor gives the
// body's weight through the palms alone, with no push from nowhere;
// with the hands not planted, nothing holds it up.
func TestPalms(t *testing.T) {
	m := testModel(t, Options{Macro: mh.DefaultFemale()})
	for _, h := range []struct {
		part int
		side float64
	}{{m.HandL, 1}, {m.HandR, -1}} {
		if n := m.palmN[h.part]; n[0]*h.side > -0.5 {
			t.Errorf("%s's palm faces %.2f, not in towards the thigh", m.Parts[h.part].Name, n)
		}
		for _, q := range m.Soles[h.part] {
			if d := vec3.SubVV(q, m.Grips[h.part]).Norm(); d > 0.08 {
				t.Errorf("%s's palm point %.3f is %.0f cm from its grip", m.Parts[h.part].Name, q, d*100)
			}
		}
	}
	g := handstand(t, m)
	r := m.dynamics(g, g, g, 1.0/30, nil, &Frame{Planted: [4]bool{false, false, true, true}})
	if r.Unsupported > 0.02 {
		t.Errorf("the handstand is unsupported by %.3f", r.Unsupported)
	}
	var up float64
	for _, c := range r.Contacts {
		if c.Part != m.HandL && c.Part != m.HandR {
			t.Errorf("the floor pushes on %s", m.Parts[c.Part].Name)
		}
		up += c.Force[1]
	}
	near(t, "the palms' push (N)", up, m.Mass*-Gravity[1], 0.01*m.Mass*-Gravity[1])
	if r := m.dynamics(g, g, g, 1.0/30, nil, &Frame{}); r.Unsupported < 5 {
		t.Errorf("with nothing planted the handstand is unsupported by only %.2f", r.Unsupported)
	}
}

// TestSolveContacts: the animation's own contacts are the solve's, not
// those proposed: standing with only the left foot planted, the body
// shifts its weight over it (it starts between the feet, some 9 cm to
// the side).
func TestSolveContacts(t *testing.T) {
	m := testModel(t, Options{Macro: mh.DefaultFemale()})
	a := anim.New("on one foot", 20)
	a.Contacts = &anim.Contacts{Spans: []anim.Contact{{Limb: anim.FootL, From: 0, To: 19}}}
	s := solve(t, m, a, SolveOptions{})
	for f := range a.Frames {
		if !s.Planted[0][f] || s.Planted[1][f] || s.Planted[2][f] || s.Planted[3][f] {
			t.Fatalf("frame %d planted %v, want the left foot alone", f, []bool{s.Planted[0][f], s.Planted[1][f], s.Planted[2][f], s.Planted[3][f]})
		}
	}
	foot := soleMiddle(m.Soles[m.FootL])
	for f, r := range s.Results {
		if r.Unsupported > 0.1 {
			t.Errorf("frame %d unsupported by %.2f", f, r.Unsupported)
		}
		g := m.Solve(s.Pose(float64(f)))
		at := g[m.Parts[m.FootL].Root].Apply(foot)
		// Across the foot, which is narrow: over it, not between the feet.
		if d := math.Abs(r.COM[0] - at[0]); d > 0.03 {
			t.Errorf("frame %d: the centre of mass is %.1f cm to the side of the left foot", f, d*100)
		}
		for _, c := range r.Contacts {
			if c.Part != m.FootL {
				t.Fatalf("frame %d: the floor pushes on %s", f, m.Parts[c.Part].Name)
			}
		}
	}
}

// jump is a standing jump: down into a crouch, up and off the floor
// with the legs straight, the body flying an apex keyed at the height
// its time in the air takes, and back down through a crouch.
func jump(t *testing.T, m *Model) *anim.Animation {
	t.Helper()
	crouch, down := standSpread(t, m, map[string][3]float64{"upperleg01": {100, 0, 0}, "lowerleg01": {95, 0, 0}}, nil)
	a := anim.New("jump", 60)
	at := func(f int, motion anim.Motion, pose mh.Pose, off vec3.T) {
		k := anim.KeyFrom(m.skel, m.lim, f, anim.Groups, pose, off)
		k.Motion = motion
		a.Insert(k)
	}
	// Off at 18 and down at 34: 16 frames in the air.
	tAir := 16 / a.Rate
	at(0, anim.MotionStop, mh.Pose{}, vec3.T{})
	at(10, anim.MotionStop, crouch, down)
	at(18, anim.MotionPass, mh.Pose{}, vec3.T{})
	at(26, "", mh.Pose{}, vec3.T{0, -Gravity[1] * tAir * tAir / 8, 0})
	at(34, anim.MotionPass, mh.Pose{}, vec3.T{})
	at(44, anim.MotionStop, crouch, down)
	at(59, anim.MotionStop, mh.Pose{}, vec3.T{})
	return a
}

// TestSolveJump: a jump's flight is found from its keys and solved
// ballistic: its centre of mass on gravity's parabola, rising as high as
// its time in the air says, with no push from nowhere.
//
// Set BIOMECH_JUMP_ANIM to a path to write the jump, stood for the
// viewer's default woman, there (data/animations/jump.anim).
func TestSolveJump(t *testing.T) {
	if p := os.Getenv("BIOMECH_JUMP_ANIM"); p != "" {
		if err := jump(t, presetModel(t, mh.Values{"macrodetails/Gender": 0}, 0)).Save(p); err != nil {
			t.Fatal(err)
		}
	}
	m := testModel(t, Options{Macro: mh.DefaultFemale()})
	a := jump(t, m)
	s := solve(t, m, a, SolveOptions{})
	if len(s.Flights) != 1 || s.Flights[0].From != 19 || s.Flights[0].To != 33 {
		t.Fatalf("flights %+v, want one from 19 to 33", s.Flights)
	}
	fl := s.Flights[0]
	tAir := fl.Seconds(a.Rate)
	near(t, "the time in the air (s)", tAir, 16/a.Rate, 1e-9)
	near(t, "the flight's rise (m)", fl.Rise, -Gravity[1]*tAir*tAir/8, 0.03)
	if fl.Unsupported > 0.2 {
		t.Errorf("the flight is unsupported by %.2f", fl.Unsupported)
	}
	for f := fl.From + 1; f < fl.To; f++ {
		acc := (s.Results[f+1].COM[1] - 2*s.Results[f].COM[1] + s.Results[f-1].COM[1]) * a.Rate * a.Rate
		if math.Abs(acc-Gravity[1]) > 1.5 {
			t.Errorf("frame %d: the centre of mass falls at %.1f m/s²", f, acc)
		}
	}
	for f, r := range s.Results {
		if r.Unsupported > 0.3 {
			t.Errorf("frame %d unsupported by %.2f", f, r.Unsupported)
		}
	}
	t.Logf("%d steps; worst effort %.2f at frame %d; flight rise %.3f m", s.Iterations, s.WorstEffort, s.Worst, fl.Rise)
}
