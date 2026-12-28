package figure

// Long hair's simulation (docs/hair.md, "Simulation"). The part of a
// long style that hangs rides on a coarse cloth: a grid for loose hair,
// rows down from the nape and columns round the back of the head, or a
// chain (one column) down a braid or ponytail from its tie. Each vertex
// there is bound to a point of the cloth's smooth surface (or line),
// with an offset in its frame, so the cards' layers keep their spacing
// however it bends. Vertices above the first row stay skinned; over the
// first cell a vertex blends from skinned to bound, so there is no seam.
// The first row is pinned to the skinned hair, the rest held near it as
// loosely as the body's state says, as a skirt is.

import (
	"math"

	"github.com/ahmedtd/gogames/lib/cloth"
	"github.com/ahmedtd/gogames/lib/clothing"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/gogames/lib/physics"
	"github.com/ahmedtd/vmath/vec3"
)

const (
	// hairAcross and hairDown are the grid's cell sizes at rest, in
	// meters, round the head and down the hair (and a chain's links).
	hairAcross = 0.05
	hairDown   = 0.06
	// hairMinHang is how far, in meters, a piece of a style must hang
	// below the base of the skull to be simulated. The vendored styles'
	// pieces that don't hang (scalps, bobs) reach at most 8 cm below it,
	// those that do at least 14.
	hairMinHang = 0.10
	// hairChainWidth is the width, in meters, under which the hanging
	// hair is a chain rather than a grid.
	hairChainWidth = 0.12
	// hairEdge is how far, in meters, a vertex may be beside the grid's
	// surface (or beyond a chain's ends) before it starts to fade to
	// skinned: it fades out over as far again.
	hairEdge = 0.015
	// hairHold is how far, in meters, the hair's tips may be from their
	// skinned place when held (less further up), and hairDrive the rate,
	// per second, they're pulled to it.
	hairHold  = 0.08
	hairDrive = 3
	// hairNape is the bone whose head joint, the middle of the neck, is
	// a grid's first row's height at rest. Higher, at the base of the
	// skull, the hair beside the ears would need the grid to wrap round
	// to them.
	hairNape = "neck02"
)

// HairGrid is how long hair's cloth behaves: a light sheet, rigid along
// its lines, soft to fold.
var HairGrid = cloth.GridSpec{Mass: 0.15, Radius: 0.02, Stretch: 0, Shear: 2e-3, Bend: 1, Squeeze: 0.2, Slack: 0.02}

// HairRig simulates a long hairstyle fitted to a body.
type HairRig struct {
	// Rows and Cols are the cloth's size (Cols 1 for a chain); Rest its
	// points at rest, row by row, the first row at the top.
	Rows, Cols int
	Rest       []mh.V3
	// inf are the cloth points' bone influences.
	inf [][]mh.Influence

	// pos are the hair's vertices at rest, vinf their influences.
	pos  []mh.V3
	vinf [][]mh.Influence
	// binds are the vertices on the cloth; onGrid marks those wholly on
	// it, which needn't be skinned.
	binds  []hairBind
	onGrid []bool
	// scratch for a pose.
	across, down []vec3.T
}

// chainAcross is a chain's direction across at rest: the body's right,
// as a grid's columns run.
var chainAcross = mh.V3{-1, 0, 0}

// Chain reports whether the rig is a chain, one column.
func (r *HairRig) Chain() bool { return r.Cols == 1 }

// hairTaps is how many grid points a bound vertex blends.
const hairTaps = 16

// hairBind is a vertex bound to the grid: the grid's share in its place
// (the rest skinned), the grid points it blends and their weights, and
// its offset along the grid's down, across and out there. The taps are
// also kept as their factors, for the GPU: the row and column before the
// grid coordinates (i0, j0; the taps are the four from there, clamped to
// the grid), and the weights down and across.
type hairBind struct {
	v      int32
	w      float64
	k      [hairTaps]int32
	tw     [hairTaps]float64
	off    [3]float64
	i0, j0 int32
	wv, wu [4]float64
}

