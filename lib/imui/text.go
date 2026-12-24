package imui

import "unicode"

// focusReq asks for a field to take focus, as if clicked at x.
type focusReq struct {
	id ID
	x  float32
}

// textEdit is the focused text field's state.
type textEdit struct {
	buf    []rune
	cur    int     // the cursor, before buf[cur]
	scroll float32 // pixels of text scrolled off the left
	blink  float64 // when the cursor last moved
}

// InputText is a one-line text field editing *s. A click gives it the
// keyboard; Enter, or a click elsewhere, writes the edit to *s, and
// Escape drops it. It reports whether it changed *s.
func (c *Context) InputText(label string, s *string) bool {
	id := c.GetID(label)
	txt := shown(label)
	_, fr := c.labeled(id, txt, c.m.frameH, c.Style.Colors.Text)
	hover := c.hovered(id, fr)
	padX := c.m.padX
	inner := Rect{fr.X0 + padX, fr.Y0, fr.X1 - padX, fr.Y1}
	e := &c.edit
	changed := false
	commit := func() {
		if v := string(e.buf); v != *s {
			*s, changed = v, true
		}
		c.focus = 0
	}

	take := func(x float32) {
		c.focus = id
		*e = textEdit{buf: []rune(*s), blink: c.time}
		e.cur = c.cursorAt(e, inner, x)
	}
	if c.focusNow.id == id && c.focus == 0 {
		take(c.focusNow.x)
	}
	if c.pressed[MouseLeft] {
		switch {
		case hover && c.focus == id:
			e.cur = c.cursorAt(e, inner, c.in.MouseX)
			e.blink = c.time
		case hover && c.focus != 0:
			// Another field has focus: it lets go, seeing the press
			// outside it, and this one takes it next frame.
			c.focusNext = focusReq{id, c.in.MouseX}
		case hover:
			take(c.in.MouseX)
		case c.focus == id:
			commit()
		}
	}
	focused := c.focus == id
	if focused {
		c.focusSeen, c.wantKeyboard = true, true
		moved := false
		for _, r := range c.in.Text {
			if unicode.IsPrint(r) {
				e.buf = append(e.buf[:e.cur], append([]rune{r}, e.buf[e.cur:]...)...)
				e.cur++
				moved = true
			}
		}
		switch {
		case c.keyPress[KeyLeft] && e.cur > 0:
			e.cur--
			moved = true
		case c.keyPress[KeyRight] && e.cur < len(e.buf):
			e.cur++
			moved = true
		case c.keyPress[KeyHome]:
			e.cur, moved = 0, true
		case c.keyPress[KeyEnd]:
			e.cur, moved = len(e.buf), true
		case c.keyPress[KeyBackspace] && e.cur > 0:
			e.buf = append(e.buf[:e.cur-1], e.buf[e.cur:]...)
			e.cur--
			moved = true
		case c.keyPress[KeyDelete] && e.cur < len(e.buf):
			e.buf = append(e.buf[:e.cur], e.buf[e.cur+1:]...)
			moved = true
		case c.keyPress[KeyEnter]:
			commit()
		case c.keyPress[KeyEscape]:
			c.focus = 0
		}
		if moved {
			e.blink = c.time
		}
		focused = c.focus == id
	}

	// Draw.
	col := c.Style.Colors
	c.frame(fr, false, hover || focused)
	if focused {
		c.dl.RectOutline(fr, c.Px(1), col.FrameOn)
	}
	shownText, scroll := *s, float32(0)
	if focused {
		// Keep the cursor in view.
		cx := c.font.Measure(string(e.buf[:e.cur]))
		if cx-e.scroll > inner.W()-1 {
			e.scroll = cx - inner.W() + 1
		}
		if cx < e.scroll {
			e.scroll = cx
		}
		shownText, scroll = string(e.buf), e.scroll
	}
	base := c.baseline(fr.Y0, fr.H())
	c.dl.PushClip(inner)
	c.dl.Text(inner.X0-scroll, base, shownText, col.Text)
	if focused && int((c.time-e.blink)/(blinkPeriod/2))%2 == 0 {
		x := inner.X0 - scroll + c.font.Measure(string(e.buf[:e.cur]))
		top := base - float32(c.font.Ascent)
		c.dl.RectFilled(Rect{x, top, x + c.Px(1), top + c.LineHeight()}, col.Cursor)
	}
	c.dl.PopClip()
	return changed
}

// cursorAt is the cursor position nearest x in a field's text.
func (c *Context) cursorAt(e *textEdit, inner Rect, x float32) int {
	x -= inner.X0 - e.scroll
	at := float32(0)
	for i, r := range e.buf {
		w := c.font.Measure(string(r))
		if x < at+w/2 {
			return i
		}
		at += w
	}
	return len(e.buf)
}
