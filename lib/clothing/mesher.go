package clothing

import (
	"errors"
	"fmt"
	"math"
	"slices"
)

// DefaultEdge is the default triangle edge length of a meshed piece, in
// UV units (about 1.3 cm on an adult body).
const DefaultEdge = 0.008

// Outline is an editable piece: a simple polygon in UV space, its stitched
// edges, and the triangle size to mesh it with.
type Outline struct {
	Poly [][2]float64
	// Stitched marks polygon edges: edge i runs from Poly[i] to
	// Poly[i+1].
	Stitched []bool
	// Bare marks stitched edges whose thread does not show on this
	// piece's side. It may be nil: thread on every stitched edge.
	Bare []bool
	// Trim gives each edge's trim: 0 for none, k for the pattern's trim
	// k-1. It may be nil: no trim.
	Trim []uint16
	// Gather gives each edge's gather likewise: 0 for none, k for the
	// pattern's gather k-1. It may be nil.
	Gather []uint16
	// Drape gives the drape hanging from each edge likewise. It may be
	// nil.
	Drape []uint16
	// Lines are polylines inside the piece that the mesh follows: detail,
	// or stitching across the piece. An end may be an outline point, a
	// point of another line, or inside the piece; every other point is
	// strictly inside.
	Lines []Line
	Edge  float64
}

// Line is an interior polyline of an outline. Segment i runs from Pts[i]
// to Pts[i+1].
type Line struct {
	Pts      [][2]float64
	Stitched []bool
	// Bare marks, for each segment, the sides with no thread when it is
	// stitched: Bare[i][0] on its left, Bare[i][1] on its right. It may be
	// nil.
	Bare [][2]bool
	// Drape gives the drape hanging from each segment: 0 for none, k for
	// the pattern's drape k-1. It may be nil.
	Drape []uint16
	// Cut marks segments the cloth is cut along (Piece.Cut): slits, in a
	// drape's panel. It may be nil.
	Cut []bool
	// Trim gives each cut segment's trim, on both its sides: 0 for none,
	// k for the pattern's trim k-1. It may be nil.
	Trim []uint16
}

// DrapeAt returns segment i's drape: 0 for none, k for the pattern's
// drape k-1.
func (l Line) DrapeAt(i int) uint16 {
	if i < len(l.Drape) {
		return l.Drape[i]
	}
	return 0
}

// CutAt reports whether segment i is cut.
func (l Line) CutAt(i int) bool {
	return i < len(l.Cut) && l.Cut[i]
}

// TrimAt returns segment i's trim: 0 for none, k for the pattern's trim
// k-1.
func (l Line) TrimAt(i int) uint16 {
	if i < len(l.Trim) {
		return l.Trim[i]
	}
	return 0
}

// BareAt reports whether segment i is stitched with no thread on a side
// (0 left, 1 right).
func (l Line) BareAt(i, side int) bool {
	return i < len(l.Bare) && l.Bare[i][side] && l.Stitched[i]
}

// Clone returns a deep copy, with Bare, Drape, Cut and Trim made full
// length.
func (l Line) Clone() Line {
	n := len(l.Stitched)
	c := Line{Pts: slices.Clone(l.Pts), Stitched: slices.Clone(l.Stitched), Bare: make([][2]bool, n), Drape: make([]uint16, n), Cut: make([]bool, n), Trim: make([]uint16, n)}
	copy(c.Bare, l.Bare)
	copy(c.Drape, l.Drape)
	copy(c.Cut, l.Cut)
	copy(c.Trim, l.Trim)
	return c
}

// Reversed returns the line traced from its other end.
func (l Line) Reversed() Line {
	n := len(l.Stitched)
	r := Line{Pts: slices.Clone(l.Pts), Stitched: make([]bool, n), Bare: make([][2]bool, n), Drape: make([]uint16, n), Cut: make([]bool, n), Trim: make([]uint16, n)}
	slices.Reverse(r.Pts)
	for i := range n {
		k := n - 1 - i
		r.Stitched[i], r.Bare[i], r.Drape[i], r.Cut[i], r.Trim[i] = l.Stitched[k], [2]bool{l.BareAt(k, 1), l.BareAt(k, 0)}, l.DrapeAt(k), l.CutAt(k), l.TrimAt(k)
	}
	return r
}

// BareAt reports whether edge i is stitched with no thread on this side.
func (o Outline) BareAt(i int) bool {
	return i < len(o.Bare) && o.Bare[i] && o.Stitched[i]
}

// TrimAt returns edge i's trim: 0 for none, k for the pattern's trim k-1.
func (o Outline) TrimAt(i int) uint16 {
	if i < len(o.Trim) {
		return o.Trim[i]
	}
	return 0
}

