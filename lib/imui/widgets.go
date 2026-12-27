package imui

import (
	"fmt"
	"image/color"
	"math"
	"strings"
)

// Text.

// Text shows s, one row per line of it.
func (c *Context) Text(s string) { c.TextColored(c.Style.Colors.Text, s) }

// TextDisabled shows s dimmed.
func (c *Context) TextDisabled(s string) { c.TextColored(c.Style.Colors.TextDim, s) }

// TextColored shows s in col.
func (c *Context) TextColored(col color.RGBA, s string) {
	c.lines(col, strings.Split(s, "\n"))
}

// TextWrapped shows s wrapped to the space left on the row, at spaces
// where it can; see Font.Wrap.
func (c *Context) TextWrapped(s string) { c.TextWrappedColored(c.Style.Colors.Text, s) }

// TextWrappedColored is TextWrapped in col.
func (c *Context) TextWrappedColored(col color.RGBA, s string) {
	c.lines(col, c.font.Wrap(s, c.avail()))
}

func (c *Context) lines(col color.RGBA, ls []string) {
	w := float32(0)
	for _, l := range ls {
		w = max(w, c.font.Measure(l))
	}
	lh := c.LineHeight()
	r := c.place(w, lh*float32(len(ls)))
	if !r.Overlaps(c.dl.Clip()) {
		return
	}
	for i, l := range ls {
		c.dl.Text(r.X0, r.Y0+float32(i)*lh+float32(c.font.Ascent), l, col)
	}
}

// baseline centres a line of text in a box from top, h high.
func (c *Context) baseline(top, h float32) float32 {
	return top + float32(math.Floor(float64(h-c.LineHeight())/2)) + float32(c.font.Ascent)
}

// SeparatorText starts a section: label, and a rule to the right of it.
func (c *Context) SeparatorText(label string) {
	txt := shown(label)
	r := c.place(c.avail(), c.m.sepGap+c.m.frameH)
	c.item(c.GetID(label), txt, r)
	top := r.Y0 + c.m.sepGap
	x := c.dl.Text(r.X0, c.baseline(top, c.m.frameH), txt, c.Style.Colors.Header)
	if x += c.m.spacingX; x < r.X1 {
		y := float32(math.Floor(float64(top + c.m.frameH/2)))
		c.dl.RectFilled(Rect{x, y, r.X1, y + c.Px(1)}, c.Style.Colors.Separator)
	}
}

// Buttons.

// Button is a push button; it reports a click (a press and release over
// it).
func (c *Context) Button(label string) bool { return c.button(label, false) }

// ToggleButton is a button drawn selected when on, for a choice among
// several; it reports a click.
func (c *Context) ToggleButton(label string, on bool) bool { return c.button(label, on) }

func (c *Context) button(label string, on bool) bool {
	id := c.GetID(label)
	txt := shown(label)
	r := c.place(c.font.Measure(txt)+2*c.m.padX, c.m.frameH)
	c.item(id, txt, r)
	hover, held, clicked := c.press(id, r)
	c.frame(r, on, hover || held)
	c.dl.Text(r.X0+c.m.padX, c.baseline(r.Y0, r.H()), txt, c.Style.Colors.Text)
	return clicked
}

func (c *Context) frame(r Rect, on, hot bool) {
	col := c.Style.Colors.Frame
	switch {
	case on:
		col = c.Style.Colors.FrameOn
	case hot:
		col = c.Style.Colors.FrameHot
	}
	c.dl.RectFilled(r, col)
}

// Tab is one tab of a TabBar.
type Tab struct {
	Label string
	// Marked shows a dot in the tab's corner, for a tab with something
	// to notice in it (Dear ImGui's "unsaved document").
	Marked bool
}

// TabBar shows tabs, wrapped to rows, with *sel selected, and reports
// whether a click selected another.
func (c *Context) TabBar(name string, tabs []Tab, sel *int) bool {
	c.PushID(name)
	c.BeginFlow()
	changed := false
	for i, t := range tabs {
		id := c.GetID(t.Label)
		txt := shown(t.Label)
		r := c.place(c.font.Measure(txt)+2*c.m.padX, c.m.frameH)
		c.item(id, txt, r)
		hover, held, clicked := c.press(id, r)
		if clicked && i != *sel {
			*sel, changed = i, true
		}
		c.frame(r, i == *sel, hover || held)
		c.dl.Text(r.X0+c.m.padX, c.baseline(r.Y0, r.H()), txt, c.Style.Colors.Text)
		if t.Marked {
			m := c.m.marker
			c.dl.RectFilled(Rect{r.X1 - 2*m, r.Y0 + m, r.X1 - m, r.Y0 + 2*m}, c.Style.Colors.Marker)
		}
	}
	c.EndFlow()
	c.PopID()
	return changed
}

// Sliders.

// SliderOpts shape a Slider.
type SliderOpts struct {
	// Default is marked on the groove; the fill runs from it to the
	// value, and a drag near it snaps to it.
	Default float64
	// Snap is how near, as a fraction of the range, a drag snaps to
	// Default; 0 never snaps.
	Snap float64
	// Reset is the value a right-click sets.
	Reset float64
	// Format shows the value; nil shows it to two places.
	Format func(float64) string
	// Bright shows the label and value in the text color rather than
	// dimmed, for instance when the value is not its default.
	Bright bool
	// LabelWidth and ValueWidth are the columns left and right of the
	// groove, in pixels. 0: the label column (SetLabelWidth), and the
	// width of "-0.00".
	LabelWidth, ValueWidth float32
}

