package imui

import (
	"image/color"
	"math"
)

// Rect is an axis-aligned rectangle in framebuffer pixels, X0,Y0
// inclusive and X1,Y1 exclusive.
type Rect struct{ X0, Y0, X1, Y1 float32 }

func (r Rect) W() float32 { return r.X1 - r.X0 }
func (r Rect) H() float32 { return r.Y1 - r.Y0 }

// Contains reports whether the point is inside r.
func (r Rect) Contains(x, y float32) bool { return x >= r.X0 && x < r.X1 && y >= r.Y0 && y < r.Y1 }

// Empty reports whether r has no area.
func (r Rect) Empty() bool { return r.X0 >= r.X1 || r.Y0 >= r.Y1 }

// Intersect returns the overlap of r and o, which may be empty.
func (r Rect) Intersect(o Rect) Rect {
	return Rect{max(r.X0, o.X0), max(r.Y0, o.Y0), min(r.X1, o.X1), min(r.Y1, o.Y1)}
}

// Overlaps reports whether r and o share any area.
func (r Rect) Overlaps(o Rect) bool { return !r.Intersect(o).Empty() }

// TextureID names a texture for the renderer. FontTexture is the glyph
// atlas; a backend hands out the others.
type TextureID uint32

// FontTexture is the font atlas, which also holds the white texel solid
// fills sample.
const FontTexture TextureID = 0

// Vertex is one corner of a triangle. UV is in texels of the command's
// texture (the shader divides by its size), so a texture can grow without
// invalidating vertices already made. Col is sRGB-encoded, straight alpha,
// packed as R | G<<8 | B<<16 | A<<24 (the bytes in RGBA order).
type Vertex struct {
	X, Y, U, V float32
	Col        uint32
}

// VertexSize is the size of a Vertex in bytes, as the GPU reads it.
const VertexSize = 20

// Command draws Count indices from First, with one texture and clip.
type Command struct {
	Clip         Rect
	Texture      TextureID
	First, Count uint32
}

// DrawList is a frame's triangles, in drawing order.
type DrawList struct {
	Vtx  []Vertex
	Idx  []uint32
	Cmds []Command

	clips []Rect
	font  *Font
}

// Pack converts a color to a Vertex color.
func Pack(c color.RGBA) uint32 {
	return uint32(c.R) | uint32(c.G)<<8 | uint32(c.B)<<16 | uint32(c.A)<<24
}

// Reset empties d, to draw a w x h target from scratch with font f (nil
// if there is no text). The UI's own lists are reset by NewFrame; this is
// for drawing elsewhere, such as into a texture.
func (d *DrawList) Reset(w, h float32, f *Font) { d.reset(Rect{0, 0, w, h}, f) }

func (d *DrawList) reset(display Rect, f *Font) {
	d.Vtx, d.Idx, d.Cmds = d.Vtx[:0], d.Idx[:0], d.Cmds[:0]
	d.clips = append(d.clips[:0], display)
	d.font = f
}

// Clip is the current clip rectangle.
func (d *DrawList) Clip() Rect { return d.clips[len(d.clips)-1] }

// PushClip narrows the clip rectangle to its overlap with r.
func (d *DrawList) PushClip(r Rect) { d.clips = append(d.clips, d.Clip().Intersect(r)) }

// PopClip restores the clip rectangle PushClip replaced.
func (d *DrawList) PopClip() {
	if len(d.clips) <= 1 {
		panic("imui: PopClip without PushClip")
	}
	d.clips = d.clips[:len(d.clips)-1]
}

// cmd returns the command new triangles with this texture join.
func (d *DrawList) cmd(tex TextureID) *Command {
	clip := d.Clip()
	if n := len(d.Cmds); n > 0 {
		c := &d.Cmds[n-1]
		if c.Texture == tex && c.Clip == clip {
			return c
		}
		if c.Count == 0 {
			c.Texture, c.Clip = tex, clip
			return c
		}
	}
	d.Cmds = append(d.Cmds, Command{Clip: clip, Texture: tex, First: uint32(len(d.Idx))})
	return &d.Cmds[len(d.Cmds)-1]
}

