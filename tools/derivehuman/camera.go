package main

import (
	"math"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// Camera views the subject standing on a turntable at the origin. The
// subject is turned by Yaw about +Y (0 faces the camera); the camera sits at
// height Height, distance Dist along +Z, tilted down by Pitch, and projects
// with focal length F (in working-image pixels) about principal point
// (CX, CY). Cropped and rescaled photos each get their own F, CX and CY.
type Camera struct {
	Yaw   float64 `json:"yaw"`
	F     float64 `json:"f"`
	CX    float64 `json:"cx"`
	CY    float64 `json:"cy"`
	Roll  float64 `json:"roll"`
	Dist  float64 `json:"dist"`
	Ht    float64 `json:"height"`
	Pitch float64 `json:"pitch"`
}

// view is a camera's precomputed world-to-image mapping.
type view struct {
	r    mat33.T // world -> camera rotation (subject yaw, then pitch, then roll)
	t    vec3.T
	f    float64
	cx   float64
	cy   float64
	axis vec3.T // camera position in world, for back-face tests
}

func (c *Camera) view() view {
	yaw := mh.AxisAngle(vec3.T{0, 1, 0}, c.Yaw)
	pitch := mh.AxisAngle(vec3.T{1, 0, 0}, c.Pitch)
	roll := mh.AxisAngle(vec3.T{0, 0, 1}, c.Roll)
	r := mat33.MulMM(mat33.MulMM(roll, pitch), yaw)
	// camera-space = pitch*roll*(yaw*p - eye); fold the eye into t.
	eye := vec3.T{0, c.Ht, c.Dist}
	t := vec3.MulVS(mat33.MulMV(mat33.MulMM(roll, pitch), eye), -1)
	// World position of the camera after undoing the subject's yaw.
	camWorld := mat33.MulMV(mat33.Transpose(yaw), eye)
	return view{r: r, t: t, f: c.F, cx: c.CX, cy: c.CY, axis: camWorld}
}

// project maps a world point to image pixels and its depth (positive in
// front of the camera).
func (v *view) project(p vec3.T) (x, y, depth float64) {
	q := vec3.AddVV(mat33.MulMV(v.r, p), v.t)
	d := -q[2]
	return v.cx + v.f*q[0]/d, v.cy - v.f*q[1]/d, d
}

// jacobian returns d(image x, y)/d(world p) at p.
func (v *view) jacobian(p vec3.T) (jx, jy vec3.T) {
	q := vec3.AddVV(mat33.MulMV(v.r, p), v.t)
	d := -q[2]
	// x = cx + f qx / d, y = cy - f qy / d, d = -qz; dq/dp = r.
	ax := vec3.T{v.f / d, 0, v.f * q[0] / (d * d)}
	ay := vec3.T{0, -v.f / d, -v.f * q[1] / (d * d)}
	rt := mat33.Transpose(v.r)
	return mat33.MulMV(rt, ax), mat33.MulMV(rt, ay)
}

func deg(r float64) float64 { return r * 180 / math.Pi }
func rad(d float64) float64 { return d * math.Pi / 180 }

// wrapAngle maps a to (-pi, pi].
func wrapAngle(a float64) float64 {
	a = math.Mod(a+math.Pi, 2*math.Pi)
	if a < 0 {
		a += 2 * math.Pi
	}
	return a - math.Pi
}
