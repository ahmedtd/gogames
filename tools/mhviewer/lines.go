package main

// New edges in the edit tool: Ctrl+click on a point or edge of a piece
// starts a path, each click adds an edge, and the path ends when a click
// lands on a piece's outline or one of its lines again (or on Enter, or a
// right-click, where it stops). A path inside a piece becomes one of the
// piece's lines: detail the mesh follows, which the stitch tool can
// stitch. A path outside every piece, from one point of a piece's outline
// to another, extends the piece with a new panel; the old outline between
// them stays as a line.

import (
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/ahmedtd/gogames/lib/clothing"
)

// onFeature reports whether x is on a piece's outline or one of its lines.
func (e *editor) onFeature(x [2]float64) bool {
	for _, p := range e.pieces {
		found := false
		p.eachSeg(func(_, _ dragRef, a, b [2]float64) {
			found = found || segDist2(a, b, x) < sameUV
		})
		if found {
			return true
		}
	}
	return false
}

// startTrace starts a path at the hovered point or edge.
func (e *editor) startTrace() {
	if !e.hoverOK || !e.onFeature(e.hover) {
		e.msg = "Ctrl+click a point or an edge of a piece to start new edges there"
		return
	}
	e.trace = [][2]float64{e.hover}
	e.msg = "click to add edges; end on the piece's outline or a line, or press Enter to stop; Esc cancels"
	e.redraw = true
}

// traceClick adds the hovered point to the path, and ends it there if it
// lands on a piece.
func (e *editor) traceClick() {
	x := e.hover
	last := e.trace[len(e.trace)-1]
	if dist2(x, last) < sameUV {
		if len(e.trace) == 1 {
			e.finishTrace(false) // a click on the start: add the point only
		}
		return
	}
	if i := slices.IndexFunc(e.trace, func(q [2]float64) bool { return dist2(q, x) < sameUV }); i > 0 {
		e.msg = "the new edges can't cross themselves"
		return
	}
	e.trace = append(e.trace, x)
	e.redraw = true
	if e.onFeature(x) {
		e.finishTrace(true)
	}
}

// finishTrace ends the path: landed when its last point is on a piece.
func (e *editor) finishTrace(landed bool) {
	pts := e.trace
	e.trace = nil
	e.redraw = true
	if len(pts) < 2 {
		// The old Ctrl+click: a point on the edge.
		if !e.isPoint(pts[0]) {
			e.splitEdgeAt(pts[0])
		} else {
			e.msg = "nothing added"
		}
		return
	}
	before := e.snapshot()
	var err error
	if id := e.pieceAt(lerp2v(pts[0], pts[1], 0.5)); id != 0 {
		err = e.addLine(e.piece(id), pts, landed)
	} else {
		err = e.addPanel(pts, landed)
	}
	if err != nil {
		e.restore(before)
		e.msg = "can't add the edges: " + err.Error()
		return
	}
	e.pushUndo(before)
	e.commit()
}

// isPoint reports whether x is an outline or line point of some piece.
func (e *editor) isPoint(x [2]float64) bool {
	for _, p := range e.pieces {
		found := false
		p.eachPoint(func(_ dragRef, q [2]float64) { found = found || dist2(q, x) < sameUV })
		if found {
			return true
		}
	}
	return false
}

