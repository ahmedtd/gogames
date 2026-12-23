package main

// The construction mode's UV view: the body's UV map, with the garment's
// pieces on it, drawn on the CPU into an image that is uploaded like the
// panel. The backdrop (the skin texture, the body's triangles and the
// island borders) is cached until the view moves.

import (
	"image"
	"image/color"
	"math"
	"slices"

	"github.com/ahmedtd/gogames/lib/clothing"
)

// uvView maps UV to pixels: centre is the UV point at the image centre,
// scale is pixels per UV unit. v runs up the screen.
type uvView struct {
	centre [2]float64
	scale  float64
	w, h   int

	img      *image.RGBA
	backdrop *image.RGBA
	// backKey is the view the backdrop was drawn for.
	backKey [4]float64
	tex     *image.RGBA // the skin texture, or nil
	texGen  int         // bumps when tex changes
	backGen int
	// focus, if set, is a u, v and zoom to show once the size is known
	// (-uvfocus).
	focus *[3]float64
}

// setTexture changes the backdrop's skin texture.
func (v *uvView) setTexture(img *image.RGBA) {
	v.tex = img
	v.texGen++
}

func (v *uvView) toPx(uv [2]float64) (float64, float64) {
	return float64(v.w)/2 + (uv[0]-v.centre[0])*v.scale, float64(v.h)/2 - (uv[1]-v.centre[1])*v.scale
}

func (v *uvView) toUV(x, y float64) [2]float64 {
	return [2]float64{v.centre[0] + (x-float64(v.w)/2)/v.scale, v.centre[1] - (y-float64(v.h)/2)/v.scale}
}

// fit shows the whole UV square.
func (v *uvView) fit() {
	v.centre = [2]float64{0.5, 0.5}
	v.scale = 0.96 * float64(min(v.w, v.h))
}

// zoom scales the view by f about pixel (x, y).
func (v *uvView) zoom(f, x, y float64) {
	at := v.toUV(x, y)
	v.scale = min(max(v.scale*f, 0.5*float64(min(v.w, v.h))), 200*float64(min(v.w, v.h)))
	after := v.toUV(x, y)
	v.centre[0] += at[0] - after[0]
	v.centre[1] += at[1] - after[1]
}

func (v *uvView) pan(dx, dy float64) {
	v.centre[0] -= dx / v.scale
	v.centre[1] += dy / v.scale
}

// resize sets the view's size, keeping its centre and fitting the first
// time.
func (v *uvView) resize(w, h int) {
	if w == v.w && h == v.h {
		return
	}
	first := v.w == 0
	v.w, v.h = w, h
	v.img = image.NewRGBA(image.Rect(0, 0, w, h))
	v.backdrop = nil
	if first {
		v.fit()
		if f := v.focus; f != nil {
			v.centre = [2]float64{f[0], f[1]}
			v.scale *= f[2]
		}
	}
}

// UI colours.
var (
	uvBG        = color.RGBA{18, 19, 22, 255}
	uvWire      = color.RGBA{255, 255, 255, 22}
	uvBorder    = color.RGBA{230, 170, 70, 200}
	uvOpen      = color.RGBA{220, 80, 80, 220}
	uvOutline   = color.RGBA{235, 238, 242, 255}
	uvSelected  = color.RGBA{255, 200, 90, 255}
	uvOverlap   = color.RGBA{255, 60, 60, 255}
	uvStitch    = color.RGBA{120, 230, 140, 255}
	uvTriWire   = color.RGBA{255, 255, 255, 40}
	uvHatch     = color.RGBA{120, 200, 255, 150}
	uvDraft     = color.RGBA{140, 200, 255, 255}
	uvGuide     = color.RGBA{255, 90, 210, 255}
	uvGuideSel  = color.RGBA{255, 200, 245, 255}
	uvSnap      = color.RGBA{255, 255, 255, 255}
	uvPartner   = color.RGBA{80, 230, 230, 255}
	uvRivet     = color.RGBA{200, 205, 215, 255}
	uvBrushRing = color.RGBA{255, 255, 255, 150}
)

// materialUI is a material's fill in the UV view.
func materialUI(name string) color.RGBA {
	switch name {
	case clothing.Nylon:
		return color.RGBA{40, 44, 70, 170}
	case clothing.Leather:
		return color.RGBA{150, 80, 35, 190}
	case clothing.BodyPaint:
		return color.RGBA{200, 60, 160, 150}
	}
	return color.RGBA{128, 128, 128, 170}
}

