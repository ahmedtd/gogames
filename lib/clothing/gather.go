package clothing

import (
	"math"
	"slices"

	"github.com/ahmedtd/vmath/vec3"
)

// Gathered cloth is not simulated. Each gathered edge makes a field over
// the cloth near it: folds running back from the edge, their phase along
// it and their depth, which dies out over the gather's run. (The fullness
// also gives lofting cloth slack to puff out: see RelaxSpec.Loft.) Dress
// turns the field into:
//   - Dressing.Lift, how far each garment vertex moves out (Displace):
//     the folds, where the mesh is fine enough to hold them;
//   - the gathered material's UVs, (fold phase, depth), from which the
//     shader shades the folds the mesh can't hold.

const (
	// gatherSample is the spacing, in meters, of a gathered line's samples.
	gatherSample = 0.001
	// FoldDepthUV scales a fold's depth, in meters, into the v of a
	// gathered material's UVs.
	FoldDepthUV = 100
)

// gatherLine is a gathered line sampled along its length: each sample's
// UV, arc length, fold phase (in folds) and fold depth at the edge.
type gatherLine struct {
	uv           [][2]float64
	arc          []float64
	phase, depth []float64
	run          float64
}

// gatherField is the folds of a garment's gathered edges.
type gatherField struct {
	lines []gatherLine
}

// foldAt is what the field gives at a UV point.
type foldAt struct {
	phase, depth float64 // fold phase, and depth here (0 out of reach)
	pitch        float64 // the fold spacing here
}

// gathers builds the field of the garment's gathered edges, or nil if it
// has none of a material that gathers.
func (b *dresser) gathers() *gatherField {
	g := b.g
	if len(g.Gathered) == 0 {
		return nil
	}
	f := &gatherField{}
	for gi, ga := range g.Gathers {
		var segs []TrimSeg
		for _, s := range g.Gathered {
			if int(s.Gather) == gi {
				segs = append(segs, TrimSeg{UV: s.UV})
			}
		}
		for li, pts := range trimLines(segs) {
			// The material on the cloth side sets the folds: found from
			// the middle out, as a line's ends may lie off the garment.
			mi := -1
			for k := range len(pts) - 1 {
				j := (len(pts)/2 + k) % (len(pts) - 1)
				a, c := pts[j], pts[j+1]
				t := [2]float64{c[0] - a[0], c[1] - a[1]}
				if l := math.Hypot(t[0], t[1]); l > 0 {
					if ti, _, ok := b.side(lerp2(a, c, 0.5), [2]float64{t[0] / l, t[1] / l}, 1); ok {
						mi = int(g.TriMat[ti])
						break
					}
				}
			}
			if mi < 0 {
				continue
			}
			spec := b.specs[mi].Gather
			if spec.Pitch <= 0 {
				continue
			}
			sl := &stitchLine{uv: pts}
			b.measure(sl)
			f.lines = append(f.lines, sampleGather(sl, ga, spec, uint32(gi*977+li)))
		}
	}
	if len(f.lines) == 0 {
		return nil
	}
	return f
}

// sampleGather samples measured line sl every gatherSample, with fold
// spacing and depth varying along it by a noise seeded by seed.
func sampleGather(sl *stitchLine, ga Gather, spec GatherSpec, seed uint32) gatherLine {
	total := sl.arc[len(sl.arc)-1]
	n := max(1, int(math.Ceil(total/gatherSample)))
	gl := gatherLine{run: ga.Run}
	j := 0
	phase := 0.0
	for i := 0; i <= n; i++ {
		s := total * float64(i) / float64(n)
		for j+1 < len(sl.arc)-1 && sl.arc[j+1] < s {
			j++
		}
		t := 0.0
		if d := sl.arc[j+1] - sl.arc[j]; d > 0 {
			t = (s - sl.arc[j]) / d
		}
		x := s / (3 * spec.Pitch)
		pitch := spec.Pitch * (1 + spec.Vary*(2*noise1(x, seed)-1))
		if i > 0 {
			phase += total / float64(n) / pitch
		}
		// A fold holds the extra cloth: zigzagging between crests pitch
		// apart, a triangle wave depth d deep has length pitch *
		// fullness when d = pitch/4 * sqrt(fullness^2 - 1). The depth
		// varies too, so folds aren't all alike.
		depth := pitch / 4 * math.Sqrt(ga.Fullness*ga.Fullness-1) * (0.7 + 0.6*noise1(x*1.7, seed+1))
		gl.uv = append(gl.uv, lerp2(sl.uv[j], sl.uv[j+1], t))
		gl.arc = append(gl.arc, s)
		gl.phase = append(gl.phase, phase)
		gl.depth = append(gl.depth, depth)
	}
	return gl
}

// atArc is l's fold phase and depth at arc length s.
func (l *gatherLine) atArc(s float64) (phase, depth float64) {
	n := len(l.arc) - 1
	if n < 1 {
		return 0, l.depth[0]
	}
	x := min(max(s/l.arc[n]*float64(n), 0), float64(n))
	k := min(int(x), n-1)
	t := x - float64(k)
	return l.phase[k] + (l.phase[k+1]-l.phase[k])*t, l.depth[k] + (l.depth[k+1]-l.depth[k])*t
}

// nearest finds the point of l nearest uv: its sample segment k, how far
// along it, and the UV distance.
func (l *gatherLine) nearest(uv [2]float64) (int, float64, float64) {
	best, bk, bt := math.Inf(1), 0, 0.0
	for k := 0; k+1 < len(l.uv); k++ {
		a, c := l.uv[k], l.uv[k+1]
		d := [2]float64{c[0] - a[0], c[1] - a[1]}
		t := 0.0
		if l2 := d[0]*d[0] + d[1]*d[1]; l2 > 0 {
			t = min(1, max(0, ((uv[0]-a[0])*d[0]+(uv[1]-a[1])*d[1])/l2))
		}
		if dd := math.Hypot(a[0]+d[0]*t-uv[0], a[1]+d[1]*t-uv[1]); dd < best {
			best, bk, bt = dd, k, t
		}
	}
	return bk, bt, best
}

