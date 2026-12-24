package imui

import (
	"image/color"
	"math"
)

// Popups.

// OpenPopup opens the popup named id (closing any other), for the
// widget that draws it to show from the next call.
func (c *Context) OpenPopup(id ID) { c.popup = id }

// ClosePopup closes the open popup.
func (c *Context) ClosePopup() { c.popup = 0 }

// IsPopupOpen reports whether the popup named id is open.
func (c *Context) IsPopupOpen(id ID) bool { return c.popup == id }

// popupPlace places a w x h popup below anchor, or above it where there
// is no room below, inside the display.
func (c *Context) popupPlace(anchor Rect, w, h float32) Rect {
	x := max(0, min(anchor.X0, c.display.X1-w))
	y := anchor.Y1
	if y+h > c.display.Y1 && anchor.Y0-h >= c.display.Y0 {
		y = anchor.Y0 - h
	}
	return Rect{x, y, x + w, y + h}
}

// beginPopup starts drawing popup id in r, on the overlay. Its items are
// laid out like a window's, with no spacing between rows.
func (c *Context) beginPopup(id ID, r Rect) {
	c.popupSeen = true
	c.popupRect = r
	last := c.last
	c.dl = &c.lists[1]
	hovered := r.Contains(c.in.MouseX, c.in.MouseY)
	if hovered {
		c.wantMouse = true
	}
	c.dl.RectFilled(r, c.Style.Colors.PopupBg)
	c.dl.RectOutline(r, c.Px(1), c.Style.Colors.Separator)
	p := c.m.popupPad
	w := &window{id: id, rect: r, hovered: hovered, x0: r.X0 + p, x1: r.X1 - p, top: r.Y0 + p, lineX: -1, popup: true, last: last}
	w.lineY = w.top
	c.windows = append(c.windows, w)
	c.dl.PushClip(r)
	c.ids = append(c.ids, id)
}

func (c *Context) endPopup() {
	w := c.win()
	if !w.popup {
		panic("imui: endPopup outside a popup")
	}
	c.popWindow()
	c.dl = &c.lists[0]
	c.last = w.last
}

// selectable is a full-width row in a popup, highlighted when on or
// hovered; it reports a click.
func (c *Context) selectable(label string, on bool) bool {
	id := c.GetID(label)
	txt := shown(label)
	w := c.win()
	r := c.place(c.avail(), c.m.frameH)
	c.item(id, txt, r)
	hover, held, clicked := c.press(id, r)
	if on || hover || held {
		bg := Rect{w.rect.X0, r.Y0, w.rect.X1, r.Y1}
		c.frame(bg, on, true)
	}
	c.dl.Text(r.X0+c.m.padX, c.baseline(r.Y0, r.H()), txt, c.Style.Colors.Text)
	return clicked
}

// labeled lays out a labelled row h high, the label in the label column
// in col, and returns the row and the rectangle right of the label for
// the control. A label shown as "" takes no column.
func (c *Context) labeled(id ID, txt string, h float32, col color.RGBA) (row, ctl Rect) {
	row = c.place(c.avail(), h)
	c.item(id, txt, row)
	if txt == "" {
		return row, row
	}
	lw := c.labelWidth(row)
	c.dl.Text(row.X0, c.baseline(row.Y0, h), c.font.Truncate(txt, lw), col)
	return row, Rect{row.X0 + lw + c.m.sliderGap, row.Y0, row.X1, row.Y1}
}

func (c *Context) labelWidth(row Rect) float32 {
	if c.labelW > 0 {
		return c.labelW
	}
	return float32(math.Round(float64(row.W() * 2 / 5)))
}