// attach puts x on p's outline or one of its lines, as a point of it: an
// existing point, or a new one on the edge or segment there (added to
// every piece sharing an outline edge). It returns the pieces changed.
func (e *editor) attach(p *edPiece, x [2]float64) ([]*edPiece, bool) {
	const r = 1e-7
	for _, q := range p.out.Poly {
		if dist2(q, x) < r {
			return nil, true
		}
	}
	for _, ln := range p.out.Lines {
		for _, q := range ln.Pts {
			if dist2(q, x) < r {
				return nil, true
			}
		}
	}
	if _, added, ok := e.outlinePoint(p, x, r); ok {
		return added, true
	}
	for l, ln := range p.out.Lines {
		for i := range len(ln.Pts) - 1 {
			if segDist2(ln.Pts[i], ln.Pts[i+1], x) < r {
				at := closestOnSeg(ln.Pts[i], ln.Pts[i+1], x)
				ln = ln.Clone()
				ln.Pts = slices.Insert(ln.Pts, i+1, at)
				ln.Stitched = slices.Insert(ln.Stitched, i+1, ln.Stitched[i])
				ln.Bare = slices.Insert(ln.Bare, i+1, ln.Bare[i])
				ln.Drape = slices.Insert(ln.Drape, i+1, ln.Drape[i])
				p.out.Lines[l] = ln
				return []*edPiece{p}, true
			}
		}
	}
	return nil, false
}

// addLine adds pts as a line of p: its start on p, its end too if landed,
// and every other point inside p.
func (e *editor) addLine(p *edPiece, pts [][2]float64, landed bool) error {
	changed := []*edPiece{p}
	ends := []int{0}
	if landed {
		ends = append(ends, len(pts)-1)
	}
	for _, k := range ends {
		added, ok := e.attach(p, pts[k])
		if !ok {
			return errors.New("new edges inside a piece must start and end on it")
		}
		for _, q := range added {
			if !slices.Contains(changed, q) {
				changed = append(changed, q)
			}
		}
	}
	n := len(pts) - 1
	p.out.Lines = append(p.out.Lines, clothing.Line{Pts: slices.Clone(pts), Stitched: make([]bool, n), Bare: make([][2]bool, n)})
	if err := p.out.Check(); err != nil {
		return fmt.Errorf("they must stay inside the piece (%v)", err)
	}
	if err := e.remeshAll(changed); err != nil {
		return err
	}
	e.sel = p.id
	e.msg = fmt.Sprintf("line added to piece %d; the stitch tool (S) stitches it", p.id)
	return nil
}

// addPanel extends a piece with the panel between pts, which runs outside
// every piece, and its outline between pts' ends.
func (e *editor) addPanel(pts [][2]float64, landed bool) error {
	if !landed {
		return errors.New("a new panel must end on the outline of the piece it starts from")
	}
	s, t := pts[0], pts[len(pts)-1]
	onOutline := func(p *edPiece, x [2]float64) bool {
		poly := p.out.Poly
		for i := range poly {
			if segDist2(poly[i], poly[(i+1)%len(poly)], x) < sameUV {
				return true
			}
		}
		return false
	}
	var lastErr error = errors.New("a new panel must start and end on the outline of one piece")
	var ids []int
	for _, p := range e.pieces {
		ids = append(ids, p.id)
	}
	for _, id := range ids {
		// A failed try restores the state, so pieces are found anew.
		p := e.piece(id)
		if !onOutline(p, s) || !onOutline(p, t) {
			continue
		}
		before := e.snapshot()
		if err := e.extend(p, pts); err != nil {
			e.restore(before)
			lastErr = err
			continue
		}
		return nil
	}
	return lastErr
}