// GatherAt returns edge i's gather: 0 for none, k for the pattern's
// gather k-1.
func (o Outline) GatherAt(i int) uint16 {
	if i < len(o.Gather) {
		return o.Gather[i]
	}
	return 0
}

// DrapeAt returns edge i's drape: 0 for none, k for the pattern's drape
// k-1.
func (o Outline) DrapeAt(i int) uint16 {
	if i < len(o.Drape) {
		return o.Drape[i]
	}
	return 0
}

// Clone returns a deep copy, with Bare, Trim, Gather and Drape made full
// length.
func (o Outline) Clone() Outline {
	n := len(o.Poly)
	c := Outline{Poly: slices.Clone(o.Poly), Stitched: slices.Clone(o.Stitched), Bare: make([]bool, n), Trim: make([]uint16, n), Gather: make([]uint16, n), Drape: make([]uint16, n), Edge: o.Edge}
	copy(c.Bare, o.Bare)
	copy(c.Trim, o.Trim)
	copy(c.Gather, o.Gather)
	copy(c.Drape, o.Drape)
	for _, l := range o.Lines {
		c.Lines = append(c.Lines, l.Clone())
	}
	return c
}

// PolygonArea returns the signed area of a polygon: positive when
// counter-clockwise.
func PolygonArea(poly [][2]float64) float64 {
	var a float64
	for i, p := range poly {
		q := poly[(i+1)%len(poly)]
		a += p[0]*q[1] - q[0]*p[1]
	}
	return a / 2
}

// Reversed returns the outline traced the other way round.
func (o Outline) Reversed() Outline {
	n := len(o.Poly)
	r := Outline{Poly: make([][2]float64, n), Stitched: make([]bool, n), Bare: make([]bool, n), Trim: make([]uint16, n), Gather: make([]uint16, n), Drape: make([]uint16, n), Edge: o.Edge}
	for _, l := range o.Lines {
		r.Lines = append(r.Lines, l.Clone())
	}
	for i := range n {
		r.Poly[i] = o.Poly[n-1-i]
	}
	// Edge i of r runs from r.Poly[i] = Poly[n-1-i] to Poly[n-2-i]: the
	// original edge n-2-i, backwards.
	for i := range n {
		k := ((n-2-i)%n + n) % n
		r.Stitched[i], r.Bare[i], r.Trim[i], r.Gather[i], r.Drape[i] = o.Stitched[k], o.BareAt(k), o.TrimAt(k), o.GatherAt(k), o.DrapeAt(k)
	}
	if o.Trim == nil {
		r.Trim = nil
	}
	if o.Gather == nil {
		r.Gather = nil
	}
	if o.Drape == nil {
		r.Drape = nil
	}
	return r
}

// Check reports why the outline cannot be meshed: too few points,
// repeated points, zero area, or edges that cross.
func (o Outline) Check() error {
	n := len(o.Poly)
	if n < 3 {
		return errors.New("an outline needs at least 3 points")
	}
	if len(o.Stitched) != n {
		return fmt.Errorf("%d stitch flags for %d edges", len(o.Stitched), n)
	}
	if o.Bare != nil && len(o.Bare) != n {
		return fmt.Errorf("%d bare flags for %d edges", len(o.Bare), n)
	}
	if o.Trim != nil && len(o.Trim) != n {
		return fmt.Errorf("%d trims for %d edges", len(o.Trim), n)
	}
	if o.Gather != nil && len(o.Gather) != n {
		return fmt.Errorf("%d gathers for %d edges", len(o.Gather), n)
	}
	if o.Drape != nil && len(o.Drape) != n {
		return fmt.Errorf("%d drapes for %d edges", len(o.Drape), n)
	}
	for i, p := range o.Poly {
		if !finite(p[0]) || !finite(p[1]) {
			return errors.New("non-finite point")
		}
		if dist2(p, o.Poly[(i+1)%n]) < weldDist {
			return fmt.Errorf("points %d and %d coincide", i, (i+1)%n)
		}
	}
	if math.Abs(PolygonArea(o.Poly)) < 1e-12 {
		return errors.New("the outline has no area")
	}
	for i := range n {
		a, b := o.Poly[i], o.Poly[(i+1)%n]
		for j := i + 1; j < n; j++ {
			if j == i || (j+1)%n == i || (i+1)%n == j {
				continue // neighbours share a point
			}
			c, d := o.Poly[j], o.Poly[(j+1)%n]
			if segmentsTouch(a, b, c, d) {
				return fmt.Errorf("edges %d and %d cross", i, j)
			}
		}
	}
	return o.checkLines()
}

