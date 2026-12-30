package clothing

// Compiling drapes (docs/drapes.md). Conform keeps a pattern's draped
// edges as UV segments (Garment.Draped). Dress joins each drape's into
// runs and makes a rig for each (DrapeRig): the grid's size, the points
// on the garment its first row is pinned to, the flat panel its rest
// lengths come from, and a fine render mesh that rides on the grid. These
// are the same on every body. On one body, Rest hangs the grid over the
// skin in the rest pose and gives each particle the bone weights that
// skin it from there: the target the simulation holds it near or, for a
// drape that isn't simulated, where it is.

import (
	"math"
	"slices"

	"github.com/ahmedtd/gogames/lib/cloth"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/vec3"
)

const (
	// drapeRadius is a simulated drape's particles' radius: its clearance
	// from the body.
	drapeRadius = 0.03
	// drapeTight is the clearance from the skin of a drape that isn't
	// simulated.
	drapeTight = 0.004
	// drapeTuck is how far, in meters, a drape on a piece's border is sewn
	// in under the piece.
	drapeTuck = 0.01
	// drapeLineLift is how far over the cloth a drape on a line is sewn.
	drapeLineLift = 0.001
	// drapeJoin is how close, in meters, the ends of two parts of a run
	// must be to join (across a UV seam), and a run's ends to close it.
	drapeJoin = 0.02
	// drapeSample is the UV step the attach line is followed in.
	drapeSample = 0.002
	// drapeFineEdge is the fine mesh's edge, in meters: about the
	// garment's.
	drapeFineEdge = 0.0125
	// drapeDrive is how fast, per second, a held drape is pulled back to
	// its target.
	drapeDrive = 3
	// drapeBindFade is how far past its clearance from the skin a
	// particle blends from the skin's bone weights to its attach point's.
	drapeBindFade = 0.05
	// drapeSettle is how long, in seconds, the rest solve lets the drape
	// hang, in steps of drapeStep; drapeDamping speeds its settling.
	drapeSettle  = 2.0
	drapeStep    = 1.0 / 60
	drapeDamping = 6
	// drapeSlack is the tethers' slack (cloth.GridSpec.Slack).
	drapeSlack = 0.02
	// drapeDeep is how far into the body the rest solve looks for skin
	// when it lays out the starting shape.
	drapeDeep = 0.15
	// drapeBones is the most bones a particle is skinned to.
	drapeBones = 4
	// drapeFit is how far down from its attach line, in meters, a drape
	// hugs the body, as a skirt does below its waistband: over it the
	// clearance grows from drapeTight to the particles' radius, and the
	// rows above it are pinned to their skinned places.
	drapeFit = 0.1
	// drapeFineClear is how far, in meters, the fine mesh clears the
	// skin at rest (DrapeRest.Lift); drapeFineReach how far off the
	// skin it looks for it.
	drapeFineClear = drapeTight
	drapeFineReach = 0.03
	// drapeSlitSide is how far, in columns, a slit's sides are drawn
	// apart in the grid, so each side's vertices are on its side.
	drapeSlitSide = 1e-6
)

// DrapeSpec is how a material hangs as a drape's cloth (cloth.GridSpec).
// A zero Density can't be draped.
type DrapeSpec struct {
	// Density is the cloth's mass, in kilograms per square meter.
	Density float64
	// Shear, Bend and Squeeze are the grid's compliances.
	Shear, Bend, Squeeze float64
}

// DrapeSeg is a draped pattern edge, as a UV segment: on a piece's
// border, with the piece on its left, or on a line.
type DrapeSeg struct {
	UV     [2][2]float64
	Drape  uint16
	Border bool
}

// pieceDrapes returns a piece's draped edges as UV segments.
func pieceDrapes(pc *Piece) []DrapeSeg {
	var out []DrapeSeg
	for _, de := range pc.Draped {
		if uv, ok := pieceBorderUV(pc, de.Edge); ok && pieceEdgeUses(pc, de.Edge) == 1 {
			out = append(out, DrapeSeg{UV: uv, Drape: de.Drape, Border: true})
		} else {
			out = append(out, DrapeSeg{UV: [2][2]float64{pc.UV[de.Edge[0]], pc.UV[de.Edge[1]]}, Drape: de.Drape})
		}
	}
	return out
}

// pieceEdgeUses counts the triangles of pc with edge e.
func pieceEdgeUses(pc *Piece, e [2]int32) int {
	n := 0
	for _, t := range pc.Tris {
		for k := range 3 {
			if edgeKey(t[k], t[(k+1)%3]) == edgeKey(e[0], e[1]) {
				n++
			}
		}
	}
	return n
}

// DrapeRig is one run of a drape's edges, compiled: a grid of Rows by
// Cols particles, row 0 pinned along the run, the others hanging down
// from it. Particle i*Cols+j is row i, column j. A closed rig is a tube:
// its last column joins its first.
type DrapeRig struct {
	// Drape is the drape's index in Garment.Drapes; Settings are its.
	Drape    uint16
	Settings Drape
	// Material is the cloth's spec, in its colour; Cloth the grid's.
	Material MaterialSpec
	Cloth    cloth.GridSpec

	Rows, Cols int
	Closed     bool
	// Attach places row 0 on the garment, as DressPart.Place does, and
	// AttachInfluences are those points' bone weights.
	Attach           []Point
	AttachInfluences [][]mh.Influence
	// Length is the run's length on the unmorphed body; Width is the
	// cloth's at the top, longer by the drape's gather.
	Length, Width float64

	// Panel is each particle's place in the drape's flat panel, in
	// meters: across, then up (so the cloth runs down, to negative y),
	// in a fan for a flared drape. The grid's rest lengths are taken
	// from it.
	Panel [][2]float64

	// Fine is the render mesh, which rides on the grid.
	Fine DrapeMesh
	// Slits are where the grid is cut (the panel's Cut lines), up from
	// the hem. Below its top a slit's column is doubled: Twins are the
	// grid particles the extra particles copy, particle Rows*Cols+m
	// copying Twins[m], which is the column's left side and the copy its
	// right. Constraints over the slit are dropped.
	Slits []DrapeSlit
	Twins []int32
	// twin maps a doubled particle to its copy.
	twin map[int32]int32
	// Parts are the panel's stitches, trims and decorations, as a
	// Dressing's, their points on Fine's vertices: Place them on the
	// fine mesh as placed (FineVerts) with its normals (FineNormals).
	Parts []DressPart
	// panel is the panel Fine was made from: the drape's, split finer
	// for its pleats.
	panel *Piece
	// fineTaps are the particles each fine vertex is placed from, and
	// their weights (gridTaps).
	fineTaps *drapeTaps
}

// drapeTaps are the particles and weights fine vertices are placed
// from: vertex i's are k and w from start[i] to start[i+1].
type drapeTaps struct {
	start []int32
	k     []int32
	w     []float64
}

// cacheTaps finds each fine vertex's taps.
func (r *DrapeRig) cacheTaps() {
	t := &drapeTaps{start: make([]int32, 1, len(r.Fine.Grid)+1)}
	for _, g := range r.Fine.Grid {
		r.gridTaps(g, func(k int, w float64) {
			// Taps past an open edge come back to the same particles.
			for j := t.start[len(t.start)-1]; j < int32(len(t.k)); j++ {
				if t.k[j] == int32(k) {
					t.w[j] += w
					return
				}
			}
			t.k, t.w = append(t.k, int32(k)), append(t.w, w)
		})
		t.start = append(t.start, int32(len(t.k)))
	}
	r.fineTaps = t
}

