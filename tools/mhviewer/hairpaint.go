package main

// Painting the Hair mode's style (docs/hairstyles.md, stage
// 2): a UV view beside the body, zoomed to the head, with the regions'
// masks shaded; paint and erase strokes on it or on the body (shift),
// mirrored if asked; the crown placed with a click; undo. A stroke is
// the style's when the button comes up, and the style regrows then.

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"

	"github.com/ahmedtd/gogames/lib/clothing"
	fr "github.com/ahmedtd/gogames/lib/figurerender"
	"github.com/ahmedtd/gogames/lib/hairstyle"
	"github.com/ahmedtd/gogames/lib/imui"
	"github.com/ahmedtd/vmath/vec3"
	"github.com/gogpu/gogpu/input"
)

// hairTool is what the pointer does in the hair UV view.
type hairTool int

const (
	hairPaint hairTool = iota
	hairErase
	hairCrown
	hairTie
)

var hairToolNames = [...]string{"Paint", "Erase", "Crown", "Tie"}

// hairEditor is the Hair mode's painting state.
type hairEditor struct {
	view   uvView
	gpu    uvTarget
	uvID   imui.TextureID
	redraw bool

	tool hairTool
	// region is the region painted; radius the brush's, in UV.
	region int
	radius float64
	mirror bool
	// tie is the tie chosen, which the tie tool places (-1: none).
	tie int
	// hidden regions are not grown or shaded, to see under them; it is
	// the viewer's, not the file's.
	hidden []bool

	// live are the strokes of the drag in progress (two with mirror),
	// not yet the style's; cur their indices, -1 for none yet.
	live      []hairstyle.Stroke
	cur       [2]int
	dragging  bool
	liveErase bool

	pan          bool
	lastX, lastY float32
	fromBody     bool
	// at is the pointer in UV, for the brush's ring, if over the view.
	at   [2]float64
	atOK bool

	// undo and redo hold whole styles (they are never changed in
	// place); key is the last edit's, to fold a slider's drag into one.
	undo, redo []*hairstyle.Style
	key        string

	// overlay is the regions' masks as shaded, made for overlayKey.
	overlay    *image.RGBA
	overlayKey []overlayPart

	// saveAs is the Save as field's name.
	saveAs string
}

// overlayPart is what one region's shading was made from.
type overlayPart struct {
	strokes *hairstyle.Stroke
	n       int
	hidden  bool
	sel     bool
}

const (
	// hairRadius is the brush's radius to start with, and its bounds (UV).
	hairRadius                 = 0.008
	hairRadiusLo, hairRadiusHi = 0.002, 0.04
	// hairOverlaySize is the masks' shading's resolution: the masks'.
	hairOverlaySize = 1024
	// hairUndoMax is how many edits undo keeps.
	hairUndoMax = 200
)

// hairRegionUI are the regions' shading colours, by index.
var hairRegionUI = []color.RGBA{
	{90, 170, 255, 255}, {255, 140, 70, 255}, {120, 220, 120, 255},
	{230, 110, 220, 255}, {240, 220, 90, 255}, {90, 220, 220, 255},
}

func regionUI(i int) color.RGBA { return hairRegionUI[i%len(hairRegionUI)] }

// hairPaneOn says the hair UV view is shown: in the Hair mode, with a
// style worn.
func (v *viewer) hairPaneOn() bool {
	return !v.con.on && v.panel.mode == modeHair && v.hair.grown.st != nil
}

// fitHead shows the head's UV island.
func (u *uvView) fitHead() {
	u.centre = [2]float64{0.81, 0.5}
	u.scale = min(float64(u.w)/0.4, float64(u.h)/0.8)
}

