package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/ahmedtd/gogames/lib/clothing"
	"github.com/ahmedtd/gogames/lib/imui"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// TestMaterialRegions: a line across a piece parts it in two regions; a
// click selects one (inside it, or on its outline), and setting a
// material sets the whole region and nothing else, kept through a
// remesh, undone, and mirrored in mirror mode.
func TestMaterialRegions(t *testing.T) {
	e := testEditor(t)
	e.scale = 1e6
	p := drawPiece(t, e, uvRect(0.40, 0.62, 0.43, 0.65)...)
	e.setTool(toolEdit)
	click(e, [2]float64{0.415, 0.62}, true)
	click(e, [2]float64{0.415, 0.65}, false)
	p = e.piece(p.id)
	if _, n := p.pc.Regions(); len(p.out.Lines) != 1 || n != 2 {
		t.Fatalf("%d lines, %d regions (%s)", len(p.out.Lines), n, e.msg)
	}
	leather := e.materialIndex(clothing.DefaultMaterial(clothing.Leather))
	e.setTool(toolMaterial)
	nu := len(e.undo)
	e.setRegionMaterial(leather)
	if len(e.undo) != nu || e.msg == "" || slices.Contains(e.piece(p.id).pc.TriMat, leather) {
		t.Fatal("set a material with no region selected")
	}
	// A click just outside the left edge selects the left region.
	e.scale = 1000
	click(e, [2]float64{0.40 - 0.002, 0.635}, false)
	if e.region == nil {
		t.Fatal("no region selected by a click on the outline")
	}
	e.setRegionMaterial(leather)
	check := func(when string) {
		t.Helper()
		pc := e.piece(p.id).pc
		for ti := range pc.Tris {
			c := triCentroid(pc, ti)
			if want := c[0] < 0.415; (pc.TriMat[ti] == leather) != want {
				t.Fatalf("%s: triangle at u=%.4f is %s", when, c[0], e.materialName(pc.TriMat[ti]))
			}
		}
	}
	check("set")
	if e.regionMaterial() != int(leather) {
		t.Errorf("selected region is %d", e.regionMaterial())
	}
	// A finer mesh keeps the regions' materials.
	e.setTool(toolEdit)
	e.sel = p.id
	e.setEdge(e.edge / 2)
	check("remeshed")
	e.undoEdit()
	e.undoEdit()
	if slices.Contains(e.piece(p.id).pc.TriMat, leather) {
		t.Fatal("undo left leather")
	}

	// Mirror mode: the region at the mirror image follows.
	e.setTool(toolEdit)
	e.sel = p.id
	e.mat = leather // new pieces' material, not the twin's
	e.mirrorSelected()
	q := e.piece(e.piece(p.id).twin)
	if q == nil {
		t.Fatalf("no twin (%s)", e.msg)
	}
	if slices.Contains(q.pc.TriMat, leather) {
		t.Fatal("the twin is not the piece's mirror: it has leather")
	}
	e.mirror = true
	e.setTool(toolMaterial)
	click(e, [2]float64{0.405, 0.635}, false)
	e.setRegionMaterial(leather)
	n := 0
	for _, m := range e.piece(q.id).pc.TriMat {
		if m == leather {
			n++
		}
	}
	if total := len(e.piece(q.id).pc.TriMat); n == 0 || n == total {
		t.Errorf("twin has %d of %d triangles leather", n, total)
	}
}

// panelFrame runs one frame of the panel, 400 px wide on a 1000 px
// display.
func panelFrame(v *viewer, in imui.Input) {
	v.ui.NewFrame(in, 1000, 800)
	v.panel.draw(v.ui, imui.Rect{X0: 600, Y0: 0, X1: 1000, Y1: 800}, []string{"status"}, v.vals, v.baseline)
	v.ui.EndFrame()
}