// NewHairRig rigs style h fitted to a body: rest is the morphed body (all
// vertices), joints its joint positions, sk the skeleton, and body what
// the cloth collides with at rest (the ragdoll's capsules and the soft
// spheres), which the cloth starts clear of. It is nil for a style with
// no piece hanging well below the skull.
func NewHairRig(h *Hair, rest []mh.V3, joints []mh.V3, sk *mh.Skeleton, body []physics.Capsule) *HairRig {
	if h.Kind != mh.Hair || h.Curly {
		return nil
	}
	nape, head := sk.Bone(hairNape), sk.Bone("head")
	if nape < 0 || head < 0 {
		return nil
	}
	pos := h.Proxy.Fit(rest)
	root := max(sk.Bone("root"), 0)
	hb := sk.Bones[head]
	hang := hanging(h.Proxy.Faces, pos, joints[hb.HeadJoint][1]-hairMinHang)
	if hang == nil {
		return nil
	}
	r := &HairRig{pos: pos, vinf: proxyInfluences(sk, h.Proxy, root)}
	neck := joints[sk.Bones[nape].HeadJoint][1]
	lo, hi := math.Inf(1), math.Inf(-1)
	xlo, xhi := math.Inf(1), math.Inf(-1)
	for i, p := range pos {
		if hang[i] {
			lo, hi = min(lo, p[1]), max(hi, p[1])
			if p[1] < neck {
				xlo, xhi = min(xlo, p[0]), max(xhi, p[0])
			}
		}
	}
	var y0 float64
	if xhi-xlo < hairChainWidth {
		// A chain from the top of what hangs, its tie.
		y0 = hi
		if !r.chain(hang, y0, lo, root) {
			return nil
		}
	} else {
		y0 = neck
		axis := joints[hb.HeadJoint].Add(joints[hb.TailJoint]).Scale(0.5)
		if !r.grid(hang, y0, lo, axis, root) {
			return nil
		}
	}
	r.clear(body)
	r.bind(hang, y0)
	return r
}

// hairClear is how far, in meters, the rest cloth starts clear of the
// body.
const hairClear = 0.003

// clear moves the rest cloth's free points out of the body: the body's
// capsules stand out from the skin in places (over the spine's hollow),
// and a cloth starting inside one is pushed off it and let go. The
// binding's offsets take up the move.
func (r *HairRig) clear(body []physics.Capsule) {
	for k := r.Cols; k < len(r.Rest); k++ {
		p := vec3.T(r.Rest[k])
		for range 4 {
			moved := false
			for _, c := range body {
				q := vec3.Lerp(c.P0, c.P1, segmentParam(c.P0, c.P1, p))
				d := vec3.SubVV(p, q)
				l, want := d.Norm(), c.Radius+HairGrid.Radius+hairClear
				if l < want && l > 1e-9 {
					p = vec3.MulAdd(q, want/l, d)
					moved = true
				}
			}
			if !moved {
				break
			}
		}
		r.Rest[k] = mh.V3(p)
	}
}

// segmentParam is the parameter in [0, 1] of the point of segment a-b
// closest to q.
func segmentParam(a, b, q vec3.T) float64 {
	ab := vec3.SubVV(b, a)
	l2 := ab.NormSquared()
	if l2 == 0 {
		return 0
	}
	return min(1, max(0, vec3.IProd(vec3.SubVV(q, a), ab)/l2))
}

// hanging marks the vertices of the pieces (connected sets of faces) of
// a style that reach below height below; nil if none do.
func hanging(faces [][]int32, pos []mh.V3, below float64) []bool {
	parent := make([]int32, len(pos))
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
	for _, f := range faces {
		for _, v := range f[1:] {
			parent[find(v)] = find(f[0])
		}
	}
	low := map[int32]bool{}
	for i, p := range pos {
		if p[1] < below {
			low[find(int32(i))] = true
		}
	}
	if len(low) == 0 {
		return nil
	}
	out := make([]bool, len(pos))
	for i := range pos {
		out[i] = low[find(int32(i))]
	}
	return out
}

