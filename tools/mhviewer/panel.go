package main

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"
	"strings"
	"sync"

	"github.com/ahmedtd/gogames/embeddedassets/departuremonofont"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// uiFontPx is Departure Mono's design size: it is a pixel font drawn on an
// 11 px grid, so it stays crisp at whole multiples of this.
const uiFontPx = 11

// labelChars and valueChars are the column widths, in characters.
const (
	labelChars = 26
	valueChars = 7
)

var uiFont = sync.OnceValues(func() (*opentype.Font, error) {
	return opentype.Parse(departuremonofont.DepartureMonoOTF)
})

// metrics is the panel layout at one UI scale, in framebuffer pixels.
type metrics struct {
	scale                    float64
	face                     font.Face
	glyphW, ascent, lineH    int
	w, pad, gap              int
	tabH, tabPadX            int
	rowH, headerH, infoLineH int
	trackX0, trackX1, valueX int
	trackH, knobW, knobH     int
	scrollW, markW           int
}

func newMetrics(scale float64) (*metrics, error) {
	f, err := uiFont()
	if err != nil {
		return nil, err
	}
	// Whole multiples of the design size keep the pixel font sharp; only
	// round to the nearest one.
	px := uiFontPx * max(1, math.Round(scale))
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: px, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		return nil, err
	}
	u := func(x float64) int { return max(1, int(math.Round(x*scale))) }
	fm := face.Metrics()
	adv, _ := face.GlyphAdvance('0')
	m := &metrics{
		scale:  scale,
		face:   face,
		glyphW: adv.Ceil(),
		ascent: fm.Ascent.Ceil(),
		lineH:  (fm.Ascent + fm.Descent).Ceil(),
		pad:    u(8),
		gap:    u(4),
		trackH: u(4), knobW: u(5), knobH: u(12),
		scrollW: u(3), markW: u(3),
	}
	m.tabPadX = u(7)
	m.tabH = m.lineH + u(7)
	m.rowH = max(m.lineH+u(6), u(18))
	m.headerH = m.rowH + u(4)
	m.infoLineH = m.lineH + u(3)
	m.trackX0 = m.pad + labelChars*m.glyphW + u(8)
	m.trackX1 = m.trackX0 + u(120)
	m.valueX = m.trackX1 + u(8)
	m.w = m.valueX + valueChars*m.glyphW + m.pad
	return m, nil
}

// baseline returns the text baseline that centers a line in a box.
func (m *metrics) baseline(top, h int) int {
	return top + (h-m.lineH)/2 + m.ascent
}

var (
	colBG       = color.RGBA{24, 26, 30, 255}
	colTab      = color.RGBA{40, 43, 50, 255}
	colTabSel   = color.RGBA{70, 92, 128, 255}
	colText     = color.RGBA{215, 218, 224, 255}
	colDim      = color.RGBA{130, 136, 146, 255}
	colHeader   = color.RGBA{230, 190, 120, 255}
	colTrack    = color.RGBA{55, 59, 68, 255}
	colFill     = color.RGBA{96, 140, 200, 255}
	colFillHot  = color.RGBA{140, 185, 245, 255}
	colKnob     = color.RGBA{235, 238, 242, 255}
	colActive   = color.RGBA{36, 40, 48, 255}
	colModified = color.RGBA{230, 190, 120, 255}
)

type row struct {
	header string
	mod    *mh.Modifier // nil for a header or a bar
	bar    string       // a button bar's id, or ""
}

// panelButton is a button of a bar; on marks the chosen one.
type panelButton struct {
	label string
	on    bool
}

// buttonBar is a row of buttons the viewer sets each frame (setBar), or a
// note in their place when there are none.
type buttonBar struct {
	buttons []panelButton
	note    string
}

// barClick is a pressed button: the bar's id and the button's index.
type barClick struct {
	id string
	i  int
}

type rect struct{ x0, y0, x1, y1 int }

func (r rect) contains(x, y int) bool { return x >= r.x0 && x < r.x1 && y >= r.y0 && y < r.y1 }

