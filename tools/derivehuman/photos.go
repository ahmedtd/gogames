package main

import (
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// Frame is one reference photo at working resolution.
type Frame struct {
	Name  string
	W, H  int
	Color *image.NRGBA
	// Mask is 1 on the subject.
	Mask []uint8
	// Hair marks subject pixels that are (dilated) head hair, which the fit
	// ignores: the template is bald.
	Hair []bool
	// SDF is the signed distance (pixels) to the mask boundary, positive
	// outside the subject.
	SDF []float32
	// Top, Bottom are the silhouette's first and last rows.
	Top, Bottom int
	// MidX is the silhouette's mean column over its middle fifth.
	MidX float64
	Area float64
	// HairFrac is the hair fraction of the head band; FaceDX the offset of
	// the skin centroid from the hair centroid there, in head half-widths.
	HairFrac, FaceDX float64
}

// naturalLess orders strings with embedded numbers numerically, so that
// "1 (2).jpg" sorts before "1 (12).jpg".
func naturalLess(a, b string) bool {
	for a != "" && b != "" {
		da, db := unicode.IsDigit(rune(a[0])), unicode.IsDigit(rune(b[0]))
		if da && db {
			i, j := 0, 0
			for i < len(a) && unicode.IsDigit(rune(a[i])) {
				i++
			}
			for j < len(b) && unicode.IsDigit(rune(b[j])) {
				j++
			}
			na, _ := strconv.Atoi(a[:i])
			nb, _ := strconv.Atoi(b[:j])
			if na != nb {
				return na < nb
			}
			a, b = a[i:], b[j:]
			continue
		}
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

// listPhotos returns the JPEGs in dir in capture order.
func listPhotos(dir string) ([]string, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range ents {
		n := strings.ToLower(e.Name())
		if strings.HasSuffix(n, ".jpg") || strings.HasSuffix(n, ".jpeg") {
			names = append(names, e.Name())
		}
	}
	slices.SortFunc(names, func(a, b string) int {
		if naturalLess(a, b) {
			return -1
		}
		if naturalLess(b, a) {
			return 1
		}
		return 0
	})
	return names, nil
}

// loadFrames loads every photo in dir at height workH, caching the
// downscaled images in cacheDir. Decoding is limited to a few at a time:
// the largest photos are 40+ megapixels.
func loadFrames(dir, cacheDir string, workH int, skip map[string]bool) ([]*Frame, error) {
	names, err := listPhotos(dir)
	if err != nil {
		return nil, err
	}
	names = slices.DeleteFunc(names, func(n string) bool { return skip[n] })
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return nil, err
	}
	frames := make([]*Frame, len(names))
	errs := make([]error, len(names))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i, n := range names {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			frames[i], errs[i] = loadFrame(filepath.Join(dir, n), cacheDir, workH)
		}()
	}
	wg.Wait()
	for _, e := range errs {
		if e != nil {
			return nil, e
		}
	}
	return frames, nil
}

func loadFrame(path, cacheDir string, workH int) (*Frame, error) {
	name := filepath.Base(path)
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	cachePath := filepath.Join(cacheDir, fmt.Sprintf("%s-%d.png", stem, workH))
	var small *image.NRGBA
	if img, err := readPNG(cachePath); err == nil {
		small = toNRGBA(img)
	} else {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		img, err := jpeg.Decode(f)
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		small = downscale(img, workH)
		if err := writePNG(cachePath, small); err != nil {
			return nil, err
		}
	}
	fr := &Frame{Name: name, W: small.Rect.Dx(), H: small.Rect.Dy(), Color: small}
	fr.Mask = segment(small)
	fr.analyze()
	return fr, nil
}

// analyze fills in the frame's derived fields from its mask.
func (f *Frame) analyze() {
	f.Hair = hairMask(f)
	f.SDF = signedDistance(f.Mask, f.W, f.H)
	f.Top, f.Bottom = f.H, 0
	f.Area = 0
	for y := 0; y < f.H; y++ {
		for x := 0; x < f.W; x++ {
			if f.Mask[y*f.W+x] == 1 {
				f.Area++
				f.Top, f.Bottom = min(f.Top, y), max(f.Bottom, y)
			}
		}
	}
	var sx, n float64
	h := f.Bottom - f.Top
	for y := f.Top + h*2/5; y < f.Top+h*3/5; y++ {
		for x := 0; x < f.W; x++ {
			if f.Mask[y*f.W+x] == 1 {
				sx += float64(x)
				n++
			}
		}
	}
	f.MidX = sx / max(n, 1)
	f.headCue()
}

// headCue measures which way the head faces from the split between hair and
// skin in the top of the silhouette: the face is skin and the back of the
// head is hair.
func (f *Frame) headCue() {
	band := f.Top + (f.Bottom-f.Top)*11/100
	var nh, ns, xh, xs float64
	x0, x1 := f.W, 0
	for y := f.Top; y < band; y++ {
		for x := 0; x < f.W; x++ {
			i := y*f.W + x
			if f.Mask[i] == 0 {
				continue
			}
			x0, x1 = min(x0, x), max(x1, x)
			if f.Hair[i] {
				nh++
				xh += float64(x)
			} else {
				ns++
				xs += float64(x)
			}
		}
	}
	if nh+ns == 0 {
		return
	}
	f.HairFrac = nh / (nh + ns)
	if nh > 0 && ns > 0 && x1 > x0 {
		f.FaceDX = (xs/ns - xh/nh) / (float64(x1-x0) / 2)
	}
}

func readPNG(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return png.Decode(f)
}

func writePNG(path string, img image.Image) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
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

func toNRGBA(img image.Image) *image.NRGBA {
	if n, ok := img.(*image.NRGBA); ok && n.Rect.Min == (image.Point{}) {
		return n
	}
	b := img.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			out.Set(x, y, img.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return out
}

// downscale box-filters img to height h.
func downscale(img image.Image, h int) *image.NRGBA {
	b := img.Bounds()
	w := b.Dx() * h / b.Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	ycc, isYCC := img.(*image.YCbCr)
	for y := 0; y < h; y++ {
		y0, y1 := b.Min.Y+y*b.Dy()/h, b.Min.Y+(y+1)*b.Dy()/h
		for x := 0; x < w; x++ {
			x0, x1 := b.Min.X+x*b.Dx()/w, b.Min.X+(x+1)*b.Dx()/w
			var r, g, bl, n uint32
			// Subsample the box (every other pixel) to keep this quick.
			for yy := y0; yy < y1; yy += 2 {
				for xx := x0; xx < x1; xx += 2 {
					var c color.RGBA
					if isYCC {
						yi, ci := ycc.YOffset(xx, yy), ycc.COffset(xx, yy)
						rr, gg, bb := color.YCbCrToRGB(ycc.Y[yi], ycc.Cb[ci], ycc.Cr[ci])
						c = color.RGBA{rr, gg, bb, 255}
					} else {
						c = color.RGBAModel.Convert(img.At(xx, yy)).(color.RGBA)
					}
					r += uint32(c.R)
					g += uint32(c.G)
					bl += uint32(c.B)
					n++
				}
			}
			n = max(n, 1)
			out.SetNRGBA(x, y, color.NRGBA{uint8(r / n), uint8(g / n), uint8(bl / n), 255})
		}
	}
	return out
}

// segment separates the subject from a neutral grey studio backdrop and white
// turntable. Skin and hair are warm (red well above blue); the backdrop,
// turntable, shadows and watermark are neutral or slightly blue. The warmth
// threshold adapts to the backdrop, sampled along the edges of the upper half
// of the frame, so cool light on a blue-grey backdrop still separates.
func segment(img *image.NRGBA) []uint8 {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	warmAt := func(x, y int) float32 {
		c := img.NRGBAAt(x, y)
		r, b := float32(c.R), float32(c.B)
		return (r - b) / max(r, 1)
	}
	var bg []float32
	for y := 0; y < h/2; y++ {
		for x := 0; x < 8 && x < w; x++ {
			bg = append(bg, warmAt(x, y), warmAt(w-1-x, y))
		}
	}
	for y := 0; y < 6 && y < h; y++ {
		for x := 0; x < w; x++ {
			bg = append(bg, warmAt(x, y))
		}
	}
	slices.Sort(bg)
	thresh := min(0.11, bg[len(bg)*95/100]+0.14)
	var lums []float64
	for y := 0; y < h/2; y++ {
		for x := 0; x < 8 && x < w; x++ {
			lums = append(lums, lum(img, x, y), lum(img, w-1-x, y))
		}
	}
	slices.Sort(lums)
	bgLum := lums[len(lums)/2]
	m := make([]uint8, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := img.NRGBAAt(x, y)
			if warmAt(x, y) > thresh && c.R > 25 {
				m[y*w+x] = 1
			}
		}
	}
	m = morph(m, w, h, 1, false) // open: drop specks
	m = morph(m, w, h, 1, true)
	m = morph(m, w, h, 2, true) // close: bridge small gaps
	m = morph(m, w, h, 2, false)
	m = largestComponent(m, w, h)
	growHighlights(img, m, bgLum, bg[len(bg)/2])
	fillHoles(m, w, h, func(comp []int) bool {
		// Fill an enclosed region of any size unless it looks like the
		// backdrop: cool light can make highlighted skin fail the warmth
		// test over large patches.
		var sum float64
		for _, p := range comp {
			sum += lum(img, p%w, p/w)
		}
		return math.Abs(sum/float64(len(comp))-bgLum) > 30
	})
	return m
}

// growHighlights extends the subject mask into brightly lit skin that is too
// pale to pass the warmth test: a flood fill from the mask through pixels
// well above the backdrop's brightness and at least slightly warmer than it.
// The bottom of the silhouette is left alone, where a white turntable would
// otherwise join on at the feet.
func growHighlights(img *image.NRGBA, m []uint8, bgLum float64, bgWarm float32) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	top, bottom := h, 0
	for i, v := range m {
		if v == 1 {
			top, bottom = min(top, i/w), max(bottom, i/w)
		}
	}
	if bottom <= top {
		return
	}
	limit := top + (bottom-top)*85/100
	ok := func(x, y int) bool {
		if y >= limit {
			return false
		}
		c := img.NRGBAAt(x, y)
		r, b := float32(c.R), float32(c.B)
		return lum(img, x, y) > bgLum+40 && (r-b)/max(r, 1) > bgWarm+0.03
	}
	var stack []int
	for i, v := range m {
		if v == 1 {
			stack = append(stack, i)
		}
	}
	for len(stack) > 0 {
		p := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		x, y := p%w, p/w
		for _, q := range [4][2]int{{x - 1, y}, {x + 1, y}, {x, y - 1}, {x, y + 1}} {
			if q[0] < 0 || q[1] < 0 || q[0] >= w || q[1] >= h {
				continue
			}
			if j := q[1]*w + q[0]; m[j] == 0 && ok(q[0], q[1]) {
				m[j] = 1
				stack = append(stack, j)
			}
		}
	}
}

