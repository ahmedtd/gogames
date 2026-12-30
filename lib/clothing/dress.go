package clothing

import (
	"math"
	"slices"

	"github.com/ahmedtd/vmath/vec3"
)

// Part kinds besides material names.
const (
	Thread = "thread" // stitches
	Metal  = "metal"  // rivets, brads and eyelets
	Hole   = "hole"   // the dark inside of an eyelet
)

// Point is a point on a fitted garment: a weighted sum of garment
// vertices, moved Lift meters out along the garment's normal there. Just
// past a garment's edge the weights extrapolate, and some are negative.
//
// Off moves it along the surface, in meters, in a frame of the garment
// triangle V as fitted: along its edge V[0]-V[1], and across it. Rigid
// parts (decorations) use it, so they keep their shape on every body,
// where points placed by UV stretch with the skin. If Frame's vertices
// differ, the frame is along Frame[0]-Frame[1] instead; with Mix set, it
// turns that far towards Frame2[0]-Frame2[1], so a run of points can
// turn smoothly between frames. A point with a frame lifts along the
// mean of its own normal and its frame vertices'.
//
// V2 and W2 add more vertices to the sum: a lacing's span blends the
// points at its two eyelets, which may be in different triangles.
type Point struct {
	V      [3]int32
	W      [3]float64
	V2     [3]int32
	W2     [3]float64
	Lift   float64
	Off    [2]float64
	Frame  [2]int32
	Frame2 [2]int32
	Mix    float64
}

// DressPart is one mesh drawn for a garment. Its topology is fixed; Place
// puts it on the garment as fitted, so it follows relaxation, morphs and
// posing.
type DressPart struct {
	// Kind is a material kind, a trim kind, a lacing kind, Thread, Metal
	// or Hole.
	Kind string
	// Color is linear RGB.
	Color  [3]float64
	Points []Point
	// Faces index Points, FaceUVs index UVs.
	Faces   [][3]int32
	FaceUVs [][3]int32
	UVs     [][2]float64
}

// Dressing is everything drawn for a garment: each geometry material
// (extruded if it is thick, with its seam ridges), then the thread of each
// material's stitches, then each trim, then the decorations by kind and
// the eyelets' holes, then each lacing. Drapes are drawn on their own
// (DrapeRig).
type Dressing struct {
	Parts []DressPart
	// Drapes are the garment's drapes, one rig for each run of edges.
	Drapes []DrapeRig
	// Skipped counts decorations that are not on the garment or are of an
	// unknown kind, lacing spans with an end off the garment, and drape
	// runs too short or of a material that can't be draped.
	Skipped int
	// Lift is how far gathers move each garment vertex out (Displace),
	// or nil.
	Lift []float64

	g   *Garment
	adj [][]int32 // garment vertex neighbours, for Normals
}

// liftSmoothing is how many passes smooth the normals Points are lifted
// along: offset along the raw normals, a thick material folds over itself
// in hollows tighter than its thickness (the navel).
const liftSmoothing = 4

// Normals returns the normals to Place the parts with on the garment
// vertices verts: the garment's normals, smoothed.
func (d *Dressing) Normals(verts []vec3.T) []vec3.T {
	n := d.g.Normals(verts)
	tmp := make([]vec3.T, len(n))
	for range liftSmoothing {
		for v := range n {
			c := n[v]
			for _, w := range d.adj[v] {
				c = vec3.AddVV(c, n[w])
			}
			tmp[v] = vec3.Normalize(c)
		}
		n, tmp = tmp, n
	}
	return n
}

// DecorSpec is the look of a decoration kind.
type DecorSpec struct {
	Color [3]float64 // linear RGB
	// Profile is the head's cross-section, outside in: (radius, height)
	// as fractions of the diameter. The last has radius 0, the top, or
	// Hole, the radius of a hole through it.
	Profile [][2]float64
	Hole    float64
}

var decorations = map[string]DecorSpec{
	// A rivet is a brass dome.
	"rivet": {Color: [3]float64{0.55, 0.37, 0.12}, Profile: domeProfile(0, 0.5, 0.3)},
	// A brad is a nickel head with a flat rim and a low dome.
	"brad": {Color: [3]float64{0.5, 0.5, 0.52}, Profile: append([][2]float64{{0.5, 0}, {0.5, 0.06}}, domeProfile(0.07, 0.38, 0.12)...)},
	// An eyelet is a brass ring with a rolled lip, around a hole lacing
	// goes through.
	Eyelet: {Color: [3]float64{0.55, 0.37, 0.12}, Hole: 0.25,
		Profile: [][2]float64{{0.5, 0}, {0.48, 0.05}, {0.43, 0.09}, {0.36, 0.1}, {0.3, 0.08}, {0.26, 0.04}, {0.25, 0}}},
}