// checkLines reports why the lines cannot be meshed.
func (o Outline) checkLines() error {
	n := len(o.Poly)
	isVertex := func(p [2]float64) bool {
		return slices.ContainsFunc(o.Poly, func(q [2]float64) bool { return dist2(p, q) < weldDist })
	}
	// shared reports whether two segments meet only at a point they share.
	shared := func(a, b, c, d [2]float64) bool {
		for _, p := range [][2]float64{a, b} {
			for _, q := range [][2]float64{c, d} {
				if dist2(p, q) < weldDist {
					// They share p: they touch elsewhere only if one runs
					// back along the other.
					u, v := a, b
					if p == b {
						u, v = b, a
					}
					x, y := c, d
					if q == d {
						x, y = d, c
					}
					return !(math.Abs(cross2(u, v, y)) < orientEps && (v[0]-u[0])*(y[0]-x[0])+(v[1]-u[1])*(y[1]-x[1]) > 0)
				}
			}
		}
		return false
	}
	for li, l := range o.Lines {
		if len(l.Pts) < 2 {
			return fmt.Errorf("line %d needs at least 2 points", li)
		}
		if len(l.Stitched) != len(l.Pts)-1 {
			return fmt.Errorf("line %d: %d stitch flags for %d segments", li, len(l.Stitched), len(l.Pts)-1)
		}
		if l.Bare != nil && len(l.Bare) != len(l.Stitched) {
			return fmt.Errorf("line %d: %d bare flags for %d segments", li, len(l.Bare), len(l.Stitched))
		}
		if l.Drape != nil && len(l.Drape) != len(l.Stitched) {
			return fmt.Errorf("line %d: %d drapes for %d segments", li, len(l.Drape), len(l.Stitched))
		}
		for i, p := range l.Pts {
			if !finite(p[0]) || !finite(p[1]) {
				return fmt.Errorf("line %d: non-finite point", li)
			}
			if i > 0 && dist2(p, l.Pts[i-1]) < weldDist {
				return fmt.Errorf("line %d: points %d and %d coincide", li, i-1, i)
			}
			end := i == 0 || i == len(l.Pts)-1
			if end && isVertex(p) {
				continue
			}
			if !insidePolygon(o.Poly, p) || boundaryDist(o.Poly, p) < weldDist {
				if end {
					return fmt.Errorf("line %d: an end must be an outline point or inside the piece", li)
				}
				return fmt.Errorf("line %d: point %d is not inside the piece", li, i)
			}
		}
		for i := range len(l.Pts) - 1 {
			a, b := l.Pts[i], l.Pts[i+1]
			for j := range n {
				c, d := o.Poly[j], o.Poly[(j+1)%n]
				if segmentsTouch(a, b, c, d) && !shared(a, b, c, d) {
					return fmt.Errorf("line %d leaves the piece", li)
				}
			}
			// Against later segments of this line and every segment of
			// later lines.
			for lj := li; lj < len(o.Lines); lj++ {
				m := o.Lines[lj]
				j0 := 0
				if lj == li {
					j0 = i + 1
				}
				for j := j0; j < len(m.Pts)-1; j++ {
					c, d := m.Pts[j], m.Pts[j+1]
					if segmentsTouch(a, b, c, d) && !shared(a, b, c, d) {
						return fmt.Errorf("lines %d and %d cross", li, lj)
					}
				}
			}
		}
	}
	// A point shared by lines must be a point of each.
	for li, l := range o.Lines {
		for _, p := range l.Pts {
			for lj, m := range o.Lines {
				if lj == li {
					continue
				}
				for j := range len(m.Pts) - 1 {
					c, d := m.Pts[j], m.Pts[j+1]
					if segDist(c, d, p) < weldDist && dist2(c, p) >= weldDist && dist2(d, p) >= weldDist {
						return fmt.Errorf("line %d ends on line %d between its points", li, lj)
					}
				}
			}
		}
	}
	return nil
}

// segmentsTouch reports whether segments ab and cd share any point.
func segmentsTouch(a, b, c, d [2]float64) bool {
	o1, o2 := cross2(a, b, c), cross2(a, b, d)
	o3, o4 := cross2(c, d, a), cross2(c, d, b)
	if (o1 > 0 && o2 < 0 || o1 < 0 && o2 > 0) && (o3 > 0 && o4 < 0 || o3 < 0 && o4 > 0) {
		return true
	}
	on := func(p, q, r [2]float64, o float64) bool {
		return math.Abs(o) < orientEps && min(p[0], q[0]) <= r[0] && r[0] <= max(p[0], q[0]) && min(p[1], q[1]) <= r[1] && r[1] <= max(p[1], q[1])
	}
	return on(a, b, c, o1) || on(a, b, d, o2) || on(c, d, a, o3) || on(c, d, b, o4)
}