// DrapeSlit is a slit in a drape's grid: along column Col, from
// fractional row Top down.
type DrapeSlit struct {
	Col int
	Top float64
}

// Particles is how many particles the rig has: the grid's and the
// slits' twins.
func (r *DrapeRig) Particles() int { return r.Rows*r.Cols + len(r.Twins) }

// grid is the grid particle that particle k is, or copies.
func (r *DrapeRig) grid(k int) int {
	if n := r.Rows * r.Cols; k >= n {
		return int(r.Twins[k-n])
	}
	return k
}

// slitRows is the first row a slit doubles: the rows below its top.
func (sl DrapeSlit) slitRows() int { return int(math.Floor(sl.Top)) + 1 }

// addTwins doubles the slits' columns below their tops.
func (r *DrapeRig) addTwins() {
	r.Twins, r.twin = nil, map[int32]int32{}
	for _, sl := range r.Slits {
		for i := sl.slitRows(); i < r.Rows; i++ {
			k := int32(i*r.Cols + sl.Col)
			if _, dup := r.twin[k]; dup {
				continue
			}
			r.twin[k] = int32(r.Rows*r.Cols + len(r.Twins))
			r.Twins = append(r.Twins, k)
		}
	}
}

// Normals are the grid's outward normals at x (cloth.GridNormals), the
// twins' their originals', into out (made if nil).
func (r *DrapeRig) Normals(x []vec3.T, out []vec3.T) []vec3.T {
	if out == nil {
		out = make([]vec3.T, r.Particles())
	}
	n := r.Rows * r.Cols
	cloth.GridNormals(x[:n], r.Rows, r.Cols, r.Closed, out[:n])
	for m, k := range r.Twins {
		out[n+m] = out[k]
	}
	return out
}

// DrapeMesh is a drape's render mesh: each vertex at a place in the grid
// (Grid: a fractional row and column), its faces facing out of the
// grid's front (cloth.GridNormals), its UVs its place in the panel, in
// metres.
type DrapeMesh struct {
	Grid  [][2]float64
	Faces [][3]int32
	UVs   [][2]float64
	// Mats is each face's material, an index into Garment.Materials.
	Mats []uint16
	// Seam pairs vertices in the same place, which are smoothed as one:
	// a closed rig's mesh has its first column again past its last, so
	// its UVs don't wrap.
	Seam [][2]int32
	// Rows and Cols are the size of the mesh made without a panel, a grid
	// of its own (vertex a*Cols+b); 0 for a panel's mesh.
	Rows, Cols int
	// Lift is how far each vertex is moved along the cloth's normal from
	// its place on the grid: the pleats (pleats.go), or nil for none.
	Lift []float64
}

// DrapeRest is a rig hung on one body in the rest pose.
type DrapeRest struct {
	// X are the particles at rest; Influences their bone weights.
	X          []vec3.T
	Influences [][]mh.Influence
	// Lift is how far each fine vertex is lifted, beyond the mesh's own
	// (DrapeMesh.Lift), to clear the skin at rest by drapeFineClear:
	// between the particles the fine mesh cuts across the body's
	// curves, and a pleat's inner folds dip into it. Nil if none needs
	// it.
	Lift []float64
}

// drapePoint is one point of an attach run: where it is in UV and on
// the unmorphed body, the garment triangle it is in, and the segment
// (an index into the drape's) it is on. part numbers the stretches of
// run along one UV line.
type drapePoint struct {
	uv   [2]float64
	pos  vec3.T
	tri  int
	seg  int
	part int
}

// drapes compiles drape di's runs. It returns how many it skipped: runs
// too short, or a material that can't be draped.
func (b *dresser) drapes(di uint16) ([]DrapeRig, int) {
	g := b.g
	var segs []DrapeSeg
	for _, s := range g.Draped {
		if s.Drape == di {
			segs = append(segs, s)
		}
	}
	if len(segs) == 0 {
		return nil, 0
	}
	set := g.Drapes[di]
	spec, ok := g.Materials[set.Material].Spec()
	if !ok || !spec.Geometry || spec.Drape.Density <= 0 {
		return nil, 1
	}
	var rigs []DrapeRig
	skipped := 0
	for _, run := range b.drapeRuns(segs) {
		if r, ok := b.drapeRig(di, set, spec, segs, run.pts, run.closed); ok {
			var sk int
			r.Parts, sk = b.dressPanel(&r)
			skipped += sk
			rigs = append(rigs, r)
		} else {
			skipped++
		}
	}
	return rigs, skipped
}

type drapeRun struct {
	pts    []drapePoint
	closed bool
}

// drapeRuns joins a drape's segments into runs: chains of segments that
// meet in UV, followed in small steps over the garment, then joined
// where their ends meet on the body (across UV seams). A run whose ends
// meet is closed.
func (b *dresser) drapeRuns(segs []DrapeSeg) []drapeRun {
	key := func(uv [2]float64) [2]int64 {
		return [2]int64{int64(math.Round(uv[0] * 1e8)), int64(math.Round(uv[1] * 1e8))}
	}
	at := map[[2]int64][]int{}
	for i, s := range segs {
		at[key(s.UV[0])] = append(at[key(s.UV[0])], i)
		at[key(s.UV[1])] = append(at[key(s.UV[1])], i)
	}
	// Chains in UV: each a list of segments and the end each is walked
	// from.
	type step struct {
		seg  int
		from int // 0 or 1
	}
	used := make([]bool, len(segs))
	var chains [][]step
	walk := func(i, from int) {
		var ch []step
		for {
			used[i] = true
			ch = append(ch, step{i, from})
			end := key(segs[i].UV[1-from])
			if len(at[end]) != 2 {
				break // an end, or a branch
			}
			next := -1
			for _, j := range at[end] {
				if !used[j] {
					next = j
				}
			}
			if next < 0 {
				break // a loop, closed
			}
			i, from = next, 0
			if key(segs[next].UV[1]) == end {
				from = 1
			}
		}
		chains = append(chains, ch)
	}
	for pass := range 2 {
		for i, s := range segs {
			for from := range 2 {
				if !used[i] && (pass == 1 || len(at[key(s.UV[from])]) != 2) {
					walk(i, from)
				}
			}
		}
	}
	// Follow each chain over the garment, in parts where it is on it.
	var parts [][]drapePoint
	part := 0
	for _, ch := range chains {
		var cur []drapePoint
		flush := func() {
			if len(cur) > 1 {
				parts = append(parts, cur)
			}
			cur = nil
			part++
		}
		for si, st := range ch {
			s := segs[st.seg]
			a, c := s.UV[st.from], s.UV[1-st.from]
			n := max(1, int(math.Ceil(dist2(a, c)/drapeSample)))
			for k := range n + 1 {
				if k == 0 && si > 0 {
					continue
				}
				uv := lerp2(a, c, float64(k)/float64(n))
				ti, ok := b.drapeTri(s, uv)
				if !ok {
					flush()
					continue
				}
				pt, _ := b.place(uv, ti)
				pos, _ := b.restAt(pt.V, pt.W, [3]int32{}, [3]float64{})
				cur = append(cur, drapePoint{uv: uv, pos: pos, tri: ti, seg: st.seg, part: part})
			}
		}
		flush()
	}
	// Join parts whose ends meet, nearest first.
	for {
		best, bi, bj, bk := drapeJoin, -1, -1, 0
		for i := range parts {
			for j := i + 1; j < len(parts); j++ {
				p, q := parts[i], parts[j]
				for k, d := range [4]float64{
					vec3.SubVV(p[len(p)-1].pos, q[0].pos).Norm(),        // p then q
					vec3.SubVV(p[len(p)-1].pos, q[len(q)-1].pos).Norm(), // p then q reversed
					vec3.SubVV(p[0].pos, q[0].pos).Norm(),               // p reversed then q
					vec3.SubVV(p[0].pos, q[len(q)-1].pos).Norm(),        // q then p
				} {
					if d < best {
						best, bi, bj, bk = d, i, j, k
					}
				}
			}
		}
		if bi < 0 {
			break
		}
		p, q := parts[bi], parts[bj]
		switch bk {
		case 1:
			slices.Reverse(q)
		case 2:
			slices.Reverse(p)
		case 3:
			p, q = q, p
		}
		parts[bi] = append(p, q...)
		parts = slices.Delete(parts, bj, bj+1)
	}
	var runs []drapeRun
	for _, p := range parts {
		run := drapeRun{pts: p}
		ends := vec3.SubVV(p[0].pos, p[len(p)-1].pos).Norm()
		if ends < drapeJoin && arcLength(p) > 4*drapeJoin {
			run.closed = true
			if ends < 1e-9 {
				run.pts = p[:len(p)-1] // a loop in UV repeats its start
			}
		}
		runs = append(runs, run)
	}
	return runs
}