// Decoration kinds.
const (
	Rivet  = "rivet"
	Brad   = "brad"
	Eyelet = "eyelet"
)

// DecorKinds lists the decoration kinds, in the editor's order.
var DecorKinds = []string{Rivet, Brad, Eyelet}

// holeColor is the inside of an eyelet: what shows through it, in shade.
var holeColor = [3]float64{0.03, 0.025, 0.02}

// Decor returns the spec of a decoration kind.
func Decor(kind string) (DecorSpec, bool) {
	d, ok := decorations[kind]
	return d, ok
}

// domeProfile is a quarter ellipse of radius r and height h standing at
// height base.
func domeProfile(base, r, h float64) [][2]float64 {
	var out [][2]float64
	for _, a := range []float64{0, 0.3, 0.6, 0.9, 1.2} {
		out = append(out, [2]float64{r * math.Cos(a), base + h*math.Sin(a)})
	}
	return append(out, [2]float64{0, base + h})
}

const (
	// decorSegments is the number of sides of a decoration's head.
	decorSegments = 16
	// ridgeStep is the spacing, in meters, of a seam ridge's samples.
	ridgeStep = 0.002
	// arcStep is the UV step, about 0.3 mm, in which stitched lines are
	// measured.
	arcStep = 2e-4
	// layerGap lifts geometry laid on the cloth, in meters, so it draws
	// over it.
	layerGap = 0.0001
	// sideNudge is how far, in UV, a point on a stitched edge moves to one
	// side to find the cloth there: past where conform may have snapped
	// the edge (snapDist).
	sideNudge = 2 * snapDist
	// ridgeCrease is how far, in meters, a ridge's crest stays from its
	// seam, so it is surely on its own side.
	ridgeCrease = 0.00025
	// uvPerMeter is about the body's texel density, for the length of
	// stitches off the skin.
	uvPerMeter = 0.62
)

// UVPerMeter is about the body's UV density on an adult: UV units per
// meter of skin. A drape's panel UVs, in meters, times it are at body
// UV's scale.
const UVPerMeter = uvPerMeter

// Place returns the part's points on the garment vertices verts, whose
// normals (Dressing.Normals) are normals.
func (p *DressPart) Place(verts, normals []vec3.T) []vec3.T {
	out := make([]vec3.T, len(p.Points))
	for i, q := range p.Points {
		var x, n vec3.T
		for k, v := range q.V {
			if w := q.W[k]; w != 0 {
				x = vec3.AddVV(x, vec3.MulVS(verts[v], w))
				n = vec3.AddVV(n, vec3.MulVS(normals[v], w))
			}
		}
		for k, v := range q.V2 {
			if w := q.W2[k]; w != 0 {
				x = vec3.AddVV(x, vec3.MulVS(verts[v], w))
				n = vec3.AddVV(n, vec3.MulVS(normals[v], w))
			}
		}
		if q.Frame[0] != q.Frame[1] {
			// A frame's vertices are spread along a hem: their normals
			// are steadier than those of the slivers a cut leaves on it,
			// but tilted where it curves, so the two are averaged.
			f := vec3.AddVV(normals[q.Frame[0]], normals[q.Frame[1]])
			if q.Mix > 0 {
				f2 := vec3.AddVV(normals[q.Frame2[0]], normals[q.Frame2[1]])
				f = vec3.AddVV(vec3.MulVS(f, 1-q.Mix), vec3.MulVS(f2, q.Mix))
			}
			n = vec3.AddVV(vec3.Normalize(n), vec3.Normalize(f))
		}
		if l := n.Norm(); l > 0 {
			n = vec3.MulVS(n, 1/l)
		}
		x = vec3.AddVV(x, vec3.MulVS(n, q.Lift))
		if q.Off != [2]float64{} {
			e1 := vec3.SubVV(verts[q.V[1]], verts[q.V[0]])
			if q.Frame[0] != q.Frame[1] {
				e1 = vec3.SubVV(verts[q.Frame[1]], verts[q.Frame[0]])
			}
			e1 = vec3.Normalize(vec3.SubVV(e1, vec3.MulVS(n, vec3.IProd(e1, n))))
			if q.Mix > 0 {
				f := vec3.SubVV(verts[q.Frame2[1]], verts[q.Frame2[0]])
				f = vec3.Normalize(vec3.SubVV(f, vec3.MulVS(n, vec3.IProd(f, n))))
				e1 = vec3.Normalize(vec3.AddVV(vec3.MulVS(e1, 1-q.Mix), vec3.MulVS(f, q.Mix)))
			}
			e2 := vec3.CProd(n, e1)
			x = vec3.AddVV(vec3.AddVV(x, vec3.MulVS(e1, q.Off[0])), vec3.MulVS(e2, q.Off[1]))
		}
		out[i] = x
	}
	return out
}

