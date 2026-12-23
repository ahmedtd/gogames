package main

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ahmedtd/gogames/lib/clothing"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

var (
	edSurfOnce sync.Once
	edSurf     *clothing.Surface
	edBones    *clothing.Bones
	edSurfSkip string
	edSurfErr  error
)

// femaleSurface loads the default skin's surface once, skipping when the
// MakeHuman assets are missing.
func femaleSurface(t *testing.T) *clothing.Surface {
	t.Helper()
	edSurfOnce.Do(func() {
		dir, err := mh.FindDataDir()
		if err != nil {
			edSurfSkip = err.Error()
			return
		}
		if b, err := os.ReadFile(dir + "/3dobjs/base.obj"); err != nil || len(b) < 1000 {
			edSurfSkip = "MakeHuman base mesh missing or not fetched from Git LFS"
			return
		}
		m, err := mh.Load(dir)
		if err != nil {
			edSurfErr = err
			return
		}
		p, err := mh.LoadProxy(mh.ProxyMeshPath(dir, clothing.DefaultSkin))
		if err != nil {
			edSurfErr = err
			return
		}
		edSurf, edSurfErr = clothing.ProxySurface(m, p)
		edBones = clothing.BodyBones(m.Skeleton, m.Skeleton.JointPositions(m.Base.Verts))
	})
	if edSurfSkip != "" {
		t.Skip(edSurfSkip)
	}
	if edSurfErr != nil {
		t.Fatal(edSurfErr)
	}
	return edSurf
}

