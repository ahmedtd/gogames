package main

import (
	"bytes"
	"math"
	"testing"

	"github.com/ahmedtd/gogames/lib/clothing"
)

// TestEditorDrapes: an edge's drape survives remeshing, and the pattern
// keeps only the drapes its edges use, with their materials and gathers
// remapped; saved and opened again, the edge still hangs it.
func TestEditorDrapes(t *testing.T) {
	e := testEditor(t)
	p := drawPiece(t, e, uvRect(0.36, 0.62, 0.40, 0.66)...)
	cotton := e.materialIndex(clothing.Material{Kind: clothing.Cotton, Color: [3]float64{0.5, 0.1, 0.1}})
	e.gathers = []clothing.Gather{clothing.DefaultGather, {Fullness: 2.5, Run: 0.1}}
	unused := clothing.DefaultDrape
	unused.Material = e.mat
	skirt := clothing.DefaultDrape
	skirt.Material, skirt.Gather, skirt.Length = cotton, 2, 0.6
	e.drapes = []clothing.Drape{unused, skirt}
	p.out = p.out.Clone()
	p.out.Drape[0] = 2 // the bottom edge hangs the skirt
	if err := e.remesh(p); err != nil {
		t.Fatal(err)
	}
	if len(p.pc.Draped) == 0 {
		t.Fatal("remeshed piece has no draped edges")
	}
	pat := e.pattern()
	if err := pat.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(pat.Drapes) != 1 {
		t.Fatalf("%d drapes, want 1", len(pat.Drapes))
	}
	d := pat.Drapes[0]
	if pat.Materials[d.Material] != e.materials[cotton] || d.Gather == 0 || pat.Gathers[d.Gather-1] != e.gathers[1] || d.Length != 0.6 {
		t.Errorf("drape %+v, materials %+v, gathers %+v", d, pat.Materials, pat.Gathers)
	}
	for _, de := range pat.Pieces[0].Draped {
		if de.Drape != 0 {
			t.Errorf("draped edge %v hangs drape %d", de.Edge, de.Drape)
		}
	}

	var b bytes.Buffer
	if err := clothing.WriteGarment(&b, pat); err != nil {
		t.Fatal(err)
	}
	read, err := clothing.ReadGarment(&b)
	if err != nil {
		t.Fatal(err)
	}
	f := testEditor(t)
	if err := f.load(read); err != nil {
		t.Fatal(err)
	}
	o := f.pieces[0].out
	n := 0
	for i := range o.Poly {
		if k := o.DrapeAt(i); k > 0 {
			n++
			if f.drapes[k-1] != read.Drapes[0] {
				t.Errorf("edge %d hangs %+v", i, f.drapes[k-1])
			}
		}
	}
	if n != 1 {
		t.Errorf("%d outline edges draped after opening, want 1", n)
	}
}

