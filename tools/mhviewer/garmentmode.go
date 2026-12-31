package main

// The Garment mode (docs/viewer-ui.md): a tree of the loaded garments,
// their pieces, and each piece's regions and drapes. Clicking a garment
// edits it, with the UV view beside the body; each garment keeps its
// editor, and so its undo history, while another is edited. Below the
// tree: the edited garment's file, the tool palette, the tool's settings
// and its help.

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ahmedtd/gogames/lib/clothing"
	"github.com/ahmedtd/gogames/lib/imui"
)

// garmentEntry is a loaded garment's editing state; viewer.gar runs
// parallel to the wardrobe's garments.
type garmentEntry struct {
	// ed is the garment's editor, made when it is first opened in the
	// tree or edited.
	ed *editor
	// confirm is set once Unload was clicked with unsaved changes: a
	// second click discards them.
	confirm bool
}

// fileBrowser is the Load... file browser: a folder's garments and
// subfolders, and a path to type.
type fileBrowser struct {
	open      bool
	dir, path string
	msg       string
	// listed is the folder entries were read for.
	listed  string
	entries []os.DirEntry
}

// loadResult is a garment loaded and conformed off the main goroutine.
type loadResult struct {
	path  string
	p     *clothing.Pattern
	gs    []*clothing.Garment
	parts [][]*garmentPart
	err   error
}

// garmentTools are the palette's tools, in order, and their keys.
var garmentTools = []struct {
	t   edTool
	key string
}{
	{toolPiece, "N"}, {toolEdit, "E"}, {toolMaterial, "A"}, {toolRelax, "R"},
	{toolStitch, "S"}, {toolTrim, "B"}, {toolGather, "H"}, {toolDrape, "V"},
	{toolSlit, "L"}, {toolDecor, "D"}, {toolLace, "J"}, {toolGuide, "G"}, {toolPaint, "P"},
}

// garmentSubdir, in the data directory, is where Load... and New start.
const garmentSubdir = "garments"

// syncGarments keeps viewer.gar as long as the wardrobe's garments.
func (v *viewer) syncGarments() {
	for len(v.gar) < len(v.wear.patterns) {
		v.gar = append(v.gar, garmentEntry{})
	}
}

// garmentOf is the index of the garment ed edits, or -1.
func (v *viewer) garmentOf(ed *editor) int {
	for i, g := range v.gar {
		if g.ed == ed && ed != nil {
			return i
		}
	}
	return -1
}

// garmentEditor is garment i's editor, made from its file if it has
// none yet.
func (v *viewer) garmentEditor(i int) (*editor, error) {
	v.syncGarments()
	g := &v.gar[i]
	if g.ed != nil {
		return g.ed, nil
	}
	ed, err := newEditor(v.wear.surfaces[v.skin], v.wear.paths[i])
	if err != nil {
		return nil, err
	}
	ed.changed = false // the wardrobe has it conformed already
	g.ed = ed
	return ed, nil
}

// editGarment edits garment i: the UV view opens beside the body.
func (v *viewer) editGarment(i int) {
	ed, err := v.garmentEditor(i)
	if err != nil {
		log.Printf("editing %s: %v", v.wear.paths[i], err)
		return
	}
	c := &v.con
	if c.ed == ed {
		return
	}
	if ed.surf != v.wear.surfaces[v.skin] {
		ed.setSurface(v.wear.surfaces[v.skin])
	}
	c.ed, c.slot = ed, i
	c.view.tex = v.skinTex
	c.on = v.panel.mode == modeGarment
	if ed.panel != nil {
		c.fitPanel()
	} else {
		c.view.fit()
	}
	ed.redraw = true
}

// stopEditing closes the UV view; the garment keeps its editor.
func (v *viewer) stopEditing() {
	v.con.ed, v.con.slot, v.con.on = nil, -1, false
}

// newGarment starts an empty garment at a new file in dir, and edits it.
func (v *viewer) newGarment(dir string) {
	path := ""
	for n := 1; ; n++ {
		name := "untitled"
		if n > 1 {
			name = fmt.Sprintf("untitled-%d", n)
		}
		path = filepath.Join(dir, name+clothing.GarmentExt)
		if _, err := os.Stat(path); err != nil && !slices.Contains(v.wear.paths, path) {
			break
		}
	}
	v.addGarmentAt(path)
}

