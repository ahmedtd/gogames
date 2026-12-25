package clothing

// Pleats on drapes (docs/drapes.md). The cloth is simulated flat; the
// pleats are in its render mesh, each fine vertex moved along the
// cloth's normal by the pleats' profile across the drape (DrapeMesh.Lift).
// They are pressed flat at the top, where the drape hugs the body, and
// stand out down it, most at the hem. The render mesh has vertices where
// the profile bends: a drape without a panel gets columns there, and a
// panel is split finer until its triangles are a fraction of a pleat
// across.

import "math"

const (
	// pleatEdges is how many render-mesh triangles a pleat is about
	// across, in a panel's mesh.
	pleatEdges = 4
	// pleatSplits is the most times a panel's triangles are split for
	// its pleats: each split makes four of one.
	pleatSplits = 2
	// pleatFlat is how far down from the attach line, in metres, pleats
	// lie pressed flat; they open out over the next drapeFit.
	pleatFlat = 0.05
	// pleatOpen is how much of the pleats' depth they have where they
	// open out; the rest comes in down to the hem.
	pleatOpen = 0.6
)

// pleatShape is a pleat kind's profile across one pleat, from phase 0 to
// 1: the points (phase, height) between which it runs straight, from 0
// to 1 high. The render mesh has columns at the points. hard marks the
// points that are folds, where the mesh's normals are not smoothed
// across. mean is its mean height, which the profile is centred on, so
// the pleated surface stays where the simulated cloth is.
type pleatShape struct {
	pts  [][2]float64
	hard []bool
	mean float64
}

var pleatShapes = map[string]pleatShape{
	// A knife pleat's face slopes out to its crease, then the cloth
	// steps back under it to the next.
	KnifePleat: {pts: [][2]float64{{0, 0}, {0.3, 0.33}, {0.6, 0.67}, {0.88, 1}, {1, 0}},
		hard: []bool{true, false, false, true, true}, mean: 0.5},
	// A box pleat's face is flat between its two creases, the cloth
	// folded in behind them.
	BoxPleat: {pts: [][2]float64{{0, 0}, {0.12, 1}, {0.35, 1}, {0.65, 1}, {0.88, 1}, {1, 0}},
		hard: []bool{true, true, false, false, true, true}, mean: 0.88},
}

// at is the profile's height at phase f in [0, 1].
func (sh pleatShape) at(f float64) float64 {
	for i := 1; i < len(sh.pts); i++ {
		a, b := sh.pts[i-1], sh.pts[i]
		if f <= b[0] {
			t := (f - a[0]) / (b[0] - a[0])
			return a[1] + (b[1]-a[1])*t
		}
	}
	return sh.pts[len(sh.pts)-1][1]
}

// PleatCreases are the phases across one pleat, from 0 to 1, of a pleat
// kind's creases, for drawing them.
func PleatCreases(kind string) []float64 {
	switch kind {
	case KnifePleat:
		return []float64{0.88}
	case BoxPleat:
		return []float64{0.12, 0.88}
	}
	return nil
}

// pleated reports whether the rig is pleated, and its pleats' shape.
func (r *DrapeRig) pleated() (pleatShape, bool) {
	sh, ok := pleatShapes[r.Settings.Pleats.Kind]
	return sh, ok && r.Settings.Pleats.Width > 0
}

// PleatCount is how many pleats the rig has across it: a whole number,
// so a tube's close up round it, each about Pleats.Width across at the
// top. 0 if it isn't pleated.
func (r *DrapeRig) PleatCount() int {
	if _, ok := r.pleated(); !ok {
		return 0
	}
	return max(1, int(math.Round(r.Width/r.Settings.Pleats.Width)))
}

// pleatDepth is how far the pleats stand out at a fractional row: none
// where they are pressed flat at the top, opening out below it, and
// most at the hem.
func (r *DrapeRig) pleatDepth(row float64) float64 {
	d := r.down(row)
	open := smooth01((d - pleatFlat) / drapeFit)
	return r.Settings.Pleats.Depth * open * (pleatOpen + (1-pleatOpen)*d/r.Settings.Length)
}

// pleatLift is how far a point at grid place g moves along the cloth's
// normal for the pleats.
func (r *DrapeRig) pleatLift(sh pleatShape, n int, g [2]float64) float64 {
	f := g[1] / float64(r.span()) * float64(n)
	f -= math.Floor(f)
	return r.pleatDepth(g[0]) * (sh.at(f) - sh.mean)
}

// addPleats sets the fine mesh's Lift for the pleats, if the rig is
// pleated.
func (r *DrapeRig) addPleats() {
	sh, ok := r.pleated()
	if !ok {
		return
	}
	n := r.PleatCount()
	r.Fine.Lift = make([]float64, len(r.Fine.Grid))
	for v, g := range r.Fine.Grid {
		r.Fine.Lift[v] = r.pleatLift(sh, n, g)
	}
}

