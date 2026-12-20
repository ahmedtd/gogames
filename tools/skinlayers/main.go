// Command skinlayers derives parametric skin layer maps from MakeHuman's
// stock skin textures.
//
// Each stock diffuse texture is inverted texel by texel through the
// spectral skin model (lib/skin) into melanin and hemoglobin concentrations
// and a leftover brightness. A texture is then summarized as its median
// concentrations (how dark and how ruddy that person is overall) plus three
// maps relative to those medians:
//
//   - log melanin ratio: freckling, darker knuckles, paler palms;
//   - log hemoglobin ratio: flushed cheeks, lips, knees;
//   - detail: high-passed log brightness (pores, creases, stubble).
//
// Maps are averaged over the ethnicities for each gender and age, so that
// what is left describes anatomy rather than one person's colouring; the
// medians, per ethnicity, become the default concentrations that the
// ethnicity sliders blend between.
//
// Output is one RGBA PNG per gender and age, in the base mesh's UV layout:
// R = 0.5 + logM/4, G = 0.5 + logH/4, B = 0.5 + detail/2, A = body mask;
// and defaults.json with the medians.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/gogames/lib/skin"
)

var (
	ages    = []string{"young", "middleage", "old"}
	genders = []string{"female", "male"}
	ethnics = []string{"african", "asian", "caucasian"}
)