// addGarmentAt adds the garment at path, loading it if the file is there
// (on this goroutine) or else starting it empty, and edits it.
func (v *viewer) addGarmentAt(path string) error {
	p, err := clothing.LoadGarment(path)
	var gs []*clothing.Garment
	var parts [][]*garmentPart
	switch {
	case os.IsNotExist(err):
		p = &clothing.Pattern{Name: strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))}
		gs = v.wear.emptyGarments(p)
		parts = dressAll(gs)
	case err != nil:
		return err
	default:
		if gs, parts, err = v.wear.conform(p); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	return v.takeGarment(loadResult{path: path, p: p, gs: gs, parts: parts})
}

// loadGarment loads and conforms the garment at path off the main
// goroutine; takeLoads adds it. A garment already loaded is edited.
func (v *viewer) loadGarment(path string) {
	if i := slices.Index(v.wear.paths, path); i >= 0 {
		v.editGarment(i)
		return
	}
	if v.loads == nil {
		v.loads = make(chan loadResult, 4)
	}
	v.loading++
	w := v.wear
	go func() {
		r := loadResult{path: path}
		if r.p, r.err = clothing.LoadGarment(path); r.err == nil {
			r.gs, r.parts, r.err = w.conform(r.p)
		}
		v.loads <- r
	}()
}

// takeLoads adds the garments loadGarment finished.
func (v *viewer) takeLoads() error {
	for {
		select {
		case r := <-v.loads:
			v.loading--
			if r.err != nil {
				v.browse.msg = fmt.Sprintf("couldn't load %s: %v", r.path, r.err)
				log.Print(v.browse.msg)
				continue
			}
			if err := v.takeGarment(r); err != nil {
				return err
			}
		default:
			return nil
		}
	}
}

// takeGarment wears a loaded garment and edits it.
func (v *viewer) takeGarment(r loadResult) error {
	i := v.wear.add(r.path, r.p, r.gs, r.parts)
	v.syncGarments()
	if err := v.wearChanged(); err != nil {
		return err
	}
	v.editGarment(i)
	return nil
}

// wearChanged shows the wardrobe after garments came or went: their
// meshes, the skin they cover, and the morph that fits them. Before the
// renderer starts, it makes the meshes (and shows the skin) itself.
func (v *viewer) wearChanged() error {
	if v.gpu == nil {
		return nil
	}
	if err := v.wear.syncMeshes(v.gpu); err != nil {
		return err
	}
	v.setSkin(v.skin)
	v.requestMorph()
	return nil
}

// unloadGarment takes garment i out of the wardrobe.
func (v *viewer) unloadGarment(i int) error {
	switch {
	case v.con.slot == i:
		v.stopEditing()
	case v.con.slot > i:
		v.con.slot--
	}
	v.wear.remove(i)
	v.syncGarments()
	v.gar = slices.Delete(v.gar, i, i+1)
	return v.wearChanged()
}

// garmentMode is the Garment mode's content.
func (v *viewer) garmentMode(ui *imui.Context) {
	v.syncGarments()
	v.garmentTree(ui)
	e := v.con.ed
	if e == nil {
		ui.Spacing()
		ui.TextWrappedColored(ui.Style.Colors.TextDim, "Click a garment to edit it, or New to start one")
		return
	}
	ui.SeparatorText("Editing " + e.name)
	ui.InputText("File", &e.path)
	ui.SetItemTooltip("Where Save writes the garment; Enter keeps an edit, Escape drops it")
	if ui.InputText("Name", &e.name) {
		e.modified, e.redraw = true, true
	}
	v.garmentActions(ui, e)
	v.toolPalette(ui, e)
	v.toolSettings(ui, e)
	if ui.TreeNode("Help: "+toolNames[e.tool]+"##help", imui.TreeOpts{DefaultOpen: true}).Open {
		for _, l := range e.toolHelp() {
			c := ui.Style.Colors.TextDim
			if strings.HasSuffix(l, ":") {
				c = ui.Style.Colors.Text
			}
			ui.TextWrappedColored(c, l)
		}
		ui.TreePop()
	}
}

