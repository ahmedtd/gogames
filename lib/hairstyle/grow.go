package hairstyle

import (
	"fmt"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"slices"

	"github.com/ahmedtd/vmath/vec3"
)

// Body is what a style grows on: the skin at rest, with its UV layout,
// standing upright (+y up).
type Body struct {
	Verts   []vec3.T
	Faces   [][]int32 // polygons, counter-clockwise from outside
	FaceUVs [][]int32 // their UV indices
	UVs     [][2]float64
	// Head is the middle of the head: cards face away from it.
	Head vec3.T
}

// Grown is a style grown on a body: its guides at rest, and the cards on
// them.
type Grown struct {
	Guides []Guide
	// Rest holds every guide's points at rest, guide after guide.
	Rest []vec3.T
	Head vec3.T
	// Verts are the cards' vertices, each placed on its guides; Groups
	// draw them, one a colour.
	Verts  []Vertex
	Groups []Group
	Ties   []GrownTie
	// cutGuides marks the guides cut, while growing.
	cutGuides []bool
}

// Guide is one guide strand: Rest[First:First+N] are its points, Seg
// apart; its first two points are rooted (they move with the scalp at
// Root).
type Guide struct {
	Region   int
	First, N int
	Seg      float64
	Root     Anchor
	// Tie is the tie gathering the guide (Grown.Ties), or -1; TieAt its
	// point that passes through the tie's ring.
	Tie, TieAt int
	// Area is the guide's strands' cross-section, loosely packed (m²):
	// the room they take (volume.go). 0 takes none.
	Area float64
}

// GrownTie is a tie as grown: its ring's middle at rest, moving with the
// skin at Anchor (the point gathered at), its radius, how far down its
// strands it is past the gathered point, and its guides.
type GrownTie struct {
	Rest   vec3.T
	Anchor Anchor
	Radius float64
	Length float64
	Guides []int32
}

// Anchor is a point on the skin: a blend of three of its vertices.
type Anchor struct {
	V [3]int32
	W [3]float64
}

// Vertex is a card's vertex: at Seg+T along its guides G, blended by W
// (a weight of 0 for an absent guide), offset Across and Out in the
// blend's frame (Grown.Place).
type Vertex struct {
	G           [3]int32
	W           [3]float32
	Seg         int32
	T           float32
	Across, Out float32
	UV          [2]float32 // texture coordinates: u across, v root to tip
}

// Group is the cards of one colour, as figure.Topology draws a mesh: Src
// names each GPU vertex's card vertex; Polys are quads over card vertices
// (for normals), Indices triangles over GPU vertices.
type Group struct {
	Melanin [2]float64
	Src     []int32
	UVs     [][2]float32
	Polys   [][]int32
	Indices []uint32
}

// Growing's sizes (m).
const (
	// RenderSpacing is how far apart render strands' roots are, and
	// GuideSpacing guides'.
	RenderSpacing = 0.005
	GuideSpacing  = 0.015
	// MaxSeg is the longest a guide's segment may be.
	MaxSeg = 0.025
	// Lift is how far off the skin hair lies.
	Lift = 0.003
	// Rise is how far off the scalp a render strand may rise, at
	// random, over its first segment: the cards lie in layers.
	Rise = 0.008
	// CardWidth is a card's width.
	CardWidth = 0.01
)

const (
	// rootAngle is how steeply hair leaves the scalp, from along it.
	rootAngle = 10 * math.Pi / 180
	// Below the head's middle, the comb turns down: by downTurn of down
	// added to the way from the crown, downBelow (m) under the middle.
	downTurn  = 3
	downBelow = 0.05
	// minSegs is the fewest segments a guide has: short hair's are short,
	// so it can lie on the scalp's curve.
	minSegs = 4
	// clump draws a render strand's offset from its guides in towards
	// them, by this fraction at its tip.
	clump = 0.5
	// shorten is how much shorter than its region's length a render
	// strand may be, at random.
	shorten = 0.12
	// maskSize is the masks' resolution across the UV square.
	maskSize = 1024
	// settleSteps of settleDT settle the guides under gravity, damped.
	settleSteps = 120
	settleDT    = 1.0 / 60
	settleDamp  = 0.9
	gravity     = 9.81
)

