package main

// A drape's panel (docs/skirts.md): its cloth laid flat, edited in the UV
// view in place of the body's map. U, with a drape selected in the drape
// tool, opens it, and U again goes back to the body. The panel is a piece
// of its own: the edit tool moves its outline's points to shape the hem
// (a dipped or ragged hem) and draws lines across it, the material tool
// gives its regions their materials, the slit tool (L) cuts slits up
// from its edge, and the stitch, trim and decoration tools work on it as
// on a piece: topstitching along a band, lace on the hem or up both sides
// of a slit, rivets.
//
// The pattern keeps a panel in its own space (clothing.Drape.Panel): u
// from 0 to 1 along the attach run, v from 0 at the attach line down to
// -1 at the drape's length. The editor shows it at about its size on the
// body, in UV units, as wide as the edges it hangs from (times their
// gather) and as long as the drape, and writes it back to that space
// after each edit. A panel is never changed in place, so drapes and undo
// steps may share it.

import (
	"cmp"
	"errors"
	"fmt"
	"slices"

	"github.com/ahmedtd/gogames/lib/clothing"
)

// panelID is the id of the panel piece while a panel is edited.
const panelID = 1 << 30

// panelState is what the editor puts aside while a drape's panel is
// edited: the body's pieces, its island borders and its selection.
type panelState struct {
	drape     int        // the drape's index in e.drapes
	size      [2]float64 // the panel as shown: its width and length, in UV units
	body      []*edPiece
	borders   []borderSeg
	borderPts [][2]float64
	sel       int
	drapeSel  *drapeSel
	mirror    bool // mirror mode, off on the panel
}

// panelTools are the tools that work on a panel.
var panelTools = []edTool{toolEdit, toolMaterial, toolSlit, toolStitch, toolTrim, toolDecor}

// bodyPieces are the body's pieces, whichever space is shown.
func (e *editor) bodyPieces() []*edPiece {
	if e.panel != nil {
		return e.panel.body
	}
	return e.pieces
}

// panelSize is how big drape k's panel is shown: as wide as the edges
// it hangs from, times their gather, and as long as the drape.
func (e *editor) panelSize(k int) [2]float64 {
	d := e.drapes[k]
	w := 0.0
	for _, q := range e.bodyPieces() {
		q.eachSeg(func(a, _ dragRef, pa, pb [2]float64) {
			if a.l == 0 && q.out.DrapeAt(a.i) == uint16(k+1) || a.l > 0 && q.out.Lines[a.l-1].DrapeAt(a.i) == uint16(k+1) {
				w += dist2(pa, pb)
			}
		})
	}
	if d.Gather > 0 && int(d.Gather) <= len(e.gathers) {
		w *= e.gathers[d.Gather-1].Fullness
	}
	return [2]float64{max(w, 0.05), max(d.Length*uvPerMeter, 0.02)}
}

// panelPiece is drape k's panel as shown, at size: the drape's own, or
// the whole panel in its material.
func (e *editor) panelPiece(k int, size [2]float64) (*edPiece, error) {
	d := e.drapes[k]
	scale := func(uv [2]float64) [2]float64 { return [2]float64{uv[0] * size[0], uv[1] * size[1]} }
	if d.Panel == nil {
		o := clothing.Outline{
			Poly:     [][2]float64{scale([2]float64{0, -1}), scale([2]float64{1, -1}), scale([2]float64{1, 0}), scale([2]float64{0, 0})},
			Stitched: make([]bool, 4),
			Edge:     clothing.DefaultEdge,
		}
		pc, err := o.Mesh(nil, d.Material)
		if err != nil {
			return nil, err
		}
		return &edPiece{id: panelID, out: o, pc: pc, mat: d.Material}, nil
	}
	pc := *d.Panel
	pc.UV = make([][2]float64, len(d.Panel.UV))
	for i, uv := range d.Panel.UV {
		pc.UV[i] = scale(uv)
	}
	pc.Tris, pc.TriMat, pc.Relax = slices.Clone(pc.Tris), slices.Clone(pc.TriMat), slices.Clone(pc.Relax)
	pc.Stitched, pc.Bare, pc.Lines, pc.Cut = slices.Clone(pc.Stitched), slices.Clone(pc.Bare), slices.Clone(pc.Lines), slices.Clone(pc.Cut)
	pc.Trimmed = slices.Clone(pc.Trimmed)
	pc.Decor = slices.Clone(pc.Decor)
	for i := range pc.Decor {
		pc.Decor[i].UV = scale(pc.Decor[i].UV)
	}
	o, err := clothing.PieceOutline(&pc)
	if err != nil {
		return nil, err
	}
	o = simplify(o)
	o.Edge = meanEdge(&pc)
	if clothing.PolygonArea(o.Poly) < 0 {
		o = o.Reversed()
	}
	return &edPiece{id: panelID, out: o, pc: &pc, mat: d.Material}, nil
}