// Mesh triangulates the outline into a piece: its edges split to at most
// Edge long, points on a triangular grid inside, and a constrained
// Delaunay triangulation of them all. Triangle attributes (material,
// relax) come from old where it covers a triangle's centre, and are mat
// and not relaxed elsewhere; old may be nil. Each region (Regions) then
// takes the material covering most of it.
func (o Outline) Mesh(old *Piece, mat uint16) (*Piece, error) {
	if err := o.Check(); err != nil {
		return nil, err
	}
	if PolygonArea(o.Poly) < 0 {
		o = o.Reversed()
	}
	h := o.Edge
	if h <= 0 {
		h = DefaultEdge
	}
	m := &mesher{}
	// The boundary, each edge split evenly.
	for i, p := range o.Poly {
		q := o.Poly[(i+1)%len(o.Poly)]
		k := max(1, int(math.Ceil(dist2(p, q)/h)))
		for j := range k {
			m.pts = append(m.pts, lerp2(p, q, float64(j)/float64(k)))
			m.edgeOf = append(m.edgeOf, i)
		}
	}
	nb := len(m.pts)
	m.fixed = map[[2]int32]bool{}
	for i := range nb {
		m.fixed[edgeKey(int32(i), int32((i+1)%nb))] = true
	}
	if err := m.earClip(nb); err != nil {
		return nil, err
	}
	// The lines: their points, each segment split evenly, then their
	// segments made mesh edges and fixed.
	type lineEdge struct {
		e        [2]int32
		stitched bool
		bare     [2]bool
		drape    uint16
		cut      bool
		trim     uint16
	}
	var lineEdges []lineEdge
	if len(o.Lines) > 0 {
		at := func(p [2]float64) (int32, error) {
			for i := range m.pts {
				if dist2(m.pts[i], p) < weldDist {
					return int32(i), nil
				}
			}
			n := len(m.pts)
			if err := m.insert(p); err != nil {
				return 0, err
			}
			if len(m.pts) == n {
				return 0, fmt.Errorf("line point (%.4f, %.4f) is not inside the piece", p[0], p[1])
			}
			return int32(n), nil
		}
		for _, l := range o.Lines {
			for i := range len(l.Pts) - 1 {
				p, q := l.Pts[i], l.Pts[i+1]
				k := max(1, int(math.Ceil(dist2(p, q)/h)))
				prev, err := at(p)
				if err != nil {
					return nil, err
				}
				for j := 1; j <= k; j++ {
					v, err := at(lerp2(p, q, float64(j)/float64(k)))
					if err != nil {
						return nil, err
					}
					lineEdges = append(lineEdges, lineEdge{[2]int32{prev, v}, l.Stitched[i], [2]bool{l.BareAt(i, 0), l.BareAt(i, 1)}, l.DrapeAt(i), l.CutAt(i), l.TrimAt(i)})
					prev = v
				}
			}
		}
		m.delaunay()
		for _, le := range lineEdges {
			if err := m.recover(le.e[0], le.e[1]); err != nil {
				return nil, err
			}
			m.fixed[edgeKey(le.e[0], le.e[1])] = true
		}
	}
	lineDist := func(p [2]float64) float64 {
		d := math.Inf(1)
		for _, l := range o.Lines {
			for i := range len(l.Pts) - 1 {
				d = min(d, segDist(l.Pts[i], l.Pts[i+1], p))
			}
		}
		return d
	}
	// Interior points on a triangular grid, clear of the boundary.
	lo, hi := o.Poly[0], o.Poly[0]
	for _, p := range o.Poly {
		lo = [2]float64{min(lo[0], p[0]), min(lo[1], p[1])}
		hi = [2]float64{max(hi[0], p[0]), max(hi[1], p[1])}
	}
	dy := h * math.Sqrt(3) / 2
	for row, y := 0, lo[1]+dy/2; y < hi[1]; row, y = row+1, y+dy {
		x0 := lo[0] + h/2
		if row%2 == 1 {
			x0 += h / 2
		}
		for x := x0; x < hi[0]; x += h {
			p := [2]float64{x, y}
			if !insidePolygon(o.Poly, p) || boundaryDist(o.Poly, p) < 0.6*h || lineDist(p) < 0.6*h {
				continue
			}
			if err := m.insert(p); err != nil {
				return nil, err
			}
		}
	}
	m.delaunay()

	pc := &Piece{UV: m.pts}
	var og uvGrid
	if old != nil && len(old.Tris) > 0 {
		og = newUVGrid(old.UV, old.Tris)
	}
	for _, t := range m.tris {
		if t[0] < 0 {
			continue
		}
		pc.Tris = append(pc.Tris, t)
		tm, rl := mat, false
		if old != nil && len(old.Tris) > 0 {
			c := [2]float64{(m.pts[t[0]][0] + m.pts[t[1]][0] + m.pts[t[2]][0]) / 3, (m.pts[t[0]][1] + m.pts[t[1]][1] + m.pts[t[2]][1]) / 3}
			if ot, _, ok := og.locate(old.UV, old.Tris, c); ok {
				tm, rl = old.TriMat[ot], old.Relax[ot]
			}
		}
		pc.TriMat = append(pc.TriMat, tm)
		pc.Relax = append(pc.Relax, rl)
	}
	for i := range nb {
		if e := [2]int32{int32(i), int32((i + 1) % nb)}; o.Stitched[m.edgeOf[i]] {
			pc.Stitched = append(pc.Stitched, e)
			if o.BareAt(m.edgeOf[i]) {
				pc.Bare = append(pc.Bare, e)
			}
		}
		if t := o.TrimAt(m.edgeOf[i]); t > 0 {
			pc.Trimmed = append(pc.Trimmed, TrimmedEdge{Edge: [2]int32{int32(i), int32((i + 1) % nb)}, Trim: t - 1})
		}
		if g := o.GatherAt(m.edgeOf[i]); g > 0 {
			pc.Gathered = append(pc.Gathered, GatheredEdge{Edge: [2]int32{int32(i), int32((i + 1) % nb)}, Gather: g - 1})
		}
		if d := o.DrapeAt(m.edgeOf[i]); d > 0 {
			pc.Draped = append(pc.Draped, DrapedEdge{Edge: [2]int32{int32(i), int32((i + 1) % nb)}, Drape: d - 1})
		}
	}
	for _, le := range lineEdges {
		pc.Lines = append(pc.Lines, le.e)
		if le.drape > 0 {
			pc.Draped = append(pc.Draped, DrapedEdge{Edge: le.e, Drape: le.drape - 1})
		}
		if le.cut {
			pc.Cut = append(pc.Cut, le.e)
			if le.trim > 0 {
				// Both sides of the slit.
				pc.Trimmed = append(pc.Trimmed, TrimmedEdge{Edge: le.e, Trim: le.trim - 1}, TrimmedEdge{Edge: [2]int32{le.e[1], le.e[0]}, Trim: le.trim - 1})
			}
		}
		if le.stitched {
			pc.Stitched = append(pc.Stitched, le.e)
			if le.bare[0] {
				pc.Bare = append(pc.Bare, le.e)
			}
			if le.bare[1] {
				pc.Bare = append(pc.Bare, [2]int32{le.e[1], le.e[0]})
			}
		}
	}
	if old != nil {
		pc.Name, pc.Decor = old.Name, slices.Clone(old.Decor)
	}
	// A region whose lines moved may have taken in triangles of others.
	pc.EvenMaterials()
	return pc, nil
}