// near blends the influences of the hanging vertices near a point, by
// weight(p) (a Gaussian's exponent, the square of a scaled distance), or
// the nearest's if none is near; and the weighted mean of value over them.
func (r *HairRig) near(hang []bool, d2 func(p mh.V3) float64, value func(p mh.V3) float64, root int) ([]mh.Influence, float64) {
	var lists [][]mh.Influence
	var ws []float64
	var wsum, vsum float64
	best, bestD := -1, math.Inf(1)
	for vi, p := range r.pos {
		if !hang[vi] {
			continue
		}
		d := d2(p)
		if d < bestD {
			best, bestD = vi, d
		}
		if d > 9 {
			continue
		}
		w := math.Exp(-d / 2)
		wsum += w
		vsum += w * value(p)
		lists, ws = append(lists, r.vinf[vi]), append(ws, w)
	}
	if wsum < 1e-6 {
		return blend([][]mh.Influence{r.vinf[best]}, []float64{1}, root), value(r.pos[best])
	}
	return blend(lists, ws, root), vsum / wsum
}

// grid fits a grid to the hanging hair from height y0 down to lo, by
// angle round the head's vertical axis through axis (0 behind, positive
// to the body's left, +x) and height.
func (r *HairRig) grid(hang []bool, y0, lo float64, axis mh.V3, root int) bool {
	theta := func(p mh.V3) float64 { return math.Atan2(p[0]-axis[0], -(p[2] - axis[2])) }
	radius := func(p mh.V3) float64 { return math.Hypot(p[0]-axis[0], p[2]-axis[2]) }
	lo -= 0.01
	rows := max(3, int(math.Ceil((y0-lo)/hairDown))+1)
	dy := (y0 - lo) / float64(rows-1)
	// The columns span the hair below the first cell: the hair beside
	// the ears, just under the first row, blends mostly skinned.
	tmin, tmax, rsum, n := math.Inf(1), math.Inf(-1), 0.0, 0
	for i, p := range r.pos {
		if hang[i] && p[1] < y0-dy {
			t := theta(p)
			tmin, tmax = min(tmin, t), max(tmax, t)
			rsum += radius(p)
			n++
		}
	}
	if n == 0 || tmax <= tmin {
		return false
	}
	rmean := rsum / float64(n)
	r.Rows = rows
	r.Cols = max(3, int(math.Ceil((tmax-tmin)*rmean/hairAcross))+1)
	// Columns run from the body's left to its right, so the grid's
	// normals (cloth.GridNormals) face out.
	step := (tmax - tmin) / float64(r.Cols-1)

	// Each grid point is at the hair's mean radius near it, and takes the
	// influences of the hair near it.
	sd, sa := dy*0.75, step*rmean*0.75
	r.Rest = make([]mh.V3, r.Rows*r.Cols)
	r.inf = make([][]mh.Influence, r.Rows*r.Cols)
	for i := range r.Rows {
		y := y0 - float64(i)*dy
		for j := range r.Cols {
			t := tmax - float64(j)*step
			d2 := func(p mh.V3) float64 {
				da, dd := angleDiff(theta(p), t)*rmean/sa, (p[1]-y)/sd
				return da*da + dd*dd
			}
			k := i*r.Cols + j
			var rr float64
			r.inf[k], rr = r.near(hang, d2, radius, root)
			r.Rest[k] = mh.V3{axis[0] + rr*math.Sin(t), y, axis[2] - rr*math.Cos(t)}
		}
	}
	return true
}

