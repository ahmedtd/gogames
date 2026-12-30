package figure

import (
	"testing"

	"github.com/ahmedtd/gogames/lib/anim"
	"github.com/ahmedtd/gogames/lib/biomech"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/vec3"
)

// mechanism is the base body's model, without a renderer.
func mechanism(t *testing.T) (*biomech.Model, *mh.Skeleton, []vec3.T) {
	t.Helper()
	a := testAssets(t)
	m := a.Model
	joints := m.Skeleton.JointPositions(m.Base.Verts)
	bm, err := biomech.New(m.Skeleton, m.Base, m.Base.Verts[:m.BodyVerts], joints, m.Skeleton.Limits(joints), biomech.Options{Macro: mh.DefaultFemale()})
	if err != nil {
		t.Fatal(err)
	}
	return bm, m.Skeleton, joints
}

// swing is the left arm raised and lowered, and the body stepping
// aside, over 30 frames.
func swing(loops bool) *anim.Animation {
	a := anim.New("swing", 30)
	a.Loops = loops
	arm := func(f int, up float64, x float64) anim.Key {
		return anim.Key{Frame: f, Groups: []string{"root", "arm.L"}, Root: anim.Root{Pos: [3]float64{x, 0, 0}},
			Joints: map[string]anim.Angles{"upperarm01.L": {A: up}, "lowerarm01.L": {A: up / 2}}}
	}
	a.Keys = []anim.Key{arm(0, 0, 0), arm(15, 70, 0.1)}
	if !loops {
		a.Keys = append(a.Keys, arm(29, 20, 0.2))
	}
	return a
}

// heads are the bones' heads in a pose at a place.
func heads(s *mh.Skeleton, joints []vec3.T, pose mh.Pose, place vec3.T) []vec3.T {
	g := s.Solve(joints, pose)
	out := make([]vec3.T, len(g))
	for i, b := range s.Bones {
		out[i] = vec3.AddVV(g[i].Apply(joints[b.HeadJoint]), place)
	}
	return out
}

func farthest(a, b []vec3.T) float64 {
	d := 0.0
	for i := range a {
		d = max(d, vec3.SubVV(a[i], b[i]).Norm())
	}
	return d
}

