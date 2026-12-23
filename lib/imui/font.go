package imui

import (
	"image"
	"image/draw"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// The atlas starts with a 2x2 white block for solid fills; sampling its
// middle gives white under any filter.
const whiteU, whiteV = 1, 1

const (
	atlasW    = 512
	atlasMaxH = 4096
)

// Font is a face at one pixel size and the atlas its glyphs are cached
// in. Glyphs are rasterised by golang.org/x/image/font the first time
// they are drawn or measured.
type Font struct {
	face font.Face
	// Ascent and Descent are whole pixels above and below the baseline;
	// LineHeight is their sum.
	Ascent, Descent, LineHeight int

	atlas  *image.RGBA
	glyphs map[rune]glyph
	// The packer: glyphs fill shelves left to right.
	shelfX, shelfY, shelfH int
	gen                    int
}

type glyph struct {
	x, y, w, h int // in the atlas
	ox, oy     int // the bitmap's top left, from the pen on the baseline
	adv        int
}

// NewFont makes a face of f at px pixels per em.
func NewFont(f *opentype.Font, px float64) (*Font, error) {
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: px, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		return nil, err
	}
	return newFontFace(face), nil
}

func newFontFace(face font.Face) *Font {
	m := face.Metrics()
	ft := &Font{
		face:    face,
		Ascent:  m.Ascent.Ceil(),
		Descent: m.Descent.Ceil(),
		atlas:   image.NewRGBA(image.Rect(0, 0, atlasW, 64)),
		glyphs:  map[rune]glyph{},
		shelfX:  4,
	}
	ft.LineHeight = ft.Ascent + ft.Descent
	draw.Draw(ft.atlas, image.Rect(0, 0, 2, 2), image.White, image.Point{}, draw.Src)
	return ft
}

// Atlas returns the glyph atlas: white RGB, with coverage in alpha. gen
// changes whenever its pixels or size do.
func (f *Font) Atlas() (img *image.RGBA, gen int) { return f.atlas, f.gen }

// Measure returns the width of s in pixels.
func (f *Font) Measure(s string) float32 {
	w := 0
	for _, r := range s {
		w += f.glyph(r).adv
	}
	return float32(w)
}

// Truncate shortens s to fit in w pixels, ending it with "..".
func (f *Font) Truncate(s string, w float32) string {
	if f.Measure(s) <= w {
		return s
	}
	limit := w - f.Measure("..")
	x := float32(0)
	for i, r := range s {
		x += float32(f.glyph(r).adv)
		if x > limit {
			return s[:i] + ".."
		}
	}
	return s
}

func (f *Font) glyph(r rune) glyph {
	if g, ok := f.glyphs[r]; ok {
		return g
	}
	g, ok := f.rasterize(r)
	if !ok && r != '?' {
		g = f.glyph('?')
	}
	f.glyphs[r] = g
	return g
}

func (f *Font) rasterize(r rune) (glyph, bool) {
	dr, mask, mp, adv, ok := f.face.Glyph(fixed.Point26_6{}, r)
	if !ok {
		return glyph{}, false
	}
	g := glyph{ox: dr.Min.X, oy: dr.Min.Y, w: dr.Dx(), h: dr.Dy(), adv: adv.Round()}
	if g.w == 0 || g.h == 0 {
		g.w, g.h = 0, 0
		return g, true
	}
	if f.shelfX+g.w+1 > atlasW {
		f.shelfX, f.shelfY, f.shelfH = 0, f.shelfY+f.shelfH+1, 0
	}
	for f.shelfY+g.h > f.atlas.Bounds().Dy() {
		if !f.grow() {
			return glyph{adv: g.adv}, true // out of room: blank
		}
	}
	g.x, g.y = f.shelfX, f.shelfY
	f.shelfX += g.w + 1
	f.shelfH = max(f.shelfH, g.h)
	// White, with the coverage as alpha.
	draw.DrawMask(f.atlas, image.Rect(g.x, g.y, g.x+g.w, g.y+g.h), image.White, image.Point{}, mask, mp, draw.Src)
	f.gen++
	return g, true
}

// grow doubles the atlas height. Vertices hold UVs in texels, so ones
// already made stay right.
func (f *Font) grow() bool {
	h := 2 * f.atlas.Bounds().Dy()
	if h > atlasMaxH {
		return false
	}
	a := image.NewRGBA(image.Rect(0, 0, atlasW, h))
	copy(a.Pix, f.atlas.Pix)
	f.atlas = a
	f.gen++
	return true
}

// Wrap breaks s into lines at most w pixels wide, at spaces where it can.
// Continuation lines keep the line's leading spaces, plus two more.
func (f *Font) Wrap(s string, w float32) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		out = append(out, f.wrapLine(line, w)...)
	}
	return out
}

func (f *Font) wrapLine(l string, w float32) []string {
	trimmed := strings.TrimLeft(l, " ")
	indent := l[:len(l)-len(trimmed)]
	hang := indent + "  "
	var out []string
	// Give up wrapping when the indent leaves too little room.
	for f.Measure(l) > w && f.Measure(indent)+8*f.Measure("0") < w {
		lead := len(l) - len(strings.TrimLeft(l, " "))
		cut, x := 0, float32(0)
		for i, r := range l {
			x += float32(f.glyph(r).adv)
			if x > w {
				cut = i
				break
			}
		}
		// The last space that leaves the line in w.
		sp := strings.LastIndex(l[:cut+1], " ")
		if sp > lead {
			cut = sp
		} // else one long word: break it
		out = append(out, strings.TrimRight(l[:cut], " "))
		l = hang + strings.TrimLeft(l[cut:], " ")
	}
	return append(out, l)
}
