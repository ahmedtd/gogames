package figurerender

import (
	"encoding/binary"
	"math"
)

// Viewport is a pixel rectangle of the framebuffer.
type Viewport struct{ X, Y, W, H float32 }

// View is the camera and lights a frame is drawn with, in world space
// (y up, meters).
type View struct {
	// Eye is the camera's position; Right, Up and Back its unit axes (it
	// looks along -Back).
	Eye, Right, Up, Back [3]float64
	// FovY is the vertical field of view, in radians.
	FovY float64
	// Key and Fill point towards the key and fill lights.
	Key, Fill [3]float64
}

// The depth range drawn, in meters from the eye.
const (
	Near = 0.05
	Far  = 50.0
)

// ViewProj returns v's view-projection matrix for a viewport of aspect
// width/height, row-major, with clip depth in [0, 1].
func (v *View) ViewProj(aspect float64) [4][4]float64 {
	dot := func(a, b [3]float64) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
	r, u, b := v.Right, v.Up, v.Back
	view := [4][4]float64{
		{r[0], r[1], r[2], -dot(r, v.Eye)},
		{u[0], u[1], u[2], -dot(u, v.Eye)},
		{b[0], b[1], b[2], -dot(b, v.Eye)},
		{0, 0, 0, 1},
	}
	f := 1 / math.Tan(v.FovY/2)
	proj := [4][4]float64{
		{f / aspect, 0, 0, 0},
		{0, f, 0, 0},
		{0, 0, Far / (Near - Far), Near * Far / (Near - Far)},
		{0, 0, -1, 0},
	}
	var vp [4][4]float64
	for i := range 4 {
		for j := range 4 {
			for k := range 4 {
				vp[i][j] += proj[i][k] * view[k][j]
			}
		}
	}
	return vp
}

// uniformSize is the size of the raster shader's Uniforms.
const uniformSize = 64 + 4*16

// uniforms packs the raster shader's Uniforms; gamma asks the shader to
// encode it, for a surface that is not sRGB.
func (v *View) uniforms(aspect float32, gamma bool) []byte {
	vp := v.ViewProj(float64(aspect))
	out := make([]byte, 0, uniformSize)
	put := func(xs ...float64) {
		for _, x := range xs {
			out = binary.LittleEndian.AppendUint32(out, math.Float32bits(float32(x)))
		}
	}
	// WGSL wants column-major.
	for col := range 4 {
		put(vp[0][col], vp[1][col], vp[2][col], vp[3][col])
	}
	g := 0.0
	if gamma {
		g = 1
	}
	put(v.Eye[0], v.Eye[1], v.Eye[2], 1)
	put(v.Key[0], v.Key[1], v.Key[2], 0)
	put(v.Fill[0], v.Fill[1], v.Fill[2], 0)
	put(g, 0, 0, 0)
	return out
}