// PieceOutline recovers the outline of a meshed piece: its border loop,
// with every border vertex a polygon point. It fails for a piece with
// holes or more than one part.
func PieceOutline(pc *Piece) (Outline, error) {
	uses := map[[2]int32]int{}
	for _, t := range pc.Tris {
		for k := range 3 {
			uses[edgeKey(t[k], t[(k+1)%3])]++
		}
	}
	// Border edges, directed as their triangle winds.
	next := map[int32]int32{}
	for _, t := range pc.Tris {
		if cross2(pc.UV[t[0]], pc.UV[t[1]], pc.UV[t[2]]) < 0 {
			t[1], t[2] = t[2], t[1]
		}
		for k := range 3 {
			a, b := t[k], t[(k+1)%3]
			if uses[edgeKey(a, b)] == 1 {
				if _, dup := next[a]; dup {
					return Outline{}, errors.New("the piece's border touches itself")
				}
				next[a] = b
			}
		}
	}
	if len(next) == 0 {
		return Outline{}, errors.New("the piece has no border")
	}
	stitched := map[[2]int32]bool{}
	for _, e := range pc.Stitched {
		stitched[edgeKey(e[0], e[1])] = true
	}
	bare := map[[2]int32]bool{}
	for _, e := range pc.Bare {
		bare[edgeKey(e[0], e[1])] = true
	}
	trim := map[[2]int32]uint16{}
	for _, te := range pc.Trimmed {
		trim[edgeKey(te.Edge[0], te.Edge[1])] = te.Trim + 1
	}
	gather := map[[2]int32]uint16{}
	for _, ge := range pc.Gathered {
		gather[edgeKey(ge.Edge[0], ge.Edge[1])] = ge.Gather + 1
	}
	drape := map[[2]int32]uint16{}
	for _, de := range pc.Draped {
		drape[edgeKey(de.Edge[0], de.Edge[1])] = de.Drape + 1
	}
	start := int32(math.MaxInt32)
	for a := range next {
		start = min(start, a)
	}
	o := Outline{Edge: DefaultEdge}
	for v := start; ; {
		o.Poly = append(o.Poly, pc.UV[v])
		w, ok := next[v]
		if !ok {
			return Outline{}, errors.New("the piece's border is not closed")
		}
		o.Stitched = append(o.Stitched, stitched[edgeKey(v, w)])
		o.Bare = append(o.Bare, bare[edgeKey(v, w)])
		o.Trim = append(o.Trim, trim[edgeKey(v, w)])
		o.Gather = append(o.Gather, gather[edgeKey(v, w)])
		o.Drape = append(o.Drape, drape[edgeKey(v, w)])
		if v = w; v == start {
			break
		}
		if len(o.Poly) > len(next) {
			return Outline{}, errors.New("the piece's border is not one loop")
		}
	}
	if len(o.Poly) != len(next) {
		return Outline{}, errors.New("the piece has holes or several parts")
	}
	o.Lines = pieceLines(pc, next, stitched, drape, trim)
	return o, nil
}