// garmentTree is the tree of loaded garments.
func (v *viewer) garmentTree(ui *imui.Context) {
	root := ui.TreeNode("Loaded Garments", imui.TreeOpts{DefaultOpen: true})
	ui.SameLine()
	if ui.ToggleButton("Load...", v.browse.open) {
		v.browse.open = !v.browse.open
		if v.browse.dir == "" {
			v.browse.dir = v.garmentDir()
		}
	}
	ui.SetItemTooltip("Choose a .garment file to load; more than one can be worn at once")
	ui.SameLine()
	if ui.Button("New") {
		v.newGarment(v.garmentDir())
	}
	ui.SetItemTooltip("Start an empty garment, and edit it")
	if !root.Open {
		return
	}
	if v.browse.open {
		v.fileBrowser(ui)
	}
	if v.loading > 0 {
		ui.TextWrappedColored(ui.Style.Colors.TextDim, "loading...")
	}
	if len(v.wear.patterns) == 0 {
		ui.TextWrappedColored(ui.Style.Colors.TextDim, "No garments loaded")
	}
	for i := 0; i < len(v.wear.patterns); i++ {
		g := &v.gar[i]
		name := v.wear.patterns[i].Name
		if g.ed != nil {
			name = g.ed.name
			if g.ed.modified {
				name += " *"
			}
		}
		id := fmt.Sprintf("##garment%d", i)
		res := ui.TreeNode(name+id, imui.TreeOpts{Select: true, Selected: i == v.con.slot, DefaultOpen: i == v.con.slot})
		if res.Clicked {
			v.editGarment(i)
		}
		ui.SetItemTooltip(v.wear.paths[i] + "\nClick to edit it")
		ui.SameLine()
		worn := !v.wear.hidden[i]
		if ui.Checkbox("Worn"+id, &worn) {
			v.wear.setHidden(i, !worn)
			if v.gpu != nil {
				v.setSkin(v.skin)
			}
		}
		ui.SameLine()
		label := "Unload"
		if g.confirm {
			label = "Discard changes?"
		}
		if ui.Button(label + id) {
			if g.ed != nil && g.ed.modified && !g.confirm {
				g.confirm = true
			} else {
				if err := v.unloadGarment(i); err != nil {
					log.Print(err)
				}
				if res.Open {
					ui.TreePop()
				}
				break
			}
		}
		if res.Open {
			if e, err := v.garmentEditor(i); err != nil {
				ui.TextWrappedColored(ui.Style.Colors.TextDim, err.Error())
			} else {
				v.pieceNodes(ui, i, e)
			}
			ui.TreePop()
		}
	}
	ui.TreePop()
}

// garmentDir is where Load... and New start: the first loaded garment's
// folder, or the data directory's garments.
func (v *viewer) garmentDir() string {
	if len(v.wear.paths) > 0 {
		return filepath.Dir(v.wear.paths[0])
	}
	return filepath.Join(v.root, garmentSubdir)
}

// fileBrowser lists a folder's subfolders and garments to load.
func (v *viewer) fileBrowser(ui *imui.Context) {
	b := &v.browse
	if b.listed != b.dir {
		b.listed, b.entries, b.msg = b.dir, nil, ""
		ents, err := os.ReadDir(b.dir)
		if err != nil {
			b.msg = err.Error()
		}
		for _, d := range ents {
			if d.IsDir() || strings.HasSuffix(d.Name(), clothing.GarmentExt) {
				b.entries = append(b.entries, d)
			}
		}
	}
	ui.TextWrappedColored(ui.Style.Colors.TextDim, "In "+b.dir+":")
	if ui.TreeNode("..##browse", imui.TreeOpts{Leaf: true, Select: true}).Clicked {
		b.dir = filepath.Dir(b.dir)
		if abs, err := filepath.Abs(b.dir); err == nil && filepath.Base(b.dir) == ".." {
			b.dir = abs
		}
	}
	for _, d := range b.entries {
		name := d.Name()
		if d.IsDir() {
			name += "/"
		}
		if ui.TreeNode(name+"##browse", imui.TreeOpts{Leaf: true, Select: true, Dim: d.IsDir()}).Clicked {
			path := filepath.Join(b.dir, d.Name())
			if d.IsDir() {
				b.dir = path
			} else {
				v.loadGarment(path)
			}
		}
	}
	ui.InputText("Path##browse", &b.path)
	ui.SetItemTooltip("A garment's file, to load by name")
	if ui.Button("Load path") && b.path != "" {
		v.loadGarment(b.path)
	}
	ui.SameLine()
	if ui.Button("Close##browse") {
		b.open = false
	}
	if b.msg != "" {
		ui.TextWrappedColored(ui.Style.Colors.TextDim, b.msg)
	}
}

