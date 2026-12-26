package main

import (
	"image"
	"testing"
	"time"

	"github.com/ahmedtd/gogames/lib/clothing"
	"github.com/ahmedtd/gogames/lib/figure"
)

func TestPaintTool(t *testing.T) {
	e := testEditor(t)
	e.setTool(toolPaint)
	e.brush = 0.01
	gen := e.paintGen
	a, b := [2]float64{0.36, 0.60}, [2]float64{0.40, 0.60}
	drag(e, a, b)
	if len(e.paint) != 1 || len(e.undo) != 1 || e.paintGen == gen {
		t.Fatalf("%d strokes, %d undo steps, gen %d", len(e.paint), len(e.undo), e.paintGen)
	}
	s := e.paint[0]
	if n := len(s.Points); n < 4 || s.Points[0] != a || s.Points[n-1] != b {
		t.Errorf("stroke points %v", s.Points)
	}
	if s.Radius != 0.01 || s.Color[3] != 1 || s.Gloss != paintGlosses[0].g {
		t.Errorf("stroke %+v", s)
	}

	// Another colour, mirrored: two strokes, mirror images.
	e.cyclePaintColor()
	e.cyclePaintOpacity()
	e.mirror = true
	c, d := [2]float64{0.36, 0.56}, [2]float64{0.37, 0.53}
	drag(e, c, d)
	if len(e.paint) != 3 {
		t.Fatalf("%d strokes after a mirrored stroke", len(e.paint))
	}
	m, _ := e.surf.MirrorUV(c)
	if got := e.paint[2].Points[0]; dist2(got, m) > 1e-9 {
		t.Errorf("mirror stroke starts at %v, want %v", got, m)
	}
	if e.paint[1].Color[0] != paintColors[1].c[0] || e.paint[1].Color[3] != paintOpacities[1] {
		t.Errorf("stroke colour %v", e.paint[1].Color)
	}

	// A jump (across a seam, on the body) starts another stroke.
	e.mirror = false
	e.pointer(edPointer{uv: [2]float64{0.3, 0.3}, ok: true, left: true, leftPressed: true})
	e.pointer(edPointer{uv: [2]float64{0.3, 0.305}, ok: true, left: true})
	e.pointer(edPointer{uv: [2]float64{0.6, 0.3}, ok: true, left: true})
	e.pointer(edPointer{uv: [2]float64{0.6, 0.3}, ok: true, leftReleased: true})
	if len(e.paint) != 5 || len(e.undo) != 3 {
		t.Fatalf("%d strokes, %d undo steps after a jump", len(e.paint), len(e.undo))
	}

	// Right-click removes the stroke under the pointer.
	e.pointer(edPointer{uv: [2]float64{0.38, 0.605}, ok: true, right: true, rightPressed: true})
	if len(e.paint) != 4 || e.paint[0].Points[0] == a {
		t.Fatalf("%d strokes after removing one", len(e.paint))
	}
	e.undoEdit()
	if len(e.paint) != 5 || e.paint[0].Points[0] != a {
		t.Fatalf("undo: %d strokes", len(e.paint))
	}

	// Saved and opened again.
	if err := e.save(); err != nil {
		t.Fatal(err)
	}
	f, err := newEditor(e.surf, e.path)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.paint) != 5 || f.paint[1].Color != e.paint[1].Color || len(f.paint[0].Points) != len(e.paint[0].Points) {
		t.Errorf("reopened: %d strokes", len(f.paint))
	}
}

func TestPainter(t *testing.T) {
	base := figure.SolidSkin(128, figure.SkinMaterial.Tint)
	p := &clothing.Pattern{Paint: []clothing.PaintStroke{{Color: [4]float64{0, 0, 1, 1}, Gloss: 1, Radius: 0.05, Points: [][2]float64{{0.5, 0.5}}}}}
	pt := newPainter()
	pt.request(paintJob{base: base})
	if !pt.pending() {
		t.Fatal("not pending after a request")
	}
	var r *figure.Painted
	for start := time.Now(); r == nil && time.Since(start) < 10*time.Second; time.Sleep(time.Millisecond) {
		r = pt.take()
	}
	if r == nil {
		t.Fatal("no result")
	}
	if r.Any || r.Albedo != base || len(r.AlbedoMips) != 8 || len(r.SurfaceMips) != 8 {
		t.Fatalf("unpainted: painted %v, %d mips", r.Any, len(r.AlbedoMips))
	}
	if pt.pending() {
		t.Fatal("pending after take")
	}
	r = figure.Paint(base, []*clothing.Pattern{p})
	at := func(img *image.RGBA, x, y int) []uint8 { return img.Pix[y*img.Stride+4*x:][:4] }
	if c := at(r.Albedo, 64, 64); !r.Any || c[2] < 250 || c[0] > 5 {
		t.Errorf("painted centre %v", c)
	}
	if s := at(r.SurfaceMips[0], 64, 64); s[0] != 255 || s[1] != 255 {
		t.Errorf("surface %v", s)
	}
	if c, b := at(r.Albedo, 5, 5), at(base, 5, 5); c[0] != b[0] {
		t.Errorf("unpainted corner %v, base %v", c, b)
	}
}
