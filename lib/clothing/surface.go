package clothing

import (
	"fmt"
	"math"
	"slices"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/vec3"
)

// Surface is a skin that garments are fitted to: the hm08 body group, or a
// replacement skin. Every skin shares the hm08 UV layout, which is where
// patterns are drawn.
//
// Vertices are the skin's own. Fit places them on a morphed base mesh,
// and Influences carries the base skeleton's weights over to them, so
// anything embedded in the surface can be morphed and posed.
//
// UVs are welded per vertex on load: a vertex keeps one UV index for each
// distinct UV it is drawn with. A vertex with more than one UV index sits
// on a UV seam.
type Surface struct {
	Name string

	// Rest holds the vertices fitted to the unmorphed base mesh, in meters.
	Rest []vec3.T

	// Faces are the skin's polygons, counter-clockwise, and FaceUVs their
	// UV indices.
	Faces   [][]int32
	FaceUVs [][]int32

	// Tris fan the faces into triangles: vertex indices, UV indices, and
	// the face each came from.
	Tris    [][3]int32
	TriUVs  [][3]int32
	TriFace []int32

	// UVs are the welded texture coordinates; UVVert is the vertex each
	// belongs to.
	UVs    [][2]float64
	UVVert []int32

	// Folds lists the triangles drawn clockwise in UV: places where the
	// UV map folds over itself, so a UV point there can lie in more than
	// one triangle. hm08 has none; the female skin has a few at the
	// fingertips, the toes and in the mouth.
	Folds []int32

	// Island is the UV island of each UV index; Islands is their count.
	Island  []int32
	Islands int

	// Seams pair each island border edge with the border edge of another
	// island that joins the same two vertices on the body.
	Seams []Seam
	// Open lists border edges that have no partner: the skin's own holes
	// (the eye sockets, the mouth). As UV index pairs.
	Open [][2]int32

	// Mirror is the vertex at each vertex's reflection across x = 0, or -1
	// where none is close enough. Centerline vertices map to themselves.
	Mirror []int32

	// Influences are the bone weights of each vertex, summing to 1.
	Influences [][]mh.Influence

	proxy     *mh.Proxy // nil: the hm08 body, whose vertex i is base vertex i
	vertFaces [][]int32
	vertTris  [][]int32
	seamOf    map[[2]int32]int // directed UV edge -> index into Seams
	grid      uvGrid
}

// Seam is one body edge cut by the UV layout: the same two vertices drawn
// on two islands. A[k] and B[k] are the UV indices of Verts[k] on each
// side.
type Seam struct {
	Verts [2]int32
	A, B  [2]int32
}

// DefaultSkin is the replacement skin (in data/proxymeshes) garments are
// fitted to by default: the anatomically complete female skin.
const DefaultSkin = "female_generic_with_simplified_genitals_fixed"

// mirrorTolerance is how far, in meters, a vertex's reflection may land
// from the vertex it mirrors to.
const mirrorTolerance = 1e-3

// uvWeld is the UV distance under which two UVs of one vertex are the same.
const uvWeld = 1e-6

// BodySurface returns the hm08 body group as a surface.
func BodySurface(m *mh.Model) (*Surface, error) {
	faces := make([][]int32, len(m.BodyQuads))
	faceUVs := make([][]int32, len(m.BodyQuads))
	for i, q := range m.BodyQuads {
		faces[i] = q[:]
		faceUVs[i] = m.BodyQuadUVs[i][:]
	}
	infl := make([][]mh.Influence, m.BodyVerts)
	for v := range infl {
		infl[v] = normalized(m.Skeleton.Weights[v])
	}
	return newSurface("hm08", m.Base.Verts[:m.BodyVerts], faces, faceUVs, m.Base.UVs, infl, nil)
}