func lum(img *image.NRGBA, x, y int) float64 {
	c := img.NRGBAAt(x, y)
	return 0.3*float64(c.R) + 0.59*float64(c.G) + 0.11*float64(c.B)
}

// hairMask marks silhouette pixels that are head hair. Hair is much more
// saturated toward red than skin, so a pixel is a candidate when its warmth
// is well above the frame's median (skin) warmth. Shadowed skin can pass
// that test too, so only candidate regions reaching the top of the
// silhouette are kept: hair, however long, grows from there. The result is
// dilated to cover the hair's soft edge.
func hairMask(f *Frame) []bool {
	var ws []float32
	warm := make([]float32, len(f.Mask))
	top, bottom := f.H, 0
	for i, m := range f.Mask {
		if m == 0 {
			continue
		}
		c := f.Color.Pix[i*4 : i*4+3]
		r, b := float32(c[0]), float32(c[2])
		warm[i] = (r - b) / max(r, 1)
		ws = append(ws, warm[i])
		top, bottom = min(top, i/f.W), max(bottom, i/f.W)
	}
	out := make([]bool, len(f.Mask))
	if len(ws) == 0 {
		return out
	}
	slices.Sort(ws)
	thresh := ws[len(ws)/2] + 0.22
	cand := make([]uint8, len(f.Mask))
	for i, m := range f.Mask {
		if m == 1 && warm[i] > thresh {
			cand[i] = 1
		}
	}
	cand = morph(morph(cand, f.W, f.H, 1, false), f.W, f.H, 1, true)
	headRows := top + (bottom-top)*12/100
	var stack []int
	for i := top * f.W; i < headRows*f.W && i < len(cand); i++ {
		if cand[i] == 1 {
			cand[i] = 2
			stack = append(stack, i)
		}
	}
	for len(stack) > 0 {
		p := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		x, y := p%f.W, p/f.W
		for _, q := range [4][2]int{{x - 1, y}, {x + 1, y}, {x, y - 1}, {x, y + 1}} {
			if q[0] < 0 || q[1] < 0 || q[0] >= f.W || q[1] >= f.H {
				continue
			}
			if j := q[1]*f.W + q[0]; cand[j] == 1 {
				cand[j] = 2
				stack = append(stack, j)
			}
		}
	}
	hair := make([]uint8, len(cand))
	for i, v := range cand {
		if v == 2 {
			hair[i] = 1
		}
	}
	hair = morph(hair, f.W, f.H, 4, true)
	for i, v := range hair {
		out[i] = v == 1
	}
	return out
}

