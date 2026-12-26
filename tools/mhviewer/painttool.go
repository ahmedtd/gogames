package main

// The editor's paint tool: freehand body paint strokes, drawn on the UV
// map or on the body, in a colour, gloss and opacity from small palettes.
// The viewer lays them over the skin (paint.go).

import (
	"fmt"
	fr "github.com/ahmedtd/gogames/lib/figurerender"
	"slices"

	"github.com/ahmedtd/gogames/lib/clothing"
	"github.com/ahmedtd/gogames/lib/imui"
)

// toSRGB and toLinear convert colours for the UI, which works in sRGB.
func toSRGB(c [3]float64) [3]float64 {
	return [3]float64{fr.LinearToSRGB(c[0]), fr.LinearToSRGB(c[1]), fr.LinearToSRGB(c[2])}
}

func toLinear(c [3]float64) [3]float64 {
	return [3]float64{fr.SRGBToLinear(c[0]), fr.SRGBToLinear(c[1]), fr.SRGBToLinear(c[2])}
}

// Paint palettes. Colours are linear RGB.
var (
	paintColors = []struct {
		name string
		c    [3]float64
	}{
		{"red", [3]float64{0.55, 0.02, 0.03}},
		{"black", [3]float64{0.015, 0.015, 0.018}},
		{"white", [3]float64{0.8, 0.8, 0.78}},
		{"gold", [3]float64{0.7, 0.45, 0.1}},
		{"blue", [3]float64{0.02, 0.1, 0.5}},
		{"green", [3]float64{0.04, 0.3, 0.07}},
		{"purple", [3]float64{0.22, 0.04, 0.38}},
	}
	paintGlosses = []struct {
		name string
		g    float64
	}{{"satin", 0.4}, {"gloss", 0.9}, {"matte", 0}}
	paintOpacities = []float64{1, 0.6, 0.3}
)

const (
	// paintSpacing is the distance between a stroke's points, as a
	// fraction of its radius.
	paintSpacing = 0.3
	// paintJump is how far, in UV, the pointer may move between two
	// points of one stroke; a longer move (across a seam, painting on
	// the body) starts another.
	paintJump = 0.05
)

// paintColor is the current paint colour, linear RGB.
func (e *editor) paintColor() [3]float64 {
	if e.paintCustom != nil {
		return *e.paintCustom
	}
	return paintColors[e.paintCol].c
}

// setPaintColor picks palette colour i.
func (e *editor) setPaintColor(i int) {
	e.paintCol, e.paintCustom = i, nil
	e.msg = "paint " + e.paintLabel()
	e.redraw = true
}

// setCustomPaint paints in c, linear RGB.
func (e *editor) setCustomPaint(c [3]float64) {
	e.paintCustom = &c
	e.msg = "paint " + e.paintLabel()
	e.redraw = true
}

// paintStroke is a stroke in the current colour, gloss and opacity.
func (e *editor) newStroke(at [2]float64) clothing.PaintStroke {
	c := e.paintColor()
	return clothing.PaintStroke{
		Color:  [4]float64{c[0], c[1], c[2], paintOpacities[e.paintOpac]},
		Gloss:  paintGlosses[e.paintGloss].g,
		Radius: e.brush,
		Points: [][2]float64{at},
	}
}

// paintTool: a drag paints a stroke; a right-click removes the stroke
// under the pointer. In mirror mode a mirrored stroke follows.
func (e *editor) paintTool(p edPointer) {
	switch {
	case p.ok && p.leftPressed && e.painting == nil:
		e.dragFrom = e.snapshot()
		e.painting = []int{-1, -1}
		e.extendPaint(p.uv)
	case e.painting != nil && p.ok && p.left:
		e.extendPaint(p.uv)
	case e.painting != nil && !p.left:
		e.painting = nil
		e.pushUndo(e.dragFrom)
		e.dragFrom = nil
		e.paintCommit()
	case p.ok && p.rightPressed:
		before := e.snapshot()
		n := e.unpaint(p.uv)
		if e.mirror {
			if q, ok := e.surf.MirrorUV(p.uv); ok {
				n += e.unpaint(q)
			}
		}
		if n == 0 {
			e.msg = "no paint there"
			return
		}
		e.pushUndo(before)
		e.paintCommit()
		e.msg = fmt.Sprintf("%d strokes removed", n)
	}
}

// extendPaint takes the stroke being painted, and its mirror image, to
// uv.
func (e *editor) extendPaint(uv [2]float64) {
	e.extendStroke(0, uv)
	if e.mirror {
		if q, ok := e.surf.MirrorUV(uv); ok {
			e.extendStroke(1, q)
		}
	}
}

// extendStroke adds uv to stroke painting[k], or starts one there.
func (e *editor) extendStroke(k int, uv [2]float64) {
	si := e.painting[k]
	if si >= 0 {
		s := &e.paint[si]
		last := s.Points[len(s.Points)-1]
		d := dist2(last, uv)
		if d < paintSpacing*s.Radius {
			return
		}
		if d <= paintJump {
			s.Points = append(s.Points, uv)
			e.paintGen++
			e.redraw = true
			return
		}
	}
	e.paint = append(e.paint, e.newStroke(uv))
	e.painting[k] = len(e.paint) - 1
	e.paintGen++
	e.redraw = true
}

// unpaint removes the last-painted stroke that covers uv, and reports
// how many it removed.
func (e *editor) unpaint(uv [2]float64) int {
	for si := len(e.paint) - 1; si >= 0; si-- {
		s := e.paint[si]
		for i := range s.Points {
			if segDist2(s.Points[i], s.Points[min(i+1, len(s.Points)-1)], uv) <= s.Radius {
				e.paint = slices.Delete(e.paint, si, si+1)
				return 1
			}
		}
	}
	return 0
}

// paintCommit ends a paint edit: the paint changed, not the geometry.
func (e *editor) paintCommit() {
	e.modified, e.redraw = true, true
	e.paintGen++
}

func (e *editor) cyclePaintColor() {
	e.setPaintColor((e.paintCol + 1) % len(paintColors))
}

func (e *editor) cyclePaintGloss() {
	e.paintGloss = (e.paintGloss + 1) % len(paintGlosses)
	e.msg = "paint " + e.paintLabel()
	e.redraw = true
}

func (e *editor) cyclePaintOpacity() {
	e.paintOpac = (e.paintOpac + 1) % len(paintOpacities)
	e.msg = "paint " + e.paintLabel()
	e.redraw = true
}

// paintLabel names the current paint.
func (e *editor) paintLabel() string {
	name := paintColors[e.paintCol].name
	if e.paintCustom != nil {
		name = imui.Hex(toSRGB(*e.paintCustom))
	}
	return fmt.Sprintf("%s, %s, %.0f%% opaque", name, paintGlosses[e.paintGloss].name, 100*paintOpacities[e.paintOpac])
}

// clonePaint copies strokes and their points.
func clonePaint(ps []clothing.PaintStroke) []clothing.PaintStroke {
	out := slices.Clone(ps)
	for i := range out {
		out[i].Points = slices.Clone(out[i].Points)
	}
	return out
}
