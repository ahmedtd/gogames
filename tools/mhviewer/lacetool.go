package main

// The lacing tool: cords and ribbons threaded through eyelets (placed
// with the decor tool). A click on an eyelet starts a lacing, and each
// click on another adds it, the span to it on top of the cloth
// (Ctrl+click: under it, unseen); a click off the eyelets, Enter or a
// right-click finishes. Off a lacing being drawn, a click on a span
// selects its lacing, and a right-click removes it. The Clothing tab sets
// the lacing's kind, colour and width, and restyles the selected one.

import (
	"fmt"
	"slices"

	"github.com/ahmedtd/gogames/lib/clothing"
	"github.com/ahmedtd/gogames/lib/imui"
)

// cloneLaces copies laces and their eyelet lists.
func cloneLaces(laces []clothing.Lacing) []clothing.Lacing {
	out := slices.Clone(laces)
	for i := range out {
		out[i].Eyelets = slices.Clone(out[i].Eyelets)
		out[i].Under = slices.Clone(out[i].Under)
	}
	return out
}

// eyeletAt finds the eyelet under uv.
func (e *editor) eyeletAt(uv [2]float64) ([2]float64, bool) {
	r, ok := e.decorAt(uv)
	if !ok {
		return [2]float64{}, false
	}
	d := e.piece(r.id).pc.Decor[r.i]
	return d.UV, d.Kind == clothing.Eyelet
}

// eyelets is the set of the pieces' eyelets.
func (e *editor) eyelets() map[[2]float64]bool {
	out := map[[2]float64]bool{}
	for _, q := range e.bodyPieces() {
		for _, d := range q.pc.Decor {
			if d.Kind == clothing.Eyelet {
				out[d.UV] = true
			}
		}
	}
	return out
}

// liveLaces is the lacings as the pattern has them: through the eyelets
// that are still there, and only those through two or more.
func (e *editor) liveLaces() []clothing.Lacing {
	have := e.eyelets()
	var out []clothing.Lacing
	for _, l := range e.laces {
		n := clothing.Lacing{Kind: l.Kind, Color: l.Color, Width: l.Width}
		var under []bool
		for i, p := range l.Eyelets {
			if !have[p] || len(n.Eyelets) > 0 && n.Eyelets[len(n.Eyelets)-1] == p {
				continue
			}
			if len(n.Eyelets) > 0 {
				under = append(under, l.Hidden(i-1))
			}
			n.Eyelets = append(n.Eyelets, p)
		}
		if len(n.Eyelets) < 2 {
			continue
		}
		if slices.Contains(under, true) {
			n.Under = under
		}
		out = append(out, n)
	}
	return out
}

// moveEyelet makes the lacings through the eyelet at from go through to.
func (e *editor) moveEyelet(from, to [2]float64) {
	for li := range e.laces {
		for i, p := range e.laces[li].Eyelets {
			if p == from {
				e.laces[li].Eyelets[i] = to
			}
		}
	}
}

// laceSpanAt finds the lacing with a span under uv.
func (e *editor) laceSpanAt(uv [2]float64) (int, bool) {
	best, bi := snapPx/e.scale, -1
	for li, l := range e.laces {
		for i := 1; i < len(l.Eyelets); i++ {
			if d := segDist2(l.Eyelets[i-1], l.Eyelets[i], uv); d <= best {
				best, bi = d, li
			}
		}
	}
	return bi, bi >= 0
}

func (e *editor) laceTool(p edPointer) {
	switch {
	case p.ok && p.leftPressed:
		if uv, ok := e.eyeletAt(p.uv); ok {
			e.laceThrough(uv, p.ctrl)
			return
		}
		if e.laceDrawing {
			e.finishLace()
			return
		}
		li, ok := e.laceSpanAt(p.uv)
		if !ok {
			li = -1
		}
		if li != e.laceSel {
			e.laceSel, e.redraw = li, true
		}
		if ok {
			e.msg = "selected " + laceName(e.laces[li])
		}
	case p.ok && p.rightPressed:
		if e.laceDrawing {
			e.finishLace()
			return
		}
		if li, ok := e.laceSpanAt(p.uv); ok {
			e.removeLace(li)
		}
	}
}