func main() {
	home, _ := os.UserHomeDir()
	skinsDir := flag.String("skins", filepath.Join(home, "project/makehuman-assets/extracted/skins"), "directory of MakeHuman system skins")
	dataDir := flag.String("data", "", "MakeHuman data directory (default: found above the working directory)")
	out := flag.String("out", "", "output directory (default: <data>/skinlayers)")
	size := flag.Int("size", 1024, "output map size")
	lutN := flag.Int("lut", 96, "inversion LUT resolution")
	sigma := flag.Float64("sigma", 16, "detail high-pass Gaussian sigma, in output texels")
	flag.Parse()

	if *dataDir == "" {
		d, err := makehuman.FindDataDir()
		if err != nil {
			log.Fatal(err)
		}
		*dataDir = d
	}
	if *out == "" {
		*out = filepath.Join(*dataDir, "skinlayers")
	}
	base, err := makehuman.LoadBase(*dataDir)
	if err != nil {
		log.Fatal(err)
	}
	n := *size
	mask := uvMask(base, n)
	lut := skin.NewLUT(*lutN, skin.DefaultEumelanin, skin.DefaultOxygenation)
	inv := skin.NewInverter(lut)

	type layers struct{ m, h, d []float64 }
	group := map[string][]layers{}
	defaults := Defaults{Skins: map[string]Pigments{}, Ethnicities: map[string]Pigments{}}
	for _, age := range ages {
		for _, eth := range ethnics {
			for _, gen := range genders {
				for _, suffix := range []string{"", "2"} {
					name := age + "_" + eth + "_" + gen + suffix
					dir := filepath.Join(*skinsDir, name)
					if _, err := os.Stat(dir); err != nil {
						if suffix == "" {
							log.Fatalf("missing skin %s", name)
						}
						continue
					}
					img, err := loadDiffuse(dir)
					if err != nil {
						log.Fatalf("%s: %v", name, err)
					}
					lin := downsample(img, n)
					u, v, k, clip := invert(inv, lin, mask, n)
					mu, mv := median(u, mask), median(v, mask)
					var med [3]float64
					for ch := range 3 {
						c := make([]float64, len(lin))
						for i := range lin {
							c[i] = lin[i][ch]
						}
						med[ch] = median(c, mask)
					}
					p := Pigments{
						Melanin:    fitMelanin(med, defaultHemoglobin),
						Hemoglobin: defaultHemoglobin,
						Color:      [3]uint8{srgb8(med[0]), srgb8(med[1]), srgb8(med[2])},
					}
					defaults.Skins[name] = p
					log.Printf("%-26s median %v: melanin %.4f; chroma inversion melanin %.4f hemoglobin %.4f, %.1f%% at LUT edges",
						name, p.Color, p.Melanin, skin.MelaninAt(mu), skin.HemoglobinAt(mv), 100*clip)
					l := layers{m: make([]float64, n*n), h: make([]float64, n*n)}
					for i := range mask {
						if mask[i] {
							l.m[i] = (u[i] - mu) * skin.MelaninLogRange
							l.h[i] = (v[i] - mv) * skin.HemoglobinLogRange
						}
					}
					blur := blurMasked(k, mask, n, *sigma)
					l.d = make([]float64, n*n)
					for i := range mask {
						if mask[i] {
							l.d[i] = k[i] - blur[i]
						}
					}
					group[gen+"_"+age] = append(group[gen+"_"+age], l)
				}
			}
		}
	}
	// Per-ethnicity defaults: geometric means over ages and genders.
	for _, eth := range ethnics {
		var lm float64
		var c int
		for name, p := range defaults.Skins {
			if strings.Split(name, "_")[1] == eth {
				lm += math.Log(p.Melanin)
				c++
			}
		}
		f := float64(c)
		defaults.Ethnicities[eth] = Pigments{Melanin: math.Exp(lm / f), Hemoglobin: defaultHemoglobin}
	}

	if err := os.MkdirAll(*out, 0o755); err != nil {
		log.Fatal(err)
	}
	for _, gen := range genders {
		for _, age := range ages {
			key := gen + "_" + age
			ls := group[key]
			avg := func(get func(layers) []float64) []float64 {
				a := make([]float64, n*n)
				for _, l := range ls {
					for i, x := range get(l) {
						a[i] += x / float64(len(ls))
					}
				}
				return fill(a, mask, n)
			}
			m := avg(func(l layers) []float64 { return l.m })
			h := avg(func(l layers) []float64 { return l.h })
			d := avg(func(l layers) []float64 { return l.d })
			img := image.NewNRGBA(image.Rect(0, 0, n, n))
			for i := range mask {
				a := uint8(0)
				if mask[i] {
					a = 255
				}
				img.Pix[4*i+0] = unorm(0.5 + m[i]/4)
				img.Pix[4*i+1] = unorm(0.5 + h[i]/4)
				img.Pix[4*i+2] = unorm(0.5 + d[i]/2)
				img.Pix[4*i+3] = a
			}
			if err := writePNG(filepath.Join(*out, key+".png"), img); err != nil {
				log.Fatal(err)
			}
		}
	}
	js, _ := json.MarshalIndent(defaults, "", "  ")
	if err := os.WriteFile(filepath.Join(*out, "defaults.json"), append(js, '\n'), 0o644); err != nil {
		log.Fatal(err)
	}
	log.Printf("wrote %s", *out)
}

// Defaults are the median pigments found in the stock skins.
type Defaults struct {
	Skins       map[string]Pigments `json:"skins"`
	Ethnicities map[string]Pigments `json:"ethnicities"`
}

// Pigments are default concentrations.
type Pigments struct {
	Melanin    float64 `json:"melanin"`
	Hemoglobin float64 `json:"hemoglobin"`
	// Color is the median texel colour, sRGB.
	Color [3]uint8 `json:"color,omitzero"`
}

// defaultHemoglobin is a typical dermal blood fraction. The textures do
// not pin it down: their exposure and colour grading confound it with
// melanin, so the defaults hold it fixed and leave redness to the user.
const defaultHemoglobin = 0.02