// drapeTri is the garment triangle a drape's attach point at uv on s is
// placed in: on a border, the piece's, on its left.
func (b *dresser) drapeTri(s DrapeSeg, uv [2]float64) (int, bool) {
	if s.Border {
		t := [2]float64{s.UV[1][0] - s.UV[0][0], s.UV[1][1] - s.UV[0][1]}
		l := math.Hypot(t[0], t[1])
		if l == 0 {
			return 0, false
		}
		ti, _, ok := b.side(uv, [2]float64{t[0] / l, t[1] / l}, 1)
		return ti, ok
	}
	ti, _, ok := b.locate(uv)
	return ti, ok
}

func arcLength(p []drapePoint) float64 {
	s := 0.0
	for i := 1; i < len(p); i++ {
		s += vec3.SubVV(p[i].pos, p[i-1].pos).Norm()
	}
	return s
}

// drapeRig makes the rig for one run.
func (b *dresser) drapeRig(di uint16, set Drape, spec MaterialSpec, segs []DrapeSeg, pts []drapePoint, closed bool) (DrapeRig, bool) {
	g := b.g
	// Arc length along the run, round to its start if closed.
	arc := make([]float64, len(pts)+1)
	for i := 1; i < len(pts); i++ {
		arc[i] = arc[i-1] + vec3.SubVV(pts[i].pos, pts[i-1].pos).Norm()
	}
	total := arc[len(pts)-1]
	if closed {
		total += vec3.SubVV(pts[0].pos, pts[len(pts)-1].pos).Norm()
	}
	arc[len(pts)] = total
	if total < 2*set.Spacing {
		return DrapeRig{}, false
	}
	fullness := 1.0
	if set.Gather > 0 {
		fullness = g.Gathers[set.Gather-1].Fullness
	}
	r := DrapeRig{Drape: di, Settings: set, Material: spec, Closed: closed, Length: total, Width: total * fullness}
	mid := r.Width * (1 + set.Flare) / 2
	if closed {
		r.Cols = max(6, int(math.Round(mid/set.Spacing)))
	} else {
		r.Cols = max(2, int(math.Round(mid/set.Spacing))+1)
	}
	r.Rows = 1 + max(1, int(math.Ceil(set.Length/set.Spacing)))
	// The attach points, evenly along the run: a tube's from the back
	// centre, so its panel's middle is at the front.
	span := r.span()
	s0 := 0.0
	if closed {
		s0 = arc[backCentre(pts)]
	}
	for j := range r.Cols {
		s := total * float64(j) / float64(span)
		if closed {
			s = math.Mod(s0+s, total)
		}
		k, _ := slices.BinarySearch(arc, s)
		k = min(max(k, 1), len(pts))
		p, q := pts[k-1], pts[k%len(pts)]
		uv, tri := p.uv, p.tri
		if q.part == p.part && k < len(pts) {
			f := (s - arc[k-1]) / max(arc[k]-arc[k-1], 1e-12)
			uv = lerp2(p.uv, q.uv, f)
		} else if arc[k]-s < s-arc[k-1] {
			uv, tri = q.uv, q.tri
		}
		seg := segs[p.seg]
		var pt Point
		if seg.Border {
			// Sewn in under the piece.
			t := [2]float64{seg.UV[1][0] - seg.UV[0][0], seg.UV[1][1] - seg.UV[0][1]}
			l := math.Hypot(t[0], t[1])
			ti, step, ok := b.side(uv, [2]float64{t[0] / l, t[1] / l}, 1)
			if !ok {
				ti, step = tri, [2]float64{}
			}
			pt, _ = b.place([2]float64{uv[0] + step[0]*drapeTuck, uv[1] + step[1]*drapeTuck}, ti)
			pt.Lift = -trimUnder
		} else {
			var ti int
			pt, ti = b.place(uv, tri)
			pt.Lift = b.thickness(ti) + drapeLineLift
		}
		r.Attach = append(r.Attach, pt)
	}
	// Face away from the body: the grid's front is down crossed with
	// across (cloth.GridNormals).
	top := (&DressPart{Points: r.Attach}).Place(b.rest, b.restN)
	topN := placeNormals(r.Attach, b.restN)
	facing := 0.0
	for j := range r.Cols {
		lo, hi := max(j-1, 0), min(j+1, r.Cols-1)
		if closed {
			lo, hi = (j+r.Cols-1)%r.Cols, (j+1)%r.Cols
		}
		across := vec3.SubVV(top[hi], top[lo])
		facing += vec3.IProd(vec3.CProd(vec3.T{0, -1, 0}, across), topN[j])
	}
	if facing < 0 {
		if closed {
			// Keep the first at the back centre.
			slices.Reverse(r.Attach[1:])
		} else {
			slices.Reverse(r.Attach)
		}
	}
	for _, pt := range r.Attach {
		r.AttachInfluences = append(r.AttachInfluences, pointInfluences(g, pt))
	}
	r.Panel = make([][2]float64, r.Rows*r.Cols)
	for i := range r.Rows {
		for j := range r.Cols {
			r.Panel[i*r.Cols+j] = r.panelAt(float64(i), float64(j))
		}
	}
	radius := drapeTight
	if set.Simulated {
		radius = drapeRadius
	}
	r.Cloth = cloth.GridSpec{
		Mass:    spec.Drape.Density * set.Length * mid,
		Radius:  radius,
		Shear:   spec.Drape.Shear,
		Bend:    spec.Drape.Bend,
		Squeeze: spec.Drape.Squeeze,
		Slack:   drapeSlack,
	}
	if set.Panel != nil {
		r.panel = r.pleatPanel(set.Panel)
		r.Fine, r.Slits = r.panelMesh(r.panel)
		r.addTwins()
	} else {
		r.Fine = r.fineMesh()
	}
	r.addPleats()
	r.cacheTaps()
	return r, true
}

