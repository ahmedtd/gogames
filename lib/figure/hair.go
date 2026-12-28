package figure

import (
	"fmt"
	"image"
	"math"
	"slices"

	fr "github.com/ahmedtd/gogames/lib/figurerender"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// Hair is a hairstyle, eyebrows or eyelashes (docs/hair.md): a MakeHuman
// proxy of cards, its texture made grey for tinting.
type Hair struct {
	// Kind is mh.Hair, mh.Eyebrows or mh.Eyelashes; Name the style.
	Kind, Name string
	Proxy      *mh.Proxy
	// Texture is the proxy's texture, grey: each texel's luminance,
	// scaled so the solid texels average one half (linear), so a tint of
	// twice a colour gives that colour on average. Alpha is the
	// texture's.
	Texture *image.RGBA
	// Curly hair's strands don't run along its texture's v (MakeHuman's
	// "afro" tag): it has no highlight.
	Curly bool
	// Topology draws the proxy with its UVs.
	Topology *Topology
}

// Hair is the vendored proxy of a kind (mh.Hair, mh.Eyebrows or
// mh.Eyelashes) named name, loaded once.
func (a *Assets) Hair(kind, name string) (*Hair, error) {
	key := kind + "/" + name
	a.mu.Lock()
	defer a.mu.Unlock()
	if h, ok := a.hair[key]; ok {
		return h, nil
	}
	h, err := LoadHair(a.dataDir, kind, name)
	if err != nil {
		return nil, err
	}
	a.hair[key] = h
	return h, nil
}

// LoadHair loads the proxy of a kind (mh.Hair, mh.Eyebrows or
// mh.Eyelashes) named name from a MakeHuman data directory, for a caller
// without Assets (Assets.Hair loads each once).
func LoadHair(dataDir, kind, name string) (*Hair, error) {
	p, err := mh.LoadProxy(mh.ProxyPath(dataDir, kind, name))
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", kind, name, err)
	}
	if p.Material.DiffuseTexture == "" {
		return nil, fmt.Errorf("%s %s: no texture", kind, name)
	}
	tex, err := LoadImage(p.Material.DiffuseTexture)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", kind, name, err)
	}
	return &Hair{Kind: kind, Name: name, Proxy: p, Texture: greyHair(tex), Curly: slices.Contains(p.Tags, "afro"), Topology: ProxyTopology(p)}, nil
}

// greyHair is tex made grey (Hair.Texture). Bright texels clip at white,
// so the scale that brings the solid texels' mean to one half is found
// by bisection, over a histogram of their luminance.
func greyHair(tex *image.RGBA) *image.RGBA {
	n := len(tex.Pix) / 4
	lum := make([]float64, n)
	var toLin [256]float64
	for i := range toLin {
		toLin[i] = srgbToLinear(uint8(i))
	}
	const bins = 4096
	var count, total [bins]float64
	var solid float64
	for k := range n {
		px := tex.Pix[4*k : 4*k+3]
		lum[k] = 0.2126*toLin[px[0]] + 0.7152*toLin[px[1]] + 0.0722*toLin[px[2]]
		if tex.Pix[4*k+3] >= 128 {
			b := min(int(lum[k]*bins), bins-1)
			count[b]++
			total[b] += lum[k]
			solid++
		}
	}
	mean := func(scale float64) float64 {
		var sum float64
		for b := range bins {
			if count[b] > 0 {
				sum += count[b] * min(scale*total[b]/count[b], 1)
			}
		}
		return sum / solid
	}
	scale := 1.0
	if solid > 0 && mean(1e6) > 0.5 {
		lo, hi := 0.0, 1e6
		for range 60 {
			scale = (lo + hi) / 2
			if mean(scale) < 0.5 {
				lo = scale
			} else {
				hi = scale
			}
		}
	}
	// Encoding by a table fine enough for the darkest levels.
	const steps = 1 << 14
	var enc [steps + 1]uint8
	for i := range enc {
		enc[i] = linearToSRGB(float64(i) / steps)
	}
	out := image.NewRGBA(tex.Rect)
	for k := range n {
		g := enc[int(min(scale*lum[k], 1)*steps+0.5)]
		out.Pix[4*k], out.Pix[4*k+1], out.Pix[4*k+2], out.Pix[4*k+3] = g, g, g, tex.Pix[4*k+3]
	}
	return out
}