// ProxySurface returns a replacement skin (a data/proxymeshes proxy) as a
// surface.
func ProxySurface(m *mh.Model, p *mh.Proxy) (*Surface, error) {
	infl := make([][]mh.Influence, len(p.Ref))
	acc := map[int32]float64{}
	for i, r := range p.Ref {
		clear(acc)
		for k, v := range r {
			w := p.Weight[i][k]
			if w == 0 {
				continue
			}
			for _, in := range m.Skeleton.Weights[v] {
				acc[in.Bone] += w * in.Weight
			}
		}
		var ins []mh.Influence
		for b, w := range acc {
			ins = append(ins, mh.Influence{Bone: b, Weight: w})
		}
		infl[i] = normalized(ins)
	}
	return newSurface(p.Name, p.Fit(m.Base.Verts), p.Faces, p.FaceUVs, p.UVs, infl, p)
}

// normalized returns the influences sorted by bone and scaled to sum to 1.
func normalized(ins []mh.Influence) []mh.Influence {
	out := slices.Clone(ins)
	slices.SortFunc(out, func(a, b mh.Influence) int { return int(a.Bone - b.Bone) })
	var sum float64
	for _, in := range out {
		sum += in.Weight
	}
	if math.Abs(sum) > 1e-12 {
		for i := range out {
			out[i].Weight /= sum
		}
	}
	return out
}

func newSurface(name string, rest []vec3.T, faces, faceUVs [][]int32, uvs [][2]float64, infl [][]mh.Influence, p *mh.Proxy) (*Surface, error) {
	s := &Surface{
		Name:       name,
		Rest:       rest,
		Faces:      faces,
		Influences: infl,
		proxy:      p,
	}
	if err := s.weld(faceUVs, uvs); err != nil {
		return nil, err
	}
	for fi, f := range s.Faces {
		fu := s.FaceUVs[fi]
		for k := 1; k+1 < len(f); k++ {
			s.Tris = append(s.Tris, [3]int32{f[0], f[k], f[k+1]})
			s.TriUVs = append(s.TriUVs, [3]int32{fu[0], fu[k], fu[k+1]})
			s.TriFace = append(s.TriFace, int32(fi))
		}
	}
	for ti, t := range s.TriUVs {
		a, b, c := s.UVs[t[0]], s.UVs[t[1]], s.UVs[t[2]]
		if (b[0]-a[0])*(c[1]-a[1])-(b[1]-a[1])*(c[0]-a[0]) < 0 {
			s.Folds = append(s.Folds, int32(ti))
		}
	}
	s.vertTris = make([][]int32, len(rest))
	for ti, t := range s.Tris {
		for _, v := range t {
			s.vertTris[v] = append(s.vertTris[v], int32(ti))
		}
	}
	s.vertFaces = make([][]int32, len(rest))
	for fi, f := range s.Faces {
		for _, v := range f {
			s.vertFaces[v] = append(s.vertFaces[v], int32(fi))
		}
	}
	s.findIslands()
	if err := s.pairSeams(); err != nil {
		return nil, err
	}
	s.buildMirror()
	s.grid = newUVGrid(s.UVs, s.TriUVs)
	return s, nil
}

// weld gives each vertex one UV index per distinct UV it is drawn with.
func (s *Surface) weld(faceUVs [][]int32, uvs [][2]float64) error {
	type key struct {
		v    int32
		u, w int64
	}
	ids := map[key]int32{}
	s.FaceUVs = make([][]int32, len(s.Faces))
	for fi, f := range s.Faces {
		if len(faceUVs[fi]) != len(f) {
			return fmt.Errorf("%s: face %d has %d UVs for %d vertices", s.Name, fi, len(faceUVs[fi]), len(f))
		}
		out := make([]int32, len(f))
		for k, v := range f {
			ti := faceUVs[fi][k]
			if ti < 0 || int(ti) >= len(uvs) {
				return fmt.Errorf("%s: face %d has no UV", s.Name, fi)
			}
			uv := uvs[ti]
			kk := key{v, int64(math.Round(uv[0] / uvWeld)), int64(math.Round(uv[1] / uvWeld))}
			id, ok := ids[kk]
			if !ok {
				id = int32(len(s.UVs))
				ids[kk] = id
				s.UVs = append(s.UVs, uv)
				s.UVVert = append(s.UVVert, v)
			}
			out[k] = id
		}
		s.FaceUVs[fi] = out
	}
	return nil
}

