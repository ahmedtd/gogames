package main

// Wiring for the construction mode (see editor.go): the split layout,
// input, the background conform, and picking UV points on the 3D body.

import (
	"fmt"
	"log"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/ahmedtd/gogames/lib/clothing"
	"github.com/ahmedtd/gogames/lib/imui"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/gogpu/gogpu/input"
)

// construction is the viewer's construction mode state.
type construction struct {
	on   bool
	ed   *editor
	view uvView
	gpu  uvTarget
	// uvID is the UV view's texture in the UI's renderer.
	uvID imui.TextureID
	// slot is the edited garment's index in the wardrobe, or -1 before
	// its first conform.
	slot int

	compiling bool
	results   chan compileResult
	status    string

	// The Clothing tab's values as last synced (syncSliders).
	syncBrush, syncEdge float64
	edgePending         bool

	pan          bool // a middle- or right-drag pan of the UV view
	lastX, lastY float32
	// fromBody is set while the pointer drives the editor from the 3D
	// view (shift held).
	fromBody bool
	// bodyView is the UV view of the body, kept while a drape's panel is
	// shown.
	bodyView [2]float64
	bodyZoom float64
}

type compileResult struct {
	p     *clothing.Pattern
	gs    []*clothing.Garment
	parts [][]*garmentPart
	err   error
	dur   time.Duration
}

// openEditor starts the editor on path, conformed to the current skin's
// surface.
func (v *viewer) openEditor(path string) error {
	ed, err := newEditor(v.wear.surfaces[v.skin], path)
	if err != nil {
		return err
	}
	v.con.ed = ed
	v.con.slot = -1
	v.con.results = make(chan compileResult, 1)
	v.con.view.tex = v.skinTex
	return nil
}

// layout returns the 3D viewport and the UV view's left edge and width (0
// outside construction mode).
func (v *viewer) layout(fbW, fbH int) (vp viewport, uvX, uvW int) {
	w := fbW - v.panelW
	if !v.con.on || v.con.ed == nil {
		return viewport{0, 0, float32(w), float32(fbH)}, w, 0
	}
	left := w * 2 / 5
	return viewport{0, 0, float32(left), float32(fbH)}, left, w - left
}

// compileGarment conforms the edited garment again after a change, on
// another goroutine, and installs the result when it is done.
func (v *viewer) compileGarment() error {
	c := &v.con
	if c.ed == nil {
		return nil
	}
	select {
	case r := <-c.results:
		c.compiling = false
		if r.err != nil {
			c.status = "conform failed: " + r.err.Error()
			break
		}
		if c.slot < 0 {
			c.slot = v.wear.add(r.p, r.gs, r.parts)
		} else {
			v.wear.set(c.slot, r.p, r.gs, r.parts)
		}
		if err := v.wear.syncMeshes(v.gpu); err != nil {
			return err
		}
		g := r.gs[v.skin]
		c.status = fmt.Sprintf("conformed: %d tris in %.0f ms", len(g.Tris), r.dur.Seconds()*1000)
		if g.Stats.Dropped > 0 {
			c.status += fmt.Sprintf(", %d dropped", g.Stats.Dropped)
		}
		v.setSkin(v.skin)
		v.requestMorph()
	default:
	}
	if c.ed.changed && !c.compiling {
		c.ed.changed = false
		c.compiling = true
		p := c.ed.pattern()
		w := v.wear
		go func() {
			start := time.Now()
			var r compileResult
			r.p = p
			if len(p.Pieces) == 0 {
				for _, s := range w.surfaces {
					r.gs = append(r.gs, &clothing.Garment{Name: p.Name, Surface: s, Covered: make([]bool, len(s.Tris))})
				}
				r.parts = dressAll(r.gs)
			} else {
				r.gs, r.parts, r.err = w.conform(p)
			}
			r.dur = time.Since(start)
			c.results <- r
		}()
		c.status = "conforming..."
	}
	return nil
}

