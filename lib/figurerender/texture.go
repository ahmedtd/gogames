package figurerender

import (
	"image"
	"image/draw"
	"math"
)

// mipLevels is the length of a full mip chain for size.
func mipLevels(size image.Point) int {
	n := 1
	for w, h := size.X, size.Y; w > 1 || h > 1; w, h = max(1, w/2), max(1, h/2) {
		n++
	}
	return n
}

// MipChain returns img and its successive 2x box-filtered reductions
// down to 1x1, for UpdateTexture (srgb) and UpdateSurface (linear).
// Filtering of an sRGB image happens in linear light, as the GPU will
// sample it.
func MipChain(img *image.RGBA, srgb bool) []*image.RGBA {
	b := img.Bounds()
	base := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(base, base.Bounds(), img, b.Min, draw.Src)
	var toLin [256]float64
	for i := range toLin {
		toLin[i] = float64(i) / 255
		if srgb {
			toLin[i] = SRGBToLinear(toLin[i])
		}
	}
	// Encoding goes through a table fine enough that the darkest sRGB
	// steps (about 1/3300 linear) stay apart.
	const encN = 1 << 14
	var encT [encN + 1]uint8
	for i := range encT {
		c := float64(i) / encN
		if srgb {
			c = LinearToSRGB(c)
		}
		encT[i] = uint8(math.Round(255 * c))
	}
	levels := []*image.RGBA{base}
	for cur := base; cur.Bounds().Dx() > 1 || cur.Bounds().Dy() > 1; {
		w, h := max(1, cur.Bounds().Dx()/2), max(1, cur.Bounds().Dy()/2)
		next := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				var acc [4]float64
				for dy := range 2 {
					for dx := range 2 {
						sx, sy := min(2*x+dx, cur.Bounds().Dx()-1), min(2*y+dy, cur.Bounds().Dy()-1)
						p := cur.Pix[sy*cur.Stride+4*sx:]
						for c := range 3 {
							acc[c] += toLin[p[c]]
						}
						acc[3] += float64(p[3]) / 255
					}
				}
				q := next.Pix[y*next.Stride+4*x:]
				for c := range 3 {
					q[c] = encT[int(acc[c]/4*encN+0.5)]
				}
				q[3] = uint8(math.Round(255 * acc[3] / 4))
			}
		}
		levels = append(levels, next)
		cur = next
	}
	return levels
}

// SRGBToLinear decodes an sRGB component in [0, 1].
func SRGBToLinear(c float64) float64 {
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

// LinearToSRGB encodes a linear component in [0, 1] as sRGB.
func LinearToSRGB(c float64) float64 {
	if c <= 0.0031308 {
		return 12.92 * c
	}
	return 1.055*math.Pow(c, 1/2.4) - 0.055
}