// backCentre is the run point nearest the body's back centre: behind
// the run's middle (the body faces +z), nearest its centre line.
func backCentre(pts []drapePoint) int {
	var c vec3.T
	for _, p := range pts {
		c = vec3.AddVV(c, p.pos)
	}
	c = vec3.MulVS(c, 1/float64(len(pts)))
	best, bd := 0, math.Inf(1)
	for i, p := range pts {
		if p.pos[2] >= c[2] {
			continue
		}
		if d := math.Abs(p.pos[0] - c[0]); d < bd {
			best, bd = i, d
		}
	}
	return best
}

// Clearance is how far off the skin row i rests: drapeTight at the
// attach line, growing smoothly to the particles' radius drapeFit down.
func (r *DrapeRig) Clearance(row int) float64 {
	return drapeTight + (r.Cloth.Radius-drapeTight)*r.fitRamp(row)
}

// fitRamp grows smoothly from 0 at the attach line to 1 drapeFit down.
func (r *DrapeRig) fitRamp(row int) float64 {
	t := min(r.down(float64(row))/drapeFit, 1)
	return t * t * (3 - 2*t)
}

// Fitted is how many rows, the attach row and those within drapeFit
// below it, are pinned to their skinned places: the cloth hugs the body
// there, and hangs free below.
func (r *DrapeRig) Fitted() int {
	n := 1
	for n < r.Rows-1 && r.down(float64(n)) < drapeFit-1e-9 {
		n++
	}
	return n
}

// span is how many column steps the panel's width spans.
func (r *DrapeRig) span() int {
	if r.Closed {
		return r.Cols
	}
	return r.Cols - 1
}

// down is how far down the cloth row i is, in meters.
func (r *DrapeRig) down(row float64) float64 {
	return r.Settings.Length * row / float64(r.Rows-1)
}

// panelAt is the panel's point at a fractional row and column. A flared
// drape's panel is a fan: its columns run straight out from a centre,
// and its width grows (or shrinks) evenly down it, from Width at the top
// to Flare times that at the hem.
func (r *DrapeRig) panelAt(row, col float64) [2]float64 {
	v := r.down(row)
	s := r.Width*col/float64(r.span()) - r.Width/2
	f := r.Settings.Flare
	if math.Abs(f-1) < 1e-9 {
		return [2]float64{s, -v}
	}
	r0 := r.Settings.Length / (f - 1) // the fan's centre, above (or below, tapering)
	th, rho := s/r0, r0+v
	return [2]float64{rho * math.Sin(th), r0 - rho*math.Cos(th)}
}

// dcol is how many columns c is right of a, the short way round a tube.
func (r *DrapeRig) dcol(a, c int) int {
	d := c - a
	if r.Closed {
		if d > r.Cols/2 {
			d -= r.Cols
		} else if d < -r.Cols/2 {
			d += r.Cols
		}
	}
	return d
}

// overSlit reports whether grid particles a and c are joined over a slit
// below its top: their columns either side of it.
func (r *DrapeRig) overSlit(a, c int32) bool {
	ia, ja := int(a)/r.Cols, int(a)%r.Cols
	ic := int(c) / r.Cols
	d := r.dcol(ja, int(c)%r.Cols)
	for _, sl := range r.Slits {
		if min(ia, ic) < sl.slitRows() {
			continue
		}
		e := r.dcol(ja, sl.Col)
		if d > 0 && e > 0 && e < d || d < 0 && e < 0 && e > d {
			return true
		}
	}
	return false
}

// side is the particle a grid point's cloth uses at grid particle k:
// its twin if the point is right of k's slit (right set).
func (r *DrapeRig) side(k int, right bool) int {
	if right {
		if t, ok := r.twin[int32(k)]; ok {
			return int(t)
		}
	}
	return k
}

// columns is the range of columns, unwrapped, that the fine mesh at
// grid place g rides on: the whole grid (all set), or between the slits
// either side of it, below their tops.
func (r *DrapeRig) columns(g [2]float64) (lo, hi int, all bool) {
	left, right := math.Inf(-1), math.Inf(1)
	n := float64(r.Cols)
	for _, sl := range r.Slits {
		if g[0] <= sl.Top {
			continue
		}
		for _, shift := range []float64{-1, 0, 1} {
			if shift != 0 && !r.Closed {
				continue
			}
			col := float64(sl.Col) + shift*n
			if col < g[1] {
				left = max(left, col)
			} else {
				right = min(right, col)
			}
		}
	}
	if math.IsInf(left, -1) && math.IsInf(right, 1) {
		return 0, r.Cols - 1, true
	}
	if r.Closed {
		// One slit opens the tube: its two sides bound the cloth.
		if math.IsInf(left, -1) {
			left = right - n
		}
		if math.IsInf(right, 1) {
			right = left + n
		}
	}
	lo, hi = 0, r.Cols-1
	if !math.IsInf(left, -1) {
		lo = int(left)
	}
	if !math.IsInf(right, 1) {
		hi = int(right)
	}
	return lo, hi, false
}

// panelDist is the rest distance between particles a and c in the
// panel: across a closed rig's seam, the short way round.
func (r *DrapeRig) panelDist(a, c int32) float64 {
	ia, ja := int(a)/r.Cols, int(a)%r.Cols
	ic, jc := int(c)/r.Cols, int(c)%r.Cols
	jcf := float64(jc)
	if r.Closed {
		switch d := jc - ja; {
		case d > r.Cols/2:
			jcf -= float64(r.Cols)
		case d < -r.Cols/2:
			jcf += float64(r.Cols)
		}
	}
	p, q := r.panelAt(float64(ia), float64(ja)), r.panelAt(float64(ic), jcf)
	return math.Hypot(p[0]-q[0], p[1]-q[1])
}

// placeNormals are the lift normals of points on the garment, from its
// vertex normals.
func placeNormals(pts []Point, normals []vec3.T) []vec3.T {
	out := make([]vec3.T, len(pts))
	for i, q := range pts {
		var n vec3.T
		for k, v := range q.V {
			n = vec3.AddVV(n, vec3.MulVS(normals[v], q.W[k]))
		}
		out[i] = vec3.Normalize(n)
	}
	return out
}

// pointInfluences blends the bone weights of a point's garment vertices.
func pointInfluences(g *Garment, q Point) []mh.Influence {
	acc := map[int32]float64{}
	for k, v := range q.V {
		if w := max(q.W[k], 0); w > 0 {
			for _, in := range g.Influences[v] {
				acc[in.Bone] += w * in.Weight
			}
		}
	}
	return topInfluences(acc)
}

// topInfluences keeps the drapeBones heaviest weights, normalized, in a
// fixed order.
func topInfluences(acc map[int32]float64) []mh.Influence {
	var out []mh.Influence
	for b, w := range acc {
		if w > 0 {
			out = append(out, mh.Influence{Bone: b, Weight: w})
		}
	}
	slices.SortFunc(out, func(a, c mh.Influence) int {
		if a.Weight != c.Weight {
			if a.Weight > c.Weight {
				return -1
			}
			return 1
		}
		return int(a.Bone - c.Bone)
	})
	out = out[:min(len(out), drapeBones)]
	sum := 0.0
	for _, in := range out {
		sum += in.Weight
	}
	for i := range out {
		out[i].Weight /= sum
	}
	return out
}

