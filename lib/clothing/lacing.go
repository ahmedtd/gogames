package clothing

import (
	"fmt"
	"math"

	"github.com/ahmedtd/vmath/vec3"
)

// Lacing kinds.
const (
	Cord   = "cord"   // a round cord
	Ribbon = "ribbon" // a flat ribbon
)

// LacingKinds lists the lacing kinds, in the editor's order.
var LacingKinds = []string{Cord, Ribbon}

// Lacing is a cord or ribbon threaded through eyelets in order. Its
// eyelets may be on different pieces, so it belongs to the pattern.
type Lacing struct {
	Kind string `json:"kind"`
	// Color is linear RGB, each in [0, 1].
	Color [3]float64 `json:"color"`
	// Width is the cord's thickness or the ribbon's width, in meters.
	Width float64 `json:"width"`
	// Eyelets are the UV points of the eyelet decorations it goes
	// through, in order; each span joins two in a row.
	Eyelets [][2]float64 `json:"eyelets"`
	// Under marks the spans that pass under the cloth, which don't show.
	// It is nil or has one entry per span.
	Under []bool `json:"under,omitempty"`
}

// Hidden reports whether span i (from Eyelets[i] to Eyelets[i+1]) passes
// under the cloth.
func (l *Lacing) Hidden(i int) bool { return i < len(l.Under) && l.Under[i] }

// LacingSpec is the look of a lacing kind.
type LacingSpec struct {
	Color [3]float64 // usual colour, linear RGB
	Width float64    // usual width, in meters
}

var lacingKinds = map[string]LacingSpec{
	Cord:   {Color: [3]float64{0.8, 0.74, 0.6}, Width: 0.003},
	Ribbon: {Color: [3]float64{0.04, 0.16, 0.07}, Width: 0.01},
}

// LacingKind returns a lacing kind's spec.
func LacingKind(kind string) (LacingSpec, bool) {
	s, ok := lacingKinds[kind]
	return s, ok
}

// MaxLacingWidth is the widest lacing, in meters.
const MaxLacingWidth = 0.03

// DefaultLacing is kind in its usual colour and width, through no
// eyelets yet.
func DefaultLacing(kind string) Lacing {
	spec, _ := LacingKind(kind)
	return Lacing{Kind: kind, Color: spec.Color, Width: spec.Width}
}

// validateLaces checks each lacing's style, and that it goes through
// eyelets of the pattern.
func (p *Pattern) validateLaces() []error {
	if len(p.Laces) == 0 {
		return nil
	}
	eyelets := map[[2]float64]bool{}
	for _, pc := range p.Pieces {
		for _, d := range pc.Decor {
			if d.Kind == Eyelet {
				eyelets[d.UV] = true
			}
		}
	}
	var errs []error
	for li, l := range p.Laces {
		bad := func(f string, args ...any) {
			errs = append(errs, fmt.Errorf("lacing %d: "+f, append([]any{li}, args...)...))
		}
		if _, ok := LacingKind(l.Kind); !ok {
			bad("unknown kind %q", l.Kind)
		}
		for _, c := range l.Color {
			if !finite(c) || c < 0 || c > 1 {
				bad("colour %v", l.Color)
				break
			}
		}
		if !finite(l.Width) || l.Width <= 0 || l.Width > MaxLacingWidth {
			bad("width %v", l.Width)
		}
		if len(l.Eyelets) < 2 {
			bad("%d eyelets", len(l.Eyelets))
		}
		if l.Under != nil && len(l.Under) != len(l.Eyelets)-1 {
			bad("%d under flags for %d spans", len(l.Under), len(l.Eyelets)-1)
		}
		for i, e := range l.Eyelets {
			if !eyelets[e] {
				bad("point %d %v is not an eyelet", i, e)
				break
			}
			if i > 0 && e == l.Eyelets[i-1] {
				bad("point %d repeats the one before", i)
				break
			}
		}
	}
	return errs
}

const (
	// laceStep is the spacing, in meters, of a span's rows.
	laceStep = 0.003
	// laceGap is how far a span stays off the skin where it crosses a
	// gap between pieces: room for a garment under it.
	laceGap = 0.003
	// laceSides is the number of sides of a cord.
	laceSides = 6
	// laceTaper is how far, in meters, a ribbon narrows to go through an
	// eyelet, and a cord rises from it.
	laceTaper = 0.006
	// ribbonThick is a ribbon's thickness, in meters, standing it off what
	// it lies on.
	ribbonThick = 0.0003
)

// laceEnd is where a span meets an eyelet: the garment point under it at
// rest, and the lift that puts the lacing's middle at the cloth's top.
type laceEnd struct {
	ti   int
	w    [3]float64
	lift float64
	pos  vec3.T
	n    vec3.T
	hole float64 // the eyelet's hole radius, in meters
}

