package anim

import (
	"math"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

var (
	modelOnce sync.Once
	model     *mh.Model
	modelErr  error
)

// rig is the default body's skeleton and limits.
func rig(t *testing.T) (*mh.Skeleton, mh.Limits) {
	t.Helper()
	modelOnce.Do(func() {
		var d string
		if d, modelErr = mh.FindDataDir(); modelErr == nil {
			model, modelErr = mh.Load(d)
		}
	})
	if modelErr != nil {
		t.Skip(modelErr)
	}
	s := model.Skeleton
	return s, s.Limits(s.JointPositions(model.Base.Verts))
}

// TestGroups: every jointed bone of the body is in a group, each sided
// group has its side's bones only, and the face and toes are in none.
func TestGroups(t *testing.T) {
	s, lim := rig(t)
	gb := GroupBones(s, lim)
	for _, g := range Groups {
		if len(gb[g]) == 0 {
			t.Errorf("group %s has no bones", g)
		}
		for _, b := range gb[g] {
			name := s.Bones[b].Name
			if side := g[len(g)-2:]; side == ".L" || side == ".R" {
				if !strings.HasSuffix(name, side) {
					t.Errorf("%s in group %s", name, g)
				}
			}
		}
	}
	for b, bone := range s.Bones {
		g := GroupOf(s, lim, b)
		if lim[b].Kind != mh.NoLimit && g == "" {
			t.Errorf("jointed bone %s in no group", bone.Name)
		}
		if g != "" && g != GroupRoot && lim[b].Kind == mh.NoLimit {
			t.Errorf("bone %s without a joint frame in group %s", bone.Name, g)
		}
	}
	for _, name := range []string{"toe1-1.L", "eye.R", "tongue00", "breast.L"} {
		if g := GroupOf(s, lim, s.Bone(name)); g != "" {
			t.Errorf("%s in group %s", name, g)
		}
	}
	if g := GroupOf(s, lim, s.Bone("finger3-2.R")); g != "hand.R" {
		t.Errorf("finger3-2.R in group %q", g)
	}
}

// TestSample: each joint moves on its own keys' schedule, through its
// keys exactly, held outside them, eased at the ends, without
// overshooting, and within its limits.
func TestSample(t *testing.T) {
	s, lim := rig(t)
	a := New("test", 61)
	a.Keys = []Key{
		{Frame: 0, Groups: []string{"arm.L", "leg.L", GroupRoot}, Joints: map[string]Angles{"upperarm01.L": {A: -40}, "upperleg01.L": {A: 10}}},
		{Frame: 10, Groups: []string{"leg.L"}, Joints: map[string]Angles{"upperleg01.L": {A: 40}}},
		{Frame: 12, Groups: []string{"leg.L"}, Joints: map[string]Angles{"upperleg01.L": {A: 41}}},
		{Frame: 30, Groups: []string{"arm.L", "leg.L", GroupRoot}, Joints: map[string]Angles{"upperarm01.L": {A: 80}, "upperleg01.L": {A: 40}, "lowerleg01.L": {A: 170}},
			Root: Root{Pos: [3]float64{0, 0, 1.5}, Heading: 90}},
	}
	if err := a.Check(s, lim); err != nil {
		t.Fatal(err)
	}
	c := Bind(a, s, lim)
	arm, leg, knee, root := s.Bone("upperarm01.L"), s.Bone("upperleg01.L"), s.Bone("lowerleg01.L"), s.Bone("root")
	angle := func(p mh.Pose, b int) float64 {
		m, ok := p[b]
		if !ok {
			return 0
		}
		a, _, _ := lim[b].Angles(m)
		return a / deg
	}
	near := func(what string, got, want, tol float64) {
		t.Helper()
		if math.Abs(got-want) > tol {
			t.Errorf("%s = %.4f, want %.4f", what, got, want)
		}
	}
	for _, k := range a.Keys {
		p, _ := c.Sample(float64(k.Frame))
		if j, ok := k.Joints["upperleg01.L"]; ok {
			near("leg at a key", angle(p, leg), j.A, 1e-6)
		}
	}
	// The arm, keyed at 0 and 30 only, eases between them: half way at
	// 15, slow near the ends.
	p, _ := c.Sample(15)
	near("arm half way", angle(p, arm), 20, 1e-6)
	p1, _ := c.Sample(1)
	if d := angle(p1, arm) + 40; d <= 0 || d > 1.5 {
		t.Errorf("arm moved %.3f° in the first frame: not eased in", d)
	}
	// The leg, keyed four times, swings at its own pace, and doesn't
	// pass its peak at 12 for the steep rise into it.
	for f := 0.0; f <= 30; f += 0.25 {
		p, _ := c.Sample(f)
		if x := angle(p, leg); x > 41+1e-9 || x < 10-1e-9 {
			t.Fatalf("leg at %.4f° at frame %g: overshot its keys", x, f)
		}
	}
	// The knee, keyed past its limit, is held at it.
	p, _ = c.Sample(30)
	near("knee at its limit", angle(p, knee), lim[knee].RangeA[1]/deg, 1e-6)
	// Held after the last key; the root turned and moved.
	p, r := c.Sample(45)
	near("arm held", angle(p, arm), 80, 1e-6)
	near("root forward", r.Pos[2], 1.5, 1e-12)
	near("heading", r.Heading, 90, 1e-9)
	fwd := mat33.MulMV(p[root], vec3.T{0, 0, 1})
	if math.Abs(fwd[0]-1) > 1e-9 {
		t.Errorf("heading 90 turns forward to %v, want +x (the body's left)", fwd)
	}
	// Bones no key sets are at rest.
	if _, ok := p[s.Bone("upperarm01.R")]; ok {
		t.Error("the unkeyed right arm is posed")
	}
}

// TestRoot: heading, pitch and roll round-trip through a rotation, and
// mean what they say.
func TestRoot(t *testing.T) {
	for _, r := range []Root{{Heading: 30, Pitch: 20, Roll: -15}, {Heading: -170, Pitch: -80, Roll: 120}, {Pitch: 90}} {
		var got Root
		got.SetRotation(r.Rotation())
		m, n := r.Rotation(), got.Rotation()
		for i := range m {
			if math.Abs(m[i]-n[i]) > 1e-9 {
				t.Fatalf("%+v came back as %+v", r, got)
			}
		}
	}
	up := mat33.MulMV(Root{Pitch: 30}.Rotation(), vec3.T{0, 1, 0})
	if up[2] <= 0 {
		t.Errorf("pitch leans up to %v: not forward (+z)", up)
	}
	up = mat33.MulMV(Root{Roll: 30}.Rotation(), vec3.T{0, 1, 0})
	if up[0] <= 0 {
		t.Errorf("roll leans up to %v: not to the left (+x)", up)
	}
}

// TestKeyRoundTrip: a key read from a pose, saved and loaded, samples
// back to the pose.
func TestKeyRoundTrip(t *testing.T) {
	s, lim := rig(t)
	pose := mh.Pose{}
	lim.SetAngles(pose, s.Bone("upperarm01.R"), 60, 20, -10)
	lim.SetAngles(pose, s.Bone("lowerarm01.R"), 45, 0, 0)
	lim.SetAngles(pose, s.Bone("head"), 10, 0, 20)
	lim.SetAngles(pose, s.Bone("foot.L"), 10, 0, 0) // not keyed
	pose[s.Bone("root")] = Root{Heading: 45, Pitch: 5}.Rotation()
	k := KeyFrom(s, lim, 12, []string{"head", "arm.R", GroupRoot}, pose, vec3.T{0.1, 0, 0.2})
	if !slices.Equal(k.Groups, []string{GroupRoot, "head", "arm.R"}) {
		t.Errorf("groups %v, not in the panel's order", k.Groups)
	}
	if _, ok := k.Joints["foot.L"]; ok {
		t.Error("the key took a bone outside its groups")
	}
	a := New("round trip", 30)
	a.Insert(k)
	path := filepath.Join(t.TempDir(), "a"+Ext)
	if err := a.Save(path); err != nil {
		t.Fatal(err)
	}
	b, err := Load(path, s, lim)
	if err != nil {
		t.Fatal(err)
	}
	p, r := Bind(b, s, lim).Sample(12)
	if r.Pos != [3]float64{0.1, 0, 0.2} {
		t.Errorf("root at %v", r.Pos)
	}
	for _, name := range []string{"upperarm01.R", "lowerarm01.R", "head", "root"} {
		bi := s.Bone(name)
		m, n := pose[bi], p[bi]
		for i := range m {
			if math.Abs(m[i]-n[i]) > 1e-3 {
				t.Errorf("%s: %v came back as %v", name, m, n)
				break
			}
		}
	}
	if _, ok := p[s.Bone("foot.L")]; ok {
		t.Error("foot.L posed")
	}
}

// TestCheck: what doesn't fit the skeleton is refused.
func TestCheck(t *testing.T) {
	s, lim := rig(t)
	for _, c := range []struct {
		what string
		k    []Key
	}{
		{"unknown group", []Key{{Frame: 0, Groups: []string{"tail"}}}},
		{"unknown bone", []Key{{Frame: 0, Groups: []string{"head"}, Joints: map[string]Angles{"antenna": {}}}}},
		{"bone outside its groups", []Key{{Frame: 0, Groups: []string{"head"}, Joints: map[string]Angles{"foot.L": {}}}}},
		{"bone without a joint frame", []Key{{Frame: 0, Groups: []string{"head"}, Joints: map[string]Angles{"eye.L": {}}}}},
		{"keys out of order", []Key{{Frame: 5}, {Frame: 5}}},
		{"key past the end", []Key{{Frame: 30}}},
	} {
		a := New("bad", 30)
		a.Keys = c.k
		if a.Check(s, lim) == nil {
			t.Errorf("%s: accepted", c.what)
		}
	}
	if _, err := Parse([]byte(`{"version": 99}`)); err == nil {
		t.Error("another version accepted")
	}
}

// TestEdits: insert keeps frame order and replaces a key at its frame;
// retime stops short of the neighbours.
func TestEdits(t *testing.T) {
	a := New("edits", 60)
	for _, f := range []int{30, 0, 50, 10} {
		a.Insert(Key{Frame: f})
	}
	a.Insert(Key{Frame: 10, Groups: []string{"head"}})
	if len(a.Keys) != 4 || a.KeyAt(10) != 1 || len(a.Keys[1].Groups) != 1 || a.KeyAt(20) != -1 {
		t.Fatalf("keys %+v", a.Keys)
	}
	a.Retime(1, 40)
	if a.Keys[1].Frame != 29 {
		t.Errorf("retimed to %d, want 29 (short of the key at 30)", a.Keys[1].Frame)
	}
	a.Retime(3, 99)
	if a.Keys[3].Frame != 59 {
		t.Errorf("retimed to %d, want 59 (the last frame)", a.Keys[3].Frame)
	}
	c := a.Clone()
	c.Keys[1].Groups[0] = "torso"
	if a.Keys[1].Groups[0] != "head" {
		t.Error("Clone shares groups")
	}
}

// TestExamples: the animations in data/animations load.
func TestExamples(t *testing.T) {
	s, lim := rig(t)
	paths, err := filepath.Glob(filepath.Join("..", "..", "data", "animations", "*"+Ext))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("no example animations")
	}
	for _, p := range paths {
		if _, err := Load(p, s, lim); err != nil {
			t.Error(err)
		}
	}
}

