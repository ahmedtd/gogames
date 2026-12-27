package imui

import (
	"math"
	"testing"
)

// clickOn presses and releases the left button on the item showing
// label, which the last frame laid out.
func clickOn(t *testing.T, c *Context, label string, ui func()) {
	t.Helper()
	it, ok := c.FindItem(label)
	if !ok {
		t.Fatalf("no %q", label)
	}
	x, y := mid(it.Rect)
	frame(c, at(x, y, true), ui)
	frame(c, at(x, y, false), ui)
}

func TestCheckbox(t *testing.T) {
	c := newTestContext(t)
	v := false
	var changed bool
	ui := func() { changed = c.Checkbox("Spin", &v) }
	frame(c, Input{}, ui)
	clickOn(t, c, "Spin", ui)
	if !v || !changed {
		t.Errorf("after a click: %v (changed %v)", v, changed)
	}
	clickOn(t, c, "Spin", ui)
	if v {
		t.Error("a second click left it checked")
	}
}

func TestCombo(t *testing.T) {
	c := newTestContext(t)
	sel := 2
	var changed bool
	under := 0.5
	items := []string{"rest", "walk", "sit"}
	ui := func() {
		changed = c.Combo("Pose", &sel, items)
		// A slider the list opens over.
		c.Slider("Below", &under, 0, 1, SliderOpts{})
	}
	frame(c, Input{}, ui)
	clickOn(t, c, "Pose", ui)
	if _, ok := c.FindItem("sit"); !ok {
		t.Fatal("the list didn't open")
	}
	if c.popup == 0 {
		t.Fatal("no popup open")
	}
	// The list covers the button: a click there picks from the list.
	below, _ := c.FindItem("Below")
	rest, _ := c.FindItem("rest")
	if !rest.Rect.Overlaps(below.Rect) {
		t.Fatalf("list item %v doesn't cover the slider %v", rest.Rect, below.Rect)
	}
	x, y := mid(rest.Rect.Intersect(below.Rect))
	frame(c, at(x, y, true), ui)
	frame(c, at(x, y, false), ui)
	if sel != 0 || !changed {
		t.Errorf("picked %d (changed %v)", sel, changed)
	}
	if under != 0.5 {
		t.Error("the click went through the list to the slider")
	}
	frame(c, Input{}, ui)
	if _, ok := c.FindItem("sit"); ok {
		t.Error("the list stayed open after a pick")
	}

	// Open it again; a click elsewhere closes it and goes no further.
	clickOn(t, c, "Pose", ui)
	frame(c, at(250, 390, true), ui)
	frame(c, at(250, 390, false), ui)
	frame(c, Input{}, ui)
	if _, ok := c.FindItem("sit"); ok {
		t.Error("a click outside left the list open")
	}
	if sel != 0 {
		t.Errorf("the click outside picked %d", sel)
	}
}

func TestOverlayDrawnLast(t *testing.T) {
	c := newTestContext(t)
	sel := 0
	ui := func() {
		c.Combo("Pose", &sel, []string{"a", "b"})
		c.Button("after")
	}
	frame(c, Input{}, ui)
	clickOn(t, c, "Pose", ui)
	dl := frame(c, Input{}, ui)
	// The popup's background is the overlay's first triangle: it must
	// come after everything in the window.
	pr := c.popupRect
	last := -1
	for i := 0; i < len(dl.Idx); i += 3 {
		v := dl.Vtx[dl.Idx[i]]
		if v.X == pr.X0 && v.Y == pr.Y0 {
			last = i
		}
	}
	if last < 0 {
		t.Fatal("no popup background drawn")
	}
	btn, _ := c.FindItem("after")
	for i := last; i < len(dl.Idx); i += 3 {
		v := dl.Vtx[dl.Idx[i]]
		if v.X == btn.Rect.X0 && v.Y == btn.Rect.Y0 {
			t.Fatal("the button is drawn after the popup")
		}
	}
}