// lace adds lacing l's visible spans to p, and returns how many spans it
// left out because an end is off the garment.
//
// A span blends the points at its two eyelets, so it follows the garment
// as it moves. Lifted along the blended normal, it is pulled taut over
// what lies under it at rest: the cloth, or across a gap the skin plus
// laceGap. Its lift is the upper hull of those obstacles' heights, as a
// string pulled tight over them takes.
func (b *dresser) lace(l Lacing, p *DressPart) int {
	holes := map[[2]float64]float64{}
	for _, d := range b.g.Decor {
		if s, ok := decorations[d.Kind]; ok && s.Hole > 0 {
			holes[d.UV] = s.Hole * d.Size
		}
	}
	end := func(uv [2]float64) (laceEnd, bool) {
		ti, w, ok := b.locate(uv)
		if !ok {
			return laceEnd{}, false
		}
		pos, n := b.restAt(b.g.Tris[ti], w, [3]int32{}, [3]float64{})
		return laceEnd{ti: ti, w: w, lift: b.thickness(ti) + layerGap, pos: pos, n: n, hole: holes[uv]}, true
	}
	skipped := 0
	for i := 0; i+1 < len(l.Eyelets); i++ {
		if l.Hidden(i) {
			continue
		}
		a, okA := end(l.Eyelets[i])
		c, okC := end(l.Eyelets[i+1])
		if !okA || !okC {
			skipped++
			continue
		}
		b.span(l, i, a, c, l.Eyelets[i], l.Eyelets[i+1], p)
	}
	return skipped
}

// restPose sets b.rest and b.restN, the garment on the unmorphed skin
// with d's gathers displaced, if they aren't yet.
func (b *dresser) restPose(d *Dressing) {
	if b.rest != nil {
		return
	}
	b.rest = b.g.Fit(b.g.Surface.Rest)
	d.Displace(b.rest)
	b.restN = d.Normals(b.rest)
}

// restAt is the rest-pose position and normal of the blend of garment
// vertices v (weights w) and v2 (weights w2), as Place blends them.
func (b *dresser) restAt(v [3]int32, w [3]float64, v2 [3]int32, w2 [3]float64) (vec3.T, vec3.T) {
	var x, n vec3.T
	acc := func(vs [3]int32, ws [3]float64) {
		for k, vi := range vs {
			if ws[k] != 0 {
				x = vec3.AddVV(x, vec3.MulVS(b.rest[vi], ws[k]))
				n = vec3.AddVV(n, vec3.MulVS(b.restN[vi], ws[k]))
			}
		}
	}
	acc(v, w)
	acc(v2, w2)
	if n.Norm() > 0 {
		n = vec3.Normalize(n)
	}
	return x, n
}