// chain fits a chain to the hanging hair from height y0 (its tie) down to
// lo: the centres of slices of it, a centimetre deep, resampled every
// hairDown along their line.
func (r *HairRig) chain(hang []bool, y0, lo float64, root int) bool {
	const slice = 0.01
	var line []mh.V3
	for y := y0; y > lo; y -= slice {
		var c mh.V3
		n := 0
		for i, p := range r.pos {
			if hang[i] && p[1] <= y && p[1] > y-slice {
				c = c.Add(p)
				n++
			}
		}
		if n > 0 {
			line = append(line, c.Scale(1/float64(n)))
		}
	}
	if len(line) < 2 {
		return false
	}
	var length float64
	for k := 1; k < len(line); k++ {
		length += line[k].Sub(line[k-1]).Len()
	}
	r.Rows, r.Cols = max(3, int(math.Ceil(length/hairDown))+1), 1
	r.Rest = make([]mh.V3, r.Rows)
	r.inf = make([][]mh.Influence, r.Rows)
	step := length / float64(r.Rows-1)
	k, along := 0, 0.0 // line[k] is along the line
	for i := range r.Rows {
		at := float64(i) * step
		for k+1 < len(line)-1 && along+line[k+1].Sub(line[k]).Len() < at {
			along += line[k+1].Sub(line[k]).Len()
			k++
		}
		seg := line[k+1].Sub(line[k])
		f := 0.0
		if l := seg.Len(); l > 0 {
			f = min(1, max(0, (at-along)/l))
		}
		p := line[k].Add(seg.Scale(f))
		r.Rest[i] = p
		d2 := func(q mh.V3) float64 { return q.Sub(p).Dot(q.Sub(p)) / (step * step * 0.5625) }
		r.inf[i], _ = r.near(hang, d2, func(mh.V3) float64 { return 0 }, root)
	}
	return true
}

// bind binds the hanging vertices below height y0 to the rest cloth.
func (r *HairRig) bind(hang []bool, y0 float64) {
	rx := make([]vec3.T, len(r.Rest))
	for k, p := range r.Rest {
		rx[k] = vec3.T(p)
	}
	r.frames(rx, nil)
	for vi, p := range r.pos {
		if !hang[vi] || p[1] >= y0 {
			continue
		}
		// From the nearest point of the rest cloth.
		best, bestD := 0, math.Inf(1)
		for k, q := range r.Rest {
			if d := q.Sub(p).Dot(q.Sub(p)); d < bestD {
				best, bestD = k, d
			}
		}
		u, v := float64(best%r.Cols), float64(best/r.Cols)
		b := hairBind{v: int32(vi)}
		u, v = r.closest(rx, vec3.T(p), u, v, &b)
		if v <= 0 {
			continue
		}
		g, fd, fa, fn := r.at(rx, &b)
		e := vec3.SubVV(vec3.T(p), g)
		b.off = [3]float64{vec3.IProd(e, fd), vec3.IProd(e, fa), vec3.IProd(e, fn)}
		// Off the grid's edge, the offset would be a lever the grid
		// swings: such a vertex fades back to skinned. A chain's
		// vertices are round it, as far across as out; only beyond its
		// ends are they off it.
		side := math.Hypot(b.off[0], b.off[1])
		if r.Chain() {
			side = math.Abs(b.off[0])
		}
		b.w = smooth01(v) * (1 - smooth01((side-hairEdge)/hairEdge))
		if b.w > 0 {
			r.binds = append(r.binds, b)
		}
	}
	r.onGrid = make([]bool, len(r.pos))
	for _, b := range r.binds {
		r.onGrid[b.v] = b.w >= 1
	}
}

// angleDiff is a - b, wrapped to (-π, π].
func angleDiff(a, b float64) float64 {
	d := math.Mod(a-b, 2*math.Pi)
	if d > math.Pi {
		d -= 2 * math.Pi
	} else if d <= -math.Pi {
		d += 2 * math.Pi
	}
	return d
}

// smooth01 is smoothstep on [0, 1], clamped.
func smooth01(x float64) float64 {
	x = min(1, max(0, x))
	return x * x * (3 - 2*x)
}

// taps sets b's grid points and weights for grid coordinates (u, v):
// Catmull-Rom across and down, the ends repeated.
func (r *HairRig) taps(u, v float64, b *hairBind) {
	cu, wu := crTaps(u, r.Cols)
	cv, wv := crTaps(v, r.Rows)
	b.i0, b.j0 = int32(min(int(math.Floor(v)), r.Rows-2)-1), int32(max(0, min(int(math.Floor(u)), r.Cols-2))-1)
	b.wv, b.wu = wv, wu
	n := 0
	for a := range 4 {
		for c := range 4 {
			b.k[n] = int32(cv[a]*r.Cols + cu[c])
			b.tw[n] = wv[a] * wu[c]
			n++
		}
	}
}