// fitMelanin finds the melanin concentration whose albedo, at the given
// hemoglobin, best matches a linear colour, brightness included.
func fitMelanin(c [3]float64, hemoglobin float64) float64 {
	var x [3]float64
	for k := range 3 {
		x[k] = math.Log(max(c[k], 1e-4))
	}
	best, bestCost := 0.0, math.Inf(1)
	for i := range 1001 {
		m := skin.MelaninAt(float64(i) / 1000)
		a := skin.Albedo(skin.Params{Melanin: m, Eumelanin: skin.DefaultEumelanin, Hemoglobin: hemoglobin, Oxygenation: skin.DefaultOxygenation})
		var cost float64
		for k := range 3 {
			d := x[k] - math.Log(max(a[k], 1e-4))
			cost += d * d
		}
		if cost < bestCost {
			best, bestCost = m, cost
		}
	}
	return best
}

func srgb8(c float64) uint8 { return unorm(skin.EncodeSRGB(min(max(c, 0), 1))) }

func unorm(x float64) uint8 { return uint8(math.Round(255 * min(max(x, 0), 1))) }

// loadDiffuse loads the diffuse texture named by a skin directory's
// material.
func loadDiffuse(dir string) (image.Image, error) {
	mats, _ := filepath.Glob(filepath.Join(dir, "*.mhmat"))
	if len(mats) != 1 {
		return nil, fmt.Errorf("want one .mhmat, found %d", len(mats))
	}
	mat, err := os.ReadFile(mats[0])
	if err != nil {
		return nil, err
	}
	var tex string
	for _, line := range strings.Split(string(mat), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[0] == "diffuseTexture" {
			tex = f[1]
		}
	}
	if tex == "" {
		return nil, fmt.Errorf("%s: no diffuseTexture", mats[0])
	}
	f, err := os.Open(filepath.Join(dir, tex))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return png.Decode(f)
}

// downsample box-filters img to n x n in linear light.
func downsample(img image.Image, n int) [][3]float64 {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	out := make([][3]float64, n*n)
	cnt := make([]float64, n*n)
	var dec [256]float64
	for i := range dec {
		dec[i] = skin.DecodeSRGB(float64(i) / 255)
	}
	for y := range h {
		oy := y * n / h
		for x := range w {
			ox := x * n / w
			r, g, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			o := oy*n + ox
			out[o][0] += dec[r>>8]
			out[o][1] += dec[g>>8]
			out[o][2] += dec[bl>>8]
			cnt[o]++
		}
	}
	for i := range out {
		for k := range 3 {
			out[i][k] /= max(cnt[i], 1)
		}
	}
	return out
}

// invert returns LUT coordinates and log brightness for each masked
// texel, and the fraction that landed on a LUT edge.
func invert(inv *skin.Inverter, lin [][3]float64, mask []bool, n int) (u, v, k []float64, clip float64) {
	u, v, k = make([]float64, n*n), make([]float64, n*n), make([]float64, n*n)
	// Half the cores: this is a short job, but no need to hog the machine.
	workers := max(runtime.NumCPU()/2, 1)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var clipped, total int
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var c, t int
			for row := w; row < n; row += workers {
				for x := range n {
					i := row*n + x
					if !mask[i] {
						continue
					}
					var q [3]uint8
					for ch := range 3 {
						q[ch] = uint8(math.Round(255 * skin.EncodeSRGB(min(lin[i][ch], 1))))
					}
					r := inv.InvertSRGB8(q)
					u[i], v[i], k[i] = r.U, r.V, r.LogK
					t++
					if r.U == 0 || r.U == 1 || r.V == 0 || r.V == 1 {
						c++
					}
				}
			}
			mu.Lock()
			clipped += c
			total += t
			mu.Unlock()
		}()
	}
	wg.Wait()
	return u, v, k, float64(clipped) / float64(max(total, 1))
}

func median(xs []float64, mask []bool) float64 {
	var s []float64
	for i, x := range xs {
		if mask[i] {
			s = append(s, x)
		}
	}
	slices.Sort(s)
	return s[len(s)/2]
}

