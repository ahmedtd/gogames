package main

import (
	"testing"

	"github.com/ahmedtd/gogames/lib/clothing"
)

// TestLaceTool: eyelets placed with the decor tool are laced through in
// turn; a click off them finishes; the lacing follows a moved eyelet,
// drops a removed one, restyles when selected, and undoes.
func TestLaceTool(t *testing.T) {
	e := testEditor(t)
	e.scale = 1e6
	drawPiece(t, e, uvRect(0.36, 0.62, 0.40, 0.66)...)
	e.setTool(toolDecor)
	e.decorKind = clothing.Eyelet
	eyes := [][2]float64{{0.365, 0.63}, {0.395, 0.63}, {0.365, 0.645}, {0.395, 0.645}}
	for _, uv := range eyes {
		click(e, uv, false)
	}
	click(e, [2]float64{0.38, 0.655}, false) // a rivet's place, but eyelets chosen
	e.setTool(toolLace)
	click(e, [2]float64{0.38, 0.625}, false) // nothing there
	if len(e.laces) != 0 {
		t.Fatalf("a click off the eyelets laced %v", e.laces)
	}
	for i, uv := range eyes {
		click(e, uv, i == 2) // the span to the third under the cloth
	}
	if !e.laceDrawing || len(e.laces) != 1 || len(e.laces[0].Eyelets) != 4 {
		t.Fatalf("lacing %+v, drawing %v (%s)", e.laces, e.laceDrawing, e.msg)
	}
	click(e, [2]float64{0.38, 0.625}, false) // finishes
	if e.laceDrawing || e.laceSel != 0 {
		t.Fatalf("drawing %v, selected %d after finishing", e.laceDrawing, e.laceSel)
	}
	p := e.pattern()
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(p.Laces) != 1 || len(p.Laces[0].Eyelets) != 4 || !p.Laces[0].Hidden(1) || p.Laces[0].Hidden(0) {
		t.Fatalf("pattern laces %+v", p.Laces)
	}

	// Restyle the selected lacing; a run of edits is one undo step.
	before := len(e.undo)
	for _, w := range []float64{0.004, 0.005, 0.006} {
		l := e.laces[0]
		l.Width = w
		e.setLace(l)
	}
	if e.laces[0].Width != 0.006 || len(e.undo) != before+1 {
		t.Errorf("width %v, %d undo steps for the run", e.laces[0].Width, len(e.undo)-before)
	}

	// Move an eyelet: the lacing follows.
	e.setTool(toolDecor)
	to := [2]float64{0.396, 0.636}
	drag(e, eyes[1], to)
	if got := e.laces[0].Eyelets[1]; got != to {
		t.Fatalf("lacing through %v after the eyelet moved to %v", got, to)
	}
	// Remove one: the pattern's lacing skips it.
	e.pointer(edPointer{uv: eyes[3], ok: true, right: true, rightPressed: true})
	p = e.pattern()
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(p.Laces) != 1 || len(p.Laces[0].Eyelets) != 3 {
		t.Fatalf("pattern laces %+v after removing an eyelet", p.Laces)
	}
	e.undoEdit()
	if n := len(e.pattern().Laces[0].Eyelets); n != 4 {
		t.Errorf("%d eyelets after undo", n)
	}

	// Right-click a span removes the lacing.
	e.setTool(toolLace)
	mid := lerp2v(eyes[0], to, 0.5)
	e.pointer(edPointer{uv: mid, ok: true, right: true, rightPressed: true})
	if len(e.laces) != 0 {
		t.Errorf("laces %v after right-clicking a span", e.laces)
	}

	// Backspace takes back eyelets while drawing; one left is abandoned.
	click(e, eyes[0], false)
	click(e, to, false)
	e.backspace()
	if len(e.laces) != 1 || len(e.laces[0].Eyelets) != 1 {
		t.Fatalf("laces %+v after backspace", e.laces)
	}
	e.enter()
	if len(e.laces) != 0 || e.laceDrawing {
		t.Errorf("laces %+v, drawing %v after finishing with one eyelet", e.laces, e.laceDrawing)
	}
}
