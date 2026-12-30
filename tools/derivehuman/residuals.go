package main

import (
	"math"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// sample is one silhouette correspondence, linearized as
//
//	r + (nx, ny) . dq
//
// where dq is the image motion of vertex v (pixels) and r and the result
// are in per-mille of the photo's body height.
type sample struct {
	v      int32
	r      float64
	nx, ny float64
	w      float64
}

// frameEval is a frame's residuals at the current state.
type frameEval struct {
	samples []sample
	pos     []vec3.T
	lin     []mat33.T
	view    view
	scale   float64 // per-mille of body height per pixel
	iou     float64
	mask    []uint8
}

// robustC is the robust (Cauchy) loss scale, per-mille of body height. The
// fit anneals it from coarse to fine: about 3 px at 480 px is the finest.
var robustC = 8.0

func cauchy(r float64) float64 { return robustC * robustC / 2 * math.Log1p(r*r/(robustC*robustC)) }
func irls(r float64) float64   { return 1 / (1 + r*r/(robustC*robustC)) }

// regionWeights gives each skin vertex a residual weight: 0 for the head
// (the template is bald and the photos have hair), reduced for the hands
// (finger poses vary), 1 elsewhere.
func regionWeights(m *mh.Model) []float64 {
	s := m.Skeleton
	head := s.Descendants(s.Bone("head"))
	handL := s.Descendants(s.Bone("wrist.L"))
	handR := s.Descendants(s.Bone("wrist.R"))
	w := make([]float64, m.BodyVerts)
	for v := range w {
		var hd, hn float64
		for _, inf := range s.Weights[v] {
			if head[inf.Bone] {
				hd += inf.Weight
			}
			if handL[inf.Bone] || handR[inf.Bone] {
				hn += inf.Weight
			}
		}
		w[v] = (1 - hd) * (1 - 0.7*hn)
		if hd > 0.5 {
			w[v] = 0
		}
	}
	return w
}

// vertexNormals returns area-weighted vertex normals of pos.
func vertexNormals(pos []vec3.T, tris [][3]int32) []vec3.T {
	n := make([]vec3.T, len(pos))
	for _, t := range tris {
		fn := vec3.CProd(vec3.SubVV(pos[t[1]], pos[t[0]]), vec3.SubVV(pos[t[2]], pos[t[0]]))
		for _, i := range t {
			n[i] = vec3.AddVV(n[i], fn)
		}
	}
	for i := range n {
		n[i] = vec3.Normalize(n[i])
	}
	return n
}

type evalOpts struct {
	keepMask bool
	// reverse adds photo-to-model correspondences.
	reverse bool
}

// evalFrame renders the posed body in a frame and collects its silhouette
// correspondences.
func evalFrame(b *body, f *Frame, cam Camera, p Pose, region []float64, opt evalOpts) frameEval {
	fe := frameEval{pos: make([]vec3.T, b.nBody), lin: make([]mat33.T, b.nBody)}
	b.poseInto(p, fe.pos, fe.lin)
	fe.view = cam.view()
	v := &fe.view
	ra := newRaster(f.W, f.H)
	ra.render(fe.pos, b.tris, v)
	fe.scale = 1000 / float64(max(1, f.Bottom-f.Top))

	// Rows above the neck are ignored: hair.
	_, cut, _ := v.project(b.joints[b.m.Skeleton.Bones[b.m.Skeleton.Bone("head")].HeadJoint])
	cutRow := int(cut)

	mask := ra.mask()
	W, H := f.W, f.H
	normals := vertexNormals(fe.pos, b.tris)
	isEdge := func(m []uint8, i int) bool {
		x, y := i%W, i/W
		return x == 0 || y == 0 || x == W-1 || y == H-1 || m[i-1] == 0 || m[i+1] == 0 || m[i-W] == 0 || m[i+W] == 0
	}

	// Contour vertices: for each model boundary pixel, the nearest vertex of
	// the triangle covering it.
	seen := map[int32]bool{}
	var contour []int32
	for i, t := range ra.Tri {
		if t < 0 || i/W < cutRow || !isEdge(mask, i) {
			continue
		}
		px, py := float64(i%W)+0.5, float64(i/W)+0.5
		best, bd := int32(-1), math.Inf(1)
		for _, vi := range b.tris[t] {
			d := math.Hypot(ra.PX[vi]-px, ra.PY[vi]-py)
			if d < bd {
				best, bd = vi, d
			}
		}
		if !seen[best] {
			seen[best] = true
			contour = append(contour, best)
		}
	}

	var fwd []sample
	for _, vi := range contour {
		if region[vi] == 0 {
			continue
		}
		qx, qy := ra.PX[vi], ra.PY[vi]
		ix, iy := int(qx), int(qy)
		if ix < 0 || iy < 0 || ix >= W || iy >= H || iy < cutRow || f.Hair[iy*W+ix] {
			continue
		}
		jx, jy := v.jacobian(fe.pos[vi])
		nx, ny := vec3.IProd(jx, normals[vi]), vec3.IProd(jy, normals[vi])
		nl := math.Hypot(nx, ny)
		if nl == 0 {
			continue
		}
		nx, ny = nx/nl, ny/nl
		val, gx, gy := bilinear(f.SDF, W, H, qx, qy)
		gl := math.Hypot(gx, gy)
		if gl < 0.3 || math.Abs(val) > 30 {
			continue
		}
		gx, gy = gx/gl, gy/gl
		if gx*nx+gy*ny < 0.3 {
			continue // nearest photo boundary faces the other way
		}
		fwd = append(fwd, sample{v: vi, r: val * fe.scale, nx: gx, ny: gy, w: region[vi]})
	}
	for i := range fwd {
		fwd[i].w /= float64(max(1, len(fwd)))
	}
	fe.samples = fwd

	if opt.reverse && len(contour) > 0 {
		fe.samples = append(fe.samples, reverseSamples(f, ra, contour, region, cutRow, fe.scale)...)
	}

	var inter, union float64
	for i := cutRow * W; i < len(mask); i++ {
		if i < 0 || f.Hair[i] {
			continue
		}
		a, p := mask[i] == 1, f.Mask[i] == 1
		if a && p {
			inter++
		}
		if a || p {
			union++
		}
	}
	fe.iou = inter / max(union, 1)
	if opt.keepMask {
		fe.mask = mask
	}
	return fe
}

// reverseSamples matches photo boundary pixels to the nearest model contour
// vertex, so that parts of the photo silhouette the model doesn't reach
// pull the model out to them.
func reverseSamples(f *Frame, ra *raster, contour []int32, region []float64, cutRow int, scale float64) []sample {
	W, H := f.W, f.H
	const cell = 8
	gw, gh := W/cell+1, H/cell+1
	grid := make([][]int32, gw*gh)
	for _, vi := range contour {
		if region[vi] == 0 {
			continue
		}
		cx, cy := int(ra.PX[vi])/cell, int(ra.PY[vi])/cell
		if cx < 0 || cy < 0 || cx >= gw || cy >= gh {
			continue
		}
		grid[cy*gw+cx] = append(grid[cy*gw+cx], vi)
	}
	var out []sample
	for y := max(1, cutRow); y < H-1; y += 2 {
		for x := 1; x < W-1; x += 2 {
			i := y*W + x
			if f.Mask[i] == 0 || f.Hair[i] {
				continue
			}
			if f.Mask[i-1] == 1 && f.Mask[i+1] == 1 && f.Mask[i-W] == 1 && f.Mask[i+W] == 1 {
				continue
			}
			px, py := float64(x)+0.5, float64(y)+0.5
			_, gx, gy := bilinear(f.SDF, W, H, px, py)
			gl := math.Hypot(gx, gy)
			if gl < 0.3 {
				continue
			}
			gx, gy = gx/gl, gy/gl
			best, bd := int32(-1), 24.0
			cx, cy := x/cell, y/cell
			for yy := cy - 3; yy <= cy+3; yy++ {
				for xx := cx - 3; xx <= cx+3; xx++ {
					if xx < 0 || yy < 0 || xx >= gw || yy >= gh {
						continue
					}
					for _, vi := range grid[yy*gw+xx] {
						if d := math.Hypot(ra.PX[vi]-px, ra.PY[vi]-py); d < bd {
							best, bd = vi, d
						}
					}
				}
			}
			if best < 0 {
				continue
			}
			r := ((ra.PX[best]-px)*gx + (ra.PY[best]-py)*gy) * scale
			out = append(out, sample{v: best, r: r, nx: gx, ny: gy, w: region[best]})
		}
	}
	for i := range out {
		out[i].w *= 0.5 / float64(max(1, len(out)))
	}
	return out
}

// cost is the robust data cost of a frame.
func (fe *frameEval) cost() float64 {
	var c float64
	for _, s := range fe.samples {
		c += s.w * cauchy(s.r)
	}
	return c
}