// quad adds a textured rectangle.
func (d *DrawList) quad(tex TextureID, r Rect, u0, v0, u1, v1 float32, col uint32) {
	if !r.Overlaps(d.Clip()) || col>>24 == 0 {
		return
	}
	c := d.cmd(tex)
	i := uint32(len(d.Vtx))
	d.Vtx = append(d.Vtx,
		Vertex{r.X0, r.Y0, u0, v0, col},
		Vertex{r.X1, r.Y0, u1, v0, col},
		Vertex{r.X1, r.Y1, u1, v1, col},
		Vertex{r.X0, r.Y1, u0, v1, col},
	)
	d.Idx = append(d.Idx, i, i+1, i+2, i, i+2, i+3)
	c.Count += 6
}

// append adds o's triangles after d's.
func (d *DrawList) append(o *DrawList) {
	base, first := uint32(len(d.Vtx)), uint32(len(d.Idx))
	d.Vtx = append(d.Vtx, o.Vtx...)
	for _, i := range o.Idx {
		d.Idx = append(d.Idx, i+base)
	}
	for _, c := range o.Cmds {
		if c.Count > 0 {
			c.First += first
			d.Cmds = append(d.Cmds, c)
		}
	}
}

// RectGradient fills r with colors at its corners, from the top left
// clockwise, blended between.
func (d *DrawList) RectGradient(r Rect, tl, tr, br, bl color.RGBA) {
	if !r.Overlaps(d.Clip()) {
		return
	}
	c := d.cmd(FontTexture)
	i := uint32(len(d.Vtx))
	d.Vtx = append(d.Vtx,
		Vertex{r.X0, r.Y0, whiteU, whiteV, Pack(tl)},
		Vertex{r.X1, r.Y0, whiteU, whiteV, Pack(tr)},
		Vertex{r.X1, r.Y1, whiteU, whiteV, Pack(br)},
		Vertex{r.X0, r.Y1, whiteU, whiteV, Pack(bl)},
	)
	d.Idx = append(d.Idx, i, i+1, i+2, i, i+2, i+3)
	c.Count += 6
}

// Triangle fills the triangle with corners (x0, y0), (x1, y1), (x2, y2).
func (d *DrawList) Triangle(x0, y0, x1, y1, x2, y2 float32, col color.RGBA) {
	bound := Rect{min(x0, x1, x2), min(y0, y1, y2), max(x0, x1, x2), max(y0, y1, y2)}
	if !bound.Overlaps(d.Clip()) || col.A == 0 {
		return
	}
	p := Pack(col)
	c := d.cmd(FontTexture)
	i := uint32(len(d.Vtx))
	d.Vtx = append(d.Vtx,
		Vertex{x0, y0, whiteU, whiteV, p},
		Vertex{x1, y1, whiteU, whiteV, p},
		Vertex{x2, y2, whiteU, whiteV, p},
	)
	d.Idx = append(d.Idx, i, i+1, i+2)
	c.Count += 3
}

// RectFilled fills r.
func (d *DrawList) RectFilled(r Rect, c color.RGBA) {
	d.quad(FontTexture, r, whiteU, whiteV, whiteU, whiteV, Pack(c))
}

// RectOutline draws r's border, w pixels wide, inside r.
func (d *DrawList) RectOutline(r Rect, w float32, c color.RGBA) {
	d.RectFilled(Rect{r.X0, r.Y0, r.X1, r.Y0 + w}, c)
	d.RectFilled(Rect{r.X0, r.Y1 - w, r.X1, r.Y1}, c)
	d.RectFilled(Rect{r.X0, r.Y0 + w, r.X0 + w, r.Y1 - w}, c)
	d.RectFilled(Rect{r.X1 - w, r.Y0 + w, r.X1, r.Y1 - w}, c)
}

