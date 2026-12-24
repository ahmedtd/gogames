package clothing

import (
	"image"
	"math"
)

// Body paint is not geometry: a pattern's body-paint triangles and its
// paint strokes are rasterized into a PaintLayer in the skin's UV layout,
// which is composited over the skin's texture. Paint changes the albedo
// and, by its gloss, the skin's specular highlight.

// PaintLayer is body paint rasterized into the skin's UV layout. Row 0 is
// at v = 1, as in the skin's texture.
type PaintLayer struct {
	N int
	// Pix holds paintChans values per texel: premultiplied linear RGB,
	// coverage, and gloss times coverage.
	Pix []float32
}

const paintChans = 5

// NewPaintLayer returns an empty layer of n by n texels.
func NewPaintLayer(n int) *PaintLayer {
	return &PaintLayer{N: n, Pix: make([]float32, paintChans*n*n)}
}

// Empty reports whether nothing is painted.
func (l *PaintLayer) Empty() bool {
	for i := 3; i < len(l.Pix); i += paintChans {
		if l.Pix[i] > 0 {
			return false
		}
	}
	return true
}

// At returns the paint at UV point uv: its colour (linear, not
// premultiplied), coverage and gloss. Colour and gloss are zero where
// nothing is painted.
func (l *PaintLayer) At(uv [2]float64) (c [3]float64, cover, gloss float64) {
	x := min(max(int(uv[0]*float64(l.N)), 0), l.N-1)
	y := min(max(int((1-uv[1])*float64(l.N)), 0), l.N-1)
	p := l.Pix[paintChans*(y*l.N+x):]
	if p[3] <= 0 {
		return c, 0, 0
	}
	a := float64(p[3])
	return [3]float64{float64(p[0]) / a, float64(p[1]) / a, float64(p[2]) / a}, a, float64(p[4]) / a
}

// Add paints p over what is there: its body-paint triangles first, each
// material in its colour, then its strokes in order.
func (l *PaintLayer) Add(p *Pattern) {
	for mi, m := range p.Materials {
		if m.Kind != BodyPaint {
			continue
		}
		spec, _ := m.Spec()
		paint := [4]float64{spec.Color[0], spec.Color[1], spec.Color[2], 1}
		for pi := range p.Pieces {
			pc := &p.Pieces[pi]
			var tris [][3][2]float64
			for ti, t := range pc.Tris {
				if int(pc.TriMat[ti]) == mi {
					tris = append(tris, [3][2]float64{pc.UV[t[0]], pc.UV[t[1]], pc.UV[t[2]]})
				}
			}
			if len(tris) > 0 {
				l.fill(tris, paint, spec.Gloss)
			}
		}
	}
	for _, s := range p.Paint {
		l.stroke(s)
	}
}

// region is the coverage of one coat of paint over a box of texels, so a
// coat that overlaps itself is laid on once.
type region struct {
	x0, y0, w, h int
	cov          []float32
}

// box returns the texel box around UV points pts grown by r, or ok false
// if it misses the layer.
func (l *PaintLayer) box(pts [][2]float64, r float64) (rg region, ok bool) {
	n := float64(l.N)
	u0, u1, v0, v1 := math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
	for _, q := range pts {
		u0, u1 = min(u0, q[0]), max(u1, q[0])
		v0, v1 = min(v0, q[1]), max(v1, q[1])
	}
	r += 1 / n
	x0 := max(int(math.Floor((u0-r)*n)), 0)
	x1 := min(int(math.Ceil((u1+r)*n)), l.N)
	y0 := max(int(math.Floor((1-v1-r)*n)), 0)
	y1 := min(int(math.Ceil((1-v0+r)*n)), l.N)
	if x1 <= x0 || y1 <= y0 {
		return region{}, false
	}
	return region{x0: x0, y0: y0, w: x1 - x0, h: y1 - y0, cov: make([]float32, (x1-x0)*(y1-y0))}, true
}

// texel returns the UV point at the centre of texel (x, y).
func (l *PaintLayer) texel(x, y int) [2]float64 {
	n := float64(l.N)
	return [2]float64{(float64(x) + 0.5) / n, 1 - (float64(y)+0.5)/n}
}

