package main

import (
	"testing"

	"github.com/ahmedtd/gogames/lib/clothing"
)

// TestGatherTool: a click gathers the run of edges to the next corner and
// selects it; the Clothing tab's settings restyle it in one undo step; a
// second click ungathers it; on a seam, only the side clicked gathers.
func TestGatherTool(t *testing.T) {
	e := testEditor(t)
	e.scale = 1e6
	e.mat = e.materialIndex(clothing.DefaultMaterial(clothing.Cotton))
	a := drawPiece(t, e, uvRect(0.36, 0.62, 0.40, 0.64)...)
	b := drawPiece(t, e, uvRect(0.36, 0.64, 0.40, 0.66)...)
	e.setTool(toolGather)
	gathered := func(q *edPiece) int {
		n := 0
		for i := range q.out.Poly {
			if q.out.GatherAt(i) > 0 {
				n++
			}
		}
		return n
	}
	// The top hem of b.
	click(e, [2]float64{0.38, 0.66}, false)
	if gathered(e.piece(b.id)) == 0 || e.gatherSel == nil {
		t.Fatalf("top hem not gathered (%s)", e.msg)
	}
	p := e.pattern()
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(p.Gathers) != 1 || p.Gathers[0] != clothing.DefaultGather {
		t.Errorf("gathers %+v", p.Gathers)
	}
	// Restyle: a drag on a slider is one undo step.
	before := len(e.undo)
	for _, f := range []float64{2, 2.2, 2.4} {
		g := e.gather
		g.Fullness = f
		e.setGather(g)
	}
	if _, _, k := e.selectedGather(); k < 0 || e.gathers[k].Fullness != 2.4 || len(e.undo) != before+1 {
		t.Errorf("restyled to %+v in %d undo steps", e.gathers, len(e.undo)-before)
	}
	if p := e.pattern(); len(p.Gathers) != 1 || p.Gathers[0].Fullness != 2.4 {
		t.Errorf("pattern gathers %+v", p.Gathers)
	}
	// Again: ungathered.
	click(e, [2]float64{0.38, 0.66}, false)
	if n := gathered(e.piece(b.id)); n != 0 {
		t.Errorf("%d edges still gathered", n)
	}
	// The seam between a and b, clicked from a's side: a gathers, b
	// doesn't.
	click(e, [2]float64{0.38, 0.639999}, false)
	if gathered(e.piece(a.id)) == 0 || gathered(e.piece(b.id)) != 0 {
		t.Errorf("seam gathered on a %d, b %d edges", gathered(e.piece(a.id)), gathered(e.piece(b.id)))
	}
	if err := e.pattern().Validate(); err != nil {
		t.Fatal(err)
	}
	e.undoEdit()
	if gathered(e.piece(a.id)) != 0 {
		t.Error("undo left the seam gathered")
	}
}
