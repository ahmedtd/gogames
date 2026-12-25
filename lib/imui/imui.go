// Package imui is a small immediate-mode UI in the manner of Dear ImGui.
//
// Each frame the program calls NewFrame with the input, then calls
// widget functions, which lay themselves out, handle the input and draw
// in one go, and return what the user did (Button reports a click,
// Slider changes the value it is given). EndFrame returns the frame's
// DrawList: triangles a backend (such as imui/wgpuimui) draws. Nothing
// is retained between frames but what the widgets need to work across
// them: the item being dragged, scroll positions and the like, keyed by
// IDs hashed from labels.
//
// Labels double as IDs. Text after "##" in a label is not shown, so
// "Reset##skin" and "Reset##pose" are two buttons that both read
// "Reset". PushID scopes the IDs of everything until the matching PopID,
// for lists of widgets with the same labels.
//
// Popups (Combo's list, ColorEdit's picker) and tooltips are drawn on
// an overlay, after everything else, and have the mouse first. One popup
// is open at a time; a click outside it closes it.
//
// Text fields take the keyboard while they have focus: WantKeyboard
// says so, and the program should then leave the keys alone.
//
// Coordinates are framebuffer pixels, y down. Sizes in Style are at
// scale 1; SetScale sets the scale, and the font with it.
package imui

import (
	"fmt"
	"hash/fnv"
	"image/color"
	"math"

	"golang.org/x/image/font/opentype"
)

// Mouse buttons, as indices into Input.Down.
const (
	MouseLeft = iota
	MouseRight
	MouseMiddle
)

// Key is a key text fields use.
type Key int

const (
	KeyLeft Key = iota
	KeyRight
	KeyHome
	KeyEnd
	KeyBackspace
	KeyDelete
	KeyEnter
	KeyEscape
	NumKeys
)

// Input is the input state at the start of a frame.
type Input struct {
	MouseX, MouseY float32
	// Down holds the mouse buttons held (MouseLeft and so on). Presses
	// and releases are found from the previous frame's.
	Down [3]bool
	// Wheel is the vertical scroll since the last frame, in notches;
	// positive scrolls the content down (shows what is above).
	Wheel float32
	// Dt is the time since the last frame, in seconds: for tooltips'
	// delay, key repeat and the text cursor's blink.
	Dt float32
	// Text is the text typed since the last frame.
	Text string
	// Keys holds the keys held. A held key repeats.
	Keys [NumKeys]bool
}

// Timings, in seconds.
const (
	tooltipDelay = 0.5
	repeatDelay  = 0.4
	repeatRate   = 0.04
	blinkPeriod  = 1.0
)

// ID names a widget across frames.
type ID uint64

// WindowFlags change a window's behaviour.
type WindowFlags uint

const (
	// NoBackground leaves the window's area undrawn.
	NoBackground WindowFlags = 1 << iota
	// NoInputs makes the window ignore the mouse: it never hovers, and
	// WantMouse ignores it.
	NoInputs
)

// FontConfig says which font the UI draws with.
type FontConfig struct {
	Font *opentype.Font
	// Size is the size in pixels at scale 1.
	Size float64
	// Pixel marks a bitmap font drawn on a Size-pixel grid: it is only
	// scaled by whole multiples, the nearest to the UI scale, to stay
	// sharp.
	Pixel bool
}

// Item is a widget as last laid out, for tests and tools.
type Item struct {
	ID    ID
	Label string // as shown
	Rect  Rect
}

// Context is the UI's state. It is not safe for concurrent use.
type Context struct {
	Style Style

	fontCfg FontConfig
	font    *Font
	scale   float32
	m       metrics

	in       Input
	prevDown [3]bool
	pressed  [3]bool
	released [3]bool
	wheel    float32 // not yet taken by a scroll region

	display Rect
	// The main list, the overlay for popups, and tooltips over that; dl
	// is the one being drawn on.
	lists   [3]DrawList
	dl      *DrawList
	inFrame bool
	time    float64
	labelW  float32

	active     ID
	activeSeen bool
	wantMouse  bool

	// The item hovered this frame and last, and for how long it has
	// been.
	hoverID, hoverPrev ID
	hoverTime          float32

	// The open popup, where it was drawn this frame and last, and
	// whether the mouse is over it (so not over what is under it).
	popup                    ID
	popupSeen                bool
	popupRect, prevPopupRect Rect
	popupBlock               bool
	pickHSV                  [3]float64 // ColorEdit's picker

	// The keyboard: keys pressed (or repeated) this frame, how long each
	// held one has been, and the text field with focus.
	keyPress  [NumKeys]bool
	keyHeld   [NumKeys]float32 // < 0: up
	focus     ID
	focusSeen bool
	// A field clicked while another had focus, which takes it a frame
	// later.
	focusNext, focusNow focusReq
	wantKeyboard        bool
	edit                textEdit

	ids     []ID
	windows []*window
	scrolls map[ID]*scrollState
	tabs    map[ID]int
	// treeOpen is each tree node's open state; treeIndent the indents
	// of the open nodes being drawn.
	treeOpen   map[ID]bool
	treeIndent []float32

	last  Item // the last item laid out
	items []Item
}

