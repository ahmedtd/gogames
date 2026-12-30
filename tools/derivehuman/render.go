package main

import (
	"image"
	"image/color"
	"math"

	"github.com/ahmedtd/vmath/vec3"
)

// raster is a rendered view of a mesh: the triangle covering each pixel
// (-1 for none) and its depth.
type raster struct {
	W, H  int
	Tri   []int32
	Depth []float32
	// PX, PY are the projected vertex positions.
	PX, PY []float64
}

func newRaster(w, h int) *raster {
	return &raster{W: w, H: h, Tri: make([]int32, w*h), Depth: make([]float32, w*h)}
}

// render rasterizes tris of the positions pos through camera v.
func (r *raster) render(pos []vec3.T, tris [][3]int32, v *view) {
	if cap(r.PX) < len(pos) {
		r.PX, r.PY = make([]float64, len(pos)), make([]float64, len(pos))
	}
	r.PX, r.PY = r.PX[:len(pos)], r.PY[:len(pos)]
	depth := make([]float64, len(pos))
	for i, p := range pos {
		r.PX[i], r.PY[i], depth[i] = v.project(p)
	}
	for i := range r.Tri {
		r.Tri[i] = -1
		r.Depth[i] = float32(math.Inf(1))
	}
	w, h := r.W, r.H
	for ti, t := range tris {
		ax, ay := r.PX[t[0]], r.PY[t[0]]
		bx, by := r.PX[t[1]], r.PY[t[1]]
		cx, cy := r.PX[t[2]], r.PY[t[2]]
		area := (bx-ax)*(cy-ay) - (by-ay)*(cx-ax)
		if area == 0 || depth[t[0]] <= 0 || depth[t[1]] <= 0 || depth[t[2]] <= 0 {
			continue
		}
		x0 := max(0, int(math.Floor(min(ax, bx, cx))))
		x1 := min(w-1, int(math.Ceil(max(ax, bx, cx))))
		y0 := max(0, int(math.Floor(min(ay, by, cy))))
		y1 := min(h-1, int(math.Ceil(max(ay, by, cy))))
		inv := 1 / area
		for y := y0; y <= y1; y++ {
			fy := float64(y) + 0.5
			for x := x0; x <= x1; x++ {
				fx := float64(x) + 0.5
				w0 := ((bx-fx)*(cy-fy) - (by-fy)*(cx-fx)) * inv
				w1 := ((cx-fx)*(ay-fy) - (cy-fy)*(ax-fx)) * inv
				w2 := 1 - w0 - w1
				if w0 < 0 || w1 < 0 || w2 < 0 {
					continue
				}
				d := float32(w0*depth[t[0]] + w1*depth[t[1]] + w2*depth[t[2]])
				i := y*w + x
				if d < r.Depth[i] {
					r.Depth[i] = d
					r.Tri[i] = int32(ti)
				}
			}
		}
	}
}

// mask returns 1 where the mesh covers the pixel.
func (r *raster) mask() []uint8 {
	m := make([]uint8, len(r.Tri))
	for i, t := range r.Tri {
		if t >= 0 {
			m[i] = 1
		}
	}
	return m
}

// shade draws the rendered mesh with headlight Lambert shading over bg (or
// a flat background if bg is nil), tinted per triangle by tint (may be nil).
func (r *raster) shade(pos []vec3.T, tris [][3]int32, v *view, bg *image.NRGBA, tint func(tri int) color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, r.W, r.H))
	if bg != nil {
		copy(img.Pix, bg.Pix)
	} else {
		for i := 0; i < len(img.Pix); i += 4 {
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 40, 44, 52, 255
		}
	}
	for i, t := range r.Tri {
		if t < 0 {
			continue
		}
		tr := tris[t]
		n := vec3.Normalize(vec3.CProd(vec3.SubVV(pos[tr[1]], pos[tr[0]]), vec3.SubVV(pos[tr[2]], pos[tr[0]])))
		c := vec3.MulVS(vec3.AddVV(vec3.AddVV(pos[tr[0]], pos[tr[1]]), pos[tr[2]]), 1.0/3)
		toCam := vec3.Normalize(vec3.SubVV(v.axis, c))
		l := math.Abs(vec3.IProd(n, toCam))
		s := 0.25 + 0.75*l
		base := color.NRGBA{215, 190, 175, 255}
		if tint != nil {
			base = tint(int(t))
		}
		j := i * 4
		img.Pix[j] = uint8(float64(base.R) * s)
		img.Pix[j+1] = uint8(float64(base.G) * s)
		img.Pix[j+2] = uint8(float64(base.B) * s)
		img.Pix[j+3] = 255
	}
	return img
}