// TestDrapeTool: a click hangs the tool's drape from the run of edges
// (in the editor's material), and selects it; the Clothing tab's settings
// change it in one undo step; a click on a line hangs one from the line;
// a second click takes a drape off.
func TestDrapeTool(t *testing.T) {
	e := testEditor(t)
	e.scale = 1e6
	e.mat = e.materialIndex(clothing.DefaultMaterial(clothing.Cotton))
	p := drawPiece(t, e, uvRect(0.36, 0.62, 0.40, 0.66)...)
	e.setTool(toolDrape)
	draped := func() (outline, line int) {
		q := e.piece(p.id)
		for i := range q.out.Poly {
			if q.out.DrapeAt(i) > 0 {
				outline++
			}
		}
		for _, ln := range q.out.Lines {
			for i := range ln.Stitched {
				if ln.DrapeAt(i) > 0 {
					line++
				}
			}
		}
		return outline, line
	}
	click(e, [2]float64{0.38, 0.62}, false)
	if n, _ := draped(); n != 1 || e.drapeSel == nil {
		t.Fatalf("%d edges draped (%s)", n, e.msg)
	}
	pat := e.pattern()
	if err := pat.Validate(); err != nil {
		t.Fatal(err)
	}
	want := clothing.DefaultDrape
	want.Material = 0
	if len(pat.Drapes) != 1 || pat.Drapes[0] != want || pat.Materials[0].Kind != clothing.Cotton {
		t.Fatalf("drapes %+v, materials %+v", pat.Drapes, pat.Materials)
	}
	// Restyle: a drag on a slider is one undo step.
	before := len(e.undo)
	for _, l := range []float64{0.4, 0.35, 0.3} {
		d := e.drapes[0]
		d.Length = l
		e.setDrape(d)
	}
	if _, _, _, k := e.selectedDrape(); k < 0 || e.drapes[k].Length != 0.3 || len(e.undo) != before+1 {
		t.Errorf("restyled to %+v in %d undo steps", e.drapes, len(e.undo)-before)
	}
	if pat := e.pattern(); len(pat.Drapes) != 1 || pat.Drapes[0].Length != 0.3 {
		t.Errorf("pattern drapes %+v", pat.Drapes)
	}
	// Again: taken off.
	click(e, [2]float64{0.38, 0.62}, false)
	if n, _ := draped(); n != 0 {
		t.Errorf("%d edges still draped", n)
	}
	// A line inside the piece (Ctrl+click in the edit tool draws one).
	q := e.piece(p.id)
	q.out = q.out.Clone()
	q.out.Lines = append(q.out.Lines, clothing.Line{Pts: [][2]float64{{0.365, 0.64}, {0.395, 0.64}}, Stitched: []bool{false}})
	if err := e.remeshAll([]*edPiece{q}); err != nil {
		t.Fatal(err)
	}
	e.setTool(toolDrape)
	click(e, [2]float64{0.38, 0.64}, false)
	if _, n := draped(); n != 1 {
		t.Fatalf("%d line segments draped (%s)", n, e.msg)
	}
	if q, line, _, _ := e.selectedDrape(); q == nil || line != 0 {
		t.Errorf("the line's drape isn't selected")
	}
	if err := e.pattern().Validate(); err != nil {
		t.Fatal(err)
	}
	e.undoEdit()
	if _, n := draped(); n != 0 {
		t.Error("undo left the line draped")
	}
}