func testEditor(t *testing.T) *editor {
	t.Helper()
	e, err := newEditor(femaleSurface(t), filepath.Join(t.TempDir(), "test.garment"))
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// click presses and releases the left button at uv.
func click(e *editor, uv [2]float64, ctrl bool) {
	e.pointer(edPointer{uv: uv, ok: true, left: true, leftPressed: true, ctrl: ctrl})
	e.pointer(edPointer{uv: uv, ok: true, leftReleased: true, ctrl: ctrl})
}

// drag moves the left button from a to b in steps.
func drag(e *editor, a, b [2]float64) {
	e.pointer(edPointer{uv: a, ok: true, left: true, leftPressed: true})
	for i := 1; i <= 5; i++ {
		e.pointer(edPointer{uv: lerp2v(a, b, float64(i)/5), ok: true, left: true})
	}
	e.pointer(edPointer{uv: b, ok: true, leftReleased: true})
}

// drawPiece draws a polygon with the piece tool, closing it by clicking
// the first point.
func drawPiece(t *testing.T, e *editor, pts ...[2]float64) *edPiece {
	t.Helper()
	e.setTool(toolPiece)
	n := len(e.pieces)
	for _, p := range pts {
		click(e, p, false)
	}
	click(e, pts[0], false)
	if len(e.pieces) <= n {
		t.Fatalf("drawing %v: no piece (%s)", pts, e.msg)
	}
	return e.pieces[n]
}

func uvRect(u0, v0, u1, v1 float64) [][2]float64 {
	return [][2]float64{{u0, v0}, {u1, v0}, {u1, v1}, {u0, v1}}
}

func TestEditorDrawAndUndo(t *testing.T) {
	e := testEditor(t)
	p := drawPiece(t, e, uvRect(0.36, 0.62, 0.40, 0.66)...)
	if len(p.pc.Tris) < 20 || e.sel != p.id || !e.changed {
		t.Fatalf("piece: %d tris, selected %d, changed %v", len(p.pc.Tris), e.sel, e.changed)
	}
	if clothing.PolygonArea(p.out.Poly) <= 0 {
		t.Error("outline is not counter-clockwise")
	}

	// A click near a corner snaps to it exactly.
	e.setTool(toolPiece)
	near := [2]float64{0.40 + 2/e.scale, 0.62 - 1/e.scale}
	click(e, near, false)
	if e.draft[0] != ([2]float64{0.40, 0.62}) {
		t.Errorf("snapped to %v", e.draft[0])
	}
	e.escape()

	// Drag a corner, undo, redo.
	e.setTool(toolEdit)
	to := [2]float64{0.405, 0.615}
	drag(e, [2]float64{0.40, 0.62}, to)
	if !slices.Contains(e.pieces[0].out.Poly, to) {
		t.Fatalf("after drag: %v", e.pieces[0].out.Poly)
	}
	e.undoEdit()
	if !slices.Contains(e.pieces[0].out.Poly, [2]float64{0.40, 0.62}) {
		t.Fatalf("after undo: %v", e.pieces[0].out.Poly)
	}
	e.redoEdit()
	if !slices.Contains(e.pieces[0].out.Poly, to) {
		t.Fatalf("after redo: %v", e.pieces[0].out.Poly)
	}

	// A drag that crosses the outline over itself is undone.
	drag(e, to, [2]float64{0.38, 0.70})
	if !slices.Contains(e.pieces[0].out.Poly, to) {
		t.Errorf("invalid drag kept: %v (%s)", e.pieces[0].out.Poly, e.msg)
	}

	// Ctrl+click twice on an edge adds a point; Delete over it removes it.
	click(e, [2]float64{0.36, 0.64}, true)
	click(e, [2]float64{0.36, 0.64}, false)
	if n := len(e.pieces[0].out.Poly); n != 5 {
		t.Fatalf("after split: %d points", n)
	}
	e.pointer(edPointer{uv: [2]float64{0.36, 0.64}, ok: true})
	e.backspace()
	if n := len(e.pieces[0].out.Poly); n != 4 {
		t.Fatalf("after delete: %d points", n)
	}
}

func TestEditorSharedEdges(t *testing.T) {
	e := testEditor(t)
	a := drawPiece(t, e, uvRect(0.36, 0.62, 0.40, 0.66)...)
	// The second piece snaps onto the first's corners.
	b := drawPiece(t, e, [2]float64{0.36, 0.66}, [2]float64{0.40, 0.66}, [2]float64{0.40, 0.69}, [2]float64{0.36, 0.69})
	if a.overlap || b.overlap {
		t.Fatal("touching pieces flagged as overlapping")
	}
	// Moving the shared corner moves both pieces.
	e.setTool(toolEdit)
	to := [2]float64{0.402, 0.664}
	drag(e, [2]float64{0.40, 0.66}, to)
	if !slices.Contains(a.out.Poly, to) || !slices.Contains(e.piece(b.id).out.Poly, to) {
		t.Fatalf("shared corner: %v / %v", e.piece(a.id).out.Poly, e.piece(b.id).out.Poly)
	}
	// Stitching the shared edge stitches it on both.
	e.setTool(toolStitch)
	click(e, lerp2v([2]float64{0.36, 0.66}, to, 0.5), false)
	for _, p := range e.pieces {
		if !slices.Contains(p.out.Stitched, true) || len(p.pc.Stitched) == 0 {
			t.Errorf("piece %d not stitched: %v", p.id, p.out.Stitched)
		}
	}
	// Splitting the shared edge (Ctrl+click starts new edges there; a
	// second click on the same place just adds the point) splits both.
	e.setTool(toolEdit)
	click(e, lerp2v([2]float64{0.36, 0.66}, to, 0.25), true)
	click(e, lerp2v([2]float64{0.36, 0.66}, to, 0.25), false)
	for _, p := range e.pieces {
		if len(p.out.Poly) != 5 {
			t.Errorf("piece %d: %d points after split", p.id, len(p.out.Poly))
		}
	}
	// An overlapping piece is flagged.
	c := drawPiece(t, e, uvRect(0.37, 0.63, 0.39, 0.65)...)
	if !c.overlap {
		t.Error("overlap not flagged")
	}
	e.undoEdit()

	// The garment conforms.
	g, err := clothing.Conform(e.pattern(), e.surf)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Tris) == 0 {
		t.Fatal("no triangles")
	}
}

// stitchState is edge k of piece id: stitched, and bare (no thread on
// its side).
func stitchState(e *editor, id int, at [2]float64) (stitched, bare bool) {
	p := e.piece(id)
	for k := range p.out.Poly {
		a, b := p.out.Poly[k], p.out.Poly[(k+1)%len(p.out.Poly)]
		if segDist2(a, b, at) < 1e-9 {
			return p.out.Stitched[k], p.out.BareAt(k)
		}
	}
	panic("no edge there")
}