// TestMotion: a solve baked, written and read back plays the solve's
// poses at its frames, blends between them, wraps a loop and holds the
// ends of what doesn't loop; the bake knows its animation; and the
// player fades one motion into the next.
func TestMotion(t *testing.T) {
	bm, s, joints := mechanism(t)
	for _, loops := range []bool{false, true} {
		a := swing(loops)
		sol := bm.SolveAnimation(a, biomech.SolveOptions{Stop: func() bool { return true }})
		bake := bm.Bake(a, sol, mh.Values{"macrodetails/Gender": 0})
		data, err := bake.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		back, err := anim.ParseBake(data)
		if err != nil {
			t.Fatal(err)
		}
		mo, err := MotionOf(s, back)
		if err != nil {
			t.Fatal(err)
		}
		if back.Of != a.Fingerprint() || back.Body["macrodetails/Gender"] != 0 || back.Loops != loops {
			t.Errorf("bake of %q, body %v, loops %v", back.Of, back.Body, back.Loops)
		}
		for f := range a.Frames {
			pose, place := mo.At(float64(f) / a.Rate)
			want, wplace := sol.Pose(float64(f))
			if d := farthest(heads(s, joints, pose, place), heads(s, joints, want, wplace)); d > 1e-4 {
				t.Errorf("loops %v, frame %d: the bones are %.2g m from the solve's", loops, f, d)
			}
		}
		// Half way between two frames, half way between their poses.
		p0, l0 := mo.At(7 / a.Rate)
		p1, l1 := mo.At(8 / a.Rate)
		ph, lh := mo.At(7.5 / a.Rate)
		bp, bl := BlendPoses(p0, l0, p1, l1, 0.5)
		if d := farthest(heads(s, joints, ph, lh), heads(s, joints, bp, bl)); d > 1e-4 {
			t.Errorf("loops %v: between frames %.2g m off the blend", loops, d)
		}
		if loops {
			// Across the seam: half way from the last frame to the first.
			n := float64(a.Frames)
			pl, ll := mo.At((n - 1) / a.Rate)
			pf, lf := mo.At(0)
			ps, ls := mo.At((n - 0.5) / a.Rate)
			bp, bl := BlendPoses(pl, ll, pf, lf, 0.5)
			if d := farthest(heads(s, joints, ps, ls), heads(s, joints, bp, bl)); d > 1e-4 {
				t.Errorf("across the seam %.2g m off the blend of the last frame and the first", d)
			}
		}
		end, endPlace := mo.At(mo.Seconds())
		start, startPlace := mo.At(0)
		last, lastPlace := mo.At(float64(a.Frames-1) / a.Rate)
		switch d0, d1 := farthest(heads(s, joints, end, endPlace), heads(s, joints, start, startPlace)), farthest(heads(s, joints, end, endPlace), heads(s, joints, last, lastPlace)); {
		case loops && d0 > 1e-6:
			t.Errorf("a loop's end is %.2g m from its start", d0)
		case !loops && d1 > 1e-6:
			t.Errorf("the end is %.2g m from the last frame", d1)
		}
	}
	// The fingerprint follows the keys, not the name.
	a, b := swing(false), swing(false)
	b.Name = "another"
	if a.Fingerprint() != b.Fingerprint() {
		t.Error("renaming changed the fingerprint")
	}
	b.Keys[1].Joints["upperarm01.L"] = anim.Angles{A: 71}
	if a.Fingerprint() == b.Fingerprint() {
		t.Error("a key's change kept the fingerprint")
	}

	// The player: one motion, then another faded in over half a second.
	one := bake(t, bm, s, swing(false))
	two := bake(t, bm, s, swing(true))
	var p Player
	p.Play(one, 0.5)
	p.Step(0.4)
	if pose, place := p.Pose(); farthest(heads(s, joints, pose, place), headsAt(s, joints, one, 0.4)) > 1e-9 {
		t.Error("the first motion isn't playing")
	}
	p.Play(two, 0.5)
	if pose, place := p.Pose(); farthest(heads(s, joints, pose, place), headsAt(s, joints, one, 0.4)) > 1e-9 {
		t.Error("the fade doesn't start from the first motion")
	}
	p.Step(0.25)
	pose, place := p.Pose()
	mid := heads(s, joints, pose, place)
	if farthest(mid, headsAt(s, joints, one, 0.65)) < 1e-3 || farthest(mid, headsAt(s, joints, two, 0.25)) < 1e-3 {
		t.Error("half way through the fade is one motion or the other")
	}
	p.Step(0.3)
	if pose, place := p.Pose(); farthest(heads(s, joints, pose, place), headsAt(s, joints, two, 0.55)) > 1e-9 {
		t.Error("after the fade, the second motion isn't playing alone")
	}
	if p.Done() {
		t.Error("done before the loop's round")
	}
	p.Step(two.Seconds())
	if !p.Done() {
		t.Error("not done after a round")
	}

	// A loop that travels: a round on, half a metre on; played again
	// after a round, it goes on from there, without a jump.
	tr := swing(true)
	tr.Travel = [3]float64{0, 0, 0.5}
	walker := bake(t, bm, s, tr)
	_, p0 := walker.At(0)
	if _, p1 := walker.At(walker.Seconds()); vec3.SubVV(vec3.SubVV(p1, p0), vec3.T{0, 0, 0.5}).Norm() > 1e-9 {
		t.Errorf("a round on, the place %v from %v", p1, p0)
	}
	var w Player
	w.Play(walker, 0.3)
	w.Step(walker.Seconds())
	_, before := w.Pose()
	w.Play(walker, 0.3)
	if _, after := w.Pose(); vec3.SubVV(after, before).Norm() > 1e-9 {
		t.Errorf("played again, the place jumps from %v to %v", before, after)
	}
	w.Step(0.5)
	_, now := w.Pose()
	if _, want := walker.At(0.5); vec3.SubVV(now, vec3.AddVV(want, vec3.T{0, 0, 0.5})).Norm() > 1e-9 || w.Place() != (vec3.T{0, 0, 0.5}) {
		t.Errorf("the second round at %v, want %v on from the first's", now, want)
	}
}

func bake(t *testing.T, bm *biomech.Model, s *mh.Skeleton, a *anim.Animation) *Motion {
	t.Helper()
	mo, err := MotionOf(s, bm.Bake(a, bm.SolveAnimation(a, biomech.SolveOptions{Stop: func() bool { return true }}), nil))
	if err != nil {
		t.Fatal(err)
	}
	return mo
}

func headsAt(s *mh.Skeleton, joints []vec3.T, m *Motion, t float64) []vec3.T {
	pose, place := m.At(t)
	return heads(s, joints, pose, place)
}