// crTaps are the four points and Catmull-Rom weights at x along a line of
// n points, clamped at the ends.
func crTaps(x float64, n int) (k [4]int, w [4]float64) {
	if n == 1 {
		return k, [4]float64{0, 1, 0, 0}
	}
	i := min(int(math.Floor(x)), n-2)
	t := x - float64(i)
	t2, t3 := t*t, t*t*t
	w = [4]float64{
		(-t3 + 2*t2 - t) / 2,
		(3*t3 - 5*t2 + 2) / 2,
		(-3*t3 + 4*t2 + t) / 2,
		(t3 - t2) / 2,
	}
	for a := range 4 {
		k[a] = min(n-1, max(0, i-1+a))
	}
	return k, w
}

// frames sets each cloth point's directions across (to the next column)
// and down, by central differences, for at. A chain has no next column:
// its direction across is chainAcross turned by its points' bones, xf
// (nil: at rest).
func (r *HairRig) frames(x []vec3.T, xf []mh.Affine) {
	n := len(x)
	if len(r.across) != n {
		r.across, r.down = make([]vec3.T, n), make([]vec3.T, n)
	}
	for i := range r.Rows {
		for j := range r.Cols {
			jl, jr := max(j-1, 0), min(j+1, r.Cols-1)
			iu, id := max(i-1, 0), min(i+1, r.Rows-1)
			k := i*r.Cols + j
			if jr > jl {
				r.across[k] = vec3.DivVS(vec3.SubVV(x[i*r.Cols+jr], x[i*r.Cols+jl]), float64(jr-jl))
			} else if xf == nil {
				r.across[k] = vec3.T(chainAcross)
			} else {
				r.across[k] = vec3.T(skinDir(xf, r.inf[k], chainAcross))
			}
			r.down[k] = vec3.DivVS(vec3.SubVV(x[id*r.Cols+j], x[iu*r.Cols+j]), float64(id-iu))
		}
	}
}

// skinDir is direction d turned by the blended linear part of xf with
// influences inf.
func skinDir(xf []mh.Affine, inf []mh.Influence, d mh.V3) mh.V3 {
	var m mh.M3
	for _, in := range inf {
		for j := range m {
			m[j] += xf[in.Bone].R[j] * in.Weight
		}
	}
	return m.MulV(d)
}

// closest is the grid coordinates near (u, v) of the grid's surface
// point closest to p, by a few Gauss-Newton steps, clamped to the grid,
// with b's taps set for them (frames must have been set for x).
func (r *HairRig) closest(x []vec3.T, p vec3.T, u, v float64, b *hairBind) (float64, float64) {
	for range 6 {
		r.taps(u, v, b)
		var g, du, dv vec3.T
		for t, k := range b.k {
			w := b.tw[t]
			g = vec3.MulAdd(g, w, x[k])
			du = vec3.MulAdd(du, w, r.across[k])
			dv = vec3.MulAdd(dv, w, r.down[k])
		}
		e := vec3.SubVV(p, g)
		a, c, d := vec3.IProd(du, du), vec3.IProd(du, dv), vec3.IProd(dv, dv)
		det := a*d - c*c
		if det < 1e-12 {
			break
		}
		eu, ev := vec3.IProd(e, du), vec3.IProd(e, dv)
		nu := min(float64(r.Cols-1), max(0, u+(d*eu-c*ev)/det))
		nv := min(float64(r.Rows-1), max(0, v+(a*ev-c*eu)/det))
		if math.Abs(nu-u)+math.Abs(nv-v) < 1e-4 {
			u, v = nu, nv
			break
		}
		u, v = nu, nv
	}
	r.taps(u, v, b)
	return u, v
}

// at is the grid's surface point at b's taps, and its frame there: down
// the hair, across it, and out, orthonormal (frames must have been set
// for x).
func (r *HairRig) at(x []vec3.T, b *hairBind) (p, d, a, n vec3.T) {
	for t, k := range b.k {
		w := b.tw[t]
		p = vec3.MulAdd(p, w, x[k])
		d = vec3.MulAdd(d, w, r.down[k])
		a = vec3.MulAdd(a, w, r.across[k])
	}
	n = unitOr(vec3.CProd(d, a), vec3.T{0, 0, -1})
	d = unitOr(d, vec3.T{0, -1, 0})
	a = vec3.CProd(n, d)
	return p, d, a, n
}