// pieceLines chains a piece's line edges into lines, each from an end (a
// border vertex, or a point where lines meet or stop) to the next; a loop
// with no end starts anywhere on it.
func pieceLines(pc *Piece, border map[int32]int32, stitched map[[2]int32]bool, drape, trim map[[2]int32]uint16) []Line {
	if len(pc.Lines) == 0 {
		return nil
	}
	bare := map[[2]int32]bool{}
	for _, e := range pc.Bare {
		bare[e] = true
	}
	cut := map[[2]int32]bool{}
	for _, e := range pc.Cut {
		cut[edgeKey(e[0], e[1])] = true
	}
	adj := map[int32][]int32{}
	for _, e := range pc.Lines {
		adj[e[0]] = append(adj[e[0]], e[1])
		adj[e[1]] = append(adj[e[1]], e[0])
	}
	isEnd := func(v int32) bool {
		_, onBorder := border[v]
		return onBorder || len(adj[v]) != 2
	}
	used := map[[2]int32]bool{}
	walk := func(from, to int32) Line {
		l := Line{Pts: [][2]float64{pc.UV[from]}}
		for {
			k := edgeKey(from, to)
			used[k] = true
			l.Pts = append(l.Pts, pc.UV[to])
			l.Stitched = append(l.Stitched, stitched[k])
			l.Bare = append(l.Bare, [2]bool{bare[[2]int32{from, to}], bare[[2]int32{to, from}]})
			l.Drape = append(l.Drape, drape[k])
			l.Cut = append(l.Cut, cut[k])
			l.Trim = append(l.Trim, trim[k])
			if isEnd(to) {
				return l
			}
			next := int32(-1)
			for _, w := range adj[to] {
				if !used[edgeKey(to, w)] {
					next = w
				}
			}
			if next < 0 {
				return l // a loop, closed
			}
			from, to = to, next
		}
	}
	verts := make([]int32, 0, len(adj))
	for v := range adj {
		verts = append(verts, v)
	}
	slices.Sort(verts)
	var lines []Line
	for _, pass := range []bool{true, false} {
		for _, v := range verts {
			if pass && !isEnd(v) {
				continue
			}
			for _, w := range adj[v] {
				if !used[edgeKey(v, w)] {
					lines = append(lines, walk(v, w))
				}
			}
		}
	}
	return lines
}

// MirrorOutline reflects an outline across the body's centre line,
// through the surface's mirror map, keeping it counter-clockwise.
func (s *Surface) MirrorOutline(o Outline) (Outline, error) {
	m := o.Clone()
	for i, p := range o.Poly {
		q, ok := s.MirrorUV(p)
		if !ok {
			return Outline{}, fmt.Errorf("point %d (%.4f, %.4f) has no mirror on the skin", i, p[0], p[1])
		}
		m.Poly[i] = q
	}
	// The mirror swaps left and right.
	for li, l := range m.Lines {
		for i, p := range l.Pts {
			q, ok := s.MirrorUV(p)
			if !ok {
				return Outline{}, fmt.Errorf("line %d, point %d (%.4f, %.4f) has no mirror on the skin", li, i, p[0], p[1])
			}
			l.Pts[i] = q
		}
		for i, b := range l.Bare {
			l.Bare[i] = [2]bool{b[1], b[0]}
		}
	}
	if PolygonArea(m.Poly) < 0 {
		m = m.Reversed()
	}
	return m, nil
}

// insidePolygon reports whether p is inside poly (even-odd rule).
func insidePolygon(poly [][2]float64, p [2]float64) bool {
	in := false
	for i, a := range poly {
		b := poly[(i+1)%len(poly)]
		if (a[1] > p[1]) != (b[1] > p[1]) && p[0] < a[0]+(p[1]-a[1])*(b[0]-a[0])/(b[1]-a[1]) {
			in = !in
		}
	}
	return in
}