// panel is the slider UI. It holds no GPU state: render draws into img and
// the caller uploads it.
//
// Sliders are MakeHuman modifiers, plus extra sliders the viewer adds
// (shaped as modifiers too) whose values sit in the same Values under
// their own IDs.
type panel struct {
	mods  *mh.Modifiers
	extra []mh.Modifier
	tabs  []string
	tab   int
	rows  map[string][]row

	m        *metrics
	tabRects []rect
	listY    int // top of the slider list
	scroll   int
	h        int

	drag  *mh.Modifier // slider being dragged, or nil
	bars  map[string]*buttonBar
	click *barClick // pressed since the last takeClick, or nil
	dirty bool
	img   *image.RGBA
	info  []string
}

func newPanel(mods *mh.Modifiers, extra []mh.Modifier) *panel {
	p := &panel{mods: mods, extra: extra, rows: map[string][]row{}, bars: map[string]*buttonBar{}, dirty: true}
	lastSection := map[string]string{}
	for _, m := range p.all() {
		if _, ok := p.rows[m.Tab]; !ok {
			p.tabs = append(p.tabs, m.Tab)
		}
		if lastSection[m.Tab] != m.Section || len(p.rows[m.Tab]) == 0 {
			p.rows[m.Tab] = append(p.rows[m.Tab], row{header: capitalize(m.Section)})
			lastSection[m.Tab] = m.Section
		}
		p.rows[m.Tab] = append(p.rows[m.Tab], row{mod: m})
	}
	return p
}

// addBar adds a button bar under a header at the top of a tab.
func (p *panel) addBar(tab, header, id string) {
	if _, ok := p.rows[tab]; !ok {
		p.tabs = append(p.tabs, tab)
	}
	p.rows[tab] = append([]row{{header: header}, {bar: id}}, p.rows[tab]...)
	p.bars[id] = &buttonBar{}
}

// setBar sets a bar's buttons, or the note shown when there are none.
func (p *panel) setBar(id string, buttons []panelButton, note string) {
	b := p.bars[id]
	if b == nil || (slices.Equal(b.buttons, buttons) && b.note == note) {
		return
	}
	b.buttons, b.note = slices.Clone(buttons), note
	p.dirty = true
	if p.m != nil {
		p.clampScroll()
	}
}

// takeClick returns the button pressed since the last call, if any.
func (p *panel) takeClick() (id string, i int, ok bool) {
	c := p.click
	p.click = nil
	if c == nil {
		return "", 0, false
	}
	return c.id, c.i, true
}

// barRects places a bar's buttons from top, wrapping them to the panel
// width.
func (p *panel) barRects(id string, top int) []rect {
	m := p.m
	var out []rect
	x, y := m.pad, top+m.gap
	for _, b := range p.bars[id].buttons {
		w := font.MeasureString(m.face, b.label).Ceil() + 2*m.tabPadX
		if x+w > m.w-m.pad && x > m.pad {
			x, y = m.pad, y+m.tabH+m.gap
		}
		out = append(out, rect{x, y, x + w, y + m.tabH})
		x += w + m.gap
	}
	return out
}

// all returns every slider: the modifiers, then the extras.
func (p *panel) all() []*mh.Modifier {
	var out []*mh.Modifier
	for i := range p.mods.List {
		out = append(out, &p.mods.List[i])
	}
	for i := range p.extra {
		out = append(out, &p.extra[i])
	}
	return out
}