// TestStitchSides: clicks on a seam between two pieces cycle the thread
// through both sides, the side clicked, the other side, and off.
func TestStitchSides(t *testing.T) {
	e := testEditor(t)
	a := drawPiece(t, e, uvRect(0.36, 0.62, 0.40, 0.66)...)
	b := drawPiece(t, e, [2]float64{0.36, 0.66}, [2]float64{0.40, 0.66}, [2]float64{0.40, 0.69}, [2]float64{0.36, 0.69})
	mid := [2]float64{0.38, 0.66}
	inA := [2]float64{0.38, 0.6595} // just inside a, below the seam
	e.setTool(toolStitch)
	type state struct{ stitched, bareA, bareB bool }
	want := []state{
		{true, false, false}, // both sides
		{true, false, true},  // a's side only
		{true, true, false},  // b's side only
		{false, false, false},
	}
	for i, w := range want {
		click(e, inA, false)
		sa, ba := stitchState(e, a.id, mid)
		sb, bb := stitchState(e, b.id, mid)
		if got := (state{sa && sb, ba, bb}); got != w || sa != sb {
			t.Fatalf("click %d: %+v (stitched %v/%v), want %+v; %s", i+1, got, sa, sb, w, e.msg)
		}
		if i == 1 {
			// Saved and conformed: the thread is on a's side only.
			pat := e.pattern()
			var bare []int
			for pi, pc := range pat.Pieces {
				if len(pc.Bare) > 0 {
					bare = append(bare, pi)
				}
			}
			if len(bare) != 1 || pat.Pieces[bare[0]].Name != e.pattern().Pieces[slices.IndexFunc(e.pieces, func(p *edPiece) bool { return p.id == b.id })].Name {
				t.Errorf("bare edges on pieces %v, want b's only", bare)
			}
			g, err := clothing.Conform(pat, e.surf)
			if err != nil {
				t.Fatal(err)
			}
			one := 0
			for _, st := range g.Stitches {
				if st.Thread[0] != st.Thread[1] {
					one++
				}
			}
			if one == 0 {
				t.Error("no one-sided stitches in the conformed garment")
			}
		}
	}
	// A border edge just toggles.
	click(e, [2]float64{0.38, 0.6205}, false)
	if s, _ := stitchState(e, a.id, [2]float64{0.38, 0.62}); !s {
		t.Fatal("hem not stitched")
	}
	click(e, [2]float64{0.38, 0.6205}, false)
	if s, _ := stitchState(e, a.id, [2]float64{0.38, 0.62}); s {
		t.Fatal("hem still stitched")
	}
}

// TestSewSeam: a drag across a piece in the stitch tool splits it along a
// stitched seam, adding points where the ends are on edges.
func TestSewSeam(t *testing.T) {
	e := testEditor(t)
	e.scale = 1e6 // snap only where asked
	p := drawPiece(t, e, uvRect(0.36, 0.62, 0.40, 0.66)...)
	e.setTool(toolDecor)
	click(e, [2]float64{0.37, 0.64}, false)
	click(e, [2]float64{0.39, 0.64}, false)
	e.setTool(toolRelax)
	e.toggleSingle()
	at := [2]float64{0.365, 0.63}
	click(e, at, false)
	area := clothing.PolygonArea(p.out.Poly)

	e.setTool(toolStitch)
	// Neighbouring corners: that edge exists already.
	drag(e, [2]float64{0.36, 0.62}, [2]float64{0.40, 0.62})
	if len(e.pieces) != 1 {
		t.Fatalf("sewing along an edge split the piece: %s", e.msg)
	}
	// Across the middle, edge to edge.
	drag(e, [2]float64{0.38, 0.62}, [2]float64{0.38, 0.66})
	if len(e.pieces) != 2 {
		t.Fatalf("%d pieces after sewing, want 2: %s", len(e.pieces), e.msg)
	}
	var sum float64
	for _, q := range e.pieces {
		sum += clothing.PolygonArea(q.out.Poly)
		if s, bare := stitchState(e, q.id, [2]float64{0.38, 0.64}); !s || bare {
			t.Errorf("piece %d: seam stitched %v bare %v", q.id, s, bare)
		}
		if len(q.pc.Decor) != 1 {
			t.Errorf("piece %d has %d rivets, want 1", q.id, len(q.pc.Decor))
		}
	}
	if math.Abs(sum-area) > 1e-12 {
		t.Errorf("halves' area %g, want %g", sum, area)
	}
	relaxed := false
	for _, q := range e.pieces {
		if ti := triAt(q.pc, at); ti >= 0 && insidePoly(q.out.Poly, at) {
			relaxed = q.pc.Relax[ti]
		}
	}
	if !relaxed {
		t.Error("relax lost by the split")
	}
	g, err := clothing.Conform(e.pattern(), e.surf)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.StitchedEdges()) == 0 {
		t.Error("the seam is not stitched in the garment")
	}
	e.undoEdit()
	if len(e.pieces) != 1 {
		t.Errorf("undo left %d pieces", len(e.pieces))
	}

	// Outside any piece.
	drag(e, [2]float64{0.30, 0.62}, [2]float64{0.30, 0.66})
	if len(e.pieces) != 1 || !strings.Contains(e.msg, "across a piece") {
		t.Errorf("sewing outside: %d pieces, %q", len(e.pieces), e.msg)
	}
}

