package main

// The Hair (Simulated) mode: our own hairstyles (docs/hairstyles.md),
// grown from the scalp on the morph worker with the body. A style is
// picked from data/hairstyles (or -hairstyle), and each region's length
// and colour edited, regrowing as they change; Save writes it back.
// Painting regions is to come (docs/hairstyles.md, stage 2). It replaces
// the Hair mode's MakeHuman style, which is to be removed; the eyebrows
// and eyelashes stay there.

import (
	"fmt"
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
	g.gen++
}

// editGrown wears st, an edit of the style worn.
func (v *viewer) editGrown(st *hairstyle.Style) {
	g := &v.hair.grown
	g.st, g.edited = st, true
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
	v.morph.setGrown(grownSet{st: g.st, gen: g.gen, skin: v.skin})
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

// updateGrown places the grown style's cards on the body drawn: its
// guides skinned with the bones it was skinned with.
func (v *viewer) updateGrown() error {
	g := &v.hair.grown
	if g.strands == nil {
		return nil
	}
	xf := v.shownXF
	if xf == nil {
		xf = v.drapePose()
	}
	g.strands.Move(xf)
	g.verts = g.strands.Place(g.verts)
	for i, m := range g.meshes {
		if err := v.gpu.UploadVertices(m, g.strands.Topology(i).Pack(g.verts, v.ground)); err != nil {
			return err
		}
		m.Visible = true
	}
	return nil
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

// grownMode is the Hair (Simulated) mode: the style, its regions' length
// and colour, the highlight, and the camera to the head.
func (v *viewer) grownMode(ui *imui.Context) {
	h := &v.hair
	g := &h.grown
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
	}
	if ui.Combo("Style", &sel, items) {
		if sel == 0 {
			v.setGrown(nil, "")
		} else if err := v.loadGrown(items[sel]); err != nil {
			g.err = err
		}
	}
	ui.SetItemTooltip("A hairstyle of ours, in data/hairstyles: grown from the scalp with the body")
	if g.err != nil {
		ui.TextWrappedColored(ui.Style.Colors.TextDim, "error: "+g.err.Error())
	}
	if g.st == nil {
		ui.TextWrappedColored(ui.Style.Colors.TextDim, "Our own hair, grown from painted regions of the scalp (docs/hairstyles.md). The Hair mode keeps the eyebrows and eyelashes.")
		return
	}
	if s := g.strands; s != nil {
		n := 0
		for _, grp := range s.G.Groups {
			n += len(grp.Src)
		}
		ui.TextDisabled(fmt.Sprintf("%d guides, %d card vertices", len(s.G.Guides), n))
	}
	if g.path != "" {
		ui.BeginFlow()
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
		ui.EndFlow()
	}
	format := func(x float64) string { return fmt.Sprintf("%.2f", x) }
	for ri, r := range g.st.Regions {
		ui.SeparatorText(fmt.Sprintf("%s (%d strokes)", r.Name, len(r.Strokes)))
		edit := func(f func(r *hairstyle.Region)) {
			st := *g.st
			st.Regions = slices.Clone(st.Regions)
			f(&st.Regions[ri])
			v.editGrown(&st)
		}
		cm := 100 * r.Length
		if ui.Slider(fmt.Sprintf("Length##%d", ri), &cm, 100*hairstyle.MinLength, 100*hairstyle.MaxLength, imui.SliderOpts{
			Default: 100 * r.Length, Format: func(x float64) string { return fmt.Sprintf("%.0f cm", x) }, Bright: true,
		}) {
			edit(func(r *hairstyle.Region) { r.Length = cm / 100 })
		}
		ui.SetItemTooltip("The strands' length")
		ui.BeginFlow()
		for _, p := range hairPresets {
			on := p.eu == r.Melanin[0] && p.pheo == r.Melanin[1]
			if ui.ColorButton(fmt.Sprintf("%s##grown%d", p.name, ri), toSRGB(figure.HairColor(p.eu, p.pheo)), on, 2*ui.FrameHeight()) {
				edit(func(r *hairstyle.Region) { r.Melanin = [2]float64{p.eu, p.pheo} })
			}
			ui.SetItemTooltip(fmt.Sprintf("%s: eumelanin %g, pheomelanin %g", p.name, p.eu, p.pheo))
		}
		ui.EndFlow()
		eu, ph := r.Melanin[0], r.Melanin[1]
		if ui.Slider(fmt.Sprintf("Eumelanin##grown%d", ri), &eu, 0, 10, imui.SliderOpts{Default: 2.4, Reset: 2.4, Format: format, Bright: true}) {
			edit(func(r *hairstyle.Region) { r.Melanin[0] = eu })
		}
		ui.SetItemTooltip("Brown to black pigment: 8 is black, 2.4 brown, 0.3 blonde")
		if ui.Slider(fmt.Sprintf("Pheomelanin##grown%d", ri), &ph, 0, 4, imui.SliderOpts{Default: 0, Reset: 0, Format: format, Bright: ph != 0}) {
			edit(func(r *hairstyle.Region) { r.Melanin[1] = ph })
		}
		ui.SetItemTooltip("Red to yellow pigment: about 3 with little eumelanin is red")
	}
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