// openPanel shows the selected drape's panel in place of the body.
func (e *editor) openPanel() error {
	q, _, _, k := e.selectedDrape()
	if e.tool != toolDrape || q == nil {
		return errors.New("select a drape with the drape tool (V) to open its panel (U)")
	}
	size := e.panelSize(k)
	p, err := e.panelPiece(k, size)
	if err != nil {
		return err
	}
	e.setTool(toolEdit)
	e.panel = &panelState{drape: k, size: size, body: e.pieces, borders: e.borders, borderPts: e.borderPts, sel: e.sel, drapeSel: e.drapeSel, mirror: e.mirror}
	e.mirror = false
	e.pieces = []*edPiece{p}
	e.panelBorders()
	e.sel, e.partners, e.region = panelID, nil, nil
	e.msg = "the drape's panel: shape its hem (E), give regions materials (A), cut slits (L); U goes back to the body"
	e.redraw = true
	return nil
}

// panelBorders makes the panel's full extent the borders snapping finds:
// its corners, and the quarters along its top and hem (a tube's back
// centre, sides and front).
func (e *editor) panelBorders() {
	w, l := e.panel.size[0], e.panel.size[1]
	c := [][2]float64{{0, -l}, {w, -l}, {w, 0}, {0, 0}}
	e.borders = nil
	for i := range c {
		e.borders = append(e.borders, borderSeg{a: c[i], b: c[(i+1)%4], partner: -1})
	}
	e.borderPts = slices.Clone(c)
	for _, f := range []float64{0.25, 0.5, 0.75} {
		e.borderPts = append(e.borderPts, [2]float64{f * w, 0}, [2]float64{f * w, -l})
	}
}

// openFirstPanel opens the panel of the drape on the first draped edge
// (-panel).
func (e *editor) openFirstPanel() error {
	for _, q := range e.pieces {
		for k := range q.out.Poly {
			if q.out.DrapeAt(k) > 0 {
				e.setTool(toolDrape)
				e.drapeSel = &drapeSel{id: q.id, line: -1, k: k}
				return e.openPanel()
			}
		}
		for l, ln := range q.out.Lines {
			for k := range ln.Stitched {
				if ln.DrapeAt(k) > 0 {
					e.setTool(toolDrape)
					e.drapeSel = &drapeSel{id: q.id, line: l, k: k}
					return e.openPanel()
				}
			}
		}
	}
	return errors.New("the garment has no drapes")
}

// closePanel goes back to the body.
func (e *editor) closePanel() {
	st := e.panel
	if st == nil {
		return
	}
	e.setTool(toolEdit) // ends any drag or slit on the panel
	e.pieces, e.borders, e.borderPts = st.body, st.borders, st.borderPts
	e.sel, e.drapeSel, e.mirror = st.sel, st.drapeSel, st.mirror
	e.panel, e.partners, e.region = nil, nil, nil
	e.setTool(toolDrape)
	e.msg = "back on the body"
	e.redraw = true
}

// togglePanel opens the selected drape's panel, or goes back to the
// body.
func (e *editor) togglePanel() {
	if e.panel != nil {
		e.closePanel()
		return
	}
	if err := e.openPanel(); err != nil {
		e.msg = err.Error()
	}
}