// extend adds the panel inside pts and an arc of p's outline to p.
func (e *editor) extend(p *edPiece, pts [][2]float64) error {
	changed := []*edPiece{p}
	for _, x := range [][2]float64{pts[0], pts[len(pts)-1]} {
		_, added, ok := e.outlinePoint(p, x, 1e-7)
		if !ok {
			return errors.New("a new panel must start and end on the piece's outline")
		}
		for _, q := range added {
			if !slices.Contains(changed, q) {
				changed = append(changed, q)
			}
		}
	}
	o := p.out
	n := len(o.Poly)
	index := func(x [2]float64) int {
		return slices.IndexFunc(o.Poly, func(q [2]float64) bool { return dist2(q, x) < 1e-7 })
	}
	is, ie := index(pts[0]), index(pts[len(pts)-1])
	if is < 0 || ie < 0 {
		return errors.New("a new panel must start and end on the piece's outline")
	}
	if is == ie {
		return errors.New("a new panel must end at another point of the piece's outline")
	}
	inner := pts[1 : len(pts)-1]
	// build keeps the outline from point from forward to point to, closes
	// it through via, and makes the rest of the old outline a line.
	type option struct {
		out   clothing.Outline
		panel [][2]float64
	}
	build := func(from, to int, via [][2]float64) option {
		u := clothing.Outline{Edge: o.Edge}
		for _, ln := range o.Lines {
			u.Lines = append(u.Lines, ln.Clone())
		}
		for k := from; k != to; k = (k + 1) % n {
			u.Poly = append(u.Poly, o.Poly[k])
			u.Stitched, u.Bare = append(u.Stitched, o.Stitched[k]), append(u.Bare, o.BareAt(k))
			u.Drape = append(u.Drape, o.DrapeAt(k))
		}
		u.Poly = append(u.Poly, o.Poly[to])
		u.Stitched, u.Bare, u.Drape = append(u.Stitched, false), append(u.Bare, false), append(u.Drape, 0)
		for _, q := range via {
			u.Poly = append(u.Poly, q)
			u.Stitched, u.Bare, u.Drape = append(u.Stitched, false), append(u.Bare, false), append(u.Drape, 0)
		}
		// The join: the old outline from to forward to from, with the old
		// piece on its left.
		ln := clothing.Line{}
		for k := to; ; k = (k + 1) % n {
			ln.Pts = append(ln.Pts, o.Poly[k])
			if k == from {
				break
			}
			ln.Stitched = append(ln.Stitched, o.Stitched[k])
			ln.Bare = append(ln.Bare, [2]bool{o.BareAt(k), false})
			ln.Drape = append(ln.Drape, o.DrapeAt(k))
		}
		u.Lines = append(u.Lines, ln)
		panel := slices.Clone(ln.Pts)
		for _, q := range slices.Backward(via) {
			panel = append(panel, q)
		}
		return option{u, panel}
	}
	rev := slices.Clone(inner)
	slices.Reverse(rev)
	area := math.Abs(clothing.PolygonArea(o.Poly))
	var best *option
	for _, opt := range []option{build(is, ie, rev), build(ie, is, inner)} {
		if opt.out.Check() != nil || math.Abs(clothing.PolygonArea(opt.out.Poly)) <= area {
			continue
		}
		pl := clothing.Outline{Poly: opt.panel, Stitched: make([]bool, len(opt.panel))}
		if pl.Check() != nil {
			continue
		}
		if slices.ContainsFunc(e.pieces, func(q *edPiece) bool { return outlinesOverlap(opt.panel, q.out.Poly) }) {
			continue
		}
		if best == nil || math.Abs(clothing.PolygonArea(opt.panel)) < math.Abs(clothing.PolygonArea(best.panel)) {
			best = &opt
		}
	}
	if best == nil {
		return errors.New("a new panel must run outside every piece, from one point of a piece's outline to another")
	}
	p.out = best.out
	if err := e.remeshAll(changed); err != nil {
		return err
	}
	e.sel = p.id
	e.msg = fmt.Sprintf("piece %d extended; the join is kept as a line, which the stitch tool (S) stitches", p.id)
	return nil
}

// nearestLine finds the line segment nearest uv: its piece, line and
// segment, and the distance.
func (e *editor) nearestLine(uv [2]float64) (p *edPiece, l, i int, d float64) {
	d = math.Inf(1)
	for _, q := range e.pieces {
		for li, ln := range q.out.Lines {
			for si := range len(ln.Pts) - 1 {
				if dd := segDist2(ln.Pts[si], ln.Pts[si+1], uv); dd < d {
					p, l, i, d = q, li, si, dd
				}
			}
		}
	}
	return
}