// TestMotion: an Auto key stops a joint only where it turns back, a Pass
// key keeps it moving even there, and a Stop key brings it to rest.
func TestMotion(t *testing.T) {
	s, lim := rig(t)
	b := s.Bone("upperarm01.R")
	clip := func(vals [3]float64, m Motion) func(float64) float64 {
		a := New("motion", 21)
		for i, f := range []int{0, 10, 20} {
			k := Key{Frame: f, Groups: []string{"arm.R"}, Joints: map[string]Angles{"upperarm01.R": {A: vals[i]}}}
			if f == 10 {
				k.Motion = m
			}
			a.Insert(k)
		}
		if err := a.Check(s, lim); err != nil {
			t.Fatal(err)
		}
		c := Bind(a, s, lim)
		return func(f float64) float64 {
			p, _ := c.Sample(f)
			x, _, _ := lim[b].Angles(p[b])
			return x / deg
		}
	}
	speed := func(at func(float64) float64, f float64) float64 { return (at(f+1e-4) - at(f-1e-4)) / 2e-4 }
	through, back := [3]float64{0, 40, 100}, [3]float64{0, 80, 20}
	if v := speed(clip(through, MotionAuto), 10); v < 4 {
		t.Errorf("Auto, swinging through: %.2f°/frame at the key, want it moving", v)
	}
	if v := speed(clip(back, MotionAuto), 10); math.Abs(v) > 1e-3 {
		t.Errorf("Auto, turning back: %.3f°/frame at the key, want a stop", v)
	}
	pass := clip(back, MotionPass)
	if v := speed(pass, 10); v < 0.5 {
		t.Errorf("Pass, turning back: %.2f°/frame at the key, want it still moving", v)
	}
	peak := 0.0
	for f := 10.0; f <= 12; f += 0.05 {
		peak = max(peak, pass(f))
	}
	if peak <= 80.01 {
		t.Errorf("Pass: at most %.2f° after the key, want past it (80°)", peak)
	}
	if v := speed(clip(through, MotionStop), 10); math.Abs(v) > 1e-3 {
		t.Errorf("Stop, swinging through: %.3f°/frame at the key, want a stop", v)
	}
	// Pass at the end of an animation that doesn't loop keeps going.
	a := New("end", 21)
	a.Insert(Key{Frame: 0, Groups: []string{"arm.R"}, Joints: map[string]Angles{"upperarm01.R": {A: 0}}})
	a.Insert(Key{Frame: 20, Groups: []string{"arm.R"}, Motion: MotionPass, Joints: map[string]Angles{"upperarm01.R": {A: 60}}})
	c := Bind(a, s, lim)
	end := func(f float64) float64 { p, _ := c.Sample(f); x, _, _ := lim[b].Angles(p[b]); return x / deg }
	if v := (end(20) - end(19.9)) / 0.1; v < 1 {
		t.Errorf("Pass at the end: %.2f°/frame arriving, want it moving", v)
	}
}