// syncPanel writes the panel as shown back to its drape, in the panel's
// own space.
func (e *editor) syncPanel() {
	st := e.panel
	if st == nil || st.drape >= len(e.drapes) {
		return
	}
	if len(e.pieces) == 0 {
		e.drapes[st.drape].Panel = nil
		return
	}
	src := e.pieces[0].pc
	pc := clothing.Piece{Name: "panel"}
	pc.UV = make([][2]float64, len(src.UV))
	for i, uv := range src.UV {
		pc.UV[i] = [2]float64{min(max(uv[0]/st.size[0], 0), 1), min(max(uv[1]/st.size[1], -1), 0)}
	}
	pc.Tris, pc.TriMat, pc.Relax = slices.Clone(src.Tris), slices.Clone(src.TriMat), slices.Clone(src.Relax)
	pc.Lines, pc.Cut = slices.Clone(src.Lines), slices.Clone(src.Cut)
	pc.Stitched, pc.Bare, pc.Trimmed = slices.Clone(src.Stitched), slices.Clone(src.Bare), slices.Clone(src.Trimmed)
	if pc.Stitched == nil {
		pc.Stitched = [][2]int32{}
	}
	for _, d := range src.Decor {
		d.UV = [2]float64{d.UV[0] / st.size[0], d.UV[1] / st.size[1]}
		pc.Decor = append(pc.Decor, d)
	}
	e.drapes[st.drape].Panel = &pc
}

// restorePanel shows the panel again after the drapes were restored
// (undo), with the body's pieces body, or goes back to the body if its
// drape is gone.
func (e *editor) restorePanel(body []*edPiece) {
	st := e.panel
	st.body = body
	if st.drape < len(e.drapes) {
		st.size = e.panelSize(st.drape)
		if p, err := e.panelPiece(st.drape, st.size); err == nil {
			e.panelBorders()
			e.pieces = []*edPiece{p}
			e.sel = panelID
			return
		}
	}
	e.pieces = body
	e.closePanel()
}

// clampPanel keeps uv inside the panel's full extent.
func (e *editor) clampPanel(uv [2]float64) [2]float64 {
	w, l := e.panel.size[0], e.panel.size[1]
	return [2]float64{min(max(uv[0], 0), w), min(max(uv[1], -l), 0)}
}

// panelPattern is drape d's panel for the pattern: its materials and
// trims remapped.
func panelPattern(pc *clothing.Piece, material, trim func(uint16) uint16) *clothing.Piece {
	if pc == nil {
		return nil
	}
	out := *pc
	out.TriMat = make([]uint16, len(pc.TriMat))
	for i, m := range pc.TriMat {
		out.TriMat[i] = material(m)
	}
	out.Trimmed = slices.Clone(pc.Trimmed)
	for i, te := range out.Trimmed {
		out.Trimmed[i].Trim = trim(te.Trim)
	}
	return &out
}

// --- The slit tool ---

// slitTool: a click on the panel's outline starts a slit, a click inside
// ends it there, at its tip; a click on a slit, or a right-click, takes
// it out again.
func (e *editor) slitTool(p edPointer) {
	switch {
	case !p.ok || !p.leftPressed && !p.rightPressed:
		if len(e.trace) > 0 {
			e.redraw = true // the slit follows the pointer
		}
		return
	case e.panel == nil:
		e.msg = "slits are cut in a drape's panel: select a drape (V) and open its panel (U)"
	case p.rightPressed:
		e.trace = nil
		e.removeSlitAt(p.uv)
	case len(e.trace) == 0 && e.removeSlitAt(p.uv):
	case len(e.trace) == 0:
		if !e.hoverOK || !e.onOutline(e.hover) {
			e.msg = "click on the panel's edge where the slit opens (the hem)"
			return
		}
		e.trace = [][2]float64{e.hover}
		e.msg = "click inside the panel where the slit ends; Esc cancels"
	default:
		from := e.trace[0]
		e.trace = nil
		e.addSlit(from, e.hover)
	}
	e.redraw = true
}

// onOutline reports whether x is on a piece's outline.
func (e *editor) onOutline(x [2]float64) bool {
	for _, q := range e.pieces {
		poly := q.out.Poly
		for i := range poly {
			if segDist2(poly[i], poly[(i+1)%len(poly)], x) < sameUV {
				return true
			}
		}
	}
	return false
}

