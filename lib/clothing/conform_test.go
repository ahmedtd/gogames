package clothing

import (
	"bytes"
	"flag"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/vec3"
)

var update = flag.Bool("update", false, "rewrite the example garments in data/garments")

// garmentsDir holds the checked-in example garments.
const garmentsDir = "../../data/garments"

// chestUV is a point on the front of the chest in the shared UV layout,
// in the main (torso, arms and legs) island.
var chestUV = [2]float64{0.381, 0.639}

// islandSpan returns how far left and right of u0 the horizontal line at
// v stays in island isl, plus up to overshoot of empty UV space beyond
// (stopping short of any other island).
func islandSpan(s *Surface, isl int32, u0, v, overshoot float64) (lo, hi float64) {
	const step = 1e-4
	in := func(u float64) int32 {
		ti, _, ok := s.Locate([2]float64{u, v})
		if !ok {
			return -1
		}
		return s.Island[s.TriUVs[ti][0]]
	}
	walk := func(dir float64) float64 {
		u := u0
		for in(u+dir*step) == isl {
			u += dir * step
		}
		for o := step; o <= overshoot && in(u+dir*step) == -1; o += step {
			u += dir * step
		}
		return u
	}
	return walk(-1), walk(1)
}

// Tube top band, in UV v. Its hems are straight in UV, so on the back,
// where the layout turns, they slope towards the spine.
const tubeLo, tubeHi = 0.635, 0.71

// tubeTop makes a nylon band around the chest: one piece spanning the
// main island at each height, and a little beyond, so it closes across
// the spine seam.
func tubeTop(s *Surface) *Pattern {
	ti, _, _ := s.Locate(chestUV)
	isl := s.Island[s.TriUVs[ti][0]]
	const rows, cols = 10, 48
	pc := Piece{Name: "band"}
	for r := 0; r <= rows; r++ {
		v := tubeLo + (tubeHi-tubeLo)*float64(r)/rows
		lo, hi := islandSpan(s, isl, chestUV[0], v, 0.006)
		for c := 0; c <= cols; c++ {
			pc.UV = append(pc.UV, [2]float64{lo + (hi-lo)*float64(c)/cols, v})
		}
	}
	at := func(r, c int) int32 { return int32(r*(cols+1) + c) }
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			pc.Tris = append(pc.Tris, [3]int32{at(r, c), at(r, c+1), at(r+1, c+1)}, [3]int32{at(r, c), at(r+1, c+1), at(r+1, c)})
		}
	}
	pc.TriMat = make([]uint16, len(pc.Tris))
	pc.Relax = make([]bool, len(pc.Tris))
	return &Pattern{Name: "tube top", Skin: s.Name, Materials: DefaultMaterials(Nylon), Pieces: []Piece{pc}}
}