// TestLoops: a looping animation runs from its last key across the seam
// into its first, smoothly, and keeps a key away from frame 0 in its
// place.
func TestLoops(t *testing.T) {
	s, lim := rig(t)
	b := s.Bone("upperleg01.L")
	a := New("cycle", 40)
	a.Loops = true
	for f, x := range map[int]float64{5: 30, 25: -10} {
		a.Insert(Key{Frame: f, Groups: []string{"leg.L"}, Joints: map[string]Angles{"upperleg01.L": {A: x}}})
	}
	c := Bind(a, s, lim)
	at := func(f float64) float64 { p, _ := c.Sample(f); x, _, _ := lim[b].Angles(p[b]); return x / deg }
	if x := at(5); math.Abs(x-30) > 1e-6 {
		t.Errorf("%.3f° at the key at 5", x)
	}
	// Half way from the key at 25 to the one at 5 (45, by the loop) is
	// frame 35, and the seam (frame 40, which is 0) is on the way.
	if x := at(35); math.Abs(x-10) > 1e-6 {
		t.Errorf("%.3f° at frame 35, want 10° (half way round the loop)", x)
	}
	if x0, x1 := at(39.999), at(0); math.Abs(x0-x1) > 0.01 {
		t.Errorf("a jump across the seam: %.3f° before, %.3f° after", x0, x1)
	}
	v0, v1 := (at(39.99)-at(39.98))/0.01, (at(0.01)-at(0))/0.01
	if math.Abs(v0-v1) > 0.05 || v0 <= 0 {
		t.Errorf("speed %.3f before the seam and %.3f after, want one, rising", v0, v1)
	}
	// Not looping, the same keys hold outside them.
	a.Loops = false
	c = Bind(a, s, lim)
	if x := at(35); math.Abs(x+10) > 1e-6 {
		t.Errorf("%.3f° at frame 35 without the loop, want the last key's -10°", x)
	}

	// Travelling, the place goes on a round's travel each round, and on
	// smoothly across the seam into the next.
	a.Loops = true
	a.Travel = [3]float64{0, 0, 1}
	a.Insert(Key{Frame: 5, Groups: []string{"root"}, Root: Root{Pos: [3]float64{0, 0, 0.2}}})
	a.Insert(Key{Frame: 25, Groups: []string{"root"}, Root: Root{Pos: [3]float64{0, 0, 0.7}}})
	if err := a.Check(s, lim); err != nil {
		t.Fatal(err)
	}
	c = Bind(a, s, lim)
	z := func(f float64) float64 { _, r := c.Sample(f); return r.Pos[2] }
	if d := z(40) - z(0); math.Abs(d-1) > 1e-9 {
		t.Errorf("a round on, the place is %.3f m on, want the travel's 1", d)
	}
	if d := z(-3) - z(37); math.Abs(d+1) > 1e-9 {
		t.Errorf("a round back, the place is %.3f m on, want -1", d)
	}
	if math.Abs(z(39.999)-z(40)) > 1e-3 {
		t.Errorf("a jump across the seam: %.4f before, %.4f after", z(39.999), z(40))
	}
	// Half way from the key at 25 to the one at 5 a round on: half way
	// from 0.7 to 1.2.
	if math.Abs(z(35)-0.95) > 1e-9 {
		t.Errorf("place %.4f at frame 35, want 0.95", z(35))
	}
	a.Loops = false
	if a.Check(s, lim) == nil {
		t.Error("travel without the loop accepted")
	}
}