// handleConstructInput feeds the editor: the pointer over the UV view, or
// over the body with shift held, and the editor's keys. It reports whether
// it took the pointer (so the 3D view should not orbit).
func (v *viewer) handleConstructInput(ms *input.MouseState, kb *input.KeyboardState, mx, my float32, wheel float32, vp viewport, uvX, uvW int) bool {
	c := &v.con
	e := c.ed
	inUV := int(mx) >= uvX && int(mx) < uvX+uvW
	in3D := mx >= vp.x && mx < vp.x+vp.w
	shift := kb.Modifier(input.ModShift)
	dx, dy := mx-c.lastX, my-c.lastY
	c.lastX, c.lastY = mx, my

	ptr := edPointer{
		left:         ms.Pressed(input.MouseButtonLeft),
		right:        ms.Pressed(input.MouseButtonRight),
		leftPressed:  ms.JustPressed(input.MouseButtonLeft),
		leftReleased: ms.JustReleased(input.MouseButtonLeft),
		rightPressed: ms.JustPressed(input.MouseButtonRight),
		rightRelease: ms.JustReleased(input.MouseButtonRight),
		ctrl:         kb.Modifier(input.ModControl),
		alt:          kb.Modifier(input.ModAlt),
	}
	took := false
	usesRight := e.tool == toolRelax || e.tool == toolMaterial || e.tool == toolDecor || e.tool == toolGuide || e.tool == toolPaint || e.tool == toolTrim || e.tool == toolLace || e.tool == toolGather || e.tool == toolDrape || e.tool == toolSlit
	switch {
	case c.pan:
		c.view.pan(float64(dx), float64(dy))
		e.redraw = true
		if !ms.Pressed(input.MouseButtonMiddle) && !ms.Pressed(input.MouseButtonRight) {
			c.pan = false
		}
		return true
	case inUV:
		if ms.JustPressed(input.MouseButtonMiddle) || (!usesRight && ms.JustPressed(input.MouseButtonRight)) {
			c.pan = true
			return true
		}
		if wheel != 0 {
			c.view.zoom(math.Pow(1.15, float64(wheel)), float64(int(mx)-uvX), float64(my))
			e.redraw = true
		}
		ptr.uv, ptr.ok = c.view.toUV(float64(int(mx)-uvX)+0.5, float64(my)+0.5), true
		took = true
	case in3D && e.panel == nil && (shift || c.fromBody && (ptr.left || ptr.right)):
		ptr.uv, ptr.ok = v.pickUV(float64(mx), float64(my), vp)
		c.fromBody = ptr.left || ptr.right || ptr.leftPressed || ptr.rightPressed
		took = ptr.ok || c.fromBody
	}
	if !took {
		// Finish strokes and drags when the pointer leaves.
		ptr.ok = false
	}
	if !ptr.left && !ptr.right {
		c.fromBody = false
	}
	e.scale = c.view.scale
	e.pointer(ptr)
	return took
}