// draw redraws the view of e.
func (v *uvView) draw(e *editor) {
	if v.img == nil {
		return
	}
	key := [4]float64{v.centre[0], v.centre[1], v.scale, float64(v.texGen)}
	if v.backdrop == nil || key != v.backKey || v.backGen != v.texGen {
		v.drawBackdrop(e.surf)
		v.backKey, v.backGen = key, v.texGen
	}
	copy(v.img.Pix, v.backdrop.Pix)

	for _, p := range e.pieces {
		v.drawPiece(e, p)
	}
	if e.tool == toolMaterial {
		if p, tris := e.selectedRegion(); p != nil {
			for _, s := range regionBorder(p.pc, tris) {
				v.line(s[0], s[1], 3, uvSelected, 0)
			}
		}
	}
	for gi, cs := range e.curves() {
		col, width := uvGuide, 1.5
		if slices.Contains(e.gsel, gi) {
			col, width = uvGuideSel, 2.5
		}
		for _, cv := range cs {
			n := len(cv.UV)
			for i := 1; i < n; i++ {
				v.line(cv.UV[i-1], cv.UV[i], width, col, 0)
			}
			if cv.Closed {
				v.line(cv.UV[n-1], cv.UV[0], width, col, 0)
			}
		}
	}
	if e.sewing && e.hoverOK {
		v.line(e.sewFrom, e.hover, 2, uvStitch, 5)
	}
	if len(e.trace) > 0 {
		for i := 1; i < len(e.trace); i++ {
			v.line(e.trace[i-1], e.trace[i], 2, uvDraft, 0)
		}
		if e.hoverOK {
			v.line(e.trace[len(e.trace)-1], e.hover, 1, uvDraft, 6)
		}
		for _, q := range e.trace {
			v.dot(q, 3, uvDraft)
		}
	}
	if len(e.draft) > 0 {
		for i := 1; i < len(e.draft); i++ {
			v.line(e.draft[i-1], e.draft[i], 2, uvDraft, 0)
		}
		if e.hoverOK {
			v.line(e.draft[len(e.draft)-1], e.hover, 1, uvDraft, 6)
		}
		for _, q := range e.draft {
			v.dot(q, 3, uvDraft)
		}
	}
	if e.hoverOK {
		switch {
		case e.tool == toolMaterial:
			if r, ok := e.regionAt(e.hover); ok {
				if p, tris := e.regionTris(r); p != nil {
					for _, s := range regionBorder(p.pc, tris) {
						v.line(s[0], s[1], 1.5, uvBrushRing, 0)
					}
				}
			}
			v.dot(e.hover, 2, uvSnap)
		case e.tool == toolRelax && e.single:
			if p, ti := e.hoverTri(); p != nil {
				t := p.pc.Tris[ti]
				for k := range 3 {
					v.line(p.pc.UV[t[k]], p.pc.UV[t[(k+1)%3]], 2, uvBrushRing, 0)
				}
			} else {
				v.dot(e.hover, 2, uvSnap)
			}
		case e.tool == toolRelax || e.tool == toolPaint:
			v.ring(e.hover, e.brush*v.scale, uvBrushRing)
		case e.hoverKind != "":
			v.square(e.hover, 4, uvSnap)
		default:
			v.dot(e.hover, 2, uvSnap)
		}
		if e.partnerOK {
			v.cross(e.partner, 6, uvPartner)
		}
	}
}

// drawBackdrop draws the dimmed skin texture, the body's triangles and the
// island borders.
func (v *uvView) drawBackdrop(s *clothing.Surface) {
	b := image.NewRGBA(image.Rect(0, 0, v.w, v.h))
	for i := 0; i < len(b.Pix); i += 4 {
		b.Pix[i], b.Pix[i+1], b.Pix[i+2], b.Pix[i+3] = uvBG.R, uvBG.G, uvBG.B, 255
	}
	if t := v.tex; t != nil {
		tw, th := t.Rect.Dx(), t.Rect.Dy()
		for y := range v.h {
			uv0 := v.toUV(0, float64(y)+0.5)
			if uv0[1] < 0 || uv0[1] >= 1 {
				continue
			}
			ty := min(int((1-uv0[1])*float64(th)), th-1)
			row := b.Pix[y*b.Stride:]
			for x := range v.w {
				u := v.centre[0] + (float64(x)+0.5-float64(v.w)/2)/v.scale
				if u < 0 || u >= 1 {
					continue
				}
				tx := min(int(u*float64(tw)), tw-1)
				o := ty*t.Stride + tx*4
				row[4*x] = uint8(uint16(t.Pix[o]) * 2 / 5)
				row[4*x+1] = uint8(uint16(t.Pix[o+1]) * 2 / 5)
				row[4*x+2] = uint8(uint16(t.Pix[o+2]) * 2 / 5)
			}
		}
	}
	keep := v.img
	v.img = b
	if s != nil {
		// Body triangles, if they are big enough to see.
		if v.scale > 1500 {
			for _, t := range s.TriUVs {
				for k := range 3 {
					a, c := t[k], t[(k+1)%3]
					if a < c {
						v.line(s.UVs[a], s.UVs[c], 1, uvWire, 0)
					}
				}
			}
		}
		for _, sm := range s.Seams {
			v.line(s.UVs[sm.A[0]], s.UVs[sm.A[1]], 1, uvBorder, 0)
			v.line(s.UVs[sm.B[0]], s.UVs[sm.B[1]], 1, uvBorder, 0)
		}
		for _, o := range s.Open {
			v.line(s.UVs[o[0]], s.UVs[o[1]], 1, uvOpen, 0)
		}
	}
	v.img = keep
	v.backdrop = b
}