// worn is the style as grown and drawn: st less its hidden regions.
func (g *grownState) worn() *hairstyle.Style {
	if g.st == nil || !slices.Contains(g.ed.hidden, true) {
		return g.st
	}
	if g.wornOf == g.st && slices.Equal(g.wornHidden, g.ed.hidden) {
		return g.wornSt
	}
	st := g.st.Keep(func(ri int) bool { return ri >= len(g.ed.hidden) || !g.ed.hidden[ri] })
	g.wornOf, g.wornHidden, g.wornSt = g.st, slices.Clone(g.ed.hidden), st
	return st
}

// editGrown wears st, an edit of the style worn, keeping the old one for
// undo; an edit with the last one's key (a slider dragging) is folded
// into it.
func (v *viewer) editGrown(st *hairstyle.Style, key string) {
	g := &v.hair.grown
	e := &g.ed
	if key == "" || key != e.key {
		e.undo = append(e.undo, g.st)
		if len(e.undo) > hairUndoMax {
			e.undo = slices.Delete(e.undo, 0, 1)
		}
	}
	e.redo, e.key = nil, key
	g.st, g.edited = st, true
	e.fitHidden(st)
	g.gen++
	e.redraw = true
}

// undoGrown goes back an edit (redo: forward one).
func (v *viewer) undoGrown(redo bool) {
	g := &v.hair.grown
	e := &g.ed
	from, to := &e.undo, &e.redo
	if redo {
		from, to = to, from
	}
	if len(*from) == 0 {
		return
	}
	*to = append(*to, g.st)
	g.st = (*from)[len(*from)-1]
	*from = (*from)[:len(*from)-1]
	g.edited, e.key = true, ""
	e.fitHidden(g.st)
	g.gen++
	e.redraw = true
}

// fitHidden keeps hidden and the region painted to the style's regions
// (when their number changes, all are shown), and the tie chosen to its
// ties.
func (e *hairEditor) fitHidden(st *hairstyle.Style) {
	n, nt := 0, 0
	if st != nil {
		n, nt = len(st.Regions), len(st.Ties)
	}
	if len(e.hidden) != n {
		e.hidden = make([]bool, n)
	}
	e.region = min(max(e.region, 0), max(n-1, 0))
	e.tie = min(max(e.tie, 0), nt-1)
}

// reset forgets the edits of the style before: st is worn now.
func (e *hairEditor) reset(st *hairstyle.Style) {
	e.undo, e.redo, e.key = nil, nil, ""
	e.live, e.dragging = nil, false
	e.hidden, e.region = nil, 0
	e.fitHidden(st)
	e.redraw = true
}

// editRegions wears an edit of the style's regions, by f on a copy.
func (v *viewer) editRegions(key string, f func(rs []hairstyle.Region) []hairstyle.Region) {
	st := *v.hair.grown.st
	st.Regions = f(slices.Clone(st.Regions))
	v.editGrown(&st, key)
}

// addRegion adds a region, unpainted, with the painted one's hair, and
// paints it.
func (v *viewer) addRegion() {
	e := &v.hair.grown.ed
	r := hairstyle.Region{Length: 0.2, Melanin: [2]float64{2.4, 0}, Scalp: 0.9, Volume: 0.5}
	if rs := v.hair.grown.st.Regions; e.region < len(rs) {
		r.Length, r.Melanin, r.Scalp, r.Volume = rs[e.region].Length, rs[e.region].Melanin, rs[e.region].Scalp, rs[e.region].Volume
	}
	names := map[string]bool{}
	for _, r := range v.hair.grown.st.Regions {
		names[r.Name] = true
	}
	for i := len(v.hair.grown.st.Regions) + 1; ; i++ {
		if r.Name = fmt.Sprintf("region %d", i); !names[r.Name] {
			break
		}
	}
	hidden := append(slices.Clone(e.hidden), false)
	v.editRegions("", func(rs []hairstyle.Region) []hairstyle.Region { return append(rs, r) })
	e.hidden = hidden
	e.region = len(v.hair.grown.st.Regions) - 1
	e.redraw = true
}