// findIslands labels the UV indices connected through face edges.
func (s *Surface) findIslands() {
	parent := make([]int32, len(s.UVs))
	for i := range parent {
		parent[i] = int32(i)
	}
	var find func(int32) int32
	find = func(a int32) int32 {
		for parent[a] != a {
			parent[a] = parent[parent[a]]
			a = parent[a]
		}
		return a
	}
	for _, fu := range s.FaceUVs {
		for k := 1; k < len(fu); k++ {
			parent[find(fu[k])] = find(fu[0])
		}
	}
	label := map[int32]int32{}
	s.Island = make([]int32, len(s.UVs))
	for i := range s.UVs {
		r := find(int32(i))
		l, ok := label[r]
		if !ok {
			l = int32(len(label))
			label[r] = l
		}
		s.Island[i] = l
	}
	s.Islands = len(label)
}

// pairSeams finds the UV border edges and matches them across islands.
func (s *Surface) pairSeams() error {
	// Count each undirected UV edge's faces; borders have one.
	type edge struct{ a, b int32 } // directed, as the face winds
	uses := map[[2]int32]int{}
	var dir []edge
	for _, fu := range s.FaceUVs {
		for k := range fu {
			a, b := fu[k], fu[(k+1)%len(fu)]
			uses[[2]int32{min(a, b), max(a, b)}]++
			dir = append(dir, edge{a, b})
		}
	}
	byVerts := map[[2]int32][]edge{}
	for _, e := range dir {
		if n := uses[[2]int32{min(e.a, e.b), max(e.a, e.b)}]; n > 2 {
			return fmt.Errorf("%s: UV edge %d-%d is used by %d faces", s.Name, e.a, e.b, n)
		} else if n == 2 {
			continue
		}
		va, vb := s.UVVert[e.a], s.UVVert[e.b]
		k := [2]int32{min(va, vb), max(va, vb)}
		byVerts[k] = append(byVerts[k], e)
	}
	s.seamOf = map[[2]int32]int{}
	keys := make([][2]int32, 0, len(byVerts))
	for k := range byVerts {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b [2]int32) int {
		if a[0] != b[0] {
			return int(a[0] - b[0])
		}
		return int(a[1] - b[1])
	})
	for _, k := range keys {
		es := byVerts[k]
		switch len(es) {
		case 1:
			s.Open = append(s.Open, [2]int32{es[0].a, es[0].b})
		case 2:
			x, y := es[0], es[1]
			sm := Seam{Verts: [2]int32{s.UVVert[x.a], s.UVVert[x.b]}, A: [2]int32{x.a, x.b}}
			// The other side winds the other way: its b is our a's vertex.
			if s.UVVert[y.b] == sm.Verts[0] {
				sm.B = [2]int32{y.b, y.a}
			} else {
				sm.B = [2]int32{y.a, y.b}
			}
			i := len(s.Seams)
			s.Seams = append(s.Seams, sm)
			s.seamOf[[2]int32{x.a, x.b}] = i
			s.seamOf[[2]int32{y.a, y.b}] = i
		default:
			return fmt.Errorf("%s: body edge %d-%d borders %d UV islands", s.Name, k[0], k[1], len(es))
		}
	}
	return nil
}

// SeamPartner returns, for the border edge from UV index a to b, the UV
// indices of the same two vertices on the other side of the seam.
func (s *Surface) SeamPartner(a, b int32) (pa, pb int32, ok bool) {
	i, ok := s.seamOf[[2]int32{a, b}]
	if !ok {
		if i, ok = s.seamOf[[2]int32{b, a}]; !ok {
			return 0, 0, false
		}
	}
	sm := s.Seams[i]
	// Pick the side holding both ends. (At the tip of a cut both sides
	// share one UV index, so one end alone can't tell.)
	side, other := sm.A, sm.B
	if !(slices.Contains(sm.A[:], a) && slices.Contains(sm.A[:], b)) {
		side, other = sm.B, sm.A
	}
	if side[0] == a {
		return other[0], other[1], true
	}
	return other[1], other[0], true
}

