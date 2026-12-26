package figure

import (
	"image"
	"image/color"

	"github.com/ahmedtd/gogames/lib/clothing"
	fr "github.com/ahmedtd/gogames/lib/figurerender"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	sk "github.com/ahmedtd/gogames/lib/skin"
)

// SkinSliders are the skin colour's settings. They live in a body's
// Values beside the modifiers, under skin/ IDs; the body's gender, age
// and ethnicity come from the macro modifiers.
var SkinSliders = []mh.Modifier{
	{ID: "skin/melanin", Label: "Melanin", Section: "pigment", Kind: mh.KindBipolar, Min: -2.5, Max: 2.5},
	{ID: "skin/hemoglobin", Label: "Blood", Section: "pigment", Kind: mh.KindBipolar, Min: -2, Max: 2},
	{ID: "skin/eumelanin", Label: "Eumelanin fraction", Section: "pigment", Kind: mh.KindUnipolar, Min: 0, Max: 1, Default: sk.DefaultEumelanin},
	{ID: "skin/oxygenation", Label: "Blood oxygenation", Section: "pigment", Kind: mh.KindUnipolar, Min: 0.3, Max: 1, Default: sk.DefaultOxygenation},
	{ID: "skin/variation", Label: "Regional variation", Section: "maps", Kind: mh.KindUnipolar, Min: 0, Max: 2, Default: 1},
	{ID: "skin/detail", Label: "Detail", Section: "maps", Kind: mh.KindUnipolar, Min: 0, Max: 2, Default: 1},
}

func init() {
	for i := range SkinSliders {
		SkinSliders[i].Tab = "Skin"
	}
}

// Tone is what a baked skin texture depends on.
type Tone struct {
	Appearance             sk.Appearance
	Eumelanin, Oxygenation float64
}

// ToneOf is the skin tone of body values v.
func ToneOf(mods *mh.Modifiers, v mh.Values) Tone {
	get := func(id string) float64 {
		for i := range SkinSliders {
			if SkinSliders[i].ID == id {
				return v.Value(&SkinSliders[i])
			}
		}
		panic("no skin slider " + id)
	}
	m := mods.Macro(v)
	return Tone{
		Appearance: sk.Appearance{
			Male: m.Gender, AgeYears: AgeYears(m.Age),
			African: m.African, Asian: m.Asian, Caucasian: m.Caucasian,
			Melanin: get("skin/melanin"), Hemoglobin: get("skin/hemoglobin"),
			Variation: get("skin/variation"), Detail: get("skin/detail"),
		},
		Eumelanin:   get("skin/eumelanin"),
		Oxygenation: get("skin/oxygenation"),
	}
}

// Bake bakes the skin texture of tone t.
func Bake(l *sk.Layers, t Tone) *image.RGBA {
	return l.Bake(t.Appearance, sk.NewLUT(64, t.Eumelanin, t.Oxygenation))
}

// AgeYears maps the Age macro to years, between MakeHuman's anchors.
func AgeYears(a float64) float64 {
	switch {
	case a < 0.1875:
		return 1 + a/0.1875*10
	case a < 0.5:
		return 11 + (a-0.1875)/(0.5-0.1875)*14
	default:
		return 25 + (a-0.5)/0.5*65
	}
}

// SolidSkin is a texture of one colour, linear c, for painting on when
// there is no baked skin.
func SolidSkin(n int, c [4]float32) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	px := color.RGBA{
		uint8(255*fr.LinearToSRGB(float64(c[0])) + 0.5),
		uint8(255*fr.LinearToSRGB(float64(c[1])) + 0.5),
		uint8(255*fr.LinearToSRGB(float64(c[2])) + 0.5),
		255,
	}
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = px.R, px.G, px.B, px.A
	}
	return img
}

// Painted is a skin with body paint laid over it.
type Painted struct {
	Albedo      *image.RGBA // sRGB
	AlbedoMips  []*image.RGBA
	SurfaceMips []*image.RGBA // the paint's coverage and gloss, linear
	Any         bool          // anything is painted
}

// Paint lays the patterns' body paint (clothing.PaintLayer) over base, a
// square sRGB skin texture, and makes the mip chains to upload.
func Paint(base *image.RGBA, patterns []*clothing.Pattern) *Painted {
	n := base.Bounds().Dx()
	l := clothing.NewPaintLayer(n)
	for _, p := range patterns {
		l.Add(p)
	}
	r := &Painted{Albedo: base}
	var surface *image.RGBA
	if r.Any = !l.Empty(); r.Any {
		r.Albedo, surface = l.Composite(base)
	} else {
		surface = image.NewRGBA(image.Rect(0, 0, n, n))
	}
	r.AlbedoMips = fr.MipChain(r.Albedo, true)
	r.SurfaceMips = fr.MipChain(surface, false)
	return r
}
