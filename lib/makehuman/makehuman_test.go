package makehuman

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ahmedtd/vmath/vec3"
)

// testDataDir finds the vendored assets (data/third_party/makehuman/data), or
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
	out := make([]vec3.T, m.BodyVerts)
	s.Skin(verts, m.BodyVerts, g, out, nil)
	for i := range out {
		if vec3.SubVV(out[i], verts[i]).Norm() > 1e-9 {
			t.Fatalf("vertex %d moved under the identity pose", i)
		}
	}
	// Rotating the left upper arm moves the hand but not the feet.
	arm := s.Bone("upperarm01.L")
	if arm < 0 {
		t.Fatal("no upperarm01.L")
	}
	g = s.Solve(joints, Pose{arm: AxisAngle(vec3.T{0, 0, 1}, 0.5)})
	s.Skin(verts, m.BodyVerts, g, out, nil)
	var moved int
	for i := range out {
		if vec3.SubVV(out[i], verts[i]).Norm() > 1e-3 {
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

// TestEyes checks the proxy fitting rule. MakeHuman draws the fitted
// mesh, not the OBJ coordinates, and the OBJ sits in a slightly different
// frame (shifted about 0.85 m up); up to that translation, the eyes fitted
// to the unmorphed base must match the authored mesh. Morphed, they must
// stay inside their eye-socket helper geometry.
func TestEyes(t *testing.T) {
	m := loadTestModel(t)
	ws := Macro{Gender: 1, Age: 0.9, Muscle: 0.5, Weight: 0.9, Height: 1, Proportions: 0.5, Caucasian: 1, BreastSize: 0.5, BreastFirmness: 0.5}.Targets()
	morphed, err := m.Morph(ws)
	if err != nil {
		t.Fatal(err)
	}
	for _, variant := range []string{"high-poly", "low-poly"} {
		p, err := LoadProxy(EyesPath(m.DataDir, variant))
		if err != nil {
			t.Fatal(err)
		}
		if p.Material.DiffuseTexture == "" {
			t.Errorf("%s: no texture", variant)
		} else if _, err := os.Stat(p.Material.DiffuseTexture); err != nil {
			t.Error(err)
		}

		fit := p.Fit(m.Base.Verts)
		var shift vec3.T
		for i, v := range fit {
			shift = vec3.AddVV(shift, vec3.SubVV(p.Verts[i], v))
		}
		shift = vec3.MulVS(shift, 1/float64(len(fit)))
		var worst float64
		for i, v := range fit {
			worst = max(worst, vec3.SubVV(vec3.AddVV(v, shift), p.Verts[i]).Norm())
		}
		t.Logf("%s: %d verts, %d faces; OBJ frame shift %.1f mm, worst residual %.2f mm",
			variant, len(fit), len(p.Faces), shift.Norm()*1000, worst*1000)
		if worst > 8e-3 {
			t.Errorf("%s: fit misses the authored mesh by %.1f mm", variant, worst*1000)
		}

		// Helper vertices for both eyes are 14598..14741.
		lo, hi := vec3.T{1e9, 1e9, 1e9}, vec3.T{-1e9, -1e9, -1e9}
		for _, v := range morphed[14598:14742] {
			for k := range 3 {
				lo[k], hi[k] = min(lo[k], v[k]), max(hi[k], v[k])
			}
		}
		const slack = 5e-3
		for i, v := range p.Fit(morphed) {
			for k := range 3 {
				if v[k] < lo[k]-slack || v[k] > hi[k]+slack {
					t.Fatalf("%s: vertex %d at %v leaves the socket helper box %v..%v", variant, i, v, lo, hi)
				}
			}
		}
	}
}

// TestProxyMeshes checks the vendored replacement skins: fitted to the
// body they were authored on (MakeHuman's default female or male, by
// their tags), they must match the authored mesh up to a shift, and
// they must follow a morph.
func TestProxyMeshes(t *testing.T) {
	m := loadTestModel(t)
	names, err := ProxyMeshes(m.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) == 0 {
		t.Fatal("no proxy meshes")
	}
	for _, name := range names {
		p, err := LoadProxy(ProxyMeshPath(m.DataDir, name))
		if err != nil {
			t.Fatal(err)
		}
		body := DefaultFemale()
		if slices.Contains(p.Tags, "male") {
			body = DefaultMale()
		}
		authored, err := m.Morph(body.Targets())
		if err != nil {
			t.Fatal(err)
		}
		fit := p.Fit(authored)
		var shift vec3.T
		for i, v := range fit {
			shift = vec3.AddVV(shift, vec3.SubVV(p.Verts[i], v))
		}
		shift = vec3.MulVS(shift, 1/float64(len(fit)))
		var worst, mean float64
		for i, v := range fit {
			d := vec3.SubVV(vec3.AddVV(v, shift), p.Verts[i]).Norm()
			worst = max(worst, d)
			mean += d
		}
		mean /= float64(len(fit))
		t.Logf("%s: %d verts, %d faces; shift %.1f mm, residual mean %.2f mm, worst %.2f mm",
			name, len(fit), len(p.Faces), shift.Norm()*1000, mean*1000, worst*1000)
		if mean > 8e-3 {
			t.Errorf("%s: fit misses the authored mesh by %.1f mm on average", name, mean*1000)
		}

		// A replacement skin should stand where the body does.
		verts, err := m.Morph(Macro{Gender: 0, Age: 0.5, Muscle: 0.9, Weight: 0.1, Height: 1, Proportions: 0.5, Asian: 1, BreastSize: 0.9, BreastFirmness: 0.5}.Targets())
		if err != nil {
			t.Fatal(err)
		}
		bodyLo, bodyHi := verts[0][1], verts[0][1]
		for _, v := range verts[:m.BodyVerts] {
			bodyLo, bodyHi = min(bodyLo, v[1]), max(bodyHi, v[1])
		}
		fit = p.Fit(verts)
		lo, hi := fit[0][1], fit[0][1]
		for _, v := range fit {
			lo, hi = min(lo, v[1]), max(hi, v[1])
		}
		if math.Abs(lo-bodyLo) > 0.01 || math.Abs(hi-bodyHi) > 0.01 {
			t.Errorf("%s: spans y %.3f..%.3f, body %.3f..%.3f", name, lo, hi, bodyLo, bodyHi)
		}
	}
}

func TestLimbIK(t *testing.T) {
	m := loadTestModel(t)
	verts, err := m.Morph(DefaultFemale().Targets())
	if err != nil {
		t.Fatal(err)
	}
	s := m.Skeleton
	joints := s.JointPositions(verts)
	head := func(pose Pose, b int) vec3.T {
		return s.Solve(joints, pose)[b].Apply(joints[s.Bones[b].HeadJoint])
	}
	for name, l := range s.Limbs() {
		if l.Upper < 0 || l.Lower < 0 || l.End < 0 {
			t.Fatalf("%s: missing bones %+v", name, l)
		}
		pose := Pose{}
		shoulder, end := head(pose, l.Upper), head(pose, l.End)
		footR := s.Solve(joints, pose)[l.End].R
		// Reachable: pull the end in towards the shoulder and sideways.
		target := vec3.AddVV(vec3.AddVV(shoulder, vec3.MulVS(vec3.SubVV(end, shoulder), 0.6)), vec3.T{0, 0, 0.1})
		for range 3 { // re-solving from the solved pose must stay put
			s.SolveLimb(joints, pose, nil, l, target, true)
		}
		if d := vec3.SubVV(head(pose, l.End), target).Norm(); d > 1e-3 {
			t.Errorf("%s: end %.4f m from a reachable target", name, d)
		}
		g := s.Solve(joints, pose)
		for k := range footR {
			if math.Abs(g[l.End].R[k]-footR[k]) > 1e-6 {
				t.Errorf("%s: end bone turned with keepEnd", name)
				break
			}
		}
		// Out of reach: the limb points straight at it.
		far := vec3.AddVV(shoulder, vec3.T{0, 0, 5})
		s.SolveLimb(joints, pose, nil, l, far, false)
		dir := vec3.Normalize(vec3.SubVV(head(pose, l.End), shoulder))
		if vec3.IProd(dir, vec3.T{0, 0, 1}) < 0.999 {
			t.Errorf("%s: unreachable target: limb points %v", name, dir)
		}
	}
}

func TestJointLimits(t *testing.T) {
	m := loadTestModel(t)
	verts, err := m.Morph(DefaultFemale().Targets())
	if err != nil {
		t.Fatal(err)
	}
	s := m.Skeleton
	joints := s.JointPositions(verts)
	lim := s.Limits(joints)
	deg := math.Pi / 180
	n := 0
	for b, l := range lim {
		if l.Kind == NoLimit {
			continue
		}
		n++
		// Angles inverts Rotation inside the range.
		a, bb, tw := 0.6*l.RangeA[1], 0.6*l.RangeB[0], 0.5*l.Twist[1]
		if l.Kind == Hinge {
			bb, tw = 0, 0
		}
		ga, gb, gt := l.Angles(l.Rotation(a, bb, tw))
		if math.Abs(ga-a)+math.Abs(gb-bb)+math.Abs(gt-tw) > 1e-9 {
			t.Errorf("%s: angles (%.3f %.3f %.3f) came back (%.3f %.3f %.3f)", s.Bones[b].Name, a, bb, tw, ga, gb, gt)
		}
		// Clamping a wild rotation lands inside the limit.
		ca, cb, ct := l.Angles(l.Clamp(AxisAngle(vec3.T{1, 2, 3}, 2.5)))
		if ca < l.RangeA[0]-1e-9 || ca > l.RangeA[1]+1e-9 || ct < l.Twist[0]-1e-9 || ct > l.Twist[1]+1e-9 ||
			(l.Kind == Ball && (cb < l.RangeB[0]-1e-9 || cb > l.RangeB[1]+1e-9)) {
			t.Errorf("%s: clamped to (%.3f %.3f %.3f), outside the limit", s.Bones[b].Name, ca, cb, ct)
		}
	}
	if n < 60 {
		t.Errorf("only %d bones limited", n)
	}

	// Positive angles do what the table says, on both sides.
	moved := func(bone string, a, b float64, probe string) vec3.T {
		bi, pi := s.Bone(bone), s.Bone(probe)
		pose := Pose{}
		before := s.Solve(joints, pose)[pi].Apply(joints[s.Bones[pi].HeadJoint])
		lim.SetAngles(pose, bi, a, b, 0)
		return vec3.SubVV(s.Solve(joints, pose)[pi].Apply(joints[s.Bones[pi].HeadJoint]), before)
	}
	for _, side := range []string{".L", ".R"} {
		out := 1.0 // the side's outward x direction
		if side == ".R" {
			out = -1
		}
		checks := []struct {
			what  string
			bone  string
			a, b  float64
			probe string
			dir   vec3.T
		}{
			{"hip flexion brings the knee forward", "upperleg01", 40, 0, "lowerleg01", vec3.T{0, 0, 1}},
			{"hip adduction swings the knee inward", "upperleg01", 0, 20, "lowerleg01", vec3.T{-out, 0, 0}},
			{"knee flexion takes the ankle back", "lowerleg01", 60, 0, "foot", vec3.T{0, 0, -1}},
			{"shoulder abduction raises the elbow", "upperarm01", 40, 0, "lowerarm01", vec3.T{0, 1, 0}},
			{"shoulder flexion brings the elbow forward", "upperarm01", 0, 40, "lowerarm01", vec3.T{0, 0, 1}},
		}
		for _, c := range checks {
			d := moved(c.bone+side, c.a, c.b, c.probe+side)
			if d.Norm() < 1e-3 || vec3.IProd(vec3.Normalize(d), c.dir) < 0.5 {
				t.Errorf("%s%s: %s: moved %v", c.bone, side, c.what, d)
			}
		}
	}
	// Elbow flexion (the rest elbow is already bent about 40 degrees)
	// shortens the shoulder-wrist distance.
	for _, side := range []string{".L", ".R"} {
		sh, wr, el := s.Bone("upperarm01"+side), s.Bone("wrist"+side), s.Bone("lowerarm01"+side)
		reach := func(pose Pose) float64 {
			g := s.Solve(joints, pose)
			return vec3.SubVV(g[wr].Apply(joints[s.Bones[wr].HeadJoint]), g[sh].Apply(joints[s.Bones[sh].HeadJoint])).Norm()
		}
		pose := Pose{}
		r0 := reach(pose)
		lim.SetAngles(pose, el, 60, 0, 0)
		if r := reach(pose); r > r0-0.05 {
			t.Errorf("elbow%s flexion: reach %.3f -> %.3f m", side, r0, r)
		}
	}

	// Hinged IK still reaches a reachable target, without bending the
	// elbow backwards.
	for name, l := range s.Limbs() {
		pose := Pose{}
		head := func(b int) vec3.T { return s.Solve(joints, pose)[b].Apply(joints[s.Bones[b].HeadJoint]) }
		a, e := head(l.Upper), head(l.End)
		target := vec3.AddVV(vec3.AddVV(a, vec3.MulVS(vec3.SubVV(e, a), 0.7)), vec3.T{0, 0, 0.12})
		s.SolveLimb(joints, pose, lim, l, target, true)
		if d := vec3.SubVV(head(l.End), target).Norm(); d > 2e-3 {
			t.Errorf("%s: hinged IK ends %.4f m from the target", name, d)
		}
		if bend, _, _ := lim[l.Lower].Angles(pose[l.Lower]); bend < lim[l.Lower].RangeA[0]-1e-9 {
			t.Errorf("%s: hinge bent backwards: %.1f deg", name, bend/deg)
		}
	}
}

func TestNearestOnEllipse(t *testing.T) {
	// Brute force: the closest of many points around the ellipse.
	for _, c := range [][4]float64{{3, 1, 2, 0.5}, {-0.2, 4, 1, 3}, {0.5, -0.1, 0.3, 1.2}, {2, 0, 1, 0.5}, {0.1, 0.1, 1, 1}} {
		x, y, ea, eb := c[0], c[1], c[2], c[3]
		gx, gy := nearestOnEllipse(x, y, ea, eb)
		if (x/ea)*(x/ea)+(y/eb)*(y/eb) <= 1 {
			if gx != x || gy != y {
				t.Errorf("inside point (%v, %v) moved to (%v, %v)", x, y, gx, gy)
			}
			continue
		}
		best := math.Inf(1)
		for i := range 100000 {
			a := 2 * math.Pi * float64(i) / 100000
			best = min(best, math.Hypot(ea*math.Cos(a)-x, eb*math.Sin(a)-y))
		}
		if d := math.Hypot(gx-x, gy-y); d > best+1e-6 {
			t.Errorf("nearest to (%v, %v) on (%v, %v): got distance %v, brute force %v", x, y, ea, eb, d, best)
		}
	}
}

func TestGlutes(t *testing.T) {
	m := loadTestModel(t)
	s := m.Skeleton
	plain, err := LoadSkeleton(testDataDir(t), len(m.Base.Verts))
	if err != nil {
		t.Fatal(err)
	}
	verts := m.Base.Verts
	joints := s.JointPositions(verts)
	for _, side := range []string{"L", "R"} {
		b := s.Bone("glute." + side)
		if b < 0 {
			t.Fatalf("no glute.%s", side)
		}
		head, tail := joints[s.Bones[b].HeadJoint], joints[s.Bones[b].TailJoint]
		var n int
		var most float64
		for _, ws := range s.Weights[:m.BodyVerts] {
			for _, w := range ws {
				if int(w.Bone) == b {
					n++
					most = max(most, w.Weight)
				}
			}
		}
		t.Logf("glute.%s: head %.3f tail %.3f, %d vertices, weight up to %.2f", side, head, tail, n, most)
		// The tail is behind the hip, at about its height, on its side.
		if d := head[2] - tail[2]; d < 0.05 || d > 0.2 || math.Abs(tail[1]-head[1]) > 0.08 || tail[0]*head[0] <= 0 {
			t.Errorf("glute.%s runs from %.3f to %.3f", side, head, tail)
		}
		if n < 30 || most < 0.2 {
			t.Errorf("glute.%s weighs %d vertices, at most %.2f", side, n, most)
		}
	}
	// Following their parents, the glute bones leave the skin as it was:
	// flex both hips and bend the spine, and compare with the plain rig.
	pose := Pose{}
	for _, name := range []string{"upperleg01.L", "upperleg01.R", "spine05", "pelvis.L"} {
		pose[s.Bone(name)] = AxisAngle(vec3.Normalize(vec3.T{1, 0.2, 0.1}), -1.2)
	}
	plainPose := Pose{}
	for b, r := range pose {
		plainPose[plain.Bone(s.Bones[b].Name)] = r
	}
	got, want := make([]vec3.T, m.BodyVerts), make([]vec3.T, m.BodyVerts)
	s.Skin(verts, m.BodyVerts, s.Solve(joints, pose), got, nil)
	plain.Skin(verts, m.BodyVerts, plain.Solve(plain.JointPositions(verts), plainPose), want, nil)
	for i := range got {
		if d := vec3.SubVV(got[i], want[i]).Norm(); d > 1e-12 {
			t.Fatalf("vertex %d moved %g m", i, d)
		}
	}
}

// TestHairProxies loads every vendored eyebrow and eyelash and
// checks each fits a morphed body without flying apart: every fitted
// vertex within a head's reach of the head.
func TestHairProxies(t *testing.T) {
	m := loadTestModel(t)
	body, err := m.Morph(DefaultFemale().Targets())
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{Eyebrows, Eyelashes} {
		names, err := Proxies(m.DataDir, kind)
		if err != nil {
			t.Fatal(err)
		}
		if len(names) == 0 {
			t.Fatalf("no %s", kind)
		}
		for _, name := range names {
			p, err := LoadProxy(ProxyPath(m.DataDir, kind, name))
			if err != nil {
				t.Fatal(err)
			}
			fit := p.Fit(body)
			lo, hi := math.Inf(1), math.Inf(-1)
			for _, v := range fit {
				lo, hi = min(lo, v[1]), max(hi, v[1])
			}
			t.Logf("%s/%s: %d verts, %d faces, %.2f to %.2f m up, texture %s", kind, name, len(fit), len(p.Faces), lo, hi, filepath.Base(p.Material.DiffuseTexture))
			if p.Material.DiffuseTexture == "" {
				t.Errorf("%s/%s: no texture", kind, name)
			}
			if hi-lo > 1.2 || hi-lo <= 0 {
				t.Errorf("%s/%s: spans %.2f m", kind, name, hi-lo)
			}
		}
	}
}
