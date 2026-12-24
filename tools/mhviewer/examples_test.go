package main

import (
	"bytes"
	"flag"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ahmedtd/gogames/lib/clothing"
)

var update = flag.Bool("update", false, "rewrite the example garments in data/garments")

const garmentsDir = "../../data/garments"

// The front centre line of the torso in UV, at the chest.
var frontCentre = [2]float64{0.381, 0.62}

// islandEdges walks along v from the front centre to the main island's
// ends, then up to overshoot further while no other island begins, so a
// piece reaching them closes across the spine seam.
func islandEdges(s *clothing.Surface, v, overshoot float64) (lo, hi float64) {
	const step = 1e-4
	ti, _, _ := s.Locate(frontCentre)
	isl := s.Island[s.TriUVs[ti][0]]
	in := func(u float64) int32 {
		ti, _, ok := s.Locate([2]float64{u, v})
		if !ok {
			return -1
		}
		return s.Island[s.TriUVs[ti][0]]
	}
	walk := func(dir float64) float64 {
		u := frontCentre[0]
		for in(u+dir*step) == isl {
			u += dir * step
		}
		for o := step; o <= overshoot && in(u+dir*step) == -1; o += step {
			u += dir * step
		}
		return u
	}
	return walk(-1), walk(1)
}

// band is the outline of a band around the torso between heights v0 and
// v1, following the island's ends at the spine.
func band(s *clothing.Surface, v0, v1 float64) [][2]float64 {
	const rows = 12
	var left, right [][2]float64
	for r := 0; r <= rows; r++ {
		v := v0 + (v1-v0)*float64(r)/rows
		lo, hi := islandEdges(s, v, 0.004)
		left = append(left, [2]float64{lo, v})
		right = append(right, [2]float64{hi, v})
	}
	// Counter-clockwise: along the bottom, up the right, back along the
	// top, down the left.
	slices.Reverse(left)
	return append(right, left...)
}

// bodice authors the example bodice through the editor, as a user would:
// a leather corset, a nylon bust band stitched to its top edge, both hems
// stitched, lace along the band's top, rivets down the front with a brad
// at each corner of them, and the band relaxed over the cleavage.
func bodice(t *testing.T, s *clothing.Surface, path string) *editor {
	e, err := newEditor(s, path)
	if err != nil {
		t.Fatal(err)
	}
	e.name = "bodice"
	const waist, underBust, top = 0.545, 0.645, 0.705
	e.scale = 1e6 // place points exactly where asked
	e.mat = 1     // leather
	corset := drawPiece(t, e, band(s, waist, underBust)...)
	e.mat = 0 // nylon, sharing the corset's top corners
	drawPiece(t, e, band(s, underBust, top)...)
	if corset.overlap {
		t.Fatal("corset overlaps the bust band")
	}
	// Stitch the join and the hems.
	e.setTool(toolStitch)
	for _, v := range []float64{waist, underBust, top} {
		lo, hi := islandEdges(s, v, 0.004)
		click(e, [2]float64{(lo + hi) / 2, v}, false)
	}
	// Lace along the top hem.
	e.setTool(toolTrim)
	lo, hi := islandEdges(s, top, 0.004)
	click(e, [2]float64{(lo + hi) / 2, top}, false)
	// Rivets down the front of the corset, and brads (Ctrl+click) beside
	// them.
	e.setTool(toolDecor)
	for v := waist + 0.012; v < underBust-0.005; v += 0.02 {
		for _, du := range []float64{-0.012, 0.012} {
			click(e, [2]float64{frontCentre[0] + du, v}, false)
		}
	}
	for _, v := range []float64{waist + 0.012, underBust - 0.018} {
		for _, du := range []float64{-0.036, 0.036} {
			click(e, [2]float64{frontCentre[0] + du, v}, true)
		}
	}
	// Let the nylon lift across the cleavage (phase 5 uses this).
	e.setTool(toolRelax)
	e.brush = 0.04
	e.pointer(edPointer{uv: [2]float64{frontCentre[0], underBust}, ok: true, left: true, leftPressed: true})
	for v := underBust; v <= top; v += 0.004 {
		e.pointer(edPointer{uv: [2]float64{frontCentre[0], v}, ok: true, left: true})
	}
	e.pointer(edPointer{uv: [2]float64{frontCentre[0], top}, ok: true, leftReleased: true})
	return e
}

