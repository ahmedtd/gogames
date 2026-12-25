package main

// The drape tool: cloth hanging from a run of edges, such as a skirt
// from a waistband (docs/drapes.md). A click hangs the tool's drape from
// the edges running on from the one clicked up to a corner, as the
// stitch tool takes them (Ctrl+click: the one edge): a piece's outline,
// or a line drawn inside it (a peplum below a bodice's waist). It selects
// them; a click on draped edges, or a right-click, takes the drape off.
// The Clothing tab sets the drape's length, flare, gather, material,
// resolution and whether it is simulated, and changes the selected
// edges' drape with it.

import (
	"fmt"
	"math"
	"slices"

	"github.com/ahmedtd/gogames/lib/clothing"
	"github.com/ahmedtd/gogames/lib/imui"
)

// drapeSel is the draped run selected with the drape tool: edge k of
// piece id's outline, or segment k of its line (line >= 0).
type drapeSel struct {
	id, line, k int
	single      bool
}

func (e *editor) drapeTool(p edPointer) {
	switch {
	case p.ok && p.leftPressed:
		e.toggleDrape(p.uv, p.ctrl, false)
	case p.ok && p.rightPressed:
		e.toggleDrape(p.uv, p.ctrl, true)
	}
}

// drapeTargetAt finds the run of edges or line segments a click at uv
// hangs a drape from.
func (e *editor) drapeTargetAt(uv [2]float64, single bool) (stitchTarget, string) {
	t, ok := e.stitchTargetAt(uv, single)
	if !ok {
		return t, "click on a piece's edge, or a line inside it, to hang a drape from it"
	}
	return t, ""
}

// drapeAt is the drape (0 for none, k for e.drapes[k-1]) on edge or
// segment j of the target's outline or line.
func drapeAt(q *edPiece, line, j int) uint16 {
	if line >= 0 {
		return q.out.Lines[line].DrapeAt(j)
	}
	return q.out.DrapeAt(j)
}

// drapeIndex returns d's number in outlines' and lines' Drape (its index
// in e.drapes, plus one), adding it if it is new.
func (e *editor) drapeIndex(d clothing.Drape) uint16 {
	if i := slices.Index(e.drapes, d); i >= 0 {
		return uint16(i + 1)
	}
	e.drapes = append(e.drapes, d)
	return uint16(len(e.drapes))
}

// setRunDrape hangs drape k (0: none) from the edges of run of piece q's
// outline, or of its line, and meshes q again.
func (e *editor) setRunDrape(q *edPiece, line int, run []int, k uint16) error {
	if line >= 0 {
		ln := &q.out.Lines[line]
		if ln.Drape == nil {
			ln.Drape = make([]uint16, len(ln.Stitched))
		}
		for _, j := range run {
			ln.Drape[j] = k
		}
	} else {
		if q.out.Drape == nil {
			q.out.Drape = make([]uint16, len(q.out.Poly))
		}
		for _, j := range run {
			q.out.Drape[j] = k
		}
	}
	return e.remeshAll([]*edPiece{q})
}

// toolDrape is the tool's drape, in the material the editor is on.
func (e *editor) toolDrape() clothing.Drape {
	d := e.drape
	d.Material, d.Panel = e.mat, nil
	return d
}

// toggleDrape hangs the tool's drape from the run a click at uv takes,
// or takes it off if remove is set or the run has it already.
func (e *editor) toggleDrape(uv [2]float64, single, remove bool) {
	t, why := e.drapeTargetAt(uv, single)
	if why != "" {
		e.msg = why
		return
	}
	before := e.snapshot()
	d := e.toolDrape()
	k := e.drapeIndex(d)
	if !remove {
		remove = true
		for _, j := range t.run {
			remove = remove && drapeAt(t.q, t.line, j) == k
		}
	}
	set := k
	if remove {
		set = 0
	}
	if err := e.setRunDrape(t.q, t.line, t.run, set); err != nil {
		e.restore(before)
		e.msg = err.Error()
		return
	}
	e.pushUndo(before)
	e.commit()
	e.drapeEdit = -1
	if remove {
		e.drapeSel = nil
		e.msg = "drape taken off"
	} else {
		e.drapeSel = &drapeSel{id: t.q.id, line: t.line, k: t.k, single: single}
		e.msg = "drape hung: " + e.drapeName(d)
	}
	if len(t.run) > 1 {
		e.msg += fmt.Sprintf(" (%d edges)", len(t.run))
	}
	if m, ok := clothing.MaterialKind(e.materials[d.Material].Kind); ok && m.Drape.Density <= 0 && !remove {
		e.msg += "; " + e.materials[d.Material].Kind + " doesn't drape"
	}
}