// boundaryDist is the distance from p to the nearest edge of poly.
func boundaryDist(poly [][2]float64, p [2]float64) float64 {
	d := math.Inf(1)
	for i, a := range poly {
		d = min(d, segDist(a, poly[(i+1)%len(poly)], p))
	}
	return d
}

// segDist is the distance from p to segment ab.
func segDist(a, b, p [2]float64) float64 {
	d := [2]float64{b[0] - a[0], b[1] - a[1]}
	l2 := d[0]*d[0] + d[1]*d[1]
	t := 0.0
	if l2 > 0 {
		t = min(max(((p[0]-a[0])*d[0]+(p[1]-a[1])*d[1])/l2, 0), 1)
	}
	return dist2(p, lerp2(a, b, t))
}

// mesher builds a constrained Delaunay triangulation of a polygon and
// points inside it. Removed triangles are marked with t[0] = -1.
type mesher struct {
	pts    [][2]float64
	edgeOf []int // the polygon edge each boundary point starts
	tris   [][3]int32
	fixed  map[[2]int32]bool
}

// earClip triangulates the boundary polygon of the first n points
// (counter-clockwise).
func (m *mesher) earClip(n int) error {
	idx := make([]int32, n)
	for i := range idx {
		idx[i] = int32(i)
	}
	for guard := 0; len(idx) > 3; guard++ {
		if guard > 4*n*n {
			return errors.New("could not triangulate the outline")
		}
		clipped := false
		for i := range idx {
			a, b, c := idx[(i+len(idx)-1)%len(idx)], idx[i], idx[(i+1)%len(idx)]
			if cross2(m.pts[a], m.pts[b], m.pts[c]) <= orientEps {
				continue // reflex or flat: not an ear
			}
			ear := true
			for _, d := range idx {
				if d == a || d == b || d == c {
					continue
				}
				p := m.pts[d]
				if cross2(m.pts[a], m.pts[b], p) >= -orientEps && cross2(m.pts[b], m.pts[c], p) >= -orientEps && cross2(m.pts[c], m.pts[a], p) >= -orientEps {
					ear = false
					break
				}
			}
			if ear {
				m.tris = append(m.tris, [3]int32{a, b, c})
				idx = slices.Delete(idx, i, i+1)
				clipped = true
				break
			}
		}
		if !clipped {
			return errors.New("could not triangulate the outline")
		}
	}
	if cross2(m.pts[idx[0]], m.pts[idx[1]], m.pts[idx[2]]) > orientEps {
		m.tris = append(m.tris, [3]int32{idx[0], idx[1], idx[2]})
	} else {
		return errors.New("could not triangulate the outline")
	}
	m.delaunay()
	return nil
}

// insert adds a point inside the triangulation, splitting the triangle
// (or edge) it lies in.
func (m *mesher) insert(p [2]float64) error {
	id := int32(len(m.pts))
	for ti, t := range m.tris {
		if t[0] < 0 {
			continue
		}
		a, b, c := m.pts[t[0]], m.pts[t[1]], m.pts[t[2]]
		o := [3]float64{cross2(b, c, p), cross2(c, a, p), cross2(a, b, p)}
		if o[0] < -orientEps || o[1] < -orientEps || o[2] < -orientEps {
			continue
		}
		for k := range 3 {
			if math.Abs(o[k]) <= orientEps {
				// On the edge opposite corner k: split it and the
				// triangle beyond.
				return m.splitEdge(ti, k, p)
			}
		}
		m.pts = append(m.pts, p)
		m.tris[ti] = [3]int32{t[0], t[1], id}
		m.tris = append(m.tris, [3]int32{t[1], t[2], id}, [3]int32{t[2], t[0], id})
		return nil
	}
	return nil // outside: dropped
}

// splitEdge inserts p on the edge of triangle ti opposite its corner k,
// splitting both triangles that share it. A constrained edge is left
// alone (interior points keep clear of the border, so this is rare).
func (m *mesher) splitEdge(ti, k int, p [2]float64) error {
	t := m.tris[ti]
	c, a, b := t[k], t[(k+1)%3], t[(k+2)%3] // edge a-b, opposite c
	if m.fixed[edgeKey(a, b)] {
		return nil
	}
	id := int32(len(m.pts))
	m.pts = append(m.pts, p)
	m.tris[ti] = [3]int32{c, a, id}
	m.tris = append(m.tris, [3]int32{c, id, b})
	for tj, u := range m.tris {
		if tj == ti || u[0] < 0 {
			continue
		}
		for j := range 3 {
			if u[j] == b && u[(j+1)%3] == a {
				d := u[(j+2)%3]
				m.tris[tj] = [3]int32{d, b, id}
				m.tris = append(m.tris, [3]int32{d, id, a})
				return nil
			}
		}
	}
	return errors.New("mesh edge has no neighbour")
}