// set sets a slider's value.
func (p *panel) set(vals mh.Values, m *mh.Modifier, x float64) {
	if _, ok := p.mods.Get(m.ID); ok {
		p.mods.Set(vals, m.ID, x)
		return
	}
	vals[m.ID] = min(max(x, m.Min), m.Max)
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// layout places the tab buttons, wrapping rows to the panel width.
func (p *panel) layout() {
	p.tabRects = p.tabRects[:0]
	m := p.m
	x, y := m.pad, m.pad
	for _, t := range p.tabs {
		w := font.MeasureString(m.face, t).Ceil() + 2*m.tabPadX
		if x+w > m.w-m.pad {
			x, y = m.pad, y+m.tabH+m.gap
		}
		p.tabRects = append(p.tabRects, rect{x, y, x + w, y + m.tabH})
		x += w + m.gap
	}
	p.listY = y + m.tabH + 2*m.pad + len(p.info)*m.infoLineH
}

// width returns the panel width in framebuffer pixels.
func (p *panel) width() int { return p.m.w }

// resize sets the panel height and UI scale.
func (p *panel) resize(h int, scale float64) error {
	if p.m == nil || p.m.scale != scale {
		m, err := newMetrics(scale)
		if err != nil {
			return err
		}
		p.m = m
		p.img = nil
	}
	if p.img == nil || p.h != h {
		p.h = h
		p.img = image.NewRGBA(image.Rect(0, 0, p.m.w, h))
		p.dirty = true
	}
	p.layout()
	p.clampScroll()
	return nil
}

func (p *panel) contentHeight() int {
	n := 0
	for _, r := range p.rows[p.tabs[p.tab]] {
		n += p.rowHeight(r)
	}
	return n + p.m.pad
}

func (p *panel) clampScroll() {
	maxScroll := max(0, p.contentHeight()-(p.h-p.listY))
	p.scroll = min(max(p.scroll, 0), maxScroll)
}

func (p *panel) rowHeight(r row) int {
	switch {
	case r.bar != "":
		rs := p.barRects(r.bar, 0)
		if len(rs) == 0 {
			return p.m.rowH
		}
		return rs[len(rs)-1].y1 + p.m.gap
	case r.mod == nil:
		return p.m.headerH
	}
	return p.m.rowH
}

// rowAt returns the row under list-relative y, with its top.
func (p *panel) rowAt(y int) (row, int, bool) {
	top := p.listY - p.scroll
	for _, r := range p.rows[p.tabs[p.tab]] {
		h := p.rowHeight(r)
		if y >= top && y < top+h {
			return r, top, true
		}
		top += h
	}
	return row{}, 0, false
}

// setInfo sets the status lines above the slider list, wrapped to the
// panel's width; the list moves down to make room.
func (p *panel) setInfo(lines []string) {
	if p.m != nil {
		lines = wrapLines(lines, (p.m.w-2*p.m.pad)/p.m.glyphW)
	}
	if strings.Join(lines, "\n") != strings.Join(p.info, "\n") {
		n := len(p.info)
		p.info = lines
		p.dirty = true
		if n != len(lines) && p.m != nil {
			p.layout()
			p.clampScroll()
		}
	}
}

// wrapLines wraps each line at spaces to at most n characters.
// Continuation lines keep the line's indent, plus two spaces.
func wrapLines(lines []string, n int) []string {
	var out []string
	for _, l := range lines {
		indent := strings.Repeat(" ", len(l)-len(strings.TrimLeft(l, " ")))
		for len(l) > n && n > len(indent)+8 {
			lead := len(l) - len(strings.TrimLeft(l, " "))
			cut := strings.LastIndex(l[:n+1], " ")
			if cut <= lead {
				cut = n // one long word
			}
			out = append(out, strings.TrimRight(l[:cut], " "))
			l = indent + "  " + strings.TrimLeft(l[cut:], " ")
		}
		out = append(out, l)
	}
	return out
}

// valueAt maps a track x to a modifier value.
func (p *panel) valueAt(m *mh.Modifier, x int) float64 {
	t := float64(x-p.m.trackX0) / float64(p.m.trackX1-p.m.trackX0)
	t = min(max(t, 0), 1)
	v := m.Min + t*(m.Max-m.Min)
	// Snap to the default near it, so sliders return to neutral easily.
	if math.Abs(v-m.Default) < 0.02*(m.Max-m.Min) {
		v = m.Default
	}
	return v
}

// mouse handles input at panel coordinates. It reports whether values
// changed.
func (p *panel) mouse(x, y int, leftDown, leftPressed, rightPressed bool, scroll float32, vals mh.Values, baseline mh.Values) bool {
	changed := false
	if scroll != 0 {
		p.scroll -= int(scroll * 3 * float32(p.m.rowH))
		p.clampScroll()
		p.dirty = true
	}
	if leftPressed {
		for i, r := range p.tabRects {
			if r.contains(x, y) && i != p.tab {
				p.tab, p.scroll = i, 0
				p.clampScroll()
				p.dirty = true
				return false
			}
		}
		if r, top, ok := p.rowAt(y); ok && y >= p.listY && r.mod != nil && x >= p.m.trackX0-p.m.knobW && x <= p.m.trackX1+p.m.knobW {
			p.drag = r.mod
		} else if ok && y >= p.listY && r.bar != "" {
			for i, br := range p.barRects(r.bar, top) {
				if br.contains(x, y) {
					p.click = &barClick{r.bar, i}
					p.dirty = true
				}
			}
		}
	}
	if rightPressed && y >= p.listY {
		if r, _, ok := p.rowAt(y); ok && r.mod != nil {
			m := r.mod
			def := m.Default
			if b, ok := baseline[m.ID]; ok {
				def = b
			}
			p.set(vals, m, def)
			changed = true
		}
	}
	if p.drag != nil {
		if !leftDown {
			p.drag = nil
			p.dirty = true
		} else {
			m := p.drag
			v := p.valueAt(m, x)
			if v != vals.Value(m) {
				p.set(vals, m, v)
				changed = true
			}
		}
	}
	if changed {
		p.dirty = true
	}
	return changed
}

// formatValue shows a modifier value in its natural unit where there is one.
func formatValue(m *mh.Modifier, v float64) string {
	if f, ok := extraFormat[m.ID]; ok {
		return f(v)
	}
	switch m.MacroVar {
	case "Age":
		return fmt.Sprintf("%.0f y", ageYears(v))
	case "African", "Asian", "Caucasian":
		return fmt.Sprintf("%.0f%%", 100*v)
	case "Gender":
		return fmt.Sprintf("%.0f%% M", 100*v)
	}
	if m.Kind == mh.KindBipolar {
		return fmt.Sprintf("%+.2f", v)
	}
	return fmt.Sprintf("%.2f", v)
}

// ageYears maps the Age macro to years, between MakeHuman's anchors.
func ageYears(a float64) float64 {
	switch {
	case a < 0.1875:
		return 1 + a/0.1875*10
	case a < 0.5:
		return 11 + (a-0.1875)/(0.5-0.1875)*14
	default:
		return 25 + (a-0.5)/0.5*65
	}
}

func (p *panel) fill(r rect, c color.Color) {
	draw.Draw(p.img, image.Rect(r.x0, r.y0, r.x1, r.y1).Intersect(p.img.Bounds()), image.NewUniform(c), image.Point{}, draw.Src)
}

func (p *panel) text(x, baseline int, s string, c color.Color) {
	d := font.Drawer{Dst: p.img, Src: image.NewUniform(c), Face: p.m.face, Dot: fixed.P(x, baseline)}
	d.DrawString(s)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-2] + ".."
}