func unitOr(v, fallback vec3.T) vec3.T {
	if l := v.Norm(); l > 1e-12 {
		return vec3.DivVS(v, l)
	}
	return fallback
}

// NewCloth is the grid's cloth at rest, its first row pinned, the rest
// held as Hold sets.
func (r *HairRig) NewCloth() *cloth.Cloth {
	rows := make([][]vec3.T, r.Rows)
	for i := range rows {
		rows[i] = make([]vec3.T, r.Cols)
		for j := range r.Cols {
			rows[i][j] = vec3.T(r.Rest[i*r.Cols+j])
		}
	}
	c := cloth.Grid(rows, false, HairGrid)
	r.Hold(c, 0)
	return c
}

// Targets sets c's targets and their normals to the grid's rest points
// skinned by the bone transforms xf.
func (r *HairRig) Targets(c *cloth.Cloth, xf []mh.Affine) {
	for k, p := range r.Rest {
		c.Target[k] = vec3.T(skinPoint(xf, r.inf[k], p))
	}
	if !r.Chain() {
		cloth.GridNormals(c.Target, r.Rows, r.Cols, false, c.Normal)
		return
	}
	// A chain's out is across its line from its bones' across.
	for k := range c.Target {
		iu, id := max(k-1, 0), min(k+1, r.Rows-1)
		down := vec3.SubVV(c.Target[id], c.Target[iu])
		c.Normal[k] = unitOr(vec3.CProd(down, vec3.T(skinDir(xf, r.inf[k], chainAcross))), vec3.T{0, 0, -1})
	}
}

// Hold sets c's holds for a looseness (clothing.DrapeHold.Looseness): at
// 0 its tips may be hairHold from their targets, less further up; looser,
// as clothing.LooseHold scales a skirt's.
func (r *HairRig) Hold(c *cloth.Cloth, loose float64) {
	for k := range c.X {
		i := k / r.Cols
		if i == 0 {
			continue
		}
		down := float64(i) / float64(r.Rows-1)
		c.MaxDist[k], c.Drive[k] = clothing.LooseHold(hairHold*down, hairDrive, down, loose)
	}
}

// Place puts the hair's vertices, into out (made if short): skinned by
// xf, and those bound to the grid on its particles x.
func (r *HairRig) Place(xf []mh.Affine, x []vec3.T, out []mh.V3) []mh.V3 {
	if len(out) != len(r.pos) {
		out = make([]mh.V3, len(r.pos))
	}
	for i, p := range r.pos {
		if !r.onGrid[i] {
			out[i] = skinPoint(xf, r.vinf[i], p)
		}
	}
	r.frames(x, xf)
	for bi := range r.binds {
		b := &r.binds[bi]
		g, d, a, n := r.at(x, b)
		g = vec3.MulAdd(g, b.off[0], d)
		g = vec3.MulAdd(g, b.off[1], a)
		g = vec3.MulAdd(g, b.off[2], n)
		if b.w >= 1 {
			out[b.v] = mh.V3(g)
		} else {
			out[b.v] = out[b.v].Scale(1 - b.w).Add(mh.V3(g).Scale(b.w))
		}
	}
	return out
}

// skinPoint is p skinned by xf with influences inf.
func skinPoint(xf []mh.Affine, inf []mh.Influence, p mh.V3) mh.V3 {
	var t mh.Affine
	for _, in := range inf {
		b, w := &xf[in.Bone], in.Weight
		for j := range t.R {
			t.R[j] += b.R[j] * w
		}
		t.T = t.T.Add(b.T.Scale(w))
	}
	return t.Apply(p)
}

// proxyInfluences are a proxy's vertices' bone influences: the blend of
// its reference vertices' (as mh.Proxy.FitPosed skins them).
func proxyInfluences(sk *mh.Skeleton, p *mh.Proxy, root int) [][]mh.Influence {
	w := sk.Weights
	out := make([][]mh.Influence, len(p.Ref))
	for i, r := range p.Ref {
		out[i] = blend([][]mh.Influence{w[r[0]], w[r[1]], w[r[2]]}, p.Weight[i][:], root)
	}
	return out
}
