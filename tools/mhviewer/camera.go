package main

// The 3D view's camera. The renderer is lib/figurerender.

import (
	"math"

	fr "github.com/ahmedtd/gogames/lib/figurerender"
)

// orbitCamera circles a point on the body's vertical axis.
type orbitCamera struct {
	yaw, pitch float64 // radians; yaw 0 looks at the body's front
	dist       float64 // meters
	targetY    float64
	// targetX and targetZ follow the body; see viewer.updatePivot.
	targetX, targetZ float64
	fovY             float64
}

func defaultCamera(height float64) orbitCamera {
	return orbitCamera{yaw: 0, pitch: 0.08, dist: 3.4, targetY: height * 0.52, fovY: 0.62}
}

type v3 [3]float64

func (a v3) sub(b v3) v3        { return v3{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }
func (a v3) add(b v3) v3        { return v3{a[0] + b[0], a[1] + b[1], a[2] + b[2]} }
func (a v3) scale(s float64) v3 { return v3{a[0] * s, a[1] * s, a[2] * s} }
func (a v3) dot(b v3) float64   { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func (a v3) cross(b v3) v3 {
	return v3{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}
func (a v3) norm() v3 { return a.scale(1 / math.Sqrt(a.dot(a))) }

// frame returns the eye position and the camera's right, up and back axes.
func (c *orbitCamera) frame() (eye, right, up, back v3) {
	cp, sp := math.Cos(c.pitch), math.Sin(c.pitch)
	back = v3{math.Sin(c.yaw) * cp, sp, math.Cos(c.yaw) * cp}
	target := v3{c.targetX, c.targetY, c.targetZ}
	eye = target.add(back.scale(c.dist))
	right = v3{0, 1, 0}.cross(back).norm()
	up = back.cross(right)
	return
}

// project returns the framebuffer position of world point p in viewport
// vp, and false if it is behind the camera.
func (c *orbitCamera) project(p v3, vp fr.Viewport) (x, y float64, ok bool) {
	view := c.view()
	m := view.ViewProj(float64(vp.W / vp.H))
	var q [4]float64
	for i := range 4 {
		q[i] = m[i][0]*p[0] + m[i][1]*p[1] + m[i][2]*p[2] + m[i][3]
	}
	if q[3] <= 1e-6 {
		return 0, 0, false
	}
	x = float64(vp.X) + (q[0]/q[3]+1)/2*float64(vp.W)
	y = float64(vp.Y) + (1-q[1]/q[3])/2*float64(vp.H)
	return x, y, true
}

// ray returns the eye and the unit direction through framebuffer
// position (x, y) of viewport vp.
func (c *orbitCamera) ray(x, y float64, vp fr.Viewport) (eye, dir v3) {
	eye, right, up, back := c.frame()
	nx := (x-float64(vp.X))/float64(vp.W)*2 - 1
	ny := 1 - (y-float64(vp.Y))/float64(vp.H)*2
	t := math.Tan(c.fovY / 2)
	aspect := float64(vp.W / vp.H)
	dir = back.scale(-1).add(right.scale(nx * t * aspect)).add(up.scale(ny * t)).norm()
	return eye, dir
}

// view is the camera and its lights, for the renderer. The lights ride
// with the camera: the key from upper camera-left, the fill from lower
// right.
func (c *orbitCamera) view() fr.View {
	eye, right, up, back := c.frame()
	key := right.scale(-0.55).add(up.scale(0.75)).add(back.scale(0.6))
	fill := right.scale(0.8).add(up.scale(-0.1)).add(back.scale(0.45))
	return fr.View{Eye: eye, Right: right, Up: up, Back: back, FovY: c.fovY, Key: key, Fill: fill}
}