// morph erodes (dilate=false) or dilates m with a square of radius r.
func morph(m []uint8, w, h, r int, dilate bool) []uint8 {
	out := make([]uint8, len(m))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := uint8(1)
			if dilate {
				v = 0
			}
		scan:
			for dy := -r; dy <= r; dy++ {
				for dx := -r; dx <= r; dx++ {
					xx, yy := x+dx, y+dy
					var s uint8
					if xx >= 0 && yy >= 0 && xx < w && yy < h {
						s = m[yy*w+xx]
					}
					if dilate && s == 1 {
						v = 1
						break scan
					}
					if !dilate && s == 0 {
						v = 0
						break scan
					}
				}
			}
			out[y*w+x] = v
		}
	}
	return out
}

func largestComponent(m []uint8, w, h int) []uint8 {
	label := make([]int32, len(m))
	var best, bestSize int32
	next := int32(0)
	var stack []int
	for i := range m {
		if m[i] == 0 || label[i] != 0 {
			continue
		}
		next++
		size := int32(0)
		stack = append(stack[:0], i)
		label[i] = next
		for len(stack) > 0 {
			p := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			size++
			x, y := p%w, p/w
			for _, q := range [4][2]int{{x - 1, y}, {x + 1, y}, {x, y - 1}, {x, y + 1}} {
				if q[0] < 0 || q[1] < 0 || q[0] >= w || q[1] >= h {
					continue
				}
				j := q[1]*w + q[0]
				if m[j] == 1 && label[j] == 0 {
					label[j] = next
					stack = append(stack, j)
				}
			}
		}
		if size > bestSize {
			best, bestSize = next, size
		}
	}
	out := make([]uint8, len(m))
	for i := range m {
		if label[i] == best && best != 0 {
			out[i] = 1
		}
	}
	return out
}