// render redraws the panel if anything changed and reports whether it did.
func (p *panel) render(vals mh.Values, baseline mh.Values) bool {
	if !p.dirty || p.img == nil {
		return false
	}
	p.dirty = false
	m := p.m
	p.fill(rect{0, 0, m.w, p.h}, colBG)

	// modified[tab] marks tabs with a slider off its baseline.
	modified := map[string]bool{}
	isModified := func(d *mh.Modifier) bool {
		base := d.Default
		if b, ok := baseline[d.ID]; ok {
			base = b
		}
		return math.Abs(vals.Value(d)-base) > 1e-6
	}
	for _, d := range p.all() {
		if isModified(d) {
			modified[d.Tab] = true
		}
	}
	for i, t := range p.tabs {
		r := p.tabRects[i]
		c := colTab
		if i == p.tab {
			c = colTabSel
		}
		p.fill(r, c)
		p.text(r.x0+m.tabPadX, m.baseline(r.y0, m.tabH), t, colText)
		if modified[t] {
			p.fill(rect{r.x1 - 2*m.markW, r.y0 + m.markW, r.x1 - m.markW, r.y0 + 2*m.markW}, colModified)
		}
	}
	y := p.tabRects[len(p.tabRects)-1].y1 + m.pad
	for i, l := range p.info {
		c := colDim
		if i == 0 || strings.HasSuffix(l, ":") {
			c = colText // the first line, and headings
		}
		p.text(m.pad, m.baseline(y+i*m.infoLineH, m.infoLineH), l, c)
	}

	// The list is clipped to its own area by drawing only rows inside it.
	top := p.listY - p.scroll
	for _, r := range p.rows[p.tabs[p.tab]] {
		h := p.rowHeight(r)
		if top+h > p.listY && top < p.h {
			switch {
			case r.bar != "":
				p.drawBar(r.bar, top)
			case r.mod == nil:
				p.text(m.pad, m.baseline(top+(h-m.rowH), m.rowH), r.header, colHeader)
			default:
				p.drawSlider(r.mod, r.mod == p.drag, isModified(r.mod), top, vals)
			}
		}
		top += h
	}
	// Re-cover anything a partly scrolled row drew above the list.
	p.fill(rect{0, p.listY - m.pad, m.w, p.listY}, colBG)
	if total, view := float64(p.contentHeight()), float64(p.h-p.listY); total > view {
		// Scroll bar.
		y0 := p.listY + int(float64(p.scroll)/total*view)
		y1 := y0 + int(view/total*view)
		p.fill(rect{m.w - m.scrollW - 1, y0, m.w - 1, y1}, colTrack)
	}
	return true
}

