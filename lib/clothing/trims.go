package clothing

import (
	"math"

	"github.com/ahmedtd/vmath/vec3"
)

// Trim kinds, also the kinds of the parts Dress draws them as.
const (
	Lace  = "lace"
	Frill = "frill"
)

// TrimKinds lists the trim kinds, in the editor's order.
var TrimKinds = []string{Lace, Frill}

// TrimSpec is the look of a trim kind.
type TrimSpec struct {
	// Color is the usual colour, linear RGB; Width the usual width, in
	// meters.
	Color [3]float64
	Width float64
	// Repeat is the length, in meters, of one repeat of the trim's
	// pattern along the edge (a lace's scallop), as a fraction of its
	// width.
	Repeat float64
	// Overlap is how much of the width, as a fraction, lies on the cloth,
	// where it is sewn on; the rest stands past the edge.
	Overlap float64
	// Gather, if its Pitch is set, makes the trim a gathered strip of
	// cloth, a frill: Fullness times as long as its edge, folded as a
	// gathered edge is (see gather.go), the folds deepening towards its
	// free edge, which flares out from the body by Flare of the width.
	Gather   GatherSpec
	Fullness float64
	Flare    float64
}

var trimKinds = map[string]TrimSpec{
	// Lace is an ivory band of openwork with a scalloped edge, its
	// pattern drawn by the shader (holes alpha-tested away).
	Lace: {Color: [3]float64{0.78, 0.74, 0.62}, Width: 0.025, Repeat: 0.6, Overlap: 0.15},
	// A frill is a strip of fine cotton, gathered to twice its edge's
	// length where it is sewn on, its free edge falling in soft waves.
	Frill: {Color: [3]float64{0.82, 0.8, 0.75}, Width: 0.03, Repeat: 1, Overlap: 0.15,
		Gather: GatherSpec{Pitch: 0.01, Vary: 0.4}, Fullness: 2, Flare: 0.25},
}

// TrimKind returns the spec of a trim kind.
func TrimKind(kind string) (TrimSpec, bool) {
	t, ok := trimKinds[kind]
	return t, ok
}

const (
	// trimStep is the longest spacing, in meters, of a trim's rows of
	// points along its edge: the geometry stays coarse, its pattern in the
	// shader.
	trimStep = 0.006
	// trimLift lifts the part of a trim past its edge off the garment's
	// surface, in meters, clear of the skin under it. The part sewn on
	// lies trimUnder beneath the cloth, as a trim is sewn to a garment's
	// inside (half the gap the viewer leaves between a garment and the
	// skin), and comes out at the edge level with the cloth's inner
	// face, below a thick material's rim. Its rows are chords between the
	// cloth's vertices, which over a curve go inwards, away from the
	// cloth.
	trimLift  = 0.002
	trimUnder = 0.0004
	// trimSink is how far inside a drape's cloth its trims' parts past
	// the edge lie.
	trimSink = 0.003
	// trimTuck is as much of a trim's sewn-on width, in meters, as is laid
	// under the cloth: the rest is hidden there anyway, and a longer chord
	// would show through where the cloth curves.
	trimTuck = 0.002
	// trimFrame is how far, in meters, along the hem either way a trim's
	// outward direction is taken over.
	trimFrame = 0.012
	// frillRows is how many rows of points a frill has per fold, so its
	// folds are in the geometry, its free edge wavy.
	frillRows = 5
)

// clearTrim lifts pt, a trim's point past its edge at about UV uv, as far
// as it takes to stand trimLift clear of what is under it at rest: the
// cloth there, or else the skin.
func (b *dresser) clearTrim(pt *Point, uv [2]float64) {
	x := (&DressPart{Points: []Point{*pt}}).Place(b.rest, b.restN)[0]
	var ref, n vec3.T
	if ti, w, ok := b.locate(uv); ok {
		ref, n = b.restAt(b.g.Tris[ti], w, [3]int32{}, [3]float64{})
		ref = vec3.AddVV(ref, vec3.MulVS(n, b.thickness(ti)))
	} else {
		s := b.g.Surface
		st, bc, ok := s.Locate(uv)
		if !ok {
			return
		}
		_, _, n = surfaceJacobian(s, int32(st))
		ref = s.PointAt(s.Rest, st, bc)
	}
	if c := vec3.IProd(vec3.SubVV(x, ref), n); c < trimLift {
		pt.Lift += trimLift - c
	}
}