// New makes a context drawing text with fc.
func New(fc FontConfig) (*Context, error) {
	c := &Context{Style: DefaultStyle(), fontCfg: fc, scrolls: map[ID]*scrollState{}, tabs: map[ID]int{}, treeOpen: map[ID]bool{}}
	c.dl = &c.lists[0]
	for i := range c.keyHeld {
		c.keyHeld[i] = -1
	}
	if err := c.SetScale(1); err != nil {
		return nil, err
	}
	return c, nil
}

// SetScale sets the UI scale: Style's sizes are multiplied by it, and the
// font is made at its size.
func (c *Context) SetScale(s float32) error {
	if s <= 0 {
		return fmt.Errorf("imui: scale %g", s)
	}
	if c.font != nil && s == c.scale {
		return nil
	}
	fs := float64(s)
	if c.fontCfg.Pixel {
		fs = max(1, math.Round(fs))
	}
	f, err := NewFont(c.fontCfg.Font, c.fontCfg.Size*fs)
	if err != nil {
		return err
	}
	c.font, c.scale = f, s
	return nil
}

// Scale is the UI scale.
func (c *Context) Scale() float32 { return c.scale }

// Font is the font text is drawn with.
func (c *Context) Font() *Font { return c.font }

// Px scales a size at scale 1 to whole pixels, at least one.
func (c *Context) Px(x float32) float32 { return max(1, float32(math.Round(float64(x*c.scale)))) }

// TextWidth is the width of s in pixels.
func (c *Context) TextWidth(s string) float32 { return c.font.Measure(s) }

// LineHeight is the height of a line of text.
func (c *Context) LineHeight() float32 { return float32(c.font.LineHeight) }

// FrameHeight is the height of a framed widget, such as a button.
func (c *Context) FrameHeight() float32 { return c.m.frameH }

// NewFrame starts a frame drawn in a display w by h pixels.
func (c *Context) NewFrame(in Input, w, h float32) {
	if c.inFrame {
		panic("imui: NewFrame before EndFrame")
	}
	c.inFrame = true
	c.treeIndent = c.treeIndent[:0]
	c.prevDown = c.in.Down
	c.in = in
	for i := range c.in.Down {
		c.pressed[i] = c.in.Down[i] && !c.prevDown[i]
		c.released[i] = !c.in.Down[i] && c.prevDown[i]
	}
	c.wheel = in.Wheel
	c.time += float64(in.Dt)
	c.display = Rect{0, 0, w, h}
	c.m = c.Style.metrics(c)
	for i := range c.lists {
		c.lists[i].reset(c.display, c.font)
	}
	c.dl = &c.lists[0]
	c.labelW = 0
	// An item that was not drawn last frame can't stay active.
	if !c.activeSeen {
		c.active = 0
	}
	c.activeSeen = false
	c.wantMouse = c.active != 0
	c.ids = c.ids[:0]
	c.items = c.items[:0]
	c.last = Item{}

	if c.hoverID != 0 && c.hoverID == c.hoverPrev {
		c.hoverTime += in.Dt
	} else {
		c.hoverTime = 0
	}
	c.hoverPrev, c.hoverID = c.hoverID, 0

	// A popup not drawn last frame is closed; a press outside the open
	// one closes it, and goes no further.
	if !c.popupSeen {
		c.popup = 0
	}
	c.popupSeen = false
	c.prevPopupRect, c.popupRect = c.popupRect, Rect{}
	inPopup := c.popup != 0 && c.prevPopupRect.Contains(in.MouseX, in.MouseY)
	if c.popup != 0 && !inPopup && (c.pressed[MouseLeft] || c.pressed[MouseRight] || c.pressed[MouseMiddle]) {
		c.popup = 0
		c.pressed = [3]bool{}
	}
	c.popupBlock = c.popup != 0 && inPopup
	if c.popupBlock {
		c.wantMouse = true
	}

	for k := range NumKeys {
		c.keyPress[k] = false
		if !in.Keys[k] {
			c.keyHeld[k] = -1
			continue
		}
		prev := c.keyHeld[k]
		if prev < 0 {
			c.keyPress[k], c.keyHeld[k] = true, 0
			continue
		}
		t := prev + in.Dt
		if t >= repeatDelay && (prev < repeatDelay || int((t-repeatDelay)/repeatRate) > int((prev-repeatDelay)/repeatRate)) {
			c.keyPress[k] = true
		}
		c.keyHeld[k] = t
	}
	if !c.focusSeen {
		c.focus = 0
	}
	c.focusSeen = false
	c.focusNow, c.focusNext = c.focusNext, focusReq{}
	c.wantKeyboard = c.focus != 0
}

