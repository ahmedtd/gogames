package main

import (
	fr "github.com/ahmedtd/gogames/lib/figurerender"
	"math"
	"testing"
)

// The pick ray through a point's projection passes through the point, so
// bone picking and IK dragging agree with what is drawn.
func TestProjectRay(t *testing.T) {
	cam := defaultCamera(1.7)
	cam.yaw, cam.pitch, cam.targetZ = 0.7, 0.2, 0.05
	vp := fr.Viewport{W: 1200, H: 900}
	for _, p := range []v3{{0, 1, 0}, {0.3, 1.5, 0.1}, {-0.4, 0.2, -0.2}} {
		x, y, ok := cam.project(p, vp)
		if !ok {
			t.Fatalf("%v: behind the camera", p)
		}
		eye, dir := cam.ray(x, y, vp)
		q := p.sub(eye)
		off := q.sub(dir.scale(q.dot(dir)))
		if d := math.Sqrt(off.dot(off)); d > 1e-6 {
			t.Errorf("%v: ray misses by %g m", p, d)
		}
	}
}