// fineMesh is the panel meshed finer than the grid: each cell split into
// k by k quads, about drapeFineEdge across.
func (r *DrapeRig) fineMesh() DrapeMesh {
	cell := max(r.down(1), r.Width*max(1, r.Settings.Flare)/float64(r.span()))
	k := max(1, int(math.Ceil(cell/drapeFineEdge)))
	cols, hardSeam := r.fineColumns(k)
	m := DrapeMesh{Rows: (r.Rows-1)*k + 1, Cols: len(cols)}
	for a := range m.Rows {
		for _, col := range cols {
			g := [2]float64{float64(a) / float64(k), col}
			m.Grid = append(m.Grid, g)
			m.UVs = append(m.UVs, r.panelAt(g[0], g[1]))
		}
	}
	for a := range m.Rows - 1 {
		for c := range m.Cols - 1 {
			if cols[c+1] == cols[c] {
				continue // a fold's two columns
			}
			v00 := int32(a*m.Cols + c)
			v10, v01, v11 := v00+int32(m.Cols), v00+1, v00+int32(m.Cols)+1
			m.Faces = append(m.Faces, [3]int32{v00, v10, v01}, [3]int32{v01, v10, v11})
			m.Mats = append(m.Mats, r.Settings.Material, r.Settings.Material)
		}
	}
	if r.Closed && !hardSeam {
		for a := range m.Rows {
			m.Seam = append(m.Seam, [2]int32{int32(a * m.Cols), int32(a*m.Cols + m.Cols - 1)})
		}
	}
	return m
}

// panelMesh is the render mesh from the drape's panel pc: its
// triangles, each vertex at its panel place in the grid, split along
// its slits (the vertices on a slit, but for its tip, doubled, the
// faces on its right taking the copies); and the slits.
func (r *DrapeRig) panelMesh(pc *Piece) (DrapeMesh, []DrapeSlit) {
	span := float64(r.span())
	at := func(uv [2]float64) [2]float64 {
		return [2]float64{min(max(-uv[1], 0), 1) * float64(r.Rows-1), min(max(uv[0], 0), 1) * span}
	}
	m := DrapeMesh{Faces: slices.Clone(pc.Tris), Mats: slices.Clone(pc.TriMat)}
	for _, uv := range pc.UV {
		m.Grid = append(m.Grid, at(uv))
	}
	var slits []DrapeSlit
	for _, sl := range pc.Slits() {
		if !sl.OK || len(sl.Path) < 2 {
			continue
		}
		at, top := 0.0, math.Inf(1)
		for _, v := range sl.Path {
			at += m.Grid[v][1]
			top = min(top, m.Grid[v][0])
		}
		at /= float64(len(sl.Path))
		// The slit runs along its nearest column, the mesh round it
		// warped to put it there.
		c := int(math.Round(at))
		if !r.Closed {
			c = min(max(c, 1), r.Cols-2)
		}
		col := float64(c)
		if lo, hi := math.Ceil(min(at, col))-1, math.Floor(max(at, col))+1; at != col {
			lo, hi = max(lo, 0), min(hi, span)
			for v, g := range m.Grid {
				switch x := g[1]; {
				case x > lo && x <= at:
					m.Grid[v][1] = lo + (x-lo)*(col-lo)/(at-lo)
				case x > at && x < hi:
					m.Grid[v][1] = col + (x-at)*(hi-col)/(hi-at)
				}
			}
		}
		slits = append(slits, DrapeSlit{Col: c % r.Cols, Top: top})
		// Double the path but its tip: the copy, a hair to the right,
		// for the faces right of the slit; the original a hair left.
		cp := map[int32]int32{}
		for _, v := range sl.Path[:len(sl.Path)-1] {
			g := m.Grid[v]
			cp[v] = int32(len(m.Grid))
			m.Grid = append(m.Grid, [2]float64{g[0], col + drapeSlitSide})
			m.Grid[v] = [2]float64{g[0], col - drapeSlitSide}
		}
		for fi, f := range m.Faces {
			c := (m.Grid[f[0]][1] + m.Grid[f[1]][1] + m.Grid[f[2]][1]) / 3
			if c <= col {
				continue
			}
			for k, v := range f {
				if w, ok := cp[v]; ok {
					m.Faces[fi][k] = w
				}
			}
		}
	}
	for _, g := range m.Grid {
		m.UVs = append(m.UVs, r.panelAt(g[0], g[1]))
	}
	if r.Closed {
		// The panel's sides meet.
		left := map[int64]int32{}
		key := func(row float64) int64 { return int64(math.Round(row * 1e6)) }
		for v, g := range m.Grid {
			if g[1] < 1e-9 {
				left[key(g[0])] = int32(v)
			}
		}
		for v, g := range m.Grid {
			if g[1] > span-1e-9 {
				if l, ok := left[key(g[0])]; ok {
					m.Seam = append(m.Seam, [2]int32{l, int32(v)})
				}
			}
		}
	}
	return m, slits
}

// catmullRom is the weights of four points p-1, p0, p1, p2 for the curve
// through them at t in [0, 1] between p0 and p1.
func catmullRom(t float64) [4]float64 {
	t2, t3 := t*t, t*t*t
	return [4]float64{(-t + 2*t2 - t3) / 2, (2 - 5*t2 + 3*t3) / 2, (t + 4*t2 - 3*t3) / 2, (-t2 + t3) / 2}
}

// taps is where index k of n points is, as up to two indices and their
// weights: wrapped round if wrap, else extrapolated past the ends.
func taps(k, n int, wrap bool) [2]struct {
	i int
	w float64
} {
	type tap = struct {
		i int
		w float64
	}
	switch {
	case wrap:
		return [2]tap{{((k % n) + n) % n, 1}, {0, 0}}
	case n == 1:
		return [2]tap{{0, 1}, {0, 0}}
	case k < 0:
		return [2]tap{{0, 1 - float64(k)}, {1, float64(k)}}
	case k >= n:
		e := float64(k - n + 1)
		return [2]tap{{n - 1, 1 + e}, {n - 2, -e}}
	}
	return [2]tap{{k, 1}, {0, 0}}
}

// GridPoint is the point at a fractional row and column of the grid of
// particles x: a smooth (Catmull-Rom) surface through them.
//
// Below a slit's top, a point rides on its own side's columns only, as
// on an open grid's edge, so the slit can open: the slit's column
// itself is the left side's particle or the right side's twin.
func (r *DrapeRig) GridPoint(x []vec3.T, at [2]float64) vec3.T {
	var p vec3.T
	r.gridTaps(at, func(k int, w float64) { p = vec3.AddVV(p, vec3.MulVS(x[k], w)) })
	return p
}

// gridTaps calls tap with each particle GridPoint weighs at a fractional
// row and column, and its weight.
func (r *DrapeRig) gridTaps(at [2]float64, tap func(k int, w float64)) {
	i0 := min(max(int(math.Floor(at[0])), 0), max(r.Rows-2, 0))
	lo, hi, all := r.columns(at)
	wrap := r.Closed && all
	col := at[1]
	if !all && r.Closed {
		// Unwrapped into the side's range.
		n := float64(r.Cols)
		for col < float64(lo) {
			col += n
		}
		for col > float64(hi) {
			col -= n
		}
	}
	n := hi - lo + 1
	j0 := int(math.Floor(col)) - lo
	if !wrap {
		j0 = min(max(j0, 0), max(n-2, 0))
	}
	wr, wc := catmullRom(at[0]-float64(i0)), catmullRom(col-float64(lo+j0))
	for a := range 4 {
		for _, ti := range taps(i0-1+a, r.Rows, false) {
			if ti.w == 0 {
				continue
			}
			for c := range 4 {
				for _, tj := range taps(j0-1+c, n, wrap) {
					if w := wr[a] * ti.w * wc[c] * tj.w; w != 0 {
						j := ((lo+tj.i)%r.Cols + r.Cols) % r.Cols
						k := ti.i*r.Cols + j
						if !all && tj.i == 0 {
							// The left end of the range: a slit's right.
							k = r.side(k, true)
						}
						tap(k, w)
					}
				}
			}
		}
	}
}