// EndFrame finishes the frame and returns what to draw. The list is
// reused by the next frame.
func (c *Context) EndFrame() *DrawList {
	if !c.inFrame {
		panic("imui: EndFrame without NewFrame")
	}
	if len(c.windows) != 0 {
		panic("imui: EndFrame inside a window (missing End or EndChild)")
	}
	if len(c.ids) != 0 {
		panic("imui: EndFrame with IDs pushed (missing PopID)")
	}
	c.inFrame = false
	c.lists[0].append(&c.lists[1])
	c.lists[0].append(&c.lists[2])
	return &c.lists[0]
}

// DrawList is the frame's draw list, to draw on directly. Outside a
// window it clips to the display.
func (c *Context) DrawList() *DrawList { return &c.lists[0] }

// WantKeyboard reports whether a text field has the keyboard.
func (c *Context) WantKeyboard() bool { return c.wantKeyboard }

// IsItemHovered reports whether the mouse is over the last item.
func (c *Context) IsItemHovered() bool { return c.last.ID != 0 && c.hoverID == c.last.ID }

// SetLabelWidth sets the width of the label column of labelled rows
// (Slider, Combo, InputText, ColorEdit) for the rest of the frame; 0, the
// default, is two fifths of the row.
func (c *Context) SetLabelWidth(w float32) { c.labelW = w }

// WantMouse reports whether the UI has the mouse so far this frame: it
// is over a window (one without NoInputs), or dragging something. The
// program should leave the mouse alone when it does.
func (c *Context) WantMouse() bool { return c.wantMouse }

// AnyActive reports whether an item is being held or dragged.
func (c *Context) AnyActive() bool { return c.active != 0 }

// IsItemActive reports whether the last item is being held or dragged.
func (c *Context) IsItemActive() bool { return c.last.ID != 0 && c.active == c.last.ID }

// LastItem is the last item laid out.
func (c *Context) LastItem() Item { return c.last }

// Items are the items laid out so far this frame.
func (c *Context) Items() []Item { return c.items }

// FindItem returns the first item this frame showing label.
func (c *Context) FindItem(label string) (Item, bool) {
	for _, it := range c.items {
		if it.Label == label {
			return it, true
		}
	}
	return Item{}, false
}

// IDs.

func (c *Context) seed() ID {
	if n := len(c.ids); n > 0 {
		return c.ids[n-1]
	}
	return 0
}

// GetID hashes a label under the current ID scope.
func (c *Context) GetID(label string) ID {
	h := fnv.New64a()
	var b [8]byte
	s := c.seed()
	for i := range b {
		b[i] = byte(s >> (8 * i))
	}
	h.Write(b[:])
	h.Write([]byte(label))
	id := ID(h.Sum64())
	if id == 0 {
		id = 1
	}
	return id
}

// PushID scopes the IDs of later widgets under label.
func (c *Context) PushID(label string) { c.ids = append(c.ids, c.GetID(label)) }

// PushIDInt scopes the IDs of later widgets under i.
func (c *Context) PushIDInt(i int) { c.PushID(fmt.Sprintf("#%d", i)) }

// PopID ends the last PushID.
func (c *Context) PopID() {
	if len(c.ids) == 0 {
		panic("imui: PopID without PushID")
	}
	c.ids = c.ids[:len(c.ids)-1]
}