func (v *uvView) drawPiece(e *editor, p *edPiece) {
	pc := p.pc
	for ti, t := range pc.Tris {
		c := materialUI(e.materials[pc.TriMat[ti]])
		v.tri(pc.UV[t[0]], pc.UV[t[1]], pc.UV[t[2]], c, pc.Relax[ti])
	}
	if v.scale*p.out.Edge > 6 {
		for _, t := range pc.Tris {
			for k := range 3 {
				v.line(pc.UV[t[k]], pc.UV[t[(k+1)%3]], 1, uvTriWire, 0)
			}
		}
	}
	col, width := uvOutline, 1.5
	if p.id == e.sel {
		col, width = uvSelected, 2.5
	}
	if p.overlap {
		col = uvOverlap
	}
	poly := p.out.Poly
	for i := range poly {
		a, b := poly[i], poly[(i+1)%len(poly)]
		switch {
		case p.out.BareAt(i):
			// Sewn, with the thread on the other side.
			v.line(a, b, width, uvStitch, 0)
		case p.out.Stitched[i]:
			// The thread, drawn just inside this piece (the outline is
			// counter-clockwise, so inside is to the left).
			d := sub2(b, a)
			l := math.Hypot(d[0], d[1])
			in := [2]float64{-d[1] / l * 2.5 / v.scale, d[0] / l * 2.5 / v.scale}
			v.line(a, b, width, col, 0)
			v.line([2]float64{a[0] + in[0], a[1] + in[1]}, [2]float64{b[0] + in[0], b[1] + in[1]}, width+1, uvStitch, 5)
		default:
			v.line(a, b, width, col, 0)
		}
	}
	// Lines: thread drawn beside each stitched segment, on the sides
	// that have it.
	for _, ln := range p.out.Lines {
		for i := range len(ln.Pts) - 1 {
			a, b := ln.Pts[i], ln.Pts[i+1]
			v.line(a, b, width-0.5, col, 0)
			if !ln.Stitched[i] {
				continue
			}
			d := sub2(b, a)
			l := math.Hypot(d[0], d[1])
			left := [2]float64{-d[1] / l * 2.5 / v.scale, d[0] / l * 2.5 / v.scale}
			for side, f := range [2]float64{1, -1} {
				if ln.BareAt(i, side) {
					continue
				}
				o := [2]float64{left[0] * f, left[1] * f}
				v.line([2]float64{a[0] + o[0], a[1] + o[1]}, [2]float64{b[0] + o[0], b[1] + o[1]}, width+1, uvStitch, 5)
			}
		}
	}
	if p.id == e.sel && e.tool == toolEdit {
		p.eachPoint(func(_ dragRef, q [2]float64) { v.square(q, 3, col) })
	}
	for _, d := range pc.Decor {
		r := max(3, d.Size*uvPerMeter/2*v.scale)
		v.ring(d.UV, r, uvRivet)
		if d.Kind == "brad" {
			v.ring(d.UV, r*0.6, uvRivet)
		} else {
			v.dot(d.UV, 1.5, uvRivet)
		}
	}
}

// --- Rasterizing ---

// blend mixes c over pixel (x, y) at coverage a in [0, 1].
func (v *uvView) blend(x, y int, c color.RGBA, a float64) {
	if x < 0 || y < 0 || x >= v.w || y >= v.h || a <= 0 {
		return
	}
	a *= float64(c.A) / 255
	o := y*v.img.Stride + 4*x
	px := v.img.Pix[o : o+3 : o+3]
	px[0] = uint8(float64(px[0])*(1-a) + float64(c.R)*a)
	px[1] = uint8(float64(px[1])*(1-a) + float64(c.G)*a)
	px[2] = uint8(float64(px[2])*(1-a) + float64(c.B)*a)
}

