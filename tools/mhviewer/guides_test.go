package main

import (
	"math"
	"strings"
	"testing"

	"github.com/ahmedtd/gogames/lib/clothing"
	"github.com/ahmedtd/vmath/vec3"
)

// guideEditor is a test editor with the unmorphed body to cut guides
// against, in the guide tool.
func guideEditor(t *testing.T) *editor {
	t.Helper()
	e := testEditor(t)
	e.setGuideBody(edBones, e.surf.Rest)
	e.setTool(toolGuide)
	return e
}

// frontUV is the UV of the skin just in front of bone name, frac of the
// way along it.
func frontUV(t *testing.T, e *editor, name string, frac float64) [2]float64 {
	t.Helper()
	b := edBones
	i := b.Index(name)
	if i < 0 {
		t.Fatalf("no bone %s", name)
	}
	p := vec3.AddVV(b.Heads[i], vec3.MulVS(vec3.SubVV(b.Tails[i], b.Heads[i]), frac))
	best, bd := -1, math.Inf(1)
	for v, q := range e.surf.Rest {
		if d := vec3.SubVV(q, p); d[2] > 0 && math.Hypot(d[0], d[1]) < 0.01 && d[2] < bd {
			best, bd = v, d[2]
		}
	}
	for u, v := range e.surf.UVVert {
		if int(v) == best {
			return e.surf.UVs[u]
		}
	}
	t.Fatalf("no skin in front of %s", name)
	return [2]float64{}
}

func cutLength(e *editor, gi int) float64 {
	l := 0.0
	for _, cv := range e.curves()[gi] {
		l += cv.Length
	}
	return l
}

func planeOf(t *testing.T, e *editor, gi int) (vec3.T, vec3.T) {
	t.Helper()
	c, n, ok := e.guides[gi].Plane(edBones)
	if !ok {
		t.Fatalf("guide %d has no plane", gi)
	}
	return c, n
}

// TestGuideTool: a click on the skin places a guide across the nearest
// bone; dragging its line moves it along its normal; the keys move and
// tilt it; it is saved and undone.
func TestGuideTool(t *testing.T) {
	e := guideEditor(t)
	e.scale = 1e5
	click(e, frontUV(t, e, "neck01", 0.5), false)
	if len(e.guides) != 1 || e.guides[0].Bone != "neck01" {
		t.Fatalf("guides %+v (%s)", e.guides, e.msg)
	}
	if l := cutLength(e, 0); l < 0.25 || l > 0.45 {
		t.Fatalf("neck cut %.1f cm round", l*100)
	}
	c0, n0 := planeOf(t, e, 0)

	// Drag the line down the neck.
	from := e.curves()[0][0].UV[0]
	to := frontUV(t, e, "neck01", 0.1)
	drag(e, from, to)
	c1, n1 := planeOf(t, e, 0)
	q, _ := e.restPoint(to)
	if math.Abs(vec3.IProd(vec3.SubVV(q, c1), n1)) > 1e-9 || n1 != n0 || vec3.IProd(vec3.SubVV(c1, c0), n0) > -0.005 {
		t.Fatalf("dragged: plane %v (from %v), want through %v", c1, c0, q)
	}
	e.undoEdit()
	if c, _ := planeOf(t, e, 0); vec3.SubVV(c, c0).Norm() > 1e-12 {
		t.Fatalf("undo: %v, want %v", c, c0)
	}

	// Keys: move 5 mm, tilt 5°.
	e.gsel = []int{0}
	e.moveGuides(guideStep)
	if c, _ := planeOf(t, e, 0); math.Abs(vec3.IProd(vec3.SubVV(c, c0), n0)-guideStep) > 1e-12 {
		t.Errorf("moved %v", vec3.IProd(vec3.SubVV(c, c0), n0))
	}
	e.tiltGuides(vec3.T{1, 0, 0}, guideTilt)
	if _, n := planeOf(t, e, 0); math.Abs(math.Acos(min(vec3.IProd(n, n0), 1))-guideTilt) > 1e-6 {
		t.Errorf("tilted %v°", math.Acos(vec3.IProd(n, n0))*180/math.Pi)
	}

	// Snapping to the line in the piece tool.
	e.setTool(toolPiece)
	cv := e.curves()[0][0]
	mid := lerp2v(cv.UV[len(cv.UV)/2], cv.UV[len(cv.UV)/2+1], 0.5)
	e.pointer(edPointer{uv: [2]float64{mid[0] + 2/e.scale, mid[1]}, ok: true})
	if e.hoverKind != "guide" && e.hoverKind != "guide end" {
		t.Errorf("hover near a guide snaps to %q", e.hoverKind)
	}

	// Saved with the garment.
	if err := e.save(); err != nil {
		t.Fatal(err)
	}
	f, err := newEditor(e.surf, e.path)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.guides) != 1 || f.guides[0] != e.guides[0] {
		t.Fatalf("opened again: %+v", f.guides)
	}

	e.setTool(toolGuide)
	e.backspace()
	if len(e.guides) != 0 {
		t.Errorf("delete left %d guides", len(e.guides))
	}
}