// shown is the part of a label to show: what precedes "##".
func shown(label string) string {
	for i := 0; i+1 < len(label); i++ {
		if label[i] == '#' && label[i+1] == '#' {
			return label[:i]
		}
	}
	return label
}

// Windows and layout.

// window is a Begin/End or BeginChild/EndChild region being laid out.
type window struct {
	id      ID
	rect    Rect // its area, also its clip
	hovered bool // the mouse is over it, and it takes input
	// The content region's left and right; items are laid out in rows
	// from top.
	x0, x1 float32
	top    float32
	// The current row: its top and height, and the right of its last
	// item (lineX < 0: the row is empty).
	lineY, lineH, lineX float32
	sameLine            bool
	flow                bool
	child               *scrollState // for a child
	pad                 float32      // below the content, for a child
	popup               bool
	last                Item // the item before a popup, restored after
}

// Begin starts a window filling r. Widgets until End are laid out in it,
// in rows from the top, inside Style.WindowPadding.
func (c *Context) Begin(name string, r Rect, flags WindowFlags) {
	if !c.inFrame {
		panic("imui: Begin outside a frame")
	}
	id := c.GetID(name)
	hovered := flags&NoInputs == 0 && !c.popupBlock && r.Contains(c.in.MouseX, c.in.MouseY)
	if hovered {
		c.wantMouse = true
	}
	if flags&NoBackground == 0 {
		c.dl.RectFilled(r, c.Style.Colors.WindowBg)
	}
	p := c.m.windowPad
	w := &window{id: id, rect: r, hovered: hovered, x0: r.X0 + p, x1: r.X1 - p, top: r.Y0 + p, lineX: -1}
	w.lineY = w.top
	c.windows = append(c.windows, w)
	c.dl.PushClip(r)
	c.ids = append(c.ids, id)
}

// End ends the window Begin started.
func (c *Context) End() {
	w := c.win()
	if w.child != nil {
		panic("imui: End inside a child (missing EndChild)")
	}
	c.popWindow()
}

func (c *Context) popWindow() {
	c.windows = c.windows[:len(c.windows)-1]
	c.dl.PopClip()
	c.PopID()
}

func (c *Context) win() *window {
	if len(c.windows) == 0 {
		panic("imui: no window (call Begin)")
	}
	return c.windows[len(c.windows)-1]
}

// cursor is the top of the next row.
func (w *window) cursor(spacing float32) float32 {
	if w.lineX < 0 {
		return w.lineY
	}
	return w.lineY + w.lineH + spacing
}

// place lays out an item w by h and returns where it goes.
func (c *Context) place(width, height float32) Rect {
	w := c.win()
	sp := c.m.spacingX
	var x, y float32
	sameRow := w.lineX >= 0 && (w.sameLine || (w.flow && w.lineX+sp+width <= w.x1))
	if sameRow {
		x, y = w.lineX+sp, w.lineY
		w.lineH = max(w.lineH, height)
	} else {
		x, y = w.x0, w.cursor(c.m.spacingY)
		w.lineY, w.lineH = y, height
	}
	w.sameLine = false
	w.lineX = x + width
	return Rect{x, y, x + width, y + height}
}

// avail is the width left on the current row for an item placed now.
func (c *Context) avail() float32 {
	w := c.win()
	if w.sameLine && w.lineX >= 0 {
		return w.x1 - w.lineX - c.m.spacingX
	}
	return w.x1 - w.x0
}

// ContentWidth is the width of the current window's content region.
func (c *Context) ContentWidth() float32 { w := c.win(); return w.x1 - w.x0 }

// SameLine puts the next item to the right of the last one.
func (c *Context) SameLine() { c.win().sameLine = true }

// Spacing adds vertical space, Style.ItemSpacing high.
func (c *Context) Spacing() { c.Dummy(0, c.m.spacingY) }

// Dummy takes up w by h of layout, drawing nothing.
func (c *Context) Dummy(w, h float32) { c.place(w, h) }

// BeginFlow lays out the items until EndFlow left to right, starting a
// new row when the next does not fit.
func (c *Context) BeginFlow() {
	w := c.win()
	w.flow = true
	w.lineX = -1 // start on a row of their own
	if w.lineH > 0 {
		w.lineY += w.lineH + c.m.spacingY
		w.lineH = 0
	}
}

// EndFlow ends BeginFlow: the next item starts a row.
func (c *Context) EndFlow() {
	w := c.win()
	w.flow = false
	w.sameLine = false
}