// toggleLineStitch steps the stitching of t's segments of one of its
// piece's lines: from unstitched to thread on both sides, then on the side
// of uv only, then on the other side only, then unstitched again. The
// segments take the clicked one's next state. (A line's sides are to the
// left and right of its direction, the same all along it.)
func (e *editor) toggleLineStitch(t stitchTarget, uv [2]float64) {
	before := e.snapshot()
	p, i := t.q, t.k
	ln := p.out.Lines[t.line].Clone()
	this := 0 // uv's side: 0 left, 1 right
	if cross2v(ln.Pts[i], ln.Pts[i+1], uv) < 0 {
		this = 1
	}
	other := 1 - this
	var stitched bool
	var bare [2]bool
	switch {
	case !ln.Stitched[i]:
		stitched = true
		e.msg = "line stitched: thread on both sides"
	case !ln.Bare[i][0] && !ln.Bare[i][1]:
		stitched, bare[other] = true, true
		e.msg = "line: thread on this side only"
	case ln.Bare[i][other]:
		stitched, bare[this] = true, true
		e.msg = "line: thread on the other side only"
	default:
		e.msg = "stitch removed"
	}
	for _, k := range t.run {
		ln.Stitched[k], ln.Bare[k] = stitched, bare
	}
	if len(t.run) > 1 {
		e.msg += fmt.Sprintf(" (%d segments)", len(t.run))
	}
	p.out.Lines[t.line] = ln
	if err := e.remeshAll([]*edPiece{p}); err != nil {
		e.restore(before)
		e.msg = err.Error()
		return
	}
	e.pushUndo(before)
	e.commit()
}

// cross2v is the cross product of ab and ac, with each product rounded by
// itself (see clothing's cross2).
func cross2v(a, b, c [2]float64) float64 {
	return float64((b[0]-a[0])*(c[1]-a[1])) - float64((b[1]-a[1])*(c[0]-a[0]))
}

// --- Decorations ---

// decorRef is decoration i of piece id.
type decorRef struct{ id, i int }

// decorAt finds the decoration under uv.
func (e *editor) decorAt(uv [2]float64) (decorRef, bool) {
	for _, q := range e.pieces {
		for i, d := range q.pc.Decor {
			if dist2(d.UV, uv) <= max(snapPx/e.scale, d.Size*uvPerMeter/2) {
				return decorRef{q.id, i}, true
			}
		}
	}
	return decorRef{}, false
}

// mirrorDecor finds the decoration at the mirror image of uv, if any.
func (e *editor) mirrorDecor(uv [2]float64) (decorRef, bool) {
	m, ok := e.surf.MirrorUV(uv)
	if !ok {
		return decorRef{}, false
	}
	for _, q := range e.pieces {
		for i, d := range q.pc.Decor {
			if dist2(d.UV, m) < 1e-6 {
				return decorRef{q.id, i}, true
			}
		}
	}
	return decorRef{}, false
}

// decorTool: a click places a decoration of the chosen kind, a drag moves
// one, a right-click removes one. In mirror mode the mirror image
// follows.
func (e *editor) decorTool(p edPointer) {
	switch {
	case p.ok && p.leftPressed:
		if r, ok := e.decorAt(p.uv); ok {
			e.decorDrag, e.dragFrom = &r, e.snapshot()
			e.decorStart = e.piece(r.id).pc.Decor[r.i].UV
			return
		}
		e.placeDecor(p.uv)
	case e.decorDrag != nil && p.left && p.ok:
		d := &e.piece(e.decorDrag.id).pc.Decor[e.decorDrag.i]
		if d.UV != p.uv {
			d.UV = p.uv
			e.redraw = true
		}
	case e.decorDrag != nil && !p.left:
		e.dropDecor()
	case p.ok && p.rightPressed:
		r, ok := e.decorAt(p.uv)
		if !ok {
			return
		}
		before := e.snapshot()
		q := e.piece(r.id)
		d := q.pc.Decor[r.i]
		var m decorRef
		mok := false
		if e.mirror {
			m, mok = e.mirrorDecor(d.UV)
		}
		q.pc.Decor = slices.Delete(q.pc.Decor, r.i, r.i+1)
		if mok && m != r {
			if m.id == r.id && m.i > r.i {
				m.i--
			}
			mq := e.piece(m.id)
			mq.pc.Decor = slices.Delete(mq.pc.Decor, m.i, m.i+1)
		}
		e.pushUndo(before)
		e.commit()
		e.msg = d.Kind + " removed"
	}
}