func TestTooltip(t *testing.T) {
	c := newTestContext(t)
	ui := func() {
		c.Button("Go")
		c.SetItemTooltip("does a thing")
	}
	frame(c, Input{}, ui)
	it, _ := c.FindItem("Go")
	x, y := mid(it.Rect)
	in := at(x, y, false)
	in.Dt = 0.1
	tooltip := func() bool { return len(c.lists[2].Idx) > 0 }
	frame(c, in, ui)
	if tooltip() {
		t.Fatal("a tooltip at once")
	}
	for range 6 {
		frame(c, in, ui)
	}
	if !tooltip() {
		t.Fatal("no tooltip after resting")
	}
	// Moving off hides it.
	in.MouseX = 290
	frame(c, in, ui)
	if tooltip() {
		t.Error("the tooltip stayed")
	}
}

// typeText runs a frame typing text; press, frames pressing a key and
// letting it go.
func typeText(c *Context, ui func(), text string) {
	frame(c, Input{MouseX: -1, MouseY: -1, Text: text}, ui)
}

func press(c *Context, ui func(), k Key) {
	in := Input{MouseX: -1, MouseY: -1}
	in.Keys[k] = true
	frame(c, in, ui)
	frame(c, Input{MouseX: -1, MouseY: -1}, ui)
}

func TestInputText(t *testing.T) {
	c := newTestContext(t)
	s := "bodice"
	var changed bool
	ui := func() { changed = c.InputText("Name", &s) }
	frame(c, Input{}, ui)
	if c.WantKeyboard() {
		t.Fatal("wants the keyboard before a click")
	}
	clickOn(t, c, "Name", ui)
	if !c.WantKeyboard() {
		t.Fatal("no focus after a click")
	}
	press(c, ui, KeyEnd)
	typeText(c, ui, "2")
	press(c, ui, KeyBackspace)
	press(c, ui, KeyBackspace)
	typeText(c, ui, "é!")
	if s != "bodice" {
		t.Fatalf("edited %q before Enter", s)
	}
	in := Input{MouseX: -1, MouseY: -1}
	in.Keys[KeyEnter] = true
	frame(c, in, ui)
	if s != "bodicé!" || !changed {
		t.Fatalf("after Enter: %q (changed %v)", s, changed)
	}
	if !c.WantKeyboard() {
		t.Error("let the program see the Enter it took")
	}
	frame(c, Input{}, ui)
	if c.WantKeyboard() {
		t.Error("kept focus after Enter")
	}

	// Escape drops an edit.
	clickOn(t, c, "Name", ui)
	typeText(c, ui, "xyz")
	press(c, ui, KeyEscape)
	if s != "bodicé!" {
		t.Errorf("after Escape: %q", s)
	}
	// A click elsewhere keeps one.
	clickOn(t, c, "Name", ui)
	press(c, ui, KeyHome)
	typeText(c, ui, "a ")
	frame(c, at(290, 390, true), ui)
	if s != "a bodicé!" || !changed {
		t.Errorf("after clicking away: %q (changed %v)", s, changed)
	}
}

func TestInputTextFocusMoves(t *testing.T) {
	c := newTestContext(t)
	a, b := "one", "two"
	ui := func() {
		c.InputText("A", &a)
		c.InputText("B", &b)
	}
	frame(c, Input{}, ui)
	// Edit B, then click A (laid out before B): B keeps its edit.
	clickOn(t, c, "B", ui)
	press(c, ui, KeyEnd)
	typeText(c, ui, "!")
	clickOn(t, c, "A", ui)
	frame(c, Input{}, ui)
	if b != "two!" {
		t.Errorf("B is %q", b)
	}
	if c.focus == 0 {
		t.Error("A didn't take focus")
	}
	press(c, ui, KeyEnd)
	typeText(c, ui, "?")
	press(c, ui, KeyEnter)
	if a != "one?" {
		t.Errorf("A is %q", a)
	}
}