// item records a laid-out item.
func (c *Context) item(id ID, label string, r Rect) {
	c.last = Item{ID: id, Label: label, Rect: r}
	c.items = append(c.items, c.last)
}

// hovered reports whether the mouse is over r, where it is visible, in a
// window that takes input, with no other item active.
func (c *Context) hovered(id ID, r Rect) bool {
	w := c.win()
	if !w.hovered || (c.active != 0 && c.active != id) {
		return false
	}
	if !r.Intersect(c.dl.Clip()).Contains(c.in.MouseX, c.in.MouseY) {
		return false
	}
	c.hoverID = id
	return true
}

// press handles a widget held with the left button: it becomes active on
// a press over r, and stays so until the release. It reports the hover,
// whether it is held, and whether a release over r ended a hold (a
// click).
func (c *Context) press(id ID, r Rect) (hover, held, clicked bool) {
	hover = c.hovered(id, r)
	if hover && c.pressed[MouseLeft] {
		c.active = id
	}
	if c.active == id {
		c.activeSeen = true
		c.wantMouse = true
		if c.in.Down[MouseLeft] {
			held = true
		} else {
			clicked = hover
			c.active = 0
		}
	}
	return hover, held, clicked
}

// Scroll regions.

type scrollState struct {
	y        float32
	contentH float32 // last frame's
	viewH    float32
}

// BeginChild starts a scrolling region from the current row to h pixels
// below it, or to the bottom of the window for h <= 0, as wide as the
// window. The wheel over it scrolls it.
func (c *Context) BeginChild(name string, h float32) {
	parent := c.win()
	id := c.GetID(name)
	y0 := parent.cursor(c.m.spacingY)
	y1 := parent.rect.Y1
	if h > 0 {
		y1 = min(y1, y0+h)
	}
	r := Rect{parent.rect.X0, y0, parent.rect.X1, max(y0, y1)}
	// Lay the child out in the parent.
	parent.lineY, parent.lineH, parent.lineX = y0, r.H(), r.X1
	parent.sameLine = false

	s := c.scrolls[id]
	if s == nil {
		s = &scrollState{}
		c.scrolls[id] = s
	}
	s.viewH = r.H()
	hovered := parent.hovered && r.Contains(c.in.MouseX, c.in.MouseY)
	if hovered && c.wheel != 0 {
		s.y -= c.wheel * 3 * c.m.frameH
		c.wheel = 0
	}
	s.clamp()
	w := &window{
		id: id, rect: r, hovered: hovered,
		x0: parent.x0, x1: parent.x1, top: y0 - float32(math.Round(float64(s.y))),
		lineX: -1, child: s, pad: c.m.windowPad,
	}
	w.lineY = w.top
	c.windows = append(c.windows, w)
	c.dl.PushClip(r)
	c.ids = append(c.ids, id)
}

// BeginChildFit is BeginChild as high as its content (as last laid
// out), up to maxH.
func (c *Context) BeginChildFit(name string, maxH float32) {
	h := maxH
	if s := c.scrolls[c.GetID(name)]; s != nil && s.contentH > 0 {
		h = min(s.contentH, maxH)
	}
	c.BeginChild(name, h)
}

func (s *scrollState) clamp() {
	s.y = min(s.y, s.contentH-s.viewH)
	s.y = max(s.y, 0)
}

// EndChild ends BeginChild, drawing its scroll bar if it needs one.
func (c *Context) EndChild() {
	w := c.win()
	s := w.child
	if s == nil {
		panic("imui: EndChild without BeginChild")
	}
	bottom := w.lineY
	if w.lineX >= 0 {
		bottom += w.lineH
	}
	s.contentH = bottom - w.top + w.pad
	s.clamp()
	if total, view := s.contentH, s.viewH; total > view && view > 0 {
		sw := c.m.scrollbarW
		y0 := w.rect.Y0 + s.y/total*view
		y1 := y0 + view/total*view
		c.dl.RectFilled(Rect{w.rect.X1 - sw - 1, y0, w.rect.X1 - 1, y1}, c.Style.Colors.Scrollbar)
	}
	c.popWindow()
}

// SetScroll scrolls the named child of the current window to y, from
// the next frame.
func (c *Context) SetScroll(name string, y float32) {
	if s := c.scrolls[c.GetID(name)]; s != nil {
		s.y = y
	}
}

// Style.