// TestSewMirrored: in a mirrored pair, sewing one splits its twin too.
func TestSewMirrored(t *testing.T) {
	e := testEditor(t)
	e.scale = 1e6
	p := drawPiece(t, e, uvRect(0.40, 0.62, 0.43, 0.65)...)
	e.mirrorSelected()
	e.setTool(toolStitch)
	drag(e, [2]float64{0.415, 0.62}, [2]float64{0.415, 0.65})
	if len(e.pieces) != 4 {
		t.Fatalf("%d pieces, want 4: %s", len(e.pieces), e.msg)
	}
	for _, q := range e.pieces {
		tw := e.piece(q.twin)
		if tw == nil || tw.twin != q.id {
			t.Fatalf("piece %d has no twin", q.id)
		}
		c, _ := e.surf.MirrorUV(polyCentroid(q.out.Poly))
		if !insidePoly(tw.out.Poly, c) {
			t.Errorf("piece %d's twin %d is not its mirror", q.id, tw.id)
		}
	}
	_ = p
}

func TestEditorMirror(t *testing.T) {
	e := testEditor(t)
	p := drawPiece(t, e, uvRect(0.40, 0.62, 0.43, 0.65)...)
	e.mirrorSelected()
	tw := e.piece(p.twin)
	if tw == nil {
		t.Fatalf("no twin: %s", e.msg)
	}
	check := func() {
		t.Helper()
		for _, q := range p.out.Poly {
			m, _ := e.surf.MirrorUV(q)
			if !slices.ContainsFunc(tw.out.Poly, func(r [2]float64) bool { return dist2(r, m) < 1e-9 }) {
				t.Fatalf("mirror of %v (%v) not in twin %v", q, m, tw.out.Poly)
			}
		}
	}
	check()
	e.setTool(toolEdit)
	drag(e, [2]float64{0.43, 0.65}, [2]float64{0.435, 0.66})
	tw = e.piece(p.twin)
	p = e.piece(p.id)
	check()

	// A piece across the centre line is its own mirror.
	c := drawPiece(t, e, uvRect(0.37, 0.55, 0.39, 0.58)...)
	e.sel = c.id
	e.mirrorSelected()
	if c.twin != 0 {
		t.Error("centre piece mirrored")
	}

	// Mirror mode draws twins.
	e.toggleMirror()
	d := drawPiece(t, e, uvRect(0.41, 0.50, 0.43, 0.52)...)
	if e.piece(d.twin) == nil {
		t.Error("mirror mode drew no twin")
	}
}