// addSlit cuts a slit into the panel from from, on its outline, to to,
// inside it.
func (e *editor) addSlit(from, to [2]float64) {
	if len(e.pieces) == 0 {
		return
	}
	p := e.pieces[0]
	before := e.snapshot()
	fail := func(err error) {
		e.restore(before)
		e.msg = "can't cut the slit: " + err.Error()
	}
	if dist2(from, to) < 4*minEdge {
		fail(errors.New("it is too short"))
		return
	}
	if e.onOutline(to) || !insidePoly(p.out.Poly, to) {
		fail(errors.New("it must end inside the panel"))
		return
	}
	changed, ok := e.attach(p, from)
	if !ok {
		fail(errors.New("it must start on the panel's edge"))
		return
	}
	// Where it crosses lines (a hem band's), it shares a point with them.
	pts := [][2]float64{from}
	type cross struct {
		t float64
		x [2]float64
	}
	var xs []cross
	for l := range p.out.Lines {
		ln := p.out.Lines[l].Clone()
		for i := len(ln.Pts) - 2; i >= 0; i-- {
			a, b := ln.Pts[i], ln.Pts[i+1]
			if !properCross2(from, to, a, b) {
				continue
			}
			d, f := sub2(to, from), sub2(b, a)
			den := d[0]*f[1] - d[1]*f[0]
			ap := sub2(a, from)
			t := (ap[0]*f[1] - ap[1]*f[0]) / den
			x := lerp2v(from, to, t)
			ln.Pts = slices.Insert(ln.Pts, i+1, x)
			ln.Stitched = slices.Insert(ln.Stitched, i+1, ln.Stitched[i])
			ln.Bare = slices.Insert(ln.Bare, i+1, ln.Bare[i])
			ln.Drape = slices.Insert(ln.Drape, i+1, ln.Drape[i])
			ln.Cut = slices.Insert(ln.Cut, i+1, ln.Cut[i])
			ln.Trim = slices.Insert(ln.Trim, i+1, ln.Trim[i])
			xs = append(xs, cross{t, x})
		}
		p.out.Lines[l] = ln
	}
	slices.SortFunc(xs, func(a, b cross) int { return cmp.Compare(a.t, b.t) })
	for _, c := range xs {
		pts = append(pts, c.x)
	}
	pts = append(pts, to)
	n := len(pts) - 1
	cut := make([]bool, n)
	for i := range cut {
		cut[i] = true
	}
	p.out.Lines = append(p.out.Lines, clothing.Line{Pts: pts, Stitched: make([]bool, n), Bare: make([][2]bool, n), Cut: cut})
	if err := p.out.Check(); err != nil {
		fail(err)
		return
	}
	if err := e.remeshAll(append(changed, p)); err != nil {
		fail(err)
		return
	}
	if slices.ContainsFunc(p.pc.Slits(), func(s clothing.Slit) bool { return !s.OK }) {
		fail(errors.New("a slit must run from the edge into the panel, not across it or into another"))
		return
	}
	e.pushUndo(before)
	e.commit()
	e.msg = fmt.Sprintf("slit cut, %.0f cm up", 100*(to[1]-from[1])/e.panel.size[1]*e.drapes[e.panel.drape].Length)
}

// removeSlitAt takes out the slit under uv, if there is one.
func (e *editor) removeSlitAt(uv [2]float64) bool {
	r := snapPx / e.scale
	for _, p := range e.pieces {
		for l, ln := range p.out.Lines {
			hit := false
			for i := range len(ln.Pts) - 1 {
				hit = hit || ln.CutAt(i) && segDist2(ln.Pts[i], ln.Pts[i+1], uv) < r
			}
			if !hit {
				continue
			}
			before := e.snapshot()
			p.out.Lines = slices.Delete(p.out.Lines, l, l+1)
			if err := e.remesh(p); err != nil {
				e.restore(before)
				e.msg = "can't take the slit out: " + err.Error()
				return true
			}
			e.pushUndo(before)
			e.commit()
			e.msg = "slit taken out"
			return true
		}
	}
	return false
}

// panelLabels name the quarters along a tube's panel, round the body
// from its back centre.
var panelLabels = [5]string{"back", "right", "front", "left", "back"}