// TestGuideMirror: in mirror mode a guide on one wrist gets one on the
// other, which follows its moves.
func TestGuideMirror(t *testing.T) {
	e := guideEditor(t)
	e.toggleMirror()
	click(e, frontUV(t, e, "lowerarm02.L", 0.8), false)
	if len(e.guides) != 2 || e.guides[1].Bone != "lowerarm02.R" {
		t.Fatalf("guides %+v", e.guides)
	}
	e.moveGuides(0.01)
	c0, n0 := planeOf(t, e, 0)
	c1, n1 := planeOf(t, e, 1)
	if math.Abs(c0[0]+c1[0]) > 1e-9 || math.Abs(c0[1]-c1[1]) > 1e-9 || math.Abs(n0[0]+n1[0]) > 1e-9 {
		t.Errorf("mirror did not follow: %v %v / %v %v", c0, n0, c1, n1)
	}
}

// TestGuideBand: two guides across the waist make a band: pieces lying
// between the two planes.
func TestGuideBand(t *testing.T) {
	e := guideEditor(t)
	click(e, frontUV(t, e, "spine03", 0.2), false)
	click(e, frontUV(t, e, "spine02", 0.6), false)
	if len(e.guides) != 2 {
		t.Fatalf("%d guides (%s)", len(e.guides), e.msg)
	}
	e.gsel = []int{0, 1}
	e.enter()
	if len(e.pieces) == 0 {
		t.Fatalf("no band: %s", e.msg)
	}
	t.Log(e.msg)
	ca, na := planeOf(t, e, 0)
	cb, nb := planeOf(t, e, 1)
	for _, p := range e.pieces {
		if p.overlap {
			t.Errorf("piece %d overlaps another", p.id)
		}
		for ti := range p.pc.Tris {
			q, ok := e.restPoint(triCentroid(p.pc, ti))
			if !ok {
				continue
			}
			if da, db := vec3.IProd(vec3.SubVV(q, ca), na), vec3.IProd(vec3.SubVV(q, cb), nb); da*db > 0 && math.Min(math.Abs(da), math.Abs(db)) > 0.003 {
				t.Fatalf("piece %d triangle %d is outside the band (%.4f, %.4f)", p.id, ti, da, db)
			}
		}
	}
	if _, err := clothing.Conform(e.pattern(), e.surf); err != nil {
		t.Fatal(err)
	}
}