// pieceNodes are garment i's pieces in the tree (or, while a drape's
// panel is open, the panel), each with its regions and drapes.
func (v *viewer) pieceNodes(ui *imui.Context, i int, e *editor) {
	editing := i == v.con.slot
	if e.panel != nil {
		label := fmt.Sprintf("Drape %d's panel##panel%d", e.panel.drape+1, i)
		if ui.TreeNode(label, imui.TreeOpts{DefaultOpen: true}).Open {
			ui.SetItemTooltip(e.drapeName(e.drapes[e.panel.drape]) + "\nU (or Back to the body) leaves it")
			for _, p := range e.pieces {
				v.regionNodes(ui, i, e, p)
			}
			ui.TreePop()
		}
		return
	}
	if len(e.pieces) == 0 {
		ui.TextWrappedColored(ui.Style.Colors.TextDim, "No pieces: draw one with the piece tool")
	}
	for _, p := range e.pieces {
		label := fmt.Sprintf("Piece %d: %s##g%dp%d", p.id, e.materialName(p.mat), i, p.id)
		res := ui.TreeNode(label, imui.TreeOpts{Select: true, Selected: editing && e.sel == p.id, DefaultOpen: len(e.pieces) <= 3})
		if res.Clicked {
			v.editGarment(i)
			if e.tool != toolEdit {
				e.setTool(toolEdit)
			}
			e.sel, e.redraw = p.id, true
		}
		ui.SetItemTooltip(fmt.Sprintf("%d triangles; click to select it", len(p.pc.Tris)))
		if res.Open {
			v.regionNodes(ui, i, e, p)
			v.drapeNodes(ui, i, e, p)
			ui.TreePop()
		}
	}
}

// regionNodes are a piece's regions: the areas its outline and lines
// enclose, each in one material.
func (v *viewer) regionNodes(ui *imui.Context, i int, e *editor, p *edPiece) {
	region, n := v.regionsOf(p.pc)
	first := make([]int, n)
	for k := range first {
		first[k] = -1
	}
	for ti, g := range region {
		if first[g] < 0 {
			first[g] = ti
		}
	}
	sel := -1
	if q, tris := e.selectedRegion(); q == p && len(tris) > 0 && i == v.con.slot {
		sel = int(region[tris[0]])
	}
	for g, ti := range first {
		if ti < 0 {
			continue
		}
		label := fmt.Sprintf("Region %d: %s##g%dp%dr%d", g+1, e.materialName(p.pc.TriMat[ti]), i, p.id, g)
		if ui.TreeNode(label, imui.TreeOpts{Leaf: true, Select: true, Selected: g == sel}).Clicked {
			v.editGarment(i)
			e.setTool(toolMaterial)
			e.region = &regionRef{p.id, triCentroid(p.pc, ti)}
			e.mat, e.redraw = p.pc.TriMat[ti], true
		}
		ui.SetItemTooltip("Click to select it, and pick its material below")
	}
}

// regionsOf is pc's regions (clothing.Piece.Regions), cached by piece.
func (v *viewer) regionsOf(pc *clothing.Piece) ([]int32, int) {
	if r, ok := v.regions[pc]; ok {
		return r.region, r.n
	}
	if v.regions == nil || len(v.regions) > 256 {
		v.regions = map[*clothing.Piece]pieceRegions{}
	}
	region, n := pc.Regions()
	v.regions[pc] = pieceRegions{region, n}
	return region, n
}

// pieceRegions is a piece's regions, cached.
type pieceRegions struct {
	region []int32
	n      int
}

// drapeNodes are the drapes hanging from a piece's outline and lines.
func (v *viewer) drapeNodes(ui *imui.Context, i int, e *editor, p *edPiece) {
	type at struct{ line, j int }
	var ks []uint16
	where := map[uint16]at{}
	note := func(k uint16, line, j int) {
		if k == 0 {
			return
		}
		if _, ok := where[k]; !ok {
			ks = append(ks, k)
			where[k] = at{line, j}
		}
	}
	for j := range p.out.Poly {
		note(p.out.DrapeAt(j), -1, j)
	}
	for l := range p.out.Lines {
		for j := range p.out.Lines[l].Stitched {
			note(p.out.Lines[l].DrapeAt(j), l, j)
		}
	}
	_, _, _, selK := e.selectedDrape()
	for _, k := range ks {
		if int(k) > len(e.drapes) {
			continue
		}
		w := where[k]
		id := fmt.Sprintf("##g%dp%dd%d", i, p.id, k)
		selected := i == v.con.slot && selK == int(k)-1
		if ui.TreeNode(fmt.Sprintf("Drape %d", k)+id, imui.TreeOpts{Leaf: true, Select: true, Selected: selected}).Clicked {
			v.selectDrape(i, e, p, w.line, w.j)
		}
		ui.SetItemTooltip(e.drapeName(e.drapes[k-1]) + "\nClick to select it, and set it below")
		ui.SameLine()
		if ui.Button("Open panel" + id) {
			v.selectDrape(i, e, p, w.line, w.j)
			v.togglePanel()
		}
		ui.SetItemTooltip("U: its cloth laid flat, for its hem, regions, slits and trims")
	}
}