// editorKeys handles the editor's keys.
func (v *viewer) editorKeys(kb *input.KeyboardState) {
	e := v.con.ed
	ctrl := kb.Modifier(input.ModControl)
	switch {
	case ctrl && kb.JustPressed(input.KeyZ) && kb.Modifier(input.ModShift), ctrl && kb.JustPressed(input.KeyY):
		e.redoEdit()
	case ctrl && kb.JustPressed(input.KeyZ):
		e.undoEdit()
	case ctrl && kb.JustPressed(input.KeyS):
		if err := e.save(); err != nil {
			e.msg = "save failed: " + err.Error()
		}
		e.redraw = true
	case ctrl:
	case kb.JustPressed(input.KeyN):
		e.setTool(toolPiece)
	case kb.JustPressed(input.KeyE):
		e.setTool(toolEdit)
	case kb.JustPressed(input.KeyR):
		e.setTool(toolRelax)
	case kb.JustPressed(input.KeyA):
		e.setTool(toolMaterial)
	case kb.JustPressed(input.KeyS):
		e.setTool(toolStitch)
	case kb.JustPressed(input.KeyD):
		e.setTool(toolDecor)
	case kb.JustPressed(input.KeyG):
		e.setTool(toolGuide)
	case kb.JustPressed(input.KeyP):
		e.setTool(toolPaint)
	case kb.JustPressed(input.KeyB):
		e.setTool(toolTrim)
	case kb.JustPressed(input.KeyJ):
		e.setTool(toolLace)
	case kb.JustPressed(input.KeyH):
		e.setTool(toolGather)
	case kb.JustPressed(input.KeyV):
		e.setTool(toolDrape)
	case kb.JustPressed(input.KeyU):
		v.togglePanel()
	case e.tool == toolPaint && kb.JustPressed(input.KeyM):
		e.cyclePaintColor()
	case e.tool == toolPaint && kb.JustPressed(input.KeyO):
		e.cyclePaintGloss()
	case e.tool == toolPaint && kb.JustPressed(input.KeyI):
		e.cyclePaintOpacity()
	case e.tool == toolGuide && kb.JustPressed(input.KeyL):
		e.toggleParallel()
	case e.tool == toolGuide && (kb.JustPressed(input.KeyUp) || kb.JustPressed(input.KeyDown)):
		d := guideStep
		if kb.JustPressed(input.KeyDown) {
			d = -d
		}
		e.moveGuides(d)
	case e.tool == toolGuide && (kb.JustPressed(input.KeyLeft) || kb.JustPressed(input.KeyRight)):
		a := guideTilt
		if kb.JustPressed(input.KeyLeft) {
			a = -a
		}
		e.tiltGuides(mh.V3{1, 0, 0}, a)
	case e.tool == toolGuide && (kb.JustPressed(input.KeyPageUp) || kb.JustPressed(input.KeyPageDown)):
		a := guideTilt
		if kb.JustPressed(input.KeyPageDown) {
			a = -a
		}
		e.tiltGuides(mh.V3{0, 0, 1}, a)
	case kb.JustPressed(input.KeyL):
		e.setTool(toolSlit)
	case kb.JustPressed(input.KeyTab) && e.panel != nil:
		e.setTool(panelTools[(slices.Index(panelTools, e.tool)+1)%len(panelTools)])
	case kb.JustPressed(input.KeyTab):
		e.setTool((e.tool + 1) % numTools)
	case e.tool == toolMaterial && kb.JustPressed(input.KeyM):
		e.cycleRegionMaterial()
	case kb.JustPressed(input.KeyM):
		e.cycleMaterial()
	case kb.JustPressed(input.KeyX):
		e.toggleMirror()
	case kb.JustPressed(input.KeyT):
		e.toggleSingle()
	case kb.JustPressed(input.KeyY):
		e.mirrorSelected()
	case kb.JustPressed(input.KeyComma):
		e.scaleEdge(1 / edgeStep)
	case kb.JustPressed(input.KeyPeriod):
		e.scaleEdge(edgeStep)
	case kb.JustPressed(input.KeyLeftBracket):
		e.scaleBrush(1 / brushStep)
	case kb.JustPressed(input.KeyRightBracket):
		e.scaleBrush(brushStep)
	case kb.JustPressed(input.KeyEnter), kb.JustPressed(input.KeyNumpadEnter):
		e.enter()
	case kb.JustPressed(input.KeyBackspace), kb.JustPressed(input.KeyDelete):
		e.backspace()
	case kb.JustPressed(input.KeyEscape):
		e.escape()
	case kb.JustPressed(input.KeyF):
		if e.panel != nil {
			v.con.fitPanel()
		} else {
			v.con.view.fit()
		}
		e.redraw = true
	}
}

// togglePanel opens the selected drape's panel in the UV view, fitted to
// it, or goes back to the body as it was shown.
func (v *viewer) togglePanel() {
	c := &v.con
	was := c.ed.panel != nil
	c.ed.togglePanel()
	switch now := c.ed.panel != nil; {
	case now && !was:
		c.bodyView, c.bodyZoom = c.view.centre, c.view.scale
		c.fitPanel()
	case was && !now:
		c.view.centre, c.view.scale = c.bodyView, c.bodyZoom
	}
	c.ed.redraw = true
}

// fitPanel shows the whole of the panel being edited.
func (c *construction) fitPanel() { c.view.fitPanel(c.ed.panel.size) }

// fitPanel shows the whole of a drape panel of size sz.
func (v *uvView) fitPanel(sz [2]float64) {
	v.centre = [2]float64{sz[0] / 2, -sz[1] / 2}
	v.scale = 0.85 * min(float64(v.w)/sz[0], float64(v.h)/sz[1])
}

// garmentMode is the Garment mode: the garment being edited and its
// tools' settings.
func (v *viewer) garmentMode(ui *imui.Context) {
	v.clothingTab(ui)
	if v.con.ed != nil {
		ui.SeparatorText("Pieces and brushes")
		for i := range clothingSliders {
			v.panel.slider(ui, &clothingSliders[i], v.vals, v.baseline, 0)
		}
		if ui.TreeNode("Help##garment", imui.TreeOpts{}).Open {
			for _, l := range v.con.ed.statusLines(v.con.status) {
				c := ui.Style.Colors.TextDim
				if strings.HasSuffix(l, ":") {
					c = ui.Style.Colors.Text
				}
				ui.TextWrappedColored(c, l)
			}
			ui.TreePop()
		}
	}
}