// Combo shows items[*sel] in a box; a click opens the list of items to
// choose from. It reports whether the choice changed.
func (c *Context) Combo(label string, sel *int, items []string) bool {
	id := c.GetID(label)
	txt := shown(label)
	_, fr := c.labeled(id, txt, c.m.frameH, c.Style.Colors.Text)
	hover, held, clicked := c.press(id, fr)
	open := c.popup == id
	if clicked && !open {
		c.popup, open = id, true
	}
	c.frame(fr, open, hover || held)
	// The arrow, pointing down.
	a := float32(math.Round(float64(c.LineHeight() * 0.35)))
	ax := fr.X1 - c.m.padX - a
	ay := float32(math.Floor(float64(fr.Y0+fr.H()/2))) - a/2
	c.dl.Triangle(ax-a, ay, ax+a, ay, ax, ay+a, c.Style.Colors.Text)
	cur := ""
	if *sel >= 0 && *sel < len(items) {
		cur = items[*sel]
	}
	c.dl.PushClip(fr)
	c.dl.Text(fr.X0+c.m.padX, c.baseline(fr.Y0, fr.H()), c.font.Truncate(cur, fr.W()-3*c.m.padX-2*a), c.Style.Colors.Text)
	c.dl.PopClip()

	changed := false
	if open {
		n := float32(len(items))
		h := n*c.m.frameH + 2*c.m.popupPad
		c.beginPopup(id, c.popupPlace(fr, fr.W(), h))
		sp := c.m.spacingY
		c.m.spacingY = 0
		for i, it := range items {
			c.PushIDInt(i)
			if c.selectable(it, i == *sel) {
				changed = i != *sel
				*sel = i
				c.popup = 0
			}
			c.PopID()
		}
		c.m.spacingY = sp
		c.endPopup()
	}
	return changed
}

// Checkbox shows a box, checked when *v, and its label; a click flips
// *v. It reports whether it did.
func (c *Context) Checkbox(label string, v *bool) bool {
	id := c.GetID(label)
	txt := shown(label)
	box := c.m.frameH
	r := c.place(box+c.m.spacingX+c.font.Measure(txt), box)
	c.item(id, txt, r)
	hover, held, clicked := c.press(id, r)
	b := Rect{r.X0, r.Y0, r.X0 + box, r.Y1}
	c.frame(b, false, hover || held)
	if *v {
		in := float32(math.Floor(float64(box / 4)))
		c.dl.RectFilled(Rect{b.X0 + in, b.Y0 + in, b.X1 - in, b.Y1 - in}, c.Style.Colors.Check)
	}
	c.dl.Text(b.X1+c.m.spacingX, c.baseline(r.Y0, r.H()), txt, c.Style.Colors.Text)
	if clicked {
		*v = !*v
	}
	return clicked
}

// Tooltips.

// SetItemTooltip shows text by the mouse once it has rested on the last
// item a moment.
func (c *Context) SetItemTooltip(text string) {
	if !c.IsItemHovered() || c.hoverPrev != c.last.ID || c.hoverTime < tooltipDelay || c.active != 0 {
		return
	}
	c.Tooltip(text)
}

// Tooltip shows text by the mouse this frame, over everything.
func (c *Context) Tooltip(text string) {
	d := &c.lists[2]
	p := c.m.padX
	lines := c.font.Wrap(text, c.Px(360)-2*p)
	w := float32(0)
	for _, l := range lines {
		w = max(w, c.font.Measure(l))
	}
	lh := c.LineHeight()
	w, h := w+2*p, float32(len(lines))*lh+2*c.m.popupPad+2*c.Px(2)
	x, y := c.in.MouseX+c.Px(12), c.in.MouseY+c.Px(16)
	if x+w > c.display.X1 {
		x = max(0, c.in.MouseX-w-c.Px(4))
	}
	if y+h > c.display.Y1 {
		y = max(0, c.in.MouseY-h-c.Px(4))
	}
	x, y = float32(math.Round(float64(x))), float32(math.Round(float64(y)))
	r := Rect{x, y, x + w, y + h}
	d.RectFilled(r, c.Style.Colors.PopupBg)
	d.RectOutline(r, c.Px(1), c.Style.Colors.Separator)
	top := y + c.m.popupPad + c.Px(2)
	for i, l := range lines {
		d.Text(x+p, top+float32(i)*lh+float32(c.font.Ascent), l, c.Style.Colors.Text)
	}
}
