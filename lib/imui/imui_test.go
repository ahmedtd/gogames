package imui

import (
	"slices"
	"strings"
	"testing"

	"github.com/ahmedtd/gogames/lib/assets/departuremonofont"
	"github.com/ahmedtd/gogames/lib/datadir"
	"golang.org/x/image/font/opentype"
)

func newTestContext(t *testing.T) *Context {
	t.Helper()
	dataDir, err := datadir.Find()
	if err != nil {
		t.Fatal(err)
	}
	otf, err := departuremonofont.LoadOTF(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	f, err := opentype.Parse(otf)
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(FontConfig{Font: f, Size: 11, Pixel: true})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// frame runs one frame of a window filling 300x400 with ui in it.
func frame(c *Context, in Input, ui func()) *DrawList {
	c.NewFrame(in, 300, 400)
	c.Begin("win", Rect{0, 0, 300, 400}, 0)
	ui()
	c.End()
	return c.EndFrame()
}

func mid(r Rect) (float32, float32) { return (r.X0 + r.X1) / 2, (r.Y0 + r.Y1) / 2 }

func at(x, y float32, down bool) Input {
	in := Input{MouseX: x, MouseY: y}
	in.Down[MouseLeft] = down
	return in
}

func TestButtonClick(t *testing.T) {
	c := newTestContext(t)
	var clicks int
	ui := func() {
		if c.Button("Go") {
			clicks++
		}
	}
	frame(c, at(-1, -1, false), ui)
	it, ok := c.FindItem("Go")
	if !ok {
		t.Fatal("no Go button")
	}
	x, y := mid(it.Rect)
	frame(c, at(x, y, true), ui)
	if clicks != 0 {
		t.Fatal("clicked on press")
	}
	if !c.AnyActive() || !c.WantMouse() {
		t.Error("a held button isn't active")
	}
	frame(c, at(x, y, false), ui)
	if clicks != 1 {
		t.Fatalf("%d clicks after a release", clicks)
	}
	// Press on it, release off it: no click.
	frame(c, at(x, y, true), ui)
	frame(c, at(x, y+100, false), ui)
	if clicks != 1 {
		t.Errorf("%d clicks after releasing elsewhere", clicks)
	}
	// Press elsewhere and drag onto it: no click.
	frame(c, at(x, y+100, true), ui)
	frame(c, at(x, y, true), ui)
	frame(c, at(x, y, false), ui)
	if clicks != 1 {
		t.Errorf("%d clicks after dragging onto it", clicks)
	}
}

func TestHiddenLabel(t *testing.T) {
	c := newTestContext(t)
	var a, b ID
	frame(c, Input{}, func() {
		c.Button("Reset##one")
		a = c.LastItem().ID
		c.Button("Reset##two")
		b = c.LastItem().ID
	})
	if a == b {
		t.Error("## labels share an ID")
	}
	if it, _ := c.FindItem("Reset"); it.ID != a {
		t.Errorf("shown label %q", it.Label)
	}
}

func TestSlider(t *testing.T) {
	c := newTestContext(t)
	v := 0.3
	o := SliderOpts{Default: 0.5, Snap: 0.02, Reset: 0.25}
	var changed bool
	ui := func() { changed = c.Slider("Size", &v, 0, 1, o) }
	frame(c, Input{}, ui)
	it, _ := c.FindItem("Size")
	r := it.Rect
	// The groove spans the row between the columns.
	lw := float32(int(r.W()*2/5 + 0.5))
	tx0, tx1 := r.X0+lw+c.m.sliderGap, r.X1-c.font.Measure("-0.00")-c.m.sliderGap
	_, y := mid(r)

	frame(c, at(tx0+0.75*(tx1-tx0), y, true), ui)
	if !changed || v < 0.74 || v > 0.76 {
		t.Fatalf("pressing 3/4 along: %v (changed %v)", v, changed)
	}
	// The drag keeps going off the window, clamped.
	frame(c, at(1000, y+500, true), ui)
	if v != 1 {
		t.Errorf("dragged right off the window: %v", v)
	}
	if !c.WantMouse() {
		t.Error("a drag off the window doesn't want the mouse")
	}
	// Near the default it snaps.
	frame(c, at(tx0+0.51*(tx1-tx0), y, true), ui)
	if v != 0.5 {
		t.Errorf("near the default: %v", v)
	}
	frame(c, at(tx0, y, false), ui)
	if c.AnyActive() {
		t.Error("still active after the release")
	}
	// A right-click resets it.
	in := at(r.X0+1, y, false)
	in.Down[MouseRight] = true
	frame(c, in, ui)
	if !changed || v != 0.25 {
		t.Errorf("right-click: %v", v)
	}
	// A press on the label doesn't drag.
	frame(c, Input{}, ui)
	frame(c, at(r.X0+1, y, true), ui)
	if changed || c.AnyActive() {
		t.Error("a press on the label grabbed the slider")
	}
}

func TestTabBar(t *testing.T) {
	c := newTestContext(t)
	tabs := []Tab{{Label: "One"}, {Label: "Two", Marked: true}}
	sel := 0
	var changed bool
	ui := func() { changed = c.TabBar("tabs", tabs, &sel) }
	frame(c, Input{}, ui)
	it, _ := c.FindItem("Two")
	x, y := mid(it.Rect)
	frame(c, at(x, y, true), ui)
	frame(c, at(x, y, false), ui)
	if !changed || sel != 1 {
		t.Errorf("selected %d (changed %v)", sel, changed)
	}
}

func TestFlowWraps(t *testing.T) {
	c := newTestContext(t)
	frame(c, Input{}, func() {
		c.BeginFlow()
		for i := range 20 {
			c.PushIDInt(i)
			c.Button("Leather")
			c.PopID()
		}
		c.EndFlow()
		c.Text("after")
	})
	var rows []float32
	var bottom float32
	for _, it := range c.Items() {
		if it.Label != "Leather" {
			continue
		}
		if it.Rect.X1 > 300-c.m.windowPad {
			t.Errorf("button at %v runs past the content edge", it.Rect)
		}
		if !slices.Contains(rows, it.Rect.Y0) {
			rows = append(rows, it.Rect.Y0)
		}
		bottom = max(bottom, it.Rect.Y1)
	}
	if len(rows) < 3 {
		t.Errorf("%d rows of buttons", len(rows))
	}
	if txt := c.dl.Vtx; len(txt) == 0 {
		t.Fatal("nothing drawn")
	}
}

func TestChildScroll(t *testing.T) {
	c := newTestContext(t)
	var clicked []int
	ui := func() {
		c.Text("header")
		c.BeginChild("list", 0)
		for i := range 100 {
			c.PushIDInt(i)
			if c.Button("Item") {
				clicked = append(clicked, i)
			}
			c.PopID()
		}
		c.EndChild()
	}
	frame(c, Input{}, ui)
	// Scroll down a lot: clamped to the content.
	in := at(100, 200, false)
	in.Wheel = -1000
	frame(c, in, ui)
	frame(c, at(100, 200, false), ui)
	items := c.Items()
	last := items[len(items)-1].Rect
	if last.Y1 > 400 || last.Y1 < 400-2*c.m.windowPad-c.m.frameH {
		t.Errorf("scrolled to the end, the last item is at %v", last)
	}
	// Items scrolled above the list lie under the header: clicking it
	// presses none of them.
	x, y := float32(100), c.m.windowPad+1
	frame(c, at(x, y, true), ui)
	frame(c, at(x, y, false), ui)
	if len(clicked) != 0 {
		t.Errorf("clicked %v through the clip", clicked)
	}
	// A visible one clicks.
	x, y = mid(last)
	frame(c, at(x, y, true), ui)
	frame(c, at(x, y, false), ui)
	if !slices.Equal(clicked, []int{99}) {
		t.Errorf("clicked %v", clicked)
	}
	// Drawing is clipped to the list: nothing drawn above it but the
	// header and window.
	dl := frame(c, Input{}, ui)
	var clipped bool
	for _, cmd := range dl.Cmds {
		if cmd.Clip.Y0 > 0 {
			clipped = true
		}
	}
	if !clipped {
		t.Error("no command clipped to the list")
	}
}

func TestNoInputs(t *testing.T) {
	c := newTestContext(t)
	c.NewFrame(at(10, 10, false), 300, 400)
	c.Begin("view", Rect{0, 0, 100, 100}, NoInputs|NoBackground)
	c.End()
	if c.WantMouse() {
		t.Error("a NoInputs window wants the mouse")
	}
	c.Begin("panel", Rect{0, 0, 100, 100}, 0)
	c.End()
	if !c.WantMouse() {
		t.Error("a window under the mouse doesn't want it")
	}
	c.EndFrame()
}

func TestWrap(t *testing.T) {
	c := newTestContext(t)
	f := c.font
	g := f.Measure("0")
	got := f.Wrap("  Left-drag marks triangles that may lift off the skin\nshort", 24*g)
	want := []string{"  Left-drag marks", "    triangles that may", "    lift off the skin", "short"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	got = f.Wrap("  aa "+strings.Repeat("x", 50), 20*g)
	for _, l := range got {
		if len(l) > 20 {
			t.Errorf("%q is longer than 20", l)
		}
	}
	if len(got) > 6 {
		t.Errorf("%d lines: %q", len(got), got)
	}
}

func TestTruncate(t *testing.T) {
	c := newTestContext(t)
	f := c.font
	g := f.Measure("0")
	if s := f.Truncate("short", 10*g); s != "short" {
		t.Errorf("%q", s)
	}
	if s := f.Truncate("a rather long label", 10*g); s != "a rather.." {
		t.Errorf("%q", s)
	}
}

func TestAtlasGrows(t *testing.T) {
	c := newTestContext(t)
	f := c.font
	img, gen := f.Atlas()
	h := img.Bounds().Dy()
	// Rasterise every printable glyph the font has.
	var sb strings.Builder
	for r := rune(32); r < 0x2600; r++ {
		sb.WriteRune(r)
	}
	f.Measure(sb.String())
	img2, gen2 := f.Atlas()
	if gen2 == gen || img2.Bounds().Dy() <= h {
		t.Errorf("atlas %dx%d gen %d after many glyphs (was height %d, gen %d)", img2.Bounds().Dx(), img2.Bounds().Dy(), gen2, h, gen)
	}
	// The white block is still white.
	if img2.Pix[3] != 255 || img2.Pix[0] != 255 {
		t.Error("lost the white texel")
	}
}

func TestScale(t *testing.T) {
	c := newTestContext(t)
	w1 := c.TextWidth("0")
	if err := c.SetScale(1.4); err != nil {
		t.Fatal(err)
	}
	if w := c.TextWidth("0"); w != w1 {
		t.Errorf("a pixel font at 1.4 isn't kept at 1x: %v vs %v", w, w1)
	}
	if err := c.SetScale(2); err != nil {
		t.Fatal(err)
	}
	if w := c.TextWidth("0"); w != 2*w1 {
		t.Errorf("at 2x a glyph is %v, at 1x %v", w, w1)
	}
}

func TestUnbalancedPanics(t *testing.T) {
	c := newTestContext(t)
	defer func() {
		if recover() == nil {
			t.Error("EndFrame inside a window didn't panic")
		}
	}()
	c.NewFrame(Input{}, 100, 100)
	c.Begin("w", Rect{0, 0, 100, 100}, 0)
	c.EndFrame()
}
