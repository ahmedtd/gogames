package imui

import (
	"fmt"
	"image/color"
	"math"
)

// Colors here are sRGB components in [0, 1], as the UI draws them.

func toRGBA(c [3]float64) color.RGBA {
	b := func(x float64) uint8 { return uint8(math.Round(255 * min(max(x, 0), 1))) }
	return color.RGBA{b(c[0]), b(c[1]), b(c[2]), 255}
}

// Hex is c as "#rrggbb".
func Hex(c [3]float64) string {
	r := toRGBA(c)
	return fmt.Sprintf("#%02x%02x%02x", r.R, r.G, r.B)
}

// HSV converts sRGB to hue (in [0, 1)), saturation and value.
func HSV(c [3]float64) [3]float64 {
	r, g, b := c[0], c[1], c[2]
	hi, lo := max(r, g, b), min(r, g, b)
	d := hi - lo
	var h float64
	switch {
	case d == 0:
	case hi == r:
		h = math.Mod((g-b)/d, 6)
	case hi == g:
		h = (b-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	h /= 6
	if h < 0 {
		h++
	}
	s := 0.0
	if hi > 0 {
		s = d / hi
	}
	return [3]float64{h, s, hi}
}

// RGB converts hue, saturation and value to sRGB.
func RGB(hsv [3]float64) [3]float64 {
	h, s, v := math.Mod(hsv[0], 1)*6, hsv[1], hsv[2]
	if h < 0 {
		h += 6
	}
	i := math.Floor(h)
	f := h - i
	p, q, t := v*(1-s), v*(1-s*f), v*(1-s*(1-f))
	switch int(i) % 6 {
	case 0:
		return [3]float64{v, t, p}
	case 1:
		return [3]float64{q, v, p}
	case 2:
		return [3]float64{p, v, t}
	case 3:
		return [3]float64{p, q, v}
	case 4:
		return [3]float64{t, p, v}
	}
	return [3]float64{v, p, q}
}

// ColorButton is a swatch of col, w pixels wide, outlined when on; it
// reports a click.
func (c *Context) ColorButton(label string, col [3]float64, on bool, w float32) bool {
	id := c.GetID(label)
	r := c.place(w, c.m.frameH)
	c.item(id, shown(label), r)
	hover, held, clicked := c.press(id, r)
	c.swatch(r, col, on, hover || held)
	return clicked
}

func (c *Context) swatch(r Rect, col [3]float64, on, hot bool) {
	c.dl.RectFilled(r, toRGBA(col))
	switch {
	case on:
		c.dl.RectOutline(r, c.Px(2), c.Style.Colors.Text)
	case hot:
		c.dl.RectOutline(r, c.Px(1), c.Style.Colors.TextDim)
	default:
		c.dl.RectOutline(r, c.Px(1), c.Style.Colors.Separator)
	}
}

// ColorEdit shows a labelled swatch of *col and its hex code; a click on
// the swatch opens a picker: saturation and value in a square, hue in a
// bar beside it. It reports whether *col changed.
func (c *Context) ColorEdit(label string, col *[3]float64) bool {
	id := c.GetID(label)
	txt := shown(label)
	_, ctl := c.labeled(id, txt, c.m.frameH, c.Style.Colors.Text)
	sw := Rect{ctl.X0, ctl.Y0, ctl.X0 + 2*c.m.frameH, ctl.Y1}
	hover, held, clicked := c.press(id, sw)
	open := c.popup == id
	if clicked && !open {
		c.popup, open = id, true
		c.pickHSV = HSV(*col)
	}
	c.swatch(sw, *col, open, hover || held)
	c.dl.Text(sw.X1+c.m.spacingX, c.baseline(ctl.Y0, ctl.H()), Hex(*col), c.Style.Colors.TextDim)
	if !open {
		return false
	}

	// The picker.
	sq, bar, gap, pad := c.Px(150), c.Px(16), c.m.spacingX, c.m.padX
	r := c.popupPlace(sw, pad+sq+gap+bar+pad, pad+sq+pad)
	c.beginPopup(id, r)
	defer c.endPopup()
	hsv := &c.pickHSV
	before := *hsv
	sqR := Rect{r.X0 + pad, r.Y0 + pad, r.X0 + pad + sq, r.Y0 + pad + sq}
	barR := Rect{sqR.X1 + gap, sqR.Y0, sqR.X1 + gap + bar, sqR.Y1}
	unit := func(x float32) float64 { return min(max(float64(x), 0), 1) }

	sqID := c.GetID("sv")
	c.item(sqID, "", sqR)
	if _, held, _ := c.press(sqID, sqR); held {
		hsv[1] = unit((c.in.MouseX - sqR.X0) / sq)
		hsv[2] = 1 - unit((c.in.MouseY-sqR.Y0)/sq)
	}
	barID := c.GetID("hue")
	c.item(barID, "", barR)
	if _, held, _ := c.press(barID, barR); held {
		hsv[0] = min(unit((c.in.MouseY-barR.Y0)/sq), 0.9999)
	}

	// Saturation across from white to the hue, value down to black.
	hue := toRGBA(RGB([3]float64{hsv[0], 1, 1}))
	w := color.RGBA{255, 255, 255, 255}
	c.dl.RectGradient(sqR, w, hue, hue, w)
	clear, black := color.RGBA{0, 0, 0, 0}, color.RGBA{0, 0, 0, 255}
	c.dl.RectGradient(sqR, clear, clear, black, black)
	for i := range 6 {
		y0 := barR.Y0 + sq*float32(i)/6
		y1 := barR.Y0 + sq*float32(i+1)/6
		a := toRGBA(RGB([3]float64{float64(i) / 6, 1, 1}))
		b := toRGBA(RGB([3]float64{float64(i+1) / 6, 1, 1}))
		c.dl.RectGradient(Rect{barR.X0, y0, barR.X1, y1}, a, a, b, b)
	}
	// Markers.
	m := c.Px(3)
	mx := sqR.X0 + float32(hsv[1])*sq
	my := sqR.Y0 + float32(1-hsv[2])*sq
	mark := color.RGBA{255, 255, 255, 255}
	if hsv[2] > 0.6 && hsv[1] < 0.4 {
		mark = black
	}
	c.dl.RectOutline(Rect{mx - m, my - m, mx + m + 1, my + m + 1}, c.Px(1), mark)
	hy := float32(math.Round(float64(barR.Y0 + float32(hsv[0])*sq)))
	c.dl.RectOutline(Rect{barR.X0 - 1, hy - 1, barR.X1 + 1, hy + 2}, c.Px(1), w)

	if *hsv == before {
		return false
	}
	*col = RGB(*hsv)
	return true
}