// TestLoads: loads are held over their spans, and a bad one is refused.
func TestLoads(t *testing.T) {
	s, lim := rig(t)
	a := New("carry", 30)
	a.Loads = []Held{{Mass: 10, Hands: HandsBoth, From: 5, To: 20}, {Mass: 2, Hands: HandsLeft, From: 15, To: 29}}
	if err := a.Check(s, lim); err != nil {
		t.Fatal(err)
	}
	if n := len(a.LoadsAt(4)); n != 0 {
		t.Errorf("%d loads at frame 4", n)
	}
	if n := len(a.LoadsAt(18)); n != 2 {
		t.Errorf("%d loads at frame 18", n)
	}
	c := a.Clone()
	c.Loads[0].Mass = 99
	if a.Loads[0].Mass != 10 {
		t.Error("Clone shares loads")
	}
	for _, l := range []Held{{Mass: 0, Hands: HandsBoth}, {Mass: 1, Hands: "feet"}, {Mass: 1, Hands: HandsBoth, From: 9, To: 3}, {Mass: 1, Hands: HandsBoth, To: 30}} {
		a.Loads = []Held{l}
		if a.Check(s, lim) == nil {
			t.Errorf("load %+v accepted", l)
		}
	}
}

// TestSolveFields: limp spans, key stiffness and the solve's settings
// are checked, round-trip and are cloned.
func TestSolveFields(t *testing.T) {
	s, lim := rig(t)
	a := New("fall", 30)
	a.Keys = []Key{{Frame: 0, Groups: []string{"arm.L"}, Stiffness: 0.5}, {Frame: 10, Groups: []string{"arm.L"}, Exact: true}}
	a.Limp = []Limp{{Group: "arm.L", Strength: 0.5, From: 5, To: 20}, {Group: "arm.L", Strength: 0.5, From: 10, To: 29}}
	a.Settings = Settings{Smoothness: 2, Follow: 0.5}
	if err := a.Check(s, lim); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		f    int
		want float64
	}{{4, 1}, {5, 0.5}, {15, 0.25}, {25, 0.5}} {
		if got := a.StrengthAt("arm.L", c.f); got != c.want {
			t.Errorf("strength at %d: %g, want %g", c.f, got, c.want)
		}
	}
	if a.StrengthAt("arm.R", 15) != 1 {
		t.Error("the right arm weakened")
	}
	b, err := a.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	back, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if back.Keys[0].Stiffness != 0.5 || !back.Keys[1].Exact || len(back.Limp) != 2 || back.Settings != a.Settings {
		t.Errorf("round trip: %+v", back)
	}
	if Or(0) != 1 || Or(0.3) != 0.3 {
		t.Error("Or")
	}
	c := a.Clone()
	c.Limp[0].Strength = 0
	if a.Limp[0].Strength != 0.5 {
		t.Error("Clone shares limp spans")
	}
	for _, l := range []Limp{{Group: "root", Strength: 0.5}, {Group: "hand.L", Strength: 0.5}, {Group: "arm.L", Strength: 1.5}, {Group: "arm.L", From: 9, To: 3}, {Group: "arm.L", To: 30}} {
		a.Limp = []Limp{l}
		if a.Check(s, lim) == nil {
			t.Errorf("limp %+v accepted", l)
		}
	}
	a.Limp = nil
	a.Keys[0].Stiffness = -1
	if a.Check(s, lim) == nil {
		t.Error("negative stiffness accepted")
	}
	a.Keys[0].Stiffness = 0
	a.Settings.Support = -1
	if a.Check(s, lim) == nil {
		t.Error("negative support accepted")
	}
}

