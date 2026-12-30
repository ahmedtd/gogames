package main

// The Hair (Simulated) mode: our own hairstyles (docs/hairstyles.md),
// grown from the scalp on the morph worker with the body. A style is
// picked from data/hairstyles (or -hairstyle), and each region's length
// and colour edited, regrowing as they change; its regions are painted
// in a UV view beside the body (hairpaint.go); Save writes it back. It replaces
// the Hair mode's MakeHuman style, which is to be removed; the eyebrows
// and eyelashes stay there.

import (
	"fmt"
	"image/color"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ahmedtd/gogames/lib/figure"
	fr "github.com/ahmedtd/gogames/lib/figurerender"
	"github.com/ahmedtd/gogames/lib/hairstyle"
	"github.com/ahmedtd/gogames/lib/imui"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// grownState is the grown style: its file and style (nil for none, and
// never changed in place: the workers read it; an edit makes a new one),
// and what the morpher grew of it.
type grownState struct {
	// dir holds the checked-in styles (defaultHairstyleDir), names their
	// names (files less .json).
	dir   string
	names []string
	// path is st's file ("" for none); edited says st differs from it.
	path   string
	st     *hairstyle.Style
	edited bool
	// gen counts choices and edits, pushed the last the morpher was
	// given, shown the last whose strands are drawn.
	gen, pushed, shown int
	// strands are drawn by meshes, a colour each, placed each frame
	// (updateGrown) into verts; err is the last growing's error.
	strands *figure.Strands
	meshes  []*fr.Mesh
	verts   []mh.V3
	err     error
	// ed paints the style (hairpaint.go).
	ed hairEditor
	// wornSt is worn() of wornOf with wornHidden hidden.
	wornOf, wornSt *hairstyle.Style
	wornHidden     []bool
}

// defaultHairstyleDir holds the checked-in styles, from the repository's
// root, as the other data directories are found.
const defaultHairstyleDir = "data/hairstyles"

// listGrown finds the styles in dir.
func (g *grownState) listGrown(dir string) error {
	g.dir = dir
	files, err := filepath.Glob(filepath.Join(g.dir, "*.json"))
	if err != nil {
		return err
	}
	g.names = nil
	for _, f := range files {
		g.names = append(g.names, strings.TrimSuffix(filepath.Base(f), ".json"))
	}
	return nil
}

// loadGrown wears the style at path, or named so in data/hairstyles.
func (v *viewer) loadGrown(name string) error {
	path := name
	if !strings.ContainsAny(name, "/.") {
		path = filepath.Join(v.hair.grown.dir, name+".json")
	}
	st, err := hairstyle.Load(path)
	if err != nil {
		return err
	}
	v.setGrown(st, path)
	return nil
}

// setGrown wears style st from file path (nil: none), in place of the
// Hair mode's MakeHuman style.
func (v *viewer) setGrown(st *hairstyle.Style, path string) {
	g := &v.hair.grown
	if st != nil && v.hair.sel[0] != "" {
		if err := v.hair.choose(0, ""); err != nil {
			log.Print(err)
		}
	}
	g.st, g.path, g.edited, g.err = st, path, false, nil
	g.ed.reset(st)
	g.gen++
}

// regrow has the style grown again (the skin changed).
func (v *viewer) regrow() {
	if v.hair.grown.st != nil {
		v.hair.grown.gen++
	}
}

// syncGrown gives the morpher the style after a change. Call it on the
// frame's goroutine.
func (v *viewer) syncGrown() {
	g := &v.hair.grown
	if g.pushed == g.gen || v.morph == nil {
		return
	}
	g.pushed = g.gen
	v.morph.setGrown(grownSet{st: g.worn(), gen: g.gen, skin: v.skin})
	v.requestMorph()
}

// takeGrown draws what a morph grew, if it is newer than what is drawn:
// while a slider drags, each result is a choice or two behind.
func (v *viewer) takeGrown(r *morphResult) error {
	g := &v.hair.grown
	if r.strandsGen <= g.shown {
		return nil
	}
	g.shown, g.err = r.strandsGen, r.strandsErr
	if r.strands == g.strands {
		return nil
	}
	v.removeGrownMeshes()
	g.strands = r.strands
	v.takeGrownSim(g.strands)
	if g.strands == nil {
		return nil
	}
	for i := range g.strands.G.Groups {
		topo := g.strands.Topology(i)
		m, err := v.gpu.AddMesh(fmt.Sprintf("hairstyle %d", i), len(topo.Src), topo.Indices, v.hair.grownMaterial(i))
		if err != nil {
			return err
		}
		m.Visible = false // until placed
		g.meshes = append(g.meshes, m)
	}
	return nil
}

// grownMaterial is the grown style's colour i's material.
func (h *hairState) grownMaterial(i int) fr.Material {
	mat := h.grown.strands.Material(i)
	if !h.highlight {
		mat.Spec = 0
	}
	return mat
}

// recolorGrown sets the grown style's materials (the highlight changed).
func (v *viewer) recolorGrown() error {
	for i, m := range v.hair.grown.meshes {
		if err := v.gpu.SetMaterial(m, v.hair.grownMaterial(i)); err != nil {
			return err
		}
	}
	return nil
}

func (v *viewer) removeGrownMeshes() {
	g := &v.hair.grown
	for _, m := range g.meshes {
		v.gpu.RemoveMesh(m)
	}
	g.meshes, g.strands = nil, nil
}

// updateGrown places the grown style's cards on the body drawn: on its
// guides as simulated with the drapes (drapes.go), or before that
// starts skinned with the bones the body drawn was.
func (v *viewer) updateGrown() error {
	g := &v.hair.grown
	if g.strands == nil {
		return nil
	}
	xf := v.shownXF
	if xf == nil {
		xf = v.drapePose()
	}
	if g.strands.Sim != nil {
		// Simulated on the latest pose; drawn on the body drawn, which
		// the morph worker made from an earlier one (else the scalp
		// would lead the head in a hop and cut into it).
		g.strands.Simulated()
		if from := v.drapes.grownXF; from != nil {
			g.strands.Shift(from, xf)
		}
	} else {
		g.strands.Move(xf)
	}
	g.verts = g.strands.Place(g.verts)
	for i, m := range g.meshes {
		if err := v.gpu.UploadVertices(m, g.strands.Topology(i).Pack(g.verts, v.ground)); err != nil {
			return err
		}
		m.Visible = true
	}
	return nil
}

// saveGrownAs writes the style to name in the styles' directory, named so,
// and wears it from there.
func (v *viewer) saveGrownAs(name string) error {
	g := &v.hair.grown
	if strings.ContainsAny(name, `/\.`) {
		return fmt.Errorf("%q: a name, without a directory or extension", name)
	}
	if g.st.Name != name {
		st := *g.st
		st.Name = name // the strands' randomness follows the name
		v.editGrown(&st, "")
	}
	g.path = filepath.Join(g.dir, name+".json")
	if err := v.saveGrown(); err != nil {
		return err
	}
	g.ed.saveAs = ""
	return g.listGrown(g.dir)
}

// saveGrown writes the style back to its file.
func (v *viewer) saveGrown() error {
	g := &v.hair.grown
	data, err := g.st.Marshal()
	if err != nil {
		return err
	}
	if err := os.WriteFile(g.path, append(data, '\n'), 0o644); err != nil {
		return err
	}
	g.edited = false
	return nil
}

// grownMode is the Hair (Simulated) mode: the style and its file; the
// painting's tools; the regions, and the painted one's name, length and
// colour; the highlight, and the camera to the head.
func (v *viewer) grownMode(ui *imui.Context) {
	h := &v.hair
	g := &h.grown
	e := &g.ed
	items := append([]string{"none"}, g.names...)
	sel := 0
	if g.path != "" {
		name := strings.TrimSuffix(filepath.Base(g.path), ".json")
		if i := slices.Index(g.names, name); i >= 0 && filepath.Dir(g.path) == g.dir {
			sel = i + 1
		} else {
			items = append(items, g.path)
			sel = len(items) - 1
		}
	} else if g.st != nil {
		items = append(items, "(new)")
		sel = len(items) - 1
	}
	if ui.Combo("Style", &sel, items) {
		switch {
		case sel == 0:
			v.setGrown(nil, "")
		case g.path == "" && g.st != nil && sel == len(items)-1:
		default:
			if err := v.loadGrown(items[sel]); err != nil {
				g.err = err
			}
		}
	}
	ui.SetItemTooltip("A hairstyle of ours, in data/hairstyles: grown from the scalp with the body")
	if g.err != nil {
		ui.TextWrappedColored(ui.Style.Colors.TextDim, "error: "+g.err.Error())
	}
	ui.BeginFlow()
	if ui.Button("New##grown") {
		v.newGrown()
	}
	ui.SetItemTooltip("A new style: one region, unpainted")
	if g.st != nil && g.path != "" {
		label := "Save"
		if g.edited {
			label = "Save*"
		}
		if ui.Button(label) {
			if err := v.saveGrown(); err != nil {
				g.err = err
			}
		}
		ui.SetItemTooltip("Write the style back to " + g.path)
		if ui.Button("Revert") {
			if err := v.loadGrown(g.path); err != nil {
				g.err = err
			}
		}
		ui.SetItemTooltip("Load the style from its file again")
	}
	ui.EndFlow()
	if g.st == nil {
		ui.TextWrappedColored(ui.Style.Colors.TextDim, "Our own hair, grown from painted regions of the scalp (docs/hairstyles.md). The Hair mode keeps the eyebrows and eyelashes.")
		return
	}
	ui.InputText("Save as##grown", &e.saveAs)
	ui.SetItemTooltip("A name to save the style as, in " + g.dir + "; it becomes the style's name")
	if name := strings.TrimSpace(e.saveAs); name != "" {
		path := filepath.Join(g.dir, name+".json")
		label := "Save as " + name
		if _, err := os.Stat(path); err == nil {
			label = "Overwrite " + name
		}
		if ui.Button(label + "##grownas") {
			if err := v.saveGrownAs(name); err != nil {
				g.err = err
			}
		}
		ui.SetItemTooltip("Write the style to " + path)
	}
	if s := g.strands; s != nil {
		n := 0
		for _, grp := range s.G.Groups {
			n += len(grp.Src)
		}
		ui.TextDisabled(fmt.Sprintf("%d guides, %d card vertices", len(s.G.Guides), n))
	}

	ui.SeparatorText("Paint")
	ui.BeginFlow()
	for t, name := range hairToolNames {
		if ui.ToggleButton(name+"##hairtool", e.tool == hairTool(t)) {
			e.tool = hairTool(t)
			e.redraw = true
		}
	}
	ui.EndFlow()
	switch e.tool {
	case hairPaint:
		ui.SetItemTooltip("Paint the region chosen below: drag on the UV view, or shift-drag on the body; right-drag erases")
	case hairErase:
		ui.SetItemTooltip("Erase from the region chosen below")
	case hairCrown:
		ui.SetItemTooltip("Click on the head to place the crown, which the hair grows away from")
	case hairTie:
		ui.SetItemTooltip("Click on the head to place the tie chosen below, where its hair gathers (or a new tie, with none)")
	}
	if e.radius == 0 {
		e.radius = hairRadius
	}
	r := 1000 * e.radius
	if ui.Slider("Radius##hairbrush", &r, 1000*hairRadiusLo, 1000*hairRadiusHi, imui.SliderOpts{
		Default: 1000 * hairRadius, Reset: 1000 * hairRadius, Format: func(x float64) string { return fmt.Sprintf("%.1f", x) },
	}) {
		e.radius = r / 1000
		e.redraw = true
	}
	ui.SetItemTooltip("The brush's radius, in thousandths of the UV square")
	ui.Checkbox("Mirror##hair", &e.mirror)
	ui.SetItemTooltip("Paint the other side of the head too")
	ui.BeginFlow()
	if ui.Button(fmt.Sprintf("Undo (%d)##grown", len(e.undo))) {
		v.undoGrown(false)
	}
	ui.SetItemTooltip("Ctrl+Z")
	if ui.Button(fmt.Sprintf("Redo (%d)##grown", len(e.redo))) {
		v.undoGrown(true)
	}
	ui.SetItemTooltip("Ctrl+Y or ctrl+shift+Z")
	if ui.Button("Fit the head##uv") {
		e.view.fitHead()
		e.redraw = true
	}
	ui.SetItemTooltip("Show the head's island in the UV view (the wheel zooms, a middle-drag pans)")
	ui.EndFlow()

	ui.SeparatorText("Regions")
	for ri, rg := range g.st.Regions {
		ui.BeginFlow()
		on := ri == e.region
		if ui.ColorButton(fmt.Sprintf("##regcol%d", ri), rgbOf(regionUI(ri)), on, ui.FrameHeight()) ||
			ui.ToggleButton(fmt.Sprintf("%s (%d)##reg%d", rg.Name, len(rg.Strokes), ri), on) {
			e.region = ri
			e.redraw = true
		}
		ui.SetItemTooltip("Paint this region; the number is its strokes")
		shown := ri >= len(e.hidden) || !e.hidden[ri]
		if ui.Checkbox(fmt.Sprintf("Shown##reg%d", ri), &shown) && ri < len(e.hidden) {
			e.hidden[ri] = !shown
			g.gen++
			e.redraw = true
		}
		ui.SetItemTooltip("Grow and shade the region (hide it to see under it; not saved)")
		ui.EndFlow()
	}
	ui.BeginFlow()
	if ui.Button("Add region") {
		v.addRegion()
	}
	if len(g.st.Regions) > 0 && ui.Button("Remove region") {
		v.removeRegion(e.region)
	}
	if len(g.st.Regions) > 0 {
		ui.SetItemTooltip("Remove " + g.st.Regions[e.region].Name)
	}
	ui.EndFlow()
	if ri := e.region; ri < len(g.st.Regions) {
		v.regionUI(ui, ri)
	}
	v.tiesUI(ui)

	ui.Spacing()
	if ui.Checkbox("Strand highlight##grown", &h.highlight) {
		h.recolor = true
	}
	ui.SetItemTooltip("The highlight across the strands; off to compare")
	if ui.Button("Frame the head##grown") {
		v.frameHead()
	}
	ui.SetItemTooltip("Turn the camera to the head, close")
}

// regionUI edits region ri: its name, length and colour.
func (v *viewer) regionUI(ui *imui.Context, ri int) {
	g := &v.hair.grown
	r := g.st.Regions[ri]
	edit := func(key string, f func(r *hairstyle.Region)) {
		v.editRegions(fmt.Sprintf("%s %d", key, ri), func(rs []hairstyle.Region) []hairstyle.Region {
			f(&rs[ri])
			return rs
		})
	}
	name := r.Name
	if ui.InputText(fmt.Sprintf("Name##reg%d", ri), &name) {
		edit("name", func(r *hairstyle.Region) { r.Name = name })
	}
	cm := 100 * r.Length
	if ui.Slider(fmt.Sprintf("Length##%d", ri), &cm, 100*hairstyle.MinLength, 100*hairstyle.MaxLength, imui.SliderOpts{
		Default: 100 * r.Length, Format: func(x float64) string { return fmt.Sprintf("%.0f cm", x) }, Bright: true,
	}) {
		edit("length", func(r *hairstyle.Region) { r.Length = cm / 100 })
	}
	ui.SetItemTooltip("The strands' length")
	ui.BeginFlow()
	for _, p := range hairPresets {
		on := p.eu == r.Melanin[0] && p.pheo == r.Melanin[1]
		if ui.ColorButton(fmt.Sprintf("%s##grown%d", p.name, ri), toSRGB(figure.HairColor(p.eu, p.pheo)), on, 2*ui.FrameHeight()) {
			edit("", func(r *hairstyle.Region) { r.Melanin = [2]float64{p.eu, p.pheo} })
		}
		ui.SetItemTooltip(fmt.Sprintf("%s: eumelanin %g, pheomelanin %g", p.name, p.eu, p.pheo))
	}
	ui.EndFlow()
	format := func(x float64) string { return fmt.Sprintf("%.2f", x) }
	eu, ph := r.Melanin[0], r.Melanin[1]
	if ui.Slider(fmt.Sprintf("Eumelanin##grown%d", ri), &eu, 0, 10, imui.SliderOpts{Default: 2.4, Reset: 2.4, Format: format, Bright: true}) {
		edit("eumelanin", func(r *hairstyle.Region) { r.Melanin[0] = eu })
	}
	ui.SetItemTooltip("Brown to black pigment: 8 is black, 2.4 brown, 0.3 blonde")
	if ui.Slider(fmt.Sprintf("Pheomelanin##grown%d", ri), &ph, 0, 4, imui.SliderOpts{Default: 0, Reset: 0, Format: format, Bright: ph != 0}) {
		edit("pheomelanin", func(r *hairstyle.Region) { r.Melanin[1] = ph })
	}
	ui.SetItemTooltip("Red to yellow pigment: about 3 with little eumelanin is red")
	tint := 100 * r.Scalp
	if ui.Slider(fmt.Sprintf("Scalp tint##grown%d", ri), &tint, 0, 100, imui.SliderOpts{
		Default: 90, Reset: 90, Format: func(x float64) string { return fmt.Sprintf("%.0f%%", x) }, Bright: tint != 0,
	}) {
		edit("scalp", func(r *hairstyle.Region) { r.Scalp = tint / 100 })
	}
	ui.SetItemTooltip("How far the skin under the region takes the hair's colour: about 90% for a head of hair, so no scalp shows between the strands; 0 for body hair")
	vol := 100 * r.Volume
	if ui.Slider(fmt.Sprintf("Volume##grown%d", ri), &vol, 0, 100, imui.SliderOpts{
		Default: 50, Reset: 50, Format: func(x float64) string { return fmt.Sprintf("%.0f%%", x) }, Bright: vol != 0,
	}) {
		edit("volume", func(r *hairstyle.Region) { r.Volume = vol / 100 })
	}
	ui.SetItemTooltip("How much room the hair takes: crowded hair is pushed apart and off the head. 0 lies flat (and through other hair), 50% for most hair, 100% big")

	ui.SeparatorText("Cuts")
	ui.TextWrappedColored(ui.Style.Colors.TextDim, "The region's hair is cut, as it hangs at rest, where it first passes below a plane (drawn by the head).")
	deg := func(x float64) string { return fmt.Sprintf("%.0f°", x) }
	for ci, c := range r.Cuts {
		cutEdit := func(key string, f func(c *hairstyle.Cut)) {
			edit(fmt.Sprintf("cut %s %d", key, ci), func(r *hairstyle.Region) {
				r.Cuts = slices.Clone(r.Cuts)
				f(&r.Cuts[ci])
			})
		}
		ui.TextDisabled(fmt.Sprintf("Cut %d", ci+1))
		hcm := 100 * c.Height
		if ui.Slider(fmt.Sprintf("Height##cut%d.%d", ri, ci), &hcm, -60, 10, imui.SliderOpts{
			Default: -12, Format: func(x float64) string { return fmt.Sprintf("%.0f cm", x) }, Bright: true,
		}) {
			cutEdit("height", func(c *hairstyle.Cut) { c.Height = hcm / 100 })
		}
		ui.SetItemTooltip("Where the plane passes under the head's middle (about eye level): -12 cm is about the chin, -25 the shoulders")
		tilt := c.Tilt
		if ui.Slider(fmt.Sprintf("Tilt##cut%d.%d", ri, ci), &tilt, -hairstyle.MaxTilt, hairstyle.MaxTilt, imui.SliderOpts{Default: 0, Reset: 0, Format: deg, Bright: tilt != 0}) {
			cutEdit("tilt", func(c *hairstyle.Cut) { c.Tilt = tilt })
		}
		ui.SetItemTooltip("Lower towards the front (towards the way Turn says)")
		turn := c.Turn
		if ui.Slider(fmt.Sprintf("Turn##cut%d.%d", ri, ci), &turn, -180, 180, imui.SliderOpts{Default: 0, Reset: 0, Format: deg, Bright: turn != 0}) {
			cutEdit("turn", func(c *hairstyle.Cut) { c.Turn = turn })
		}
		ui.SetItemTooltip("Which way the tilt lowers the plane: 0 the front, 90 the figure's left, 180 the back")
		if ui.Button(fmt.Sprintf("Remove cut %d##cut%d.%d", ci+1, ri, ci)) {
			edit("", func(r *hairstyle.Region) { r.Cuts = slices.Delete(slices.Clone(r.Cuts), ci, ci+1) })
		}
	}
	if ui.Button(fmt.Sprintf("Add cut##reg%d", ri)) {
		edit("", func(r *hairstyle.Region) { r.Cuts = append(slices.Clone(r.Cuts), hairstyle.Cut{Height: -0.12}) })
	}
	ui.SetItemTooltip("Cut the region's hair at a plane, level at the chin to start")
}

// tiesUI lists the ties, and edits the one chosen: its regions, length
// and radius.
func (v *viewer) tiesUI(ui *imui.Context) {
	g := &v.hair.grown
	e := &g.ed
	ui.SeparatorText("Ties")
	ui.TextWrappedColored(ui.Style.Colors.TextDim, "A tie gathers its regions' hair where it is placed (the Tie tool), into a ring: a ponytail. Each strand passes through the ring as far down itself as it lies along the scalp to the tie, and Length more.")
	ui.BeginFlow()
	for ti, t := range g.st.Ties {
		if ui.ToggleButton(fmt.Sprintf("Tie %d (%d)##tie%d", ti+1, len(t.Regions), ti), ti == e.tie) {
			e.tie = ti
			e.redraw = true
		}
		ui.SetItemTooltip("Edit this tie, and place it with the Tie tool; the number is its regions")
	}
	ui.EndFlow()
	ui.BeginFlow()
	if ui.Button("Add tie") {
		v.addTie(tieAt)
		e.tool = hairTie
	}
	ui.SetItemTooltip("Tie the painted region's hair low on the back of the head; then click to place it")
	if e.tie >= 0 && ui.Button("Remove tie") {
		ti := e.tie
		st := *g.st
		st.Ties = slices.Delete(slices.Clone(st.Ties), ti, ti+1)
		v.editGrown(&st, "")
	}
	ui.EndFlow()
	ti := e.tie
	if ti < 0 || ti >= len(g.st.Ties) {
		return
	}
	t := g.st.Ties[ti]
	for ri, r := range g.st.Regions {
		other := g.st.TieOf(ri)
		on := other == ti
		label := r.Name
		if other >= 0 && !on {
			label = fmt.Sprintf("%s (tie %d)", r.Name, other+1)
		}
		if ui.Checkbox(fmt.Sprintf("%s##tie%d.%d", label, ti, ri), &on) {
			v.setTied(ti, ri, on)
		}
		ui.SetItemTooltip("Gather this region's hair in the tie (a region is in one tie at most: this takes it from another)")
	}
	cm := 100 * t.Length
	if ui.Slider(fmt.Sprintf("Length##tie%d", ti), &cm, 0, 100*hairstyle.MaxTieLength, imui.SliderOpts{
		Default: 0, Reset: 0, Format: func(x float64) string { return fmt.Sprintf("%.0f cm", x) }, Bright: cm != 0,
	}) {
		v.editTie(ti, fmt.Sprintf("tie length %d", ti), func(t *hairstyle.Tie) { t.Length = cm / 100 })
	}
	ui.SetItemTooltip("How far below where the hair gathers it is tied: 0 at the head, longer for a tie further down the tail")
	mm := 1000 * t.Radius
	if ui.Slider(fmt.Sprintf("Radius##tie%d", ti), &mm, 1000*hairstyle.MinTieRadius, 1000*hairstyle.MaxTieRadius, imui.SliderOpts{
		Default: 1000 * tieRadius, Reset: 1000 * tieRadius, Format: func(x float64) string { return fmt.Sprintf("%.0f mm", x) }, Bright: true,
	}) {
		v.editTie(ti, fmt.Sprintf("tie radius %d", ti), func(t *hairstyle.Tie) { t.Radius = mm / 1000 })
	}
	ui.SetItemTooltip("The ring's radius: the tail's thickness where it is tied")
}

// rgbOf is c's colour channels, in [0, 1].
func rgbOf(c color.RGBA) [3]float64 {
	return [3]float64{float64(c.R) / 255, float64(c.G) / 255, float64(c.B) / 255}
}
