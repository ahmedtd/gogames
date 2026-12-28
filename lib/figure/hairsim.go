package figure

// Long hair's simulation (docs/hair.md, "Long loose hair: a guide
// grid"). The part of a long style that hangs below the nape rides on one
// coarse cloth grid: rows down from the nape, columns round the back of
// the head. Each vertex there is bound to a point of the grid's smooth
// surface, with an offset in the grid's frame, so the cards' layers keep
// their spacing however the grid bends. Vertices above the nape stay
// skinned; over the grid's first cell a vertex blends from skinned to
// bound, so there is no seam. The grid's first row is pinned to the
// skinned hair, the rest held near it as loosely as the body's state
// says, as a skirt is.

import (
	"math"

	"github.com/ahmedtd/gogames/lib/cloth"
	"github.com/ahmedtd/gogames/lib/clothing"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/vec3"
)

const (
	// hairAcross and hairDown are the grid's cell sizes at rest, in
	// meters, round the head and down the hair.
	hairAcross = 0.05
	hairDown   = 0.06
	// hairMinHang is how far, in meters, a style must hang below the
	// nape to be simulated.
	hairMinHang = 0.15
	// hairEdge is how far, in meters, a vertex may be beside the grid's
	// surface before it starts to fade to skinned: it fades out over as
	// far again.
	hairEdge = 0.015
	// hairHold is how far, in meters, the hair's tips may be from their
	// skinned place when held (less further up), and hairDrive the rate,
	// per second, they're pulled to it.
	hairHold  = 0.08
	hairDrive = 3
	// hairNape is the bone whose head joint, the middle of the neck, is
	// the grid's first row's height at rest. Higher, at the base of the
	// skull, the hair beside the ears would need the grid to wrap round
	// to them.
	hairNape = "neck02"
)

// HairGrid is how long hair's grid behaves: a light sheet, rigid along
// its lines, soft to fold.
var HairGrid = cloth.GridSpec{Mass: 0.15, Radius: 0.02, Stretch: 0, Shear: 2e-3, Bend: 1, Squeeze: 0.2, Slack: 0.02}