// uvMask rasterizes the body's UV triangles into an n x n mask, with image
// row 0 at v = 1.
func uvMask(b *makehuman.Base, n int) []bool {
	mask := make([]bool, n*n)
	_, quvs := b.GroupQuads(makehuman.BodyGroup)
	pt := func(i int32) (float64, float64) {
		uv := b.UVs[i]
		return uv[0] * float64(n), (1 - uv[1]) * float64(n)
	}
	tri := func(a, bb, c int32) {
		ax, ay := pt(a)
		bx, by := pt(bb)
		cx, cy := pt(c)
		area := (bx-ax)*(cy-ay) - (by-ay)*(cx-ax)
		if area == 0 {
			return
		}
		x0, x1 := max(int(math.Floor(min(ax, bx, cx)))-1, 0), min(int(math.Ceil(max(ax, bx, cx)))+1, n-1)
		y0, y1 := max(int(math.Floor(min(ay, by, cy)))-1, 0), min(int(math.Ceil(max(ay, by, cy)))+1, n-1)
		// Conservative: a texel is in if any part of it might be, so
		// that sampling at island edges stays inside skin.
		const pad = 0.75
		edge := func(px, py, x0, y0, x1, y1 float64) float64 {
			l := math.Hypot(x1-x0, y1-y0)
			return ((x1-x0)*(py-y0) - (y1-y0)*(px-x0)) / l * math.Copysign(1, area)
		}
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				px, py := float64(x)+0.5, float64(y)+0.5
				if edge(px, py, ax, ay, bx, by) >= -pad && edge(px, py, bx, by, cx, cy) >= -pad && edge(px, py, cx, cy, ax, ay) >= -pad {
					mask[y*n+x] = true
				}
			}
		}
	}
	for _, q := range quvs {
		tri(q[0], q[1], q[2])
		tri(q[0], q[2], q[3])
	}
	return mask
}

// blurMasked is a Gaussian blur over masked texels only (normalized
// convolution), so that island edges do not bleed in the background.
func blurMasked(x []float64, mask []bool, n int, sigma float64) []float64 {
	r := int(math.Ceil(3 * sigma))
	ker := make([]float64, 2*r+1)
	for i := range ker {
		d := float64(i - r)
		ker[i] = math.Exp(-d * d / (2 * sigma * sigma))
	}
	val, wt := make([]float64, n*n), make([]float64, n*n)
	for i := range mask {
		if mask[i] {
			val[i], wt[i] = x[i], 1
		}
	}
	pass := func(src []float64, horiz bool) []float64 {
		dst := make([]float64, n*n)
		for y := range n {
			for xx := range n {
				var s float64
				for k, w := range ker {
					o := k - r
					sx, sy := xx, y
					if horiz {
						sx += o
					} else {
						sy += o
					}
					if sx < 0 || sy < 0 || sx >= n || sy >= n {
						continue
					}
					s += w * src[sy*n+sx]
				}
				dst[y*n+xx] = s
			}
		}
		return dst
	}
	val = pass(pass(val, true), false)
	wt = pass(pass(wt, true), false)
	for i := range val {
		if wt[i] > 0 {
			val[i] /= wt[i]
		}
	}
	return val
}

// fill extends masked values outwards (push-pull), so that filtering and
// mipmapping near island edges sees plausible values, not zero.
func fill(x []float64, mask []bool, n int) []float64 {
	if n == 1 {
		if !mask[0] {
			return []float64{0}
		}
		return x
	}
	h := n / 2
	cx, cm := make([]float64, h*h), make([]bool, h*h)
	for y := range h {
		for xx := range h {
			var s, c float64
			for _, o := range [4]int{0, 1, n, n + 1} {
				i := 2*y*n + 2*xx + o
				if mask[i] {
					s += x[i]
					c++
				}
			}
			if c > 0 {
				cx[y*h+xx], cm[y*h+xx] = s/c, true
			}
		}
	}
	coarse := fill(cx, cm, h)
	out := make([]float64, n*n)
	for i := range out {
		if mask[i] {
			out[i] = x[i]
		} else {
			out[i] = coarse[(i/n/2)*h+(i%n)/2]
		}
	}
	return out
}

func writePNG(path string, img image.Image) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