// selectDrape edits garment i and selects the drape on edge j of piece
// p's outline (or of its line) with the drape tool.
func (v *viewer) selectDrape(i int, e *editor, p *edPiece, line, j int) {
	v.editGarment(i)
	e.setTool(toolDrape)
	e.drapeSel = &drapeSel{id: p.id, line: line, k: j}
	e.redraw = true
}

// garmentActions are the editor's buttons: undo, redo, save, mirroring,
// the drape panel and fitting the view.
func (v *viewer) garmentActions(ui *imui.Context, e *editor) {
	ui.BeginFlow()
	if ui.Button("Undo") {
		e.undoEdit()
	}
	ui.SetItemTooltip("Ctrl+Z")
	if ui.Button("Redo") {
		e.redoEdit()
	}
	ui.SetItemTooltip("Ctrl+Y")
	if ui.Button("Save") {
		if err := e.save(); err != nil {
			e.msg = "save failed: " + err.Error()
		}
		e.redraw = true
	}
	ui.SetItemTooltip("Ctrl+S")
	if ui.ToggleButton("Mirror mode", e.mirror) {
		e.toggleMirror()
	}
	ui.SetItemTooltip("X: new pieces, guides and strokes get a mirrored twin")
	if e.piece(e.sel) != nil && ui.Button("Mirror piece") {
		e.mirrorSelected()
	}
	ui.SetItemTooltip("Y: a mirrored twin of the selected piece")
	if e.panel != nil {
		if ui.Button("Back to the body") {
			v.togglePanel()
		}
		ui.SetItemTooltip("U")
	} else if q, _, _, _ := e.selectedDrape(); q != nil && ui.Button("Open panel") {
		v.togglePanel()
	}
	if ui.Button("Fit view") {
		if e.panel != nil {
			v.con.fitPanel()
		} else {
			v.con.view.fit()
		}
		e.redraw = true
	}
	ui.SetItemTooltip("F")
	ui.EndFlow()
}

// toolPalette is a button per tool; on a drape's panel, its tools.
func (v *viewer) toolPalette(ui *imui.Context, e *editor) {
	ui.SeparatorText("Tools")
	ui.BeginFlow()
	for _, t := range garmentTools {
		if e.panel != nil && !slices.Contains(panelTools, t.t) || e.panel == nil && t.t == toolSlit {
			continue
		}
		if ui.ToggleButton(toolLabel(t.t)+"##tool", e.tool == t.t) {
			e.setTool(t.t)
		}
		ui.SetItemTooltip(t.key)
	}
	ui.EndFlow()
}

// toolLabel is a tool's name on its button.
func toolLabel(t edTool) string { return capitalize(toolNames[t]) }

// toolSettings are the tool's settings.
func (v *viewer) toolSettings(ui *imui.Context, e *editor) {
	slider := func(id string) {
		for k := range clothingSliders {
			if clothingSliders[k].ID == id {
				v.panel.slider(ui, &clothingSliders[k], v.vals, v.baseline, 0)
			}
		}
	}
	switch e.tool {
	case toolPiece, toolEdit:
		ui.SeparatorText("Pieces")
		slider("clothing/edge")
		if e.panel != nil {
			break
		}
		ui.TextWrappedColored(ui.Style.Colors.TextDim, "New pieces are in "+e.materialName(e.mat)+" (M for the next)")
	case toolRelax:
		ui.SeparatorText("Relax brush")
		slider("clothing/brush")
		single := e.single
		if ui.Checkbox("Single triangles", &single) {
			e.toggleSingle()
		}
		ui.SetItemTooltip("T")
	case toolMaterial:
		v.materialBar(ui)
	case toolTrim:
		v.trimSettings(ui)
	case toolGather:
		v.gatherSettings(ui)
	case toolDrape:
		v.drapeSettings(ui)
	case toolDecor:
		v.decorSettings(ui)
	case toolLace:
		v.laceSettings(ui)
	case toolPaint:
		v.paintSettings(ui)
	}
}