// FineVerts places the fine mesh on the particles x, into out (made if
// nil), each vertex moved by its Lift, and rest's (if not nil: the rest
// x is from), along the cloth's normal there: the particles' normals,
// blended as their places are.
func (r *DrapeRig) FineVerts(x []vec3.T, rest *DrapeRest, out []vec3.T) []vec3.T {
	if out == nil {
		out = make([]vec3.T, len(r.Fine.Grid))
	}
	if r.fineTaps == nil {
		r.cacheTaps()
	}
	t, lift := r.fineTaps, r.Fine.Lift
	var extra []float64
	if rest != nil {
		extra = rest.Lift
	}
	var pn []vec3.T
	if lift != nil || extra != nil {
		xs := make([]vec3.T, len(x))
		for k, p := range x {
			xs[k] = p
		}
		pn = r.Normals(xs, nil)
	}
	for i := range r.Fine.Grid {
		lo, hi := t.start[i], t.start[i+1]
		ks, ws := t.k[lo:hi], t.w[lo:hi:hi]
		var px, py, pz float64
		for j, k := range ks {
			q, w := &x[k], ws[j]
			px, py, pz = px+q[0]*w, py+q[1]*w, pz+q[2]*w
		}
		l := 0.0
		if lift != nil {
			l = lift[i]
		}
		if extra != nil {
			l += extra[i]
		}
		if l != 0 {
			var nx, ny, nz float64
			for j, k := range ks {
				n, w := &pn[k], ws[j]
				nx, ny, nz = nx+n[0]*w, ny+n[1]*w, nz+n[2]*w
			}
			if ln := math.Sqrt(nx*nx + ny*ny + nz*nz); ln > 0 {
				f := l / ln
				px, py, pz = px+nx*f, py+ny*f, pz+nz*f
			}
		}
		out[i] = vec3.T{px, py, pz}
	}
	return out
}

// FineTaps are the particles FineVerts blends each fine vertex from:
// vertex i's are k[start[i]:start[i+1]], weighted by w, as a compressed
// list.
func (r *DrapeRig) FineTaps() (start, k []int32, w []float64) {
	if r.fineTaps == nil {
		r.cacheTaps()
	}
	return r.fineTaps.start, r.fineTaps.k, r.fineTaps.w
}

// FineNormals are the fine mesh's vertex normals at verts, into out
// (made if nil); a closed rig's seam is smooth.
func (r *DrapeRig) FineNormals(verts, out []vec3.T) []vec3.T {
	if out == nil {
		out = make([]vec3.T, len(verts))
	}
	clear(out)
	for _, t := range r.Fine.Faces {
		a, b, c := &verts[t[0]], &verts[t[1]], &verts[t[2]]
		ux, uy, uz := b[0]-a[0], b[1]-a[1], b[2]-a[2]
		vx, vy, vz := c[0]-a[0], c[1]-a[1], c[2]-a[2]
		nx, ny, nz := uy*vz-uz*vy, uz*vx-ux*vz, ux*vy-uy*vx
		for _, v := range t {
			o := &out[v]
			o[0], o[1], o[2] = o[0]+nx, o[1]+ny, o[2]+nz
		}
	}
	for _, e := range r.Fine.Seam {
		s := vec3.AddVV(out[e[0]], out[e[1]])
		out[e[0]], out[e[1]] = s, s
	}
	for i := range out {
		o := &out[i]
		if l := math.Sqrt(o[0]*o[0] + o[1]*o[1] + o[2]*o[2]); l > 0 {
			o[0], o[1], o[2] = o[0]/l, o[1]/l, o[2]/l
		}
	}
	return out
}

// Top places the rig's attach points on the garment vertices verts, with
// normals from Dressing.Normals, and gives their normals.
func (r *DrapeRig) Top(verts, normals []vec3.T) (pos, n []vec3.T) {
	return (&DressPart{Points: r.Attach}).Place(verts, normals), placeNormals(r.Attach, normals)
}

// NewCloth makes the rig's cloth with its particles at x (a DrapeRest's,
// or a shape to start the rest solve from), and holds from the drape's
// settings: each row may stray from its target by the hold, growing from
// none at the top, and is driven back. Its rest lengths are the panel's,
// or x's where those are longer: the body's shape is cut into the
// cloth, as darts and ease would, where the panel is too narrow to clear
// it (hips wider than the waist).
func (r *DrapeRig) NewCloth(x []vec3.T) *cloth.Cloth {
	rows := make([][]vec3.T, r.Rows)
	for i := range rows {
		rows[i] = make([]vec3.T, r.Cols)
		for j := range r.Cols {
			rows[i][j] = x[i*r.Cols+j]
		}
	}
	c := cloth.Grid(rows, r.Closed, r.Cloth)
	if len(r.Slits) > 0 {
		c.Constraints = slices.DeleteFunc(c.Constraints, func(cn cloth.Constraint) bool { return r.overSlit(cn.A, cn.B) })
	}
	for k := range c.Constraints {
		cn := &c.Constraints[k]
		cn.Rest = max(cn.Rest, r.panelDist(cn.A, cn.B))
	}
	for k := range c.Tethers {
		t := &c.Tethers[k]
		t.Len = max(t.Len, r.down(float64(int(t.P)/r.Cols))*(1+r.Cloth.Slack))
	}
	if len(r.Twins) > 0 {
		r.splitCloth(c, x)
	}
	fit := r.Fitted()
	for k := range c.X {
		if r.grid(k)/r.Cols < fit {
			c.W[k] = 0
		} else {
			c.MaxDist[k], c.Drive[k], _ = r.hold(k)
		}
	}
	return c
}

// splitCloth adds the slits' twins to c, at x's (or their originals'
// places): the constraints right of a slit's column move to the twins,
// and those along it are doubled, as are its tethers.
func (r *DrapeRig) splitCloth(c *cloth.Cloth, x []vec3.T) {
	n := r.Rows * r.Cols
	for m, k := range r.Twins {
		p := c.X[k]
		if len(x) > n+m {
			p = x[n+m]
		}
		c.X = append(c.X, p)
		c.V = append(c.V, vec3.T{})
		c.W = append(c.W, c.W[k])
		c.Target = append(c.Target, p)
		c.Normal = append(c.Normal, c.Normal[k])
		c.MaxDist = append(c.MaxDist, c.MaxDist[k])
		c.Drive = append(c.Drive, c.Drive[k])
		c.Backstop = append(c.Backstop, c.Backstop[k])
	}
	twin := func(k int32) (int32, bool) {
		t, ok := r.twin[k]
		return t, ok
	}
	var more []cloth.Constraint
	for i := range c.Constraints {
		cn := &c.Constraints[i]
		d := r.dcol(int(cn.A)%r.Cols, int(cn.B)%r.Cols)
		ta, oka := twin(cn.A)
		tb, okb := twin(cn.B)
		switch {
		case d == 0 && (oka || okb):
			// Along the slit's column: both sides have it.
			dup := *cn
			if oka {
				dup.A = ta
			}
			if okb {
				dup.B = tb
			}
			more = append(more, dup)
		case d > 0 && oka:
			cn.A = ta // B is right of A: A's right side
		case d < 0 && okb:
			cn.B = tb
		}
	}
	c.Constraints = append(c.Constraints, more...)
	for _, t := range slices.Clone(c.Tethers) {
		if tp, ok := twin(t.P); ok {
			c.Tethers = append(c.Tethers, cloth.Tether{P: tp, Anchor: t.Anchor, Len: t.Len})
		}
	}
}