// removeRegion removes region i.
func (v *viewer) removeRegion(i int) {
	e := &v.hair.grown.ed
	hidden := slices.Delete(slices.Clone(e.hidden), i, i+1)
	v.editGrown(v.hair.grown.st.Keep(func(ri int) bool { return ri != i }), "")
	e.hidden = hidden
	if e.region > i {
		e.region--
	}
	e.fitHidden(v.hair.grown.st)
}

// newGrown wears a new, unpainted style.
func (v *viewer) newGrown() {
	v.setGrown(&hairstyle.Style{
		Version: hairstyle.Version,
		Name:    "untitled",
		Crown:   [2]float64{0.72, 0.48},
		Regions: []hairstyle.Region{{Name: "hair", Length: 0.2, Melanin: [2]float64{2.4, 0}, Scalp: 0.9, Volume: 0.5}},
	}, "")
	v.hair.grown.edited = true
}

// handleHairInput feeds the hair tools: the pointer over the UV view, or
// over the body with shift held. It reports whether it took the pointer
// (so the 3D view should not orbit).
func (v *viewer) handleHairInput(ms *input.MouseState, kb *input.KeyboardState, mx, my, wheel float32, vp fr.Viewport, uvX, uvW int) bool {
	g := &v.hair.grown
	e := &g.ed
	inUV := int(mx) >= uvX && int(mx) < uvX+uvW
	in3D := mx >= vp.X && mx < vp.X+vp.W
	dx, dy := mx-e.lastX, my-e.lastY
	e.lastX, e.lastY = mx, my
	left, right := ms.Pressed(input.MouseButtonLeft), ms.Pressed(input.MouseButtonRight)
	var uv [2]float64
	ok := false
	switch {
	case e.pan:
		e.view.pan(float64(dx), float64(dy))
		e.redraw = true
		if !ms.Pressed(input.MouseButtonMiddle) {
			e.pan = false
		}
		return true
	case inUV:
		if ms.JustPressed(input.MouseButtonMiddle) {
			e.pan = true
			return true
		}
		if wheel != 0 {
			e.view.zoom(math.Pow(1.15, float64(wheel)), float64(int(mx)-uvX), float64(my))
			e.redraw = true
		}
		uv, ok = e.view.toUV(float64(int(mx)-uvX)+0.5, float64(my)+0.5), true
	case in3D && (kb.Modifier(input.ModShift) || e.fromBody && (left || right)):
		uv, ok = v.pickUV(float64(mx), float64(my), vp)
		e.fromBody = left || right
	}
	if !left && !right {
		e.fromBody = false
	}
	if ok != e.atOK || ok && uv != e.at {
		e.at, e.atOK = uv, ok
		e.redraw = true
	}
	v.hairPointer(uv, ok, left, right, ms.JustPressed(input.MouseButtonLeft), ms.JustPressed(input.MouseButtonRight))
	return ok || e.dragging || e.fromBody
}

// hairPointer runs the tool: a left drag paints (or erases, with the
// erase tool), a right drag erases; with the crown tool a click places
// the crown.
func (v *viewer) hairPointer(uv [2]float64, ok, left, right, leftPressed, rightPressed bool) {
	g := &v.hair.grown
	e := &g.ed
	surf := v.wear.surfaces[v.skin]
	switch {
	case e.dragging && ok && (left || right):
		e.extend(surf, uv)
	case e.dragging && !left && !right:
		e.dragging = false
		v.commitStrokes()
	case !e.dragging && ok && e.tool == hairCrown && leftPressed:
		if _, _, on := surf.Locate(uv); !on {
			g.err = fmt.Errorf("the crown must be on the skin")
			return
		}
		st := *g.st
		st.Crown = uv
		v.editGrown(&st, "")
	case !e.dragging && ok && e.tool == hairTie && leftPressed:
		if _, _, on := surf.Locate(uv); !on {
			g.err = fmt.Errorf("a tie must be on the skin")
			return
		}
		if e.tie < 0 {
			v.addTie(uv)
			return
		}
		v.editTie(e.tie, "", func(t *hairstyle.Tie) { t.At = uv })
	case !e.dragging && ok && (leftPressed && e.tool != hairCrown && e.tool != hairTie || rightPressed) && len(g.st.Regions) > 0:
		erase := rightPressed || e.tool == hairErase
		e.live, e.cur, e.dragging = nil, [2]int{-1, -1}, true
		e.liveErase = erase
		e.extend(surf, uv)
	}
}