// buildMirror matches each vertex with the vertex nearest its reflection.
func (s *Surface) buildMirror() {
	const cell = 0.01
	type key [3]int64
	at := func(p vec3.T) key {
		return key{int64(math.Floor(p[0] / cell)), int64(math.Floor(p[1] / cell)), int64(math.Floor(p[2] / cell))}
	}
	hash := map[key][]int32{}
	for i, p := range s.Rest {
		hash[at(p)] = append(hash[at(p)], int32(i))
	}
	s.Mirror = make([]int32, len(s.Rest))
	for i, p := range s.Rest {
		q := vec3.T{-p[0], p[1], p[2]}
		c := at(q)
		best, bd := int32(-1), mirrorTolerance
		for dx := int64(-1); dx <= 1; dx++ {
			for dy := int64(-1); dy <= 1; dy++ {
				for dz := int64(-1); dz <= 1; dz++ {
					for _, j := range hash[key{c[0] + dx, c[1] + dy, c[2] + dz}] {
						if d := vec3.SubVV(s.Rest[j], q).Norm(); d < bd {
							best, bd = j, d
						}
					}
				}
			}
		}
		s.Mirror[i] = best
	}
}

// Fit places the vertices on base, a morph of the whole base mesh.
func (s *Surface) Fit(base []vec3.T) []vec3.T {
	if s.proxy != nil {
		return s.proxy.Fit(base)
	}
	return slices.Clone(base[:len(s.Rest)])
}

// Locate finds the triangle containing a UV point, and the point's
// barycentric coordinates in it.
func (s *Surface) Locate(uv [2]float64) (tri int, bary [3]float64, ok bool) {
	return s.grid.locate(s.UVs, s.TriUVs, uv)
}

// UVAt returns the UV point at barycentrics bary in triangle tri.
func (s *Surface) UVAt(tri int, bary [3]float64) [2]float64 {
	t := s.TriUVs[tri]
	var uv [2]float64
	for k := range 3 {
		uv[0] += bary[k] * s.UVs[t[k]][0]
		uv[1] += bary[k] * s.UVs[t[k]][1]
	}
	return uv
}

// PointAt returns the point at barycentrics bary in triangle tri, for
// surface vertices verts.
func (s *Surface) PointAt(verts []vec3.T, tri int, bary [3]float64) vec3.T {
	t := s.Tris[tri]
	return vec3.AddVV(vec3.AddVV(vec3.MulVS(verts[t[0]], bary[0]), vec3.MulVS(verts[t[1]], bary[1])), vec3.MulVS(verts[t[2]], bary[2]))
}

// MirrorUV returns the UV point at the reflection across x = 0 of the
// body point drawn at uv. ok is false off the skin, or where the mesh is
// not symmetric.
func (s *Surface) MirrorUV(uv [2]float64) ([2]float64, bool) {
	tri, bary, ok := s.Locate(uv)
	if !ok {
		return uv, false
	}
	t := s.Tris[tri]
	var m [3]int32
	for k, v := range t {
		if m[k] = s.Mirror[v]; m[k] < 0 {
			return uv, false
		}
	}
	// The mirror face holds all three reflected corners. (The reflected
	// triangle need not be one of its fan triangles: a quad's diagonal
	// can flip.)
	for _, fi := range s.vertFaces[m[0]] {
		f, fu := s.Faces[fi], s.FaceUVs[fi]
		var out [2]float64
		found := 0
		for k := range 3 {
			for c, v := range f {
				if v == m[k] {
					out[0] += bary[k] * s.UVs[fu[c]][0]
					out[1] += bary[k] * s.UVs[fu[c]][1]
					found++
					break
				}
			}
		}
		if found == 3 {
			return out, true
		}
	}
	return uv, false
}

