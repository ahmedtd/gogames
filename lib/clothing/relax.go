package clothing

import (
	"cmp"
	"math"
	"slices"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// RelaxSpec is how a material behaves where it may lift off the skin.
type RelaxSpec struct {
	// Tension is the membrane's strength, in (0, 1]: each iteration a free
	// vertex moves along the skin's normal towards its neighbours' mean
	// (over-relaxed, so 1 moves it past), so the cloth spans hollows like
	// a stretched sheet instead of following the skin into them. Lower
	// values let bending dominate.
	Tension float64
	// Bend resists curving, as a bilaplacian weight per iteration in
	// [0, 0.25]: stiff materials span wider and smoother.
	Bend float64
	// MaxStretch caps each edge at this multiple of its length on the
	// skin.
	MaxStretch float64
	// MaxLift caps how far, in meters, the cloth moves from the skin.
	MaxLift float64
	// Offset is the gap, in meters, kept between the cloth and the skin
	// (the material's thickness, for now a small constant).
	Offset float64
}

// relaxIterations is the fixed number of solver iterations, so the result
// depends only on the inputs; sor is the membrane's over-relaxation.
const (
	relaxIterations = 300
	sor             = 1.8
	// normalSmoothing is how many passes smooth the directions the free
	// vertices move in.
	normalSmoothing = 20
	// stitchStretch caps stitched edges' stretch, whatever the material.
	stitchStretch = 1.0
)

// Relaxation is a garment lifted off the skin where its pattern allows,
// for one body shape: each vertex's displacement from its conformed place,
// in the rest pose. Fit it with Garment.FitRelaxed.
type Relaxation struct {
	// Offsets is per garment vertex; zero for pinned vertices.
	Offsets []mh.V3
	// Free is the number of vertices allowed to move.
	Free int
	// MaxLift is the largest displacement, in meters.
	MaxLift float64
}

// Relax lifts the garment's relax-flagged faces off the skin, the surface
// vertices skin (from Surface.Fit) in the rest pose, and returns nil when
// the garment has none.
//
// It is a static solve, not a simulation. A vertex all of whose faces are
// relax-flagged is free; the others stay pinned to the skin. Each
// iteration:
//   - the membrane moves free vertices towards their neighbours' mean, and
//     bending towards a smooth curve, both only along the skin's normal at
//     the vertex, so the cloth lifts off hollows without sliding over the
//     body. A free vertex on the garment's border averages only its border
//     neighbours: a hem pulls straight like an elastic edge;
//   - no edge may stretch past its material's limit;
//   - a vertex inside the skin is put back outside it, and none moves more
//     than its material's maximum lift.
//
// The iteration count is fixed and the order of work never changes, so the
// same inputs always give the same shape.
func (g *Garment) Relax(skin []mh.V3) *Relaxation {
	n := len(g.Embed)
	x0 := g.Fit(skin)
	// A vertex is free when every face around it is relaxed.
	faces := make([]int, n)
	relaxed := make([]int, n)
	uses := map[[2]int32]int{}
	for ti, t := range g.Tris {
		for k, v := range t {
			faces[v]++
			if g.TriRelax[ti] {
				relaxed[v]++
			}
			w := t[(k+1)%3]
			uses[[2]int32{min(v, w), max(v, w)}]++
		}
	}
	free := make([]bool, n)
	nfree := 0
	for v := range n {
		if faces[v] > 0 && faces[v] == relaxed[v] {
			free[v] = true
			nfree++
		}
	}
	if nfree == 0 {
		return nil
	}

	// Per-vertex material: the strongest tension and bend, the least
	// stretch and lift, and the largest offset of the faces around it.
	spec := make([]RelaxSpec, len(g.Materials))
	for i, name := range g.Materials {
		m, _ := Material(name)
		spec[i] = m.Relax
	}
	tension := make([]float64, n)
	bend := make([]float64, n)
	lift := make([]float64, n)
	offset := make([]float64, n)
	for v := range lift {
		lift[v] = math.Inf(1)
	}
	type edge struct {
		a, b int32
		max  float64
	}
	edgeAt := map[[2]int32]int{}
	var edges []edge
	for ti, t := range g.Tris {
		sp := spec[g.TriMat[ti]]
		for k, v := range t {
			tension[v] = max(tension[v], sp.Tension)
			bend[v] = max(bend[v], sp.Bend)
			lift[v] = min(lift[v], sp.MaxLift)
			offset[v] = max(offset[v], sp.Offset)
			w := t[(k+1)%3]
			key := [2]int32{min(v, w), max(v, w)}
			i, ok := edgeAt[key]
			if !ok {
				i = len(edges)
				edgeAt[key] = i
				edges = append(edges, edge{a: key[0], b: key[1], max: math.Inf(1)})
			}
			edges[i].max = min(edges[i].max, x0[key[0]].Sub(x0[key[1]]).Len()*sp.MaxStretch)
		}
	}
	// Thread doesn't stretch.
	for key := range g.StitchedEdges() {
		i := edgeAt[key]
		edges[i].max = min(edges[i].max, x0[key[0]].Sub(x0[key[1]]).Len()*stitchStretch)
	}
	// Neighbours for the membrane: all of them inside, only those along
	// the border on it.
	onBorder := make([]bool, n)
	for key, c := range uses {
		if c == 1 {
			onBorder[key[0]], onBorder[key[1]] = true, true
		}
	}
	nbrs := make([][]int32, n)
	for key, c := range uses {
		a, b := key[0], key[1]
		if !onBorder[a] || c == 1 {
			nbrs[a] = append(nbrs[a], b)
		}
		if !onBorder[b] || c == 1 {
			nbrs[b] = append(nbrs[b], a)
		}
	}
	for v := range nbrs {
		slices.Sort(nbrs[v]) // map order must not reach the result
	}
	slices.SortFunc(edges, func(p, q edge) int { return cmp.Or(cmp.Compare(p.a, q.a), cmp.Compare(p.b, q.b)) })
	var active []edge
	for _, e := range edges {
		if free[e.a] || free[e.b] {
			active = append(active, e)
		}
	}

	// The skin near the free vertices, as an obstacle, and its normal
	// where each free vertex was conformed.
	reach := 0.0
	for v := range n {
		if free[v] {
			reach = max(reach, lift[v])
		}
	}
	obs := newObstacle(g.Surface, skin, x0, free, reach+0.02)
	normal := make([]mh.V3, n)
	for v := range n {
		if free[v] || len(nbrs[v]) > 0 {
			_, normal[v], _ = obs.closest(x0[v])
		}
	}
	// Each vertex moves only along its normal. Smoothed over the free
	// region, the normals turn gradually, so the sheet stays smooth where
	// the skin under it folds (in a cleft they come to point out of it,
	// not at its walls).
	adj := make([][]int32, n)
	for key := range uses {
		adj[key[0]] = append(adj[key[0]], key[1])
		adj[key[1]] = append(adj[key[1]], key[0])
	}
	for v := range adj {
		slices.Sort(adj[v])
	}
	smooth := make([]mh.V3, n)
	for range normalSmoothing {
		for v := range n {
			if !free[v] {
				continue
			}
			c := normal[v]
			for _, w := range adj[v] {
				c = c.Add(normal[w])
			}
			smooth[v] = c.Normalize()
		}
		for v := range n {
			if free[v] {
				normal[v] = smooth[v]
			}
		}
	}

	x := slices.Clone(x0)
	lap := make([]mh.V3, n)
	// The skin is looked for again only once a vertex has moved further
	// than its clearance when last checked: distance to the skin changes
	// no faster than the vertex moves.
	checked := make([]mh.V3, n)
	clearance := make([]float64, n)
	for v := range clearance {
		clearance[v] = -1
	}
	laplacian := func(v int, of []mh.V3) mh.V3 {
		if len(nbrs[v]) == 0 {
			return mh.V3{}
		}
		var c mh.V3
		for _, w := range nbrs[v] {
			c = c.Add(of[w])
		}
		return c.Scale(1 / float64(len(nbrs[v]))).Sub(of[v])
	}
	step := make([]float64, n)
	anyBend := false
	for v := range n {
		anyBend = anyBend || (free[v] && bend[v] > 0)
	}
	for range relaxIterations {
		// Membrane: Gauss-Seidel with over-relaxation, each vertex in
		// turn moved along its normal towards its neighbours' mean.
		for v := range n {
			if free[v] {
				x[v] = x[v].Add(normal[v].Scale(laplacian(v, x).Dot(normal[v]) * sor * tension[v]))
			}
		}
		// Bending, a Jacobi step of the bilaplacian.
		if anyBend {
			for v := range n {
				lap[v] = laplacian(v, x)
			}
			for v := range n {
				if free[v] && bend[v] > 0 {
					step[v] = laplacian(v, lap).Dot(normal[v]) * bend[v]
				}
			}
			for v := range n {
				if free[v] && bend[v] > 0 {
					x[v] = x[v].Sub(normal[v].Scale(step[v]))
				}
			}
		}
		// Stretch limits, Gauss-Seidel.
		for _, e := range active {
			d := x[e.b].Sub(x[e.a])
			l := d.Len()
			if l <= e.max {
				continue
			}
			wa, wb := 0.0, 0.0
			if free[e.a] {
				wa = 1
			}
			if free[e.b] {
				wb = 1
			}
			// Along the normals only, like every move.
			corr := d.Scale((l - e.max) / l / (wa + wb))
			x[e.a] = x[e.a].Add(normal[e.a].Scale(corr.Dot(normal[e.a]) * wa))
			x[e.b] = x[e.b].Sub(normal[e.b].Scale(corr.Dot(normal[e.b]) * wb))
		}
		// The skin, and the lift cap.
		for v := range n {
			if !free[v] {
				continue
			}
			if x[v].Sub(checked[v]).Len() >= clearance[v] {
				x[v], clearance[v] = obs.push(x[v], normal[v], offset[v])
				checked[v] = x[v]
			}
			// Every move is along the normal, so the lift is t.
			t := x[v].Sub(x0[v]).Dot(normal[v])
			x[v] = x0[v].Add(normal[v].Scale(min(max(t, -lift[v]), lift[v])))
		}
	}

	r := &Relaxation{Offsets: make([]mh.V3, n), Free: nfree}
	for v := range n {
		if free[v] {
			r.Offsets[v] = x[v].Sub(x0[v])
			r.MaxLift = max(r.MaxLift, r.Offsets[v].Len())
		}
	}
	return r
}

// FitRelaxed is Fit with a relaxation's offsets added; r may be nil.
func (g *Garment) FitRelaxed(skin []mh.V3, r *Relaxation) []mh.V3 {
	out := g.Fit(skin)
	if r != nil {
		for i := range out {
			out[i] = out[i].Add(r.Offsets[i])
		}
	}
	return out
}

// FitPosedRelaxed is FitPosed with a relaxation's offsets added before
// posing; r may be nil.
func (g *Garment) FitPosedRelaxed(skin []mh.V3, r *Relaxation, xf []mh.Affine) []mh.V3 {
	return g.pose(g.FitRelaxed(skin, r), xf)
}

// obstacle finds the skin's closest point to a point near it.
type obstacle struct {
	skin    []mh.V3
	normals []mh.V3
	tris    [][3]int32
	cell    float64
	grid    map[[3]int32][]int32 // cell -> indices into tris
}

// obstacleCell is the obstacle grid's cell size, and obstacleReach how
// near, in meters, skin must be to be found: each triangle is listed in
// every cell within that reach of it, so a query reads one cell.
const (
	obstacleCell  = 0.006
	obstacleReach = 0.006
)

// newObstacle collects the skin triangles within reach of the free
// vertices.
func newObstacle(s *Surface, skin, x0 []mh.V3, free []bool, reach float64) *obstacle {
	lo := mh.V3{math.Inf(1), math.Inf(1), math.Inf(1)}
	hi := lo.Scale(-1)
	for v, p := range x0 {
		if free[v] {
			for k := range 3 {
				lo[k], hi[k] = min(lo[k], p[k]-reach), max(hi[k], p[k]+reach)
			}
		}
	}
	o := &obstacle{skin: skin, cell: obstacleCell, grid: map[[3]int32][]int32{}}
	o.normals = make([]mh.V3, len(skin))
	for _, t := range s.Tris {
		a, b, c := skin[t[0]], skin[t[1]], skin[t[2]]
		fn := b.Sub(a).Cross(c.Sub(a))
		for _, v := range t {
			o.normals[v] = o.normals[v].Add(fn)
		}
	}
	for i := range o.normals {
		o.normals[i] = o.normals[i].Normalize()
	}
	for _, t := range s.Tris {
		a, b, c := skin[t[0]], skin[t[1]], skin[t[2]]
		var tlo, thi mh.V3
		for k := range 3 {
			tlo[k] = min(a[k], b[k], c[k])
			thi[k] = max(a[k], b[k], c[k])
		}
		if thi[0] < lo[0] || thi[1] < lo[1] || thi[2] < lo[2] || tlo[0] > hi[0] || tlo[1] > hi[1] || tlo[2] > hi[2] {
			continue
		}
		ti := int32(len(o.tris))
		o.tris = append(o.tris, t)
		r := mh.V3{obstacleReach, obstacleReach, obstacleReach}
		c0, c1 := o.cellOf(tlo.Sub(r)), o.cellOf(thi.Add(r))
		for i := c0[0]; i <= c1[0]; i++ {
			for j := c0[1]; j <= c1[1]; j++ {
				for k := c0[2]; k <= c1[2]; k++ {
					key := [3]int32{i, j, k}
					o.grid[key] = append(o.grid[key], ti)
				}
			}
		}
	}
	return o
}

func (o *obstacle) cellOf(p mh.V3) [3]int32 {
	return [3]int32{int32(math.Floor(p[0] / o.cell)), int32(math.Floor(p[1] / o.cell)), int32(math.Floor(p[2] / o.cell))}
}

// closest returns the skin point nearest p, its smooth normal, and false
// if there is no skin within obstacleReach.
func (o *obstacle) closest(p mh.V3) (q, n mh.V3, ok bool) {
	best := math.Inf(1)
	for _, ti := range o.grid[o.cellOf(p)] {
		t := o.tris[ti]
		cp, bary := closestOnTriangle(p, o.skin[t[0]], o.skin[t[1]], o.skin[t[2]])
		if d := cp.Sub(p).Dot(cp.Sub(p)); d < best {
			best, q, ok = d, cp, true
			n = o.normals[t[0]].Scale(bary[0]).Add(o.normals[t[1]].Scale(bary[1])).Add(o.normals[t[2]].Scale(bary[2]))
		}
	}
	return q, n.Normalize(), ok
}

// push moves p along dir (a unit vector out of the skin) until it is at
// least offset outside the skin, and returns how far it can then move
// before it might be inside again.
func (o *obstacle) push(p, dir mh.V3, offset float64) (mh.V3, float64) {
	q, n, ok := o.closest(p)
	if !ok {
		return p, obstacleReach - offset
	}
	d := p.Sub(q).Dot(n)
	if d < offset {
		// Moving along dir gains dir·n per unit towards the outside.
		return p.Add(dir.Scale((offset - d) / max(dir.Dot(n), 0.3))), 0
	}
	// Distance to the skin, less the offset; never more than the reach,
	// beyond which closest sees nothing.
	return p, min(p.Sub(q).Len(), obstacleReach) - offset
}

// closestOnTriangle is the point of triangle abc nearest p, and its
// barycentrics (Ericson, Real-Time Collision Detection, 5.1.5).
func closestOnTriangle(p, a, b, c mh.V3) (mh.V3, [3]float64) {
	ab, ac, ap := b.Sub(a), c.Sub(a), p.Sub(a)
	d1, d2 := ab.Dot(ap), ac.Dot(ap)
	if d1 <= 0 && d2 <= 0 {
		return a, [3]float64{1, 0, 0}
	}
	bp := p.Sub(b)
	d3, d4 := ab.Dot(bp), ac.Dot(bp)
	if d3 >= 0 && d4 <= d3 {
		return b, [3]float64{0, 1, 0}
	}
	vc := d1*d4 - d3*d2
	if vc <= 0 && d1 >= 0 && d3 <= 0 {
		v := d1 / (d1 - d3)
		return a.Add(ab.Scale(v)), [3]float64{1 - v, v, 0}
	}
	cp := p.Sub(c)
	d5, d6 := ab.Dot(cp), ac.Dot(cp)
	if d6 >= 0 && d5 <= d6 {
		return c, [3]float64{0, 0, 1}
	}
	vb := d5*d2 - d1*d6
	if vb <= 0 && d2 >= 0 && d6 <= 0 {
		w := d2 / (d2 - d6)
		return a.Add(ac.Scale(w)), [3]float64{1 - w, 0, w}
	}
	va := d3*d6 - d5*d4
	if va <= 0 && d4-d3 >= 0 && d5-d6 >= 0 {
		w := (d4 - d3) / ((d4 - d3) + (d5 - d6))
		return b.Add(c.Sub(b).Scale(w)), [3]float64{0, 1 - w, w}
	}
	den := 1 / (va + vb + vc)
	v, w := vb*den, vc*den
	return a.Add(ab.Scale(v)).Add(ac.Scale(w)), [3]float64{1 - v - w, v, w}
}
