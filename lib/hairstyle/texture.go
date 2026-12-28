package hairstyle

import (
	"image"
	"math"
	"math/rand/v2"
)

// Texture is the cards' texture, n texels square: strands running down
// it (v, root to tip) across its width (u), grey for tinting, as
// figure.HairMaterial wants: the solid texels' luminance averages one
// half (linear), and alpha is each strand's cover, tapering at its tip.
func Texture(n int) *image.RGBA {
	rng := rand.New(rand.NewPCG(1, 2))
	lum := make([]float64, n*n)
	cover := make([]float64, n*n)
	// Strands across a card, each a soft line with its own brightness,
	// width, end and a slow wave.
	strands := n / 8
	for range strands {
		x0 := rng.Float64() * float64(n)
		width := (0.6 + 0.8*rng.Float64()) * float64(n) / float64(strands)
		bright := 0.25 + 0.5*rng.Float64()
		end := 0.8 + 0.2*rng.Float64()
		wave, phase := 0.15*width*rng.Float64(), 2*math.Pi*rng.Float64()
		for y := range n {
			v := (float64(y) + 0.5) / float64(n)
			if v > end {
				continue
			}
			// Tapered over the strand's last fifth.
			taper := min(1, (end-v)/(0.2*end))
			w := width * math.Sqrt(max(taper, 0.05))
			cx := x0 + wave*math.Sin(phase+8*math.Pi*v)
			for dx := -int(w) - 1; dx <= int(w)+1; dx++ {
				x := int(math.Floor(cx)) + dx
				d := math.Abs(float64(x)+0.5-cx) / (w / 2)
				if d >= 1 {
					continue
				}
				a := (1 - d*d) * min(1, 2*taper)
				xi := ((x % n) + n) % n
				i := y*n + xi
				// Over what is there.
				lum[i] = lum[i]*(1-a) + bright*a
				cover[i] = cover[i] + a*(1-cover[i])
			}
		}
	}
	// Scale the solid texels' luminance to average one half.
	var sum float64
	var solid int
	for i, c := range cover {
		if c >= 0.5 {
			sum += lum[i] / max(c, 1e-6) * c
			solid++
		}
	}
	scale := 1.0
	if solid > 0 && sum > 0 {
		scale = 0.5 * float64(solid) / sum
	}
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	for i, c := range cover {
		g := linearToSRGB(min(1, scale*lum[i]/max(c, 1e-6)))
		if c == 0 {
			g = linearToSRGB(0.5)
		}
		img.Pix[4*i], img.Pix[4*i+1], img.Pix[4*i+2] = g, g, g
		img.Pix[4*i+3] = uint8(math.Round(min(c, 1) * 255))
	}
	return img
}

func linearToSRGB(x float64) uint8 {
	if x <= 0.0031308 {
		x *= 12.92
	} else {
		x = 1.055*math.Pow(x, 1/2.4) - 0.055
	}
	return uint8(math.Round(min(max(x, 0), 1) * 255))
}