// fineColumns are the fine mesh's columns, as fractional grid columns
// from 0 to the span: k to a cell, or for pleats at each pleat's bends
// and between them no further apart than k to a cell would be, a fold's
// column twice (the cells either side of it take one each, so its
// normals aren't smoothed across it). hardSeam reports whether a tube's
// first column is a fold, so its seam isn't smoothed across either.
func (r *DrapeRig) fineColumns(k int) (cols []float64, hardSeam bool) {
	span := float64(r.span())
	sh, ok := r.pleated()
	if !ok {
		cols = make([]float64, r.span()*k+1)
		for c := range cols {
			cols[c] = float64(c) / float64(k)
		}
		return cols, false
	}
	n := r.PleatCount()
	step := 1 / float64(k) // the most a column step may be
	cols = []float64{0}
	for j := range n {
		for i := 1; i < len(sh.pts); i++ {
			a := (float64(j) + sh.pts[i-1][0]) * span / float64(n)
			b := (float64(j) + sh.pts[i][0]) * span / float64(n)
			m := max(1, int(math.Ceil((b-a)/step-1e-9)))
			for s := 1; s <= m; s++ {
				cols = append(cols, a+(b-a)*float64(s)/float64(m))
			}
			if sh.hard[i] && (j < n-1 || i < len(sh.pts)-1) {
				cols = append(cols, b)
			}
		}
	}
	cols[len(cols)-1] = span
	return cols, sh.hard[0]
}

// pleatPanel is the panel pc split finer for the rig's pleats, until its
// triangles are on average no more than a pleat over pleatEdges across
// at the hem (but at most pleatSplits times); pc itself if not pleated.
func (r *DrapeRig) pleatPanel(pc *Piece) *Piece {
	if _, ok := r.pleated(); !ok || pc == nil {
		return pc
	}
	width := r.Width * max(1, r.Settings.Flare) // the hem's, in metres
	want := r.Settings.Pleats.Width * max(1, r.Settings.Flare) / pleatEdges
	across := 0.0 // a triangle's mean width
	for _, t := range pc.Tris {
		lo, hi := math.Inf(1), math.Inf(-1)
		for _, v := range t {
			lo, hi = min(lo, pc.UV[v][0]), max(hi, pc.UV[v][0])
		}
		across += (hi - lo) * width / float64(len(pc.Tris))
	}
	for i := 0; i < pleatSplits && across > want; i++ {
		pc = pc.split()
		across /= 2
	}
	return pc
}

// split is the piece with each triangle split in four at its edges'
// midpoints, its edge lists (stitched, bare, lines, cuts, trimmed,
// gathered, draped) split with them; its decorations stay where they
// are.
func (pc *Piece) split() *Piece {
	out := &Piece{Name: pc.Name, UV: append([][2]float64(nil), pc.UV...), Decor: append([]Decoration(nil), pc.Decor...)}
	mid := map[[2]int32]int32{}
	at := func(a, b int32) int32 {
		k := edgeKey(a, b)
		if m, ok := mid[k]; ok {
			return m
		}
		m := int32(len(out.UV))
		out.UV = append(out.UV, lerp2(pc.UV[a], pc.UV[b], 0.5))
		mid[k] = m
		return m
	}
	for ti, t := range pc.Tris {
		ab, bc, ca := at(t[0], t[1]), at(t[1], t[2]), at(t[2], t[0])
		out.Tris = append(out.Tris, [3]int32{t[0], ab, ca}, [3]int32{ab, t[1], bc}, [3]int32{ca, bc, t[2]}, [3]int32{ab, bc, ca})
		for range 4 {
			out.TriMat = append(out.TriMat, pc.TriMat[ti])
			out.Relax = append(out.Relax, pc.Relax[ti])
		}
	}
	halves := func(es [][2]int32) [][2]int32 {
		var o [][2]int32
		for _, e := range es {
			m := at(e[0], e[1])
			o = append(o, [2]int32{e[0], m}, [2]int32{m, e[1]})
		}
		return o
	}
	out.Stitched = halves(pc.Stitched)
	if out.Stitched == nil {
		out.Stitched = [][2]int32{}
	}
	out.Bare, out.Lines, out.Cut = halves(pc.Bare), halves(pc.Lines), halves(pc.Cut)
	for _, te := range pc.Trimmed {
		for _, e := range halves([][2]int32{te.Edge}) {
			out.Trimmed = append(out.Trimmed, TrimmedEdge{Edge: e, Trim: te.Trim})
		}
	}
	for _, ge := range pc.Gathered {
		for _, e := range halves([][2]int32{ge.Edge}) {
			out.Gathered = append(out.Gathered, GatheredEdge{Edge: e, Gather: ge.Gather})
		}
	}
	for _, de := range pc.Draped {
		for _, e := range halves([][2]int32{de.Edge}) {
			out.Draped = append(out.Draped, DrapedEdge{Edge: e, Drape: de.Drape})
		}
	}
	return out
}