// Rest hangs the rig on a body in the rest pose: s's vertices at skin,
// the attach points at top with normals topN (Top). The grid starts as a
// cone down from the attach points, as wide at each row as the panel,
// and settles under gravity, each row kept its Clearance off the skin;
// the fitted rows stay where the cone put them. Each
// particle is skinned as its attach point is, blending to the skin's
// weights the closer it lies to the skin.
func (r *DrapeRig) Rest(s *Surface, skin, top, topN []vec3.T) *DrapeRest {
	ds := newDrapeSkin(s, skin)
	// out moves p clearance off the skin within reach of it, and says
	// which way.
	out := func(p vec3.T, clearance, reach float64) (vec3.T, vec3.T, bool) {
		q, n, _, _, ok := ds.closest(p, reach)
		if !ok {
			return p, n, false
		}
		if d := vec3.IProd(vec3.SubVV(p, q), n); d < clearance {
			return vec3.AddVV(p, vec3.MulVS(n, clearance-d)), n, true
		}
		return p, n, false
	}
	fit := r.Fitted()
	x := r.initial(top, topN, func(p vec3.T, row int) vec3.T {
		if row < fit {
			// Fitted: on the skin at its clearance, in hollows too.
			if q, n, _, _, ok := ds.closest(p, drapeDeep); ok {
				return vec3.AddVV(q, vec3.MulVS(n, r.Clearance(row)))
			}
		}
		for range 3 {
			p, _, _ = out(p, r.Clearance(row), drapeDeep)
		}
		return p
	})
	c := r.NewCloth(x)
	for k := range c.X {
		c.MaxDist[k], c.Drive[k] = math.Inf(1), 0
		c.Target[k] = c.X[k]
	}
	c.Damping = drapeDamping
	for range int(math.Round(drapeSettle / drapeStep)) {
		c.Step(drapeStep, cloth.Colliders{})
		// The particles move a little a step: a short reach finds them.
		for k := fit * r.Cols; k < len(c.X); k++ {
			if c.W[k] == 0 {
				continue
			}
			clearance := r.Clearance(r.grid(k) / r.Cols)
			p, n, moved := out(c.X[k], clearance, clearance+drapeCell)
			if moved {
				c.X[k] = p
				if vn := vec3.IProd(c.V[k], n); vn < 0 {
					c.V[k] = vec3.SubVV(c.V[k], vec3.MulVS(n, vn))
				}
			}
		}
	}
	rest := &DrapeRest{X: make([]vec3.T, len(c.X))}
	for k, p := range c.X {
		rest.X[k] = p
	}
	n := r.Rows * r.Cols
	rest.Influences = r.bind(s, ds, rest.X[:n])
	for _, k := range r.Twins {
		rest.Influences = append(rest.Influences, rest.Influences[k])
	}
	rest.Lift = r.restLift(rest, ds)
	return rest
}

// restLift is each fine vertex's lift to clear the skin at rest by
// drapeFineClear (DrapeRest.Lift), or nil if none needs one.
func (r *DrapeRig) restLift(rest *DrapeRest, ds *drapeSkin) []float64 {
	xs := make([]vec3.T, len(rest.X))
	for k, p := range rest.X {
		xs[k] = p
	}
	pn := r.Normals(xs, nil)
	lift := make([]float64, len(r.Fine.Grid))
	any := false
	t := r.fineTaps
	if t == nil {
		r.cacheTaps()
		t = r.fineTaps
	}
	// Twice: lifted, a vertex may come nearer other skin.
	for range 2 {
		fine := r.FineVerts(rest.X, &DrapeRest{Lift: lift}, nil)
		for i, p := range fine {
			q, n, _, _, ok := ds.closest(p, drapeFineReach)
			if !ok {
				continue
			}
			d := drapeFineClear - vec3.IProd(vec3.SubVV(p, q), n)
			if d <= 0 {
				continue
			}
			// Along the lift's direction: the particles' normals, blended
			// as the vertex's taps are.
			var dir vec3.T
			for j := t.start[i]; j < t.start[i+1]; j++ {
				dir = vec3.AddVV(dir, vec3.MulVS(pn[t.k[j]], t.w[j]))
			}
			dir = vec3.Normalize(dir)
			c := vec3.IProd(dir, n)
			if c < 0.3 {
				continue
			}
			lift[i] += d / c
			any = true
		}
	}
	if !any {
		return nil
	}
	return lift
}

// initial is the rig's starting shape: down from each attach point, a
// tube's rows pushed out along the body's normal there and an open
// run's spread along it, so each row is about as wide as the panel (but
// for the fitted top, which hugs the body: the widening comes in below
// it); each column is as long as the panel's, so a hem too wide for its
// length starts flat out, and folds. clear moves each point, row by
// row, out of the body, so the columns follow its shape down.
func (r *DrapeRig) initial(top, topN []vec3.T, clear func(p vec3.T, row int) vec3.T) []vec3.T {
	x := make([]vec3.T, r.Rows*r.Cols)
	copy(x, top)
	fit := r.Fitted()
	horiz := func(v vec3.T) vec3.T {
		v[1] = 0
		if l := v.Norm(); l > 1e-9 {
			return vec3.MulVS(v, 1/l)
		}
		return vec3.T{}
	}
	dv := r.down(1)
	for j := range r.Cols {
		lo, hi := max(j-1, 0), min(j+1, r.Cols-1)
		if r.Closed {
			lo, hi = (j+r.Cols-1)%r.Cols, (j+1)%r.Cols
		}
		along := horiz(vec3.SubVV(top[hi], top[lo]))
		out := horiz(topN[j])
		if out == (vec3.T{}) {
			out = vec3.CProd(vec3.T{0, -1, 0}, along)
		}
		p, off := top[j], 0.0
		for i := 1; i < r.Rows; i++ {
			w := r.Width * (1 + (r.Settings.Flare-1)*r.down(float64(i))/r.Settings.Length)
			var want float64
			dir := out
			if r.Closed {
				want = (w - r.Length) / (2 * math.Pi)
			} else {
				want = (float64(j)/float64(r.span()) - 0.5) * (w - r.Length)
				dir = along
			}
			want *= r.fitRamp(i)
			d := min(max(want-off, -0.9*dv), 0.9*dv)
			off += d
			q := clear(vec3.AddVV(vec3.AddVV(p, vec3.MulVS(dir, d)), vec3.T{0, -math.Sqrt(dv*dv - d*d), 0}), i)
			// Keep the column's length (the fitted rows are pinned
			// where they hug the body).
			if l := vec3.SubVV(q, p).Norm(); l > 0 && i >= fit {
				q = vec3.AddVV(p, vec3.MulVS(vec3.SubVV(q, p), dv/l))
			}
			p = q
			x[i*r.Cols+j] = p
		}
	}
	return x
}

