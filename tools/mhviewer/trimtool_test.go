package main

import (
	"slices"
	"testing"

	"github.com/ahmedtd/gogames/lib/clothing"
)

// trimmed counts the edges of piece id's outline with trim k (0: any).
func trimmed(e *editor, id int, k uint16) int {
	n := 0
	for i := range e.piece(id).out.Poly {
		if t := e.piece(id).out.TrimAt(i); t > 0 && (k == 0 || t == k) {
			n++
		}
	}
	return n
}

func TestTrimTool(t *testing.T) {
	e := testEditor(t)
	p := drawPiece(t, e, uvRect(0.40, 0.62, 0.43, 0.65)...)
	e.mirrorSelected()
	tw := p.twin
	if tw == 0 {
		t.Fatalf("no twin: %s", e.msg)
	}
	e.scale = 1000
	e.setTool(toolTrim)
	bottom := [2]float64{0.415, 0.62}
	click(e, bottom, false)
	if n := trimmed(e, p.id, 0); n != 1 {
		t.Fatalf("%d edges trimmed, want the bottom one (%s)", n, e.msg)
	}
	if n := trimmed(e, tw, 0); n != 1 {
		t.Errorf("the twin has %d edges trimmed, want its mirror image's one", n)
	}
	if q, _, run, _ := e.selectedTrim(); q == nil || len(run) != 1 {
		t.Errorf("the trimmed edge is not selected")
	}

	// The pattern has the lace, and dresses with it.
	pat := e.pattern()
	if len(pat.Trims) != 1 || pat.Trims[0] != clothing.DefaultTrim(clothing.Lace) {
		t.Fatalf("pattern trims %+v, want the usual lace", pat.Trims)
	}
	g, err := clothing.Conform(pat, e.surf)
	if err != nil {
		t.Fatal(err)
	}
	d := g.Dress()
	if !slices.ContainsFunc(d.Parts, func(p clothing.DressPart) bool { return p.Kind == clothing.Lace && len(p.Faces) > 0 }) {
		t.Error("no lace drawn")
	}

	// A drag in the colour picker: one undo step, and a trim of its own.
	nu := len(e.undo)
	for _, g := range []float64{0.1, 0.2, 0.3} {
		tr := e.trim
		tr.Color = [3]float64{0.1, g, 0.6}
		e.setTrim(tr)
	}
	if len(e.undo) != nu+1 {
		t.Errorf("%d undo steps for one drag", len(e.undo)-nu)
	}
	_, _, _, k := e.selectedTrim()
	if got := e.trims[k].Color; got != [3]float64{0.1, 0.3, 0.6} {
		t.Errorf("selected trim colour %v", got)
	}
	if !slices.Contains(e.trims, clothing.DefaultTrim(clothing.Lace)) {
		t.Error("the usual lace was changed in place")
	}
	wide := e.trim
	wide.Width = 0.04
	e.setTrim(wide)
	if _, _, _, k := e.selectedTrim(); e.trims[k].Width != 0.04 {
		t.Errorf("width %v, want 0.04", e.trims[k].Width)
	}

	// Saved and opened again, the trim is still there.
	if err := e.save(); err != nil {
		t.Fatal(err)
	}
	e2, err := newEditor(e.surf, e.path)
	if err != nil {
		t.Fatal(err)
	}
	pat2 := e2.pattern()
	if len(pat2.Trims) != 1 || pat2.Trims[0] != wide {
		t.Errorf("reopened trims %+v, want %+v", pat2.Trims, wide)
	}
	n := 0
	for _, q := range e2.pieces {
		for i := range q.out.Poly {
			if q.out.TrimAt(i) > 0 {
				n++
			}
		}
	}
	if n != 2 {
		t.Errorf("reopened, %d edges trimmed, want 2", n)
	}

	// Clicking edges with the tool's trim takes it off; undo puts it
	// back.
	click(e, bottom, false)
	if n := trimmed(e, p.id, 0); n != 0 {
		t.Errorf("a second click left %d edges trimmed (%s)", n, e.msg)
	}
	e.undoEdit()
	if n := trimmed(e, p.id, 0); n != 1 {
		t.Errorf("after undo, %d edges trimmed", n)
	}
	// Right-click takes it off too.
	e.pointer(edPointer{uv: bottom, ok: true, right: true, rightPressed: true})
	if n := trimmed(e, p.id, 0); n != 0 {
		t.Errorf("right-click left %d edges trimmed", n)
	}
}

// Trim goes only on free edges of the outline.
func TestTrimFreeEdgesOnly(t *testing.T) {
	e := testEditor(t)
	e.scale = 1e6
	a := drawPiece(t, e, uvRect(0.40, 0.62, 0.43, 0.65)...)
	drawPiece(t, e, uvRect(0.43, 0.62, 0.46, 0.65)...)
	e.scale = 1000
	e.setTool(toolTrim)
	click(e, [2]float64{0.43, 0.635}, false)
	if n := trimmed(e, a.id, 0); n != 0 {
		t.Errorf("a seam was trimmed (%s)", e.msg)
	}
}
