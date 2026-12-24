package main

import (
	"fmt"
	"math"
	"strings"
	"sync"

	"github.com/ahmedtd/gogames/embeddedassets/departuremonofont"
	"github.com/ahmedtd/gogames/lib/imui"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/gogpu/gogpu/input"
	"golang.org/x/image/font/opentype"
)

// uiFontPx is Departure Mono's design size: it is a pixel font drawn on an
// 11 px grid, so it stays crisp at whole multiples of this.
const uiFontPx = 11

// labelChars and valueChars are the slider columns' widths, in
// characters.
const (
	labelChars = 26
	valueChars = 7
)

var uiFont = sync.OnceValues(func() (*opentype.Font, error) {
	return opentype.Parse(departuremonofont.DepartureMonoOTF)
})

// newUI makes the viewer's UI context.
func newUI() (*imui.Context, error) {
	f, err := uiFont()
	if err != nil {
		return nil, err
	}
	return imui.New(imui.FontConfig{Font: f, Size: uiFontPx, Pixel: true})
}

type row struct {
	header string
	mod    *mh.Modifier // nil for a header
}

// panel is the slider panel at the window's right: tabs of sliders in
// sections, under the viewer's status lines.
//
// Sliders are MakeHuman modifiers, plus extra sliders the viewer adds
// (shaped as modifiers too) whose values sit in the same Values under
// their own IDs. A tab can also have other widgets above its sliders
// (addTop).
type panel struct {
	mods  *mh.Modifiers
	extra []mh.Modifier
	tabs  []string
	tab   int
	rows  map[string][]row
	top   map[string]func(*imui.Context)
}

func newPanel(mods *mh.Modifiers, extra []mh.Modifier) *panel {
	p := &panel{mods: mods, extra: extra, rows: map[string][]row{}, top: map[string]func(*imui.Context){}}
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

// addTop draws f at the top of a tab, above its sliders.
func (p *panel) addTop(tab string, f func(*imui.Context)) {
	if _, ok := p.rows[tab]; !ok {
		p.tabs = append(p.tabs, tab)
		p.rows[tab] = nil
	}
	p.top[tab] = f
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

// panelGeom is the panel's columns at ui's scale, in pixels.
type panelGeom struct{ label, value, width float32 }

func geom(ui *imui.Context) panelGeom {
	g := ui.TextWidth("0")
	gap := ui.Px(ui.Style.SliderGap)
	label, value := labelChars*g, valueChars*g
	return panelGeom{
		label: label,
		value: value,
		width: 2*ui.Px(ui.Style.WindowPadding) + label + 2*gap + ui.Px(120) + value,
	}
}

// width returns the panel's width in framebuffer pixels at ui's scale.
func (p *panel) width(ui *imui.Context) int { return int(geom(ui).width) }

// baseValue is the value a slider resets to: its baseline's, or its
// default.
func baseValue(m *mh.Modifier, baseline mh.Values) float64 {
	if b, ok := baseline[m.ID]; ok {
		return b
	}
	return m.Default
}

// draw lays out the panel in r, with the info lines above the sliders,
// and reports whether a slider changed vals.
func (p *panel) draw(ui *imui.Context, r imui.Rect, info []string, vals, baseline mh.Values) bool {
	g := geom(ui)
	isModified := func(d *mh.Modifier) bool { return math.Abs(vals.Value(d)-baseValue(d, baseline)) > 1e-6 }
	ui.Begin("panel", r, 0)
	defer ui.End()
	ui.SetLabelWidth(g.label)

	// Tabs, marked when a slider in them is off its baseline.
	modified := map[string]bool{}
	for _, d := range p.all() {
		if isModified(d) {
			modified[d.Tab] = true
		}
	}
	tabs := make([]imui.Tab, len(p.tabs))
	for i, t := range p.tabs {
		tabs[i] = imui.Tab{Label: t, Marked: modified[t]}
	}
	ui.TabBar("tabs", tabs, &p.tab)
	ui.Spacing()

	// The status lines scroll on their own when they are long, leaving
	// most of the panel to the tab.
	dim, bright := ui.Style.Colors.TextDim, ui.Style.Colors.Text
	ui.BeginChildFit("info", float32(math.Round(float64(r.H()*2/5))))
	for i, l := range info {
		c := dim
		if i == 0 || strings.HasSuffix(l, ":") {
			c = bright // the first line, and headings
		}
		ui.TextWrappedColored(c, l)
	}
	ui.EndChild()

	tab := p.tabs[p.tab]
	ui.BeginChild("list/"+tab, 0)
	defer ui.EndChild()
	if f := p.top[tab]; f != nil {
		f(ui)
	}
	changed := false
	for _, row := range p.rows[tab] {
		if row.mod == nil {
			ui.SeparatorText(row.header)
			continue
		}
		m := row.mod
		x := vals.Value(m)
		o := imui.SliderOpts{
			Default:    m.Default,
			Snap:       0.02, // so sliders return to neutral easily
			Reset:      baseValue(m, baseline),
			Format:     func(v float64) string { return formatValue(m, v) },
			Bright:     isModified(m),
			LabelWidth: g.label,
			ValueWidth: g.value,
		}
		if ui.Slider(m.Label+"##"+m.ID, &x, m.Min, m.Max, o) {
			p.set(vals, m, x)
			changed = true
		}
		ui.SetItemTooltip(m.ID + "\nRight-click resets it.")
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

// uiKeys are the keys the UI's text fields use, by imui.Key.
var uiKeys = [imui.NumKeys]input.Key{
	imui.KeyLeft:      input.KeyLeft,
	imui.KeyRight:     input.KeyRight,
	imui.KeyHome:      input.KeyHome,
	imui.KeyEnd:       input.KeyEnd,
	imui.KeyBackspace: input.KeyBackspace,
	imui.KeyDelete:    input.KeyDelete,
	imui.KeyEnter:     input.KeyEnter,
	imui.KeyEscape:    input.KeyEscape,
}

// typedText gathers the text typed between frames; the platform hands
// it over in a callback.
type typedText struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (t *typedText) add(s string) {
	t.mu.Lock()
	t.buf.WriteString(s)
	t.mu.Unlock()
}

func (t *typedText) take() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.buf.String()
	t.buf.Reset()
	return s
}