// clothingTab is the edited garment's file, the material of the region
// selected with the material tool, and the tools' settings.
func (v *viewer) clothingTab(ui *imui.Context) {
	e := v.con.ed
	if e == nil {
		ui.SeparatorText("Garment")
		ui.TextWrappedColored(ui.Style.Colors.TextDim, "Open the construction mode (C)")
		return
	}
	ui.SeparatorText("Garment")
	ui.InputText("File", &e.path)
	ui.SetItemTooltip("Where Save writes the garment; Enter keeps an edit, Escape drops it")
	if ui.InputText("Name", &e.name) {
		e.modified, e.redraw = true, true
	}
	if ui.Button("Save") {
		if err := e.save(); err != nil {
			e.msg = "save failed: " + err.Error()
		}
		e.redraw = true
	}
	ui.SetItemTooltip("Ctrl+S")
	v.materialBar(ui)
	v.trimSettings(ui)
	v.gatherSettings(ui)
	v.drapeSettings(ui)
	v.decorSettings(ui)
	v.laceSettings(ui)
	v.paintSettings(ui)
}

// materialBar has buttons choosing the kind of material of the region
// selected with the material tool, and its colour.
func (v *viewer) materialBar(ui *imui.Context) {
	ui.SeparatorText("Material of the selected region")
	e := v.con.ed
	cur := -1
	if e.tool == toolMaterial {
		cur = e.regionMaterial()
	}
	if cur < 0 {
		ui.TextWrappedColored(ui.Style.Colors.TextDim, "Click a region with the material tool (A)")
		return
	}
	ui.PushID("material")
	m := e.materials[cur]
	ui.BeginFlow()
	for _, k := range clothing.MaterialKinds {
		if ui.ToggleButton(materialLabel(k), k == m.Kind) {
			e.setRegionKind(k)
		}
	}
	ui.EndFlow()
	col := toSRGB(m.Color)
	if ui.ColorEdit("Colour", &col) {
		e.setRegionColor(toLinear(col))
	}
	if def := clothing.DefaultMaterial(m.Kind); m.Color != def.Color && ui.Button("Usual colour") {
		e.setRegionColor(def.Color)
	}
	ui.PopID()
}

// trimSettings choose the trim tool's trim: its kind, colour and width,
// which the selected trimmed edges take too.
func (v *viewer) trimSettings(ui *imui.Context) {
	e := v.con.ed
	ui.SeparatorText("Trim")
	if e.tool != toolTrim {
		ui.TextWrappedColored(ui.Style.Colors.TextDim, "Put trim on edges with the trim tool (B)")
		return
	}
	ui.PushID("trim")
	t := e.trim
	if q, _, _, k := e.selectedTrim(); q != nil {
		t = e.trims[k]
	}
	ui.BeginFlow()
	for _, k := range clothing.TrimKinds {
		if ui.ToggleButton(capitalize(k), k == t.Kind) && k != t.Kind {
			n := clothing.DefaultTrim(k)
			if t.Color != clothing.DefaultTrim(t.Kind).Color {
				n.Color = t.Color
			}
			e.setTrim(n)
		}
	}
	ui.EndFlow()
	col := toSRGB(t.Color)
	if ui.ColorEdit("Colour", &col) {
		t.Color = toLinear(col)
		e.setTrim(t)
	}
	def := clothing.DefaultTrim(t.Kind)
	if t.Color != def.Color && ui.Button("Usual colour") {
		t.Color = def.Color
		e.setTrim(t)
	}
	cm := t.Width * 100
	if ui.Slider("Width", &cm, 0.5, 100*clothing.MaxTrimWidth, imui.SliderOpts{
		Default: def.Width * 100, Snap: 0.02, Reset: def.Width * 100,
		Format: func(x float64) string { return fmt.Sprintf("%.1f cm", x) },
		Bright: t.Width != def.Width,
	}) {
		t.Width = math.Round(cm*10) / 1000
		e.setTrim(t)
	}
	ui.PopID()
}

// decorSettings choose the kind of decoration the decor tool places.
func (v *viewer) decorSettings(ui *imui.Context) {
	e := v.con.ed
	ui.SeparatorText("Decoration")
	if e.tool != toolDecor {
		ui.TextWrappedColored(ui.Style.Colors.TextDim, "Place rivets, brads and eyelets with the decor tool (D)")
		return
	}
	ui.PushID("decor")
	ui.BeginFlow()
	for _, k := range clothing.DecorKinds {
		if ui.ToggleButton(capitalize(k), k == e.decorKind) && k != e.decorKind {
			e.decorKind, e.redraw = k, true
			e.msg = "decor: " + k
		}
	}
	ui.EndFlow()
	ui.PopID()
}