// HairRig simulates a long hairstyle fitted to a body.
type HairRig struct {
	// Rows and Cols are the grid's size; Rest its points at rest, row
	// by row, the first row at the nape.
	Rows, Cols int
	Rest       []mh.V3
	// inf are the grid points' bone influences.
	inf [][]mh.Influence

	// pos are the hair's vertices at rest, vinf their influences.
	pos  []mh.V3
	vinf [][]mh.Influence
	// binds are the vertices on the grid; onGrid marks those wholly on
	// it, which needn't be skinned.
	binds  []hairBind
	onGrid []bool
	// scratch for a pose.
	skin                 []mh.V3
	across, down, normal []vec3.T
}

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
// vertices), joints its joint positions, sk the skeleton. It is nil for a
// style that doesn't hang below the nape.
func NewHairRig(h *Hair, rest []mh.V3, joints []mh.V3, sk *mh.Skeleton) *HairRig {
	if h.Kind != mh.Hair || h.Curly {
		return nil
	}
	nape, head := sk.Bone(hairNape), sk.Bone("head")
	if nape < 0 || head < 0 {
		return nil
	}
	pos := h.Proxy.Fit(rest)
	root := max(sk.Bone("root"), 0)
	vinf := proxyInfluences(sk, h.Proxy, root)
	y0 := joints[sk.Bones[nape].HeadJoint][1]
	hb := sk.Bones[head]
	axis := joints[hb.HeadJoint].Add(joints[hb.TailJoint]).Scale(0.5)

	// The hanging vertices, by angle round the head's vertical axis (0
	// behind, positive to the body's left, +x) and height.
	theta := func(p mh.V3) float64 { return math.Atan2(p[0]-axis[0], -(p[2] - axis[2])) }
	radius := func(p mh.V3) float64 { return math.Hypot(p[0]-axis[0], p[2]-axis[2]) }
	lo := y0
	for _, p := range pos {
		if p[1] < y0 {
			lo = min(lo, p[1])
		}
	}
	if y0-lo < hairMinHang {
		return nil
	}
	lo -= 0.01
	rows := max(3, int(math.Ceil((y0-lo)/hairDown))+1)
	dy := (y0 - lo) / float64(rows-1)
	// The columns span the hair below the first cell: the hair beside
	// the ears, just under the first row, blends mostly skinned.
	tmin, tmax, rsum, n := math.Inf(1), math.Inf(-1), 0.0, 0
	for _, p := range pos {
		if p[1] < y0-dy {
			t := theta(p)
			tmin, tmax = min(tmin, t), max(tmax, t)
			rsum += radius(p)
			n++
		}
	}
	if n == 0 || tmax <= tmin {
		return nil
	}
	rmean := rsum / float64(n)
	r := &HairRig{
		Rows: rows,
		Cols: max(3, int(math.Ceil((tmax-tmin)*rmean/hairAcross))+1),
		pos:  pos,
		vinf: vinf,
	}
	// Columns run from the body's left to its right, so the grid's
	// normals (cloth.GridNormals) face out.
	step := (tmax - tmin) / float64(r.Cols-1)

	// Each grid point is at the hair's mean radius near it, and takes the
	// influences of the hair near it.
	sd := dy * 0.75
	r.Rest = make([]mh.V3, r.Rows*r.Cols)
	r.inf = make([][]mh.Influence, r.Rows*r.Cols)
	for i := range r.Rows {
		y := y0 - float64(i)*dy
		sa := step * rmean * 0.75
		for j := range r.Cols {
			t := tmax - float64(j)*step
			var lists [][]mh.Influence
			var ws []float64
			var wsum, rr float64
			best, bestD := -1, math.Inf(1)
			for vi, p := range pos {
				da := angleDiff(theta(p), t) * rmean / sa
				dd := (p[1] - y) / sd
				d2 := da*da + dd*dd
				if d2 < bestD {
					best, bestD = vi, d2
				}
				if d2 > 9 {
					continue
				}
				w := math.Exp(-d2 / 2)
				wsum += w
				rr += w * radius(p)
				lists, ws = append(lists, vinf[vi]), append(ws, w)
			}
			if wsum < 1e-6 {
				rr, wsum = radius(pos[best]), 1
				lists, ws = [][]mh.Influence{vinf[best]}, []float64{1}
			}
			rr /= wsum
			k := i*r.Cols + j
			r.Rest[k] = mh.V3{axis[0] + rr*math.Sin(t), y, axis[2] - rr*math.Cos(t)}
			r.inf[k] = blend(lists, ws, root)
		}
	}

	// Bind the vertices below the first row.
	rx := make([]vec3.T, len(r.Rest))
	for k, p := range r.Rest {
		rx[k] = vec3.T(p)
	}
	r.frames(rx)
	for vi, p := range pos {
		v := (y0 - p[1]) / dy
		if v <= 0 {
			continue
		}
		v = min(float64(r.Rows-1), v)
		u := min(float64(r.Cols-1), max(0, angleDiff(tmax, theta(p))/step))
		b := hairBind{v: int32(vi)}
		u, v = r.closest(rx, vec3.T(p), u, v, &b)
		if v <= 0 {
			continue
		}
		g, fd, fa, fn := r.at(rx, &b)
		e := vec3.SubVV(vec3.T(p), g)
		b.off = [3]float64{vec3.IProd(e, fd), vec3.IProd(e, fa), vec3.IProd(e, fn)}
		// Off the grid's edge, the offset would be a lever the grid
		// swings: such a vertex fades back to skinned.
		side := math.Hypot(b.off[0], b.off[1])
		b.w = smooth01(v) * (1 - smooth01((side-hairEdge)/hairEdge))
		if b.w > 0 {
			r.binds = append(r.binds, b)
		}
	}
	r.onGrid = make([]bool, len(pos))
	for _, b := range r.binds {
		r.onGrid[b.v] = b.w >= 1
	}
	return r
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
	b.i0, b.j0 = int32(min(int(math.Floor(v)), r.Rows-2)-1), int32(min(int(math.Floor(u)), r.Cols-2)-1)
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

// frames sets each grid point's directions across (to the next column)
// and down, by central differences, and its normal, out, for at.
func (r *HairRig) frames(x []vec3.T) {
	n := len(x)
	if len(r.across) != n {
		r.across, r.down, r.normal = make([]vec3.T, n), make([]vec3.T, n), make([]vec3.T, n)
	}
	for i := range r.Rows {
		for j := range r.Cols {
			jl, jr := max(j-1, 0), min(j+1, r.Cols-1)
			iu, id := max(i-1, 0), min(i+1, r.Rows-1)
			k := i*r.Cols + j
			r.across[k] = vec3.DivVS(vec3.SubVV(x[i*r.Cols+jr], x[i*r.Cols+jl]), float64(jr-jl))
			r.down[k] = vec3.DivVS(vec3.SubVV(x[id*r.Cols+j], x[iu*r.Cols+j]), float64(id-iu))
		}
	}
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
	cloth.GridNormals(c.Target, r.Rows, r.Cols, false, c.Normal)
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
	r.frames(x)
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
