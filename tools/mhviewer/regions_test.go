package main

import (
	"slices"
	"testing"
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
	leather := uint16(slices.Index(e.materials, "leather"))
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
				t.Fatalf("%s: triangle at u=%.4f is %s", when, c[0], e.materials[pc.TriMat[ti]])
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

func TestPanelBar(t *testing.T) {
	p := &panel{rows: map[string][]row{}, bars: map[string]*buttonBar{}}
	p.addBar("Clothing", "Material", "material")
	m, err := newMetrics(1)
	if err != nil {
		t.Fatal(err)
	}
	p.m = m
	p.h = 800
	p.layout()
	p.setBar("material", []panelButton{{label: "Nylon"}, {label: "Leather", on: true}}, "")
	_, top, _ := p.rowAt(p.listY + m.headerH + 1)
	rs := p.barRects("material", top)
	if len(rs) != 2 {
		t.Fatalf("%d buttons", len(rs))
	}
	r := rs[1]
	p.mouse((r.x0+r.x1)/2, (r.y0+r.y1)/2, true, true, false, 0, nil, nil)
	if id, i, ok := p.takeClick(); !ok || id != "material" || i != 1 {
		t.Fatalf("click %q %d %v", id, i, ok)
	}
	if _, _, ok := p.takeClick(); ok {
		t.Fatal("click taken twice")
	}
}
