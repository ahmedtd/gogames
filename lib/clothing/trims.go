package clothing

import "math"

// Trim kinds, also the kinds of the parts Dress draws them as.
const (
	Lace = "lace"
)

// TrimKinds lists the trim kinds, in the editor's order.
var TrimKinds = []string{Lace}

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
}

var trimKinds = map[string]TrimSpec{
	// Lace is an ivory band of openwork with a scalloped edge, its
	// pattern drawn by the shader (holes alpha-tested away).
	Lace: {Color: [3]float64{0.78, 0.74, 0.62}, Width: 0.025, Repeat: 0.6, Overlap: 0.15},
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
	// trimLift lifts a trim off the cloth it is sewn to, in meters: its
	// rows are chords between the cloth's own vertices, and over a curve
	// the cloth would show through a closer one.
	trimLift = 0.0008
	// trimFrame is how far, in meters, along the hem either way a trim's
	// outward direction is taken over.
	trimFrame = 0.012
)

// trimLines joins trimmed segments of one trim into polylines, each with
// the cloth on its left: a segment continues one that ends where it
// starts.
func trimLines(segs []TrimSeg) [][][2]float64 {
	from := map[[2]float64][]int{}
	to := map[[2]float64]int{}
	for i, s := range segs {
		from[s.UV[0]] = append(from[s.UV[0]], i)
		to[s.UV[1]]++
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
			// Where several meet, the line ends.
			if next < 0 || len(from[end]) != 1 || to[end] != 1 {
				break
			}
			i = next
		}
		lines = append(lines, pts)
	}
	// Open lines from their starts, then loops anywhere.
	for pass := range 2 {
		for i, s := range segs {
			if !used[i] && (pass == 1 || len(from[s.UV[0]]) != 1 || to[s.UV[0]] != 1) {
				walk(i)
			}
		}
	}
	return lines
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
func (b *dresser) trim(pts [][2]float64, tr Trim, spec TrimSpec, p *DressPart) {
	l := &stitchLine{uv: pts}
	total := b.measure(l)
	if total <= 0 {
		return
	}
	closed := len(pts) > 2 && pts[0] == pts[len(pts)-1]
	n := max(1, int(math.Ceil(total/trimStep)))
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
	var prev [3]int32
	for i := range n + 1 {
		s := total * float64(i) / float64(n)
		q, t := l.at(s)
		ti, _, ok := b.side(q, t, 1)
		if !ok {
			prev[0] = -1
			continue
		}
		step := across(s)
		u := s / repeat
		lift := b.thickness(ti) + trimLift
		innerUV := [2]float64{q[0] + step[0]*over, q[1] + step[1]*over}
		inner, at := b.place(innerUV, ti)
		inner.Lift = b.thickness(at) + trimLift
		edge, _ := b.place(q, ti)
		edge.Lift = lift
		// Out from the edge, along the body, as the cloth would go on: in
		// a frame along the hem, from a garment vertex on it behind to one
		// ahead (trimFrame meters each way), which turns smoothly where the
		// hem bends, as one garment edge's would not.
		outer := edge
		outer.Frame = [2]int32{hemVertex(max(s-trimFrame, 0)), hemVertex(min(s+trimFrame, total))}
		if outer.Frame[0] < 0 || outer.Frame[1] < 0 || outer.Frame[0] == outer.Frame[1] {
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
			outer.Frame = [2]int32{edge.V[a], edge.V[c]}
		}
		// The frame's second axis is the normal crossed with the hem's
		// direction: towards the cloth, on its left.
		outer.Off = [2]float64{0, -(tr.Width - over)}
		row := p.add([]Point{inner, edge, outer}, [][2]float64{{u, 0}, {u, spec.Overlap}, {u, 1}})
		cur := [3]int32{row, row + 1, row + 2}
		if i > 0 && prev[0] >= 0 {
			// The cloth is on the left: faces wind counter-clockwise seen
			// from outside.
			p.quad(prev[0], prev[1], cur[1], cur[0])
			p.quad(prev[1], prev[2], cur[2], cur[1])
		}
		prev = cur
	}
}