// uvGrid buckets triangles by the UV cells their bounds overlap.
type uvGrid struct {
	n     int
	lo    [2]float64
	size  [2]float64
	cells [][]int32
}

func newUVGrid(uvs [][2]float64, tris [][3]int32) uvGrid {
	g := uvGrid{n: 128}
	lo := [2]float64{math.Inf(1), math.Inf(1)}
	hi := [2]float64{math.Inf(-1), math.Inf(-1)}
	for _, uv := range uvs {
		for k := range 2 {
			lo[k], hi[k] = min(lo[k], uv[k]), max(hi[k], uv[k])
		}
	}
	g.lo = lo
	for k := range 2 {
		g.size[k] = max(hi[k]-lo[k], 1e-9) / float64(g.n)
	}
	g.cells = make([][]int32, g.n*g.n)
	for ti, t := range tris {
		blo := [2]float64{math.Inf(1), math.Inf(1)}
		bhi := [2]float64{math.Inf(-1), math.Inf(-1)}
		for _, i := range t {
			for k := range 2 {
				blo[k], bhi[k] = min(blo[k], uvs[i][k]), max(bhi[k], uvs[i][k])
			}
		}
		x0, y0 := g.cell(blo)
		x1, y1 := g.cell(bhi)
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				g.cells[y*g.n+x] = append(g.cells[y*g.n+x], int32(ti))
			}
		}
	}
	return g
}

// query calls fn for every triangle in the cells the box lo-hi overlaps;
// a triangle can come more than once.
func (g *uvGrid) query(lo, hi [2]float64, fn func(ti int32)) {
	x0, y0 := g.cell(lo)
	x1, y1 := g.cell(hi)
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			for _, ti := range g.cells[y*g.n+x] {
				fn(ti)
			}
		}
	}
}

func (g *uvGrid) cell(uv [2]float64) (x, y int) {
	x = int(math.Floor((uv[0] - g.lo[0]) / g.size[0]))
	y = int(math.Floor((uv[1] - g.lo[1]) / g.size[1]))
	return min(max(x, 0), g.n-1), min(max(y, 0), g.n-1)
}

// locateEps is how far outside a triangle, in barycentric terms, a point
// may be and still count as in it (for points on shared edges).
const locateEps = 1e-9

// locate returns the triangle that contains uv most deeply: the one whose
// smallest barycentric coordinate is largest.
func (g *uvGrid) locate(uvs [][2]float64, tris [][3]int32, uv [2]float64) (int, [3]float64, bool) {
	x, y := g.cell(uv)
	best, bestMin := -1, -locateEps
	var bestBary [3]float64
	for _, ti := range g.cells[y*g.n+x] {
		t := tris[ti]
		b, ok := barycentric(uvs[t[0]], uvs[t[1]], uvs[t[2]], uv)
		if !ok {
			continue
		}
		if m := min(b[0], b[1], b[2]); m >= bestMin {
			best, bestMin, bestBary = int(ti), m, b
		}
	}
	return best, bestBary, best >= 0
}

// barycentric returns p's barycentric coordinates in triangle abc; ok is
// false for a degenerate triangle.
func barycentric(a, b, c, p [2]float64) ([3]float64, bool) {
	d := (b[1]-c[1])*(a[0]-c[0]) + (c[0]-b[0])*(a[1]-c[1])
	if math.Abs(d) < 1e-18 {
		return [3]float64{}, false
	}
	l0 := ((b[1]-c[1])*(p[0]-c[0]) + (c[0]-b[0])*(p[1]-c[1])) / d
	l1 := ((c[1]-a[1])*(p[0]-c[0]) + (a[0]-c[0])*(p[1]-c[1])) / d
	return [3]float64{l0, l1, 1 - l0 - l1}, true
}
