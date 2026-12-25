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
	// Rivets down the front of the corset, and brads beside
	// them.
	e.setTool(toolDecor)
	for v := waist + 0.012; v < underBust-0.005; v += 0.02 {
		for _, du := range []float64{-0.012, 0.012} {
			click(e, [2]float64{frontCentre[0] + du, v}, false)
		}
	}
	e.decorKind = clothing.Brad
	for _, v := range []float64{waist + 0.012, underBust - 0.018} {
		for _, du := range []float64{-0.036, 0.036} {
			click(e, [2]float64{frontCentre[0] + du, v}, false)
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

// The laced bodice's waist and top, in UV v, and half its front
// opening's width in u.
const lbWaist, lbTop, lbGap = 0.55, 0.655, 0.012

// lacedBodice authors the example laced bodice through the editor: a
// canvas bodice in mirrored halves, open down the front, its hems and the
// opening's edges stitched, eyelets down both edges of the opening and a
// cord laced across it in a zigzag.
func lacedBodice(t *testing.T, s *clothing.Surface, path string) *editor {
	e, err := newEditor(s, path)
	if err != nil {
		t.Fatal(err)
	}
	e.name = "laced bodice"
	e.scale = 1e6
	e.mat = e.materialIndex(clothing.DefaultMaterial(clothing.Canvas))
	const waist, top, gap, in = lbWaist, lbTop, lbGap, 0.006
	fc := frontCentre[0]
	// The right half: from the opening to the spine, the left its mirror
	// image.
	const rows = 10
	var right, edge [][2]float64
	for r := 0; r <= rows; r++ {
		// On the island's border (the spine seam), which has a mirror
		// image; the halves meet across it.
		v := waist + (top-waist)*float64(r)/rows
		_, hi := islandEdges(s, v, 0)
		right = append(right, [2]float64{hi, v})
	}
	edge = [][2]float64{{fc + gap, top}, {fc + gap, waist}}
	e.mirror = true
	drawPiece(t, e, append(right, edge...)...)
	if n := len(e.pieces); n != 2 {
		t.Fatalf("%d pieces, want a half and its mirror image", n)
	}
	// Stitch the hems and the opening's edge.
	e.setTool(toolStitch)
	for _, v := range []float64{waist, top} {
		_, hi := islandEdges(s, v, 0)
		click(e, [2]float64{(fc + gap + hi) / 2, v}, false)
	}
	click(e, [2]float64{fc + gap, (waist + top) / 2}, false)
	// Eyelets down the opening, mirrored.
	e.setTool(toolDecor)
	e.decorKind = clothing.Eyelet
	var eyes [][2]float64
	for k := range 5 {
		v := waist + 0.012 + 0.02*float64(k)
		uv := [2]float64{fc + gap + in, v}
		click(e, uv, false)
		eyes = append(eyes, uv)
	}
	// The cord: left, right, left, ... from the bottom.
	e.setTool(toolLace)
	for _, uv := range eyes {
		m, ok := s.MirrorUV(uv)
		if !ok {
			t.Fatalf("no mirror image of %v", uv)
		}
		click(e, m, false)
		click(e, uv, false)
	}
	e.enter()
	return e
}

// TestExampleLacedBodice checks the example laced bodice against its
// file; -update rewrites it.
func TestExampleLacedBodice(t *testing.T) {
	s := femaleSurface(t)
	path := filepath.Join(garmentsDir, "lacedbodice"+clothing.GarmentExt)
	e := lacedBodice(t, s, filepath.Join(t.TempDir(), "lacedbodice.garment"))
	p := e.pattern()
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(p.Laces) != 1 || len(p.Laces[0].Eyelets) != 10 {
		t.Fatalf("laces %+v (%s)", p.Laces, e.msg)
	}
	g, err := clothing.Conform(p, s)
	if err != nil {
		t.Fatal(err)
	}
	if g.Stats.Dropped > 0 {
		t.Errorf("%d hard-edge pieces dropped", g.Stats.Dropped)
	}
	d := g.Dress()
	parts := map[string]int{}
	for _, dp := range d.Parts {
		parts[dp.Kind]++
	}
	if want := map[string]int{clothing.Canvas: 1, clothing.Thread: 1, clothing.Metal: 1, clothing.Hole: 1, clothing.Cord: 1}; !maps.Equal(parts, want) || d.Skipped > 0 {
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

// dirndlTop authors the example dirndl top through the editor: the laced
// bodice, and a cotton blouse above it and in its front opening, under
// the lacing, gathered along its neckline and trimmed there with lace.
func dirndlTop(t *testing.T, s *clothing.Surface, path string) *editor {
	e := lacedBodice(t, s, path)
	e.name = "dirndl top"
	const neck, rows = 0.725, 6
	fc := frontCentre[0]
	// Round from the opening's foot: up its right edge, along the
	// bodice's top, up the island's border (the spine seam), along the
	// neckline, and back down the other side.
	pts := [][2]float64{{fc + lbGap, lbWaist}, {fc + lbGap, lbTop}}
	for r := 0; r <= rows; r++ {
		v := lbTop + (neck-lbTop)*float64(r)/rows
		_, hi := islandEdges(s, v, 0)
		pts = append(pts, [2]float64{hi, v})
	}
	for r := rows; r >= 0; r-- {
		v := lbTop + (neck-lbTop)*float64(r)/rows
		lo, _ := islandEdges(s, v, 0)
		pts = append(pts, [2]float64{lo, v})
	}
	pts = append(pts, [2]float64{fc - lbGap, lbTop}, [2]float64{fc - lbGap, lbWaist})
	e.mirror = false
	e.mat = e.materialIndex(clothing.DefaultMaterial(clothing.Cotton))
	drawPiece(t, e, pts...)
	// The neckline: gathered, and trimmed with lace.
	e.setTool(toolGather)
	click(e, [2]float64{fc, neck}, false)
	e.setTool(toolTrim)
	click(e, [2]float64{fc, neck}, false)
	return e
}

// TestExampleDirndlTop checks the example dirndl top against its file;
// -update rewrites it.
func TestExampleDirndlTop(t *testing.T) {
	s := femaleSurface(t)
	path := filepath.Join(garmentsDir, "dirndltop"+clothing.GarmentExt)
	e := dirndlTop(t, s, filepath.Join(t.TempDir(), "dirndltop.garment"))
	p := e.pattern()
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(p.Pieces) != 3 || len(p.Gathers) != 1 || len(p.Trims) != 1 {
		t.Fatalf("%d pieces, gathers %v, trims %v (%s)", len(p.Pieces), p.Gathers, p.Trims, e.msg)
	}
	g, err := clothing.Conform(p, s)
	if err != nil {
		t.Fatal(err)
	}
	if g.Stats.Dropped > 0 {
		t.Errorf("%d hard-edge pieces dropped", g.Stats.Dropped)
	}
	d := g.Dress()
	parts := map[string]int{}
	for _, dp := range d.Parts {
		parts[dp.Kind]++
	}
	if want := map[string]int{clothing.Canvas: 1, clothing.Cotton: 1, clothing.Thread: 2, clothing.Lace: 1, clothing.Metal: 1, clothing.Hole: 1, clothing.Cord: 1}; !maps.Equal(parts, want) || d.Skipped > 0 {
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

// skirt authors the example skirt through the editor: a canvas
// waistband round the hips, a knee-length blue cotton skirt hung from its
// lower edge, and a frill along that edge, over the seam.
func skirt(t *testing.T, s *clothing.Surface, path string) *editor {
	e, err := newEditor(s, path)
	if err != nil {
		t.Fatal(err)
	}
	e.name = "skirt"
	const lo, hi = 0.515, 0.55
	e.scale = 1e6
	e.mat = e.materialIndex(clothing.DefaultMaterial(clothing.Canvas))
	drawPiece(t, e, band(s, lo, hi)...)
	l, h := islandEdges(s, lo, 0.004)
	bottom := [2]float64{(l + h) / 2, lo}
	e.setTool(toolStitch)
	click(e, bottom, false)
	e.mat = e.materialIndex(clothing.Material{Kind: clothing.Cotton, Color: [3]float64{0.05, 0.12, 0.3}})
	e.setTool(toolDrape)
	click(e, bottom, false)
	e.trim = clothing.DefaultTrim(clothing.Frill)
	e.setTool(toolTrim)
	click(e, bottom, false)
	// The drape's panel: a band round the hem in cream, topstitched, a
	// slit up the left side, and lace on the hem and up the slit's sides.
	e.setTool(toolDrape)
	e.togglePanel()
	if e.panel == nil {
		t.Fatalf("no panel: %s", e.msg)
	}
	w, l := e.panel.size[0], e.panel.size[1]
	before := e.snapshot()
	if err := e.addLine(e.pieces[0], [][2]float64{{0, -0.88 * l}, {w, -0.88 * l}}, true); err != nil {
		t.Fatal(err)
	}
	e.pushUndo(before)
	e.commit()
	e.setTool(toolMaterial)
	click(e, [2]float64{w / 2, -0.95 * l}, false)
	e.setRegionMaterial(e.materialIndex(clothing.Material{Kind: clothing.Cotton, Color: [3]float64{0.75, 0.7, 0.55}}))
	e.setTool(toolSlit)
	click(e, [2]float64{0.75 * w, -l}, false)
	click(e, [2]float64{0.75 * w, -0.55 * l}, false)
	e.setTool(toolStitch)
	click(e, [2]float64{0.25 * w, -0.88 * l}, false)
	e.trim = clothing.DefaultTrim(clothing.Lace)
	e.setTool(toolTrim)
	click(e, [2]float64{0.25 * w, -l}, false)
	click(e, [2]float64{0.75 * w, -0.7 * l}, false)
	e.togglePanel()
	return e
}

// TestExampleSkirt checks the example skirt against its file; -update
// rewrites it.
func TestExampleSkirt(t *testing.T) {
	s := femaleSurface(t)
	path := filepath.Join(garmentsDir, "skirt"+clothing.GarmentExt)
	e := skirt(t, s, filepath.Join(t.TempDir(), "skirt.garment"))
	p := e.pattern()
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(p.Pieces) != 1 || len(p.Drapes) != 1 || len(p.Trims) != 2 {
		t.Fatalf("%d pieces, drapes %v, trims %v (%s)", len(p.Pieces), p.Drapes, p.Trims, e.msg)
	}
	g, err := clothing.Conform(p, s)
	if err != nil {
		t.Fatal(err)
	}
	d := g.Dress()
	if len(d.Drapes) != 1 || !d.Drapes[0].Closed || d.Skipped > 0 {
		t.Fatalf("%d drapes (%d skipped), want one round the hips", len(d.Drapes), d.Skipped)
	}
	if r := d.Drapes[0]; len(r.Slits) != 1 || len(slices.Compact(slices.Sorted(slices.Values(r.Fine.Mats)))) != 2 {
		t.Errorf("%d slits, face materials %v; want a slit and a hem band", len(r.Slits), slices.Compact(slices.Sorted(slices.Values(r.Fine.Mats))))
	}
	drapeParts := map[string]int{}
	for _, dp := range d.Drapes[0].Parts {
		drapeParts[dp.Kind]++
	}
	// The band's thread on each side, in each side's cloth's shade.
	if want := map[string]int{clothing.Thread: 2, clothing.Lace: 1}; !maps.Equal(drapeParts, want) {
		t.Errorf("drape parts %v, want %v", drapeParts, want)
	}
	parts := map[string]int{}
	for _, dp := range d.Parts {
		parts[dp.Kind]++
	}
	if want := map[string]int{clothing.Canvas: 1, clothing.Thread: 1, clothing.Frill: 1}; !maps.Equal(parts, want) {
		t.Errorf("dressed parts %v, want %v", parts, want)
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

// pleatedSkirt authors the example pleated skirt: a canvas waistband,
// topstitched, and a knee-length skirt of knife pleats in dark green
// canvas, a little flared, hung from it.
func pleatedSkirt(t *testing.T, s *clothing.Surface, path string) *editor {
	e, err := newEditor(s, path)
	if err != nil {
		t.Fatal(err)
	}
	e.name = "pleated skirt"
	const lo, hi = 0.515, 0.55
	e.scale = 1e6
	e.mat = e.materialIndex(clothing.Material{Kind: clothing.Canvas, Color: [3]float64{0.04, 0.05, 0.1}})
	drawPiece(t, e, band(s, lo, hi)...)
	l, h := islandEdges(s, lo, 0.004)
	bottom := [2]float64{(l + h) / 2, lo}
	e.setTool(toolStitch)
	click(e, bottom, false)
	e.mat = e.materialIndex(clothing.Material{Kind: clothing.Canvas, Color: [3]float64{0.05, 0.16, 0.08}})
	e.setTool(toolDrape)
	click(e, bottom, false)
	q, _, _, k := e.selectedDrape()
	if q == nil {
		t.Fatalf("no drape: %s", e.msg)
	}
	d := e.drapes[k]
	d.Length, d.Flare, d.Pleats = 0.48, 1.3, clothing.DefaultPleats
	e.setDrape(d)
	return e
}

// TestExamplePleatedSkirt checks the example pleated skirt against its
// file; -update rewrites it.
func TestExamplePleatedSkirt(t *testing.T) {
	s := femaleSurface(t)
	path := filepath.Join(garmentsDir, "pleatedskirt"+clothing.GarmentExt)
	e := pleatedSkirt(t, s, filepath.Join(t.TempDir(), "pleatedskirt.garment"))
	p := e.pattern()
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(p.Drapes) != 1 || p.Drapes[0].Pleats != clothing.DefaultPleats {
		t.Fatalf("drapes %+v (%s)", p.Drapes, e.msg)
	}
	g, err := clothing.Conform(p, s)
	if err != nil {
		t.Fatal(err)
	}
	d := g.Dress()
	if len(d.Drapes) != 1 || !d.Drapes[0].Closed || d.Skipped > 0 {
		t.Fatalf("%d drapes (%d skipped), want one round the hips", len(d.Drapes), d.Skipped)
	}
	r := d.Drapes[0]
	t.Logf("%d pleats, %d fine vertices", r.PleatCount(), len(r.Fine.Grid))
	if n := r.PleatCount(); n < 15 || r.Fine.Lift == nil {
		t.Errorf("%d pleats", n)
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