// Dress builds the garment's meshes. Lengths along the surface (stitch
// spacing, insets, decoration sizes) are measured on the unmorphed skin.
func (g *Garment) Dress() *Dressing {
	d, b := g.newDresser()
	if b == nil {
		return d
	}
	if b.field = b.gathers(); b.field != nil {
		d.Lift = b.gatherLift(b.field, d.adj)
	}
	cloth := make([]int, len(g.Materials)) // material -> part, or -1
	for mi, sp := range b.specs {
		cloth[mi] = -1
		if !sp.Geometry {
			continue
		}
		if p := b.cloth(int32(mi)); len(p.Faces) > 0 {
			cloth[mi] = len(d.Parts)
			d.Parts = append(d.Parts, p)
		}
	}
	b.details(d, func(mi int32) *DressPart {
		if cloth[mi] < 0 {
			return nil
		}
		return &d.Parts[cloth[mi]]
	})
	if len(g.Laces) > 0 {
		b.restPose(d)
		for _, l := range g.Laces {
			if _, ok := LacingKind(l.Kind); !ok {
				continue
			}
			p := DressPart{Kind: l.Kind, Color: l.Color}
			d.Skipped += b.lace(l, &p)
			if len(p.Faces) > 0 {
				d.Parts = append(d.Parts, p)
			}
		}
	}
	if len(g.Draped) > 0 {
		b.restPose(d)
		for di := range g.Drapes {
			rigs, skipped := b.drapes(uint16(di))
			d.Drapes = append(d.Drapes, rigs...)
			d.Skipped += skipped
		}
	}
	return d
}

// newDresser starts the garment's dressing, and a dresser for it: nil
// for a garment with no triangles.
func (g *Garment) newDresser() (*Dressing, *dresser) {
	d := &Dressing{g: g, adj: make([][]int32, len(g.Embed))}
	seen := map[[2]int32]bool{}
	for _, t := range g.Tris {
		for k := range 3 {
			a, c := t[k], t[(k+1)%3]
			if e := edgeKey(a, c); !seen[e] {
				seen[e] = true
				d.adj[a] = append(d.adj[a], c)
				d.adj[c] = append(d.adj[c], a)
			}
		}
	}
	if len(g.Tris) == 0 {
		return d, nil
	}
	b := &dresser{g: g, grid: newUVGrid(g.UVs, g.TriUVs)}
	b.specs = make([]MaterialSpec, len(g.Materials))
	for i, mat := range g.Materials {
		b.specs[i], _ = mat.Spec()
	}
	return d, b
}

// details adds the thread of each material's stitches, each trim, then
// the decorations by kind and the eyelets' holes to d. clothPart is
// material mi's cloth part, for its seam ridges, or nil.
func (b *dresser) details(d *Dressing, clothPart func(mi int32) *DressPart) {
	g := b.g
	threads := make([]DressPart, len(g.Materials))
	for mi, sp := range b.specs {
		threads[mi] = DressPart{Kind: Thread, Color: sp.Stitch.Color}
	}
	for _, l := range stitchLines(g.Stitches) {
		b.stitch(l, threads, clothPart)
	}
	for _, t := range threads {
		if len(t.Faces) > 0 {
			d.Parts = append(d.Parts, t)
		}
	}
	if len(g.Trimmed) > 0 {
		for ti, tr := range g.Trims {
			spec, ok := TrimKind(tr.Kind)
			if !ok {
				continue
			}
			var segs []TrimSeg
			for _, s := range g.Trimmed {
				if int(s.Trim) == ti {
					segs = append(segs, s)
				}
			}
			p := DressPart{Kind: tr.Kind, Color: tr.Color}
			b.restPose(d)
			for li, l := range trimLines(segs) {
				b.trim(l, tr, spec, &p, uint32(ti*1009+li+7))
			}
			if len(p.Faces) > 0 {
				d.Parts = append(d.Parts, p)
			}
		}
	}
	holes := DressPart{Kind: Hole, Color: holeColor}
	for _, kind := range DecorKinds {
		spec := decorations[kind]
		p := DressPart{Kind: Metal, Color: spec.Color}
		for _, dec := range g.Decor {
			if dec.Kind == kind && !b.decorate(&p, &holes, dec, spec) {
				d.Skipped++
			}
		}
		if len(p.Faces) > 0 {
			d.Parts = append(d.Parts, p)
		}
	}
	if len(holes.Faces) > 0 {
		d.Parts = append(d.Parts, holes)
	}
	for _, dec := range g.Decor {
		if _, ok := decorations[dec.Kind]; !ok {
			d.Skipped++
		}
	}
}

