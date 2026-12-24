package main

// The gather tool: edges along which the cloth is gathered into folds. A
// click gathers the edges running on from the one clicked up to a corner,
// as the stitch tool takes them (Ctrl+click: the one edge), and selects
// them; a click on edges gathered already, or a right-click, ungathers
// them. On a seam it gathers the side clicked: a skirt into its waistband,
// a sleeve into its armhole. The Clothing tab sets the gather's fullness
// and how far its folds run, and changes the selected edges' with it.

import (
	"fmt"
	"math"
	"slices"

	"github.com/ahmedtd/gogames/lib/clothing"
	"github.com/ahmedtd/gogames/lib/imui"
)

// gatherSel is the gathered run selected with the gather tool, as
// trimSel.
type gatherSel struct {
	id, k  int
	single bool
}

func (e *editor) gatherTool(p edPointer) {
	switch {
	case p.ok && p.leftPressed:
		e.toggleGather(p.uv, p.ctrl, false)
	case p.ok && p.rightPressed:
		e.toggleGather(p.uv, p.ctrl, true)
	}
}

// gatherTargetAt finds the run of outline edges a click at uv gathers.
func (e *editor) gatherTargetAt(uv [2]float64, single bool) (stitchTarget, string) {
	t, ok := e.stitchTargetAt(uv, single)
	switch {
	case !ok:
		return t, "click on a piece's edge to gather it"
	case t.line >= 0:
		return t, "gathers go on a piece's outline, not on a line inside it"
	}
	return t, ""
}

// gatherIndex returns g's number in outlines' Gather (its index in
// e.gathers, plus one), adding it if it is new.
func (e *editor) gatherIndex(g clothing.Gather) uint16 {
	if i := slices.Index(e.gathers, g); i >= 0 {
		return uint16(i + 1)
	}
	e.gathers = append(e.gathers, g)
	return uint16(len(e.gathers))
}

// setRunGather gives the edges of run of piece q gather k (0: none), and
// meshes q again.
func (e *editor) setRunGather(q *edPiece, run []int, k uint16) error {
	if q.out.Gather == nil {
		q.out.Gather = make([]uint16, len(q.out.Poly))
	}
	for _, j := range run {
		q.out.Gather[j] = k
	}
	return e.remeshAll([]*edPiece{q})
}

// toggleGather gathers the run a click at uv takes with the tool's
// gather, or ungathers it if remove is set or the run has it already.
func (e *editor) toggleGather(uv [2]float64, single, remove bool) {
	t, why := e.gatherTargetAt(uv, single)
	if why != "" {
		e.msg = why
		return
	}
	before := e.snapshot()
	k := e.gatherIndex(e.gather)
	if !remove {
		remove = true
		for _, j := range t.run {
			remove = remove && t.q.out.GatherAt(j) == k
		}
	}
	set := k
	if remove {
		set = 0
	}
	if err := e.setRunGather(t.q, t.run, set); err != nil {
		e.restore(before)
		e.msg = err.Error()
		return
	}
	e.pushUndo(before)
	e.commit()
	e.gatherEdit = -1
	if remove {
		e.gatherSel = nil
		e.msg = "gathers removed"
	} else {
		e.gatherSel = &gatherSel{id: t.q.id, k: t.k, single: single}
		e.msg = "edge gathered: " + gatherName(e.gather)
	}
	if len(t.run) > 1 {
		e.msg += fmt.Sprintf(" (%d edges)", len(t.run))
	}
	if m, ok := clothing.MaterialKind(e.materials[t.q.mat].Kind); ok && m.Gather.Pitch <= 0 && !remove {
		e.msg += "; " + e.materials[t.q.mat].Kind + " doesn't gather, cotton does"
	}
}

// selectedGather returns the selected run's piece, its edges and their
// gather's index in e.gathers, or a nil piece if nothing gathered is
// selected.
func (e *editor) selectedGather() (*edPiece, []int, int) {
	if e.gatherSel == nil {
		return nil, nil, -1
	}
	q := e.piece(e.gatherSel.id)
	if q == nil || e.gatherSel.k >= len(q.out.Poly) || q.out.GatherAt(e.gatherSel.k) == 0 {
		e.gatherSel = nil
		return nil, nil, -1
	}
	run := []int{e.gatherSel.k}
	if !e.gatherSel.single {
		run = e.outlineRun(q, e.gatherSel.k)
	}
	k := q.out.GatherAt(e.gatherSel.k)
	run = slices.DeleteFunc(run, func(j int) bool { return q.out.GatherAt(j) != k })
	return q, run, int(k) - 1
}

// setGather makes g the tool's gather, and the selected run's. A run of
// edits to one selection (a drag on a slider) is one undo step, as with
// setTrim.
func (e *editor) setGather(g clothing.Gather) {
	e.gather = g
	e.redraw = true
	e.msg = "gather: " + gatherName(g)
	q, run, cur := e.selectedGather()
	if q == nil {
		return
	}
	if cur == e.gatherEdit && e.pushes == e.gatherPushes {
		e.gathers[cur] = g
		e.commit()
		return
	}
	before := e.snapshot()
	fresh := !slices.Contains(e.gathers, g)
	k := e.gatherIndex(g)
	if err := e.setRunGather(q, run, k); err != nil {
		e.restore(before)
		e.msg = err.Error()
		return
	}
	e.pushUndo(before)
	e.commit()
	e.gatherEdit, e.gatherPushes = -1, e.pushes
	if fresh {
		e.gatherEdit = int(k) - 1
	}
}

// gatherName names a gather: its fullness and how far its folds run.
func gatherName(g clothing.Gather) string {
	return fmt.Sprintf("fullness %.2f, folds %.0f cm", g.Fullness, 100*g.Run)
}

// gatherSettings choose the gather tool's gather: its fullness and its
// folds' run, which the selected gathered edges take too.
func (v *viewer) gatherSettings(ui *imui.Context) {
	e := v.con.ed
	ui.SeparatorText("Gathers")
	if e.tool != toolGather {
		ui.TextWrappedColored(ui.Style.Colors.TextDim, "Gather edges with the gather tool (H)")
		return
	}
	ui.PushID("gather")
	g := e.gather
	if q, _, k := e.selectedGather(); q != nil {
		g = e.gathers[k]
	}
	def := clothing.DefaultGather
	if ui.Slider("Fullness", &g.Fullness, 1.1, clothing.MaxFullness, imui.SliderOpts{
		Default: def.Fullness, Snap: 0.02, Reset: def.Fullness,
		Format: func(x float64) string { return fmt.Sprintf("%.2f", x) },
		Bright: g.Fullness != def.Fullness,
	}) {
		g.Fullness = math.Round(g.Fullness*20) / 20
		e.setGather(g)
	}
	ui.SetItemTooltip("How much longer the cloth is than the edge it is gathered into")
	cm := g.Run * 100
	if ui.Slider("Folds run", &cm, 1, 100*clothing.MaxGatherRun, imui.SliderOpts{
		Default: def.Run * 100, Snap: 0.02, Reset: def.Run * 100,
		Format: func(x float64) string { return fmt.Sprintf("%.0f cm", x) },
		Bright: g.Run != def.Run,
	}) {
		g.Run = math.Round(cm) / 100
		e.setGather(g)
	}
	ui.SetItemTooltip("How far the folds run back into the cloth before they die out")
	ui.PopID()
}