// at evaluates the field at uv, measuring distances with b.
func (f *gatherField) at(b *dresser, uv [2]float64) foldAt {
	type hit struct {
		li   int
		k    int
		t, d float64 // d in meters
	}
	var near, second hit
	near.d, second.d = math.Inf(1), math.Inf(1)
	for li := range f.lines {
		l := &f.lines[li]
		k, t, duv := l.nearest(uv)
		q := lerp2(l.uv[k], l.uv[k+1], t)
		// Only the cloth on the line's left is gathered: on a seam, the
		// other piece isn't.
		if cross2(l.uv[k], l.uv[k+1], uv) < -1e-12 {
			continue
		}
		d := duv / uvPerMeter
		if duv > 0 {
			d = b.metersAlong(uv, [2]float64{q[0] - uv[0], q[1] - uv[1]})
		}
		h := hit{li, k, t, d}
		switch {
		case d < near.d:
			second, near = near, h
		case d < second.d:
			second = h
		}
	}
	var out foldAt
	if math.IsInf(near.d, 1) {
		return out
	}
	l := &f.lines[near.li]
	lerp := func(v []float64) float64 { return v[near.k] + (v[near.k+1]-v[near.k])*near.t }
	out.phase = lerp(l.phase)
	if dp := l.phase[near.k+1] - l.phase[near.k]; dp > 0 {
		out.pitch = (l.arc[near.k+1] - l.arc[near.k]) / dp
	}
	if x := near.d / l.run; x < 1 {
		out.depth = lerp(l.depth) * (1 - x) * (1 - x)
		// Dying out where another gathered edge is about as near: the
		// phase jumps there, from one edge's folds to the other's.
		if second.d < math.Inf(1) {
			out.depth *= smooth01((second.d - near.d) / (0.3 * (near.d + second.d)))
		}
	}
	return out
}

// gatherLift is how far each garment vertex moves out: the folds, where
// the mesh is fine enough to show them (its edges under a
// quarter of the fold spacing). The mesh's size is the median edge
// length over the folds' reach, so that the slivers a cut leaves along
// an edge don't pick out a few vertices. It is nil if nothing moves.
func (b *dresser) gatherLift(f *gatherField, adj [][]int32) []float64 {
	g := b.g
	rest := g.Fit(g.Surface.Rest)
	// A UV of each vertex, and whether a gathering material uses it.
	uvOf := make([][2]float64, len(g.Embed))
	use := make([]bool, len(g.Embed))
	for ti, t := range g.Tris {
		if b.specs[g.TriMat[ti]].Gather.Pitch <= 0 {
			continue
		}
		for k, v := range t {
			uvOf[v], use[v] = g.UVs[g.TriUVs[ti][k]], true
		}
	}
	at := make([]foldAt, len(g.Embed))
	var edges []float64
	for v := range at {
		if !use[v] {
			continue
		}
		at[v] = f.at(b, uvOf[v])
		if at[v].depth > 0 {
			for _, w := range adj[v] {
				edges = append(edges, vec3.SubVV(rest[v], rest[w]).Norm())
			}
		}
	}
	mesh := math.Inf(1)
	if len(edges) > 0 {
		slices.Sort(edges)
		mesh = edges[len(edges)/2]
	}
	lift := make([]float64, len(g.Embed))
	any := false
	for v, fa := range at {
		l := 0.0
		if fa.depth > 0 && fa.pitch > 0 {
			// Fully in the mesh at 4 or more vertices a fold, none under 2.
			l += smooth01((fa.pitch/mesh-2)/2) * fa.depth * foldShape(fa.phase)
		}
		lift[v] = l
		any = any || l != 0
	}
	if !any {
		return nil
	}
	return lift
}

// foldShape is a fold's height across it, in [0, 1] at phase p (in
// folds): rounded crests at whole folds, narrower troughs between. The
// shader's matches it.
func foldShape(p float64) float64 {
	c := 0.5 + 0.5*math.Cos(2*math.Pi*p)
	return math.Pow(c, 0.6)
}

// foldUV is a gathered material's UV at body UV uv: the fold phase, and
// the depth there scaled by FoldDepthUV.
func (f *gatherField) foldUV(b *dresser, uv [2]float64) [2]float64 {
	fa := f.at(b, uv)
	return [2]float64{fa.phase, fa.depth * FoldDepthUV}
}

// Displace moves garment vertices verts out along their normals by the
// gathers' Lift, in place, before the parts are placed on them. It does
// nothing for a garment without gathers.
func (d *Dressing) Displace(verts []vec3.T) {
	if d.Lift == nil {
		return
	}
	for i, n := range d.Normals(verts) {
		verts[i] = vec3.AddVV(verts[i], vec3.MulVS(n, d.Lift[i]))
	}
}

// noise1 is smooth value noise in [0, 1] along x, from a lattice of
// random values seeded by seed.
func noise1(x float64, seed uint32) float64 {
	i := math.Floor(x)
	t := x - i
	t = t * t * (3 - 2*t)
	a, c := hash1(int64(i), seed), hash1(int64(i)+1, seed)
	return a + (c-a)*t
}

// hash1 is a repeatable random number in [0, 1).
func hash1(i int64, seed uint32) float64 {
	h := uint32(i)*374761393 + seed*668265263
	h = (h ^ (h >> 13)) * 1274126177
	h ^= h >> 16
	return float64(h&0xffffff) / (1 << 24)
}