// dresser holds what Dress needs to place things on the garment.
type dresser struct {
	g     *Garment
	grid  uvGrid
	specs []MaterialSpec
	// rest and restN are the garment's vertices on the unmorphed skin and
	// their lift normals, for lacings.
	rest, restN []vec3.T
	// field is the gathers' folds, or nil.
	field *gatherField
	// sheet is set for a drape panel's dresser (dressPanel): the
	// garment is its cloth laid flat, nothing under it.
	sheet bool
}

// partUV is the UV a part of material mi has at body UV uv: the body UV,
// or for a gathered material the fold phase and depth.
func (b *dresser) partUV(mi uint16, uv [2]float64) [2]float64 {
	if b.field == nil || b.specs[mi].Gather.Pitch <= 0 {
		return uv
	}
	return b.field.foldUV(b, uv)
}

// cloth is material mi's faces: a single surface, or for a thick material
// an outer face, an inner face and a rim along every edge where the
// material ends.
func (b *dresser) cloth(mi int32) DressPart {
	g := b.g
	sp := b.specs[mi]
	// Clipped: seam ridges append their own UVs, which must not land in
	// another part's.
	p := DressPart{Kind: sp.Name, Color: sp.Color, UVs: slices.Clip(g.UVs)}
	if b.field != nil && sp.Gather.Pitch > 0 {
		// The fold phase and depth, at the UVs this material uses.
		p.UVs = slices.Clone(g.UVs)
		done := make([]bool, len(g.UVs))
		for ti, u := range g.TriUVs {
			if int32(g.TriMat[ti]) != mi {
				continue
			}
			for _, k := range u {
				if !done[k] {
					p.UVs[k], done[k] = b.field.foldUV(b, g.UVs[k]), true
				}
			}
		}
		p.UVs = slices.Clip(p.UVs)
	}
	layer := func(lift float64) func(v int32) int32 {
		ids := map[int32]int32{}
		return func(v int32) int32 {
			id, ok := ids[v]
			if !ok {
				id = int32(len(p.Points))
				ids[v] = id
				p.Points = append(p.Points, Point{V: [3]int32{v, v, v}, W: [3]float64{1, 0, 0}, Lift: lift})
			}
			return id
		}
	}
	outer := layer(sp.Thickness)
	for ti, t := range g.Tris {
		if int32(g.TriMat[ti]) == mi {
			p.Faces = append(p.Faces, [3]int32{outer(t[0]), outer(t[1]), outer(t[2])})
			p.FaceUVs = append(p.FaceUVs, g.TriUVs[ti])
		}
	}
	if sp.Thickness <= 0 {
		return p
	}
	inner := layer(0)
	uses := map[[2]int32]int{}
	for ti, t := range g.Tris {
		if int32(g.TriMat[ti]) != mi {
			continue
		}
		u := g.TriUVs[ti]
		p.Faces = append(p.Faces, [3]int32{inner(t[0]), inner(t[2]), inner(t[1])})
		p.FaceUVs = append(p.FaceUVs, [3]int32{u[0], u[2], u[1]})
		for k := range 3 {
			uses[edgeKey(t[k], t[(k+1)%3])]++
		}
	}
	// The rim has its own points, so it creases against both faces.
	rimIn, rimOut := layer(0), layer(sp.Thickness)
	for ti, t := range g.Tris {
		if int32(g.TriMat[ti]) != mi {
			continue
		}
		u := g.TriUVs[ti]
		for k := range 3 {
			a, c := t[k], t[(k+1)%3]
			if uses[edgeKey(a, c)] != 1 {
				continue
			}
			ua, uc := u[k], u[(k+1)%3]
			p.Faces = append(p.Faces, [3]int32{rimIn(a), rimIn(c), rimOut(c)}, [3]int32{rimIn(a), rimOut(c), rimOut(a)})
			p.FaceUVs = append(p.FaceUVs, [3]int32{ua, uc, uc}, [3]int32{ua, uc, ua})
		}
	}
	return p
}

// locate finds the garment triangle at uv.
func (b *dresser) locate(uv [2]float64) (int, [3]float64, bool) {
	return b.grid.locate(b.g.UVs, b.g.TriUVs, uv)
}

// baryIn is uv's barycentric coordinates in garment triangle ti, outside
// it too.
func (b *dresser) baryIn(ti int, uv [2]float64) [3]float64 {
	u := b.g.TriUVs[ti]
	w, _ := barycentric(b.g.UVs[u[0]], b.g.UVs[u[1]], b.g.UVs[u[2]], uv)
	return w
}

// jacobian is the derivative of rest-pose position by UV in the surface
// triangle under garment triangle ti, and its normal. The surface's
// triangles are well shaped where a garment's may be slivers.
func (b *dresser) jacobian(ti int) (pu, pv, n vec3.T) {
	return surfaceJacobian(b.g.Surface, b.g.TriSurf[ti])
}