// laceThrough adds the eyelet at uv to the lacing being drawn, the span
// to it under the cloth if under is set, or starts a lacing there.
func (e *editor) laceThrough(uv [2]float64, under bool) {
	before := e.snapshot()
	if !e.laceDrawing || e.laceSel < 0 || e.laceSel >= len(e.laces) {
		l := e.lace
		l.Eyelets, l.Under = [][2]float64{uv}, nil
		e.laces = append(e.laces, l)
		e.laceSel, e.laceDrawing = len(e.laces)-1, true
		e.msg = "lacing started: click the next eyelet (Ctrl+click: under the cloth)"
	} else {
		l := &e.laces[e.laceSel]
		if l.Eyelets[len(l.Eyelets)-1] == uv {
			e.msg = "the lacing is at that eyelet already"
			return
		}
		for len(l.Under) < len(l.Eyelets)-1 {
			l.Under = append(l.Under, false)
		}
		l.Eyelets = append(l.Eyelets, uv)
		l.Under = append(l.Under, under)
		e.msg = fmt.Sprintf("lacing through %d eyelets", len(l.Eyelets))
		if under {
			e.msg += " (that span under the cloth)"
		}
	}
	e.pushUndo(before)
	e.commit()
}

// finishLace ends the lacing being drawn, dropping it if it goes through
// fewer than two eyelets.
func (e *editor) finishLace() {
	e.laceDrawing = false
	e.redraw = true
	if e.laceSel < 0 || e.laceSel >= len(e.laces) {
		e.laceSel = -1
		return
	}
	if n := len(e.laces[e.laceSel].Eyelets); n < 2 {
		e.laces = slices.Delete(e.laces, e.laceSel, e.laceSel+1)
		e.laceSel = -1
		e.msg = "lacing abandoned"
		e.commit()
		return
	}
	e.msg = "lacing finished: " + laceName(e.laces[e.laceSel])
}

// unlaceLast takes the last eyelet off the lacing being drawn.
func (e *editor) unlaceLast() {
	l := &e.laces[e.laceSel]
	before := e.snapshot()
	l.Eyelets = l.Eyelets[:len(l.Eyelets)-1]
	if len(l.Under) > max(0, len(l.Eyelets)-1) {
		l.Under = l.Under[:max(0, len(l.Eyelets)-1)]
	}
	if len(l.Eyelets) == 0 {
		e.laces = slices.Delete(e.laces, e.laceSel, e.laceSel+1)
		e.laceSel, e.laceDrawing = -1, false
	}
	e.pushUndo(before)
	e.commit()
}

// removeLace removes lacing li.
func (e *editor) removeLace(li int) {
	before := e.snapshot()
	name := laceName(e.laces[li])
	e.laces = slices.Delete(e.laces, li, li+1)
	switch {
	case e.laceSel == li:
		e.laceSel = -1
	case e.laceSel > li:
		e.laceSel--
	}
	e.pushUndo(before)
	e.commit()
	e.msg = name + " removed"
}

// selectedLace is the selected lacing's index, or -1.
func (e *editor) selectedLace() int {
	if e.laceSel >= len(e.laces) {
		e.laceSel, e.laceDrawing = -1, false
	}
	return e.laceSel
}

// setLace makes l's style (kind, colour and width) the tool's, and the
// selected lacing's. A run of edits to one lacing (a drag in the colour
// picker or on the width) is one undo step.
func (e *editor) setLace(l clothing.Lacing) {
	l.Eyelets, l.Under = nil, nil
	e.lace = l
	e.redraw = true
	e.msg = "lacing: " + laceName(l)
	li := e.selectedLace()
	if li < 0 {
		return
	}
	cur := &e.laces[li]
	if cur.Kind == l.Kind && cur.Color == l.Color && cur.Width == l.Width {
		return
	}
	if li == e.laceEdit && e.pushes == e.lacePushes {
		cur.Kind, cur.Color, cur.Width = l.Kind, l.Color, l.Width
		e.commit()
		return
	}
	before := e.snapshot()
	cur.Kind, cur.Color, cur.Width = l.Kind, l.Color, l.Width
	e.pushUndo(before)
	e.commit()
	e.laceEdit, e.lacePushes = li, e.pushes
}

// laceName names a lacing: its kind, width and colour.
func laceName(l clothing.Lacing) string {
	name := fmt.Sprintf("%s %.1f mm", capitalize(l.Kind), 1000*l.Width)
	if l.Color != clothing.DefaultLacing(l.Kind).Color {
		name += " " + imui.Hex(toSRGB(l.Color))
	}
	return name
}
