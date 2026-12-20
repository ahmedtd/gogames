package makehuman

import (
	"math"
	"os"
	"testing"
)

// testDataDir finds the vendored assets (third_party/makehuman/data), or
// MAKEHUMAN_DATA if set. It skips when the data is missing or is an
// unfetched Git LFS pointer.
func testDataDir(t *testing.T) string {
	t.Helper()
	dir := os.Getenv("MAKEHUMAN_DATA")
	if dir == "" {
		var err error
		if dir, err = FindDataDir(); err != nil {
			t.Skip(err)
		}
	}
	if b, err := os.ReadFile(dir + "/3dobjs/base.obj"); err != nil || len(b) < 1000 {
		t.Skip("MakeHuman base mesh missing or not fetched from Git LFS")
	}
	return dir
}

func loadTestModel(t *testing.T) *Model {
	t.Helper()
	m, err := Load(testDataDir(t))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestDefaultFemale(t *testing.T) {
	m := loadTestModel(t)
	if m.BodyVerts != 13380 {
		t.Errorf("BodyVerts = %d, want 13380", m.BodyVerts)
	}
	for _, mac := range []Macro{
		DefaultFemale(),
		{Gender: 0.3, Age: 0.3, Muscle: 0.8, Weight: 0.1, Height: 0.9, Proportions: 0.2, Caucasian: 1, BreastSize: 0.9, BreastFirmness: 0.2},
	} {
		ws := mac.Targets()
		var sum float64
		for _, w := range ws {
			sum += w
		}
		verts, err := m.Morph(ws)
		if err != nil {
			t.Fatal(err)
		}
		lo, hi := math.Inf(1), math.Inf(-1)
		for _, v := range verts[:m.BodyVerts] {
			lo, hi = min(lo, v[1]), max(hi, v[1])
		}
		t.Logf("%+v: %d targets, height %.3f m", mac, len(ws), hi-lo)
		if h := hi - lo; h < 1.4 || h > 2.0 {
			t.Errorf("height %.3f m out of range", h)
		}
	}
}

func TestSkinIdentity(t *testing.T) {
	m := loadTestModel(t)
	s := m.Skeleton
	verts := m.Base.Verts
	joints := s.JointPositions(verts)
	g := s.Solve(joints, Pose{})
	out := make([]V3, m.BodyVerts)
	s.Skin(verts, m.BodyVerts, g, out, nil)
	for i := range out {
		if out[i].Sub(verts[i]).Len() > 1e-9 {
			t.Fatalf("vertex %d moved under the identity pose", i)
		}
	}
	// Rotating the left upper arm moves the hand but not the feet.
	arm := s.Bone("upperarm01.L")
	if arm < 0 {
		t.Fatal("no upperarm01.L")
	}
	g = s.Solve(joints, Pose{arm: AxisAngle(V3{0, 0, 1}, 0.5)})
	s.Skin(verts, m.BodyVerts, g, out, nil)
	var moved int
	for i := range out {
		if out[i].Sub(verts[i]).Len() > 1e-3 {
			moved++
		}
	}
	t.Logf("%d of %d vertices moved", moved, len(out))
	if moved == 0 || moved > len(out)/4 {
		t.Errorf("arm rotation moved %d vertices", moved)
	}
}

func TestModifiers(t *testing.T) {
	m := loadTestModel(t)
	ms, err := LoadModifiers(m.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	var macros, other int
	for i := range ms.List {
		d := &ms.List[i]
		if d.Kind == KindMacro {
			macros++
			continue
		}
		if d.Tab == "Other" {
			other++
		}
		for _, p := range []string{d.Lo, d.Hi} {
			if p == "" {
				continue
			}
			if _, err := m.Target(p); err != nil {
				t.Errorf("%s: %v", d.ID, err)
			}
		}
	}
	if macros != 11 || len(ms.List) != 291 {
		t.Errorf("got %d modifiers, %d macro; want 291, 11", len(ms.List), macros)
	}
	t.Logf("%d modifiers outside the slider layout", other)

	v := Values{}
	ms.Set(v, "macrodetails/Gender", 0)
	ms.Set(v, "macrodetails/Asian", 0.7)
	mac := ms.Macro(v)
	if s := mac.African + mac.Asian + mac.Caucasian; math.Abs(s-1) > 1e-9 {
		t.Errorf("ethnic sum = %v", s)
	}
	ms.Set(v, "torso/torso-scale-horiz-decr|incr", -0.5)
	w := ms.Targets(v)
	if w["torso/torso-scale-horiz-decr.target"] != 0.5 {
		t.Errorf("bipolar weight = %v", w["torso/torso-scale-horiz-decr.target"])
	}
	if _, err := m.Morph(w); err != nil {
		t.Fatal(err)
	}
}
