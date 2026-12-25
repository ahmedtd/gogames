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

// viewMode is the panel's top-level mode, chosen by the buttons at its
// top (docs/viewer-ui.md).
type viewMode int

const (
	modeBody viewMode = iota
	modePose
	modeView
	modeGarment
	numModes
)

var modeNames = [numModes]string{"BodyParams", "Pose", "View", "Garment"}

// modeByName finds a mode by its name, any case; "body" is BodyParams.
func modeByName(s string) (viewMode, bool) {
	for m, n := range modeNames {
		if strings.EqualFold(s, n) {
			return viewMode(m), true
		}
	}
	if strings.EqualFold(s, "body") {
		return modeBody, true
	}
	return 0, false
}

// panel is the tool panel at the window's right: the mode buttons, a
// status line, and the mode's content.
//
// BodyParams is a tree of the sliders, in groups and sections. Sliders
// are MakeHuman modifiers, plus extra sliders the viewer adds (shaped as
// modifiers too) whose values sit in the same Values under their own
// IDs. The other modes draw what the viewer gives them (modeUI).
type panel struct {
	mods  *mh.Modifiers
	extra []mh.Modifier
	// groups are the sliders' groups (a modifier's Tab), in order, and
	// rows each group's sections and sliders.
	groups []string
	rows   map[string][]row
	// groupTop draws widgets at the top of a group, above its sliders;
	// bodyTop at the top of BodyParams.
	groupTop map[string]func(*imui.Context)
	bodyTop  func(*imui.Context)

	mode   viewMode
	modeUI [numModes]func(*imui.Context)
	// onMode is called when a mode button changes the mode.
	onMode func(from, to viewMode)
}

// bodyGroup reports whether a slider group is shown in BodyParams: the
// clothing settings are the Garment mode's.
func bodyGroup(g string) bool { return g != "Clothing" }

func newPanel(mods *mh.Modifiers, extra []mh.Modifier) *panel {
	p := &panel{mods: mods, extra: extra, rows: map[string][]row{}, groupTop: map[string]func(*imui.Context){}}
	lastSection := map[string]string{}
	for _, m := range p.all() {
		if _, ok := p.rows[m.Tab]; !ok {
			p.groups = append(p.groups, m.Tab)
		}
		if lastSection[m.Tab] != m.Section || len(p.rows[m.Tab]) == 0 {
			p.rows[m.Tab] = append(p.rows[m.Tab], row{header: capitalize(m.Section)})
			lastSection[m.Tab] = m.Section
		}
		p.rows[m.Tab] = append(p.rows[m.Tab], row{mod: m})
	}
	return p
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

// treeDepth is how deep, in tree levels, BodyParams' sliders sit; the
// panel is widened for it.
const treeDepth = 2

// panelGeom is the panel's columns at ui's scale, in pixels.
type panelGeom struct{ label, value, width float32 }

func geom(ui *imui.Context) panelGeom {
	g := ui.TextWidth("0")
	gap := ui.Px(ui.Style.SliderGap)
	label, value := labelChars*g, valueChars*g
	return panelGeom{
		label: label,
		value: value,
		width: 2*ui.Px(ui.Style.WindowPadding) + label + 2*gap + ui.Px(120) + value + treeDepth*ui.FrameHeight(),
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

func isModified(m *mh.Modifier, vals, baseline mh.Values) bool {
	return math.Abs(vals.Value(m)-baseValue(m, baseline)) > 1e-6
}

// draw lays out the panel in r, with the status lines under the mode
// buttons and the mode's key help in a node of its own, and reports
// whether a slider changed vals.
func (p *panel) draw(ui *imui.Context, r imui.Rect, status, keys []string, vals, baseline mh.Values) bool {
	g := geom(ui)
	ui.Begin("panel", r, 0)
	defer ui.End()
	ui.SetLabelWidth(g.label)

	ui.BeginFlow()
	for m := range numModes {
		if ui.ToggleButton(modeNames[m]+"##mode", m == p.mode) && m != p.mode {
			from := p.mode
			p.mode = m
			if p.onMode != nil {
				p.onMode(from, m)
			}
		}
	}
	ui.EndFlow()
	ui.Spacing()
	dim := ui.Style.Colors.TextDim
	for _, l := range status {
		ui.TextWrappedColored(dim, l)
	}

	ui.BeginChild("list/"+modeNames[p.mode], 0)
	defer ui.EndChild()
	changed := false
	if p.mode == modeBody {
		changed = p.bodyTree(ui, vals, baseline)
	} else if f := p.modeUI[p.mode]; f != nil {
		f(ui)
	}
	if len(keys) > 0 {
		ui.Spacing()
		if ui.TreeNode("Keys##"+modeNames[p.mode], imui.TreeOpts{}).Open {
			for _, l := range keys {
				c := dim
				if strings.HasSuffix(l, ":") {
					c = ui.Style.Colors.Text
				}
				ui.TextWrappedColored(c, l)
			}
			ui.TreePop()
		}
	}
	return changed
}

// bodyTree is BodyParams: its top widgets, then a node per slider group,
// each with a node per section (unless it has one) holding its sliders.
func (p *panel) bodyTree(ui *imui.Context, vals, baseline mh.Values) bool {
	if p.bodyTop != nil {
		p.bodyTop(ui)
	}
	changed := false
	for _, grp := range p.groups {
		if !bodyGroup(grp) {
			continue
		}
		rows := p.rows[grp]
		// Its sections: the header rows' indices.
		var heads []int
		marked := false
		for i, r := range rows {
			if r.mod == nil {
				heads = append(heads, i)
			} else if isModified(r.mod, vals, baseline) {
				marked = true
			}
		}
		if !ui.TreeNode(grp+"##group", imui.TreeOpts{Marked: marked, DefaultOpen: grp == p.groups[0]}).Open {
			continue
		}
		if f := p.groupTop[grp]; f != nil {
			f(ui)
		}
		if len(heads) <= 1 {
			for _, r := range rows {
				if r.mod != nil && p.slider(ui, r.mod, vals, baseline, 1) {
					changed = true
				}
			}
			ui.TreePop()
			continue
		}
		for h, start := range heads {
			end := len(rows)
			if h+1 < len(heads) {
				end = heads[h+1]
			}
			sec := rows[start+1 : end]
			mk := false
			for _, r := range sec {
				mk = mk || isModified(r.mod, vals, baseline)
			}
			if ui.TreeNode(rows[start].header+"##"+grp, imui.TreeOpts{Marked: mk}).Open {
				for _, r := range sec {
					if p.slider(ui, r.mod, vals, baseline, 2) {
						changed = true
					}
				}
				ui.TreePop()
			}
		}
		ui.TreePop()
	}
	return changed
}

// slider draws modifier m's slider, depth tree levels in, and reports
// whether it changed vals.
func (p *panel) slider(ui *imui.Context, m *mh.Modifier, vals, baseline mh.Values, depth int) bool {
	g := geom(ui)
	x := vals.Value(m)
	o := imui.SliderOpts{
		Default:    m.Default,
		Snap:       0.02, // so sliders return to neutral easily
		Reset:      baseValue(m, baseline),
		Format:     func(v float64) string { return formatValue(m, v) },
		Bright:     isModified(m, vals, baseline),
		LabelWidth: g.label - float32(max(0, depth-treeDepth))*ui.FrameHeight(),
		ValueWidth: g.value,
	}
	changed := false
	if ui.Slider(m.Label+"##"+m.ID, &x, m.Min, m.Max, o) {
		p.set(vals, m, x)
		changed = true
	}
	ui.SetItemTooltip(m.ID + "\nRight-click resets it.")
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