// A drape's panel opens in place of the body (U): its hem band takes
// another material, a slit is cut up from its hem, undo stays on the
// panel, and the pattern's drape has the panel, which compiles to a
// rig with its slit.
func TestDrapePanelEditor(t *testing.T) {
	e := testEditor(t)
	e.scale = 1e5
	e.mat = e.materialIndex(clothing.DefaultMaterial(clothing.Cotton))
	red := e.materialIndex(clothing.Material{Kind: clothing.Cotton, Color: [3]float64{0.7, 0.1, 0.1}})
	body := drawPiece(t, e, uvRect(0.30, 0.62, 0.46, 0.66)...)
	e.setTool(toolDrape)
	click(e, [2]float64{0.38, 0.62}, false)
	if e.drapeSel == nil {
		t.Fatalf("no drape (%s)", e.msg)
	}
	e.togglePanel()
	if e.panel == nil || len(e.pieces) != 1 || e.tool != toolEdit {
		t.Fatalf("panel not open: %s", e.msg)
	}
	w, l := e.panel.size[0], e.panel.size[1]
	t.Logf("panel shown %.3f by %.3f UV", w, l)
	if math.Abs(w-0.16) > 1e-6 || math.Abs(l-clothing.DefaultDrape.Length*uvPerMeter) > 1e-6 {
		t.Errorf("panel %.3f by %.3f", w, l)
	}
	e.setTool(toolGather)
	if e.tool != toolEdit {
		t.Error("the gather tool works on a panel")
	}

	// A hem band.
	before := e.snapshot()
	if err := e.addLine(e.pieces[0], [][2]float64{{0, -0.8 * l}, {w, -0.8 * l}}, true); err != nil {
		t.Fatal(err)
	}
	e.pushUndo(before)
	e.commit()
	e.setTool(toolMaterial)
	click(e, [2]float64{w / 2, -0.9 * l}, false)
	e.setRegionMaterial(red)
	// A slit, up from the hem's middle.
	e.setTool(toolSlit)
	click(e, [2]float64{w / 2, -l}, false)
	click(e, [2]float64{w / 2, -0.85 * l}, false)
	pn := e.drapes[e.panel.drape].Panel
	if pn == nil || len(pn.Cut) == 0 {
		t.Fatalf("no slit (%s)", e.msg)
	}
	mats := map[uint16]bool{}
	for _, m := range pn.TriMat {
		mats[m] = true
	}
	if !mats[red] || len(mats) != 2 {
		t.Errorf("panel materials %v", mats)
	}
	e.undoEdit()
	if e.panel == nil || len(e.pieces) != 1 || len(e.drapes[e.panel.drape].Panel.Cut) != 0 {
		t.Fatalf("undo left the panel (%v) or the slit", e.panel != nil)
	}
	e.redoEdit()

	// Lace on the hem and up the slit, the band's line stitched, a rivet.
	e.setTool(toolTrim)
	click(e, [2]float64{w / 4, -l}, false)
	click(e, [2]float64{w / 2, -0.92 * l}, false)
	if q, line, run, _ := e.selectedTrim(); q == nil || line < 0 || len(run) == 0 {
		t.Fatalf("slit not trimmed: %s", e.msg)
	}
	e.setTool(toolStitch)
	click(e, [2]float64{w / 4, -0.8 * l}, false)
	e.setTool(toolDecor)
	click(e, [2]float64{w / 4, -0.4 * l}, false)
	pn = e.drapes[e.panel.drape].Panel
	t.Logf("panel: %d trimmed, %d stitched, %d decorations", len(pn.Trimmed), len(pn.Stitched), len(pn.Decor))
	if len(pn.Trimmed) <= 2*len(pn.Cut) || len(pn.Stitched) == 0 || len(pn.Decor) != 1 {
		t.Fatalf("panel: %d trimmed for %d cut edges, %d stitched, %d decorations", len(pn.Trimmed), len(pn.Cut), len(pn.Stitched), len(pn.Decor))
	}
	if uv := pn.Decor[0].UV; math.Abs(uv[0]-0.25) > 1e-6 || math.Abs(uv[1]+0.4) > 1e-6 {
		t.Errorf("rivet at %.4f in the panel's space", uv)
	}

	e.togglePanel()
	if e.panel != nil || len(e.pieces) != 1 || e.pieces[0].id != body.id || e.tool != toolDrape {
		t.Fatal("not back on the body")
	}
	pat := e.pattern()
	if err := pat.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(pat.Drapes) != 1 || pat.Drapes[0].Panel == nil || len(pat.Drapes[0].Panel.Cut) == 0 {
		t.Fatalf("pattern drapes %+v", pat.Drapes)
	}
	var b bytes.Buffer
	if err := clothing.WriteGarment(&b, pat); err != nil {
		t.Fatal(err)
	}
	g, err := clothing.Conform(pat, e.surf)
	if err != nil {
		t.Fatal(err)
	}
	dr := g.Dress()
	if len(dr.Drapes) != 1 || len(dr.Drapes[0].Slits) != 1 {
		t.Fatalf("%d rigs (%d skipped)", len(dr.Drapes), dr.Skipped)
	}
	r := dr.Drapes[0]
	t.Logf("rig %d by %d, slit at column %d from row %.2f", r.Rows, r.Cols, r.Slits[0].Col, r.Slits[0].Top)
	kinds := map[string]int{}
	for _, part := range r.Parts {
		kinds[part.Kind]++
	}
	// Thread in each side's material's: the band's, and above it.
	if kinds[clothing.Thread] != 2 || kinds[clothing.Lace] != 1 || kinds[clothing.Metal] != 1 {
		t.Errorf("drape parts %v", kinds)
	}
	// Read back, the panel is the same, and opens again as it was.
	back, err := clothing.ReadGarment(&b)
	if err != nil {
		t.Fatal(err)
	}
	if bp := back.Drapes[0].Panel; len(bp.Decor) != 1 || len(bp.Trimmed) != len(pat.Drapes[0].Panel.Trimmed) {
		t.Errorf("read back %d decorations, %d trimmed", len(bp.Decor), len(bp.Trimmed))
	}
	e.togglePanel()
	if e.panel == nil {
		t.Fatalf("panel not open again: %s", e.msg)
	}
	o := e.pieces[0].out
	trimmed := 0
	for _, ln := range o.Lines {
		for i := range len(ln.Pts) - 1 {
			if ln.CutAt(i) && ln.TrimAt(i) > 0 {
				trimmed++
			}
		}
	}
	if trimmed == 0 || len(e.pieces[0].pc.Decor) != 1 {
		t.Errorf("reopened: %d trimmed slit segments, %d decorations", trimmed, len(e.pieces[0].pc.Decor))
	}
}