// clickItem presses and releases the left button on the item showing
// label, which the last frame laid out.
func clickItem(t *testing.T, v *viewer, label string) {
	t.Helper()
	it, ok := v.ui.FindItem(label)
	if !ok {
		t.Fatalf("no %q in the panel", label)
	}
	in := imui.Input{MouseX: (it.Rect.X0 + it.Rect.X1) / 2, MouseY: (it.Rect.Y0 + it.Rect.Y1) / 2}
	in.Down[imui.MouseLeft] = true
	panelFrame(v, in)
	in.Down[imui.MouseLeft] = false
	panelFrame(v, in)
}

// TestPanelMaterials: the Clothing tab's buttons set the selected
// region's material, its sliders the editor's values, and its fields
// the file and paint.
func TestPanelMaterials(t *testing.T) {
	e := testEditor(t)
	e.scale = 1e6
	p := drawPiece(t, e, uvRect(0.40, 0.62, 0.43, 0.65)...)
	e.setTool(toolEdit)
	click(e, [2]float64{0.415, 0.62}, true)
	click(e, [2]float64{0.415, 0.65}, false)

	ui, err := newUI()
	if err != nil {
		t.Fatal(err)
	}
	v := &viewer{panel: newPanel(&mh.Modifiers{}, clothingSliders), ui: ui, vals: mh.Values{}, baseline: mh.Values{}}
	v.con.ed = e
	v.panel.addTop("Clothing", v.clothingTab)
	v.panel.tab = slices.Index(v.panel.tabs, "Clothing")

	panelFrame(v, imui.Input{})
	if _, ok := v.ui.FindItem("Leather"); ok {
		t.Fatal("material buttons without a region selected")
	}
	e.setTool(toolMaterial)
	e.scale = 1000
	click(e, [2]float64{0.405, 0.635}, false)
	panelFrame(v, imui.Input{})
	clickItem(t, v, "Leather")
	leather := int(e.materialIndex(clothing.DefaultMaterial(clothing.Leather)))
	if got := e.regionMaterial(); got != leather {
		t.Fatalf("region material %d after clicking Leather (%d)", got, leather)
	}
	if n := slices.Index(e.piece(p.id).pc.TriMat, uint16(leather)); n < 0 {
		t.Error("no leather triangle")
	}

	// Drag the brush slider to its right end; a right-click resets it.
	it, ok := v.ui.FindItem("Brush radius")
	if !ok {
		t.Fatal("no brush slider")
	}
	y := (it.Rect.Y0 + it.Rect.Y1) / 2
	g := geom(v.ui)
	in := imui.Input{MouseX: it.Rect.X0 + g.label + 2*v.ui.Px(v.ui.Style.SliderGap), MouseY: y}
	in.Down[imui.MouseLeft] = true
	panelFrame(v, in)
	in.MouseX += 1000 // off the panel: the drag goes on
	panelFrame(v, in)
	in.Down[imui.MouseLeft] = false
	panelFrame(v, in)
	if got := v.vals["clothing/brush"]; got != maxBrush {
		t.Errorf("brush %v after dragging right, want %v", got, maxBrush)
	}
	in = imui.Input{MouseX: it.Rect.X0 + 1, MouseY: y}
	in.Down[imui.MouseRight] = true
	panelFrame(v, in)
	if got := v.vals["clothing/brush"]; got != defBrush {
		t.Errorf("brush %v after a right-click, want %v", got, defBrush)
	}

	// The file field: click, type at the end, Enter.
	clickItem(t, v, "File")
	in = imui.Input{MouseX: -1, MouseY: -1}
	in.Keys[imui.KeyEnd] = true
	panelFrame(v, in)
	panelFrame(v, imui.Input{MouseX: -1, MouseY: -1, Text: "2"})
	in = imui.Input{MouseX: -1, MouseY: -1}
	in.Keys[imui.KeyEnter] = true
	panelFrame(v, in)
	if !strings.HasSuffix(e.path, ".garment2") {
		t.Errorf("path %q after typing", e.path)
	}

	// A palette swatch picks its colour; a custom one replaces it.
	panelFrame(v, imui.Input{})
	clickItem(t, v, "gold")
	if e.paintCol != 3 || e.paintCustom != nil {
		t.Errorf("paint %d %v after clicking gold", e.paintCol, e.paintCustom)
	}
	e.setCustomPaint([3]float64{0.1, 0.2, 0.3})
	if c := e.newStroke([2]float64{}).Color; c[0] != 0.1 || c[2] != 0.3 {
		t.Errorf("stroke colour %v", c)
	}
	if !strings.Contains(e.paintLabel(), "#") {
		t.Errorf("custom paint label %q", e.paintLabel())
	}
}