// surfaceJacobian is the derivative of rest-pose position by UV in
// surface triangle st, and its normal.
func surfaceJacobian(s *Surface, st int32) (pu, pv, n vec3.T) {
	t, u := s.Tris[st], s.TriUVs[st]
	e1, e2 := vec3.SubVV(s.Rest[t[1]], s.Rest[t[0]]), vec3.SubVV(s.Rest[t[2]], s.Rest[t[0]])
	d1 := [2]float64{s.UVs[u[1]][0] - s.UVs[u[0]][0], s.UVs[u[1]][1] - s.UVs[u[0]][1]}
	d2 := [2]float64{s.UVs[u[2]][0] - s.UVs[u[0]][0], s.UVs[u[2]][1] - s.UVs[u[0]][1]}
	det := d1[0]*d2[1] - d2[0]*d1[1]
	if math.Abs(det) < 1e-18 {
		k := 1 / uvPerMeter
		return vec3.T{k, 0, 0}, vec3.T{0, k, 0}, vec3.T{0, 0, 1}
	}
	pu = vec3.SubVV(vec3.MulVS(e1, d2[1]/det), vec3.MulVS(e2, d1[1]/det))
	pv = vec3.SubVV(vec3.MulVS(e2, d1[0]/det), vec3.MulVS(e1, d2[0]/det))
	return pu, pv, vec3.Normalize(vec3.CProd(pu, pv))
}

// uvOffset is the UV step, in garment triangle ti, that moves by o (a
// rest-pose vector along the surface) on the body.
func (b *dresser) uvOffset(ti int, o vec3.T) [2]float64 {
	pu, pv, _ := b.jacobian(ti)
	a, c, d := vec3.IProd(pu, pu), vec3.IProd(pu, pv), vec3.IProd(pv, pv)
	r0, r1 := vec3.IProd(pu, o), vec3.IProd(pv, o)
	det := a*d - c*c
	if det == 0 {
		return [2]float64{}
	}
	return [2]float64{(d*r0 - c*r1) / det, (a*r1 - c*r0) / det}
}

// metersAlong is the rest-pose length of the UV step duv at uv, measured
// in the skin (the garment's own triangles may not reach uv).
func (b *dresser) metersAlong(uv, duv [2]float64) float64 {
	st, _, ok := b.g.Surface.Locate(uv)
	if !ok {
		return math.Hypot(duv[0], duv[1]) / uvPerMeter
	}
	pu, pv, _ := surfaceJacobian(b.g.Surface, int32(st))
	return vec3.AddVV(vec3.MulVS(pu, duv[0]), vec3.MulVS(pv, duv[1])).Norm()
}

// place puts a point at uv, found in the garment, or extrapolated from
// triangle near when it is off the garment. It returns the triangle it
// is in.
func (b *dresser) place(uv [2]float64, near int) (Point, int) {
	// A point on an edge of near (where a line of stitches starts) is
	// near's, not its neighbour's across the edge.
	if w := b.baryIn(near, uv); min(w[0], w[1], w[2]) >= -locateEps {
		return Point{V: b.g.Tris[near], W: w}, near
	}
	ti, w, ok := b.locate(uv)
	if !ok {
		ti, w = near, b.baryIn(near, uv)
	}
	return Point{V: b.g.Tris[ti], W: w}, ti
}

// thickness is the thickness of garment triangle ti's material.
func (b *dresser) thickness(ti int) float64 {
	return b.specs[b.g.TriMat[ti]].Thickness
}

// side finds the cloth just to one side of a stitched line at uv, which
// runs along unit UV direction t: side +1 is to its left. It returns the
// garment triangle there, and the UV step across the line, away from it,
// that measures one meter on the body.
func (b *dresser) side(uv, t [2]float64, side float64) (int, [2]float64, bool) {
	left := [2]float64{-t[1] * side, t[0] * side}
	ti, _, ok := b.locate([2]float64{uv[0] + left[0]*sideNudge, uv[1] + left[1]*sideNudge})
	if !ok {
		return 0, [2]float64{}, false
	}
	pu, pv, n := b.jacobian(ti)
	along := vec3.AddVV(vec3.MulVS(pu, t[0]), vec3.MulVS(pv, t[1]))
	across := vec3.Normalize(vec3.CProd(n, along))
	step := b.uvOffset(ti, across)
	if step[0]*left[0]+step[1]*left[1] < 0 {
		step = [2]float64{-step[0], -step[1]}
	}
	return ti, step, true
}

// stitchLine is a polyline of stitched edges in UV, with its rest-pose
// arc length at each point.
type stitchLine struct {
	uv  [][2]float64
	arc []float64
	// junction marks the ends that meet other stitched lines.
	junction [2]bool
	// thread is, for each segment, whether thread shows on its left and
	// its right.
	thread [][2]bool
}