func TestEditorSeamPartner(t *testing.T) {
	e := testEditor(t)
	for i, s := range e.borders {
		if s.partner < 0 {
			continue
		}
		mid := lerp2v(s.a, s.b, 0.3)
		got, ok := e.partnerOf(mid)
		o := e.borders[s.partner]
		if !ok {
			t.Fatalf("border %d: no partner", i)
		}
		// mid may also lie on a neighbour sharing an end; it must lie on
		// some partner edge.
		if segDist2(o.a, o.b, got) > 1e-9 && !slices.ContainsFunc(e.borders, func(b borderSeg) bool { return segDist2(b.a, b.b, got) < 1e-9 }) {
			t.Fatalf("border %d: partner %v is not on a border", i, got)
		}
		if i > 50 {
			break
		}
	}
	// A piece corner on a border snaps its partner on the other island.
	s := e.borders[0]
	for _, b := range e.borders {
		if b.partner >= 0 && dist2(b.a, b.b) > 0.01 {
			s = b
			break
		}
	}
	at := lerp2v(s.a, s.b, 0.5)
	e.scale = 20000 // so the border's ends are out of snapping reach
	e.setTool(toolPiece)
	click(e, at, false)
	o := e.borders[s.partner]
	want := lerp2v(o.a, o.b, 0.5)
	e.pointer(edPointer{uv: [2]float64{want[0] + 1/e.scale, want[1]}, ok: true})
	if e.hoverKind != "seam partner" || dist2(e.hover, want) > 1e-9 {
		t.Errorf("hover %v (%s), want the partner %v", e.hover, e.hoverKind, want)
	}
}

func TestEditorBrushesAndSave(t *testing.T) {
	e := testEditor(t)
	p := drawPiece(t, e, uvRect(0.36, 0.62, 0.40, 0.66)...)
	e.setTool(toolRelax)
	e.pointer(edPointer{uv: [2]float64{0.38, 0.64}, ok: true, left: true, leftPressed: true})
	e.pointer(edPointer{uv: [2]float64{0.38, 0.64}, ok: true, leftReleased: true})
	n := 0
	for _, r := range p.pc.Relax {
		if r {
			n++
		}
	}
	if n == 0 {
		t.Fatal("relax brush set nothing")
	}
	e.mat = 1
	e.setTool(toolMaterial)
	e.pointer(edPointer{uv: [2]float64{0.37, 0.63}, ok: true, left: true, leftPressed: true})
	e.pointer(edPointer{uv: [2]float64{0.37, 0.63}, ok: true, leftReleased: true})
	if !slices.Contains(e.piece(p.id).pc.TriMat, 1) {
		t.Fatal("material brush set nothing")
	}
	// Relax survives a remesh that moves a far corner.
	e.setTool(toolEdit)
	drag(e, [2]float64{0.36, 0.62}, [2]float64{0.355, 0.615})
	if !slices.Contains(e.piece(p.id).pc.Relax, true) {
		t.Fatal("relax lost by the remesh")
	}
	e.setTool(toolDecor)
	click(e, [2]float64{0.39, 0.65}, false)

	if err := e.save(); err != nil {
		t.Fatal(err)
	}
	f, err := newEditor(e.surf, e.path)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.pieces) != 1 {
		t.Fatalf("reopened: %d pieces", len(f.pieces))
	}
	a, b := e.pieces[0], f.pieces[0]
	if len(a.out.Poly) != len(b.out.Poly) || len(a.pc.Tris) != len(b.pc.Tris) || len(b.pc.Decor) != 1 {
		t.Fatalf("reopened: %d points %d tris %d decor, want %d %d 1",
			len(b.out.Poly), len(b.pc.Tris), len(b.pc.Decor), len(a.out.Poly), len(a.pc.Tris))
	}
	for _, q := range a.out.Poly {
		if !slices.Contains(b.out.Poly, q) {
			t.Fatalf("reopened outline %v lacks %v", b.out.Poly, q)
		}
	}
	if math.Abs(b.out.Edge-a.out.Edge) > 0.5*a.out.Edge {
		t.Errorf("reopened edge %g, want about %g", b.out.Edge, a.out.Edge)
	}
}

func TestUVViewDraws(t *testing.T) {
	e := testEditor(t)
	drawPiece(t, e, uvRect(0.36, 0.62, 0.40, 0.66)...)
	var v uvView
	v.resize(400, 300)
	v.zoom(4, 200, 150)
	v.draw(e)
	// Round trip.
	uv := [2]float64{0.3, 0.7}
	x, y := v.toPx(uv)
	if got := v.toUV(x, y); dist2(got, uv) > 1e-12 {
		t.Errorf("toUV(toPx(%v)) = %v", uv, got)
	}
}