// Line draws a line w pixels wide from (x0, y0) to (x1, y1),
// anti-aliased: the coverage falls to nothing over a pixel at its edges,
// and its ends are capped by half the width.
func (d *DrawList) Line(x0, y0, x1, y1, w float32, c color.RGBA) {
	d.segment(x0, y0, x1, y1, w, true, c)
}

// DashedLine draws Line as dashes and gaps dash pixels long, starting
// with a dash at (x0, y0). The dashes' ends are square.
func (d *DrawList) DashedLine(x0, y0, x1, y1, w, dash float32, c color.RGBA) {
	dx, dy := x1-x0, y1-y0
	l := float32(math.Hypot(float64(dx), float64(dy)))
	if l == 0 || dash <= 0 {
		return
	}
	bound := Rect{min(x0, x1) - w, min(y0, y1) - w, max(x0, x1) + w, max(y0, y1) + w}
	if !bound.Overlaps(d.Clip()) {
		return
	}
	ux, uy := dx/l, dy/l
	for s := float32(0); s < l; s += 2 * dash {
		e := min(s+dash, l)
		d.segment(x0+ux*s, y0+uy*s, x0+ux*e, y0+uy*e, w, false, c)
	}
}

// segment draws a line as an inner quad of full coverage inside an outer
// one of none, a pixel apart. capped extends the ends by half the width.
func (d *DrawList) segment(x0, y0, x1, y1, w float32, capped bool, c color.RGBA) {
	dx, dy := x1-x0, y1-y0
	l := float32(math.Hypot(float64(dx), float64(dy)))
	if l == 0 || c.A == 0 {
		return
	}
	bound := Rect{min(x0, x1) - w - 1, min(y0, y1) - w - 1, max(x0, x1) + w + 1, max(y0, y1) + w + 1}
	if !bound.Overlaps(d.Clip()) {
		return
	}
	// Lines thinner than a pixel are a pixel wide and fainter.
	if w < 1 {
		c.A = uint8(float32(c.A) * w)
		w = 1
	}
	in, out := w/2-0.5, w/2+0.5
	ein, eout := float32(0), float32(0.5)
	if capped {
		ein, eout = in, out
	} else {
		// Square ends: half the fringe either side of the end.
		ein = -0.5
	}
	ux, uy := dx/l, dy/l // along
	nx, ny := -uy, ux    // across
	solid, clear := Pack(c), Pack(color.RGBA{c.R, c.G, c.B, 0})
	corner := func(e, a float32, end bool, col uint32) Vertex {
		bx, by := x0-ux*e, y0-uy*e
		if end {
			bx, by = x1+ux*e, y1+uy*e
		}
		return Vertex{bx + nx*a, by + ny*a, whiteU, whiteV, col}
	}
	cm := d.cmd(FontTexture)
	i := uint32(len(d.Vtx))
	d.Vtx = append(d.Vtx,
		// The inner quad, then the outer, each around from the start's
		// left.
		corner(ein, in, false, solid), corner(ein, in, true, solid),
		corner(ein, -in, true, solid), corner(ein, -in, false, solid),
		corner(eout, out, false, clear), corner(eout, out, true, clear),
		corner(eout, -out, true, clear), corner(eout, -out, false, clear),
	)
	d.Idx = append(d.Idx, i, i+1, i+2, i, i+2, i+3)
	// The fringe between them: a quad on each side.
	for k := range uint32(4) {
		a, b := i+k, i+(k+1)%4
		d.Idx = append(d.Idx, a, b, b+4, a, b+4, a+4)
	}
	cm.Count += 30
}

// CircleFilled fills the circle of radius r about (x, y), anti-aliased.
func (d *DrawList) CircleFilled(x, y, r float32, c color.RGBA) {
	if !(Rect{x - r - 1, y - r - 1, x + r + 1, y + r + 1}).Overlaps(d.Clip()) || c.A == 0 || r <= 0 {
		return
	}
	d.rings(x, y, []float32{max(r-0.5, 0), r + 0.5}, []color.RGBA{c, {c.R, c.G, c.B, 0}}, true)
}