// Slider shows a row of a label, a groove to drag *v along between lo
// and hi, and the value. It reports whether it changed *v.
func (c *Context) Slider(label string, v *float64, lo, hi float64, o SliderOpts) bool {
	id := c.GetID(label)
	txt := shown(label)
	r := c.place(c.avail(), c.m.sliderH)
	c.item(id, txt, r)
	lw, vw := o.LabelWidth, o.ValueWidth
	if lw <= 0 {
		lw = c.labelWidth(r)
	}
	if vw <= 0 {
		vw = c.font.Measure("-0.00")
	}
	gap := c.m.sliderGap
	tx0, tx1 := r.X0+lw+gap, r.X1-vw-gap
	kw := c.m.knobW
	hit := Rect{tx0 - kw, r.Y0, tx1 + kw, r.Y1}

	changed := false
	_, held, _ := c.press(id, hit)
	if held && tx1 > tx0 && hi > lo {
		t := float64((c.in.MouseX - tx0) / (tx1 - tx0))
		x := lo + min(max(t, 0), 1)*(hi-lo)
		if math.Abs(x-o.Default) < o.Snap*(hi-lo) {
			x = o.Default
		}
		if x != *v {
			*v, changed = x, true
		}
	}
	if c.hovered(id, r) && c.pressed[MouseRight] && *v != o.Reset {
		*v, changed = o.Reset, true
	}

	if !r.Overlaps(c.dl.Clip()) {
		return changed
	}
	col := c.Style.Colors
	if held {
		clip := c.dl.Clip()
		h := c.m.spacingY / 2
		c.dl.RectFilled(Rect{clip.X0, r.Y0 - h, clip.X1, r.Y1 + h}, col.ActiveRow)
	}
	tc := col.TextDim
	if o.Bright {
		tc = col.Text
	}
	base := c.baseline(r.Y0, r.H())
	c.dl.Text(r.X0, base, c.font.Truncate(txt, lw), tc)

	cy := float32(math.Floor(float64(r.Y0 + r.H()/2)))
	th, kh := c.m.trackH, c.m.knobH
	c.dl.RectFilled(Rect{tx0, cy - th/2, tx1, cy - th/2 + th}, col.Track)
	pos := func(x float64) float32 {
		if hi <= lo {
			return tx0
		}
		t := min(max((x-lo)/(hi-lo), 0), 1)
		return tx0 + float32(math.Round(t*float64(tx1-tx0)))
	}
	x0, xv := pos(o.Default), pos(*v)
	fc := col.Fill
	if held {
		fc = col.FillHot
	}
	c.dl.RectFilled(Rect{min(x0, xv), cy - th/2, max(x0, xv) + 1, cy - th/2 + th}, fc)
	c.dl.RectFilled(Rect{x0, cy - th, x0 + max(1, float32(math.Floor(float64(kw/4)))), cy + th}, col.TextDim)
	kx := xv - float32(math.Floor(float64(kw/2)))
	ky := cy - float32(math.Floor(float64(kh/2)))
	c.dl.RectFilled(Rect{kx, ky, kx + kw, ky + kh}, col.Knob)

	val := fmt.Sprintf("%.2f", *v)
	if o.Format != nil {
		val = o.Format(*v)
	}
	c.dl.Text(tx1+gap, base, val, tc)
	return changed
}

// Images.

// Image shows texture tex, w by h pixels; (u0, v0) and (u1, v1) are the
// texels at its top left and bottom right.
func (c *Context) Image(tex TextureID, w, h, u0, v0, u1, v1 float32) {
	r := c.place(w, h)
	c.dl.Image(tex, r, u0, v0, u1, v1, color.RGBA{255, 255, 255, 255})
}

// Canvas is an area laid out by Context.Canvas, to draw on and point at.
type Canvas struct {
	ID   ID
	Rect Rect
	// Hover: the pointer is over it.
	Hover bool
	// Held: the left button went down over it and is still down,
	// wherever the pointer has gone since.
	Held bool
	// Pressed: a button went down over it this frame (MouseLeft and so
	// on).
	Pressed [3]bool
	// Released: the left button came up this frame, ending a hold.
	Released bool
	// MouseX and MouseY are the pointer's position.
	MouseX, MouseY float32
}

// Canvas lays out a w by h area (w <= 0: the rest of the row) that the
// caller draws on and reads the pointer over, for a widget of its own.
// A left press on it holds it, as a slider is held, so a drag goes on
// off its edge.
func (c *Context) Canvas(label string, w, h float32) Canvas {
	id := c.GetID(label)
	if w <= 0 {
		w = c.avail()
	}
	r := c.place(w, h)
	c.item(id, label, r)
	was := c.active == id
	hover, held, _ := c.press(id, r)
	cv := Canvas{ID: id, Rect: r, Hover: hover, Held: held, Released: was && !held, MouseX: c.in.MouseX, MouseY: c.in.MouseY}
	if hover {
		cv.Pressed = c.pressed
	}
	return cv
}
