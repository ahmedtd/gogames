package clothing

import (
	"math"
	"math/rand/v2"
	"os"
	"sync"
	"testing"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/vec3"
)

// FemaleSkin is the default skin garments are fitted to.
const FemaleSkin = DefaultSkin

var (
	testOnce  sync.Once
	testModel *mh.Model
	testSurfs map[string]*Surface
	testErr   error
	testSkip  string
)

// testSurfaces loads the model and both skins once. It skips when the
// vendored assets are missing or are unfetched Git LFS pointers.
func testSurfaces(t *testing.T) (*mh.Model, map[string]*Surface) {
	t.Helper()
	testOnce.Do(func() {
		dir := os.Getenv("MAKEHUMAN_DATA")
		if dir == "" {
			var err error
			if dir, err = mh.FindDataDir(); err != nil {
				testSkip = err.Error()
				return
			}
		}
		if b, err := os.ReadFile(dir + "/3dobjs/base.obj"); err != nil || len(b) < 1000 {
			testSkip = "MakeHuman base mesh missing or not fetched from Git LFS"
			return
		}
		if testModel, testErr = mh.Load(dir); testErr != nil {
			return
		}
		body, err := BodySurface(testModel)
		if err != nil {
			testErr = err
			return
		}
		p, err := mh.LoadProxy(mh.ProxyMeshPath(dir, FemaleSkin))
		if err != nil {
			testErr = err
			return
		}
		female, err := ProxySurface(testModel, p)
		if err != nil {
			testErr = err
			return
		}
		testSurfs = map[string]*Surface{"hm08": body, "female": female}
	})
	if testSkip != "" {
		t.Skip(testSkip)
	}
	if testErr != nil {
		t.Fatal(testErr)
	}
	return testModel, testSurfs
}

func forEachSurface(t *testing.T, f func(t *testing.T, s *Surface)) {
	_, ss := testSurfaces(t)
	for _, name := range []string{"hm08", "female"} {
		t.Run(name, func(t *testing.T) { f(t, ss[name]) })
	}
}

func TestSurfaceIslands(t *testing.T) {
	forEachSurface(t, func(t *testing.T, s *Surface) {
		if s.Islands != 9 {
			t.Errorf("%d UV islands, want 9", s.Islands)
		}
		seamVerts := map[int32]bool{}
		count := map[int32]int{}
		for _, v := range s.UVVert {
			count[v]++
		}
		for v, n := range count {
			if n > 1 {
				seamVerts[v] = true
			}
		}
		flipped := len(s.Folds)
		if s.Name == "hm08" && flipped != 0 {
			t.Errorf("hm08 has %d UV folds, want none", flipped)
		}
		t.Logf("%d verts, %d UVs, %d seam verts, %d tris (%d clockwise in UV), %d seam edges, %d open edges",
			len(s.Rest), len(s.UVs), len(seamVerts), len(s.Tris), flipped, len(s.Seams), len(s.Open))
	})
}

// Every UV border edge is either paired across a seam or lies on a hole
// in the skin itself.
func TestSurfaceSeams(t *testing.T) {
	forEachSurface(t, func(t *testing.T, s *Surface) {
		faces := map[[2]int32]int{}
		for _, f := range s.Faces {
			for k := range f {
				a, b := f[k], f[(k+1)%len(f)]
				faces[[2]int32{min(a, b), max(a, b)}]++
			}
		}
		holes := 0
		for _, n := range faces {
			if n == 1 {
				holes++
			}
		}
		if holes != len(s.Open) {
			t.Errorf("%d open UV border edges, but the skin has %d hole edges", len(s.Open), holes)
		}
		for _, e := range s.Open {
			va, vb := s.UVVert[e[0]], s.UVVert[e[1]]
			if faces[[2]int32{min(va, vb), max(va, vb)}] != 1 {
				t.Fatalf("open edge %v is not a hole edge", e)
			}
		}
		for i, sm := range s.Seams {
			for k := range 2 {
				if s.UVVert[sm.A[k]] != sm.Verts[k] || s.UVVert[sm.B[k]] != sm.Verts[k] {
					t.Fatalf("seam %d: sides disagree on vertex %d", i, k)
				}
			}
			if sm.A == sm.B {
				t.Fatalf("seam %d joins an edge to itself", i)
			}
			pa, pb, ok := s.SeamPartner(sm.A[0], sm.A[1])
			if !ok || pa != sm.B[0] || pb != sm.B[1] {
				t.Fatalf("seam %d: partner of A is %d-%d (%v), want B %v", i, pa, pb, ok, sm.B)
			}
			qa, qb, ok := s.SeamPartner(sm.B[1], sm.B[0])
			if !ok || qa != sm.A[1] || qb != sm.A[0] {
				t.Fatalf("seam %d: partner of reversed B is %d-%d, want %d-%d", i, qa, qb, sm.A[1], sm.A[0])
			}
		}
	})
}