func TestKeyRepeat(t *testing.T) {
	c := newTestContext(t)
	s := "abcdefghij"
	ui := func() { c.InputText("Name", &s) }
	frame(c, Input{}, ui)
	clickOn(t, c, "Name", ui)
	press(c, ui, KeyEnd)
	in := Input{MouseX: -1, MouseY: -1, Dt: 0.02}
	in.Keys[KeyBackspace] = true
	// 0.4 s to the first repeat, then one each 0.04 s: held for 0.5 s,
	// that is the press and about three repeats.
	for range 25 {
		frame(c, in, ui)
	}
	in.Keys[KeyBackspace] = false
	in.Keys[KeyEnter] = true
	frame(c, in, ui)
	if n := 10 - len(s); n < 3 || n > 5 {
		t.Errorf("deleted %d characters holding Backspace 0.5 s: %q", n, s)
	}
}

func TestColorEdit(t *testing.T) {
	c := newTestContext(t)
	col := [3]float64{1, 0, 0}
	var changed bool
	ui := func() { changed = c.ColorEdit("Paint", &col) }
	frame(c, Input{}, ui)
	it, _ := c.FindItem("Paint")
	// The swatch is right of the label column.
	sx := it.Rect.X0 + c.labelWidth(it.Rect) + c.m.sliderGap + c.m.frameH
	_, sy := mid(it.Rect)
	frame(c, at(sx, sy, true), ui)
	frame(c, at(sx, sy, false), ui)
	sq, ok := c.FindItem("")
	if !ok {
		t.Fatal("no picker")
	}
	// The square's bottom left is black.
	frame(c, at(sq.Rect.X0+1, sq.Rect.Y1-1, true), ui)
	if !changed || col[0] > 0.02 || col[1] > 0.02 {
		t.Errorf("bottom left: %v (changed %v)", col, changed)
	}
	// Top right is the hue, red.
	frame(c, at(sq.Rect.X1-1, sq.Rect.Y0, true), ui)
	if col[0] < 0.98 || col[1] > 0.02 || col[2] > 0.02 {
		t.Errorf("top right: %v", col)
	}
	frame(c, at(sq.Rect.X1-1, sq.Rect.Y0, false), ui)
	if h := Hex(col); h[:3] != "#ff" {
		t.Errorf("hex %s", h)
	}
}

func TestHSV(t *testing.T) {
	for _, c := range [][3]float64{{1, 0, 0}, {0.2, 0.5, 0.9}, {0.5, 0.5, 0.5}, {0, 0, 0}, {0.9, 0.1, 0.6}} {
		got := RGB(HSV(c))
		for i := range 3 {
			if math.Abs(got[i]-c[i]) > 1e-9 {
				t.Errorf("%v -> %v -> %v", c, HSV(c), got)
				break
			}
		}
	}
}

// TestCanvas: a press on a canvas holds it while the pointer leaves it,
// a right press over it is reported, and the release ends the hold.
func TestCanvas(t *testing.T) {
	c := newTestContext(t)
	var cv Canvas
	ui := func() { cv = c.Canvas("strip", 0, 40) }
	frame(c, Input{}, ui)
	if cv.Rect.H() != 40 || cv.Rect.W() <= 0 {
		t.Fatalf("canvas %+v", cv.Rect)
	}
	x, y := mid(cv.Rect)
	frame(c, at(x, y, true), ui)
	if !cv.Held || !cv.Pressed[MouseLeft] || !c.WantMouse() {
		t.Fatalf("after a press: %+v", cv)
	}
	frame(c, at(x, y+300, true), ui)
	if !cv.Held || cv.Hover || cv.MouseY != y+300 {
		t.Fatalf("dragged off it: %+v", cv)
	}
	frame(c, at(x, y+300, false), ui)
	if cv.Held || !cv.Released {
		t.Fatalf("after the release: %+v", cv)
	}
	in := Input{MouseX: x, MouseY: y}
	in.Down[MouseRight] = true
	frame(c, in, ui)
	if !cv.Pressed[MouseRight] || cv.Held {
		t.Fatalf("after a right press: %+v", cv)
	}
}