// Grow grows the style on the body.
func Grow(s *Style, b *Body) (*Grown, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	sk := newSkin(b)
	crown, ok := sk.atUV(s.Crown)
	if !ok {
		return nil, fmt.Errorf("crown %v is on no face", s.Crown)
	}
	g := &Grown{Head: b.Head}
	// The ties' rings at rest: off the scalp at the point gathered at by
	// their radius, and hanging their length below it.
	type tieAt struct{ gather, ring vec3.T }
	ties := make([]tieAt, len(s.Ties))
	for ti, t := range s.Ties {
		at, ok := sk.rootAt(t.At)
		if !ok {
			return nil, fmt.Errorf("tie %d at %v is on no face", ti, t.At)
		}
		gather := vec3.AddVV(at.p, vec3.MulVS(at.n, t.Radius+Lift))
		ties[ti] = tieAt{gather: gather, ring: vec3.AddVV(gather, vec3.T{0, -t.Length, 0})}
		g.Ties = append(g.Ties, GrownTie{Rest: ties[ti].ring, Anchor: at.a, Radius: t.Radius, Length: t.Length})
	}
	type strand struct {
		region int
		root   root
		guides [3]int32
		w      [3]float64
	}
	var strands []strand
	masks := make([]mask, len(s.Regions))
	for ri := range s.Regions {
		masks[ri] = newMask(&s.Regions[ri])
	}
	sk.markScalp(masks)
	for ri := range s.Regions {
		reg := &s.Regions[ri]
		rng := rand.New(rand.NewPCG(seed(s.Name, ri)))
		roots := sk.sample(masks[ri], rng)
		if len(roots) == 0 {
			continue
		}
		// Guides: a Poisson-disc subset of the roots.
		first := len(g.Guides)
		hash := map[[3]int32][]int32{}
		key := func(p vec3.T) [3]int32 {
			return [3]int32{int32(math.Floor(p[0] / GuideSpacing)), int32(math.Floor(p[1] / GuideSpacing)), int32(math.Floor(p[2] / GuideSpacing))}
		}
		var groots []root
		for _, rt := range roots {
			k, far := key(rt.p), true
			for dx := int32(-1); dx <= 1 && far; dx++ {
				for dy := int32(-1); dy <= 1 && far; dy++ {
					for dz := int32(-1); dz <= 1 && far; dz++ {
						for _, o := range hash[[3]int32{k[0] + dx, k[1] + dy, k[2] + dz}] {
							if vec3.SubVV(groots[o].p, rt.p).Norm() < GuideSpacing {
								far = false
								break
							}
						}
					}
				}
			}
			if far {
				hash[k] = append(hash[k], int32(len(groots)))
				groots = append(groots, rt)
			}
		}
		nseg := max(minSegs, int(math.Ceil(reg.Length/MaxSeg)))
		seg := reg.Length / float64(nseg)
		ti := s.TieOf(ri)
		// Each guide's share of the region's scalp, by its roots'.
		area := reg.Volume * MaxFill * float64(len(roots)) * RenderSpacing * RenderSpacing / float64(len(groots))
		for _, rt := range groots {
			gd := Guide{Region: ri, First: len(g.Rest), N: nseg + 1, Seg: seg, Root: rt.a, Tie: -1, Area: area}
			if ti < 0 {
				g.Rest = append(g.Rest, sk.layout(rt, crown, seg, nseg)...)
			} else {
				pts, at := sk.layoutTied(rt, ties[ti].gather, ties[ti].ring, s.Ties[ti].Radius, seg, nseg)
				g.Rest = append(g.Rest, pts...)
				if at > 0 {
					gd.Tie, gd.TieAt = ti, at
					g.Ties[ti].Guides = append(g.Ties[ti].Guides, int32(len(g.Guides)))
				}
			}
			g.Guides = append(g.Guides, gd)
		}
		// Render strands: each on the three guides nearest its root.
		for _, rt := range roots {
			st := strand{region: ri, root: rt}
			var d [3]float64
			for k := range d {
				d[k], st.guides[k] = math.Inf(1), -1
			}
			for gi, gr := range groots {
				dd := vec3.SubVV(gr.p, rt.p).Norm()
				for k := range d {
					if dd < d[k] {
						copy(d[k+1:], d[k:2])
						copy(st.guides[k+1:], st.guides[k:2])
						d[k], st.guides[k] = dd, int32(first+gi)
						break
					}
				}
			}
			var sum float64
			for k := range d {
				if st.guides[k] >= 0 {
					st.w[k] = 1 / (d[k]*d[k] + 1e-6)
					sum += st.w[k]
				} else {
					st.guides[k] = st.guides[0]
				}
			}
			for k := range st.w {
				st.w[k] /= sum
			}
			strands = append(strands, st)
		}
	}
	sk.settle(g)
	// Cut, the shorter hair settles again.
	if cut := g.cut(s); slices.Contains(cut, true) {
		sk.settle(g)
		g.cutGuides = cut
	}
	normals := g.Normals(g.Rest, nil)
	// The cards.
	groups := map[[2]float64]int{}
	for _, st := range strands {
		reg := &s.Regions[st.region]
		gi, ok := groups[reg.Melanin]
		if !ok {
			gi = len(g.Groups)
			groups[reg.Melanin] = gi
			g.Groups = append(g.Groups, Group{Melanin: reg.Melanin})
		}
		grp := &g.Groups[gi]
		rng := rand.New(rand.NewPCG(uint64(st.root.a.V[0]), math.Float64bits(st.root.a.W[0])))
		gd := &g.Guides[st.guides[0]]
		segs := float64(gd.N - 1)
		end := segs * (1 - shorten*rng.Float64())
		if len(reg.Cuts) > 0 {
			// Cut hair ends at the cut, bluntly; its guides were cut
			// near it, or not at all.
			if u, ok := g.strandCut(normals, reg.Cuts, st.guides, st.w, sk.b.Head, segs); ok || g.anyCut(st.guides) {
				if !ok {
					u = segs
				}
				end = max(u-bluntCut*rng.Float64()/gd.Seg, min(segs, minCut/gd.Seg))
			}
		}
		var rows []float64
		for u := 0.0; u < end; u++ {
			rows = append(rows, u)
		}
		if end-rows[len(rows)-1] > 0.1 {
			rows = append(rows, end)
		} else {
			rows[len(rows)-1] = end
		}
		var w [3]float32
		for k := range w {
			w[k] = float32(st.w[k])
		}
		at := func(u float64) (int32, float32) {
			sg := min(int(u), gd.N-2)
			return int32(sg), float32(u - float64(sg))
		}
		// The root's offset from its guides' blend, in the blend's frame.
		lifted := vec3.AddVV(st.root.p, vec3.MulVS(st.root.n, Lift))
		c0, across0, out0 := g.frame(g.Rest, normals, st.guides, w, 0, 0)
		d := vec3.SubVV(lifted, c0)
		oa, on := vec3.IProd(d, across0), vec3.IProd(d, out0)
		flip := rng.IntN(2) == 1
		volume := Rise * rng.Float64()
		// A tied strand is gathered in to its ring at its guides' tied
		// point, and stays in the bundle past it.
		uTie, kTie := 0.0, 1.0
		if gd.Tie >= 0 {
			for k, gi := range st.guides {
				tg := &g.Guides[gi]
				if tg.Tie < 0 {
					uTie = 0
					break
				}
				uTie += st.w[k] * float64(tg.TieAt)
			}
			if off := math.Hypot(oa, on); uTie > 0 && off > 0 {
				kTie = min(1, tieFill*g.Ties[gd.Tie].Radius/off)
			}
		}
		base := int32(len(g.Verts))
		for ri, u := range rows {
			sg, t := at(u)
			k := 1 - clump*smooth(u/end)
			vol := volume * smooth(u)
			if uTie > 0 {
				f := smooth(u / uTie)
				k = 1 + (kTie-1)*f
				vol *= 1 - f
			}
			// Where its guides part, their blend cuts into the head: the
			// row is pushed back out of the skin.
			c, across, out := g.frame(g.Rest, normals, st.guides, w, sg, t)
			p := vec3.AddVV(vec3.AddVV(c, vec3.MulVS(across, k*oa)), vec3.MulVS(out, k*on+vol))
			push := vec3.SubVV(sk.collide(p), p)
			ra, ro := k*oa+vec3.IProd(push, across), k*on+vol+vec3.IProd(push, out)
			for side := range 2 {
				hw := CardWidth / 2
				if side == 0 {
					hw = -hw
				}
				tu := float32(side)
				if flip {
					tu = 1 - tu
				}
				vi := int32(len(g.Verts))
				g.Verts = append(g.Verts, Vertex{
					G: st.guides, W: w, Seg: sg, T: t,
					Across: float32(ra + hw), Out: float32(ro),
					UV: [2]float32{tu, float32(u / end)},
				})
				grp.Src = append(grp.Src, vi)
				grp.UVs = append(grp.UVs, [2]float32{tu, float32(u / end)})
			}
			if ri > 0 {
				l0, r0 := base+int32(2*(ri-1)), base+int32(2*(ri-1)+1)
				l1, r1 := l0+2, r0+2
				grp.Polys = append(grp.Polys, []int32{l0, r0, r1, l1})
				// GPU vertices are the group's, in order.
				q := uint32(len(grp.Src)) - 4
				grp.Indices = append(grp.Indices, q, q+1, q+3, q, q+3, q+2)
			}
		}
	}
	return g, nil
}