// TestExampleGarments checks the checked-in example garments against
// their generators; -update rewrites them.
func TestExampleGarments(t *testing.T) {
	_, ss := testSurfaces(t)
	for name, p := range map[string]*Pattern{"tubetop": tubeTop(ss["female"])} {
		path := filepath.Join(garmentsDir, name+GarmentExt)
		var want bytes.Buffer
		if err := WriteGarment(&want, p); err != nil {
			t.Fatal(err)
		}
		if *update {
			if err := os.MkdirAll(garmentsDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, want.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%v (run with -update to write it)", err)
		}
		if !bytes.Equal(got, want.Bytes()) {
			t.Errorf("%s differs from its generator (run with -update)", path)
		}
	}
}

// topology checks that the garment is a manifold surface, and returns its
// Euler characteristic and its border edges.
func topology(t *testing.T, g *Garment) (euler int, border [][2]int32) {
	t.Helper()
	faces := map[[2]int32]int{}
	used := make([]bool, len(g.Embed))
	for _, tri := range g.Tris {
		for k := range 3 {
			a, b := tri[k], tri[(k+1)%3]
			if a == b {
				t.Fatalf("degenerate triangle %v", tri)
			}
			faces[edgeKey(a, b)]++
			used[a] = true
		}
	}
	for i, u := range used {
		if !u {
			t.Fatalf("vertex %d is in no triangle", i)
		}
	}
	for e, n := range faces {
		if n > 2 {
			t.Fatalf("edge %v has %d faces", e, n)
		}
		if n == 1 {
			border = append(border, e)
		}
	}
	return len(g.Embed) - len(faces) + len(g.Tris), border
}

// loops counts the closed loops the border edges form; it fails if they
// don't close.
func loops(t *testing.T, border [][2]int32) int {
	t.Helper()
	deg := map[int32][]int32{}
	for _, e := range border {
		deg[e[0]] = append(deg[e[0]], e[1])
		deg[e[1]] = append(deg[e[1]], e[0])
	}
	for v, ns := range deg {
		if len(ns) != 2 {
			t.Fatalf("border vertex %d has %d border edges", v, len(ns))
		}
	}
	seen := map[int32]bool{}
	n := 0
	for v := range deg {
		if seen[v] {
			continue
		}
		n++
		for stack := []int32{v}; len(stack) > 0; {
			u := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if seen[u] {
				continue
			}
			seen[u] = true
			stack = append(stack, deg[u]...)
		}
	}
	return n
}

// clippedArea is the UV area of surface triangle tri inside the
// pattern's geometry triangles, by polygon clipping: an independent check
// of the conform step's coverage.
func clippedArea(s *Surface, f *flatPattern, ti int) float64 {
	tu := s.TriUVs[ti]
	tri := [][2]float64{s.UVs[tu[0]], s.UVs[tu[1]], s.UVs[tu[2]]}
	if cross2(tri[0], tri[1], tri[2]) < 0 {
		return 0 // UV fold: skipped by the callers
	}
	var sum float64
	for _, pt := range f.tris {
		poly := tri
		for k := range 3 {
			a, b := f.uv[pt[k]], f.uv[pt[(k+1)%3]]
			var out [][2]float64
			for i := range poly {
				p, q := poly[i], poly[(i+1)%len(poly)]
				dp, dq := cross2(a, b, p), cross2(a, b, q)
				if dp >= 0 {
					out = append(out, p)
				}
				if dp >= 0 != (dq >= 0) {
					out = append(out, lerp2(p, q, dp/(dp-dq)))
				}
			}
			if poly = out; len(poly) < 3 {
				break
			}
		}
		for i := 1; i+1 < len(poly); i++ {
			sum += cross2(poly[0], poly[i], poly[i+1]) / 2
		}
	}
	return sum
}

// checkArea compares the garment's UV area with the clipped pattern area,
// away from UV folds.
func checkArea(t *testing.T, s *Surface, p *Pattern, g *Garment, tol float64) {
	t.Helper()
	f, err := flatten(p)
	if err != nil {
		t.Fatal(err)
	}
	fold := map[int32]bool{}
	for _, ti := range s.Folds {
		fold[ti] = true
	}
	var got, want float64
	for i := range g.Tris {
		if !fold[g.TriSurf[i]] {
			tu := g.TriUVs[i]
			got += math.Abs(cross2(g.UVs[tu[0]], g.UVs[tu[1]], g.UVs[tu[2]])) / 2
		}
	}
	for ti := range s.Tris {
		if !fold[int32(ti)] {
			want += clippedArea(s, f, ti)
		}
	}
	if want == 0 && got == 0 {
		return
	}
	// Snapping moves hard edges by up to snapDist.
	var perim float64
	hard, _ := f.hardEdges()
	for _, e := range hard {
		perim += dist2(f.uv[e[0]], f.uv[e[1]])
	}
	if math.Abs(got-want) > tol*want+2*snapDist*perim {
		t.Errorf("garment UV area %.6g, pattern clipped to the skin %.6g (%.3g%% off)", got, want, 100*math.Abs(got-want)/want)
	}
}

func TestConformTubeTop(t *testing.T) {
	_, ss := testSurfaces(t)
	p := tubeTop(ss["female"])
	forEachSurface(t, func(t *testing.T, s *Surface) {
		g, err := Conform(p, s)
		if err != nil {
			t.Fatal(err)
		}
		covered := 0
		for _, c := range g.Covered {
			if c {
				covered++
			}
		}
		euler, border := topology(t, g)
		t.Logf("%d vertices, %d triangles, %d cut surface triangles, %d covered, %d dropped",
			len(g.Embed), len(g.Tris), g.Stats.CutTris, covered, g.Stats.Dropped)
		if g.Stats.Dropped != 0 {
			t.Errorf("%d hard-edge pieces dropped", g.Stats.Dropped)
		}
		// A band around the body is a cylinder: no gap at the spine seam.
		if n := loops(t, border); euler != 0 || n != 2 {
			t.Errorf("Euler characteristic %d with %d border loops; a closed band has 0 and 2", euler, n)
		}
		// The borders are the two hems, and stretches of UV island border
		// whose other side the band doesn't reach (by the armpits, where
		// the back meets the underside of the arm).
		islandBorder := func(a, b [2]float64) bool {
			mid := lerp2(a, b, 0.5)
			ti, bary, ok := s.Locate(mid)
			if !ok {
				return false
			}
			tu := s.TriUVs[ti]
			for k := range 3 {
				if bary[(k+2)%3] < 1e-7 {
					if _, _, ok := s.SeamPartner(tu[k], tu[(k+1)%3]); ok {
						return true
					}
				}
			}
			return false
		}
		for i, tri := range g.Tris {
			for k := range 3 {
				a, b := tri[k], tri[(k+1)%3]
				for _, e := range border {
					if e != edgeKey(a, b) {
						continue
					}
					ua, ub := g.UVs[g.TriUVs[i][k]], g.UVs[g.TriUVs[i][(k+1)%3]]
					hem := func(uv [2]float64) bool { return math.Abs(uv[1]-tubeLo) < 2e-3 || math.Abs(uv[1]-tubeHi) < 2e-3 }
					if !(hem(ua) && hem(ub)) && !islandBorder(ua, ub) {
						t.Fatalf("border edge %v-%v is neither a hem nor on an island border", ua, ub)
					}
				}
			}
		}
		checkArea(t, s, p, g, 2e-3)

		// Fitting and posing: identity transforms leave it in place, and
		// every vertex lies on the skin.
		rest := g.Fit(s.Rest)
		id := make([]mh.Affine, 200)
		for i := range id {
			id[i] = mh.IdentityAffine()
		}
		posed := g.FitPosed(s.Rest, id)
		for i := range rest {
			if vec3.SubVV(posed[i], rest[i]).Norm() > 1e-12 {
				t.Fatalf("identity pose moved vertex %d by %g", i, vec3.SubVV(posed[i], rest[i]).Norm())
			}
		}
		for i, tri := range g.Tris {
			st := s.Tris[g.TriSurf[i]]
			a, b, c := s.Rest[st[0]], s.Rest[st[1]], s.Rest[st[2]]
			n := vec3.Normalize(vec3.CProd(vec3.SubVV(b, a), vec3.SubVV(c, a)))
			for _, v := range tri {
				if d := math.Abs(vec3.IProd(vec3.SubVV(rest[v], a), n)); d > 1e-9 {
					t.Fatalf("garment vertex %d is %g m off its surface triangle", v, d)
				}
			}
		}
	})
}

// TestConformTwoMaterials splits the tube top into leather and nylon
// halves: the join is a hard edge, but the garment stays one surface.
func TestConformTwoMaterials(t *testing.T) {
	_, ss := testSurfaces(t)
	p := tubeTop(ss["female"])
	p.Materials = DefaultMaterials(Nylon, Leather)
	pc := &p.Pieces[0]
	for i, tri := range pc.Tris {
		if (pc.UV[tri[0]][0]+pc.UV[tri[1]][0]+pc.UV[tri[2]][0])/3 < chestUV[0] {
			pc.TriMat[i] = 1
		}
	}
	forEachSurface(t, func(t *testing.T, s *Surface) {
		g, err := Conform(p, s)
		if err != nil {
			t.Fatal(err)
		}
		euler, border := topology(t, g)
		if n := loops(t, border); euler != 0 || n != 2 {
			t.Errorf("Euler characteristic %d with %d border loops, want 0 and 2", euler, n)
		}
		byEdge := map[[2]int32][]uint16{}
		for i, tri := range g.Tris {
			for k := range 3 {
				e := edgeKey(tri[k], tri[(k+1)%3])
				byEdge[e] = append(byEdge[e], g.TriMat[i])
			}
		}
		joins := 0
		for _, ms := range byEdge {
			if len(ms) == 2 && ms[0] != ms[1] {
				joins++
			}
		}
		if joins == 0 {
			t.Errorf("no edges join the two materials")
		}
		checkArea(t, s, p, g, 2e-3)
	})
}

// TestConformTJunction joins two pieces of one material whose shared side
// is cut differently: they must weld into one disk.
func TestConformTJunction(t *testing.T) {
	forEachSurface(t, func(t *testing.T, s *Surface) {
		u0, v0, w := chestUV[0]-0.03, chestUV[1]-0.03, 0.03
		p := &Pattern{Name: "patch", Materials: DefaultMaterials(Leather), Pieces: []Piece{
			{ // left square, its right side one edge
				UV:   [][2]float64{{u0, v0}, {u0 + w, v0}, {u0 + w, v0 + w}, {u0, v0 + w}},
				Tris: [][3]int32{{0, 1, 2}, {0, 2, 3}}, TriMat: []uint16{0, 0}, Relax: []bool{false, false},
			},
			{ // right square, its left side split in two
				UV:   [][2]float64{{u0 + w, v0}, {u0 + 2*w, v0}, {u0 + 2*w, v0 + w}, {u0 + w, v0 + w}, {u0 + w, v0 + w/2}},
				Tris: [][3]int32{{0, 1, 4}, {1, 2, 4}, {2, 3, 4}}, TriMat: []uint16{0, 0, 0}, Relax: []bool{false, false, false},
			},
		}}
		g, err := Conform(p, s)
		if err != nil {
			t.Fatal(err)
		}
		euler, border := topology(t, g)
		if n := loops(t, border); euler != 1 || n != 1 {
			t.Errorf("Euler characteristic %d with %d border loops; a disk has 1 and 1", euler, n)
		}
		checkArea(t, s, p, g, 1e-3)
	})
}

// TestConformRandom conforms random convex patches of mixed materials,
// some across seams and island borders.
func TestConformRandom(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 11))
	forEachSurface(t, func(t *testing.T, s *Surface) {
		trials := 40
		if n, err := strconv.Atoi(os.Getenv("CLOTHING_TRIALS")); err == nil {
			trials = n
		}
		for trial := range trials {
			c := [2]float64{0.05 + 0.9*rng.Float64(), 0.05 + 0.9*rng.Float64()}
			r := 0.01 + 0.08*rng.Float64()
			n := 3 + rng.IntN(8)
			pc := Piece{Name: "patch"}
			pc.UV = append(pc.UV, c)
			for k := range n {
				a := 2 * math.Pi * (float64(k) + 0.3*rng.Float64()) / float64(n)
				pc.UV = append(pc.UV, [2]float64{c[0] + r*math.Cos(a), c[1] + r*math.Sin(a)})
			}
			for k := range n {
				pc.Tris = append(pc.Tris, [3]int32{0, int32(1 + k), int32(1 + (k+1)%n)})
				pc.TriMat = append(pc.TriMat, uint16(rng.IntN(2)))
				pc.Relax = append(pc.Relax, false)
			}
			p := &Pattern{Name: "random", Materials: DefaultMaterials(Nylon, Leather), Pieces: []Piece{pc}}
			g, err := Conform(p, s)
			if err != nil {
				t.Fatalf("trial %d: %v", trial, err)
			}
			if len(s.Folds) == 0 && g.Stats.Dropped != 0 {
				t.Errorf("trial %d: %d dropped", trial, g.Stats.Dropped)
			}
			for _, ti := range g.Stats.DropTris {
				if !nearFold(s, int(ti)) {
					t.Errorf("trial %d: a piece was dropped at surface triangle %d, away from any UV fold", trial, ti)
				}
			}
			topology(t, g)
			checkArea(t, s, p, g, 5e-3)
		}
	})
}