// laceSettings choose the lacing tool's kind, colour and width, which the
// selected lacing takes too.
func (v *viewer) laceSettings(ui *imui.Context) {
	e := v.con.ed
	ui.SeparatorText("Lacing")
	if e.tool != toolLace {
		ui.TextWrappedColored(ui.Style.Colors.TextDim, "Lace through eyelets with the lacing tool (J)")
		return
	}
	ui.PushID("lacing")
	l := e.lace
	if li := e.selectedLace(); li >= 0 {
		l = e.laces[li]
	}
	ui.BeginFlow()
	for _, k := range clothing.LacingKinds {
		if ui.ToggleButton(capitalize(k), k == l.Kind) && k != l.Kind {
			n := clothing.DefaultLacing(k)
			if l.Color != clothing.DefaultLacing(l.Kind).Color {
				n.Color = l.Color
			}
			e.setLace(n)
		}
	}
	ui.EndFlow()
	col := toSRGB(l.Color)
	if ui.ColorEdit("Colour", &col) {
		l.Color = toLinear(col)
		e.setLace(l)
	}
	def := clothing.DefaultLacing(l.Kind)
	if l.Color != def.Color && ui.Button("Usual colour") {
		l.Color = def.Color
		e.setLace(l)
	}
	mm := l.Width * 1000
	if ui.Slider("Width", &mm, 1, 1000*clothing.MaxLacingWidth, imui.SliderOpts{
		Default: def.Width * 1000, Snap: 0.02, Reset: def.Width * 1000,
		Format: func(x float64) string { return fmt.Sprintf("%.1f mm", x) },
		Bright: l.Width != def.Width,
	}) {
		l.Width = math.Round(mm*2) / 2000
		e.setLace(l)
	}
	ui.PopID()
}

// paintSettings choose the paint tool's colour, gloss and opacity.
func (v *viewer) paintSettings(ui *imui.Context) {
	e := v.con.ed
	ui.SeparatorText("Paint")
	ui.PushID("paint")
	ui.BeginFlow()
	for i, pc := range paintColors {
		if ui.ColorButton(pc.name, toSRGB(pc.c), e.paintCustom == nil && e.paintCol == i, 2*ui.FrameHeight()) {
			e.setPaintColor(i)
		}
		ui.SetItemTooltip(pc.name + " (M cycles, with the paint tool)")
	}
	ui.EndFlow()
	col := toSRGB(e.paintColor())
	if ui.ColorEdit("Colour", &col) {
		e.setCustomPaint(toLinear(col))
	}
	var glosses []string
	for _, g := range paintGlosses {
		glosses = append(glosses, g.name)
	}
	if ui.Combo("Finish", &e.paintGloss, glosses) {
		e.msg, e.redraw = "paint "+e.paintLabel(), true
	}
	ui.SetItemTooltip("O cycles, with the paint tool")
	var opac []string
	for _, o := range paintOpacities {
		opac = append(opac, fmt.Sprintf("%.0f%%", 100*o))
	}
	if ui.Combo("Opacity", &e.paintOpac, opac) {
		e.msg, e.redraw = "paint "+e.paintLabel(), true
	}
	ui.SetItemTooltip("I cycles, with the paint tool")
	ui.PopID()
}

// materialLabel is a material's name for buttons.
func materialLabel(m string) string {
	if m == clothing.BodyPaint {
		return "Body paint"
	}
	return capitalize(m)
}

// clothingSliders are the construction mode's settings on the panel's
// Clothing tab. Their values live in viewer.vals beside the body's, but
// they never morph the body; syncSliders keeps them and the editor in
// step.
var clothingSliders = []mh.Modifier{
	{ID: "clothing/brush", Label: "Brush radius", Section: "brushes", Kind: mh.KindUnipolar, Min: minBrush, Max: maxBrush, Default: defBrush, Tab: "Clothing"},
	{ID: "clothing/edge", Label: "Triangle size", Section: "pieces", Kind: mh.KindUnipolar, Min: minEdge, Max: maxEdge, Default: clothing.DefaultEdge, Tab: "Clothing"},
}

func init() {
	cm := func(v float64) string { return fmt.Sprintf("%.1f cm", v/uvPerMeter*100) }
	extraFormat["clothing/brush"] = cm
	extraFormat["clothing/edge"] = cm
}