// decorSizes are the decor tool's decorations' diameters.
var decorSizes = map[string]float64{clothing.Rivet: rivetSize, clothing.Brad: bradSize, clothing.Eyelet: eyeletSize}

// placeDecor puts a decoration of the chosen kind at uv, and in mirror
// mode at its mirror image.
func (e *editor) placeDecor(uv [2]float64) {
	kind := e.decorKind
	size := decorSizes[kind]
	id := e.pieceAt(uv)
	if id == 0 {
		e.msg = kind + "s go on a piece"
		return
	}
	before := e.snapshot()
	pc := e.piece(id)
	pc.pc.Decor = append(pc.pc.Decor, clothing.Decoration{Kind: kind, UV: uv, Size: size})
	if e.mirror {
		if q, ok := e.surf.MirrorUV(uv); ok {
			if tid := e.pieceAt(q); tid != 0 {
				t := e.piece(tid)
				t.pc.Decor = append(t.pc.Decor, clothing.Decoration{Kind: kind, UV: q, Size: size})
			}
		}
	}
	e.pushUndo(before)
	e.commit()
	e.msg = kind + " placed"
}

// dropDecor ends a decoration's drag: it goes to the piece under it (or
// back where it was, off every piece), and in mirror mode its mirror image
// follows.
func (e *editor) dropDecor() {
	r, from, start := *e.decorDrag, e.dragFrom, e.decorStart
	e.decorDrag, e.dragFrom = nil, nil
	e.redraw = true
	src := e.piece(r.id)
	d := src.pc.Decor[r.i]
	if dist2(d.UV, start) < sameUV {
		return
	}
	to := e.pieceAt(d.UV)
	if to == 0 {
		e.restore(from)
		e.msg = d.Kind + "s go on a piece: moved back"
		return
	}
	// The mirror image, found where it was before the drag.
	var m decorRef
	mok := false
	if e.mirror {
		if m, mok = e.mirrorDecor(start); mok && m == r {
			mok = false // on the centre line: its own mirror
		}
	}
	move := func(r decorRef, uv [2]float64) {
		q := e.piece(r.id)
		dd := q.pc.Decor[r.i]
		dd.UV = uv
		if t := e.pieceAt(uv); t != 0 && t != r.id {
			q.pc.Decor = slices.Delete(q.pc.Decor, r.i, r.i+1)
			tp := e.piece(t)
			tp.pc.Decor = append(tp.pc.Decor, dd)
			return
		}
		q.pc.Decor[r.i] = dd
	}
	var mto [2]float64
	if mok {
		var ok bool
		if mto, ok = e.surf.MirrorUV(d.UV); !ok || e.pieceAt(mto) == 0 {
			mok = false
		}
	}
	// Move the mirror image first: moving r may renumber decorations.
	// Lacing through a moved eyelet follows it.
	if mok {
		e.moveEyelet(e.piece(m.id).pc.Decor[m.i].UV, mto)
		move(m, mto)
		if m.id == r.id && m.i < r.i && e.pieceAt(mto) != r.id {
			r.i--
		}
	}
	e.moveEyelet(start, d.UV)
	move(r, d.UV)
	e.pushUndo(from)
	e.commit()
	e.msg = d.Kind + " moved"
}