// recover makes a-b an edge of the triangulation, flipping the edges
// that cross it. It fails if a fixed edge or a point is in the way.
func (m *mesher) recover(a, b int32) error {
	pa, pb := m.pts[a], m.pts[b]
	for guard := 0; guard < 100*len(m.tris)+100; guard++ {
		owner := map[[2]int32]int{}
		for ti, t := range m.tris {
			if t[0] < 0 {
				continue
			}
			for k := range 3 {
				owner[[2]int32{t[k], t[(k+1)%3]}] = ti
			}
		}
		if _, ok := owner[[2]int32{a, b}]; ok {
			return nil
		}
		if _, ok := owner[[2]int32{b, a}]; ok {
			return nil
		}
		crossed, flipped := false, false
		for ti, t := range m.tris {
			if t[0] < 0 {
				continue
			}
			for k := range 3 {
				u, v, c := t[k], t[(k+1)%3], t[(k+2)%3]
				if u == a || u == b || v == a || v == b {
					continue
				}
				pu, pv := m.pts[u], m.pts[v]
				o1, o2 := cross2(pa, pb, pu), cross2(pa, pb, pv)
				if !(o1 > orientEps && o2 < -orientEps || o1 < -orientEps && o2 > orientEps) {
					continue
				}
				o3, o4 := cross2(pu, pv, pa), cross2(pu, pv, pb)
				if !(o3 > orientEps && o4 < -orientEps || o3 < -orientEps && o4 > orientEps) {
					continue
				}
				crossed = true
				if m.fixed[edgeKey(u, v)] {
					return errors.New("lines cross each other or the outline")
				}
				tj, ok := owner[[2]int32{v, u}]
				if !ok {
					continue
				}
				var d int32
				for _, x := range m.tris[tj] {
					if x != u && x != v {
						d = x
					}
				}
				if cross2(m.pts[u], m.pts[d], m.pts[c]) <= orientEps || cross2(m.pts[d], m.pts[v], m.pts[c]) <= orientEps {
					continue // not convex: another crossing edge goes first
				}
				m.tris[ti] = [3]int32{u, d, c}
				m.tris[tj] = [3]int32{d, v, c}
				flipped = true
				break
			}
			if flipped {
				break
			}
		}
		if !crossed {
			return fmt.Errorf("a mesh point lies on the line at (%.4f, %.4f)", pa[0], pa[1])
		}
		if !flipped {
			return errors.New("could not fit the mesh to a line")
		}
	}
	return errors.New("could not fit the mesh to a line")
}

// delaunay flips non-constrained edges until every one is locally
// Delaunay.
func (m *mesher) delaunay() {
	for pass := 0; pass < 100; pass++ {
		owner := map[[2]int32]int{} // directed edge -> triangle
		for ti, t := range m.tris {
			if t[0] < 0 {
				continue
			}
			for k := range 3 {
				owner[[2]int32{t[k], t[(k+1)%3]}] = ti
			}
		}
		flipped := false
		done := map[int]bool{}
		for ti := range m.tris {
			t := m.tris[ti]
			if t[0] < 0 || done[ti] {
				continue
			}
			for k := range 3 {
				a, b, c := t[k], t[(k+1)%3], t[(k+2)%3]
				if m.fixed[edgeKey(a, b)] {
					continue
				}
				tj, ok := owner[[2]int32{b, a}]
				if !ok || done[tj] {
					continue
				}
				u := m.tris[tj]
				var d int32
				for _, x := range u {
					if x != a && x != b {
						d = x
					}
				}
				if !inCircle(m.pts[a], m.pts[b], m.pts[c], m.pts[d]) {
					continue
				}
				if cross2(m.pts[a], m.pts[d], m.pts[c]) <= orientEps || cross2(m.pts[d], m.pts[b], m.pts[c]) <= orientEps {
					continue // not convex
				}
				m.tris[ti] = [3]int32{a, d, c}
				m.tris[tj] = [3]int32{d, b, c}
				done[ti], done[tj] = true, true
				flipped = true
				break
			}
		}
		if !flipped {
			return
		}
	}
}

// inCircle reports whether d lies strictly inside the circle through the
// counter-clockwise triangle abc.
func inCircle(a, b, c, d [2]float64) bool {
	ax, ay := a[0]-d[0], a[1]-d[1]
	bx, by := b[0]-d[0], b[1]-d[1]
	cx, cy := c[0]-d[0], c[1]-d[1]
	det := (ax*ax+ay*ay)*(bx*cy-cx*by) - (bx*bx+by*by)*(ax*cy-cx*ay) + (cx*cx+cy*cy)*(ax*by-bx*ay)
	return det > 1e-18
}