func (p *panel) drawBar(id string, top int) {
	m := p.m
	b := p.bars[id]
	if len(b.buttons) == 0 {
		p.text(m.pad, m.baseline(top, m.rowH), truncate(b.note, (m.w-2*m.pad)/m.glyphW), colDim)
		return
	}
	for i, r := range p.barRects(id, top) {
		c := colTab
		if b.buttons[i].on {
			c = colTabSel
		}
		p.fill(r, c)
		p.text(r.x0+m.tabPadX, m.baseline(r.y0, m.tabH), b.buttons[i].label, colText)
	}
}

func (p *panel) drawSlider(d *mh.Modifier, hot, modified bool, top int, vals mh.Values) {
	m := p.m
	if hot {
		p.fill(rect{0, top, m.w, top + m.rowH}, colActive)
	}
	lc := colDim
	if modified {
		lc = colText
	}
	base := m.baseline(top, m.rowH)
	p.text(m.pad, base, truncate(d.Label, labelChars), lc)

	cy := top + m.rowH/2
	th := m.trackH / 2
	p.fill(rect{m.trackX0, cy - th, m.trackX1, cy - th + m.trackH}, colTrack)
	v := vals.Value(d)
	pos := func(x float64) int {
		return m.trackX0 + int(math.Round((x-d.Min)/(d.Max-d.Min)*float64(m.trackX1-m.trackX0)))
	}
	x0, xv := pos(d.Default), pos(v)
	fc := colFill
	if hot {
		fc = colFillHot
	}
	p.fill(rect{min(x0, xv), cy - th, max(x0, xv) + 1, cy - th + m.trackH}, fc)
	p.fill(rect{x0, cy - m.trackH, x0 + max(1, m.knobW/4), cy + m.trackH}, colDim)
	p.fill(rect{xv - m.knobW/2, cy - m.knobH/2, xv - m.knobW/2 + m.knobW, cy - m.knobH/2 + m.knobH}, colKnob)
	p.text(m.valueX, base, formatValue(d, v), lc)
}
