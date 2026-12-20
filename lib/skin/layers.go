package skin

import (
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
)

// Layers are the regional skin maps made by tools/skinlayers, in the
// MakeHuman base mesh's UV layout, and the default pigments per ethnicity.
//
// Each map texel holds, relative to the person's overall pigmentation,
// the log melanin ratio (R = 0.5 + logM/4), the log hemoglobin ratio
// (G = 0.5 + logH/4) and a high-passed log brightness detail
// (B = 0.5 + detail/2). There is one map per gender and age group.
type Layers struct {
	N           int
	maps        map[string]*image.NRGBA
	Ethnicities map[string]Pigments
}

// Pigments are default concentrations, as in defaults.json.
type Pigments struct {
	Melanin    float64 `json:"melanin"`
	Hemoglobin float64 `json:"hemoglobin"`
}

// Groups of the layer maps, and the ages, in years, they stand for.
var (
	layerGenders = []string{"female", "male"}
	layerAges    = []string{"young", "middleage", "old"}
	layerYears   = []float64{25, 50, 80}
)

// LayersDir is where the layer maps live in a MakeHuman data directory.
func LayersDir(dataDir string) string { return filepath.Join(dataDir, "skinlayers") }

// LoadLayers loads the layer maps from dir.
func LoadLayers(dir string) (*Layers, error) {
	l := &Layers{maps: map[string]*image.NRGBA{}}
	js, err := os.ReadFile(filepath.Join(dir, "defaults.json"))
	if err != nil {
		return nil, err
	}
	var d struct {
		Ethnicities map[string]Pigments `json:"ethnicities"`
	}
	if err := json.Unmarshal(js, &d); err != nil {
		return nil, fmt.Errorf("defaults.json: %w", err)
	}
	l.Ethnicities = d.Ethnicities
	for _, g := range layerGenders {
		for _, a := range layerAges {
			key := g + "_" + a
			img, err := loadNRGBA(filepath.Join(dir, key+".png"))
			if err != nil {
				return nil, err
			}
			b := img.Bounds()
			if b.Dx() != b.Dy() || (l.N != 0 && b.Dx() != l.N) {
				return nil, fmt.Errorf("%s: size %v, want square and all the same", key, b.Size())
			}
			l.N = b.Dx()
			l.maps[key] = img
		}
	}
	return l, nil
}

func loadNRGBA(path string) (*image.NRGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if n, ok := img.(*image.NRGBA); ok {
		return n, nil
	}
	n := image.NewNRGBA(img.Bounds())
	draw.Draw(n, n.Bounds(), img, img.Bounds().Min, draw.Src)
	return n, nil
}

// Appearance chooses a skin.
type Appearance struct {
	// Male is the male fraction, 0 to 1; AgeYears picks and blends the
	// age groups' maps.
	Male, AgeYears float64
	// African, Asian and Caucasian weight the ethnic default pigments.
	African, Asian, Caucasian float64
	// Melanin and Hemoglobin scale the defaults by exp(x): 0 keeps them.
	Melanin, Hemoglobin float64
	// Variation scales the regional maps (0: uniform colour, 1: as
	// derived); Detail scales the brightness detail likewise.
	Variation, Detail float64
}

// DefaultAppearance is an average adult with the maps as derived.
func DefaultAppearance() Appearance {
	return Appearance{AgeYears: 25, Caucasian: 1, Variation: 1, Detail: 1}
}

// Pigments returns the overall melanin and hemoglobin concentrations of a.
func (l *Layers) Pigments(a Appearance) (melanin, hemoglobin float64) {
	w := map[string]float64{"african": a.African, "asian": a.Asian, "caucasian": a.Caucasian}
	var lm, lh, sum float64
	for eth, x := range w {
		p, ok := l.Ethnicities[eth]
		if !ok || x <= 0 {
			continue
		}
		lm += x * math.Log(p.Melanin)
		lh += x * math.Log(p.Hemoglobin)
		sum += x
	}
	if sum == 0 {
		return 0.03, 0.02
	}
	return math.Exp(lm/sum + a.Melanin), math.Exp(lh/sum + a.Hemoglobin)
}

// weights returns the blend weight of each layer map for a.
func (l *Layers) weights(a Appearance) map[string]float64 {
	m := min(max(a.Male, 0), 1)
	ages := make([]float64, len(layerAges))
	switch y := a.AgeYears; {
	case y <= layerYears[0]:
		ages[0] = 1
	case y >= layerYears[len(layerYears)-1]:
		ages[len(ages)-1] = 1
	default:
		for i := 0; i+1 < len(layerYears); i++ {
			if y <= layerYears[i+1] {
				t := (y - layerYears[i]) / (layerYears[i+1] - layerYears[i])
				ages[i], ages[i+1] = 1-t, t
				break
			}
		}
	}
	w := map[string]float64{}
	for gi, g := range layerGenders {
		gw := 1 - m
		if gi == 1 {
			gw = m
		}
		for ai, ag := range layerAges {
			if x := gw * ages[ai]; x > 0 {
				w[g+"_"+ag] = x
			}
		}
	}
	return w
}

// Bake renders the skin albedo for a as an 8-bit sRGB texture in the base
// mesh's UV layout. lut fixes the eumelanin and oxygenation fractions;
// NewLUT(64, ...) is plenty.
func (l *Layers) Bake(a Appearance, lut *LUT) *image.RGBA {
	n := l.N
	out := image.NewRGBA(image.Rect(0, 0, n, n))
	mel, hem := l.Pigments(a)
	u0, v0 := MelaninCoord(mel), HemoglobinCoord(hem)
	type src struct {
		pix []uint8
		w   float64
	}
	var srcs []src
	for k, w := range l.weights(a) {
		srcs = append(srcs, src{l.maps[k].Pix, w})
	}
	// Bilinear in linear light.
	ln := lut.N
	sample := func(u, v float64) [3]float64 {
		x := min(max(u, 0), 1) * float64(ln-1)
		y := min(max(v, 0), 1) * float64(ln-1)
		x0, y0 := min(int(x), ln-2), min(int(y), ln-2)
		fx, fy := x-float64(x0), y-float64(y0)
		var c [3]float64
		for _, t := range [4]struct {
			dx, dy int
			w      float64
		}{{0, 0, (1 - fx) * (1 - fy)}, {1, 0, fx * (1 - fy)}, {0, 1, (1 - fx) * fy}, {1, 1, fx * fy}} {
			p := lut.RGB[(y0+t.dy)*ln+x0+t.dx]
			for k := range 3 {
				c[k] += t.w * p[k]
			}
		}
		return c
	}
	var enc8 [4097]uint8
	for i := range enc8 {
		enc8[i] = uint8(math.Round(255 * EncodeSRGB(float64(i)/4096)))
	}
	for i := range n * n {
		var r, g, b float64
		for _, s := range srcs {
			r += s.w * float64(s.pix[4*i])
			g += s.w * float64(s.pix[4*i+1])
			b += s.w * float64(s.pix[4*i+2])
		}
		logM := (r/255 - 0.5) * 4 * a.Variation
		logH := (g/255 - 0.5) * 4 * a.Variation
		detail := (b/255 - 0.5) * 2 * a.Detail
		c := sample(u0+logM/MelaninLogRange, v0+logH/HemoglobinLogRange)
		k := math.Exp(detail)
		for ch := range 3 {
			out.Pix[4*i+ch] = enc8[int(math.Round(4096*min(max(c[ch]*k, 0), 1)))]
		}
		out.Pix[4*i+3] = 255
	}
	return out
}