// TestExampleGarmentsAuthored checks the example garments authored with
// the editor against the checked-in files; -update rewrites them.
func TestExampleGarmentsAuthored(t *testing.T) {
	s := femaleSurface(t)
	path := filepath.Join(garmentsDir, "bodice"+clothing.GarmentExt)
	e := bodice(t, s, filepath.Join(t.TempDir(), "bodice.garment"))
	p := e.pattern()
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if n := len(p.Pieces); n != 2 {
		t.Fatalf("%d pieces", n)
	}
	for i, pc := range p.Pieces {
		if len(pc.Stitched) == 0 {
			t.Errorf("piece %d has no stitches", i)
		}
	}
	kinds := map[string]int{}
	for _, d := range p.Pieces[0].Decor {
		kinds[d.Kind]++
	}
	if kinds["rivet"] != 10 || kinds["brad"] != 4 {
		t.Errorf("decorations %v, want 10 rivets and 4 brads", kinds)
	}

	if !slices.Contains(p.Pieces[1].Relax, true) {
		t.Error("no relaxed triangles")
	}
	g, err := clothing.Conform(p, s)
	if err != nil {
		t.Fatal(err)
	}
	if g.Stats.Dropped > 0 {
		t.Errorf("%d hard-edge pieces dropped", g.Stats.Dropped)
	}
	// Dressed: both materials, the thread of each, the lace, and the
	// rivets and brads, all on the garment.
	d := g.Dress()
	parts := map[string]int{}
	for _, dp := range d.Parts {
		parts[dp.Kind]++
	}
	if want := map[string]int{clothing.Nylon: 1, clothing.Leather: 1, clothing.Thread: 2, clothing.Lace: 1, clothing.Metal: 2}; !maps.Equal(parts, want) || d.Skipped > 0 {
		t.Errorf("dressed parts %v (%d skipped), want %v", parts, d.Skipped, want)
	}
	var want bytes.Buffer
	if err := clothing.WriteGarment(&want, p); err != nil {
		t.Fatal(err)
	}
	if *update {
		if err := os.WriteFile(path, want.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update)", err)
	}
	if !bytes.Equal(got, want.Bytes()) {
		t.Errorf("%s differs from what the editor authors; run with -update", path)
	}
}

// bodyPaint authors the example body paint through the editor: a satin
// red band painted round the hips as a body-paint piece, and mirrored
// strokes over it, black chevrons up the belly and a gold stripe under
// the bust.
func bodyPaint(t *testing.T, s *clothing.Surface, path string) *editor {
	e, err := newEditor(s, path)
	if err != nil {
		t.Fatal(err)
	}
	e.name = "bodypaint"
	e.scale = 1e6
	e.mat = e.materialIndex(clothing.DefaultMaterial(clothing.BodyPaint))
	drawPiece(t, e, band(s, 0.47, 0.495)...)
	e.setTool(toolPaint)
	e.mirror = true
	stroke := func(pts ...[2]float64) {
		e.pointer(edPointer{uv: pts[0], ok: true, left: true, leftPressed: true})
		for i := 1; i < len(pts); i++ {
			for k := 1; k <= 8; k++ {
				e.pointer(edPointer{uv: lerp2v(pts[i-1], pts[i], float64(k)/8), ok: true, left: true})
			}
		}
		e.pointer(edPointer{uv: pts[len(pts)-1], ok: true, leftReleased: true})
	}
	u := frontCentre[0]
	e.paintCol, e.paintGloss = 1, 1 // black gloss
	e.brush = 0.004
	for _, v := range []float64{0.505, 0.52, 0.535} {
		stroke([2]float64{u - 0.004, v + 0.012}, [2]float64{u - 0.03, v}, [2]float64{u - 0.05, v + 0.008})
	}
	e.paintCol, e.paintGloss, e.paintOpac = 3, 2, 0 // gold, matte
	e.brush = 0.003
	stroke([2]float64{u - 0.004, 0.65}, [2]float64{u - 0.04, 0.645}, [2]float64{u - 0.07, 0.635})
	return e
}

// TestExampleBodyPaint checks the example body paint against its file;
// -update rewrites it.
func TestExampleBodyPaint(t *testing.T) {
	s := femaleSurface(t)
	path := filepath.Join(garmentsDir, "bodypaint"+clothing.GarmentExt)
	e := bodyPaint(t, s, filepath.Join(t.TempDir(), "bodypaint.garment"))
	p := e.pattern()
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(p.Pieces) != 1 || len(p.Paint) != 8 {
		t.Fatalf("%d pieces, %d strokes", len(p.Pieces), len(p.Paint))
	}
	g, err := clothing.Conform(p, s)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Tris) != 0 || slices.Contains(g.Covered, true) {
		t.Errorf("body paint made %d triangles of geometry", len(g.Tris))
	}
	l := clothing.NewPaintLayer(512)
	l.Add(p)
	if _, cover, _ := l.At([2]float64{frontCentre[0], 0.48}); cover != 1 {
		t.Errorf("band coverage %v", cover)
	}
	var want bytes.Buffer
	if err := clothing.WriteGarment(&want, p); err != nil {
		t.Fatal(err)
	}
	if *update {
		if err := os.WriteFile(path, want.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update)", err)
	}
	if !bytes.Equal(got, want.Bytes()) {
		t.Errorf("%s differs from what the editor authors; run with -update", path)
	}
}