// tieFill is how far out in its ring a tied strand is, at most, as a
// fraction of its radius.
const tieFill = 0.8

// The cut: at least minCut (m) of hair is left, below a cut from the
// root; a cut strand ends up to bluntCut (m) short of it.
const (
	minCut   = 0.01
	bluntCut = 0.006
)

// cut cuts each guide of a region with cuts where, as it lies, it first
// passes below one: it keeps its points, closer together, along the
// part of it left. A tied guide is cut only past its tie, as a ponytail
// is, and is tied at the first point at least as far along as it was
// (the hair before it no shorter; settling again takes it into the
// ring). It reports which it cut.
func (g *Grown) cut(s *Style) []bool {
	cut := make([]bool, len(g.Guides))
	for gi := range g.Guides {
		gd := &g.Guides[gi]
		cuts := s.Regions[gd.Region].Cuts
		if len(cuts) == 0 {
			continue
		}
		pts := g.Rest[gd.First : gd.First+gd.N]
		full := gd.Seg * float64(gd.N-1)
		l, ok := cutAlong(pts, cuts, g.Head)
		if !ok {
			continue
		}
		tied, retie := 0.0, gd.Tie >= 0 && gd.TieAt > 1
		if retie {
			tied = float64(gd.TieAt) * gd.Seg
		}
		l = min(max(l, tied+minCut, minCut), full)
		if l >= full {
			continue
		}
		cut[gi] = true
		seg := l / float64(gd.N-1)
		if retie {
			gd.TieAt = min(gd.N-1, int(math.Ceil(tied/seg-1e-9)))
		}
		out := make([]vec3.T, gd.N)
		for j := range out {
			out[j] = along(pts, gd.Seg, float64(j)*seg)
		}
		copy(pts, out)
		gd.Seg = seg
	}
	return cut
}

// cutAlong is how far along polyline pts it first passes below one of
// cuts, if it does.
func cutAlong(pts []vec3.T, cuts []Cut, head vec3.T) (float64, bool) {
	below := func(p vec3.T) float64 {
		d := math.Inf(1)
		for _, c := range cuts {
			d = min(d, c.Above(head, p))
		}
		return d
	}
	var l float64
	prev := below(pts[0])
	if prev < 0 {
		return 0, true
	}
	for j := 1; j < len(pts); j++ {
		seg := vec3.SubVV(pts[j], pts[j-1]).Norm()
		d := below(pts[j])
		if d < 0 {
			return l + seg*prev/(prev-d), true
		}
		l += seg
		prev = d
	}
	return l, false
}

