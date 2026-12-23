package main

import (
	"math"
	"testing"

	"github.com/ahmedtd/gogames/lib/clothing"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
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
	p := b.Heads[i].Add(b.Tails[i].Sub(b.Heads[i]).Scale(frac))
	best, bd := -1, math.Inf(1)
	for v, q := range e.surf.Rest {
		if d := q.Sub(p); d[2] > 0 && math.Hypot(d[0], d[1]) < 0.01 && d[2] < bd {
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

func planeOf(t *testing.T, e *editor, gi int) (mh.V3, mh.V3) {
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
	if math.Abs(q.Sub(c1).Dot(n1)) > 1e-9 || n1 != n0 || c1.Sub(c0).Dot(n0) > -0.005 {
		t.Fatalf("dragged: plane %v (from %v), want through %v", c1, c0, q)
	}
	e.undoEdit()
	if c, _ := planeOf(t, e, 0); c.Sub(c0).Len() > 1e-12 {
		t.Fatalf("undo: %v, want %v", c, c0)
	}

	// Keys: move 5 mm, tilt 5°.
	e.gsel = []int{0}
	e.moveGuides(guideStep)
	if c, _ := planeOf(t, e, 0); math.Abs(c.Sub(c0).Dot(n0)-guideStep) > 1e-12 {
		t.Errorf("moved %v", c.Sub(c0).Dot(n0))
	}
	e.tiltGuides(mh.V3{1, 0, 0}, guideTilt)
	if _, n := planeOf(t, e, 0); math.Abs(math.Acos(min(n.Dot(n0), 1))-guideTilt) > 1e-6 {
		t.Errorf("tilted %v°", math.Acos(n.Dot(n0))*180/math.Pi)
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
			if da, db := q.Sub(ca).Dot(na), q.Sub(cb).Dot(nb); da*db > 0 && math.Min(math.Abs(da), math.Abs(db)) > 0.003 {
				t.Fatalf("piece %d triangle %d is outside the band (%.4f, %.4f)", p.id, ti, da, db)
			}
		}
	}
	if _, err := clothing.Conform(e.pattern(), e.surf); err != nil {
		t.Fatal(err)
	}
}
