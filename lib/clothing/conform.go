package clothing

import (
	"cmp"
	"fmt"
	"math"
	"slices"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// Garment is a pattern conformed to a surface: the skin's triangles under
// the pattern, cut along the pattern's hard edges. Inside a piece it has
// the skin's own vertices and triangles; at hems, material changes and
// stitched edges it cuts across them in straight UV lines.
//
// Every vertex is embedded in the surface (Embed), so Fit and FitPosed
// place the garment on any morph and pose of the body.
type Garment struct {
	Name      string
	Surface   *Surface
	Materials []Material

	// Embed places each vertex on the surface; Influences are its bone
	// weights, blended from the surface's.
	Embed      []Embedding
	Influences [][]mh.Influence

	// Tris are counter-clockwise in UV. TriUVs index UVs (body UV, as
	// drawn); a vertex on a UV seam has a UV on each side.
	Tris   [][3]int32
	TriUVs [][3]int32
	UVs    [][2]float64
	// TriMat indexes Materials; TriRelax is the pattern's relax flag;
	// TriSurf is the surface triangle each lies in.
	TriMat   []uint16
	TriRelax []bool
	TriSurf  []int32

	// Covered marks surface triangles wholly under opaque garment faces
	// that are not relaxed:
	// they need not be drawn.
	Covered []bool

	// Stitches are the pattern's stitched edges; Decor its decorations;
	// Trimmed its trimmed edges, in Trims; Gathered its gathered edges,
	// in Gathers; Draped its draped edges, in Drapes; Laces its lacings.
	// Dress draws them.
	Stitches []Stitch
	Decor    []Decoration
	Trims    []Trim
	Trimmed  []TrimSeg
	Gathers  []Gather
	Gathered []GatherSeg
	Drapes   []Drape
	Draped   []DrapeSeg
	Laces    []Lacing

	// Stats describe the cut.
	Stats ConformStats
}

// Stitch is a stitched pattern edge, as a UV segment, and whether its
// thread shows on each side: Thread[0] on the left of UV[0] to UV[1]
// (counter-clockwise from it), Thread[1] on the right.
type Stitch struct {
	UV     [2][2]float64
	Thread [2]bool
}

// TrimSeg is a trimmed pattern edge, as a UV segment with the cloth on
// its left (counter-clockwise from UV[0] to UV[1]), and its index in
// Garment.Trims.
type TrimSeg struct {
	UV   [2][2]float64
	Trim uint16
}

// GatherSeg is a gathered pattern edge, as a UV segment with the cloth on
// its left, and its index in Garment.Gathers.
type GatherSeg struct {
	UV     [2][2]float64
	Gather uint16
}

// Embedding is a point on the surface: a weighted sum of up to three
// surface vertices.
type Embedding struct {
	Verts [3]int32
	W     [3]float64
}

// ConformStats count the work and the trouble.
type ConformStats struct {
	// CutTris is the number of surface triangles a hard edge crosses.
	CutTris int
	// Dropped counts hard-edge pieces that could not be placed in a
	// surface triangle (at UV folds), and constraints the triangulation
	// could not insert. hm08 has none; the female skin's UV folds cause
	// some.
	Dropped int
	// DropTris are surface triangles where pieces were dropped.
	DropTris []int32
}

const (
	// snapDist is the UV distance under which a hard-edge point moves onto
	// a nearby surface vertex or edge, to avoid sliver triangles.
	snapDist = 5e-5
	// seamMerge is the UV distance under which crossings of one body edge,
	// drawn on the two sides of a seam, become one vertex.
	seamMerge = 3e-3
	// weldDist welds pattern vertices of different pieces.
	weldDist = 1e-9
	// orientEps is the cross product under which three UV points are
	// collinear.
	orientEps = 1e-15
)

// pkey names a garment vertex by where it sits on the surface, so the
// triangles that share it agree on it exactly.
type pkey struct {
	kind    uint8 // kindVert, kindEdge, kindInner, kindOutside
	a, b, c int32
}

const (
	kindVert    = iota + 1 // a: surface vertex
	kindEdge               // a, b: the edge's vertices, lo < hi; c: entry in the edge's crossings
	kindInner              // a: surface triangle; b: pattern vertex
	kindOutside            // off the skin; b: pattern vertex
)

// flatPattern is every geometry piece of a pattern welded into one planar
// mesh.
type flatPattern struct {
	uv       [][2]float64
	tris     [][3]int32
	mat      []uint16
	relax    []bool
	stitched map[[2]int32]bool
	// bare holds stitched edges with no thread on one side, directed so
	// that side's triangle is on their left.
	bare map[[2]int32]bool
}

func edgeKey(a, b int32) [2]int32 { return [2]int32{min(a, b), max(a, b)} }

// cross2 is the cross product of ab and ac. The conversions round each
// product by itself: arm64 would otherwise fuse one with the subtraction,
// and the result for collinear points would not cancel as it does on amd64.
func cross2(a, b, c [2]float64) float64 {
	return float64((b[0]-a[0])*(c[1]-a[1])) - float64((b[1]-a[1])*(c[0]-a[0]))
}

func lerp2(a, b [2]float64, t float64) [2]float64 {
	return [2]float64{a[0] + (b[0]-a[0])*t, a[1] + (b[1]-a[1])*t}
}

func dist2(a, b [2]float64) float64 { return math.Hypot(a[0]-b[0], a[1]-b[1]) }

// pieceTrims returns a piece's trimmed edges as UV segments, each with the
// piece on its left.
func pieceTrims(pc *Piece) []TrimSeg {
	var out []TrimSeg
	for _, te := range pc.Trimmed {
		if uv, ok := pieceBorderUV(pc, te.Edge); ok {
			out = append(out, TrimSeg{UV: uv, Trim: te.Trim})
		}
	}
	return out
}

// pieceGathers returns a piece's gathered edges as UV segments, each with
// the piece on its left.
func pieceGathers(pc *Piece) []GatherSeg {
	var out []GatherSeg
	for _, ge := range pc.Gathered {
		if uv, ok := pieceBorderUV(pc, ge.Edge); ok {
			out = append(out, GatherSeg{UV: uv, Gather: ge.Gather})
		}
	}
	return out
}

// pieceBorderUV is border edge e of pc as a UV segment with the piece on
// its left.
func pieceBorderUV(pc *Piece, e [2]int32) ([2][2]float64, bool) {
	a, b := e[0], e[1]
	for _, t := range pc.Tris {
		for k := range 3 {
			if edgeKey(t[k], t[(k+1)%3]) != edgeKey(a, b) {
				continue
			}
			if cross2(pc.UV[a], pc.UV[b], pc.UV[t[(k+2)%3]]) < 0 {
				a, b = b, a
			}
			return [2][2]float64{pc.UV[a], pc.UV[b]}, true
		}
	}
	return [2][2]float64{}, false
}

// flatten welds the pieces' vertices, drops non-geometry materials and
// degenerate triangles, makes every triangle counter-clockwise, and splits
// triangles at T-junctions so touching pieces share their vertices.
func flatten(p *Pattern) (*flatPattern, error) {
	f := &flatPattern{stitched: map[[2]int32]bool{}, bare: map[[2]int32]bool{}}
	ids := map[[2]int64]int32{}
	weld := func(uv [2]float64) int32 {
		k := [2]int64{int64(math.Round(uv[0] / weldDist)), int64(math.Round(uv[1] / weldDist))}
		if id, ok := ids[k]; ok {
			return id
		}
		id := int32(len(f.uv))
		ids[k] = id
		f.uv = append(f.uv, uv)
		return id
	}
	geom := make([]bool, len(p.Materials))
	for i, mat := range p.Materials {
		m, ok := mat.Spec()
		if !ok {
			return nil, fmt.Errorf("unknown material %q", mat.Kind)
		}
		geom[i] = m.Geometry
	}
	for _, pc := range p.Pieces {
		vid := make([]int32, len(pc.UV))
		for i, uv := range pc.UV {
			vid[i] = weld(uv)
		}
		// A bare edge is bare on its left. A border edge has the piece on
		// one side only, so it is bare there whichever way it runs.
		uses := map[[2]int32]int{}
		for _, t := range pc.Tris {
			for k := range 3 {
				uses[edgeKey(t[k], t[(k+1)%3])]++
			}
		}
		bare := map[[2]int32]bool{}
		for _, e := range pc.Bare {
			a, b := vid[e[0]], vid[e[1]]
			bare[[2]int32{a, b}] = true
			if uses[edgeKey(e[0], e[1])] == 1 {
				bare[[2]int32{b, a}] = true
			}
		}
		for ti, t := range pc.Tris {
			if !geom[pc.TriMat[ti]] {
				continue
			}
			w := [3]int32{vid[t[0]], vid[t[1]], vid[t[2]]}
			a := cross2(f.uv[w[0]], f.uv[w[1]], f.uv[w[2]])
			if math.Abs(a) < orientEps || w[0] == w[1] || w[1] == w[2] || w[0] == w[2] {
				continue
			}
			if a < 0 {
				w[1], w[2] = w[2], w[1]
			}
			for k := range 3 {
				if bare[[2]int32{w[k], w[(k+1)%3]}] {
					f.bare[[2]int32{w[k], w[(k+1)%3]}] = true
				}
			}
			f.tris = append(f.tris, w)
			f.mat = append(f.mat, pc.TriMat[ti])
			f.relax = append(f.relax, pc.Relax[ti])
		}
		for _, e := range pc.Stitched {
			f.stitched[edgeKey(vid[e[0]], vid[e[1]])] = true
		}
	}
	// Split T-junctions: a vertex lying inside another triangle's border
	// edge.
	for {
		uses := map[[2]int32][]int{}
		for ti, t := range f.tris {
			for k := range 3 {
				e := edgeKey(t[k], t[(k+1)%3])
				uses[e] = append(uses[e], ti)
			}
		}
		split := false
		for e, ts := range uses {
			if len(ts) != 1 {
				continue
			}
			a, b := f.uv[e[0]], f.uv[e[1]]
			for w := range f.uv {
				wi := int32(w)
				if wi == e[0] || wi == e[1] || !onSegment(a, b, f.uv[w], weldDist) {
					continue
				}
				ti := ts[0]
				t := f.tris[ti]
				// Rotate so the split edge is t[0]-t[1].
				for t[0] != e[0] && t[0] != e[1] || t[1] != e[0] && t[1] != e[1] {
					t = [3]int32{t[1], t[2], t[0]}
				}
				f.tris[ti] = [3]int32{t[0], wi, t[2]}
				f.tris = append(f.tris, [3]int32{wi, t[1], t[2]})
				f.mat = append(f.mat, f.mat[ti])
				f.relax = append(f.relax, f.relax[ti])
				if f.stitched[e] {
					f.stitched[edgeKey(t[0], wi)] = true
					f.stitched[edgeKey(wi, t[1])] = true
				}
				if f.bare[[2]int32{t[0], t[1]}] {
					f.bare[[2]int32{t[0], wi}] = true
					f.bare[[2]int32{wi, t[1]}] = true
				}
				split = true
				break
			}
			if split {
				break
			}
		}
		if !split {
			break
		}
	}
	return f, nil
}

// onSegment reports whether p lies inside segment ab (not at its ends),
// within tol.
func onSegment(a, b, p [2]float64, tol float64) bool {
	d := [2]float64{b[0] - a[0], b[1] - a[1]}
	l2 := d[0]*d[0] + d[1]*d[1]
	if l2 == 0 {
		return false
	}
	s := ((p[0]-a[0])*d[0] + (p[1]-a[1])*d[1]) / l2
	if s <= 0 || s >= 1 {
		return false
	}
	return math.Abs(cross2(a, b, p))/math.Sqrt(l2) < tol
}

// hardEdges returns the pattern edges the garment must keep as lines:
// borders, material changes and stitched edges.
func (f *flatPattern) hardEdges() ([][2]int32, error) {
	uses := map[[2]int32][]int{}
	for ti, t := range f.tris {
		for k := range 3 {
			e := edgeKey(t[k], t[(k+1)%3])
			uses[e] = append(uses[e], ti)
		}
	}
	var hard [][2]int32
	for e, ts := range uses {
		switch {
		case len(ts) > 2:
			return nil, fmt.Errorf("pattern edge %v-%v is shared by %d triangles (overlapping pieces?)", f.uv[e[0]], f.uv[e[1]], len(ts))
		case len(ts) == 1, f.mat[ts[0]] != f.mat[ts[1]], f.stitched[e]:
			hard = append(hard, e)
		}
	}
	slices.SortFunc(hard, func(a, b [2]int32) int { return cmp.Or(cmp.Compare(a[0], b[0]), cmp.Compare(a[1], b[1])) })
	return hard, nil
}

// crossing is a point where a hard edge meets a surface edge.
type crossing struct {
	t      float64  // along the edge, from its lower vertex
	uvEdge [2]int32 // the UV edge it was found on
}

// debugConform, when set (by tests), reports trouble.
var debugConform func(format string, args ...any)

// conformer holds the state of one Conform.
type conformer struct {
	s     *Surface
	f     *flatPattern
	pgrid uvGrid
	// crossings by surface edge (vertex pair, lo < hi).
	crossings map[[2]int32][]crossing
	// constraints by surface triangle: pairs of point keys.
	cons map[int32][][2]pkey
	// inner holds the UV of each kindInner point.
	inner   map[pkey][2]float64
	stats   ConformStats
	stamp   []int32
	stampID int32
}

// Conform cuts the surface along the pattern's hard edges and keeps the
// parts the pattern covers.
func Conform(p *Pattern, s *Surface) (*Garment, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	f, err := flatten(p)
	if err != nil {
		return nil, err
	}
	g := &Garment{
		Name:      p.Name,
		Surface:   s,
		Materials: slices.Clone(p.Materials),
		Covered:   make([]bool, len(s.Tris)),
	}
	g.Trims = slices.Clone(p.Trims)
	g.Gathers = slices.Clone(p.Gathers)
	g.Drapes = slices.Clone(p.Drapes)
	g.Laces = slices.Clone(p.Laces)
	for _, pc := range p.Pieces {
		g.Decor = append(g.Decor, pc.Decor...)
		g.Trimmed = append(g.Trimmed, pieceTrims(&pc)...)
		g.Gathered = append(g.Gathered, pieceGathers(&pc)...)
		g.Draped = append(g.Draped, pieceDrapes(&pc)...)
	}
	seen := map[[2]int32]bool{}
	for _, t := range f.tris {
		for k := range 3 {
			e := edgeKey(t[k], t[(k+1)%3])
			if f.stitched[e] && !seen[e] {
				seen[e] = true
				g.Stitches = append(g.Stitches, Stitch{
					UV:     [2][2]float64{f.uv[e[0]], f.uv[e[1]]},
					Thread: [2]bool{!f.bare[e], !f.bare[[2]int32{e[1], e[0]}]},
				})
			}
		}
	}
	if len(f.tris) == 0 {
		return g, nil
	}
	hard, err := f.hardEdges()
	if err != nil {
		return nil, err
	}
	c := &conformer{
		s:         s,
		f:         f,
		pgrid:     newUVGrid(f.uv, f.tris),
		crossings: map[[2]int32][]crossing{},
		cons:      map[int32][][2]pkey{},
		inner:     map[pkey][2]float64{},
		stamp:     make([]int32, len(s.Tris)),
	}
	// Place the hard edges' vertices, then trace the edges.
	place := map[int32]pkey{}
	puv := map[int32][2]float64{}
	for _, e := range hard {
		for _, v := range e {
			if _, ok := place[v]; !ok {
				place[v], puv[v] = c.placeVertex(v)
			}
		}
	}
	for _, e := range hard {
		c.trace(e, place, puv)
	}
	if err := c.build(g); err != nil {
		return nil, err
	}
	g.Stats = c.stats
	return g, nil
}

// placeVertex snaps pattern vertex v onto a surface vertex or edge if one
// is near, and names the point.
func (c *conformer) placeVertex(v int32) (pkey, [2]float64) {
	s := c.s
	uv := c.f.uv[v]
	ti, _, ok := s.Locate(uv)
	if !ok {
		return pkey{kind: kindOutside, b: v}, uv
	}
	tu := s.TriUVs[ti]
	for k := range 3 {
		if dist2(uv, s.UVs[tu[k]]) < snapDist {
			return pkey{kind: kindVert, a: s.Tris[ti][k]}, s.UVs[tu[k]]
		}
	}
	for k := range 3 {
		a, b := s.UVs[tu[k]], s.UVs[tu[(k+1)%3]]
		d := [2]float64{b[0] - a[0], b[1] - a[1]}
		l2 := d[0]*d[0] + d[1]*d[1]
		t := ((uv[0]-a[0])*d[0] + (uv[1]-a[1])*d[1]) / l2
		if t <= 0 || t >= 1 {
			continue
		}
		q := lerp2(a, b, t)
		if dist2(uv, q) < snapDist {
			return c.edgePoint(tu[k], tu[(k+1)%3], t), q
		}
	}
	key := pkey{kind: kindInner, a: int32(ti), b: v}
	c.inner[key] = uv
	return key, uv
}

// edgePoint names the point at t along the UV edge from ua to ub,
// merging it with a crossing already found on the same body edge.
func (c *conformer) edgePoint(ua, ub int32, t float64) pkey {
	s := c.s
	va, vb := s.UVVert[ua], s.UVVert[ub]
	if va > vb {
		va, vb, t = vb, va, 1-t
		ua, ub = ub, ua
	}
	if t*dist2(s.UVs[ua], s.UVs[ub]) < snapDist {
		return pkey{kind: kindVert, a: va}
	}
	if (1-t)*dist2(s.UVs[ua], s.UVs[ub]) < snapDist {
		return pkey{kind: kindVert, a: vb}
	}
	ek := [2]int32{va, vb}
	ue := edgeKey(ua, ub)
	l := dist2(s.UVs[ua], s.UVs[ub])
	for i, x := range c.crossings[ek] {
		if x.uvEdge == ue && math.Abs(x.t-t)*l < weldDist ||
			x.uvEdge != ue && math.Abs(x.t-t)*l < seamMerge {
			return pkey{kind: kindEdge, a: va, b: vb, c: int32(i)}
		}
	}
	c.crossings[ek] = append(c.crossings[ek], crossing{t: t, uvEdge: ue})
	return pkey{kind: kindEdge, a: va, b: vb, c: int32(len(c.crossings[ek]) - 1)}
}

// trace finds where hard edge e crosses the surface's edges, and records
// each piece of it inside a surface triangle as a constraint there.
func (c *conformer) trace(e [2]int32, place map[int32]pkey, puv map[int32][2]float64) {
	s := c.s
	A, B := puv[e[0]], puv[e[1]]
	type pt struct {
		s   float64
		key pkey
		uv  [2]float64
	}
	pts := []pt{{0, place[e[0]], A}, {1, place[e[1]], B}}
	c.stampID++
	seen := map[[2]int32]bool{}
	d := [2]float64{B[0] - A[0], B[1] - A[1]}
	lo := [2]float64{min(A[0], B[0]), min(A[1], B[1])}
	hi := [2]float64{max(A[0], B[0]), max(A[1], B[1])}
	s.grid.query(lo, hi, func(ti int32) {
		if c.stamp[ti] == c.stampID {
			return
		}
		c.stamp[ti] = c.stampID
		tu := s.TriUVs[ti]
		for k := range 3 {
			ua, ub := tu[k], tu[(k+1)%3]
			if seen[edgeKey(ua, ub)] {
				continue
			}
			seen[edgeKey(ua, ub)] = true
			C, D := s.UVs[ua], s.UVs[ub]
			q := [2]float64{D[0] - C[0], D[1] - C[1]}
			den := d[0]*q[1] - d[1]*q[0]
			if math.Abs(den) < 1e-18 {
				continue // parallel
			}
			w := [2]float64{C[0] - A[0], C[1] - A[1]}
			sp := (w[0]*q[1] - w[1]*q[0]) / den
			tp := (w[0]*d[1] - w[1]*d[0]) / den
			// Accept crossings just past the edge's ends: they snap to the
			// vertex, so a hard edge passing through a vertex is found by
			// one of the vertex's edges even if rounding puts it outside
			// all of them.
			tol := snapDist / math.Hypot(q[0], q[1])
			if sp <= 1e-9 || sp >= 1-1e-9 || tp < -tol || tp > 1+tol {
				continue
			}
			tp = min(max(tp, 0), 1)
			key := c.edgePoint(ua, ub, tp)
			pts = append(pts, pt{sp, key, lerp2(C, D, tp)})
		}
	})
	slices.SortFunc(pts, func(a, b pt) int { return cmp.Compare(a.s, b.s) })
	pts = slices.CompactFunc(pts, func(a, b pt) bool { return a.key == b.key })
	for i := 0; i+1 < len(pts); i++ {
		p, q := pts[i], pts[i+1]
		if p.key.kind == kindOutside || q.key.kind == kindOutside {
			continue
		}
		if alongEdge(p.key, q.key) {
			continue // along a surface edge, which is kept anyway
		}
		mid := lerp2(p.uv, q.uv, 0.5)
		ti, bary, ok := s.Locate(mid)
		if !ok {
			continue // between islands
		}
		if min(bary[0], bary[1], bary[2]) < 1e-7 {
			continue // along a surface edge
		}
		// Snapping can move a point just across an edge from the triangle
		// the piece's middle is in; then use a triangle holding both ends.
		both := func(ti int32) bool { return c.holds(ti, p.key) && c.holds(ti, q.key) }
		if !both(int32(ti)) {
			ti = -1
			for _, cand := range c.keyTris(p.key) {
				if both(cand) {
					ti = int(cand)
					break
				}
			}
			if ti < 0 {
				c.stats.Dropped++
				if ts := c.keyTris(p.key); len(ts) > 0 {
					c.stats.DropTris = append(c.stats.DropTris, ts[0])
				}
				if debugConform != nil {
					debugConform("hard edge piece %v-%v fits no triangle", p.key, q.key)
				}
				continue
			}
		}
		c.cons[int32(ti)] = append(c.cons[int32(ti)], [2]pkey{p.key, q.key})
	}
}

// alongEdge reports whether two points lie on one surface edge.
func alongEdge(p, q pkey) bool {
	switch {
	case p.kind == kindEdge && q.kind == kindEdge:
		return p.a == q.a && p.b == q.b
	case p.kind == kindEdge && q.kind == kindVert:
		return q.a == p.a || q.a == p.b
	case p.kind == kindVert && q.kind == kindEdge:
		return p.a == q.a || p.a == q.b
	}
	return false
}

// keyTris returns the surface triangles a point lies in or on.
func (c *conformer) keyTris(k pkey) []int32 {
	switch k.kind {
	case kindVert:
		return c.s.vertTris[k.a]
	case kindEdge:
		var out []int32
		for _, ti := range c.s.vertTris[k.a] {
			if slices.Contains(c.s.Tris[ti][:], k.b) {
				out = append(out, ti)
			}
		}
		return out
	case kindInner:
		return []int32{k.a}
	}
	return nil
}

// holds reports whether point k lies in or on surface triangle ti.
func (c *conformer) holds(ti int32, k pkey) bool {
	t := c.s.Tris[ti][:]
	switch k.kind {
	case kindVert:
		return slices.Contains(t, k.a)
	case kindEdge:
		return slices.Contains(t, k.a) && slices.Contains(t, k.b)
	case kindInner:
		return k.a == ti
	}
	return false
}

// build triangulates every surface triangle under the pattern.
func (c *conformer) build(g *Garment) error {
	s := c.s
	vid := map[pkey]int32{}
	uvid := map[[3]int64]int32{}
	vertex := func(k pkey, ti int32, uv [2]float64) (int32, int32) {
		id, ok := vid[k]
		if !ok {
			id = int32(len(g.Embed))
			vid[k] = id
			var e Embedding
			switch k.kind {
			case kindVert:
				e = Embedding{Verts: [3]int32{k.a, k.a, k.a}, W: [3]float64{1, 0, 0}}
			case kindEdge:
				t := c.crossings[[2]int32{k.a, k.b}][k.c].t
				e = Embedding{Verts: [3]int32{k.a, k.b, k.a}, W: [3]float64{1 - t, t, 0}}
			case kindInner:
				tri := s.Tris[k.a]
				b, _ := barycentric(s.UVs[s.TriUVs[k.a][0]], s.UVs[s.TriUVs[k.a][1]], s.UVs[s.TriUVs[k.a][2]], uv)
				e = Embedding{Verts: tri, W: b}
			}
			g.Embed = append(g.Embed, e)
		}
		uk := [3]int64{int64(id), int64(math.Round(uv[0] / weldDist)), int64(math.Round(uv[1] / weldDist))}
		u, ok := uvid[uk]
		if !ok {
			u = int32(len(g.UVs))
			uvid[uk] = u
			g.UVs = append(g.UVs, uv)
		}
		return id, u
	}
	opaque := make([]bool, len(g.Materials))
	for i, mat := range g.Materials {
		m, _ := mat.Spec()
		opaque[i] = m.Opaque
	}
	emit := func(ti int32, keys [3]pkey, uvs [3][2]float64) bool {
		cen := [2]float64{(uvs[0][0] + uvs[1][0] + uvs[2][0]) / 3, (uvs[0][1] + uvs[1][1] + uvs[2][1]) / 3}
		pt, _, ok := c.pgrid.locate(c.f.uv, c.f.tris, cen)
		if !ok {
			return false
		}
		var tri, tuv [3]int32
		for k := range 3 {
			tri[k], tuv[k] = vertex(keys[k], ti, uvs[k])
		}
		g.Tris = append(g.Tris, tri)
		g.TriUVs = append(g.TriUVs, tuv)
		g.TriMat = append(g.TriMat, c.f.mat[pt])
		g.TriRelax = append(g.TriRelax, c.f.relax[pt])
		g.TriSurf = append(g.TriSurf, ti)
		// Relaxed faces may lift off the skin, which then shows
		// beneath them.
		return opaque[c.f.mat[pt]] && !c.f.relax[pt]
	}
	for ti := range s.Tris {
		ti32 := int32(ti)
		tv, tu := s.Tris[ti], s.TriUVs[ti]
		// The triangle's points: corners, crossings on its edges, and the
		// pattern vertices inside it.
		var keys []pkey
		var uvs [][2]float64
		index := map[pkey]int{}
		add := func(k pkey, uv [2]float64) int {
			if i, ok := index[k]; ok {
				return i
			}
			index[k] = len(keys)
			keys = append(keys, k)
			uvs = append(uvs, uv)
			return len(keys) - 1
		}
		var bound [][2]int
		for k := range 3 {
			add(pkey{kind: kindVert, a: tv[k]}, s.UVs[tu[k]])
		}
		cut := false
		for k := range 3 {
			va, vb := tv[k], tv[(k+1)%3]
			ua, ub := s.UVs[tu[k]], s.UVs[tu[(k+1)%3]]
			lo, hi := min(va, vb), max(va, vb)
			xs := c.crossings[[2]int32{lo, hi}]
			order := make([]int, len(xs))
			for i := range order {
				order[i] = i
			}
			// Walk from va to vb.
			tOf := func(i int) float64 {
				if va == lo {
					return xs[i].t
				}
				return 1 - xs[i].t
			}
			slices.SortFunc(order, func(a, b int) int { return cmp.Compare(tOf(a), tOf(b)) })
			prev := k
			for _, i := range order {
				cut = true
				j := add(pkey{kind: kindEdge, a: lo, b: hi, c: int32(i)}, lerp2(ua, ub, tOf(i)))
				bound = append(bound, [2]int{prev, j})
				prev = j
			}
			bound = append(bound, [2]int{prev, (k + 1) % 3})
		}
		var inner [][2]int
		for _, cn := range c.cons[ti32] {
			var ends [2]int
			ok := true
			for e, k := range cn {
				i, found := index[k]
				if !found && k.kind == kindInner && k.a == ti32 {
					i, found = add(k, c.inner[k]), true
				}
				if !found {
					ok = false
					break
				}
				ends[e] = i
			}
			if !ok || ends[0] == ends[1] {
				if debugConform != nil {
					debugConform("constraint %v in tri %d: ok=%v ends=%v", cn, ti, ok, ends)
				}
				c.stats.Dropped++
				c.stats.DropTris = append(c.stats.DropTris, ti32)
				continue
			}
			cut = true
			inner = append(inner, ends)
		}
		if !cut {
			if emit(ti32, [3]pkey{keys[0], keys[1], keys[2]}, [3][2]float64{uvs[0], uvs[1], uvs[2]}) {
				g.Covered[ti] = true
			}
			continue
		}
		c.stats.CutTris++
		tris, bad := triangulate(uvs, bound, inner)
		if bad > 0 && debugConform != nil {
			debugConform("tri %d: %d constraints rejected; pts %v keys %v inner %v", ti, bad, uvs, keys, inner)
		}
		c.stats.Dropped += bad
		if bad > 0 {
			c.stats.DropTris = append(c.stats.DropTris, ti32)
		}
		// triangulate winds counter-clockwise in UV. At a UV fold the
		// surface triangle winds the other way, and the garment must
		// match it to face out of the body.
		area := cross2(uvs[0], uvs[1], uvs[2])
		var covered float64
		for _, t := range tris {
			if area < 0 {
				t[1], t[2] = t[2], t[1]
			}
			if emit(ti32, [3]pkey{keys[t[0]], keys[t[1]], keys[t[2]]}, [3][2]float64{uvs[t[0]], uvs[t[1]], uvs[t[2]]}) {
				covered += math.Abs(cross2(uvs[t[0]], uvs[t[1]], uvs[t[2]]))
			}
		}
		g.Covered[ti] = covered > 0 && covered >= math.Abs(area)*(1-1e-9)
	}
	// Bone weights, blended through the embedding.
	acc := map[int32]float64{}
	g.Influences = make([][]mh.Influence, len(g.Embed))
	for i, e := range g.Embed {
		clear(acc)
		for k, v := range e.Verts {
			if e.W[k] == 0 {
				continue
			}
			for _, in := range s.Influences[v] {
				acc[in.Bone] += e.W[k] * in.Weight
			}
		}
		ins := make([]mh.Influence, 0, len(acc))
		for b, w := range acc {
			ins = append(ins, mh.Influence{Bone: b, Weight: w})
		}
		g.Influences[i] = normalized(ins)
	}
	return nil
}

// triangulate triangulates the points of one surface triangle so that the
// border pieces and the inner constraints are all edges. It accepts the
// constraints, then the shortest other edges that cross nothing (a greedy
// triangulation), and reads off the faces. The point sets are small, so
// the brute force is cheap. bad counts constraints it could not insert.
func triangulate(pts [][2]float64, bound, inner [][2]int) (tris [][3]int, bad int) {
	n := len(pts)
	adj := make([][]bool, n)
	for i := range adj {
		adj[i] = make([]bool, n)
	}
	var edges [][2]int
	ok := func(a, b int) bool {
		if a == b || adj[a][b] {
			return false
		}
		for k := range pts {
			if k != a && k != b && onSegmentStrict(pts[a], pts[b], pts[k]) {
				return false
			}
		}
		for _, e := range edges {
			if properCross(pts[a], pts[b], pts[e[0]], pts[e[1]], a, b, e[0], e[1]) {
				return false
			}
		}
		return true
	}
	accept := func(a, b int) {
		adj[a][b], adj[b][a] = true, true
		edges = append(edges, [2]int{a, b})
	}
	for _, e := range bound {
		if e[0] != e[1] && !adj[e[0]][e[1]] {
			accept(e[0], e[1])
		}
	}
	for _, e := range inner {
		if adj[e[0]][e[1]] {
			continue
		}
		if ok(e[0], e[1]) {
			accept(e[0], e[1])
		} else {
			bad++
		}
	}
	type cand struct {
		a, b int
		l    float64
	}
	var cs []cand
	for a := range n {
		for b := a + 1; b < n; b++ {
			if !adj[a][b] {
				cs = append(cs, cand{a, b, dist2(pts[a], pts[b])})
			}
		}
	}
	slices.SortFunc(cs, func(x, y cand) int { return cmp.Compare(x.l, y.l) })
	for _, cd := range cs {
		if ok(cd.a, cd.b) {
			accept(cd.a, cd.b)
		}
	}
	for i := range n {
		for j := i + 1; j < n; j++ {
			if !adj[i][j] {
				continue
			}
			for k := j + 1; k < n; k++ {
				if !adj[i][k] || !adj[j][k] {
					continue
				}
				a, b, c := i, j, k
				o := cross2(pts[a], pts[b], pts[c])
				if math.Abs(o) < orientEps {
					continue
				}
				if o < 0 {
					b, c = c, b
				}
				empty := true
				for m := range pts {
					if m == a || m == b || m == c {
						continue
					}
					if cross2(pts[a], pts[b], pts[m]) >= -orientEps &&
						cross2(pts[b], pts[c], pts[m]) >= -orientEps &&
						cross2(pts[c], pts[a], pts[m]) >= -orientEps {
						empty = false
						break
					}
				}
				if empty {
					tris = append(tris, [3]int{a, b, c})
				}
			}
		}
	}
	return tris, bad
}

// onSegmentStrict reports whether p lies on the open segment ab.
func onSegmentStrict(a, b, p [2]float64) bool {
	if math.Abs(cross2(a, b, p)) > orientEps {
		return false
	}
	d := [2]float64{b[0] - a[0], b[1] - a[1]}
	s := (p[0]-a[0])*d[0] + (p[1]-a[1])*d[1]
	return s > 0 && s < d[0]*d[0]+d[1]*d[1]
}

// properCross reports whether segments ab and cd cross at a point inside
// both. Segments sharing an end do not cross.
func properCross(a, b, c, d [2]float64, ia, ib, ic, id int) bool {
	if ia == ic || ia == id || ib == ic || ib == id {
		return false
	}
	o1, o2 := cross2(a, b, c), cross2(a, b, d)
	o3, o4 := cross2(c, d, a), cross2(c, d, b)
	return (o1 > orientEps && o2 < -orientEps || o1 < -orientEps && o2 > orientEps) &&
		(o3 > orientEps && o4 < -orientEps || o3 < -orientEps && o4 > orientEps)
}
