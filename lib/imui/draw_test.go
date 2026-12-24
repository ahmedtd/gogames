package imui

import (
	"image/color"
	"testing"
)

func TestDrawShapes(t *testing.T) {
	var d DrawList
	d.Reset(100, 100, nil)
	white := color.RGBA{255, 255, 255, 255}

	d.Line(10, 10, 50, 10, 2, white)
	if len(d.Vtx) != 8 || len(d.Idx) != 30 {
		t.Fatalf("a line: %d vertices, %d indices; want 8, 30", len(d.Vtx), len(d.Idx))
	}
	// The inner quad is solid, the outer clear, a pixel further out.
	if d.Vtx[0].Col>>24 != 255 || d.Vtx[4].Col>>24 != 0 {
		t.Errorf("alphas %d, %d; want 255, 0", d.Vtx[0].Col>>24, d.Vtx[4].Col>>24)
	}
	if got := d.Vtx[4].Y - d.Vtx[0].Y; got != -1 && got != 1 {
		t.Errorf("fringe %g pixels wide, want 1", got)
	}

	// Outside the clip, or clear: nothing.
	n := len(d.Idx)
	d.Line(200, 200, 300, 300, 1, white)
	d.Line(10, 10, 50, 50, 1, color.RGBA{})
	d.CircleFilled(-50, 50, 10, white)
	if len(d.Idx) != n {
		t.Errorf("culled shapes added %d indices", len(d.Idx)-n)
	}

	// 40 pixels in dashes of 5: four dashes.
	n = len(d.Idx)
	d.DashedLine(10, 20, 50, 20, 1, 5, white)
	if got := (len(d.Idx) - n) / 30; got != 4 {
		t.Errorf("%d dashes, want 4", got)
	}

	// A mesh's indices are offset past the vertices already there.
	base := uint32(len(d.Vtx))
	d.Mesh(7, []Vertex{{}, {X: 1}, {Y: 1}}, []uint32{0, 1, 2})
	if got := d.Idx[len(d.Idx)-3:]; got[0] != base || got[2] != base+2 {
		t.Errorf("mesh indices %v, want from %d", got, base)
	}
	if c := d.Cmds[len(d.Cmds)-1]; c.Texture != 7 || c.Count != 3 {
		t.Errorf("mesh command %+v", c)
	}

	d.Reset(10, 10, nil)
	if len(d.Vtx)+len(d.Idx)+len(d.Cmds) != 0 || d.Clip() != (Rect{0, 0, 10, 10}) {
		t.Errorf("Reset left %d vertices, clip %v", len(d.Vtx), d.Clip())
	}
}