// TestRegionColor: two regions of one kind take different colours; a run
// of colour edits is one undo step; a new kind keeps a region's own colour
// (and a usual colour becomes the new kind's); the pattern keeps only the
// materials in use.
func TestRegionColor(t *testing.T) {
	e := testEditor(t)
	e.scale = 1e6
	drawPiece(t, e, uvRect(0.40, 0.62, 0.43, 0.65)...)
	e.setTool(toolEdit)
	click(e, [2]float64{0.415, 0.62}, true)
	click(e, [2]float64{0.415, 0.65}, false)
	e.setTool(toolMaterial)
	e.scale = 1000
	left, right := [2]float64{0.405, 0.635}, [2]float64{0.425, 0.635}
	kindAt := func(at [2]float64) clothing.Material {
		t.Helper()
		click(e, at, false)
		return e.materials[e.regionMaterial()]
	}

	click(e, left, false)
	e.setRegionKind(clothing.Canvas)
	click(e, right, false)
	e.setRegionKind(clothing.Canvas)
	if l, r := kindAt(left), kindAt(right); l != clothing.DefaultMaterial(clothing.Canvas) || l != r {
		t.Fatalf("regions %+v and %+v, want usual canvas", l, r)
	}

	// A drag in the picker: three edits, one undo step.
	click(e, left, false)
	nu := len(e.undo)
	for _, g := range []float64{0.1, 0.2, 0.3} {
		e.setRegionColor([3]float64{0.02, g, 0.05})
	}
	green := [3]float64{0.02, 0.3, 0.05}
	if got := kindAt(left); got.Color != green || got.Kind != clothing.Canvas {
		t.Errorf("left region %+v, want green canvas", got)
	}
	if got := kindAt(right); got != clothing.DefaultMaterial(clothing.Canvas) {
		t.Errorf("right region %+v changed with the left", got)
	}
	if len(e.undo) != nu+1 {
		t.Errorf("%d undo steps for one drag", len(e.undo)-nu)
	}

	// A new kind keeps the left's green; the right's usual canvas becomes
	// usual leather.
	click(e, left, false)
	e.setRegionKind(clothing.Leather)
	click(e, right, false)
	e.setRegionKind(clothing.Leather)
	if got := kindAt(left); got != (clothing.Material{Kind: clothing.Leather, Color: green}) {
		t.Errorf("left region %+v, want green leather", got)
	}
	if got := kindAt(right); got != clothing.DefaultMaterial(clothing.Leather) {
		t.Errorf("right region %+v, want usual leather", got)
	}

	pat := e.pattern()
	if len(pat.Materials) != 2 {
		t.Errorf("pattern materials %+v, want the two in use", pat.Materials)
	}
	if err := pat.Validate(); err != nil {
		t.Fatal(err)
	}
	// Undo goes back through the kinds to the green canvas, then before
	// the drag.
	e.undoEdit()
	e.undoEdit()
	if got := kindAt(left); got.Color != green || got.Kind != clothing.Canvas {
		t.Errorf("after undoing the kinds, left is %+v", got)
	}
	e.undoEdit()
	if got := kindAt(left); got != clothing.DefaultMaterial(clothing.Canvas) {
		t.Errorf("after undoing the drag, left is %+v", got)
	}
}