// isClothingSlider reports whether a value ID is a clothing setting.
func isClothingSlider(id string) bool { return strings.HasPrefix(id, "clothing/") }

// syncSliders keeps the Clothing tab and the editor in step: a slider
// moved since the last frame sets the editor, and otherwise the editor
// (changed by its keys) sets the slider. A new triangle size reaches the
// selected piece once the slider is let go, so one drag is one undo step.
func (v *viewer) syncSliders() {
	e := v.con.ed
	if e == nil {
		return
	}
	c := &v.con
	for _, m := range clothingSliders {
		val, ok := v.vals[m.ID]
		cur := &e.brush
		last := &c.syncBrush
		if m.ID == "clothing/edge" {
			cur, last = &e.edge, &c.syncEdge
		}
		switch {
		case ok && val != *last:
			// The slider moved.
			if m.ID == "clothing/edge" {
				e.edge = val
				c.edgePending = true
			} else {
				e.brush = val
			}
			e.redraw = true
		case *cur != val:
			v.vals[m.ID] = *cur
		}
		*last = v.vals[m.ID]
	}
	if c.edgePending && !v.ui.AnyActive() {
		c.edgePending = false
		e.setEdge(e.edge)
	}
}

// constructKeys are the global keys that still work in construction mode.
var constructKeys = []input.Key{input.Key1, input.Key3, input.Key7, input.KeySpace, input.KeyK, input.KeyW, input.KeyC}

// pickUV casts the pointer ray at the shown skin and returns the UV point
// it hits first.
func (v *viewer) pickUV(x, y float64, vp viewport) ([2]float64, bool) {
	if v.skin >= len(v.posed) || v.posed[v.skin] == nil {
		return [2]float64{}, false
	}
	verts := v.posed[v.skin]
	s := v.wear.surfaces[v.skin]
	eye, dir := v.cam.ray(x, y, vp)
	best, bt := -1, math.Inf(1)
	var bb [3]float64
	for ti, t := range s.Tris {
		a, b, c := v3(verts[t[0]]), v3(verts[t[1]]), v3(verts[t[2]])
		if d, u, w, ok := rayTri(eye, dir, a, b, c); ok && d < bt {
			best, bt, bb = ti, d, [3]float64{1 - u - w, u, w}
		}
	}
	if best < 0 {
		return [2]float64{}, false
	}
	return s.UVAt(best, bb), true
}

// rayTri intersects a ray with triangle abc (Möller–Trumbore), either
// side, returning the distance and the barycentrics of b and c.
func rayTri(o, d, a, b, c v3) (t, u, w float64, ok bool) {
	e1, e2 := b.sub(a), c.sub(a)
	p := d.cross(e2)
	det := e1.dot(p)
	if math.Abs(det) < 1e-12 {
		return 0, 0, 0, false
	}
	inv := 1 / det
	s := o.sub(a)
	if u = s.dot(p) * inv; u < 0 || u > 1 {
		return 0, 0, 0, false
	}
	q := s.cross(e1)
	if w = d.dot(q) * inv; w < 0 || u+w > 1 {
		return 0, 0, 0, false
	}
	if t = e2.dot(q) * inv; t <= 0 {
		return 0, 0, 0, false
	}
	return t, u, w, true
}

// toggleGarmentMode enters the Garment mode (C), or goes back to the
// mode before it.
func (v *viewer) toggleGarmentMode() {
	from, to := v.panel.mode, modeGarment
	if from == modeGarment {
		to = v.lastMode
	}
	v.panel.mode = to
	v.changeMode(from, to)
}

// changeMode follows the panel's mode changing from from to to: the
// Pose mode shows the bones, and the Garment mode the garment's UV view.
func (v *viewer) changeMode(from, to viewMode) {
	if from != modeGarment {
		v.lastMode = from
	}
	if to == modePose && !v.showBones {
		v.setShowBones(true)
		v.bonesForPose = true
	}
	if from == modePose && v.bonesForPose {
		v.setShowBones(false)
		v.bonesForPose = false
	}
	if to == modeGarment {
		if v.con.ed == nil {
			if err := v.openEditor(v.editPath); err != nil {
				log.Printf("garment mode: %v", err)
				return
			}
		}
		v.con.on = true
		v.con.ed.redraw = true
	}
	if from == modeGarment {
		v.con.on = false
	}
}

// constructSkin follows a skin change.
func (v *viewer) constructSkin() {
	if v.con.ed != nil {
		v.con.ed.setSurface(v.wear.surfaces[v.skin])
		v.con.ed.redraw = true
	}
}