func TestSingleTriangleBrush(t *testing.T) {
	e := testEditor(t)
	p := drawPiece(t, e, uvRect(0.36, 0.62, 0.40, 0.66)...)
	e.setTool(toolRelax)
	e.toggleSingle()
	at := triCentroid(p.pc, 7)
	e.pointer(edPointer{uv: at, ok: true, left: true, leftPressed: true})
	e.pointer(edPointer{uv: at, ok: true, leftReleased: true})
	n := 0
	for ti, r := range e.piece(p.id).pc.Relax {
		if r {
			n++
			if ti != 7 {
				t.Errorf("triangle %d relaxed", ti)
			}
		}
	}
	if n != 1 {
		t.Fatalf("%d triangles relaxed, want 1", n)
	}
	if len(e.undo) == 0 {
		t.Error("no undo step")
	}
}

// TestDecorKinds: click places a rivet, Ctrl+click a brad, right-click
// removes the one under the pointer.
func TestDecorKinds(t *testing.T) {
	e := testEditor(t)
	p := drawPiece(t, e, uvRect(0.36, 0.62, 0.40, 0.66)...)
	e.setTool(toolDecor)
	click(e, [2]float64{0.37, 0.63}, false)
	click(e, [2]float64{0.39, 0.65}, true)
	d := e.piece(p.id).pc.Decor
	if len(d) != 2 || d[0].Kind != "rivet" || d[1].Kind != "brad" || d[1].Size != bradSize {
		t.Fatalf("decorations %+v, want a rivet and a brad", d)
	}
	for _, k := range []string{d[0].Kind, d[1].Kind} {
		if _, ok := clothing.Decor(k); !ok {
			t.Errorf("the editor places %q, which Dress doesn't know", k)
		}
	}
	e.pointer(edPointer{uv: [2]float64{0.39, 0.65}, ok: true, right: true, rightPressed: true})
	if d := e.piece(p.id).pc.Decor; len(d) != 1 || d[0].Kind != "rivet" {
		t.Fatalf("after removing the brad: %+v", d)
	}
}

func TestStatusLinesFit(t *testing.T) {
	e := testEditor(t)
	for tool := range numTools {
		e.setTool(tool)
		for _, l := range wrapLines(e.statusLines("conformed"), 40) {
			if len(l) > 40 {
				t.Errorf("%s: %q is longer than 40", toolNames[tool], l)
			}
			if strings.Contains(l, "^") {
				t.Errorf("%q abbreviates Ctrl", l)
			}
		}
	}
}

