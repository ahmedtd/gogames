package clothing

import (
	"math"
	"os"
	"slices"
	"sync"
	"testing"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/vec3"
)

var (
	femaleOnce sync.Once
	femaleBody []vec3.T
	femaleErr  error
)

// femalePreset returns the base mesh morphed to the viewer's female
// preset, so the breasts have a cleft between them.
func femalePreset(t *testing.T) []vec3.T {
	t.Helper()
	m, _ := testSurfaces(t)
	femaleOnce.Do(func() {
		dir := os.Getenv("MAKEHUMAN_DATA")
		if dir == "" {
			if dir, femaleErr = mh.FindDataDir(); femaleErr != nil {
				return
			}
		}
		mods, err := mh.LoadModifiers(dir)
		if err != nil {
			femaleErr = err
			return
		}
		femaleBody, femaleErr = m.Morph(mods.Targets(mh.Values{"macrodetails/Gender": 0}))
	})
	if femaleErr != nil {
		t.Fatal(femaleErr)
	}
	return femaleBody
}

// cleavageTop is the tube top, in a material, with a strip down the front
// centre relaxed.
func cleavageTop(s *Surface, halfWidth float64, mat string) *Pattern {
	p := tubeTop(s)
	p.Materials = DefaultMaterials(mat)
	pc := &p.Pieces[0]
	for ti, tr := range pc.Tris {
		u := (pc.UV[tr[0]][0] + pc.UV[tr[1]][0] + pc.UV[tr[2]][0]) / 3
		pc.Relax[ti] = math.Abs(u-chestUV[0]) < halfWidth
	}
	return p
}

func TestRelaxCleavage(t *testing.T) {
	for _, mat := range []string{Nylon, Leather} {
		t.Run(mat, func(t *testing.T) { testRelaxCleavage(t, mat) })
	}
}

func testRelaxCleavage(t *testing.T, mat string) {
	_, ss := testSurfaces(t)
	s := ss["female"]
	skin := s.Fit(femalePreset(t))
	g, err := Conform(cleavageTop(s, 0.03, mat), s)
	if err != nil {
		t.Fatal(err)
	}
	r := g.Relax(skin)
	if r == nil || r.Free == 0 {
		t.Fatal("nothing relaxed")
	}
	x0 := g.Fit(skin)
	x := g.FitRelaxed(skin, r)

	// Pinned vertices stay put; free ones, and the faces between them,
	// never end up inside the body.
	obs := newObstacle(s, skin, x0, slices.Repeat([]bool{true}, len(x0)), 0.08)
	vertUV := make([][2]float64, len(x))
	for ti, tr := range g.Tris {
		for k, v := range tr {
			vertUV[v] = g.UVs[g.TriUVs[ti][k]]
		}
	}
	free := 0
	var cleft float64 // the largest lift near the front centre
	for v := range x {
		if r.Offsets[v] == (vec3.T{}) {
			continue
		}
		free++
		q, n, ok := obs.closest(x[v])
		if ok && vec3.IProd(vec3.SubVV(x[v], q), n) < -1e-4 {
			t.Errorf("vertex %d is %.1f mm inside the skin", v, -1000*vec3.IProd(vec3.SubVV(x[v], q), n))
		}
		uv := vertUV[v]
		if math.Abs(uv[0]-chestUV[0]) < 0.006 {
			cleft = max(cleft, r.Offsets[v].Norm())
		}
	}
	if free > r.Free {
		t.Errorf("%d vertices moved, %d free", free, r.Free)
	}
	for ti, tr := range g.Tris {
		if !g.TriRelax[ti] {
			continue
		}
		c := vec3.MulVS(vec3.AddVV(vec3.AddVV(x[tr[0]], x[tr[1]]), x[tr[2]]), 1.0/3)
		if q, n, ok := obs.closest(c); ok && vec3.IProd(vec3.SubVV(c, q), n) < -5e-4 {
			t.Errorf("face %d dips %.1f mm into the skin", ti, -1000*vec3.IProd(vec3.SubVV(c, q), n))
		}
	}
	t.Logf("%d free vertices, max lift %.1f mm, at the cleft %.1f mm", r.Free, 1000*r.MaxLift, 1000*cleft)
	if cleft < 0.004 {
		t.Errorf("the nylon lifts only %.1f mm at the cleft, want a bridge", 1000*cleft)
	}
	// Deterministic.
	r2 := g.Relax(skin)
	if !slices.Equal(r.Offsets, r2.Offsets) {
		t.Error("two solves differ")
	}
}

// Skin under relaxed faces is still drawn, since the cloth leaves it.
func TestRelaxedFacesDontCover(t *testing.T) {
	_, ss := testSurfaces(t)
	s := ss["female"]
	p := tubeTop(s)
	for i := range p.Pieces[0].Relax {
		p.Pieces[0].Relax[i] = true
	}
	g, err := Conform(p, s)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(g.Covered, true) {
		t.Error("relaxed faces hide skin")
	}
}

