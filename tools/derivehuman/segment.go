package main

import (
	"image"
	"image/color"
	"log"
	"path/filepath"
)

// runSegment writes a contact sheet per photo set showing the subject mask
// (background darkened) and the ignored hair (blue).
func runSegment(c *common) error {
	subjects, err := listSubjects(c.photos, c.subjects)
	if err != nil {
		return err
	}
	for _, s := range subjects {
		for _, set := range s.Sets {
			frames, err := loadFrames(filepath.Join(c.photos, set), filepath.Join(c.out, "cache", set), c.res, nil)
			if err != nil {
				return err
			}
			if err := writePNG(filepath.Join(c.out, "masks-"+set+".png"), maskSheet(frames, nil, 8)); err != nil {
				return err
			}
			log.Printf("%s: %d frames", set, len(frames))
		}
	}
	return nil
}

// maskSheet tiles the frames with their masks tinted, and outlines a model
// silhouette per frame if models is not nil.
func maskSheet(frames []*Frame, models [][]uint8, cols int) *image.NRGBA {
	cw, ch := 0, 0
	for _, f := range frames {
		cw, ch = max(cw, f.W), max(ch, f.H)
	}
	cols = min(cols, len(frames))
	rows := (len(frames) + cols - 1) / cols
	sheet := image.NewNRGBA(image.Rect(0, 0, cols*cw, rows*ch))
	for i, f := range frames {
		ox, oy := (i%cols)*cw, (i/cols)*ch
		for y := 0; y < f.H; y++ {
			for x := 0; x < f.W; x++ {
				j := y*f.W + x
				c := f.Color.NRGBAAt(x, y)
				if f.Mask[j] == 0 {
					c = color.NRGBA{c.R / 3, c.G / 3, c.B / 3, 255}
				} else if f.Hair[j] {
					c = color.NRGBA{c.R / 2, c.G / 2, 200, 255}
				}
				if models != nil && models[i] != nil {
					m := models[i]
					if m[j] == 1 && (x == 0 || y == 0 || x == f.W-1 || y == f.H-1 ||
						m[j-1] == 0 || m[j+1] == 0 || m[j-f.W] == 0 || m[j+f.W] == 0) {
						c = color.NRGBA{0, 255, 80, 255}
					}
				}
				sheet.SetNRGBA(ox+x, oy+y, c)
			}
		}
	}
	return sheet
}
