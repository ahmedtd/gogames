package main

// The construction mode's UV view: the body's UV map, with the garment's
// pieces on it, built as an imui draw list that syncUV renders on the GPU
// into a texture, which the UI shows. It is rebuilt only when it changes.

import (
	"image"
	"image/color"
	"math"
	"slices"

	"github.com/ahmedtd/gogames/lib/clothing"
	"github.com/ahmedtd/gogames/lib/imui"
)

// uvView maps UV to pixels: centre is the UV point at the image centre,
// scale is pixels per UV unit. v runs up the screen.
type uvView struct {
	centre [2]float64
	scale  float64
	w, h   int

	dl     imui.DrawList
	tex    *image.RGBA // the skin texture, or nil
	texGen int         // bumps when tex changes
	// The textures dl draws with: the skin, and the relax hatching's
	// stripes and the gaps between them (8 x 8, tiled).
	skinID, stripeID, gapID imui.TextureID
	// focus, if set, is a u, v and zoom to show once the size is known
	// (-uvfocus); fitTo, a drape panel's size to fit (-panel).
	focus *[3]float64
	fitTo *[2]float64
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
	if first {
		v.fit()
		if f := v.focus; f != nil {
			v.centre = [2]float64{f[0], f[1]}
			v.scale *= f[2]
		}
		if sz := v.fitTo; sz != nil {
			v.fitPanel(*sz)
		}
	}
}