// TestSheerCoversNothing: skin under sheer nylon stays drawn, while
// leather in the same place hides it.
func TestSheerCoversNothing(t *testing.T) {
	forEachSurface(t, func(t *testing.T, s *Surface) {
		u0, v0, w := chestUV[0]-0.03, chestUV[1]-0.03, 0.06
		for _, c := range []struct {
			mat     string
			covered bool
		}{{Nylon, false}, {Leather, true}} {
			if m, _ := MaterialKind(c.mat); (m.Sheer > 0) == c.covered || m.Opaque != c.covered {
				t.Fatalf("%s: sheer %v, opaque %v", c.mat, m.Sheer, m.Opaque)
			}
			p := &Pattern{Name: "patch", Materials: DefaultMaterials(c.mat), Pieces: []Piece{{
				UV:   [][2]float64{{u0, v0}, {u0 + w, v0}, {u0 + w, v0 + w}, {u0, v0 + w}},
				Tris: [][3]int32{{0, 1, 2}, {0, 2, 3}}, TriMat: []uint16{0, 0}, Relax: []bool{false, false},
			}}}
			g, err := Conform(p, s)
			if err != nil {
				t.Fatal(err)
			}
			n := 0
			for _, cv := range g.Covered {
				if cv {
					n++
				}
			}
			if (n > 0) != c.covered {
				t.Errorf("%s hides %d skin triangles", c.mat, n)
			}
		}
	})
}