// trimTurn is the sharpest turn, in radians, a trim's line goes round:
// past it, at a slit's tip or a sharp corner, the line ends, and the
// trim on each side of it ends there, where wrapped round it would fold
// over itself.
const trimTurn = 2 * math.Pi / 3

// trimLines joins trimmed segments of one trim into polylines, each with
// the cloth on its left: a segment continues one that ends where it
// starts, unless it turns back sharper than trimTurn.
func trimLines(segs []TrimSeg) [][][2]float64 {
	from := map[[2]float64][]int{}
	to := map[[2]float64]int{}
	into := map[[2]float64]int{} // a segment ending there
	for i, s := range segs {
		from[s.UV[0]] = append(from[s.UV[0]], i)
		to[s.UV[1]]++
		into[s.UV[1]] = i
	}
	// starts reports whether segment i starts a line: where lines meet,
	// or past a sharp turn.
	starts := func(i int) bool {
		a := segs[i].UV[0]
		return len(from[a]) != 1 || to[a] != 1 || segTurn(segs[into[a]].UV, segs[i].UV) > trimTurn
	}
	used := make([]bool, len(segs))
	var lines [][][2]float64
	walk := func(i int) {
		pts := [][2]float64{segs[i].UV[0]}
		for {
			used[i] = true
			end := segs[i].UV[1]
			pts = append(pts, end)
			next := -1
			for _, j := range from[end] {
				if !used[j] {
					next = j
					break
				}
			}
			// Where several meet, or it turns back, the line ends.
			if next < 0 || starts(next) {
				break
			}
			i = next
		}
		lines = append(lines, pts)
	}
	// Open lines from their starts, then loops anywhere.
	for pass := range 2 {
		for i := range segs {
			if !used[i] && (pass == 1 || starts(i)) {
				walk(i)
			}
		}
	}
	return lines
}

// segTurn is the turn from segment a to segment b, which starts where a
// ends, in radians.
func segTurn(a, b [2][2]float64) float64 {
	d1 := [2]float64{a[1][0] - a[0][0], a[1][1] - a[0][1]}
	d2 := [2]float64{b[1][0] - b[0][0], b[1][1] - b[0][1]}
	return math.Abs(math.Atan2(d1[0]*d2[1]-d1[1]*d2[0], d1[0]*d2[0]+d1[1]*d2[1]))
}

// measure subdivides l into steps of at most arcStep in UV and gives each
// point its rest-pose arc length; it returns the total.
func (b *dresser) measure(l *stitchLine) float64 {
	uvs := [][2]float64{l.uv[0]}
	var thread [][2]bool
	for i := 1; i < len(l.uv); i++ {
		a, c := l.uv[i-1], l.uv[i]
		k := max(1, int(math.Ceil(dist2(a, c)/arcStep)))
		for j := 1; j <= k; j++ {
			uvs = append(uvs, lerp2(a, c, float64(j)/float64(k)))
			if l.thread != nil {
				thread = append(thread, l.thread[i-1])
			}
		}
	}
	l.uv, l.thread = uvs, thread
	l.arc = make([]float64, len(uvs))
	for i := 1; i < len(uvs); i++ {
		a, c := uvs[i-1], uvs[i]
		mid := lerp2(a, c, 0.5)
		l.arc[i] = l.arc[i-1] + b.metersAlong(mid, [2]float64{c[0] - a[0], c[1] - a[1]})
	}
	return l.arc[len(l.arc)-1]
}

