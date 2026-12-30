package main

import (
	"math"
	"testing"

	fr "github.com/ahmedtd/gogames/lib/figurerender"
	"github.com/ahmedtd/vmath/vec3"
)

// testTarget is a target without meshes, its handles marked present.
func testTarget(p vec3.T, floor bool) *target {
	t := &target{floor: floor, radius: 0.1}
	for a := range 3 {
		if !(floor && a == 1) {
			t.axes[a] = &fr.Mesh{}
		}
	}
	t.set(p)
	return t
}

// TestPickDrag: the pointer's ray picks the ball it points at, or a
// handle, and dragging moves the ball over the floor and a handle along
// its axis only.
func TestPickDrag(t *testing.T) {
	c := camera{yaw: 0, pitch: 0.3, dist: 5, target: [3]float64{0, 1, 0}, fovY: 0.62}
	const w, h = 800, 600
	// Where on screen a world point is.
	screen := func(p vec3.T) (float64, float64) {
		m := c.view()
		vp := m.ViewProj(float64(w) / h)
		var q [4]float64
		for i := range 4 {
			q[i] = vp[i][0]*p[0] + vp[i][1]*p[1] + vp[i][2]*p[2] + vp[i][3]
		}
		return (q[0]/q[3] + 1) / 2 * w, (1 - q[1]/q[3]) / 2 * h
	}
	move := testTarget(vec3.T{0.5, 0, 0}, true)
	focus := testTarget(vec3.T{-1, 1.5, 0}, false)
	ts := []*target{move, focus}

	x, y := screen(move.centre())
	g, ok := pickAt(ts, &c, x, y, w, h)
	if !ok || g.t != move || g.axis != -1 {
		t.Fatalf("picked %+v, %v: want the move ball", g, ok)
	}
	dragAt(&g, &c, x+100, y+50, w, h)
	if p := move.p; p[1] != 0 || p[0] <= 0.6 || p[2] <= 0 {
		t.Errorf("the ball dragged right and down went to %.2f", p)
	}

	tip := vec3.AddVV(focus.centre(), vec3.T{0, 0.25, 0})
	x, y = screen(tip)
	if g, ok = pickAt(ts, &c, x, y, w, h); !ok || g.t != focus || g.axis != 1 {
		t.Fatalf("picked %+v, %v: want the focus's up handle", g, ok)
	}
	from := focus.p
	dragAt(&g, &c, x+40, y-60, w, h)
	if d := vec3.SubVV(focus.p, from); d[1] <= 0.1 || math.Abs(d[0]) > 1e-9 || math.Abs(d[2]) > 1e-9 {
		t.Errorf("dragged up its handle, moved by %.3f", d)
	}

	if _, ok := pickAt(ts, &c, 5, 5, w, h); ok {
		t.Errorf("picked something in the corner")
	}
}

func pickAt(ts []*target, c *camera, x, y, w, h float64) (grab, bool) {
	o, d := c.ray(x, y, w, h)
	return pick(ts, o, d)
}

func dragAt(g *grab, c *camera, x, y, w, h float64) { g.drag(c.ray(x, y, w, h)) }