// Circle draws the circle of radius r about (x, y) as a line w pixels
// wide, anti-aliased.
func (d *DrawList) Circle(x, y, r, w float32, c color.RGBA) {
	o := r + w/2 + 0.5
	if !(Rect{x - o, y - o, x + o, y + o}).Overlaps(d.Clip()) || c.A == 0 {
		return
	}
	if w < 1 {
		c.A = uint8(float32(c.A) * w)
		w = 1
	}
	clear := color.RGBA{c.R, c.G, c.B, 0}
	d.rings(x, y, []float32{max(r-w/2-0.5, 0), r - w/2 + 0.5, r + w/2 - 0.5, o},
		[]color.RGBA{clear, c, c, clear}, false)
}

// rings fills between concentric circles of radii rs with colours cols,
// blended between them; filled fills inside the first as well.
func (d *DrawList) rings(x, y float32, rs []float32, cols []color.RGBA, filled bool) {
	outer := rs[len(rs)-1]
	n := min(max(int(math.Ceil(2*math.Pi*float64(outer)/3)), 12), 256)
	cm := d.cmd(FontTexture)
	i := uint32(len(d.Vtx))
	if filled {
		d.Vtx = append(d.Vtx, Vertex{x, y, whiteU, whiteV, Pack(cols[0])})
	}
	first := uint32(len(d.Vtx))
	for k := range n {
		a := 2 * math.Pi * float64(k) / float64(n)
		ca, sa := float32(math.Cos(a)), float32(math.Sin(a))
		for j, r := range rs {
			d.Vtx = append(d.Vtx, Vertex{x + ca*r, y + sa*r, whiteU, whiteV, Pack(cols[j])})
		}
	}
	m := uint32(len(rs))
	for k := range uint32(n) {
		a, b := first+k*m, first+(k+1)%uint32(n)*m
		if filled {
			d.Idx = append(d.Idx, i, a, b)
			cm.Count += 3
		}
		for j := range m - 1 {
			d.Idx = append(d.Idx, a+j, b+j, b+j+1, a+j, b+j+1, a+j+1)
			cm.Count += 6
		}
	}
}

// Mesh adds triangles with texture tex: idx indexes vtx, three to a
// triangle. UVs outside the texture wrap, so a small texture can tile.
func (d *DrawList) Mesh(tex TextureID, vtx []Vertex, idx []uint32) {
	if len(idx) == 0 {
		return
	}
	cm := d.cmd(tex)
	base := uint32(len(d.Vtx))
	d.Vtx = append(d.Vtx, vtx...)
	for _, k := range idx {
		d.Idx = append(d.Idx, base+k)
	}
	cm.Count += uint32(len(idx))
}

// Image draws texture tex into r. uv0 and uv1 are the texels at r's
// corners.
func (d *DrawList) Image(tex TextureID, r Rect, u0, v0, u1, v1 float32, tint color.RGBA) {
	d.quad(tex, r, u0, v0, u1, v1, Pack(tint))
}

// Text draws s with its baseline's left end at (x, baseline), and returns
// the x where it ends.
func (d *DrawList) Text(x, baseline float32, s string, c color.RGBA) float32 {
	f := d.font
	col := Pack(c)
	// Glyphs land on whole pixels, which keeps bitmap fonts crisp.
	x, baseline = float32(math.Round(float64(x))), float32(math.Round(float64(baseline)))
	clip := d.Clip()
	if baseline+float32(f.Descent) < clip.Y0 || baseline-float32(f.Ascent) >= clip.Y1 {
		return x + f.Measure(s)
	}
	for _, r := range s {
		g := f.glyph(r)
		if g.w > 0 {
			gx, gy := x+float32(g.ox), baseline+float32(g.oy)
			d.quad(FontTexture, Rect{gx, gy, gx + float32(g.w), gy + float32(g.h)},
				float32(g.x), float32(g.y), float32(g.x+g.w), float32(g.y+g.h), col)
		}
		x += float32(g.adv)
	}
	return x
}
