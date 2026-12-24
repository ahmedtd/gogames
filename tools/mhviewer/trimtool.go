package main

// The trim tool: lace (and later other trims) along pieces' free edges. A
// click puts the tool's trim on the edges running on from the one clicked
// up to a corner, as the stitch tool takes them (Ctrl+click: the one
// edge), and selects them; a click on edges with that trim already, or a
// right-click, takes it off. The Clothing tab sets the trim's kind, colour
// and width, and changes the selected edges' with it.

import (
	"fmt"
	"slices"

	"github.com/ahmedtd/gogames/lib/clothing"
	"github.com/ahmedtd/gogames/lib/imui"
)

// trimSel is the trimmed run selected with the trim tool: edge k of piece
// id's outline, and those running on from it (or k alone if single).
type trimSel struct {
	id, k  int
	single bool
}

func (e *editor) trimTool(p edPointer) {
	switch {
	case p.ok && p.leftPressed:
		e.toggleTrim(p.uv, p.ctrl, false)
	case p.ok && p.rightPressed:
		e.toggleTrim(p.uv, p.ctrl, true)
	}
}

// trimTargetAt finds the run of free outline edges a click at uv trims.
func (e *editor) trimTargetAt(uv [2]float64, single bool) (stitchTarget, string) {
	t, ok := e.stitchTargetAt(uv, single)
	switch {
	case !ok:
		return t, "click on a piece's edge to trim it"
	case t.line >= 0:
		return t, "trim goes on a piece's outline, not on a line inside it"
	case len(e.sharers(t.q, t.k)) > 0:
		return t, "trim goes on a free edge, not on a seam between pieces"
	}
	return t, ""
}

// trimIndex returns t's number in outlines' Trim (its index in e.trims,
// plus one), adding it if it is new.
func (e *editor) trimIndex(t clothing.Trim) uint16 {
	if i := slices.Index(e.trims, t); i >= 0 {
		return uint16(i + 1)
	}
	e.trims = append(e.trims, t)
	return uint16(len(e.trims))
}

// setRunTrim gives the edges of run of piece q trim k (0: none), and
// meshes q again.
func (e *editor) setRunTrim(q *edPiece, run []int, k uint16) error {
	if q.out.Trim == nil {
		q.out.Trim = make([]uint16, len(q.out.Poly))
	}
	for _, j := range run {
		q.out.Trim[j] = k
	}
	return e.remeshAll([]*edPiece{q})
}

// toggleTrim puts the tool's trim on the run a click at uv takes, or
// takes it off if remove is set or the run has it already.
func (e *editor) toggleTrim(uv [2]float64, single, remove bool) {
	t, why := e.trimTargetAt(uv, single)
	if why != "" {
		e.msg = why
		return
	}
	before := e.snapshot()
	k := e.trimIndex(e.trim)
	if !remove {
		remove = true
		for _, j := range t.run {
			remove = remove && t.q.out.TrimAt(j) == k
		}
	}
	set := k
	if remove {
		set = 0
	}
	if err := e.setRunTrim(t.q, t.run, set); err != nil {
		e.restore(before)
		e.msg = err.Error()
		return
	}
	e.pushUndo(before)
	e.commit()
	e.trimEdit = -1
	if remove {
		e.trimSel = nil
		e.msg = "trim removed"
	} else {
		e.trimSel = &trimSel{id: t.q.id, k: t.k, single: single}
		e.msg = "edge trimmed with " + trimName(e.trim)
	}
	if len(t.run) > 1 {
		e.msg += fmt.Sprintf(" (%d edges)", len(t.run))
	}
}

// selectedTrim returns the selected run's piece, its edges and their
// trim's index in e.trims, or a nil piece if nothing trimmed is selected.
func (e *editor) selectedTrim() (*edPiece, []int, int) {
	if e.trimSel == nil {
		return nil, nil, -1
	}
	q := e.piece(e.trimSel.id)
	if q == nil || e.trimSel.k >= len(q.out.Poly) || q.out.TrimAt(e.trimSel.k) == 0 {
		e.trimSel = nil
		return nil, nil, -1
	}
	run := []int{e.trimSel.k}
	if !e.trimSel.single {
		run = e.outlineRun(q, e.trimSel.k)
	}
	k := q.out.TrimAt(e.trimSel.k)
	run = slices.DeleteFunc(run, func(j int) bool { return q.out.TrimAt(j) != k })
	return q, run, int(k) - 1
}

// setTrim makes t the tool's trim, and the selected run's. A run of edits
// to one selection (a drag in the colour picker or on the width) is one
// undo step: the first gives the run a trim of its own, the rest change
// that trim.
func (e *editor) setTrim(t clothing.Trim) {
	e.trim = t
	e.redraw = true
	q, run, cur := e.selectedTrim()
	if q == nil {
		e.msg = "trim: " + trimName(t)
		return
	}
	if cur == e.trimEdit && e.pushes == e.trimPushes {
		e.trims[cur] = t
		e.msg = "trim: " + trimName(t)
		e.commit()
		return
	}
	before := e.snapshot()
	fresh := !slices.Contains(e.trims, t)
	k := e.trimIndex(t)
	if err := e.setRunTrim(q, run, k); err != nil {
		e.restore(before)
		e.msg = err.Error()
		return
	}
	e.pushUndo(before)
	e.commit()
	e.trimEdit, e.trimPushes = -1, e.pushes
	if fresh {
		e.trimEdit = int(k) - 1
	}
	e.msg = "trim: " + trimName(t)
}

// trimName names a trim: its kind, width and colour.
func trimName(t clothing.Trim) string {
	name := fmt.Sprintf("%s %.1f cm", capitalize(t.Kind), 100*t.Width)
	if t.Color != clothing.DefaultTrim(t.Kind).Color {
		name += " " + imui.Hex(toSRGB(t.Color))
	}
	return name
}