// along is the point l along polyline pts of segments seg long.
func along(pts []vec3.T, seg, l float64) vec3.T {
	j := min(int(l/seg), len(pts)-2)
	t := min(l/seg-float64(j), 1)
	return vec3.AddVV(pts[j], vec3.MulVS(vec3.SubVV(pts[j+1], pts[j]), t))
}

// anyCut reports whether any of guides was cut.
func (g *Grown) anyCut(guides [3]int32) bool {
	for _, gi := range guides {
		if g.cutGuides != nil && g.cutGuides[gi] {
			return true
		}
	}
	return false
}

// strandCut is where (in guide segments) the blend of guides by w first
// passes below one of cuts, if it does within segs.
func (g *Grown) strandCut(normals []vec3.T, cuts []Cut, guides [3]int32, w [3]float64, head vec3.T, segs float64) (float64, bool) {
	var wf [3]float32
	for k := range w {
		wf[k] = float32(w[k])
	}
	const steps = 4 // a segment
	n := int(segs * steps)
	pts := make([]vec3.T, n+1)
	for i := range pts {
		u := min(float64(i)/steps, segs)
		sg := min(int(u), int(segs)-1)
		pts[i], _, _ = g.frame(g.Rest, normals, guides, wf, int32(sg), float32(u-float64(sg)))
	}
	// cutAlong measures in meters; here, steps a segment.
	var l float64
	lens := make([]float64, len(pts))
	for i := 1; i < len(pts); i++ {
		l += vec3.SubVV(pts[i], pts[i-1]).Norm()
		lens[i] = l
	}
	at, ok := cutAlong(pts, cuts, head)
	if !ok {
		return 0, false
	}
	for i := 1; i < len(pts); i++ {
		if lens[i] >= at {
			f := (at - lens[i-1]) / max(lens[i]-lens[i-1], 1e-12)
			return (float64(i-1) + f) / steps, true
		}
	}
	return segs, true
}

// seed is a region's random seed: the same style grows the same hair.
func seed(name string, region int) (uint64, uint64) {
	h := fnv.New64a()
	h.Write([]byte(name))
	return h.Sum64(), uint64(region)
}

func smooth(x float64) float64 {
	x = min(max(x, 0), 1)
	return x * x * (3 - 2*x)
}

// frame is the blend of guides G by w at seg+t: its point, and its
// across and out directions (Place).
func (g *Grown) frame(pts, normals []vec3.T, guides [3]int32, w [3]float32, seg int32, t float32) (c, across, out vec3.T) {
	var tan, n vec3.T
	for k, gi := range guides {
		if w[k] == 0 {
			continue
		}
		i := g.Guides[gi].First + int(seg)
		p0, p1 := pts[i], pts[i+1]
		wk, tk := float64(w[k]), float64(t)
		c = vec3.AddVV(c, vec3.MulVS(vec3.AddVV(p0, vec3.MulVS(vec3.SubVV(p1, p0), tk)), wk))
		tan = vec3.AddVV(tan, vec3.MulVS(vec3.SubVV(p1, p0), wk))
		n = vec3.AddVV(n, vec3.MulVS(vec3.AddVV(normals[i], vec3.MulVS(vec3.SubVV(normals[i+1], normals[i]), tk)), wk))
	}
	across = unitOr(vec3.CProd(tan, n), vec3.T{1, 0, 0})
	out = unitOr(vec3.CProd(across, tan), vec3.T{0, 0, -1})
	return c, across, out
}

// Place puts the cards' vertices on guide points pts with normals
// (Normals), into out (made if short).
func (g *Grown) Place(pts, normals []vec3.T, out []vec3.T) []vec3.T {
	if len(out) < len(g.Verts) {
		out = make([]vec3.T, len(g.Verts))
	}
	out = out[:len(g.Verts)]
	for i := range g.Verts {
		v := &g.Verts[i]
		c, across, o := g.frame(pts, normals, v.G, v.W, v.Seg, v.T)
		out[i] = vec3.AddVV(vec3.AddVV(c, vec3.MulVS(across, float64(v.Across))), vec3.MulVS(o, float64(v.Out)))
	}
	return out
}

// Normals are the guides' points' out directions, for Place: away from
// the head, square to the strand, into out (made if short).
func (g *Grown) Normals(pts []vec3.T, out []vec3.T) []vec3.T {
	return Normals(g.Guides, pts, g.Head, out)
}

// Normals are guides' points' out directions with the head's middle at
// head (Grown.Normals).
func Normals(guides []Guide, pts []vec3.T, head vec3.T, out []vec3.T) []vec3.T {
	if len(out) < len(pts) {
		out = make([]vec3.T, len(pts))
	}
	out = out[:len(pts)]
	for _, gd := range guides {
		for j := range gd.N {
			i := gd.First + j
			a, b := gd.First+max(j-1, 0), gd.First+min(j+1, gd.N-1)
			t := unitOr(vec3.SubVV(pts[b], pts[a]), vec3.T{0, -1, 0})
			d := vec3.SubVV(pts[i], head)
			out[i] = unitOr(vec3.SubVV(d, vec3.MulVS(t, vec3.IProd(d, t))), vec3.T{0, 0, -1})
		}
	}
	return out
}

func unitOr(v, or vec3.T) vec3.T {
	if l := v.Norm(); l > 1e-12 {
		return vec3.MulVS(v, 1/l)
	}
	return or
}

// mask is a region's paint, rasterized in UV (row 0 at v = 0).
type mask []bool

func newMask(r *Region) mask {
	m := make(mask, maskSize*maskSize)
	for _, s := range r.Strokes {
		m.paint(s, !s.Erase)
	}
	return m
}