// A new tie's radius (m), and where it gathers: low on the back of the
// head, on its middle line.
const tieRadius = 0.012

var tieAt = [2]float64{0.716, 0.199}

// addTie adds a tie at uv, of the painted region if no tie has it, and
// chooses it.
func (v *viewer) addTie(uv [2]float64) {
	g := &v.hair.grown
	st := *g.st
	t := hairstyle.Tie{At: uv, Radius: tieRadius}
	if ri := g.ed.region; ri < len(st.Regions) && st.TieOf(ri) < 0 {
		t.Regions = []int{ri}
	}
	st.Ties = append(slices.Clone(st.Ties), t)
	v.editGrown(&st, "")
	g.ed.tie = len(st.Ties) - 1
}

// editTie wears an edit of tie ti, by f on a copy.
func (v *viewer) editTie(ti int, key string, f func(t *hairstyle.Tie)) {
	st := *v.hair.grown.st
	st.Ties = slices.Clone(st.Ties)
	t := st.Ties[ti]
	t.Regions = slices.Clone(t.Regions)
	f(&t)
	st.Ties[ti] = t
	v.editGrown(&st, key)
}

// setTied puts region ri in tie ti (on: out of any other) or out of it.
func (v *viewer) setTied(ti, ri int, on bool) {
	st := *v.hair.grown.st
	st.Ties = slices.Clone(st.Ties)
	for k := range st.Ties {
		t := &st.Ties[k]
		t.Regions = slices.DeleteFunc(slices.Clone(t.Regions), func(r int) bool { return r == ri })
		if on && k == ti {
			t.Regions = append(t.Regions, ri)
			slices.Sort(t.Regions)
		}
	}
	v.editGrown(&st, "")
}

// extend takes the drag's stroke, and its mirror image, to uv.
func (e *hairEditor) extend(surf *clothing.Surface, uv [2]float64) {
	e.extendStroke(0, uv)
	if e.mirror {
		if q, ok := surf.MirrorUV(uv); ok {
			e.extendStroke(1, q)
		}
	}
}

// extendStroke adds uv to live stroke cur[k], or starts one there: a
// point paintSpacing of the radius past the last, or a new stroke past
// paintJump (across a seam).
func (e *hairEditor) extendStroke(k int, uv [2]float64) {
	if si := e.cur[k]; si >= 0 {
		s := &e.live[si]
		d := dist2(s.Points[len(s.Points)-1], uv)
		if d < paintSpacing*s.Radius {
			return
		}
		if d <= paintJump {
			s.Points = append(s.Points, uv)
			e.redraw = true
			return
		}
	}
	e.live = append(e.live, hairstyle.Stroke{Radius: e.radius, Points: [][2]float64{uv}, Erase: e.liveErase})
	e.cur[k] = len(e.live) - 1
	e.redraw = true
}

// commitStrokes makes the drag's strokes the painted region's.
func (v *viewer) commitStrokes() {
	e := &v.hair.grown.ed
	live := e.live
	e.live = nil
	if len(live) == 0 || e.region >= len(v.hair.grown.st.Regions) {
		return
	}
	v.editRegions("", func(rs []hairstyle.Region) []hairstyle.Region {
		r := &rs[e.region]
		r.Strokes = append(slices.Clone(r.Strokes), live...)
		return rs
	})
}