func srgbToLinear(c uint8) float64 {
	x := float64(c) / 255
	if x <= 0.04045 {
		return x / 12.92
	}
	return math.Pow((x+0.055)/1.055, 2.4)
}

func linearToSRGB(x float64) uint8 {
	if x <= 0.0031308 {
		x *= 12.92
	} else {
		x = 1.055*math.Pow(x, 1/2.4) - 0.055
	}
	return uint8(math.Round(min(max(x, 0), 1) * 255))
}

// HairColor is the linear albedo of hair of the given melanin
// concentrations: eumelanin (brown to black) and pheomelanin (red to
// yellow), each absorbing as d'Eon et al. ("An Energy-Conserving Hair
// Reflectance Model", 2011) have them. Light seen from a head of hair
// has crossed a few fibres (hairPath), which deepens the colour, and a
// little is reflected off their surfaces uncoloured (hairFloor). Black
// hair has about 8 of eumelanin, brown 2.4, blonde 0.3; red almost no
// eumelanin and about 3 of pheomelanin; grey or white almost none.
func HairColor(eumelanin, pheomelanin float64) [3]float64 {
	eu := [3]float64{0.419, 0.697, 1.37}
	ph := [3]float64{0.187, 0.4, 1.05}
	var c [3]float64
	for i := range c {
		c[i] = hairFloor + (hairWhite-hairFloor)*math.Exp(-hairPath*(eumelanin*eu[i]+pheomelanin*ph[i]))
	}
	return c
}

// hairPath is how many fibres' widths light crosses in hair, hairFloor
// the albedo of the fibres' surface reflection alone and hairWhite that
// of hair with no melanin.
const hairPath, hairFloor, hairWhite = 2, 0.02, 0.75

// Hair colours, as HairColor makes them.
var (
	BlackHair     = HairColor(8, 0)
	DarkBrownHair = HairColor(4, 0.2)
	BrownHair     = HairColor(2.4, 0)
	BlondeHair    = HairColor(0.3, 0.35)
	RedHair       = HairColor(0.05, 3.2)
	GreyHair      = HairColor(0.04, 0.01)
)

// Eyebrows and eyelashes are darker than the hair's colour: their hairs
// are coarser and denser.
const (
	eyebrowShade = 0.6
	eyelashShade = 0.25
)

// Material is the hair's material in a linear colour: HairMaterial with
// its texture, shaded for its kind (eyebrows and eyelashes darker, and
// casting no shadow).
func (h *Hair) Material(color [3]float64) fr.Material {
	shade := 1.0
	switch h.Kind {
	case mh.Eyebrows:
		shade = eyebrowShade
	case mh.Eyelashes:
		shade = eyelashShade
	}
	mat := HairMaterial(color, shade, h.Curly)
	mat.Texture = h.Texture
	// Their shadows on the face, ray traced, are as dark as a point
	// light makes them; a real scene's ambient light washes them out.
	mat.NoShadow = h.Kind != mh.Hair
	return mat
}

// HairMaterial shades hair cards of a linear colour, shaded by shade
// (1 for a hairstyle, less for eyebrows and eyelashes): solid where the
// texture's alpha is high, with a blended fringe below it, and a
// highlight across the strands (none for curly hair).
func HairMaterial(color [3]float64, shade float64, curly bool) fr.Material {
	// The grey texture averages one half.
	t := func(i int) float32 { return float32(2 * shade * color[i]) }
	mat := fr.Material{
		Tint:        [4]float32{t(0), t(1), t(2), 1},
		AlphaCutoff: 0.6, Fringe: 0.08,
		Grain: fr.GrainHair, Wrap: 0.3, Spec: 0.12, Shininess: 60, HairShift: 0.1,
	}
	if curly {
		// No highlight: the strands' direction is the texture's v only
		// along short runs, and a highlight across them lands in
		// patches that follow the cards.
		mat.Spec, mat.HairShift = 0, 0
	}
	return mat
}
