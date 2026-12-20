package main

import (
	"math"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

type V3 = mh.V3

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
	r    mh.M3 // world -> camera rotation (subject yaw, then pitch, then roll)
	t    V3
	f    float64
	cx   float64
	cy   float64
	axis V3 // camera position in world, for back-face tests
}

func (c *Camera) view() view {
	yaw := mh.AxisAngle(V3{0, 1, 0}, c.Yaw)
	pitch := mh.AxisAngle(V3{1, 0, 0}, c.Pitch)
	roll := mh.AxisAngle(V3{0, 0, 1}, c.Roll)
	r := roll.Mul(pitch).Mul(yaw)
	// camera-space = pitch*roll*(yaw*p - eye); fold the eye into t.
	eye := V3{0, c.Ht, c.Dist}
	t := roll.Mul(pitch).MulV(eye).Scale(-1)
	// World position of the camera after undoing the subject's yaw.
	camWorld := yaw.Transpose().MulV(eye)
	return view{r: r, t: t, f: c.F, cx: c.CX, cy: c.CY, axis: camWorld}
}

// project maps a world point to image pixels and its depth (positive in
// front of the camera).
func (v *view) project(p V3) (x, y, depth float64) {
	q := v.r.MulV(p).Add(v.t)
	d := -q[2]
	return v.cx + v.f*q[0]/d, v.cy - v.f*q[1]/d, d
}

// jacobian returns d(image x, y)/d(world p) at p.
func (v *view) jacobian(p V3) (jx, jy V3) {
	q := v.r.MulV(p).Add(v.t)
	d := -q[2]
	// x = cx + f qx / d, y = cy - f qy / d, d = -qz; dq/dp = r.
	ax := V3{v.f / d, 0, v.f * q[0] / (d * d)}
	ay := V3{0, -v.f / d, -v.f * q[1] / (d * d)}
	rt := v.r.Transpose()
	return rt.MulV(ax), rt.MulV(ay)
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