// selectedDrape returns the selected run's piece, its line (or -1), its
// edges or segments, and their drape's index in e.drapes, or a nil piece
// if nothing draped is selected.
func (e *editor) selectedDrape() (*edPiece, int, []int, int) {
	s := e.drapeSel
	if s == nil {
		return nil, -1, nil, -1
	}
	q := e.piece(s.id)
	ok := q != nil
	if ok && s.line >= 0 {
		ok = s.line < len(q.out.Lines) && s.k < len(q.out.Lines[s.line].Stitched)
	} else if ok {
		ok = s.k < len(q.out.Poly)
	}
	if !ok || drapeAt(q, s.line, s.k) == 0 {
		e.drapeSel = nil
		return nil, -1, nil, -1
	}
	run := []int{s.k}
	if !s.single {
		if s.line >= 0 {
			run = lineRun(q.out.Lines[s.line].Pts, s.k)
		} else {
			run = e.outlineRun(q, s.k)
		}
	}
	k := drapeAt(q, s.line, s.k)
	run = slices.DeleteFunc(run, func(j int) bool { return drapeAt(q, s.line, j) != k })
	return q, s.line, run, int(k) - 1
}

// setDrape makes d the tool's drape (its material the editor's), and the
// selected run's. A run of edits to one selection (a drag on a slider)
// is one undo step, as with setGather.
func (e *editor) setDrape(d clothing.Drape) {
	e.drape = d
	e.redraw = true
	e.msg = "drape: " + e.drapeName(d)
	q, line, run, cur := e.selectedDrape()
	if q == nil {
		return
	}
	if cur == e.drapeEdit && e.pushes == e.drapePushes {
		e.drapes[cur] = d
		e.commit()
		return
	}
	before := e.snapshot()
	fresh := !slices.Contains(e.drapes, d)
	k := e.drapeIndex(d)
	if err := e.setRunDrape(q, line, run, k); err != nil {
		e.restore(before)
		e.msg = err.Error()
		return
	}
	e.pushUndo(before)
	e.commit()
	e.drapeEdit, e.drapePushes = -1, e.pushes
	if fresh {
		e.drapeEdit = int(k) - 1
	}
}

// drapeName names a drape: its length, flare, gather and whether it is
// simulated.
func (e *editor) drapeName(d clothing.Drape) string {
	s := fmt.Sprintf("%.0f cm, flare %.2f", 100*d.Length, d.Flare)
	if d.Gather > 0 && int(d.Gather) <= len(e.gathers) {
		s += fmt.Sprintf(", gathered %.2f", e.gathers[d.Gather-1].Fullness)
	}
	if pl := d.Pleats; pl.Kind != "" {
		s += fmt.Sprintf(", %s pleats %.0f cm", pl.Kind, 100*pl.Width)
	}
	if !d.Simulated {
		s += ", skin-bound"
	}
	return s
}

