package clothing

import (
	"cmp"
	"container/heap"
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
	// Bridge is how far, in meters, the cloth may stand over a small
	// hollow of the skin it can't follow into, such as the groove between
	// two rounded folds: stiff cloth spans it. Slits are closed whatever
	// it is.
	Bridge float64
	// Loft, for soft full cloth such as a blouse's cotton, puffs it out
	// as if filled with air: each free vertex settles this much times its
	// edges' squared length above its neighbours' mean, so a span w wide
	// rises about Loft*w*w/2 in the middle, as far as its stretch limit
	// lets it, easing off as it nears MaxLift. The push is full only where
	// something holds the cloth up: where the body under it is rounded,
	// such as a bust, or near a gathered edge; across flat skin, such as a
	// back, it is a tenth of that. Cloth that lofts is relaxed wherever it
	// is, the relax flag or not, but held to the skin in a band along its
	// borders, where it is sewn, gathered or tucked. A gathered edge gives
	// it slack: near one its edges may stretch to the gather's fullness,
	// falling back to MaxStretch over three times the gather's run.
	Loft float64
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
	// stretchPasses is how many times each iteration enforces lofting
	// cloth's stretch limits.
	stretchPasses = 4
	// loftRadius is the radius of the bed under lofting cloth at or
	// below which it gets its full push; at loftFlatRadius or more it
	// gets loftFlat of it. loftSmoothing is how many passes smooth how
	// rounded it is.
	loftRadius     = 0.1
	loftFlatRadius = 0.2
	loftFlat       = 0.1
	// loftSlack is the slack, past 1, from a gather that gives lofting
	// cloth its full push wherever it is; less gives it the square of its
	// fraction, so the push dies out well inside the slack's reach.
	loftSlack = 0.8
	// loftGathered is the most of its push that gathering alone gives
	// lofting cloth.
	loftGathered  = 0.4
	loftSmoothing = 60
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

// Relaxes reports whether any of the garment's faces lift off the skin:
// relax-flagged ones, or of a material that lofts.
func (g *Garment) Relaxes() bool {
	loft := g.lofts()
	for ti, r := range g.TriRelax {
		if r || loft[g.TriMat[ti]] {
			return true
		}
	}
	return false
}

// lofts is, per material, whether it lofts.
func (g *Garment) lofts() []bool {
	out := make([]bool, len(g.Materials))
	for i, mat := range g.Materials {
		m, _ := mat.Spec()
		out[i] = m.Relax.Loft > 0
	}
	return out
}

// Relax lifts the garment's relax-flagged faces, and those of materials
// that loft, off the skin, the surface vertices skin (from Surface.Fit) in
// the rest pose, and returns nil when the garment has none.
//
// It is a static solve, not a simulation. A vertex all of whose faces are
// relax-flagged or loft is free, unless it is on or next to the border of
// a lofting face; the others stay pinned to the skin. Free vertices
// start on a bed (see bed): the skin with its slits closed and, for
// materials that bridge, its small hollows filled, cloth folded into a slit
// spread back out over it. They never go below it. Each iteration:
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
	onSkin := g.Fit(skin)
	// A vertex is free when every face around it is relaxed or lofts,
	// and it isn't on a lofting face's border.
	lofts := g.lofts()
	faces := make([]int, n)
	relaxed := make([]int, n)
	lofting := make([]bool, n)
	uses := map[[2]int32]int{}
	for ti, t := range g.Tris {
		for k, v := range t {
			faces[v]++
			if g.TriRelax[ti] || lofts[g.TriMat[ti]] {
				relaxed[v]++
			}
			lofting[v] = lofting[v] || lofts[g.TriMat[ti]]
			w := t[(k+1)%3]
			uses[[2]int32{min(v, w), max(v, w)}]++
		}
	}
	onBorder := make([]bool, n)
	for key, c := range uses {
		if c == 1 {
			onBorder[key[0]], onBorder[key[1]] = true, true
		}
	}
	// Lofting cloth lies flat along its borders, a band one triangle
	// wide, like a casing or a seam allowance: what stands past its edge,
	// extrapolated from the triangles there, stays on the skin.
	held := make([]bool, n)
	for key := range uses {
		for k, v := range key {
			if lofting[v] && onBorder[v] {
				held[v], held[key[1-k]] = true, true
			}
		}
	}
	free := make([]bool, n)
	nfree := 0
	for v := range n {
		if faces[v] > 0 && faces[v] == relaxed[v] && !held[v] {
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
	for i, mat := range g.Materials {
		m, _ := mat.Spec()
		spec[i] = m.Relax
	}
	tension := make([]float64, n)
	bend := make([]float64, n)
	lift := make([]float64, n)
	offset := make([]float64, n)
	bridge := make([]float64, n)
	loft := make([]float64, n)
	for v := range lift {
		lift[v], bridge[v] = math.Inf(1), math.Inf(1)
	}
	type edge struct {
		a, b  int32
		max   float64
		lofts bool // every face along it lofts
	}
	edgeAt := map[[2]int32]int{}
	var edges []edge
	for ti, t := range g.Tris {
		sp := spec[g.TriMat[ti]]
		for k, v := range t {
			tension[v] = max(tension[v], sp.Tension)
			bend[v] = max(bend[v], sp.Bend)
			lift[v] = min(lift[v], sp.MaxLift)
			bridge[v] = min(bridge[v], sp.Bridge)
			offset[v] = max(offset[v], sp.Offset)
			loft[v] = max(loft[v], sp.Loft)
			w := t[(k+1)%3]
			key := [2]int32{min(v, w), max(v, w)}
			i, ok := edgeAt[key]
			if !ok {
				i = len(edges)
				edgeAt[key] = i
				edges = append(edges, edge{a: key[0], b: key[1], max: math.Inf(1), lofts: true})
			}
			edges[i].max = min(edges[i].max, onSkin[key[0]].Sub(onSkin[key[1]]).Len()*sp.MaxStretch)
			edges[i].lofts = edges[i].lofts && lofts[g.TriMat[ti]]
		}
	}
	// Slack from gathered edges, in lofting cloth only.
	slack := g.slack(onSkin, edgeAt, func(i int) bool { return edges[i].lofts })
	if slack != nil {
		for i := range edges {
			e := &edges[i]
			if s := min(slack[e.a], slack[e.b]); e.lofts && s > 1 {
				e.max = max(e.max, onSkin[e.a].Sub(onSkin[e.b]).Len()*s)
			}
		}
	}
	// Thread doesn't stretch.
	for key := range g.StitchedEdges() {
		i := edgeAt[key]
		edges[i].max = min(edges[i].max, onSkin[key[0]].Sub(onSkin[key[1]]).Len()*stitchStretch)
	}
	// Neighbours for the membrane: all of them inside, only those along
	// the border on it.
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

	// The skin near the free vertices, as an obstacle, with its slits
	// closed: cloth spans a slit, whatever of its walls the pattern
	// covers. The free vertices start on the bed: the closed skin, its
	// small hollows filled up to their material's bridge.
	reach := 0.0
	for v := range n {
		if free[v] {
			reach = max(reach, lift[v])
		}
	}
	region := newObstacle(g.Surface, skin, onSkin, free, reach+0.02)
	fill := false
	for v := range n {
		fill = fill || free[v] && bridge[v] > 0
	}
	closed, filled, slits := bed(skin, region, fill)
	obs := region
	if slits {
		obs = newObstacle(g.Surface, closed, onSkin, free, reach+0.02)
		for v, nv := range obs.normals {
			if nv == (mh.V3{}) { // every face around it folded flat
				obs.normals[v] = region.normals[v]
			}
		}
	}
	onClosed, onFilled := g.Fit(closed), g.Fit(filled)
	x0 := slices.Clone(onSkin)
	for v := range n {
		if free[v] {
			d := onFilled[v].Sub(onClosed[v])
			if l := d.Len(); l > bridge[v] {
				d = d.Scale(bridge[v] / l)
			}
			x0[v] = onClosed[v].Add(d)
		}
	}
	unfold(x0, onSkin, onClosed, free, bridge, nbrs, obs, func() *obstacle {
		return newObstacle(g.Surface, filled, onSkin, free, reach+0.02)
	})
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
	// The loft's push: its multiple of the mean squared edge length.
	push := make([]float64, n)
	for v := range n {
		if free[v] && loft[v] > 0 && len(nbrs[v]) > 0 {
			sq := 0.0
			for _, w := range nbrs[v] {
				sq += math.Pow(onSkin[v].Sub(onSkin[w]).Len(), 2)
			}
			push[v] = loft[v] * sq / float64(len(nbrs[v]))
		}
	}
	// Air doesn't hold cloth up: what does is the body, where it is
	// rounded, such as a bust, or the fabric gathered in. So the push
	// follows how rounded the bed is under the cloth, its mean curvature
	// from the bed's umbrella Laplacian (mean - x = -H h^2/2 n for edges
	// h), smoothed over the free region and full for a radius of
	// loftRadius or less; and a gather's slack, full for loftSlack.
	round := make([]float64, n)
	for v := range n {
		if push[v] > 0 {
			sq := 0.0
			for _, w := range nbrs[v] {
				sq += x0[v].Sub(x0[w]).Dot(x0[v].Sub(x0[w]))
			}
			sq /= float64(len(nbrs[v]))
			round[v] = -2 * laplacian(v, x0).Dot(normal[v]) / sq
		}
	}
	next := make([]float64, n)
	for range loftSmoothing {
		for v := range n {
			next[v] = round[v]
			if push[v] > 0 {
				c, k := round[v], 1.0
				for _, w := range nbrs[v] {
					if push[w] > 0 {
						c, k = c+round[w], k+1
					}
				}
				next[v] = c / k
			}
		}
		round, next = next, round
	}
	for v := range n {
		f := (round[v] - 1/loftFlatRadius) / (1/loftRadius - 1/loftFlatRadius)
		if slack != nil {
			// Gathered fullness puffs out wherever it is.
			f = max(f, loftGathered*math.Pow(max(0, slack[v]-1)/loftSlack, 2))
		}
		push[v] *= loftFlat + (1-loftFlat)*min(1, max(0, f))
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
				p := push[v]
				if p > 0 {
					// The loft eases off towards the lift cap, so the
					// cloth rounds over instead of flattening on it.
					t := x[v].Sub(x0[v]).Dot(normal[v])
					p *= max(0, 1-t/lift[v])
				}
				x[v] = x[v].Add(normal[v].Scale((laplacian(v, x).Dot(normal[v]) + p) * sor * tension[v]))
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
		// Stretch limits, Gauss-Seidel: several passes where cloth
		// lofts, which pushes out every iteration.
		for pass := range stretchPasses {
			for _, e := range active {
				if pass > 0 && !e.lofts {
					continue
				}
				d := x[e.b].Sub(x[e.a])
				l := d.Len()
				if l <= e.max {
					continue
				}
				if e.lofts {
					// Lofting cloth pushes out hard: each free end in turn
					// moves along its normal just far enough, the first
					// halfway.
					if free[e.a] {
						m := e.max
						if free[e.b] {
							m = (l + e.max) / 2
						}
						x[e.a] = alongTo(x[e.a], x[e.b], normal[e.a], m)
					}
					if free[e.b] {
						x[e.b] = alongTo(x[e.b], x[e.a], normal[e.b], e.max)
					}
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
			// Every move is along the normal, so the lift is t; never
			// below the bed.
			t := x[v].Sub(x0[v]).Dot(normal[v])
			x[v] = x0[v].Add(normal[v].Scale(min(max(t, 0), lift[v])))
		}
	}

	r := &Relaxation{Offsets: make([]mh.V3, n), Free: nfree}
	for v := range n {
		if free[v] {
			r.Offsets[v] = x[v].Sub(onSkin[v])
			r.MaxLift = max(r.MaxLift, r.Offsets[v].Len())
		}
	}
	return r
}

// alongTo moves p along unit n the least distance that brings it within m
// of q, or as near q as moving along n can.
func alongTo(p, q, n mh.V3, m float64) mh.V3 {
	d := p.Sub(q)
	dn := d.Dot(n)
	disc := dn*dn - d.Dot(d) + m*m
	if disc < 0 {
		return p.Sub(n.Scale(dn))
	}
	r := math.Sqrt(disc)
	s := -dn + r
	if t := -dn - r; math.Abs(t) < math.Abs(s) {
		s = t
	}
	return p.Add(n.Scale(s))
}

// slack is, per vertex, how far lofting cloth near a gathered edge may
// stretch: the gather's fullness on the edge, falling back to 1 over
// three times its run, measured over the skin onSkin along the edges
// (keyed in edgeAt) for which along reports true. It is nil without
// gathers.
func (g *Garment) slack(onSkin []mh.V3, edgeAt map[[2]int32]int, along func(int) bool) []float64 {
	if len(g.Gathered) == 0 {
		return nil
	}
	segs := make([][2][2]float64, len(g.Gathered))
	for i, s := range g.Gathered {
		segs[i] = s.UV
	}
	on := g.edgesAlong(segs)
	if len(on) == 0 {
		return nil
	}
	n := len(onSkin)
	adj := make([][]int32, n)
	keys := make([][2]int32, 0, len(edgeAt))
	for key, i := range edgeAt {
		if along(i) {
			keys = append(keys, key)
		}
	}
	slices.SortFunc(keys, func(p, q [2]int32) int { return cmp.Or(cmp.Compare(p[0], q[0]), cmp.Compare(p[1], q[1])) })
	for _, key := range keys {
		adj[key[0]] = append(adj[key[0]], key[1])
		adj[key[1]] = append(adj[key[1]], key[0])
	}
	// Grown from each gathered edge in turn, keeping the most slack.
	out := make([]float64, n)
	for gi, ga := range g.Gathers {
		reach := 3 * ga.Run
		dist := make([]float64, n)
		for v := range dist {
			dist[v] = math.Inf(1)
		}
		h := &distHeap{}
		for key, si := range on {
			if int(g.Gathered[si].Gather) == gi {
				for _, v := range key {
					if dist[v] != 0 {
						dist[v] = 0
						heap.Push(h, distItem{v: v})
					}
				}
			}
		}
		for h.Len() > 0 {
			it := heap.Pop(h).(distItem)
			if it.d > dist[it.v] || it.d > reach {
				continue
			}
			for _, w := range adj[it.v] {
				if d := it.d + onSkin[it.v].Sub(onSkin[w]).Len(); d < dist[w] {
					dist[w] = d
					heap.Push(h, distItem{v: w, d: d})
				}
			}
		}
		for v, d := range dist {
			if d < reach {
				out[v] = max(out[v], 1+(ga.Fullness-1)*(1-d/reach))
			}
		}
	}
	return out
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

// unfold spreads the free vertices that started in a slit (on closed
// skin, so not where they were on the skin) evenly over the bed, x0: folded
// onto the slit's lips, the cloth there is crumpled, which moves along
// normals can't undo. Each, in turn, goes to its neighbours' mean, put back
// on the bed, the others held: the crumpled cloth becomes a sheet spanning
// the slit. The filled skin's obstacle, for vertices that bridge, is made
// only when some vertex needs it.
func unfold(x0, onSkin, onClosed []mh.V3, free []bool, bridge []float64, nbrs [][]int32, closed *obstacle, filled func() *obstacle) {
	var loose []int
	for v := range x0 {
		if free[v] && onClosed[v] != onSkin[v] && len(nbrs[v]) > 0 {
			loose = append(loose, v)
		}
	}
	if len(loose) == 0 {
		return
	}
	bed := closed
	for _, v := range loose {
		if bridge[v] > 0 {
			bed = filled()
			break
		}
	}
	for range unfoldPasses {
		for _, v := range loose {
			var m mh.V3
			for _, w := range nbrs[v] {
				m = m.Add(x0[w])
			}
			m = m.Scale(1 / float64(len(nbrs[v])))
			o := closed
			if bridge[v] > 0 {
				o = bed
			}
			if q, _, ok := o.closest(m); ok {
				m = q
			}
			x0[v] = m
		}
	}
}

// slitBall is the radius, in meters, of the ball rolled over the skin to
// find its slits, and bedSpread and bedFill the passes that smooth the bed:
// spreading a closed slit's walls across it, then filling hollows.
const (
	slitBall  = 0.004
	bedSpread = 200
	bedFill   = 40
	// unfoldPasses is how many passes spread cloth folded into a slit.
	unfoldPasses = 100
	// minSlit is the fewest skin vertices a slit hides.
	minSlit = 2
)

// bed returns the skin of the obstacle's triangles with its slits closed,
// and that with its hollows filled too (if fill): the surface stiff cloth
// rests on; slits is whether it had any.
//
// A slit is skin a ball of radius slitBall, or of twice that, can't touch
// from outside (its centre, that far out along the vertex's normal, is
// nearer other skin). Each such vertex moves onto the touchable skin nearest
// it across the skin, so a slit's walls, such as the vulva's, fold onto its
// lips. For the filled skin they then spread evenly between the lips, a
// membrane held by the touchable skin, and every vertex not on the region's
// edge rises (never sinks) towards its neighbours' mean: grooves and
// hollows a few vertices wide fill up. Other skin is as it was.
func bed(skin []mh.V3, o *obstacle, fill bool) (closed, filled []mh.V3, slits bool) {
	adj := map[int32][]int32{}
	uses := map[[2]int32]int{}
	for _, t := range o.tris {
		for k := range 3 {
			a, b := t[k], t[(k+1)%3]
			adj[a] = append(adj[a], b)
			adj[b] = append(adj[b], a)
			uses[[2]int32{min(a, b), max(a, b)}]++
		}
	}
	verts := make([]int32, 0, len(adj))
	for v := range adj {
		verts = append(verts, v)
		slices.Sort(adj[v])
		adj[v] = slices.Compact(adj[v])
	}
	slices.Sort(verts) // map order must not reach the result
	edge := map[int32]bool{}
	for e, c := range uses {
		if c == 1 {
			edge[e[0]], edge[e[1]] = true, true
		}
	}
	hidden := map[int32]bool{}
	for _, v := range verts {
		for _, b := range [...]struct{ r, near float64 }{{slitBall, 0.7}, {2 * slitBall, 0.7}, {4 * slitBall, 0.7}} {
			c := skin[v].Add(o.normals[v].Scale(b.r))
			if q, _, ok := o.closest(c); ok && q.Sub(c).Len() < b.near*b.r {
				hidden[v] = true
			}
		}
	}
	// A slit hides a patch of skin; a few vertices alone are a crease
	// the ball barely misses, left as they are.
	seen := map[int32]bool{}
	for _, v := range verts {
		if !hidden[v] || seen[v] {
			continue
		}
		patch := []int32{v}
		seen[v] = true
		for i := 0; i < len(patch); i++ {
			for _, w := range adj[patch[i]] {
				if hidden[w] && !seen[w] {
					seen[w] = true
					patch = append(patch, w)
				}
			}
		}
		if len(patch) < minSlit {
			for _, w := range patch {
				delete(hidden, w)
			}
		}
	}

	closed = slices.Clone(skin)
	if len(hidden) > 0 {
		from := nearestTouchable(skin, verts, adj, hidden)
		// Onto the nearest point, to where it was, of the touchable edges
		// at that vertex: along the lip rather than onto its vertices.
		for _, v := range verts {
			f, ok := from[v]
			if !ok {
				continue
			}
			best, bd := skin[f], skin[f].Sub(skin[v]).Len()
			for _, w := range adj[f] {
				if hidden[w] {
					continue
				}
				q := closestOnSegment(skin[f], skin[w], skin[v])
				if d := q.Sub(skin[v]).Len(); d < bd {
					best, bd = q, d
				}
			}
			closed[v] = best
		}
	}

	if !fill {
		return closed, closed, len(hidden) > 0
	}
	filled = slices.Clone(closed)
	mean := func(v int32) mh.V3 {
		var c mh.V3
		for _, w := range adj[v] {
			c = c.Add(filled[w])
		}
		return c.Scale(1 / float64(len(adj[v])))
	}
	if len(hidden) > 0 {
		for range bedSpread {
			for _, v := range verts {
				if hidden[v] && !edge[v] {
					filled[v] = mean(v)
				}
			}
		}
	}
	normals := make([]mh.V3, len(skin))
	for _, t := range o.tris {
		a, b, c := filled[t[0]], filled[t[1]], filled[t[2]]
		fn := b.Sub(a).Cross(c.Sub(a))
		for _, v := range t {
			normals[v] = normals[v].Add(fn)
		}
	}
	for _, v := range verts {
		normals[v] = normals[v].Normalize()
	}
	for range bedFill {
		for _, v := range verts {
			if !edge[v] {
				if d := mean(v).Sub(filled[v]).Dot(normals[v]); d > 0 {
					filled[v] = filled[v].Add(normals[v].Scale(d))
				}
			}
		}
	}
	return closed, filled, len(hidden) > 0
}

// nearestTouchable maps each hidden vertex to the touchable one nearest it
// by path length over the skin: Dijkstra from all of them at once.
func nearestTouchable(skin []mh.V3, verts []int32, adj map[int32][]int32, hidden map[int32]bool) map[int32]int32 {
	dist := map[int32]float64{}
	from := map[int32]int32{}
	h := &distHeap{}
	for _, v := range verts {
		if !hidden[v] {
			continue
		}
		for _, w := range adj[v] {
			if !hidden[w] {
				d := skin[v].Sub(skin[w]).Len()
				if old, ok := dist[v]; !ok || d < old || d == old && w < from[v] {
					dist[v], from[v] = d, w
				}
			}
		}
		if d, ok := dist[v]; ok {
			heap.Push(h, distItem{v, d})
		}
	}
	done := map[int32]bool{}
	for h.Len() > 0 {
		it := heap.Pop(h).(distItem)
		if done[it.v] || it.d > dist[it.v] {
			continue
		}
		done[it.v] = true
		for _, w := range adj[it.v] {
			if !hidden[w] || done[w] {
				continue
			}
			d := it.d + skin[it.v].Sub(skin[w]).Len()
			if old, ok := dist[w]; !ok || d < old || d == old && from[it.v] < from[w] {
				dist[w], from[w] = d, from[it.v]
				heap.Push(h, distItem{w, d})
			}
		}
	}
	return from
}

type distItem struct {
	v int32
	d float64
}

// distHeap is a min-heap of distItems, ties by vertex.
type distHeap []distItem

func (h distHeap) Len() int { return len(h) }
func (h distHeap) Less(i, j int) bool {
	return h[i].d < h[j].d || h[i].d == h[j].d && h[i].v < h[j].v
}
func (h distHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *distHeap) Push(x any)   { *h = append(*h, x.(distItem)) }
func (h *distHeap) Pop() any {
	old := *h
	it := old[len(old)-1]
	*h = old[:len(old)-1]
	return it
}

func closestOnSegment(a, b, p mh.V3) mh.V3 {
	d := b.Sub(a)
	l2 := d.Dot(d)
	if l2 == 0 {
		return a
	}
	t := min(max(p.Sub(a).Dot(d)/l2, 0), 1)
	return a.Add(d.Scale(t))
}