func TestSurfaceLocate(t *testing.T) {
	forEachSurface(t, func(t *testing.T, s *Surface) {
		var other int
		for ti := range s.Tris {
			b := [3]float64{0.2, 0.3, 0.5}
			uv := s.UVAt(ti, b)
			got, gb, ok := s.Locate(uv)
			if !ok {
				t.Fatalf("triangle %d: interior point %v not found", ti, uv)
			}
			back := s.UVAt(got, gb)
			if math.Hypot(back[0]-uv[0], back[1]-uv[1]) > 1e-12 {
				t.Fatalf("triangle %d: located point moved from %v to %v", ti, uv, back)
			}
			if got != ti {
				// Only where the UV map folds over itself.
				other++
				if !nearFold(s, ti) || !nearFold(s, got) {
					t.Errorf("triangle %d: interior point found in triangle %d, away from any UV fold", ti, got)
				}
			}
		}
		t.Logf("%d of %d interior points found in another triangle, all at UV folds", other, len(s.Tris))
		if _, _, ok := s.Locate([2]float64{0.999, 0.999}); ok {
			t.Errorf("found a triangle in the empty UV corner")
		}
	})
}

func TestSurfaceMirror(t *testing.T) {
	forEachSurface(t, func(t *testing.T, s *Surface) {
		var missing, notInvolution int
		for i, m := range s.Mirror {
			if m < 0 {
				missing++
				continue
			}
			if s.Mirror[m] != int32(i) {
				notInvolution++
			}
		}
		t.Logf("%d of %d vertices have no mirror; %d mirror pairs are not mutual", missing, len(s.Mirror), notInvolution)
		if missing > len(s.Mirror)/100 || notInvolution > 0 {
			t.Errorf("mirror map is incomplete or not mutual")
		}

		rng := rand.New(rand.NewPCG(1, 2))
		var tried, failed int
		var worst float64
		for range 2000 {
			ti := rng.IntN(len(s.Tris))
			if nearFold(s, ti) {
				continue
			}
			b0, b1 := rng.Float64(), rng.Float64()
			if b0+b1 > 1 {
				b0, b1 = 1-b0, 1-b1
			}
			uv := s.UVAt(ti, [3]float64{b0, b1, 1 - b0 - b1})
			tried++
			muv, ok := s.MirrorUV(uv)
			if !ok {
				failed++
				continue
			}
			// The mirrored UV is drawn at the reflected body point.
			p := s.PointAt(s.Rest, ti, [3]float64{b0, b1, 1 - b0 - b1})
			mt, mb, ok := s.Locate(muv)
			if !ok {
				t.Fatalf("mirror of %v (%v) is off the skin", uv, muv)
			}
			q := s.PointAt(s.Rest, mt, mb)
			worst = max(worst, vec3.SubVV(q, vec3.T{-p[0], p[1], p[2]}).Norm())
			back, ok := s.MirrorUV(muv)
			if !ok || math.Hypot(back[0]-uv[0], back[1]-uv[1]) > 1e-3 {
				t.Errorf("mirroring %v twice gave %v", uv, back)
			}
		}
		t.Logf("MirrorUV failed for %d of %d points; worst reflection error %.2g m", failed, tried, worst)
		if failed > tried/100 {
			t.Errorf("MirrorUV failed too often")
		}
		if worst > 0.005 {
			t.Errorf("mirrored points land %.3g m from the reflection", worst)
		}
	})
}

func TestSurfaceFitAndInfluences(t *testing.T) {
	m, _ := testSurfaces(t)
	forEachSurface(t, func(t *testing.T, s *Surface) {
		got := s.Fit(m.Base.Verts)
		for i := range got {
			if got[i] != s.Rest[i] {
				t.Fatalf("vertex %d: Fit(base) = %v, Rest = %v", i, got[i], s.Rest[i])
			}
		}
		for v, ins := range s.Influences {
			var sum float64
			for _, in := range ins {
				sum += in.Weight
			}
			if len(ins) == 0 || math.Abs(sum-1) > 1e-9 {
				t.Fatalf("vertex %d: %d influences summing to %v", v, len(ins), sum)
			}
		}
	})
}

// foldRadius is how near, in meters, a UV fold may disturb lookups.
const foldRadius = 0.02

// nearFold reports whether triangle ti is within foldRadius of a UV fold.
func nearFold(s *Surface, ti int) bool {
	third := [3]float64{1. / 3, 1. / 3, 1. / 3}
	p := s.PointAt(s.Rest, ti, third)
	for _, f := range s.Folds {
		if vec3.SubVV(s.PointAt(s.Rest, int(f), third), p).Norm() < foldRadius {
			return true
		}
	}
	return false
}