// hairKeys handles the painting's keys: ctrl+Z undoes, ctrl+Y or
// ctrl+shift+Z redoes. It reports whether it took them (the global keys
// are off while ctrl is held).
func (v *viewer) hairKeys(kb *input.KeyboardState) bool {
	if !kb.Modifier(input.ModControl) {
		return false
	}
	switch {
	case kb.JustPressed(input.KeyZ):
		v.undoGrown(kb.Modifier(input.ModShift))
	case kb.JustPressed(input.KeyY):
		v.undoGrown(true)
	}
	return true
}

// syncHairUV draws the hair UV view again when it changed.
func (v *viewer) syncHairUV(w, h int) error {
	e := &v.hair.grown.ed
	first := e.view.w == 0
	changed, err := v.readyUV(&e.view, &e.gpu, &e.uvID, w, h)
	if err != nil {
		return err
	}
	if first {
		e.view.fitHead()
	}
	if e.view.tex != v.con.view.tex {
		e.view.setTexture(v.con.view.tex)
		changed = true
	}
	if e.updateOverlay(v.hair.grown.st) {
		dev, q := v.gpu.Device(), v.gpu.Queue()
		if err := e.gpu.upload(dev, q, &e.gpu.extra, e.overlay); err != nil {
			return err
		}
		changed = true
	}
	if changed || e.redraw {
		e.view.drawHair(e, v.hair.grown.st, v.wear.surfaces[v.skin])
		e.redraw = false
		e.gpu.pending = true
	}
	return nil
}

// updateOverlay shades the regions' masks again if they changed, and
// reports whether it did.
func (e *hairEditor) updateOverlay(st *hairstyle.Style) bool {
	key := make([]overlayPart, len(st.Regions))
	for ri, r := range st.Regions {
		key[ri] = overlayPart{n: len(r.Strokes), hidden: ri < len(e.hidden) && e.hidden[ri], sel: ri == e.region}
		if len(r.Strokes) > 0 {
			key[ri].strokes = &r.Strokes[0]
		}
	}
	if e.overlay != nil && slices.Equal(key, e.overlayKey) {
		return false
	}
	e.overlay, e.overlayKey = hairOverlay(st, e.hidden, e.region), key
	return true
}

// hairOverlay shades the regions' masks in their colours, the painted
// one stronger, in the skin texture's layout (row 0 at v = 1); straight
// alpha.
func hairOverlay(st *hairstyle.Style, hidden []bool, sel int) *image.RGBA {
	const n = hairOverlaySize
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	for ri, cov := range st.Painted(n) {
		if ri < len(hidden) && hidden[ri] {
			continue
		}
		c, a := regionUI(ri), 0.4
		if ri == sel {
			a = 0.65
		}
		for i, x := range cov {
			if x == 0 {
				continue
			}
			img.Pix[4*i], img.Pix[4*i+1], img.Pix[4*i+2] = c.R, c.G, c.B
			img.Pix[4*i+3] = uint8(math.Round(float64(x) * a * 255))
		}
	}
	return img
}

// drawHair rebuilds the hair UV view: the skin, the masks, the drag's
// strokes, the crown, the ties (each a double ring) and the brush.
func (u *uvView) drawHair(e *hairEditor, st *hairstyle.Style, surf *clothing.Surface) {
	u.dl.Reset(float32(u.w), float32(u.h), nil)
	u.drawBackdrop(surf)
	if e.overlay != nil && e.gpu.extra.id != 0 {
		x0, y0 := u.toPx([2]float64{0, 1})
		x1, y1 := u.toPx([2]float64{1, 0})
		u.dl.Image(e.gpu.extra.id, imui.Rect{X0: float32(x0), Y0: float32(y0), X1: float32(x1), Y1: float32(y1)},
			0, 0, hairOverlaySize, hairOverlaySize, color.RGBA{255, 255, 255, 255})
	}
	for _, s := range e.live {
		// Opaque: see-through dots and segments overlap in bands.
		c := regionUI(e.region)
		if s.Erase {
			c = uvBG
		}
		w := 2 * s.Radius * u.scale
		for k, p := range s.Points {
			u.dot(p, w/2, c)
			if k > 0 {
				u.line(s.Points[k-1], p, w, c, 0)
			}
		}
	}
	if st != nil {
		u.ring(st.Crown, 7, uvSelected)
		u.cross(st.Crown, 4, uvSelected)
		for ti, t := range st.Ties {
			c := uvBrushRing
			if ti == e.tie {
				c = uvSelected
			}
			u.ring(t.At, 6, c)
			u.ring(t.At, 3, c)
		}
	}
	if e.atOK {
		if e.tool == hairCrown || e.tool == hairTie {
			u.cross(e.at, 6, uvBrushRing)
		} else {
			u.ring(e.at, e.radius*u.scale, uvBrushRing)
		}
	}
}