// The obstacle's normals face out of the body.
func TestObstacleNormalsOutward(t *testing.T) {
	_, ss := testSurfaces(t)
	s := ss["female"]
	skin := s.Fit(femalePreset(t))
	ti, b, ok := s.Locate([2]float64{chestUV[0], 0.58}) // the belly
	if !ok {
		t.Fatal("no belly")
	}
	p := s.PointAt(skin, ti, b)
	obs := newObstacle(s, skin, []vec3.T{p}, []bool{true}, 0.05)
	_, n, ok := obs.closest(p)
	if !ok || n[2] < 0.7 {
		t.Errorf("belly normal %v, want facing +z (forwards)", n)
	}
}

func TestClosestOnTriangle(t *testing.T) {
	a, b, c := vec3.T{0, 0, 0}, vec3.T{1, 0, 0}, vec3.T{0, 1, 0}
	for _, tc := range []struct{ p, want vec3.T }{
		{vec3.T{0.2, 0.2, 1}, vec3.T{0.2, 0.2, 0}},
		{vec3.T{-1, -1, 0}, a},
		{vec3.T{2, -0.5, 0}, b},
		{vec3.T{1, 1, 0}, vec3.T{0.5, 0.5, 0}},
		{vec3.T{0.5, -1, 3}, vec3.T{0.5, 0, 0}},
	} {
		got, bary := closestOnTriangle(tc.p, a, b, c)
		if vec3.SubVV(got, tc.want).Norm() > 1e-12 {
			t.Errorf("%v: got %v, want %v", tc.p, got, tc.want)
		}
		back := vec3.AddVV(vec3.AddVV(vec3.MulVS(a, bary[0]), vec3.MulVS(b, bary[1])), vec3.MulVS(c, bary[2]))
		if vec3.SubVV(back, got).Norm() > 1e-12 {
			t.Errorf("%v: barycentrics %v give %v", tc.p, bary, back)
		}
	}
}

func BenchmarkRelaxCleavage(b *testing.B) {
	t := &testing.T{}
	_, ss := testSurfaces(t)
	s := ss["female"]
	skin := s.Fit(femalePreset(t))
	g, err := Conform(cleavageTop(s, 0.03, Nylon), s)
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		g.Relax(skin)
	}
}

// slitStrip is a strip of canvas down the vulva, all relaxed, as a grid in
// UV about as coarse as the editor meshes.
func slitStrip(s *Surface) *Pattern {
	const rows, cols = 24, 6
	const u0, v0, u1, v1 = 0.368, 0.36, 0.393, 0.47
	pc := Piece{Name: "strip"}
	for r := 0; r <= rows; r++ {
		for c := 0; c <= cols; c++ {
			pc.UV = append(pc.UV, [2]float64{u0 + (u1-u0)*float64(c)/cols, v0 + (v1-v0)*float64(r)/rows})
		}
	}
	at := func(r, c int) int32 { return int32(r*(cols+1) + c) }
	for r := range rows {
		for c := range cols {
			pc.Tris = append(pc.Tris, [3]int32{at(r, c), at(r, c+1), at(r+1, c+1)}, [3]int32{at(r, c), at(r+1, c+1), at(r+1, c)})
		}
	}
	pc.TriMat = make([]uint16, len(pc.Tris))
	pc.Relax = slices.Repeat([]bool{true}, len(pc.Tris))
	return &Pattern{Name: "strip", Skin: s.Name, Materials: DefaultMaterials(Canvas), Pieces: []Piece{pc}}
}

// meshSlice is where the mesh crosses the plane y = y0, as (x, z) points.
func meshSlice(verts []vec3.T, tris [][3]int32, y0 float64) [][2]float64 {
	var out [][2]float64
	for _, tr := range tris {
		for k := range 3 {
			a, b := verts[tr[k]], verts[tr[(k+1)%3]]
			if (a[1]-y0)*(b[1]-y0) < 0 {
				f := (y0 - a[1]) / (b[1] - a[1])
				out = append(out, [2]float64{a[0] + f*(b[0]-a[0]), a[2] + f*(b[2]-a[2])})
			}
		}
	}
	return out
}

// Canvas over the vulva spans it: no crease down into the slit, wherever
// the pattern's vertices fell on its walls.
func TestRelaxSpansSlit(t *testing.T) {
	_, ss := testSurfaces(t)
	s := ss["female"]
	g, err := Conform(slitStrip(s), s)
	if err != nil {
		t.Fatal(err)
	}
	r := g.Relax(s.Rest)
	x := g.FitRelaxed(s.Rest, r)
	for _, y0 := range []float64{-0.03, -0.04, -0.05} {
		// The notch is how far the cloth's centre line sits below the
		// highest cloth beside it, over the lips.
		centre, lips := math.Inf(1), math.Inf(-1)
		for _, q := range meshSlice(x, g.Tris, y0) {
			switch ax := math.Abs(q[0]); {
			case ax < 0.0015:
				centre = min(centre, q[1])
			case ax > 0.0025 && ax < 0.006:
				lips = max(lips, q[1])
			}
		}
		if math.IsInf(centre, 0) || math.IsInf(lips, 0) {
			t.Fatalf("y %.3f: the strip doesn't cross the slit", y0)
		}
		notch := lips - centre
		t.Logf("y %.3f: notch %.1f mm", y0, 1000*notch)
		if notch > 0.0015 {
			t.Errorf("y %.3f: the cloth dips %.1f mm into the slit", y0, 1000*notch)
		}
	}
}