// trim lays a trim along one polyline of trimmed edges, the cloth on its
// left, into p: a strip from just on the cloth to its width past the
// edge, in rows across it. The rows' inner points lie on the cloth; the
// outer one stands off its edge point by a fixed offset in the garment's
// tangent plane there, so the strip continues the cloth flat, off the
// body where it curves away. The strip's UVs are its own: u counts
// pattern repeats along the edge, v runs from 0 on the cloth to 1 at the
// trim's outer edge.
//
// A frill (spec.Gather set) has rows close enough to hold its folds and
// a fourth point halfway out; its points past the edge lift by the folds
// and the flare, and its UVs are a gathered material's (fold phase,
// depth; see foldUV), for the shader's fold shading. seed varies its
// folds' noise.
func (b *dresser) trim(pts [][2]float64, tr Trim, spec TrimSpec, p *DressPart, seed uint32) {
	l := &stitchLine{uv: pts}
	total := b.measure(l)
	if total <= 0 {
		return
	}
	closed := len(pts) > 2 && pts[0] == pts[len(pts)-1]
	step := trimStep
	var folds gatherLine
	frill := spec.Gather.Pitch > 0
	if frill {
		folds = sampleGather(l, Gather{Fullness: spec.Fullness}, spec.Gather, seed)
		step = min(step, spec.Gather.Pitch*(1-spec.Gather.Vary)/frillRows)
	}
	n := max(1, int(math.Ceil(total/step)))
	// The scale that makes a loop's fold count whole.
	loopFolds := 1.0
	if frill && closed {
		if p := folds.phase[len(folds.phase)-1]; p > 0 {
			loopFolds = max(1, math.Round(p)) / p
		}
	}
	across := b.across(l, 1)
	repeat := spec.Repeat * tr.Width
	// A loop's pattern closes up: a whole number of repeats.
	if closed {
		repeat = total / max(1, math.Round(total/repeat))
	}
	over := spec.Overlap * tr.Width
	// hemVertex is the garment vertex nearest the hem at arc length s.
	hemVertex := func(s float64) int32 {
		q, t := l.at(s)
		ti, _, ok := b.side(q, t, 1)
		if !ok {
			return -1
		}
		pt, _ := b.place(q, ti)
		k := 0
		for j := range 3 {
			if pt.W[j] > pt.W[k] {
				k = j
			}
		}
		return pt.V[k]
	}
	// The frames, every frameStep along the line: from a garment vertex
	// on the hem behind to one ahead, reaching further where the hem's
	// edges are longer (a drape's flared hem) and both are the same.
	nf := max(1, int(math.Ceil(total/trimStep)))
	frameStep := total / float64(nf)
	frames := make([][2]int32, nf+1)
	for j := range frames {
		fs := frameStep * float64(j)
		for reach := trimFrame; ; reach *= 2 {
			frames[j] = [2]int32{hemVertex(max(fs-reach, 0)), hemVertex(min(fs+reach, total))}
			if frames[j][0] != frames[j][1] || reach > total {
				break
			}
		}
	}
	good := func(f [2]int32) bool { return f[0] >= 0 && f[1] >= 0 && f[0] != f[1] }
	var prev []int32
	for i := range n + 1 {
		s := total * float64(i) / float64(n)
		q, t := l.at(s)
		ti, _, ok := b.side(q, t, 1)
		if !ok {
			prev = nil
			continue
		}
		in := across(s)
		u := s / repeat
		lift := trimLift
		if b.sheet {
			// A drape's trim, sewn to its inside, goes on inside it past
			// the edge too: deep enough, where the cloth curves away
			// from the strip's flat run, that where a slit's sides meet
			// it is under the other side.
			lift = -trimSink
		}
		tuck := min(over, trimTuck)
		innerUV := [2]float64{q[0] + in[0]*tuck, q[1] + in[1]*tuck}
		inner, _ := b.place(innerUV, ti)
		inner.Lift = -trimUnder
		edge, _ := b.place(q, ti)
		edge.Lift = 0
		// Out from the edge, along the body, as the cloth would go on: in
		// a frame along the hem, from a garment vertex on it behind to one
		// ahead (trimFrame meters each way), which turns smoothly where the
		// hem bends, as one garment edge's would not.
		outer := edge
		outer.Lift = lift
		// Frames are taken every trimStep and blended between, so the
		// strip turns smoothly however close its rows.
		fj := min(int(s/frameStep), nf-1)
		outer.Frame = frames[fj]
		if frames[fj+1] != outer.Frame && good(frames[fj+1]) && good(outer.Frame) {
			outer.Frame2 = frames[fj+1]
			outer.Mix = min(max(s/frameStep-float64(fj), 0), 1)
		}
		if !good(outer.Frame) {
			// Too short a hem: along the garment edge it is on (the
			// vertices with weight, the one opposite left out), forwards.
			k := 0
			for j := range 3 {
				if edge.W[j] < edge.W[k] {
					k = j
				}
			}
			uv := b.g.TriUVs[ti]
			a, c := (k+1)%3, (k+2)%3
			d := [2]float64{b.g.UVs[uv[c]][0] - b.g.UVs[uv[a]][0], b.g.UVs[uv[c]][1] - b.g.UVs[uv[a]][1]}
			if d[0]*t[0]+d[1]*t[1] < 0 {
				a, c = c, a
			}
			outer.Frame, outer.Mix = [2]int32{edge.V[a], edge.V[c]}, 0
		}
		// The frame's second axis is the normal crossed with the hem's
		// direction: towards the cloth, on its left.
		outer.Off = [2]float64{0, -(tr.Width - over)}
		row := []Point{inner, edge, outer}
		uvs := [][2]float64{{u, 0}, {u, spec.Overlap}, {u, 1}}
		if frill {
			// Past the edge: halfway, and the free edge. The gathers'
			// small folds at the seam open out into waves twice as wide
			// (and so, holding the same fullness, twice as deep) at the
			// free edge, which flares off the body, more in some places
			// than others.
			phase, depth := folds.atArc(s)
			noise := noise1(s/(4*spec.Gather.Pitch), seed+2)
			if closed {
				// A loop's folds close up: a whole number of them, and
				// the noise back to where it began.
				phase *= loopFolds
				_, d0 := folds.atArc(0)
				w := smooth01((s - (total - 4*spec.Gather.Pitch)) / (4 * spec.Gather.Pitch))
				depth += (d0 - depth) * w
				noise += (noise1(0, seed+2) - noise) * w
			}
			// An open line's ends lie flat, so two frills ending
			// together, as at a seam where the pattern wraps round,
			// meet.
			end := 1.0
			if !closed {
				end = smooth01(min(s, total-s) / spec.Gather.Pitch)
			}
			mid := outer
			mid.Off[1] /= 2
			out := tr.Width - over
			flare := spec.Flare * out * (0.5 + noise) * end
			depth *= end
			// None at the seam, where the frill comes out from under the
			// cloth.
			small := func(f float64) float64 { return depth * 1.2 * f * (1 - f) }
			wave := 0.5 + 0.5*math.Cos(math.Pi*phase)
			for k, f := range []float64{0.5, 1} {
				pt := &mid
				if k == 1 {
					pt = &outer
				}
				pt.Lift = lift + small(f)*foldShape(phase) + 2*depth*f*wave + flare*f*f
			}
			row = []Point{inner, edge, mid, outer}
			uvs = [][2]float64{{phase, 0}, {phase, small(0) * FoldDepthUV}, {phase, small(0.5) * FoldDepthUV}, {phase, 0}}
		}
		// The points past the edge clear what lies under them at rest,
		// the skin or other cloth, by trimLift: lying flat out from the
		// edge, they can dip into a body that curves up.
		for k := 2; k < len(row) && !b.sheet; k++ {
			f := float64(k-1) / float64(len(row)-2)
			b.clearTrim(&row[k], [2]float64{q[0] - in[0]*f*(tr.Width-over), q[1] - in[1]*f*(tr.Width-over)})
		}
		first := p.add(row, uvs)
		cur := make([]int32, len(row))
		for k := range cur {
			cur[k] = first + int32(k)
		}
		if i > 0 && prev != nil {
			// The cloth is on the left: faces wind counter-clockwise seen
			// from outside.
			for k := 0; k+1 < len(cur); k++ {
				p.quad(prev[k], prev[k+1], cur[k+1], cur[k])
			}
		}
		prev = cur
	}
}