// TestContacts: contacts are checked, round-trip (nil, proposed, apart
// from none at all), merge, become planted frames and back, are cloned
// deeply, and are cut with the animation's length.
func TestContacts(t *testing.T) {
	s, lim := rig(t)
	a := New("hop", 30)
	a.Contacts = &Contacts{Spans: []Contact{{Limb: FootR, From: 20, To: 29}, {Limb: FootL, From: 0, To: 5}, {Limb: FootL, From: 4, To: 9}, {Limb: FootL, From: 10, To: 12}, {Limb: HandL, From: 25, To: 29}}}
	if err := a.Check(s, lim); err != nil {
		t.Fatal(err)
	}
	a.Contacts.Normalize()
	want := []Contact{{FootL, 0, 12}, {FootR, 20, 29}, {HandL, 25, 29}}
	if !slices.Equal(a.Contacts.Spans, want) {
		t.Errorf("normalized %+v, want %+v", a.Contacts.Spans, want)
	}
	pl := a.Contacts.Planted(a.Frames)
	if !pl[0][12] || pl[0][13] || !pl[1][20] || pl[1][19] || !pl[2][29] || pl[3][29] {
		t.Errorf("planted %v", pl)
	}
	if back := ContactsFrom(pl); !slices.Equal(back.Spans, want) {
		t.Errorf("from planted %+v, want %+v", back.Spans, want)
	}
	c := a.Clone()
	c.Contacts.Spans[0].To = 3
	if a.Contacts.Spans[0].To != 12 {
		t.Error("Clone shares contacts")
	}
	for _, none := range []*Contacts{nil, {Spans: []Contact{}}} {
		a.Contacts = none
		b, err := a.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		back, err := Parse(b)
		if err != nil {
			t.Fatal(err)
		}
		if (back.Contacts == nil) != (none == nil) {
			t.Errorf("contacts %v came back as %v", none, back.Contacts)
		}
	}
	for _, sp := range []Contact{{"knee.L", 0, 3}, {FootL, 5, 2}, {FootL, -1, 2}, {FootL, 20, 30}} {
		a.Contacts = &Contacts{Spans: []Contact{sp}}
		if a.Check(s, lim) == nil {
			t.Errorf("contact %+v accepted", sp)
		}
	}
	a.Contacts = &Contacts{Spans: want}
	a.Contacts.Spans = slices.Clone(want)
	a.Loads = []Held{{Mass: 5, Hands: HandsBoth, From: 2, To: 29}, {Mass: 5, Hands: HandsBoth, From: 25, To: 29}}
	a.SetFrames(22)
	if got := a.Contacts.Spans; !slices.Equal(got, []Contact{{FootL, 0, 12}, {FootR, 20, 21}}) {
		t.Errorf("cut to 22 frames: %+v", got)
	}
	if len(a.Loads) != 1 || a.Loads[0].To != 21 {
		t.Errorf("loads cut to %+v", a.Loads)
	}
	if err := a.Check(s, lim); err != nil {
		t.Errorf("cut: %v", err)
	}
}
