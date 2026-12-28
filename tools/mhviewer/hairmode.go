package main

// The Hair mode: a hairstyle, eyebrows and eyelashes (docs/hair.md), and
// their colour.

import (
	"fmt"
	"log"
	"strings"

	"github.com/ahmedtd/gogames/lib/figure"
	fr "github.com/ahmedtd/gogames/lib/figurerender"
	"github.com/ahmedtd/gogames/lib/imui"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// hairKinds are what the Hair mode picks, in order: a hairstyle,
// eyebrows and eyelashes.
var hairKinds = [3]string{mh.Hair, mh.Eyebrows, mh.Eyelashes}

// hairPresets are the colour swatches: their melanin.
var hairPresets = []struct {
	name     string
	eu, pheo float64
}{
	{"black", 8, 0},
	{"dark brown", 4, 0.2},
	{"brown", 2.4, 0},
	{"red", 0.05, 3.2},
	{"blonde", 0.3, 0.35},
	{"grey", 0.04, 0.01},
}

// hairState is what the Hair mode shows. The meshes are made on the
// frame's goroutine (syncHair) when the choice changes; the morpher fits
// the proxies with the body.
type hairState struct {
	// names are each kind's styles; sel the chosen one's name ("" none).
	names [3][]string
	sel   [3]string
	// eu and pheo are the colour's melanin (figure.HairColor).
	eu, pheo float64
	// highlight is the strands' highlight, on or off (to compare).
	highlight bool

	loaded map[string]*figure.Hair // by kind/name
	cur    [3]*figure.Hair
	mesh   [3]*fr.Mesh
	// grown is the Hair (Simulated) mode's style (grownhair.go).
	grown grownState
	// gen counts choices; the morpher's results carry the one they fit.
	// dirty asks syncHair to make the meshes; recolor to set their
	// materials.
	gen            int
	dirty, recolor bool
}

// newHairState lists the vendored styles; none is chosen, the colour is
// brown.
func newHairState(dataDir string) (hairState, error) {
	h := hairState{eu: 2.4, highlight: true, loaded: map[string]*figure.Hair{}}
	for i, k := range hairKinds {
		names, err := mh.Proxies(dataDir, k)
		if err != nil {
			return h, err
		}
		h.names[i] = names
	}
	return h, nil
}

// parseHair sets the choice from -hair (style,eyebrows,eyelashes, any
// empty) and -haircolor (a preset's name, or eumelanin,pheomelanin).
func (h *hairState) parseHair(styles, color string) error {
	if styles != "" {
		for i, n := range strings.Split(styles, ",") {
			if i >= len(hairKinds) {
				return fmt.Errorf("-hair %q: at most a style, eyebrows and eyelashes", styles)
			}
			if err := h.choose(i, strings.TrimSpace(n)); err != nil {
				return fmt.Errorf("-hair: %w", err)
			}
		}
	}
	if color != "" {
		for _, p := range hairPresets {
			if strings.EqualFold(p.name, color) {
				h.setColor(p.eu, p.pheo)
				return nil
			}
		}
		var eu, ph float64
		if _, err := fmt.Sscanf(color, "%g,%g", &eu, &ph); err != nil {
			return fmt.Errorf("-haircolor %q: want a preset (black, dark brown, brown, red, blonde, grey) or eumelanin,pheomelanin", color)
		}
		h.setColor(eu, ph)
	}
	return nil
}

// choose picks kind i's style by name ("" none).
func (h *hairState) choose(i int, name string) error {
	if name != "" && !containsString(h.names[i], name) {
		return fmt.Errorf("no %s %q; there are %q", hairKinds[i], name, h.names[i])
	}
	if h.sel[i] != name {
		h.sel[i], h.dirty = name, true
	}
	return nil
}

func (h *hairState) setColor(eu, pheo float64) {
	h.eu, h.pheo, h.recolor = eu, pheo, true
}

func (h *hairState) color() [3]float64 { return figure.HairColor(h.eu, h.pheo) }

// material is hair h's material in the chosen colour.
func (s *hairState) material(h *figure.Hair) fr.Material {
	mat := h.Material(s.color())
	if !s.highlight {
		mat.Spec = 0
	}
	return mat
}

func containsString(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

// syncHair makes the chosen styles' meshes and has the morpher fit them,
// after a change of choice, and sets their materials after a change of
// colour. Call it on the frame's goroutine.
func (v *viewer) syncHair() error {
	h := &v.hair
	if h.dirty && v.gpu != nil {
		h.dirty, h.recolor = false, false
		h.gen++
		var set hairSet
		set.gen = h.gen
		for i, k := range hairKinds {
			if h.mesh[i] != nil {
				v.gpu.RemoveMesh(h.mesh[i])
				h.mesh[i] = nil
			}
			h.cur[i] = nil
			if h.sel[i] == "" {
				continue
			}
			key := k + "/" + h.sel[i]
			ha := h.loaded[key]
			if ha == nil {
				var err error
				if ha, err = figure.LoadHair(v.model.DataDir, k, h.sel[i]); err != nil {
					return err
				}
				h.loaded[key] = ha
			}
			m, err := v.gpu.AddMesh(k, len(ha.Topology.Src), ha.Topology.Indices, h.material(ha))
			if err != nil {
				return err
			}
			m.Visible = false // until the morpher has fitted it
			h.cur[i], h.mesh[i] = ha, m
			set.proxies[i], set.topos[i] = ha.Proxy, ha.Topology
			if k == mh.Hair {
				set.style = ha
			}
		}
		// The simulated hair is for the old meshes.
		v.drapes.hair = nil
		if v.morph != nil {
			v.morph.setHair(set)
		}
		v.requestMorph()
	}
	if h.recolor && v.gpu != nil {
		h.recolor = false
		for i, m := range h.mesh {
			if m != nil {
				if err := v.gpu.SetMaterial(m, h.material(h.cur[i])); err != nil {
					return err
				}
			}
		}
		if err := v.recolorGrown(); err != nil {
			return err
		}
	}
	return nil
}

// uploadHair draws a morph's fitted hair, if it fitted the current
// choice.
func (v *viewer) uploadHair(r *morphResult) error {
	if r.hairGen != v.hair.gen {
		return nil
	}
	v.takeHairRig(r.hairRig)
	for i, m := range v.hair.mesh {
		if m == nil || r.hair[i] == nil || i == 0 && v.drapes.hair != nil {
			continue // a simulated style is drawn with the drapes
		}
		if err := v.gpu.UploadVertices(m, r.hair[i]); err != nil {
			return err
		}
		m.Visible = true
	}
	return nil
}

// frameHead turns the camera to the head, close.
func (v *viewer) frameHead() {
	v.cam.targetY = 0.9 * v.bodyHeight
	v.cam.dist = 1.1
}

// hairMode is the Hair mode: the style, eyebrows and eyelashes, the
// colour, the highlight, and the camera to the head.
func (v *viewer) hairMode(ui *imui.Context) {
	h := &v.hair
	labels := [3]string{"Hairstyle", "Eyebrows", "Eyelashes"}
	for i := range hairKinds {
		items := append([]string{"none"}, h.names[i]...)
		sel := 0
		for k, n := range h.names[i] {
			if n == h.sel[i] {
				sel = k + 1
			}
		}
		if ui.Combo(labels[i], &sel, items) {
			name := ""
			if sel > 0 {
				name = h.names[i][sel-1]
			}
			if err := h.choose(i, name); err != nil {
				log.Print(err)
			}
			if i == 0 && name != "" {
				v.setGrown(nil, "") // one style or the other
			}
		}
		if ha := h.cur[i]; ha != nil {
			var tags []string
			for _, t := range ha.Proxy.Tags {
				if t != "makehuman™" {
					tags = append(tags, t)
				}
			}
			info := fmt.Sprintf("%d vertices, %d faces", len(ha.Proxy.Verts), len(ha.Proxy.Faces))
			if len(tags) > 0 {
				info += "; " + strings.Join(tags, ", ")
			}
			if ha.Curly {
				info += " (curly: no highlight)"
			}
			ui.TextDisabled(info)
		}
	}
	ui.Spacing()
	ui.Text("Colour")
	ui.BeginFlow()
	for _, p := range hairPresets {
		on := p.eu == h.eu && p.pheo == h.pheo
		if ui.ColorButton(p.name+"##hair", toSRGB(figure.HairColor(p.eu, p.pheo)), on, 2*ui.FrameHeight()) {
			h.setColor(p.eu, p.pheo)
		}
		ui.SetItemTooltip(fmt.Sprintf("%s: eumelanin %g, pheomelanin %g", p.name, p.eu, p.pheo))
	}
	ui.EndFlow()
	eu, ph := h.eu, h.pheo
	format := func(x float64) string { return fmt.Sprintf("%.2f", x) }
	if ui.Slider("Eumelanin", &eu, 0, 10, imui.SliderOpts{Default: 2.4, Reset: 2.4, Format: format, Bright: true}) {
		h.setColor(eu, h.pheo)
	}
	ui.SetItemTooltip("Brown to black pigment: 8 is black, 2.4 brown, 0.3 blonde")
	if ui.Slider("Pheomelanin", &ph, 0, 4, imui.SliderOpts{Default: 0, Reset: 0, Format: format, Bright: ph != 0}) {
		h.setColor(h.eu, ph)
	}
	ui.SetItemTooltip("Red to yellow pigment: about 3 with little eumelanin is red")
	c := h.color()
	ui.TextDisabled(fmt.Sprintf("albedo %.3f %.3f %.3f (linear)", c[0], c[1], c[2]))
	ui.Spacing()
	if ui.Checkbox("Strand highlight", &h.highlight) {
		h.recolor = true
	}
	ui.SetItemTooltip("The highlight across the strands; off to compare")
	if ui.Button("Frame the head") {
		v.frameHead()
	}
	ui.SetItemTooltip("Turn the camera to the head, close")
}