func (m mask) paint(s Stroke, on bool) {
	pts := s.Points
	if len(pts) == 1 {
		pts = [][2]float64{pts[0], pts[0]}
	}
	for k := 0; k+1 < len(pts); k++ {
		a, b := pts[k], pts[k+1]
		x0 := int(math.Floor((min(a[0], b[0]) - s.Radius) * maskSize))
		x1 := int(math.Ceil((max(a[0], b[0]) + s.Radius) * maskSize))
		y0 := int(math.Floor((min(a[1], b[1]) - s.Radius) * maskSize))
		y1 := int(math.Ceil((max(a[1], b[1]) + s.Radius) * maskSize))
		for y := max(y0, 0); y <= min(y1, maskSize-1); y++ {
			for x := max(x0, 0); x <= min(x1, maskSize-1); x++ {
				p := [2]float64{(float64(x) + 0.5) / maskSize, (float64(y) + 0.5) / maskSize}
				if segDist(p, a, b) <= s.Radius {
					m[y*maskSize+x] = on
				}
			}
		}
	}
}

func (m mask) at(uv [2]float64) bool {
	x := min(max(int(uv[0]*maskSize), 0), maskSize-1)
	y := min(max(int(uv[1]*maskSize), 0), maskSize-1)
	return m[y*maskSize+x]
}

func segDist(p, a, b [2]float64) float64 {
	d := [2]float64{b[0] - a[0], b[1] - a[1]}
	l2 := d[0]*d[0] + d[1]*d[1]
	t := 0.0
	if l2 > 0 {
		t = min(max(((p[0]-a[0])*d[0]+(p[1]-a[1])*d[1])/l2, 0), 1)
	}
	return math.Hypot(p[0]-a[0]-t*d[0], p[1]-a[1]-t*d[1])
}

// skin is the body as growing uses it: triangles with UVs, vertex
// normals, and a hash of the vertices for finding the nearest.
type skin struct {
	b       *Body
	tris    [][3]int32
	triUVs  [][3]int32
	normals []vec3.T
	// The vertices by cell of a grid of skinCell over their bounds: those
	// of cell c are cellVerts[cellStart[c]:cellStart[c+1]].
	lo                   vec3.T
	dims                 [3]int32
	cellStart, cellVerts []int32
	// scalp marks the vertices under the style's paint: hair lies along
	// them, held by friction.
	scalp []bool
}

// skinCell is the vertex hash's cell size (m), and skinReach how far from
// the nearest vertex a point may be and still collide with the skin.
const (
	skinCell  = 0.02
	skinReach = 0.03
)