// fillHoles marks as foreground the small background regions not reachable
// from the image border: tattoos, highlights and shadows inside the body.
// Larger enclosed regions are usually real gaps, such as the backdrop seen
// between the legs, and stay background unless fillLarge says otherwise.
func fillHoles(m []uint8, w, h int, fillLarge func(comp []int) bool) {
	var fg int
	for _, v := range m {
		fg += int(v)
	}
	maxHole := fg / 200
	seen := make([]bool, len(m))
	var stack, comp []int
	for start := range m {
		if m[start] == 1 || seen[start] {
			continue
		}
		seen[start] = true
		stack = append(stack[:0], start)
		comp = comp[:0]
		border := false
		for len(stack) > 0 {
			p := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			comp = append(comp, p)
			x, y := p%w, p/w
			if x == 0 || y == 0 || x == w-1 || y == h-1 {
				border = true
			}
			for _, q := range [4][2]int{{x - 1, y}, {x + 1, y}, {x, y - 1}, {x, y + 1}} {
				if q[0] < 0 || q[1] < 0 || q[0] >= w || q[1] >= h {
					continue
				}
				if j := q[1]*w + q[0]; m[j] == 0 && !seen[j] {
					seen[j] = true
					stack = append(stack, j)
				}
			}
		}
		if !border && (len(comp) <= maxHole || fillLarge(comp)) {
			for _, p := range comp {
				m[p] = 1
			}
		}
	}
}