// threadAt reports whether thread shows at arc length s on the given side
// (+1 left, -1 right).
func (l *stitchLine) threadAt(s, side float64) bool {
	i, _ := slices.BinarySearch(l.arc, s)
	i = min(max(i, 1), len(l.arc)-1)
	if side > 0 {
		return l.thread[i-1][0]
	}
	return l.thread[i-1][1]
}

// at returns the point at arc length s and the line's unit UV direction
// there.
func (l *stitchLine) at(s float64) ([2]float64, [2]float64) {
	i, _ := slices.BinarySearch(l.arc, s)
	i = min(max(i, 1), len(l.arc)-1)
	a, c := l.uv[i-1], l.uv[i]
	d := [2]float64{c[0] - a[0], c[1] - a[1]}
	n := math.Hypot(d[0], d[1])
	f := 0.0
	if seg := l.arc[i] - l.arc[i-1]; seg > 0 {
		f = min(max((s-l.arc[i-1])/seg, 0), 1)
	}
	return lerp2(a, c, f), [2]float64{d[0] / n, d[1] / n}
}

// stitchLines joins stitched segments into polylines that run through
// every point where exactly two segments meet. Lines end at free ends and
// at junctions, where three or more meet.
func stitchLines(stitches []Stitch) []*stitchLine {
	type node = [2]float64
	at := map[node][]int{}
	segs := make([][2][2]float64, len(stitches))
	for i, st := range stitches {
		s := st.UV
		segs[i] = s
		at[s[0]] = append(at[s[0]], i)
		at[s[1]] = append(at[s[1]], i)
	}
	used := make([]bool, len(segs))
	var lines []*stitchLine
	walk := func(start node, first int) {
		l := &stitchLine{uv: [][2]float64{start}}
		l.junction[0] = len(at[start]) > 2
		cur, si := start, first
		for {
			used[si] = true
			next, th := segs[si][0], stitches[si].Thread
			if next == cur {
				next = segs[si][1]
			} else {
				th = [2]bool{th[1], th[0]} // walked backwards
			}
			l.uv = append(l.uv, next)
			l.thread = append(l.thread, th)
			cur = next
			nb := at[cur]
			if len(nb) != 2 {
				l.junction[1] = len(nb) > 2
				break
			}
			if si = nb[0]; used[si] {
				si = nb[1]
			}
			if used[si] {
				break // round a loop
			}
		}
		lines = append(lines, l)
	}
	// Open lines start at their ends, then the loops anywhere.
	for pass := range 2 {
		for i, s := range segs {
			for _, end := range s {
				if !used[i] && (pass == 1 || len(at[end]) != 2) {
					walk(end, i)
				}
			}
		}
	}
	return lines
}

// stitch sews one stitched line: thread along each side that has cloth,
// and where both sides have cloth a seam ridge into each side's cloth
// part.
func (b *dresser) stitch(l *stitchLine, threads []DressPart, clothPart func(mi int32) *DressPart) {
	// Measured in short steps: the skin's scale changes along a long
	// segment, and stitches must be evenly spaced on the body.
	total := b.measure(l)
	if total <= 0 {
		return
	}
	for _, side := range []float64{1, -1} {
		mq, mt := l.at(total / 2)
		ti, _, ok := b.side(mq, mt, side)
		if !ok {
			continue
		}
		mi := b.g.TriMat[ti]
		sp := b.specs[mi].Stitch
		b.threadLine(l, side, sp, &threads[mi])
		if cp := clothPart(int32(mi)); cp != nil {
			b.ridge(l, side, b.specs[mi].Ridge, cp)
		}
	}
}

// threadLine lays dashes of thread along one side of l.
func (b *dresser) threadLine(l *stitchLine, side float64, sp StitchSpec, p *DressPart) {
	total := l.arc[len(l.arc)-1]
	pitch := sp.Length + sp.Gap
	if pitch <= 0 || sp.Width <= 0 {
		return
	}
	// Where the line meets another, it stops short of that one's thread.
	lo0, hi0 := 0.0, total
	if l.junction[0] {
		lo0 = sp.Inset
	}
	if l.junction[1] {
		hi0 -= sp.Inset
	}
	n := int(math.Floor((hi0 - lo0 + sp.Gap) / pitch))
	start := lo0 + (hi0-lo0-(float64(n)*pitch-sp.Gap))/2
	lo, hi := sp.Inset-sp.Width/2, sp.Inset+sp.Width/2
	across := b.across(l, side)
dashes:
	for i := range n {
		s0 := start + float64(i)*pitch
		if !l.threadAt(s0+sp.Length/2, side) {
			continue
		}
		var pts [4]Point
		var uvs [4][2]float64
		for k, c := range [4][2]float64{{s0, lo}, {s0 + sp.Length, lo}, {s0 + sp.Length, hi}, {s0, hi}} {
			q, t := l.at(c[0])
			ti, _, ok := b.side(q, t, side)
			if !ok {
				continue dashes
			}
			step := across(c[0])
			uvs[k] = [2]float64{q[0] + step[0]*c[1], q[1] + step[1]*c[1]}
			var at int
			pts[k], at = b.place(uvs[k], ti)
			pts[k].Lift = b.thickness(at) + 2*layerGap
		}
		i0 := p.add(pts[:], uvs[:])
		p.quad(i0, i0+1, i0+2, i0+3)
	}
}