// span adds visible span si, from eyelet a (at UV ua) to eyelet c (at
// uc), to p.
func (b *dresser) span(l Lacing, si int, a, c laceEnd, ua, uc [2]float64, p *DressPart) {
	ta, tc := b.g.Tris[a.ti], b.g.Tris[c.ti]
	length := vec3.SubVV(a.pos, c.pos).Norm()
	n := max(2, int(math.Ceil(length/laceStep)))
	// The cross-section's frame runs from a's heaviest vertex to c's.
	heavy := func(t [3]int32, w [3]float64) int32 {
		k := 0
		for j := range 3 {
			if w[j] > w[k] {
				k = j
			}
		}
		return t[k]
	}
	frame := [2]int32{heavy(ta, a.w), heavy(tc, c.w)}
	// Clearance over the obstacle at each row, above the straight blend.
	clear := make([]float64, n+1)
	base := make([]float64, n+1)
	for i := range clear {
		t := float64(i) / float64(n)
		base[i] = a.lift*(1-t) + c.lift*t
		if i == 0 || i == n {
			continue
		}
		x, nrm := b.restAt(ta, scale3(a.w, 1-t), tc, scale3(c.w, t))
		top := vec3.AddVV(x, vec3.MulVS(nrm, base[i]))
		ref, ok := b.under(lerp2(ua, uc, t))
		if !ok {
			continue
		}
		clear[i] = max(0, vec3.IProd(vec3.SubVV(ref, top), nrm))
	}
	lift := tautHull(clear)
	// Rows: arc length, for UVs and the ends' taper.
	r := l.Width / 2
	ribbon := l.Kind == Ribbon
	sides, taper, stack := laceSides, laceTaper, 0.0
	if ribbon {
		// A wide ribbon narrows over a longer way. Spans cross near the
		// eyelets: every other one lies on top.
		sides, taper = 2, max(laceTaper, l.Width)
		stack = 2 * ribbonThick * float64(si%2)
	}
	var prev int32 = -1
	arc := 0.0
	for i := 0; i <= n; i++ {
		t := float64(i) / float64(n)
		s := length * t
		if i > 0 {
			arc += length / float64(n)
		}
		// Rising out of the eyelets: 0 at each end, 1 a taper away.
		e := smooth01(min(s, length-s) / taper)
		pt := Point{V: ta, W: scale3(a.w, 1-t), V2: tc, W2: scale3(c.w, t), Frame: frame}
		if frame[0] == frame[1] {
			pt.Frame = [2]int32{}
		}
		centre := base[i] + lift[i]
		first := int32(len(p.Points))
		if ribbon {
			hole := a.hole*(1-t) + c.hole*t
			if hole == 0 {
				hole = r
			}
			hw := hole + (r-hole)*e
			for k, side := range []float64{-1, 1} {
				q := pt
				q.Lift = centre + (ribbonThick+stack)*e
				q.Off = [2]float64{0, side * hw}
				p.Points = append(p.Points, q)
				p.UVs = append(p.UVs, [2]float64{arc / l.Width, float64(k)})
			}
		} else {
			for k := range sides {
				ang := 2 * math.Pi * float64(k) / float64(sides)
				q := pt
				q.Lift = centre + r*e + r*math.Sin(ang)
				q.Off = [2]float64{0, r * math.Cos(ang)}
				p.Points = append(p.Points, q)
				p.UVs = append(p.UVs, [2]float64{arc / l.Width, float64(k) / float64(sides)})
			}
			// The seam's second UV, so the strands' pattern wraps.
			p.UVs = append(p.UVs, [2]float64{arc / l.Width, 1})
		}
		if prev >= 0 {
			if ribbon {
				f := [][3]int32{{prev, prev + 1, first + 1}, {prev, first + 1, first}}
				p.Faces = append(p.Faces, f...)
				uv0, uv1 := int32(len(p.UVs))-4, int32(len(p.UVs))-2
				p.FaceUVs = append(p.FaceUVs, [3]int32{uv0, uv0 + 1, uv1 + 1}, [3]int32{uv0, uv1 + 1, uv1})
			} else {
				uvRow := int32(sides + 1)
				uv1 := int32(len(p.UVs)) - uvRow
				uv0 := uv1 - uvRow
				for k := range int32(sides) {
					k1 := (k + 1) % int32(sides)
					a0, a1, c0, c1 := prev+k, prev+k1, first+k, first+k1
					p.Faces = append(p.Faces, [3]int32{a0, a1, c1}, [3]int32{a0, c1, c0})
					p.FaceUVs = append(p.FaceUVs, [3]int32{uv0 + k, uv0 + k + 1, uv1 + k + 1}, [3]int32{uv0 + k, uv1 + k + 1, uv1 + k})
				}
			}
		}
		prev = first
	}
}

// under is the rest-pose point a lacing must stay over at uv: the cloth's
// top, or across a gap the skin plus laceGap.
func (b *dresser) under(uv [2]float64) (vec3.T, bool) {
	if ti, w, ok := b.locate(uv); ok {
		x, n := b.restAt(b.g.Tris[ti], w, [3]int32{}, [3]float64{})
		return vec3.AddVV(x, vec3.MulVS(n, b.thickness(ti)+layerGap)), true
	}
	s := b.g.Surface
	st, bc, ok := s.Locate(uv)
	if !ok {
		return vec3.T{}, false
	}
	_, _, n := surfaceJacobian(s, int32(st))
	return vec3.AddVV(s.PointAt(s.Rest, st, bc), vec3.MulVS(n, laceGap)), true
}

// tautHull is the upper concave hull of heights h at evenly spaced
// points, its ends held at their heights: a string pulled tight over
// obstacles that high.
func tautHull(h []float64) []float64 {
	n := len(h)
	var hull []int
	for i := range n {
		for len(hull) >= 2 {
			p, q := hull[len(hull)-2], hull[len(hull)-1]
			// Drop q if it is on or below the line from p to i.
			if (h[q]-h[p])*float64(i-p) <= (h[i]-h[p])*float64(q-p) {
				hull = hull[:len(hull)-1]
				continue
			}
			break
		}
		hull = append(hull, i)
	}
	out := make([]float64, n)
	for j := 1; j < len(hull); j++ {
		p, q := hull[j-1], hull[j]
		for i := p; i <= q; i++ {
			t := float64(i-p) / float64(max(1, q-p))
			out[i] = h[p]*(1-t) + h[q]*t
		}
	}
	if len(hull) == 1 {
		out[0] = h[0]
	}
	return out
}

func scale3(w [3]float64, k float64) [3]float64 { return [3]float64{w[0] * k, w[1] * k, w[2] * k} }

// smooth01 is smoothstep on [0, 1], clamped.
func smooth01(x float64) float64 {
	x = min(1, max(0, x))
	return x * x * (3 - 2*x)
}