func TestWrapLines(t *testing.T) {
	got := wrapLines([]string{"  Left-drag marks triangles that may lift off the skin", "short"}, 24)
	want := []string{"  Left-drag marks", "    triangles that may", "    lift off the skin", "short"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestClothingSlidersDontMorph(t *testing.T) {
	a := mh.Values{"macrodetails/Gender": 0}
	b := copyValues(a)
	b["clothing/brush"] = 0.03
	if bodyChanged(a, b) {
		t.Error("a clothing setting counts as a body change")
	}
	b["macrodetails/Age"] = 0.7
	if !bodyChanged(a, b) {
		t.Error("an age change is missed")
	}
}

func TestWrapLongWords(t *testing.T) {
	got := wrapLines([]string{"  aa " + strings.Repeat("x", 50)}, 20)
	for _, l := range got {
		if len(l) > 20 {
			t.Errorf("%q is longer than 20", l)
		}
	}
	if len(got) > 6 {
		t.Errorf("%d lines: %q", len(got), got)
	}
}

// TestDecorMove: placing, moving and removing decorations rebuild the
// garment; a drag moves one, onto another piece too, and back where it
// was if dropped off every piece; the mirror image follows in mirror
// mode.
func TestDecorMove(t *testing.T) {
	e := testEditor(t)
	e.scale = 1e6
	a := drawPiece(t, e, uvRect(0.40, 0.62, 0.43, 0.65)...)
	b := drawPiece(t, e, uvRect(0.44, 0.62, 0.47, 0.65)...)
	e.setTool(toolDecor)
	e.changed = false
	click(e, [2]float64{0.41, 0.63}, false)
	if !e.changed || len(e.piece(a.id).pc.Decor) != 1 {
		t.Fatalf("placing: changed %v, decor %v", e.changed, e.piece(a.id).pc.Decor)
	}
	e.changed = false
	drag(e, [2]float64{0.41, 0.63}, [2]float64{0.42, 0.64})
	if d := e.piece(a.id).pc.Decor; len(d) != 1 || d[0].UV != [2]float64{0.42, 0.64} || !e.changed {
		t.Fatalf("moved: %v (changed %v, %s)", d, e.changed, e.msg)
	}
	drag(e, [2]float64{0.42, 0.64}, [2]float64{0.45, 0.63})
	if len(e.piece(a.id).pc.Decor) != 0 || len(e.piece(b.id).pc.Decor) != 1 {
		t.Fatalf("onto another piece: %v / %v", e.piece(a.id).pc.Decor, e.piece(b.id).pc.Decor)
	}
	drag(e, [2]float64{0.45, 0.63}, [2]float64{0.435, 0.63})
	if d := e.piece(b.id).pc.Decor; len(d) != 1 || d[0].UV != [2]float64{0.45, 0.63} {
		t.Fatalf("dropped off the pieces: %v (%s)", d, e.msg)
	}
	e.undoEdit()
	if len(e.piece(a.id).pc.Decor) != 1 {
		t.Fatalf("undo: %v", e.piece(a.id).pc.Decor)
	}
	e.changed = false
	e.pointer(edPointer{uv: [2]float64{0.42, 0.64}, ok: true, right: true, rightPressed: true})
	if len(e.piece(a.id).pc.Decor) != 0 || !e.changed {
		t.Fatalf("removing: %v (changed %v)", e.piece(a.id).pc.Decor, e.changed)
	}

	// Mirror mode: the mirror image follows a drag.
	e.sel = a.id
	e.mirrorSelected()
	e.setTool(toolDecor)
	e.toggleMirror()
	click(e, [2]float64{0.41, 0.63}, false)
	to := [2]float64{0.415, 0.64}
	drag(e, [2]float64{0.41, 0.63}, to)
	m, _ := e.surf.MirrorUV(to)
	if r, ok := e.decorAt(m); !ok || r.id != e.piece(a.id).twin || dist2(e.piece(r.id).pc.Decor[r.i].UV, m) > 1e-9 {
		t.Errorf("the mirror image did not follow to %v", m)
	}
}

// TestTraceLine: new edges inside a piece become a line of it, which the
// mesh follows and the stitch tool stitches, and which is saved.
func TestTraceLine(t *testing.T) {
	e := testEditor(t)
	e.scale = 1e6
	p := drawPiece(t, e, uvRect(0.40, 0.62, 0.43, 0.65)...)
	e.setTool(toolEdit)
	click(e, [2]float64{0.40, 0.635}, true)
	click(e, [2]float64{0.415, 0.64}, false)
	click(e, [2]float64{0.43, 0.635}, false)
	p = e.piece(p.id)
	if len(e.trace) != 0 || len(p.out.Lines) != 1 || len(p.out.Lines[0].Pts) != 3 {
		t.Fatalf("lines %+v, trace %v (%s)", p.out.Lines, e.trace, e.msg)
	}
	if len(p.out.Poly) != 6 || len(p.pc.Lines) == 0 {
		t.Fatalf("outline %d points, %d line edges", len(p.out.Poly), len(p.pc.Lines))
	}

	// Stitching it: both sides, then the side clicked only.
	e.setTool(toolStitch)
	below := [2]float64{0.4075, 0.6375 - 2e-6} // under the first segment
	click(e, below, false)
	if ln := e.piece(p.id).out.Lines[0]; !ln.Stitched[0] || ln.Stitched[1] || ln.BareAt(0, 0) || ln.BareAt(0, 1) {
		t.Fatalf("after a click: %+v (%s)", ln, e.msg)
	}
	click(e, below, false)
	// The segment runs to +u, +v: below it is on its right.
	if ln := e.piece(p.id).out.Lines[0]; !ln.BareAt(0, 0) || ln.BareAt(0, 1) {
		t.Fatalf("after two clicks: %+v (%s)", ln, e.msg)
	}
	pc := e.piece(p.id).pc
	if len(pc.Bare) == 0 || len(pc.Stitched) == 0 {
		t.Fatalf("meshed: %d stitched, %d bare", len(pc.Stitched), len(pc.Bare))
	}

	// Saved and opened again, the line comes back as it was drawn.
	if err := e.save(); err != nil {
		t.Fatal(err)
	}
	f, err := newEditor(e.surf, e.path)
	if err != nil {
		t.Fatal(err)
	}
	if ls := f.pieces[0].out.Lines; len(ls) != 1 || len(ls[0].Pts) != 3 {
		t.Fatalf("opened again: %+v", ls)
	}

	// A path that stops inside, and one that leaves the piece.
	e.setTool(toolEdit)
	click(e, [2]float64{0.415, 0.65}, true)
	click(e, [2]float64{0.415, 0.645}, false)
	e.enter()
	if n := len(e.piece(p.id).out.Lines); n != 2 {
		t.Fatalf("%d lines after an open path (%s)", n, e.msg)
	}
	before := len(e.undo)
	click(e, [2]float64{0.42, 0.62}, true)
	click(e, [2]float64{0.42, 0.625}, false)
	click(e, [2]float64{0.425, 0.61}, false)
	e.enter()
	if n := len(e.piece(p.id).out.Lines); n != 2 || len(e.undo) != before {
		t.Fatalf("a path leaving the piece was kept: %d lines (%s)", n, e.msg)
	}
	// Esc abandons a path.
	click(e, [2]float64{0.42, 0.62}, true)
	e.escape()
	if len(e.trace) != 0 {
		t.Fatal("Esc kept the path")
	}
}

// TestTracePanel: new edges outside the pieces, from one point of a
// piece's outline to another, extend it; the old outline stays as a line.
func TestTracePanel(t *testing.T) {
	e := testEditor(t)
	e.scale = 1e6
	p := drawPiece(t, e, uvRect(0.40, 0.62, 0.43, 0.65)...)
	e.mirrorSelected()
	area := math.Abs(clothing.PolygonArea(p.out.Poly))
	e.setTool(toolEdit)
	click(e, [2]float64{0.405, 0.65}, true)
	click(e, [2]float64{0.405, 0.66}, false)
	click(e, [2]float64{0.425, 0.66}, false)
	click(e, [2]float64{0.425, 0.65}, false)
	p = e.piece(p.id)
	if got, want := math.Abs(clothing.PolygonArea(p.out.Poly)), area+0.02*0.01; math.Abs(got-want) > 1e-12 {
		t.Fatalf("area %g, want %g (%s)", got, want, e.msg)
	}
	if len(e.pieces) != 2 || len(p.out.Lines) != 1 {
		t.Fatalf("%d pieces, lines %+v", len(e.pieces), p.out.Lines)
	}
	if ln := p.out.Lines[0]; ln.Pts[0] != [2]float64{0.425, 0.65} || ln.Pts[len(ln.Pts)-1] != [2]float64{0.405, 0.65} {
		t.Errorf("the join runs %v", ln.Pts)
	}
	tw := e.piece(p.twin)
	if len(tw.out.Lines) != 1 || math.Abs(math.Abs(clothing.PolygonArea(tw.out.Poly))-math.Abs(clothing.PolygonArea(p.out.Poly))) > 2e-5 {
		t.Errorf("twin: %d lines, area %g vs %g", len(tw.out.Lines), clothing.PolygonArea(tw.out.Poly), clothing.PolygonArea(p.out.Poly))
	}
	// The panel's triangles are meshed.
	if c := triAt(p.pc, [2]float64{0.415, 0.655}); c < 0 {
		t.Error("no triangle in the panel")
	}
	// A path that does not come back to the piece is refused.
	click(e, [2]float64{0.43, 0.63}, true)
	click(e, [2]float64{0.44, 0.63}, false)
	e.enter()
	if got := math.Abs(clothing.PolygonArea(e.piece(p.id).out.Poly)); got > area+0.02*0.01+1e-12 || len(e.trace) != 0 {
		t.Errorf("open panel kept (%s)", e.msg)
	}
}
