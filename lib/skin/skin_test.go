package skin

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAlbedo(t *testing.T) {
	lum := func(c [3]float64) float64 { return 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2] }
	prev := 2.0
	for _, m := range []float64{0.005, 0.03, 0.1, 0.2, 0.4} {
		c := Albedo(Params{Melanin: m, Eumelanin: DefaultEumelanin, Hemoglobin: 0.02, Oxygenation: DefaultOxygenation})
		y := lum(c)
		t.Logf("melanin %.3f: linear %.3f %.3f %.3f, sRGB8 %v", m, c[0], c[1], c[2], srgb8(c))
		for k := range 3 {
			if c[k] < 0 || c[k] > 1 {
				t.Errorf("melanin %v: channel %d out of range: %v", m, k, c[k])
			}
		}
		if y >= prev {
			t.Errorf("melanin %v: luminance %v did not drop below %v", m, y, prev)
		}
		prev = y
		// Skin is redder than it is blue at every melanin level.
		if !(c[0] > c[1] && c[1] > c[2]) {
			t.Errorf("melanin %v: want r > g > b, got %v", m, c)
		}
	}
	// Fair skin lands near measured CIELAB values (about 68, 9, 17).
	fair := Albedo(Params{Melanin: 0.03, Eumelanin: DefaultEumelanin, Hemoglobin: 0.02, Oxygenation: DefaultOxygenation})
	if l, a, b := lab(fair); l < 63 || l > 73 || a < 6 || a > 13 || b < 13 || b > 21 {
		t.Errorf("fair skin: Lab %.1f %.1f %.1f, want about 68 9 17", l, a, b)
	}
	// More blood reddens: CIELAB a* rises.
	_, palea, _ := lab(Albedo(Params{Melanin: 0.03, Eumelanin: DefaultEumelanin, Hemoglobin: 0.005, Oxygenation: DefaultOxygenation}))
	_, flusha, _ := lab(Albedo(Params{Melanin: 0.03, Eumelanin: DefaultEumelanin, Hemoglobin: 0.05, Oxygenation: DefaultOxygenation}))
	if flusha < palea+3 {
		t.Errorf("hemoglobin did not redden: a* %.1f pale, %.1f flushed", palea, flusha)
	}
}

// lab converts linear sRGB to CIELAB (D65).
func lab(c [3]float64) (l, a, b float64) {
	x := 0.4124*c[0] + 0.3576*c[1] + 0.1805*c[2]
	y := 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2]
	z := 0.0193*c[0] + 0.1192*c[1] + 0.9505*c[2]
	f := func(t float64) float64 {
		if t > 216.0/24389 {
			return math.Cbrt(t)
		}
		return 841.0/108*t + 4.0/29
	}
	fx, fy, fz := f(x/0.9505), f(y), f(z/1.089)
	return 116*fy - 16, 500 * (fx - fy), 200 * (fy - fz)
}

func srgb8(c [3]float64) [3]uint8 {
	var o [3]uint8
	for k := range 3 {
		o[k] = uint8(255*EncodeSRGB(min(max(c[k], 0), 1)) + 0.5)
	}
	return o
}

// TestSwatch writes the LUT as an image to $SKIN_SWATCH, for looking at.
func TestSwatch(t *testing.T) {
	path := os.Getenv("SKIN_SWATCH")
	if path == "" {
		t.Skip("SKIN_SWATCH not set")
	}
	const n, cell = 16, 24
	img := image.NewRGBA(image.Rect(0, 0, n*cell, n*cell))
	l := NewLUT(n, DefaultEumelanin, DefaultOxygenation)
	for j := range n {
		for i := range n {
			c := srgb8(l.RGB[j*n+i])
			for y := range cell {
				for x := range cell {
					// Melanin rightwards, hemoglobin downwards.
					img.Set(i*cell+x, j*cell+y, color.RGBA{c[0], c[1], c[2], 255})
				}
			}
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestInvert(t *testing.T) {
	inv := NewInverter(NewLUT(64, DefaultEumelanin, DefaultOxygenation))
	for _, p := range [][2]float64{{0.01, 0.01}, {0.03, 0.02}, {0.1, 0.03}, {0.25, 0.01}} {
		c := Albedo(Params{Melanin: p[0], Eumelanin: DefaultEumelanin, Hemoglobin: p[1], Oxygenation: DefaultOxygenation})
		// Shade it: the inversion should put the shading in k.
		for k := range 3 {
			c[k] *= 0.8
		}
		r := inv.Invert(c)
		m, h := MelaninAt(r.U), HemoglobinAt(r.V)
		t.Logf("melanin %.3f hemoglobin %.3f -> %.3f %.3f, k %.2f", p[0], p[1], m, h, math.Exp(r.LogK))
		if math.Abs(math.Log(m/p[0])) > 0.15 || math.Abs(math.Log(h/p[1])) > 0.25 {
			t.Errorf("inverted %v to (%.3f, %.3f)", p, m, h)
		}
	}
}

// TestBake bakes the default appearance from the repo's layer maps, and
// writes it to $SKIN_BAKE if set.
func TestBake(t *testing.T) {
	dir := filepath.Join("..", "..", "data", "third_party", "makehuman", "data", "skinlayers")
	l, err := LoadLayers(dir)
	if err != nil {
		t.Skipf("no layer maps (are the Git LFS files fetched?): %v", err)
	}
	lut := NewLUT(64, DefaultEumelanin, DefaultOxygenation)
	for _, a := range []Appearance{DefaultAppearance(), {Male: 1, AgeYears: 60, African: 1, Variation: 1, Detail: 1}} {
		start := time.Now()
		img := l.Bake(a, lut)
		t.Logf("%+v: %v", a, time.Since(start))
		if path := os.Getenv("SKIN_BAKE"); path != "" {
			f, err := os.Create(fmt.Sprintf("%s-%v.png", path, a.Male))
			if err != nil {
				t.Fatal(err)
			}
			png.Encode(f, img)
			f.Close()
		}
	}
}