// drapeSettings choose the drape tool's drape, which the selected draped
// edges take too.
func (v *viewer) drapeSettings(ui *imui.Context) {
	e := v.con.ed
	ui.SeparatorText("Drapes")
	if e.tool != toolDrape {
		ui.TextWrappedColored(ui.Style.Colors.TextDim, "Hang skirts and other drapes from edges with the drape tool (V)")
		return
	}
	ui.PushID("drape")
	d := e.toolDrape()
	if q, _, _, k := e.selectedDrape(); q != nil {
		d = e.drapes[k]
	}
	def := clothing.DefaultDrape
	cm := func(label string, x *float64, lo, hi, dflt float64, tip string) bool {
		c := *x * 100
		changed := ui.Slider(label, &c, lo*100, hi*100, imui.SliderOpts{
			Default: dflt * 100, Snap: 0.02, Reset: dflt * 100,
			Format: func(x float64) string { return fmt.Sprintf("%.0f cm", x) },
			Bright: *x != dflt,
		})
		ui.SetItemTooltip(tip)
		if changed {
			*x = math.Round(c) / 100
		}
		return changed
	}
	changed := cm("Length", &d.Length, 0.05, clothing.MaxDrapeLength, def.Length, "How far the cloth hangs down from the edges")
	if ui.Slider("Flare", &d.Flare, clothing.MinFlare, clothing.MaxFlare, imui.SliderOpts{
		Default: def.Flare, Snap: 0.02, Reset: def.Flare,
		Format: func(x float64) string { return fmt.Sprintf("%.2f", x) },
		Bright: d.Flare != def.Flare,
	}) {
		d.Flare = math.Round(d.Flare*20) / 20
		changed = true
	}
	ui.SetItemTooltip("The hem's width against the top's: 1 hangs straight, more flares out, less tapers")
	full := 1.0
	if d.Gather > 0 {
		full = e.gathers[d.Gather-1].Fullness
	}
	if ui.Slider("Gathered", &full, 1, clothing.MaxFullness, imui.SliderOpts{
		Default: 1, Snap: 0.02, Reset: 1,
		Format: func(x float64) string {
			if x < clothing.MinFullness {
				return "no"
			}
			return fmt.Sprintf("%.2f", x)
		},
		Bright: full != 1,
	}) {
		full = math.Round(full*20) / 20
		d.Gather = 0
		if full >= clothing.MinFullness {
			d.Gather = e.gatherIndex(clothing.Gather{Fullness: full, Run: clothing.DefaultGather.Run})
		}
		changed = true
	}
	ui.SetItemTooltip("How much longer the cloth is at the top than the edges it hangs from, gathered into them")
	ui.BeginFlow()
	for _, kind := range append([]string{""}, clothing.PleatKinds...) {
		label := "No pleats"
		if kind != "" {
			label = capitalize(kind) + " pleats"
		}
		if ui.ToggleButton(label, d.Pleats.Kind == kind) && d.Pleats.Kind != kind {
			switch {
			case kind == "":
				d.Pleats = clothing.Pleats{}
			case d.Pleats.Kind == "":
				d.Pleats = clothing.DefaultPleats
				d.Pleats.Kind = kind
			default:
				d.Pleats.Kind = kind
			}
			changed = true
		}
	}
	ui.EndFlow()
	ui.SetItemTooltip("Knife pleats fold one way, each over the next; box pleats fold away from each other either side of a flat box. Pressed flat at the top, they open out down the cloth")
	if d.Pleats.Kind != "" {
		dp := clothing.DefaultPleats
		changed = cm("Pleat width", &d.Pleats.Width, clothing.MinPleatWidth, clothing.MaxPleatWidth, dp.Width, "Each pleat's width at the top; a tube has a whole number of them round it") || changed
		depth := d.Pleats.Depth * 1000
		if ui.Slider("Pleat depth", &depth, 1, clothing.MaxPleatDepth*1000, imui.SliderOpts{
			Default: dp.Depth * 1000, Snap: 0.02, Reset: dp.Depth * 1000,
			Format: func(x float64) string { return fmt.Sprintf("%.0f mm", x) },
			Bright: d.Pleats.Depth != dp.Depth,
		}) {
			d.Pleats.Depth = math.Round(depth) / 1000
			changed = true
		}
		ui.SetItemTooltip("How far the pleats stand out at the hem")
	}
	names := make([]string, len(e.materials))
	for i := range e.materials {
		names[i] = e.materialName(uint16(i))
	}
	mi := int(d.Material)
	if ui.Combo("Material", &mi, names) {
		d.Material = uint16(mi)
		e.mat = d.Material
		changed = true
	}
	ui.SetItemTooltip("The cloth's material; M cycles the kind, as for pieces")
	if ui.Checkbox("Simulated", &d.Simulated) {
		changed = true
	}
	ui.SetItemTooltip("Simulated cloth swings, falls and drags; otherwise it is bound to the skin, like a piece (a pencil skirt)")
	if d.Simulated {
		changed = cm("Hold", &d.Hold, 0, clothing.MaxDrapeHold, def.Hold, "How far the hem may stray from its rest shape while the body is animated") || changed
	}
	changed = cm("Spacing", &d.Spacing, clothing.MinDrapeSpacing, clothing.MaxDrapeSpacing, def.Spacing, "The simulation grid's spacing: finer folds more, and costs more") || changed
	if changed {
		e.setDrape(d)
	}
	ui.PopID()
}