// acrossSmoothing is how many passes smooth the step across a stitched
// line along it.
const acrossSmoothing = 8

// across returns, for one side of l, the UV step across the line that
// measures one meter on the body (as side gives it) at arc length s.
// side's step is faceted, changing from one skin triangle to the next,
// which would set stitches in and out by a millimeter; this one is
// sampled along the line and smoothed.
func (b *dresser) across(l *stitchLine, side float64) func(s float64) [2]float64 {
	total := l.arc[len(l.arc)-1]
	n := max(1, int(math.Ceil(total/ridgeStep)))
	steps := make([][2]float64, n+1)
	ok := make([]bool, n+1)
	any := false
	for i := range steps {
		q, t := l.at(total * float64(i) / float64(n))
		_, steps[i], ok[i] = b.side(q, t, side)
		any = any || ok[i]
	}
	if !any {
		return func(float64) [2]float64 { return [2]float64{} }
	}
	// Off the cloth, take the nearest sample on it.
	for pass := range 2 {
		last := -1
		for k := range steps {
			i := k
			if pass == 1 {
				i = n - k
			}
			if ok[i] {
				last = i
			} else if last >= 0 {
				steps[i] = steps[last]
			}
		}
	}
	tmp := make([][2]float64, n+1)
	for range acrossSmoothing {
		for i := range steps {
			a, c := steps[max(i-1, 0)], steps[min(i+1, n)]
			tmp[i] = [2]float64{(a[0] + 2*steps[i][0] + c[0]) / 4, (a[1] + 2*steps[i][1] + c[1]) / 4}
		}
		steps, tmp = tmp, steps
	}
	return func(s float64) [2]float64 {
		x := min(max(s/total, 0), 1) * float64(n)
		i := min(int(x), n-1)
		return lerp2(steps[i], steps[i+1], x-float64(i))
	}
}

// add appends points with their own UVs, and returns the first one's
// index. Faces over them use the same index for both.
func (p *DressPart) add(pts []Point, uvs [][2]float64) int32 {
	if len(p.Points) != len(p.UVs) {
		panic("clothing: DressPart.add on a part whose points and UVs differ")
	}
	i := int32(len(p.Points))
	p.Points = append(p.Points, pts...)
	p.UVs = append(p.UVs, uvs...)
	return i
}

// quad adds two faces over points added by add, which share their UV
// indices.
func (p *DressPart) quad(a, b, c, d int32) {
	p.Faces = append(p.Faces, [3]int32{a, b, c}, [3]int32{a, c, d})
	p.FaceUVs = append(p.FaceUVs, [3]int32{a, b, c}, [3]int32{a, c, d})
}

// ridge raises a seam's bead along one side of l, where the other side
// has cloth too, in cloth part p.
func (b *dresser) ridge(l *stitchLine, side float64, sp RidgeSpec, p *DressPart) {
	if sp.Height <= 0 || sp.Width <= 0 {
		return
	}
	total := l.arc[len(l.arc)-1]
	n := max(1, int(math.Ceil(total/ridgeStep)))
	// The cloth part's points and UVs are numbered apart: keep both.
	type pv struct{ pt, uv int32 }
	var prev [2]pv
	have := false
	across := b.across(l, side)
	for i := range n + 1 {
		arc := total * float64(i) / float64(n)
		q, t := l.at(arc)
		ti, _, ok := b.side(q, t, side)
		step := across(arc)
		_, _, other := b.side(q, t, -side)
		if !ok || !other {
			have = false
			continue
		}
		var cur [2]pv
		for k, c := range [2][2]float64{{ridgeCrease, sp.Height}, {sp.Width, layerGap}} {
			uv := [2]float64{q[0] + step[0]*c[0], q[1] + step[1]*c[0]}
			pt, at := b.place(uv, ti)
			pt.Lift = b.thickness(at) + c[1]
			cur[k] = pv{int32(len(p.Points)), int32(len(p.UVs))}
			p.Points = append(p.Points, pt)
			p.UVs = append(p.UVs, b.partUV(b.g.TriMat[at], uv))
		}
		if have {
			for _, f := range [2][3]pv{{prev[0], prev[1], cur[1]}, {prev[0], cur[1], cur[0]}} {
				p.Faces = append(p.Faces, [3]int32{f[0].pt, f[1].pt, f[2].pt})
				p.FaceUVs = append(p.FaceUVs, [3]int32{f[0].uv, f[1].uv, f[2].uv})
			}
		}
		prev, have = cur, true
	}
}