func newSkin(b *Body) *skin {
	s := &skin{b: b, normals: make([]vec3.T, len(b.Verts))}
	for fi, f := range b.Faces {
		fu := b.FaceUVs[fi]
		for k := 1; k+1 < len(f); k++ {
			t := [3]int32{f[0], f[k], f[k+1]}
			s.tris = append(s.tris, t)
			s.triUVs = append(s.triUVs, [3]int32{fu[0], fu[k], fu[k+1]})
			n := vec3.CProd(vec3.SubVV(b.Verts[t[1]], b.Verts[t[0]]), vec3.SubVV(b.Verts[t[2]], b.Verts[t[0]]))
			for _, v := range t {
				s.normals[v] = vec3.AddVV(s.normals[v], n)
			}
		}
	}
	hi := vec3.T{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	s.lo = vec3.T{math.Inf(1), math.Inf(1), math.Inf(1)}
	for i, p := range b.Verts {
		s.normals[i] = unitOr(s.normals[i], vec3.T{0, 1, 0})
		for k := range 3 {
			s.lo[k], hi[k] = min(s.lo[k], p[k]), max(hi[k], p[k])
		}
	}
	for k := range 3 {
		s.dims[k] = int32((hi[k]-s.lo[k])/skinCell) + 1
	}
	cells := make([]int32, len(b.Verts))
	s.cellStart = make([]int32, int(s.dims[0]*s.dims[1]*s.dims[2])+1)
	for i, p := range b.Verts {
		c, _ := s.cell(p)
		cells[i] = c
		s.cellStart[c+1]++
	}
	for c := 1; c < len(s.cellStart); c++ {
		s.cellStart[c] += s.cellStart[c-1]
	}
	s.cellVerts = make([]int32, len(b.Verts))
	fill := append([]int32(nil), s.cellStart[:len(s.cellStart)-1]...)
	for i, c := range cells {
		s.cellVerts[fill[c]] = int32(i)
		fill[c]++
	}
	return s
}

// cell is the grid cell p is in, and its coordinates (which may be
// outside the grid).
func (s *skin) cell(p vec3.T) (int32, [3]int32) {
	var k [3]int32
	for i := range 3 {
		k[i] = int32(math.Floor((p[i] - s.lo[i]) / skinCell))
	}
	return (k[2]*s.dims[1]+k[1])*s.dims[0] + k[0], k
}

// markScalp marks the vertices a mask covers at any of their UVs.
func (s *skin) markScalp(masks []mask) {
	s.scalp = make([]bool, len(s.b.Verts))
	for ti, t := range s.tris {
		for k, v := range t {
			uv := s.b.UVs[s.triUVs[ti][k]]
			for _, m := range masks {
				if m.at(uv) {
					s.scalp[v] = true
				}
			}
		}
	}
}

// nearest is the skin vertex nearest p, within skinReach, or -1.
func (s *skin) nearest(p vec3.T) int32 {
	_, k := s.cell(p)
	best, bd := int32(-1), skinReach*skinReach
	for z := max(k[2]-1, 0); z <= min(k[2]+1, s.dims[2]-1); z++ {
		for y := max(k[1]-1, 0); y <= min(k[1]+1, s.dims[1]-1); y++ {
			for x := max(k[0]-1, 0); x <= min(k[0]+1, s.dims[0]-1); x++ {
				c := (z*s.dims[1]+y)*s.dims[0] + x
				for _, v := range s.cellVerts[s.cellStart[c]:s.cellStart[c+1]] {
					d := vec3.SubVV(p, s.b.Verts[v])
					if dd := vec3.IProd(d, d); dd < bd {
						best, bd = v, dd
					}
				}
			}
		}
	}
	return best
}

// collide pushes p out to Lift off the skin, if it is near it and
// below that: off the tangent plane of its nearest vertex.
func (s *skin) collide(p vec3.T) vec3.T {
	p, _ = s.collideTouch(p)
	return p
}

// collideTouch is collide, and whether p then rests on the scalp: within
// touchSlack of Lift off it.
func (s *skin) collideTouch(p vec3.T) (vec3.T, bool) {
	v := s.nearest(p)
	if v < 0 {
		return p, false
	}
	n := s.normals[v]
	d := vec3.IProd(vec3.SubVV(p, s.b.Verts[v]), n)
	if d < Lift {
		p, d = vec3.AddVV(p, vec3.MulVS(n, Lift-d)), Lift
	}
	return p, s.scalp[v] && d < Lift+touchSlack
}

// touching reports whether p rests on the scalp: within touchSlack of
// Lift off it.
func (s *skin) touching(p vec3.T) bool {
	v := s.nearest(p)
	return v >= 0 && s.scalp[v] && vec3.IProd(vec3.SubVV(p, s.b.Verts[v]), s.normals[v]) < Lift+touchSlack
}

// touchSlack is how far past Lift off the skin hair still rests on it.
const touchSlack = 0.002

// root is a strand's root: where on the skin, and its place and normal.
type root struct {
	a    Anchor
	p, n vec3.T
}

// atUV is the point of the skin at UV uv: on the triangle it is in, or
// the nearest within uvSlack (a point on the edge of the layout, rounded
// off it).
func (s *skin) atUV(uv [2]float64) (vec3.T, bool) {
	r, ok := s.rootAt(uv)
	return r.p, ok
}

// rootAt is atUV as a root: its anchor, place and normal.
func (s *skin) rootAt(uv [2]float64) (root, bool) {
	best, out := -1, uvSlack
	var bu, bv float64
	for ti, t := range s.triUVs {
		a, b, c := s.b.UVs[t[0]], s.b.UVs[t[1]], s.b.UVs[t[2]]
		det := (b[0]-a[0])*(c[1]-a[1]) - (c[0]-a[0])*(b[1]-a[1])
		if det == 0 {
			continue
		}
		u := ((uv[0]-a[0])*(c[1]-a[1]) - (c[0]-a[0])*(uv[1]-a[1])) / det
		v := ((b[0]-a[0])*(uv[1]-a[1]) - (uv[0]-a[0])*(b[1]-a[1])) / det
		if o := max(-u, -v, u+v-1); o < out {
			best, out, bu, bv = ti, o, u, v
		}
	}
	if best < 0 {
		return root{}, false
	}
	bu, bv = max(bu, 0), max(bv, 0)
	if sum := bu + bv; sum > 1 {
		bu, bv = bu/sum, bv/sum
	}
	vs := s.tris[best]
	w := [3]float64{1 - bu - bv, bu, bv}
	var p, n vec3.T
	for k, v := range vs {
		p = vec3.AddVV(p, vec3.MulVS(s.b.Verts[v], w[k]))
		n = vec3.AddVV(n, vec3.MulVS(s.normals[v], w[k]))
	}
	return root{a: Anchor{V: vs, W: w}, p: p, n: unitOr(n, vec3.T{0, 1, 0})}, true
}

// uvSlack is how far outside a triangle, in its barycentric coordinates,
// atUV still takes a point to be on it.
const uvSlack = 0.2

// sample scatters roots RenderSpacing apart, on average, where m is
// painted.
func (s *skin) sample(m mask, rng *rand.Rand) []root {
	density := 1 / (RenderSpacing * RenderSpacing)
	var out []root
	for ti, t := range s.tris {
		uvs := s.triUVs[ti]
		a, b, c := s.b.UVs[uvs[0]], s.b.UVs[uvs[1]], s.b.UVs[uvs[2]]
		// Skip triangles with no paint at their corners or middle: the
		// strokes are far wider than a triangle.
		mid := [2]float64{(a[0] + b[0] + c[0]) / 3, (a[1] + b[1] + c[1]) / 3}
		if !m.at(a) && !m.at(b) && !m.at(c) && !m.at(mid) {
			continue
		}
		p0, p1, p2 := s.b.Verts[t[0]], s.b.Verts[t[1]], s.b.Verts[t[2]]
		cr := vec3.CProd(vec3.SubVV(p1, p0), vec3.SubVV(p2, p0))
		area := cr.Norm() / 2
		n := int(area*density + rng.Float64())
		for range n {
			u, v := rng.Float64(), rng.Float64()
			if u+v > 1 {
				u, v = 1-u, 1-v
			}
			w := [3]float64{1 - u - v, u, v}
			uv := [2]float64{w[0]*a[0] + w[1]*b[0] + w[2]*c[0], w[0]*a[1] + w[1]*b[1] + w[2]*c[1]}
			if !m.at(uv) {
				continue
			}
			p := vec3.AddVV(vec3.AddVV(vec3.MulVS(p0, w[0]), vec3.MulVS(p1, w[1])), vec3.MulVS(p2, w[2]))
			nn := vec3.AddVV(vec3.AddVV(vec3.MulVS(s.normals[t[0]], w[0]), vec3.MulVS(s.normals[t[1]], w[1])), vec3.MulVS(s.normals[t[2]], w[2]))
			out = append(out, root{a: Anchor{V: t, W: w}, p: p, n: unitOr(nn, unitOr(cr, vec3.T{0, 1, 0}))})
		}
	}
	return out
}

// layout lays a guide's points from its root along the scalp, away from
// the crown: lifted off the skin while it is over the scalp, then on,
// turning down.
func (s *skin) layout(rt root, crown vec3.T, seg float64, nseg int) []vec3.T {
	n := rt.n
	// Away from the crown, turning to down below the head's middle: the
	// nape's hair grows down, whatever the crown.
	away := unitOr(vec3.SubVV(rt.p, crown), vec3.T{})
	below := s.b.Head[1] - rt.p[1]
	away = vec3.AddVV(away, vec3.T{0, -downTurn * smooth(below/downBelow), 0})
	comb := vec3.SubVV(away, vec3.MulVS(n, vec3.IProd(away, n)))
	if comb.Norm() < 0.05 {
		down := vec3.T{0, -1, 0}
		comb = vec3.SubVV(down, vec3.MulVS(n, vec3.IProd(down, n)))
	}
	comb = unitOr(comb, vec3.T{0, -1, 0})
	pts := make([]vec3.T, 0, nseg+1)
	p := vec3.AddVV(rt.p, vec3.MulVS(n, Lift))
	pts = append(pts, p)
	d := vec3.AddVV(vec3.MulVS(comb, math.Cos(rootAngle)), vec3.MulVS(n, math.Sin(rootAngle)))
	p = vec3.AddVV(p, vec3.MulVS(d, seg))
	pts = append(pts, p)
	for len(pts) <= nseg {
		x := vec3.AddVV(p, vec3.MulVS(d, seg))
		if v := s.nearest(x); v >= 0 && s.scalp[v] {
			// Along the skin: onto the plane Lift off it.
			nv := s.normals[v]
			x = vec3.SubVV(x, vec3.MulVS(nv, vec3.IProd(vec3.SubVV(x, s.b.Verts[v]), nv)-Lift))
		} else {
			d = unitOr(vec3.AddVV(d, vec3.T{0, -1, 0}), vec3.T{0, -1, 0})
			x = vec3.AddVV(p, vec3.MulVS(d, seg))
		}
		d = unitOr(vec3.SubVV(x, p), d)
		p = vec3.AddVV(p, vec3.MulVS(d, seg))
		pts = append(pts, p)
	}
	return pts
}

// layoutTied lays a tied guide's points from its root along the scalp
// towards the point gathered at, then straight to the tie's ring and
// down from it. at is the point at the ring (0: the guide is too short
// to reach it; 1: it is rooted under the ring).
func (s *skin) layoutTied(rt root, gather, ring vec3.T, radius, seg float64, nseg int) ([]vec3.T, int) {
	n := rt.n
	along := func(p, to, n vec3.T) vec3.T {
		d := vec3.SubVV(to, p)
		return unitOr(vec3.SubVV(d, vec3.MulVS(n, vec3.IProd(d, n))), vec3.T{0, -1, 0})
	}
	pts := make([]vec3.T, 0, nseg+1)
	p := vec3.AddVV(rt.p, vec3.MulVS(n, Lift))
	pts = append(pts, p)
	d := along(p, gather, n)
	p = vec3.AddVV(p, vec3.MulVS(vec3.AddVV(vec3.MulVS(d, math.Cos(rootAngle)), vec3.MulVS(n, math.Sin(rootAngle))), seg))
	pts = append(pts, p)
	at, phase := 0, 0
	switch {
	case vec3.SubVV(p, ring).Norm() <= radius:
		// Rooted under the ring: gathered at its root's end.
		at, phase = 1, 2
	case vec3.SubVV(p, gather).Norm() < radius+seg:
		phase = 1
	}
	for len(pts) <= nseg {
		var x vec3.T
		switch phase {
		case 0: // along the scalp to the point gathered at
			v := s.nearest(p)
			nv := vec3.T{0, 1, 0}
			if v >= 0 {
				nv = s.normals[v]
			}
			x = vec3.AddVV(p, vec3.MulVS(along(p, gather, nv), seg))
			if v := s.nearest(x); v >= 0 {
				// Onto the plane Lift off the skin: steps along a tangent
				// plane rise off a convex scalp.
				nv := s.normals[v]
				x = vec3.SubVV(x, vec3.MulVS(nv, vec3.IProd(vec3.SubVV(x, s.b.Verts[v]), nv)-Lift))
			}
			x = vec3.AddVV(p, vec3.MulVS(unitOr(vec3.SubVV(x, p), d), seg))
			if vec3.SubVV(x, gather).Norm() < radius+seg/2 {
				phase = 1
			}
		case 1: // to the ring
			x = vec3.AddVV(p, vec3.MulVS(unitOr(vec3.SubVV(ring, p), vec3.T{0, -1, 0}), seg))
			if vec3.SubVV(x, ring).Norm() < seg/2 || vec3.SubVV(ring, p).Norm() < seg {
				at, phase = len(pts), 2
			}
		default: // down from it
			x = vec3.AddVV(p, vec3.T{0, -seg, 0})
		}
		d = unitOr(vec3.SubVV(x, p), d)
		p = x
		pts = append(pts, p)
	}
	return pts, at
}

// InRing is where a tied point at p is taken to: within radius of the
// ring's middle c.
func InRing(p, c vec3.T, radius float64) vec3.T {
	d := vec3.SubVV(p, c)
	if l := d.Norm(); l > radius {
		return vec3.AddVV(c, vec3.MulVS(d, radius/l))
	}
	return p
}

// Reach takes point k of guide x (points seg apart, the first two
// rooted) into the ring of the given radius about c, the points between
// following (FABRIK, from the ring back and from the root out, twice: the
// root's end holds, and the point is put back in the ring each way), and
// the points past k after it. A guide tied at its root's end (k < 2) is
// held there by its root.
func Reach(x []vec3.T, k int, seg float64, c vec3.T, radius float64) {
	if k < 2 {
		return
	}
	for range 2 {
		x[k] = InRing(x[k], c, radius)
		for j := k - 1; j >= 2; j-- {
			x[j] = vec3.AddVV(x[j+1], vec3.MulVS(unitOr(vec3.SubVV(x[j], x[j+1]), vec3.T{0, 1, 0}), seg))
		}
		for j := 2; j <= k; j++ {
			x[j] = vec3.AddVV(x[j-1], vec3.MulVS(unitOr(vec3.SubVV(x[j], x[j-1]), vec3.T{0, -1, 0}), seg))
		}
	}
	for j := k + 1; j < len(x); j++ {
		x[j] = vec3.AddVV(x[j-1], vec3.MulVS(unitOr(vec3.SubVV(x[j], x[j-1]), vec3.T{0, -1, 0}), seg))
	}
}

// settle lets the guides hang under gravity from their rooted first two
// points, against the skin, damped to rest, taking their room (volume.go).
// Hair lying on the skin stays where it was laid, as friction holds it:
// only what hangs off falls, or what crowded hair pushes off.
func (s *skin) settle(g *Grown) {
	prev := slices.Clone(g.Rest)
	x := g.Rest
	// A tied guide's tail, past its ring, hangs from it: it never lies.
	hangs := func(gd *Guide, j int) bool { return gd.Tie >= 0 && j >= gd.TieAt }
	lying := make([]bool, len(x))
	for _, gd := range g.Guides {
		for j := range gd.N {
			lying[gd.First+j] = !hangs(&gd, j) && s.touching(x[gd.First+j])
		}
	}
	fall := vec3.T{0, -gravity * settleDT * settleDT, 0}
	vg := volGrid{solidAt: func(p vec3.T) float64 {
		v := s.nearest(p)
		if v < 0 {
			return math.Inf(1)
		}
		return vec3.IProd(vec3.SubVV(p, s.b.Verts[v]), s.normals[v])
	}}
	vol, move := g.volumes()
	for range settleSteps {
		for _, gd := range g.Guides {
			for j := 2; j < gd.N; j++ {
				i := gd.First + j
				if lying[i] {
					prev[i] = x[i]
					continue
				}
				v := vec3.MulVS(vec3.SubVV(x[i], prev[i]), settleDamp)
				prev[i] = x[i]
				x[i] = vec3.AddVV(vec3.AddVV(x[i], v), fall)
			}
			// Follow the leader: each point back to its segment's length
			// from the one before, then off the skin.
			for j := 2; j < gd.N; j++ {
				i := gd.First + j
				p := vec3.AddVV(x[i-1], vec3.MulVS(unitOr(vec3.SubVV(x[i], x[i-1]), vec3.T{0, -1, 0}), gd.Seg))
				x[i], lying[i] = s.collideTouch(p)
				lying[i] = lying[i] && !hangs(&gd, j)
			}
			// Through its tie's ring, which stays where it was put.
			if gd.Tie >= 0 {
				t := &g.Ties[gd.Tie]
				Reach(x[gd.First:gd.First+gd.N], gd.TieAt, gd.Seg, t.Rest, t.Radius)
				for j := 2; j < gd.N; j++ {
					x[gd.First+j] = s.collide(x[gd.First+j])
				}
			}
		}
		// The hair's room: pushed out of crowded hair, its speed kept.
		vg.build(x, vol)
		for i := range x {
			if !move[i] {
				continue
			}
			if d := vg.push(x[i]); d != (vec3.T{}) {
				v := unpushed(vec3.SubVV(x[i], prev[i]), d)
				x[i] = vec3.AddVV(x[i], d)
				prev[i] = vec3.SubVV(x[i], v)
				lying[i] = lying[i] && s.touching(x[i])
			}
		}
	}
	// The skin push may stretch a segment a little: lengths last (and a
	// tied guide through its ring).
	for _, gd := range g.Guides {
		if gd.Tie >= 0 && gd.TieAt > 1 {
			t := &g.Ties[gd.Tie]
			Reach(x[gd.First:gd.First+gd.N], gd.TieAt, gd.Seg, t.Rest, t.Radius)
			continue
		}
		for j := 2; j < gd.N; j++ {
			i := gd.First + j
			x[i] = vec3.AddVV(x[i-1], vec3.MulVS(unitOr(vec3.SubVV(x[i], x[i-1]), vec3.T{0, -1, 0}), gd.Seg))
		}
	}
}