// bind skins each particle below the top: as its column's attach point,
// blending to the skin's weights at the skin nearest it as it lies
// closer than drapeBindFade past its row's clearance, then smoothed over
// the grid.
func (r *DrapeRig) bind(s *Surface, ds *drapeSkin, x []vec3.T) [][]mh.Influence {
	n := len(x)
	acc := make([]map[int32]float64, n)
	for k := range n {
		acc[k] = map[int32]float64{}
		j := k % r.Cols
		ws := 0.0
		var skinW map[int32]float64
		if k >= r.Cols {
			clearance := r.Clearance(k / r.Cols)
			if q, _, tri, bary, ok := ds.closest(x[k], clearance+drapeBindFade); ok {
				ws = min(max(1-(vec3.SubVV(x[k], q).Norm()-clearance)/drapeBindFade, 0), 1)
				skinW = map[int32]float64{}
				for c, v := range s.Tris[tri] {
					for _, in := range s.Influences[v] {
						skinW[in.Bone] += bary[c] * in.Weight
					}
				}
			}
		}
		for _, in := range r.AttachInfluences[j] {
			acc[k][in.Bone] += (1 - ws) * in.Weight
		}
		for b, w := range skinW {
			acc[k][b] += ws * w
		}
	}
	// Smooth below the top, so neighbours skinned to different bones
	// (either thigh) don't pull the cloth apart.
	for range 3 {
		next := make([]map[int32]float64, n)
		for k := range n {
			if k < r.Cols {
				next[k] = acc[k]
				continue
			}
			i, j := k/r.Cols, k%r.Cols
			m := map[int32]float64{}
			cnt := 0.0
			add := func(ii, jj int) {
				if r.Closed {
					jj = (jj + r.Cols) % r.Cols
				}
				if ii < 0 || ii >= r.Rows || jj < 0 || jj >= r.Cols {
					return
				}
				for b, w := range acc[ii*r.Cols+jj] {
					m[b] += w
				}
				cnt++
			}
			add(i-1, j)
			add(i+1, j)
			add(i, j-1)
			add(i, j+1)
			for b := range m {
				m[b] /= 2 * cnt
			}
			for b, w := range acc[k] {
				m[b] += w / 2
			}
			next[k] = m
		}
		acc = next
	}
	out := make([][]mh.Influence, n)
	for k := range n {
		if k < r.Cols {
			out[k] = r.AttachInfluences[k]
		} else {
			out[k] = topInfluences(acc[k])
		}
	}
	return out
}

// Targets are where skinning puts each particle under the bone
// transforms xf, into out (made if nil): the top row at the attach
// points as placed on the posed garment (Top), the rest by their bone
// weights from their rest places.
func (r *DrapeRig) Targets(rest *DrapeRest, xf []mh.Affine, top, out []vec3.T) []vec3.T {
	if out == nil {
		out = make([]vec3.T, len(rest.X))
	}
	for k, p := range rest.X {
		if k < r.Cols {
			out[k] = top[k]
			continue
		}
		var q vec3.T
		for _, in := range rest.Influences[k] {
			q = vec3.AddVV(q, vec3.MulVS(xf[in.Bone].Apply(p), in.Weight))
		}
		out[k] = q
	}
	return out
}

// RestDrapes hangs each of the dressing's drapes on the body at rest:
// skin are its surface's vertices (Surface.Fit), rel the garment's
// relaxation or nil.
func (d *Dressing) RestDrapes(skin []vec3.T, rel *Relaxation) []*DrapeRest {
	if len(d.Drapes) == 0 {
		return nil
	}
	verts := d.g.FitRelaxed(skin, rel)
	d.Displace(verts)
	normals := d.Normals(verts)
	out := make([]*DrapeRest, len(d.Drapes))
	for i := range d.Drapes {
		r := &d.Drapes[i]
		top, topN := r.Top(verts, normals)
		out[i] = r.Rest(d.g.Surface, skin, top, topN)
	}
	return out
}

// drapeSkin finds the skin nearest a point: the nearest skin vertex,
// then the closest point on its triangles.
type drapeSkin struct {
	s       *Surface
	skin    []vec3.T
	normals []vec3.T
	grid    map[[3]int32][]int32 // cell -> vertices
}

// drapeCell is drapeSkin's cell size: the reach of most queries.
const drapeCell = 0.03

func newDrapeSkin(s *Surface, skin []vec3.T) *drapeSkin {
	ds := &drapeSkin{s: s, skin: skin, normals: make([]vec3.T, len(skin)), grid: map[[3]int32][]int32{}}
	for _, t := range s.Tris {
		a, b, c := skin[t[0]], skin[t[1]], skin[t[2]]
		fn := vec3.CProd(vec3.SubVV(b, a), vec3.SubVV(c, a))
		for _, v := range t {
			ds.normals[v] = vec3.AddVV(ds.normals[v], fn)
		}
	}
	for v, p := range skin {
		ds.normals[v] = vec3.Normalize(ds.normals[v])
		if len(s.vertTris[v]) > 0 {
			k := ds.cellOf(p)
			ds.grid[k] = append(ds.grid[k], int32(v))
		}
	}
	return ds
}

func (ds *drapeSkin) cellOf(p vec3.T) [3]int32 {
	return [3]int32{int32(math.Floor(p[0] / drapeCell)), int32(math.Floor(p[1] / drapeCell)), int32(math.Floor(p[2] / drapeCell))}
}

// closest returns the skin point nearest p, if its nearest skin vertex
// is within reach: the point, the smooth normal there, its triangle and
// barycentrics.
func (ds *drapeSkin) closest(p vec3.T, reach float64) (q, n vec3.T, tri int32, bary [3]float64, ok bool) {
	c := ds.cellOf(p)
	rc := int32(math.Ceil(reach / drapeCell))
	best, bv := reach*reach, int32(-1)
	for i := c[0] - rc; i <= c[0]+rc; i++ {
		for j := c[1] - rc; j <= c[1]+rc; j++ {
			for k := c[2] - rc; k <= c[2]+rc; k++ {
				for _, v := range ds.grid[[3]int32{i, j, k}] {
					if d := vec3.SubVV(ds.skin[v], p); vec3.IProd(d, d) < best {
						best, bv = vec3.IProd(d, d), v
					}
				}
			}
		}
	}
	if bv < 0 {
		return q, n, 0, bary, false
	}
	best = math.Inf(1)
	for _, ti := range ds.s.vertTris[bv] {
		t := ds.s.Tris[ti]
		cp, bc := closestOnTriangle(p, ds.skin[t[0]], ds.skin[t[1]], ds.skin[t[2]])
		if d := vec3.IProd(vec3.SubVV(cp, p), vec3.SubVV(cp, p)); d < best {
			best, q, tri, bary = d, cp, ti, bc
		}
	}
	t := ds.s.Tris[tri]
	n = vec3.Normalize(vec3.AddVV(vec3.AddVV(vec3.MulVS(ds.normals[t[0]], bary[0]), vec3.MulVS(ds.normals[t[1]], bary[1])), vec3.MulVS(ds.normals[t[2]], bary[2])))
	return q, n, tri, bary, true
}