// UI colours.
var (
	uvBG        = color.RGBA{18, 19, 22, 255}
	uvDim       = color.RGBA{102, 102, 102, 255} // the skin, at 2/5
	uvWire      = color.RGBA{255, 255, 255, 22}
	uvBorder    = color.RGBA{230, 170, 70, 200}
	uvOpen      = color.RGBA{220, 80, 80, 220}
	uvOutline   = color.RGBA{235, 238, 242, 255}
	uvSelected  = color.RGBA{255, 200, 90, 255}
	uvGather    = color.RGBA{150, 210, 255, 220}
	uvDrape     = color.RGBA{255, 170, 90, 230}
	uvCut       = color.RGBA{255, 110, 110, 255}
	uvPleat     = color.RGBA{230, 230, 240, 90}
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

// materialUI is a material's fill in the UV view: its colour, lifted a
// little off the dark background so that black cloth still shows, and
// more see-through for sheer kinds.
func materialUI(m clothing.Material) color.RGBA {
	c := toSRGB(m.Color)
	lift := func(x float64) uint8 { return uint8(math.Round(255 * (0.15 + 0.85*x))) }
	a := uint8(190)
	if m.Kind == clothing.Nylon || m.Kind == clothing.BodyPaint {
		a = 160
	}
	return color.RGBA{lift(c[0]), lift(c[1]), lift(c[2]), a}
}

// trimUI is the colour a trim is drawn in on the map.
func trimUI(t clothing.Trim) color.RGBA {
	c := toSRGB(t.Color)
	lift := func(x float64) uint8 { return uint8(math.Round(255 * (0.25 + 0.75*x))) }
	return color.RGBA{lift(c[0]), lift(c[1]), lift(c[2]), 230}
}

// laceUI is the colour a lacing is drawn in on the map.
func laceUI(l clothing.Lacing) color.RGBA {
	c := toSRGB(l.Color)
	lift := func(x float64) uint8 { return uint8(math.Round(255 * (0.3 + 0.7*x))) }
	return color.RGBA{lift(c[0]), lift(c[1]), lift(c[2]), 255}
}

// drawLaces draws each lacing's spans, those under the cloth dashed, the
// selected one outlined, and the one being drawn on to the pointer.
func (v *uvView) drawLaces(e *editor) {
	sel := e.selectedLace()
	for li, l := range e.laces {
		col := laceUI(l)
		for i := 1; i < len(l.Eyelets); i++ {
			a, b := l.Eyelets[i-1], l.Eyelets[i]
			if li == sel && e.tool == toolLace {
				v.line(a, b, 5, uvSelected, 0)
			}
			dash := 0.0
			if l.Hidden(i - 1) {
				dash = 4
			}
			v.line(a, b, 2.5, col, dash)
		}
		if li == sel && e.laceDrawing && e.hoverOK && len(l.Eyelets) > 0 {
			dash := 6.0
			if e.hoverCtrl {
				dash = 3
			}
			v.line(l.Eyelets[len(l.Eyelets)-1], e.hover, 1.5, col, dash)
		}
	}
}

// gatherTicks marks a gathered edge: short ticks into the cloth (to the
// left), like the folds running back from it.
func (v *uvView) gatherTicks(a, b [2]float64, c color.RGBA, width float64) {
	d := sub2(b, a)
	l := math.Hypot(d[0], d[1])
	if l == 0 {
		return
	}
	const gap, long = 6.0, 7.0 // pixels
	in := [2]float64{-d[1] / l * long / v.scale, d[0] / l * long / v.scale}
	n := int(l * v.scale / gap)
	for k := 0; k <= n; k++ {
		p := lerp2v(a, b, (float64(k)+0.5)/float64(n+1))
		v.line(p, [2]float64{p[0] + in[0], p[1] + in[1]}, width, c, 0)
	}
}

// drapeFringe draws a draped edge: a fringe of ticks hanging from it,
// to the right of a to b (outside an outline, which runs anticlockwise).
func (v *uvView) drapeFringe(a, b [2]float64, c color.RGBA, width float64) {
	d := sub2(b, a)
	l := math.Hypot(d[0], d[1])
	if l == 0 {
		return
	}
	const gap, long = 5.0, 9.0 // pixels
	out := [2]float64{d[1] / l * long / v.scale, -d[0] / l * long / v.scale}
	v.line(a, b, width+1, c, 0)
	n := int(l * v.scale / gap)
	for k := 0; k <= n; k++ {
		p := lerp2v(a, b, (float64(k)+0.5)/float64(n+1))
		v.line(p, [2]float64{p[0] + out[0], p[1] + out[1]}, width, c, 0)
	}
}

// trimBand draws a trimmed edge's trim: a dashed band just outside it,
// to the right of a to b.
func (v *uvView) trimBand(a, b [2]float64, c color.RGBA, width float64) {
	d := sub2(b, a)
	l := math.Hypot(d[0], d[1])
	if l == 0 {
		return
	}
	off := (width/2 + 1.5) / v.scale
	out := [2]float64{d[1] / l * off, -d[0] / l * off}
	v.line([2]float64{a[0] + out[0], a[1] + out[1]}, [2]float64{b[0] + out[0], b[1] + out[1]}, width, c, 3)
}

// draw rebuilds the view of e in v.dl.
func (v *uvView) draw(e *editor) {
	v.dl.Reset(float32(v.w), float32(v.h), nil)
	if e.panel != nil {
		v.drawPanelBackdrop(e)
	} else {
		v.drawBackdrop(e.surf)
	}

	for _, p := range e.pieces {
		v.drawPiece(e, p)
	}
	if e.panel == nil {
		v.drawLaces(e)
	} else {
		v.drawPleats(e)
	}
	if e.tool == toolTrim {
		if q, line, run, _ := e.selectedTrim(); q != nil {
			for _, k := range run {
				if line >= 0 {
					pts := q.out.Lines[line].Pts
					v.line(pts[k], pts[k+1], 3, uvSelected, 0)
					continue
				}
				poly := q.out.Poly
				v.line(poly[k], poly[(k+1)%len(poly)], 3, uvSelected, 0)
			}
		}
	}
	if e.tool == toolGather {
		if q, run, _ := e.selectedGather(); q != nil {
			poly := q.out.Poly
			for _, k := range run {
				v.line(poly[k], poly[(k+1)%len(poly)], 3, uvSelected, 0)
			}
		}
	}
	if e.tool == toolDrape {
		if q, line, run, _ := e.selectedDrape(); q != nil {
			t := stitchTarget{q: q, line: line, run: run}
			for _, sg := range t.segs() {
				v.line(sg[0], sg[1], 3, uvSelected, 0)
			}
		}
	}
	if e.tool == toolMaterial {
		if p, tris := e.selectedRegion(); p != nil {
			for _, s := range regionBorder(p.pc, tris) {
				v.line(s[0], s[1], 3, uvSelected, 0)
			}
		}
	}
	if e.tool == toolSlit && len(e.trace) > 0 && e.hoverOK {
		v.line(e.trace[0], e.hover, 2, uvCut, 5)
		v.dot(e.trace[0], 3, uvCut)
	}
	for gi, cs := range e.curves() {
		if e.panel != nil {
			break
		}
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
		case e.tool == toolStitch && !e.sewing:
			// What a click would stitch.
			if t, ok := e.stitchTargetAt(e.rawHover, e.hoverCtrl); ok {
				for _, sg := range t.segs() {
					v.line(sg[0], sg[1], 4, uvBrushRing, 0)
				}
			}
			v.dot(e.hover, 2, uvSnap)
		case e.tool == toolTrim:
			// What a click would trim.
			if t, why := e.trimTargetAt(e.rawHover, e.hoverCtrl); why == "" {
				for _, sg := range t.segs() {
					v.trimBand(sg[0], sg[1], uvBrushRing, 4)
				}
			}
			v.dot(e.hover, 2, uvSnap)
		case e.tool == toolGather:
			// What a click would gather.
			if t, why := e.gatherTargetAt(e.rawHover, e.hoverCtrl); why == "" {
				for _, sg := range t.segs() {
					v.gatherTicks(sg[0], sg[1], uvBrushRing, 2)
				}
			}
			v.dot(e.hover, 2, uvSnap)
		case e.tool == toolDrape:
			// What a click would hang a drape from.
			if t, why := e.drapeTargetAt(e.rawHover, e.hoverCtrl); why == "" {
				for _, sg := range t.segs() {
					v.drapeFringe(sg[0], sg[1], uvBrushRing, 2)
				}
			}
			v.dot(e.hover, 2, uvSnap)
		case e.tool == toolLace:
			// The eyelet a click would lace through, or the lacing it
			// would select.
			if uv, ok := e.eyeletAt(e.rawHover); ok {
				v.ring(uv, max(5, eyeletSize*uvPerMeter/2*v.scale+2), uvBrushRing)
			} else if li, ok := e.laceSpanAt(e.rawHover); ok && !e.laceDrawing {
				l := e.laces[li]
				for i := 1; i < len(l.Eyelets); i++ {
					v.line(l.Eyelets[i-1], l.Eyelets[i], 4, uvBrushRing, 0)
				}
			}
			v.dot(e.hover, 2, uvSnap)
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
		case e.tool == toolSlit && len(e.trace) == 0:
			// The slit a click would take out.
			for _, p := range e.pieces {
				for _, ln := range p.out.Lines {
					for i := range len(ln.Pts) - 1 {
						if ln.CutAt(i) && segDist2(ln.Pts[i], ln.Pts[i+1], e.rawHover) < snapPx/v.scale {
							v.line(ln.Pts[i], ln.Pts[i+1], 4, uvBrushRing, 0)
						}
					}
				}
			}
			v.square(e.hover, 4, uvSnap)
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
	v.dl.RectFilled(imui.Rect{X0: 0, Y0: 0, X1: float32(v.w), Y1: float32(v.h)}, uvBG)
	if t := v.tex; t != nil && v.skinID != 0 {
		// The texture's top row is v = 1.
		x0, y0 := v.toPx([2]float64{0, 1})
		x1, y1 := v.toPx([2]float64{1, 0})
		v.dl.Image(v.skinID, imui.Rect{X0: float32(x0), Y0: float32(y0), X1: float32(x1), Y1: float32(y1)},
			0, 0, float32(t.Rect.Dx()), float32(t.Rect.Dy()), uvDim)
	}
	if s == nil {
		return
	}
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

// drawPanelBackdrop draws a drape panel's full extent, with ticks at
// its quarters along the top (a tube's back centre, sides and front)
// and the attach line along its top.
func (v *uvView) drawPanelBackdrop(e *editor) {
	v.dl.RectFilled(imui.Rect{X0: 0, Y0: 0, X1: float32(v.w), Y1: float32(v.h)}, uvBG)
	w, l := e.panel.size[0], e.panel.size[1]
	c := [][2]float64{{0, -l}, {w, -l}, {w, 0}, {0, 0}}
	for i := range c {
		v.line(c[i], c[(i+1)%4], 1, uvBorder, 6)
	}
	tick := 10 / v.scale
	for q := range 5 {
		x := w * float64(q) / 4
		v.line([2]float64{x, 0}, [2]float64{x, tick}, 1.5, uvBorder, 0)
		v.line([2]float64{x, -l}, [2]float64{x, -l - tick/2}, 1, uvBorder, 0)
	}
	v.drapeFringe([2]float64{0, 0}, [2]float64{w, 0}, uvDrape, 1.5)
}

// drawPleats marks a panel's pleats' creases, faintly: about as many as
// the drape will have (it counts them from its width on the body).
func (v *uvView) drawPleats(e *editor) {
	pl := e.drapes[e.panel.drape].Pleats
	creases := clothing.PleatCreases(pl.Kind)
	if creases == nil {
		return
	}
	w, l := e.panel.size[0], e.panel.size[1]
	n := max(1, int(math.Round(w/uvPerMeter/pl.Width)))
	if w/float64(n)*v.scale < 3 {
		return // too close together to show
	}
	for j := range n {
		for _, f := range creases {
			x := w * (float64(j) + f) / float64(n)
			v.line([2]float64{x, 0}, [2]float64{x, -l}, 1, uvPleat, 4)
		}
	}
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
		if k := p.out.TrimAt(i); k > 0 && int(k) <= len(e.trims) {
			// The trim, a band just outside (to the right).
			v.trimBand(a, b, trimUI(e.trims[k-1]), 3)
		}
		if p.out.GatherAt(i) > 0 {
			v.gatherTicks(a, b, uvGather, 1.5)
		}
		if p.out.DrapeAt(i) > 0 {
			v.drapeFringe(a, b, uvDrape, 1.5)
		}
	}
	// Lines: thread drawn beside each stitched segment, on the sides
	// that have it.
	for _, ln := range p.out.Lines {
		for i := range len(ln.Pts) - 1 {
			a, b := ln.Pts[i], ln.Pts[i+1]
			if ln.CutAt(i) {
				v.line(a, b, width+0.5, uvCut, 0)
				if k := ln.TrimAt(i); k > 0 && int(k) <= len(e.trims) {
					// A slit's trim is on both its sides.
					v.trimBand(a, b, trimUI(e.trims[k-1]), 3)
					v.trimBand(b, a, trimUI(e.trims[k-1]), 3)
				}
			} else {
				v.line(a, b, width-0.5, col, 0)
			}
			if ln.DrapeAt(i) > 0 {
				v.drapeFringe(a, b, uvDrape, 1.5)
			}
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
		switch d.Kind {
		case clothing.Brad:
			v.ring(d.UV, r*0.6, uvRivet)
		case clothing.Eyelet:
			v.ring(d.UV, r*0.5, uvRivet)
			v.ring(d.UV, r*0.75, uvRivet)
		default:
			v.dot(d.UV, 1.5, uvRivet)
		}
	}
}

// --- Drawing ---

func (v *uvView) px(p [2]float64) (float32, float32) {
	x, y := v.toPx(p)
	return float32(x), float32(y)
}

// line draws segment ab, width pixels wide; dash > 0 draws dashes of that
// many pixels.
func (v *uvView) line(a, b [2]float64, width float64, c color.RGBA, dash float64) {
	ax, ay := v.px(a)
	bx, by := v.px(b)
	if dash > 0 {
		v.dl.DashedLine(ax, ay, bx, by, float32(width), float32(dash), c)
		return
	}
	v.dl.Line(ax, ay, bx, by, float32(width), c)
}

// tri fills triangle abc; hatch draws diagonal stripes of uvHatch across
// it, in place of col where they fall.
func (v *uvView) tri(a, b, c [2]float64, col color.RGBA, hatch bool) {
	ax, ay := v.px(a)
	bx, by := v.px(b)
	cx, cy := v.px(c)
	if !hatch {
		v.dl.Triangle(ax, ay, bx, by, cx, cy, col)
		return
	}
	// The stripe textures tile the view by pixel: a texel is a pixel.
	for _, f := range [2]struct {
		tex imui.TextureID
		col color.RGBA
	}{{v.gapID, col}, {v.stripeID, uvHatch}} {
		p := imui.Pack(f.col)
		v.dl.Mesh(f.tex, []imui.Vertex{{X: ax, Y: ay, U: ax, V: ay, Col: p}, {X: bx, Y: by, U: bx, V: by, Col: p}, {X: cx, Y: cy, U: cx, V: cy, Col: p}}, []uint32{0, 1, 2})
	}
}

// hatchTextures returns the 8 x 8 textures tri tiles relaxed triangles
// with: white on the stripes (every other 4-pixel diagonal band) and
// clear elsewhere, and the reverse.
func hatchTextures() (stripes, gaps *image.RGBA) {
	stripes, gaps = image.NewRGBA(image.Rect(0, 0, 8, 8)), image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			on, off := stripes, gaps
			if ((x+y)/4)%2 != 0 {
				on, off = gaps, stripes
			}
			on.SetRGBA(x, y, color.RGBA{255, 255, 255, 255})
			off.SetRGBA(x, y, color.RGBA{})
		}
	}
	return stripes, gaps
}

func (v *uvView) dot(p [2]float64, r float64, c color.RGBA) {
	x, y := v.px(p)
	v.dl.CircleFilled(x, y, float32(r), c)
}

func (v *uvView) ring(p [2]float64, r float64, c color.RGBA) {
	x, y := v.px(p)
	v.dl.Circle(x, y, float32(r), 1, c)
}

// square outlines the pixels r from p's.
func (v *uvView) square(p [2]float64, r int, c color.RGBA) {
	x, y := v.toPx(p)
	cx, cy := float32(int(x)), float32(int(y))
	fr := float32(r)
	v.dl.RectOutline(imui.Rect{X0: cx - fr, Y0: cy - fr, X1: cx + fr + 1, Y1: cy + fr + 1}, 1, c)
}

func (v *uvView) cross(p [2]float64, r int, c color.RGBA) {
	x, y := v.toPx(p)
	cx, cy := float32(int(x))+0.5, float32(int(y))+0.5
	fr := float32(r)
	v.dl.Line(cx-fr, cy-fr, cx+fr, cy+fr, 1, c)
	v.dl.Line(cx-fr, cy+fr, cx+fr, cy-fr, 1, c)
}