// edt returns each pixel's Euclidean distance to the nearest pixel with
// mask 1 (Felzenszwalb-Huttenlocher).
func edt(mask []uint8, w, h int) []float32 {
	const inf = 1e20
	f := make([]float64, w*h)
	for i, m := range mask {
		if m == 1 {
			f[i] = 0
		} else {
			f[i] = inf
		}
	}
	n := max(w, h)
	tmp := make([]float64, n)
	out := make([]float64, n)
	v := make([]int, n)
	z := make([]float64, n+1)
	dt1 := func(get func(int) float64, set func(int, float64), n int) {
		for q := 0; q < n; q++ {
			tmp[q] = get(q)
		}
		k := 0
		v[0] = 0
		z[0], z[1] = -inf, inf
		for q := 1; q < n; q++ {
			s := ((tmp[q] + float64(q*q)) - (tmp[v[k]] + float64(v[k]*v[k]))) / float64(2*q-2*v[k])
			for s <= z[k] {
				k--
				s = ((tmp[q] + float64(q*q)) - (tmp[v[k]] + float64(v[k]*v[k]))) / float64(2*q-2*v[k])
			}
			k++
			v[k] = q
			z[k], z[k+1] = s, inf
		}
		k = 0
		for q := 0; q < n; q++ {
			for z[k+1] < float64(q) {
				k++
			}
			d := float64(q - v[k])
			out[q] = d*d + tmp[v[k]]
		}
		for q := 0; q < n; q++ {
			set(q, out[q])
		}
	}
	for x := 0; x < w; x++ {
		dt1(func(y int) float64 { return f[y*w+x] }, func(y int, val float64) { f[y*w+x] = val }, h)
	}
	for y := 0; y < h; y++ {
		dt1(func(x int) float64 { return f[y*w+x] }, func(x int, val float64) { f[y*w+x] = val }, w)
	}
	res := make([]float32, w*h)
	for i, d := range f {
		res[i] = float32(math.Sqrt(d))
	}
	return res
}

// signedDistance is the distance to the mask boundary, positive outside.
// Boundary pixels on either side are half a pixel away.
func signedDistance(mask []uint8, w, h int) []float32 {
	inv := make([]uint8, len(mask))
	for i, m := range mask {
		inv[i] = 1 - m
	}
	out := edt(mask, w, h)
	in := edt(inv, w, h)
	s := make([]float32, len(mask))
	for i := range mask {
		if mask[i] == 1 {
			s[i] = 0.5 - in[i]
		} else {
			s[i] = out[i] - 0.5
		}
	}
	return s
}

// bilinear bilinearly interpolates a w*h field at (x, y) in pixel-center
// coordinates (pixel i covers [i, i+1)), clamping at the edges, and returns
// its gradient too.
func bilinear(f []float32, w, h int, x, y float64) (v, gx, gy float64) {
	x -= 0.5
	y -= 0.5
	x = min(max(x, 0), float64(w-1)-1e-6)
	y = min(max(y, 0), float64(h-1)-1e-6)
	x0, y0 := int(x), int(y)
	tx, ty := x-float64(x0), y-float64(y0)
	i := y0*w + x0
	a, b := float64(f[i]), float64(f[i+1])
	c, d := float64(f[i+w]), float64(f[i+w+1])
	v = a*(1-tx)*(1-ty) + b*tx*(1-ty) + c*(1-tx)*ty + d*tx*ty
	gx = (b-a)*(1-ty) + (d-c)*ty
	gy = (c-a)*(1-tx) + (d-b)*tx
	return
}