// TestGuideParallel: L locks selected guides parallel, each about its
// centre; tilting one then tilts the others; L again unlocks them. In
// mirror mode the mirror images are locked too.
func TestGuideParallel(t *testing.T) {
	e := guideEditor(t)
	click(e, frontUV(t, e, "spine03", 0.2), false)
	click(e, frontUV(t, e, "spine02", 0.6), false)
	// Tilt the second first, so the two differ.
	e.gsel = []int{1}
	e.tiltGuides(vec3.T{1, 0, 0}, 3*guideTilt)
	ca, _ := planeOf(t, e, 0)
	cb, _ := planeOf(t, e, 1)
	e.gsel = []int{0, 1}
	e.toggleParallel()
	_, na := planeOf(t, e, 0)
	cb1, nb := planeOf(t, e, 1)
	if vec3.SubVV(na, nb).Norm() > 1e-12 || vec3.SubVV(cb1, cb).Norm() > 1e-12 || e.guides[0].Parallel == 0 || e.guides[0].Parallel != e.guides[1].Parallel {
		t.Fatalf("locked: normals %v %v, centre %v (was %v), groups %d %d (%s)", na, nb, cb1, cb, e.guides[0].Parallel, e.guides[1].Parallel, e.msg)
	}
	// Tilting one tilts both, about their own centres.
	e.gsel = []int{0}
	e.tiltGuides(vec3.T{0, 0, 1}, guideTilt)
	ca2, na2 := planeOf(t, e, 0)
	cb2, nb2 := planeOf(t, e, 1)
	if vec3.SubVV(na2, nb2).Norm() > 1e-12 || vec3.SubVV(na2, na).Norm() < 0.05 || vec3.SubVV(ca2, ca).Norm() > 1e-12 || vec3.SubVV(cb2, cb).Norm() > 1e-12 {
		t.Fatalf("tilted locked: %v %v (centres %v %v)", na2, nb2, ca2, cb2)
	}
	if !strings.Contains(e.guideInfo(0), "parallel to 2") {
		t.Errorf("info: %s", e.guideInfo(0))
	}
	e.undoEdit()
	if _, n := planeOf(t, e, 1); vec3.SubVV(n, nb).Norm() > 1e-12 {
		t.Errorf("undo left the locked guide at %v", n)
	}
	// Unlocked, they tilt alone.
	e.gsel = []int{0, 1}
	e.toggleParallel()
	if e.guides[0].Parallel != 0 || e.guides[1].Parallel != 0 {
		t.Fatalf("unlock: groups %d %d", e.guides[0].Parallel, e.guides[1].Parallel)
	}
	e.gsel = []int{0}
	e.tiltGuides(vec3.T{0, 0, 1}, guideTilt)
	if _, n := planeOf(t, e, 1); vec3.SubVV(n, nb).Norm() > 1e-12 {
		t.Errorf("unlocked guide followed: %v", n)
	}

	// Mirror mode: two guides on the left forearm and their images.
	m := guideEditor(t)
	m.toggleMirror()
	click(m, frontUV(t, m, "lowerarm02.L", 0.8), false)
	click(m, frontUV(t, m, "lowerarm02.L", 0.3), false)
	if len(m.guides) != 4 {
		t.Fatalf("%d guides", len(m.guides))
	}
	m.gsel = []int{2}
	m.tiltGuides(vec3.T{1, 0, 0}, guideTilt)
	m.gsel = []int{0, 2}
	m.toggleParallel()
	if m.guides[1].Parallel == 0 || m.guides[1].Parallel != m.guides[3].Parallel || m.guides[1].Parallel == m.guides[0].Parallel {
		t.Fatalf("mirror groups %d %d %d %d", m.guides[0].Parallel, m.guides[1].Parallel, m.guides[2].Parallel, m.guides[3].Parallel)
	}
	m.gsel = []int{0}
	m.tiltGuides(vec3.T{0, 0, 1}, guideTilt)
	_, n0 := planeOf(t, m, 0)
	_, n1 := planeOf(t, m, 1)
	_, n2 := planeOf(t, m, 2)
	_, n3 := planeOf(t, m, 3)
	mirror := func(n vec3.T) vec3.T { return vec3.T{-n[0], n[1], n[2]} }
	if vec3.SubVV(n2, n0).Norm() > 1e-9 || vec3.SubVV(n1, mirror(n0)).Norm() > 1e-9 || vec3.SubVV(n3, mirror(n0)).Norm() > 1e-9 {
		t.Errorf("mirrored lock: %v %v / %v %v", n0, n2, n1, n3)
	}
}

// TestStitchRun: a click in the stitch tool on a band's edge along a
// guide stitches the whole side, from corner to corner; Ctrl+click
// stitches one edge.
func TestStitchRun(t *testing.T) {
	e := guideEditor(t)
	click(e, frontUV(t, e, "spine03", 0.2), false)
	click(e, frontUV(t, e, "spine02", 0.6), false)
	e.gsel = []int{0, 1}
	e.enter()
	if len(e.pieces) == 0 {
		t.Fatalf("no band: %s", e.msg)
	}
	p := e.pieces[0]
	poly := p.out.Poly
	n := len(poly)
	// An edge in the middle of the longest side between corners.
	corner := func(i int) bool { return turn(poly[(i+n-1)%n], poly[i], poly[(i+1)%n]) >= cornerTurn }
	best, bestLen := -1, 0
	for i := range n {
		if !corner(i) {
			continue
		}
		l := 1
		for !corner((i + l) % n) {
			l++
		}
		if l > bestLen {
			best, bestLen = i, l
		}
	}
	if bestLen < 10 {
		t.Fatalf("longest side has %d edges", bestLen)
	}
	k := (best + bestLen/2) % n
	mid := func(k int) [2]float64 { return lerp2v(poly[k], poly[(k+1)%n], 0.5) }
	stitched := func() int {
		c := 0
		for _, s := range e.piece(p.id).out.Stitched {
			if s {
				c++
			}
		}
		return c
	}

	e.setTool(toolStitch)
	click(e, mid(k), false)
	got := e.piece(p.id).out
	if c := stitched(); c != bestLen {
		t.Fatalf("%d edges stitched, want the side's %d (%s)", c, bestLen, e.msg)
	}
	for j := range bestLen {
		if !got.Stitched[(best+j)%n] {
			t.Errorf("edge %d of the side not stitched", j)
		}
	}
	click(e, mid(k), false)
	if c := stitched(); c != 0 {
		t.Errorf("a second click left %d edges stitched", c)
	}
	click(e, mid(k), true)
	if c := stitched(); c != 1 || !e.piece(p.id).out.Stitched[k] {
		t.Errorf("Ctrl+click stitched %d edges", c)
	}
	// One undo step per click.
	e.undoEdit()
	if c := stitched(); c != 0 {
		t.Errorf("undo left %d edges stitched", c)
	}
}
