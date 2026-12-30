package main

import (
	"image"
	"image/color"
	"image/draw"
	"log"
	"path/filepath"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/vec3"
)

// runPreview renders the default female template from the front, side and
// back, plus the template posed into a T-pose, to check the loader.
func runPreview(c *common) error {
	m, err := loadModel(c)
	if err != nil {
		return err
	}
	b, err := newBody(m, mh.DefaultFemale().Targets())
	if err != nil {
		return err
	}
	tpose := b.pose(Pose{ArmL: rad(40), ArmR: rad(40)})
	log.Printf("rest arm angle %.1f deg below horizontal", deg(b.armAngle()))
	img := turnaround(b, [][]vec3.T{b.rest, tpose}, 400)
	log.Printf("height %.3f m, %d verts, %d tris", b.height, len(b.rest), len(b.tris))
	return writePNG(filepath.Join(c.out, "preview.png"), img)
}

// turnaround renders each vertex set at yaws 0, 45, 90, 180 in a grid,
// one row per set.
func turnaround(b *body, sets [][]vec3.T, h int) *image.NRGBA {
	yaws := []float64{0, 45, 90, 180}
	w := h * 3 / 4
	sheet := image.NewNRGBA(image.Rect(0, 0, w*len(yaws), h*len(sets)))
	for r, pos := range sets {
		for k, y := range yaws {
			cam := Camera{Yaw: rad(y), Dist: 6, Ht: b.height / 2, F: float64(h) * 6 / (b.height * 1.15), CX: float64(w) / 2, CY: float64(h) / 2}
			v := cam.view()
			ra := newRaster(w, h)
			ra.render(pos, b.tris, &v)
			tile := ra.shade(pos, b.tris, &v, nil, nil)
			draw.Draw(sheet, image.Rect(k*w, r*h, (k+1)*w, (r+1)*h), tile, image.Point{}, draw.Src)
		}
	}
	return sheet
}

// outline draws the boundary of mask m onto img in col.
func outline(img *image.NRGBA, m []uint8, col color.NRGBA) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := y*w + x
			if m[i] == 0 {
				continue
			}
			if x == 0 || y == 0 || x == w-1 || y == h-1 || m[i-1] == 0 || m[i+1] == 0 || m[i-w] == 0 || m[i+w] == 0 {
				img.SetNRGBA(x, y, col)
			}
		}
	}
}