// decorate adds one decoration's head to p, and its hole (if it has one)
// to holes, and reports whether it is on the garment. The head is rigid:
// rings of points about its centre, in the garment's tangent plane there.
func (b *dresser) decorate(p, holes *DressPart, dec Decoration, spec DecorSpec) bool {
	ti, w, ok := b.locate(dec.UV)
	if !ok {
		return false
	}
	base := b.thickness(ti) + layerGap
	at := func(lift float64, off [2]float64) Point {
		return Point{V: b.g.Tris[ti], W: w, Lift: base + lift, Off: off}
	}
	var prev []int32
	for ri, pr := range spec.Profile {
		r, h := pr[0]*dec.Size, pr[1]*dec.Size
		if ri == len(spec.Profile)-1 && spec.Hole == 0 {
			top := p.add([]Point{at(h, [2]float64{})}, [][2]float64{dec.UV})
			for k := range prev {
				f := [3]int32{prev[k], prev[(k+1)%len(prev)], top}
				p.Faces = append(p.Faces, f)
				p.FaceUVs = append(p.FaceUVs, f)
			}
			break
		}
		pts := make([]Point, decorSegments)
		uvs := make([][2]float64, decorSegments)
		for k := range pts {
			a := 2 * math.Pi * float64(k) / decorSegments
			pts[k] = at(h, [2]float64{r * math.Cos(a), r * math.Sin(a)})
			uvs[k] = dec.UV
		}
		first := p.add(pts, uvs)
		ring := make([]int32, decorSegments)
		for k := range ring {
			ring[k] = first + int32(k)
		}
		for k := range ring {
			if prev == nil {
				break
			}
			k1 := (k + 1) % len(ring)
			p.quad(prev[k], prev[k1], ring[k1], ring[k])
		}
		prev = ring
	}
	if spec.Hole > 0 {
		// A dark disc on the cloth, inside the ring.
		r := spec.Hole * dec.Size
		pts := []Point{at(0, [2]float64{})}
		for k := range decorSegments {
			a := 2 * math.Pi * float64(k) / decorSegments
			pts = append(pts, at(0, [2]float64{r * math.Cos(a), r * math.Sin(a)}))
		}
		uvs := make([][2]float64, len(pts))
		for k := range uvs {
			uvs[k] = dec.UV
		}
		c := holes.add(pts, uvs)
		for k := range int32(decorSegments) {
			f := [3]int32{c, c + 1 + k, c + 1 + (k+1)%decorSegments}
			holes.Faces = append(holes.Faces, f)
			holes.FaceUVs = append(holes.FaceUVs, f)
		}
	}
	return true
}

// stitchTolerance is how far, in UV, a garment vertex may lie from a
// stitched pattern edge and still be on it: conform snaps hard-edge points
// onto nearby surface vertices by less than this.
const stitchTolerance = 1e-4

// StitchedEdges returns the garment's edges (vertex pairs, lower first)
// that lie along its stitched pattern edges.
func (g *Garment) StitchedEdges() map[[2]int32]bool {
	segs := make([][2][2]float64, len(g.Stitches))
	for i, st := range g.Stitches {
		segs[i] = st.UV
	}
	out := map[[2]int32]bool{}
	for key := range g.edgesAlong(segs) {
		out[key] = true
	}
	return out
}

// edgesAlong returns the garment's edges (vertex pairs, lower first) that
// lie along UV segments segs, each with the index of its segment.
func (g *Garment) edgesAlong(segs [][2][2]float64) map[[2]int32]int {
	out := map[[2]int32]int{}
	if len(segs) == 0 {
		return out
	}
	on := func(s [2][2]float64, p [2]float64) bool {
		return segDist(s[0], s[1], p) < stitchTolerance
	}
	for ti, t := range g.Tris {
		u := g.TriUVs[ti]
		for k := range 3 {
			a, c := g.UVs[u[k]], g.UVs[u[(k+1)%3]]
			if a == c {
				continue
			}
			for si, s := range segs {
				// Both ends on the segment and the edge along it.
				if !on(s, a) || !on(s, c) {
					continue
				}
				d := [2]float64{s[1][0] - s[0][0], s[1][1] - s[0][1]}
				e := [2]float64{c[0] - a[0], c[1] - a[1]}
				if math.Abs(d[0]*e[1]-d[1]*e[0]) <= 0.1*math.Hypot(d[0], d[1])*math.Hypot(e[0], e[1]) {
					out[edgeKey(t[k], t[(k+1)%3])] = si
					break
				}
			}
		}
	}
	return out
}