// Colors are the UI's colors, sRGB.
type Colors struct {
	WindowBg  color.RGBA
	Text      color.RGBA
	TextDim   color.RGBA
	Header    color.RGBA // SeparatorText's label
	Separator color.RGBA
	Frame     color.RGBA // buttons and tabs
	FrameHot  color.RGBA // hovered
	FrameOn   color.RGBA // selected or held
	Track     color.RGBA // a slider's groove
	Fill      color.RGBA // a slider's span from its default
	FillHot   color.RGBA // ...while dragged
	Knob      color.RGBA
	ActiveRow color.RGBA // behind a dragged slider
	Marker    color.RGBA // a marked tab's dot
	Scrollbar color.RGBA
	PopupBg   color.RGBA // popups and tooltips
	Check     color.RGBA // a checkbox's mark
	Cursor    color.RGBA // a text field's
}

// Style is the UI's look. Sizes are pixels at scale 1.
type Style struct {
	Colors Colors

	WindowPadding  float32
	ItemSpacingX   float32
	ItemSpacingY   float32
	FramePaddingX  float32
	FramePaddingY  float32
	ScrollbarWidth float32
	// SeparatorText's space above.
	SeparatorGap float32
	// Sliders: the row's least height, the groove's height, the knob's
	// size, and the gaps either side of the groove.
	SliderHeight float32
	TrackHeight  float32
	KnobWidth    float32
	KnobHeight   float32
	SliderGap    float32
	MarkerSize   float32
}

// DefaultStyle is a dark style for a pixel font.
func DefaultStyle() Style {
	return Style{
		Colors: Colors{
			WindowBg:  color.RGBA{24, 26, 30, 255},
			Text:      color.RGBA{215, 218, 224, 255},
			TextDim:   color.RGBA{130, 136, 146, 255},
			Header:    color.RGBA{230, 190, 120, 255},
			Separator: color.RGBA{55, 59, 68, 255},
			Frame:     color.RGBA{40, 43, 50, 255},
			FrameHot:  color.RGBA{52, 57, 67, 255},
			FrameOn:   color.RGBA{70, 92, 128, 255},
			Track:     color.RGBA{55, 59, 68, 255},
			Fill:      color.RGBA{96, 140, 200, 255},
			FillHot:   color.RGBA{140, 185, 245, 255},
			Knob:      color.RGBA{235, 238, 242, 255},
			ActiveRow: color.RGBA{36, 40, 48, 255},
			Marker:    color.RGBA{230, 190, 120, 255},
			Scrollbar: color.RGBA{55, 59, 68, 255},
			PopupBg:   color.RGBA{33, 36, 42, 255},
			Check:     color.RGBA{140, 185, 245, 255},
			Cursor:    color.RGBA{235, 238, 242, 255},
		},
		WindowPadding:  8,
		ItemSpacingX:   4,
		ItemSpacingY:   4,
		FramePaddingX:  7,
		FramePaddingY:  3.5,
		ScrollbarWidth: 3,
		SeparatorGap:   4,
		SliderHeight:   14,
		TrackHeight:    4,
		KnobWidth:      5,
		KnobHeight:     12,
		SliderGap:      8,
		MarkerSize:     3,
	}
}

// metrics is the style at the frame's scale, in pixels.
type metrics struct {
	windowPad, spacingX, spacingY, padX, frameH float32
	scrollbarW, sepGap                          float32
	sliderH, trackH, knobW, knobH, sliderGap    float32
	marker, popupPad                            float32
}

func (s *Style) metrics(c *Context) metrics {
	lh := c.LineHeight()
	// The frame's padding is rounded as a pair, so text sits centred.
	padY := float32(math.Round(float64(2*s.FramePaddingY*c.scale))) / 2
	px := func(x float32) float32 {
		if x == 0 {
			return 0
		}
		return c.Px(x)
	}
	return metrics{
		windowPad:  px(s.WindowPadding),
		spacingX:   px(s.ItemSpacingX),
		spacingY:   px(s.ItemSpacingY),
		padX:       px(s.FramePaddingX),
		frameH:     lh + 2*padY,
		scrollbarW: px(s.ScrollbarWidth),
		sepGap:     px(s.SeparatorGap),
		sliderH:    max(lh+2, px(s.SliderHeight)),
		trackH:     px(s.TrackHeight),
		knobW:      px(s.KnobWidth),
		knobH:      px(s.KnobHeight),
		sliderGap:  px(s.SliderGap),
		marker:     px(s.MarkerSize),
		popupPad:   px(2),
	}
}