// line draws segment ab, width pixels wide; dash > 0 draws dashes of that
// many pixels. Each row visits only the span the line covers, so long
// lines at high zoom stay cheap.
func (v *uvView) line(a, b [2]float64, width float64, c color.RGBA, dash float64) {
	ax, ay := v.toPx(a)
	bx, by := v.toPx(b)
	r := width / 2
	dx, dy := bx-ax, by-ay
	l2 := dx*dx + dy*dy
	l := math.Sqrt(l2)
	y0 := max(int(math.Floor(min(ay, by)-r-1)), 0)
	y1 := min(int(math.Ceil(max(ay, by)+r+1)), v.h-1)
	for y := y0; y <= y1; y++ {
		py := float64(y) + 0.5
		xlo, xhi := min(ax, bx), max(ax, bx)
		if math.Abs(dy) > 1e-9 {
			t0, t1 := (py-r-1-ay)/dy, (py+r+1-ay)/dy
			if t0 > t1 {
				t0, t1 = t1, t0
			}
			t0, t1 = max(t0, 0), min(t1, 1)
			if t0 > t1 {
				continue
			}
			xlo, xhi = min(ax+dx*t0, ax+dx*t1), max(ax+dx*t0, ax+dx*t1)
		}
		x0 := max(int(math.Floor(xlo-r-1)), 0)
		x1 := min(int(math.Ceil(xhi+r+1)), v.w-1)
		for x := x0; x <= x1; x++ {
			px := float64(x) + 0.5
			t := 0.0
			if l2 > 0 {
				t = min(max(((px-ax)*dx+(py-ay)*dy)/l2, 0), 1)
			}
			if dash > 0 && int(t*l/dash)%2 == 1 {
				continue
			}
			d := math.Hypot(px-(ax+dx*t), py-(ay+dy*t))
			v.blend(x, y, c, min(1, r+0.5-d))
		}
	}
}

// tri fills triangle abc; hatch adds diagonal stripes.
func (v *uvView) tri(a, b, c [2]float64, col color.RGBA, hatch bool) {
	ax, ay := v.toPx(a)
	bx, by := v.toPx(b)
	cx, cy := v.toPx(c)
	x0, x1 := max(int(math.Floor(min(ax, bx, cx))), 0), min(int(math.Ceil(max(ax, bx, cx))), v.w-1)
	y0, y1 := max(int(math.Floor(min(ay, by, cy))), 0), min(int(math.Ceil(max(ay, by, cy))), v.h-1)
	area := (bx-ax)*(cy-ay) - (by-ay)*(cx-ax)
	if area == 0 || x0 > x1 || y0 > y1 {
		return
	}
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			px, py := float64(x)+0.5, float64(y)+0.5
			w0 := ((bx-px)*(cy-py) - (by-py)*(cx-px)) / area
			w1 := ((cx-px)*(ay-py) - (cy-py)*(ax-px)) / area
			w2 := 1 - w0 - w1
			// Half-open on one side so shared edges are filled once.
			if w0 < 0 || w1 < 0 || w2 < 0 || (w0 == 0 && area > 0) {
				continue
			}
			if hatch && ((x+y)/4)%2 == 0 {
				v.blend(x, y, uvHatch, 1)
				continue
			}
			v.blend(x, y, col, 1)
		}
	}
}

func (v *uvView) dot(p [2]float64, r float64, c color.RGBA) {
	x, y := v.toPx(p)
	for yy := int(y - r - 1); yy <= int(y+r+1); yy++ {
		for xx := int(x - r - 1); xx <= int(x+r+1); xx++ {
			d := math.Hypot(float64(xx)+0.5-x, float64(yy)+0.5-y)
			v.blend(xx, yy, c, min(1, r+0.5-d))
		}
	}
}

func (v *uvView) ring(p [2]float64, r float64, c color.RGBA) {
	x, y := v.toPx(p)
	for yy := int(y - r - 2); yy <= int(y+r+2); yy++ {
		for xx := int(x - r - 2); xx <= int(x+r+2); xx++ {
			d := math.Hypot(float64(xx)+0.5-x, float64(yy)+0.5-y)
			v.blend(xx, yy, c, min(1, 1-math.Abs(d-r)))
		}
	}
}

func (v *uvView) square(p [2]float64, r int, c color.RGBA) {
	x, y := v.toPx(p)
	cx, cy := int(x), int(y)
	for i := -r; i <= r; i++ {
		v.blend(cx+i, cy-r, c, 1)
		v.blend(cx+i, cy+r, c, 1)
		v.blend(cx-r, cy+i, c, 1)
		v.blend(cx+r, cy+i, c, 1)
	}
}

func (v *uvView) cross(p [2]float64, r int, c color.RGBA) {
	x, y := v.toPx(p)
	cx, cy := int(x), int(y)
	for i := -r; i <= r; i++ {
		v.blend(cx+i, cy+i, c, 1)
		v.blend(cx+i, cy-i, c, 1)
	}
}