// stroke paints a stroke: a disc of its radius swept along its points,
// with edges antialiased over a texel.
func (l *PaintLayer) stroke(s PaintStroke) {
	if len(s.Points) == 0 || s.Radius <= 0 || s.Color[3] <= 0 {
		return
	}
	rg, ok := l.box(s.Points, s.Radius)
	if !ok {
		return
	}
	n := float64(l.N)
	segs := len(s.Points) - 1
	for i := range max(segs, 1) {
		a, b := s.Points[i], s.Points[min(i+1, segs)]
		sb, ok := l.box([][2]float64{a, b}, s.Radius)
		if !ok {
			continue
		}
		for y := sb.y0; y < sb.y0+sb.h; y++ {
			for x := sb.x0; x < sb.x0+sb.w; x++ {
				d := segDist(a, b, l.texel(x, y))
				c := float32(min(max((s.Radius-d)*n+0.5, 0), 1))
				k := (y-rg.y0)*rg.w + x - rg.x0
				rg.cov[k] = max(rg.cov[k], c)
			}
		}
	}
	l.lay(rg, s.Color, s.Gloss)
}

// fill paints triangles, each counter-clockwise in UV. A texel's
// coverage is the fraction of a grid of samples in it that fall inside
// them, so triangles sharing an edge split its texels between them.
func (l *PaintLayer) fill(tris [][3][2]float64, c [4]float64, gloss float64) {
	const sub = 4 // samples per texel, each way
	var all [][2]float64
	for _, t := range tris {
		all = append(all, t[:]...)
	}
	rg, ok := l.box(all, 0)
	if !ok {
		return
	}
	n := float64(l.N)
	for _, t := range tris {
		tb, ok := l.box(t[:], 0)
		if !ok {
			continue
		}
		for y := tb.y0; y < tb.y0+tb.h; y++ {
			for x := tb.x0; x < tb.x0+tb.w; x++ {
				hits := 0
				for sy := range sub {
					v := 1 - (float64(y)+(float64(sy)+0.5)/sub)/n
					for sx := range sub {
						q := [2]float64{(float64(x) + (float64(sx)+0.5)/sub) / n, v}
						if cross2(t[0], t[1], q) >= 0 && cross2(t[1], t[2], q) >= 0 && cross2(t[2], t[0], q) >= 0 {
							hits++
						}
					}
				}
				if hits > 0 {
					k := (y-rg.y0)*rg.w + x - rg.x0
					rg.cov[k] = min(rg.cov[k]+float32(hits)/(sub*sub), 1)
				}
			}
		}
	}
	l.lay(rg, c, gloss)
}

// lay composites a coat over the layer: colour c (linear RGB and
// opacity) where rg covers.
func (l *PaintLayer) lay(rg region, c [4]float64, gloss float64) {
	for y := range rg.h {
		for x := range rg.w {
			a := rg.cov[y*rg.w+x] * float32(c[3])
			if a <= 0 {
				continue
			}
			p := l.Pix[paintChans*((rg.y0+y)*l.N+rg.x0+x):]
			keep := 1 - a
			for k := range 3 {
				p[k] = float32(c[k])*a + p[k]*keep
			}
			p[3] = a + p[3]*keep
			p[4] = float32(gloss)*a + p[4]*keep
		}
	}
}

// Composite lays the paint over base, an sRGB skin texture of the layer's
// size. It returns the painted texture, and the surface: an image whose
// red channel is the paint's coverage and green its gloss times coverage,
// linear, for shading.
func (l *PaintLayer) Composite(base *image.RGBA) (albedo, surface *image.RGBA) {
	n := l.N
	albedo = image.NewRGBA(image.Rect(0, 0, n, n))
	surface = image.NewRGBA(image.Rect(0, 0, n, n))
	var toLin [256]float32
	for i := range toLin {
		toLin[i] = float32(decodeSRGB(float64(i) / 255))
	}
	var enc [4097]uint8
	for i := range enc {
		enc[i] = uint8(math.Round(255 * encodeSRGB(float64(i)/4096)))
	}
	b := base.Bounds()
	for y := range n {
		src := base.Pix[(b.Min.Y+y)*base.Stride+4*b.Min.X:]
		dst := albedo.Pix[y*albedo.Stride:]
		sf := surface.Pix[y*surface.Stride:]
		for x := range n {
			p := l.Pix[paintChans*(y*n+x):]
			s, d := src[4*x:4*x+4], dst[4*x:4*x+4]
			sf[4*x+3] = 255
			if p[3] <= 0 {
				copy(d, s)
				continue
			}
			keep := 1 - p[3]
			for k := range 3 {
				c := p[k] + toLin[s[k]]*keep
				d[k] = enc[min(max(int(c*4096+0.5), 0), 4096)]
			}
			d[3] = s[3]
			sf[4*x] = uint8(min(max(math.Round(255*float64(p[3])), 0), 255))
			sf[4*x+1] = uint8(min(max(math.Round(255*float64(p[4])), 0), 255))
		}
	}
	return albedo, surface
}

func decodeSRGB(c float64) float64 {
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func encodeSRGB(c float64) float64 {
	if c <= 0.0031308 {
		return 12.92 * c
	}
	return 1.055*math.Pow(c, 1/2.4) - 0.055
}