// The cuts in the 3D view: each of the painted region's planes as a
// square frame with lines across it, about the head, moving with it; and
// the chosen tie's ring, where it is held.
const (
	cutCap   = 1 << 12 // GPU vertices
	cutHalf  = 0.16    // half a frame's side (m)
	cutLines = 4       // lines across each way, inside the frame
	cutTube  = 0.0012
	tieSides = 24 // the ring's segments
)

var cutMaterial = fr.Material{Tint: [4]float32{1, 0.55, 0.15, 1}, Wrap: 0.5, Spec: 0.2, Shininess: 20}

// updateCuts draws the painted region's cuts and the chosen tie's ring,
// while the hair UV view is shown.
func (v *viewer) updateCuts() error {
	if v.cutMesh == nil {
		return nil
	}
	g := &v.hair.grown
	e := &g.ed
	var cuts []hairstyle.Cut
	var ring *hairstyle.GrownTie
	if v.hairPaneOn() && g.strands != nil {
		if e.region < len(g.st.Regions) {
			cuts = g.st.Regions[e.region].Cuts
		}
		if e.tie >= 0 && e.tie < len(g.strands.G.Ties) {
			ring = &g.strands.G.Ties[e.tie]
		}
	}
	show := len(cuts) > 0 || ring != nil
	v.cutMesh.Visible = show
	if !show {
		return nil
	}
	xf := v.shownXF
	if xf == nil {
		xf = v.drapePose()
	}
	head := xf[g.strands.HeadBone]
	place := func(p vec3.T) v3 { return v.renderPos(head.Apply(p)) }
	var out []byte
	for _, c := range cuts {
		o, n := c.Plane(g.strands.G.Head)
		// Across the plane: u to the side, w front to back.
		u := vec3.Normalize(vec3.CProd(vec3.T{0, 0, 1}, n))
		w := vec3.CProd(n, u)
		at := func(a, b float64) v3 {
			return place(vec3.AddVV(vec3.AddVV(o, vec3.MulVS(u, a*cutHalf)), vec3.MulVS(w, b*cutHalf)))
		}
		for k := range cutLines + 2 {
			f := 2*float64(k)/float64(cutLines+1) - 1
			out = tube(out, at(f, -1), at(f, 1), cutTube)
			out = tube(out, at(-1, f), at(1, f), cutTube)
		}
	}
	if ring != nil {
		// Level, round the tail; a little out from the hair through it.
		r := ring.Radius + 2*cutTube
		at := func(k int) v3 {
			a := 2 * math.Pi * float64(k) / tieSides
			return place(vec3.AddVV(ring.Rest, vec3.T{r * math.Cos(a), 0, r * math.Sin(a)}))
		}
		for k := range tieSides {
			out = tube(out, at(k), at(k+1), 2*cutTube)
		}
	}
	out = out[:min(len(out), cutCap*fr.VertexStride)]
	v.cutMesh.SetIndexCount(len(out) / fr.VertexStride)
	return v.gpu.UploadVertices(v.cutMesh, out)
}
