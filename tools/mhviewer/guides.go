package main

// Guides in the editor (G): planes placed against the body, held to its
// bones, whose cut through the skin is drawn on the UV map to draw pieces
// against. A click on the skin (in the UV view, or on the body with Shift)
// places one across the nearest bone; a drag on a guide's line moves it
// along its normal to the point under the pointer; the arrow keys and
// Page Up/Down move and tilt the selected guides. Two selected guides make
// a band: a piece between them on each island they cross. Guides are
// saved with the garment, which conform ignores.

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/ahmedtd/gogames/lib/clothing"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

const (
	guideStep = 0.005             // the arrow keys move a guide this far, meters
	guideTilt = 5 * math.Pi / 180 // and tilt it this much
	bandTol   = 2e-5              // UV tolerance for thinning a band's outline
)

// guideBody is what guides are cut against: the body's bones and the
// edited surface's vertices, in the rest pose of the current body shape.
type guideBody struct {
	bones *clothing.Bones
	verts []vec3.T
}

// setGuideBody gives the editor the body to cut guides against.
func (e *editor) setGuideBody(b *clothing.Bones, verts []vec3.T) {
	e.gbody = &guideBody{b, verts}
	e.guidesChanged()
}

// guidesChanged marks the cuts stale.
func (e *editor) guidesChanged() {
	e.gcurves = nil
	e.guideGen++
	e.redraw = true
}

// curves returns each guide's cut, made when stale.
func (e *editor) curves() [][]clothing.GuideCurve {
	if e.gcurves != nil || e.gbody == nil || len(e.gbody.verts) != len(e.surf.Rest) {
		return e.gcurves
	}
	e.gcurves = make([][]clothing.GuideCurve, len(e.guides))
	for i, g := range e.guides {
		if c, n, ok := g.Plane(e.gbody.bones); ok {
			e.gcurves[i] = e.surf.CutPlane(e.gbody.verts, c, n)
		}
	}
	return e.gcurves
}

// restPoint is the body point drawn at uv, in the rest pose.
func (e *editor) restPoint(uv [2]float64) (vec3.T, bool) {
	if e.gbody == nil || len(e.gbody.verts) != len(e.surf.Rest) {
		return vec3.T{}, false
	}
	tri, bary, ok := e.surf.Locate(uv)
	if !ok {
		return vec3.T{}, false
	}
	return e.surf.PointAt(e.gbody.verts, tri, bary), true
}

// guideAt is the guide whose line passes within r of uv.
func (e *editor) guideAt(uv [2]float64, r float64) (int, bool) {
	best, bd := -1, r
	for gi, cs := range e.curves() {
		for _, cv := range cs {
			n := len(cv.UV)
			segs := n - 1
			if cv.Closed {
				segs = n
			}
			for i := range segs {
				if d := segDist2(cv.UV[i], cv.UV[(i+1)%n], uv); d <= bd {
					best, bd = gi, d
				}
			}
		}
	}
	return best, best >= 0
}

// guideTool: a click on the skin places a guide, a click on a guide's line
// selects it (Ctrl adds it to the selection) and a drag moves it, and a
// right-click removes one.
func (e *editor) guideTool(p edPointer) {
	r := snapPx / e.scale
	switch {
	case p.ok && p.leftPressed:
		if gi, ok := e.guideAt(p.uv, r); ok {
			e.selectGuide(gi, p.ctrl)
			e.gdrag, e.gdragFrom, e.dragFrom = gi, e.guides[gi], e.snapshot()
			e.gdragMirror = -1
			if e.mirror {
				e.gdragMirror = e.mirrorGuide(e.guides[gi], gi)
			}
			return
		}
		if !p.ctrl {
			e.placeGuide(p.uv)
		}
	case e.gdrag >= 0 && p.left && p.ok:
		q, ok := e.restPoint(p.uv)
		if !ok {
			return
		}
		g0 := e.gdragFrom
		c, n, ok := g0.Plane(e.gbody.bones)
		if !ok {
			return
		}
		c = vec3.AddVV(c, vec3.MulVS(n, vec3.IProd(vec3.SubVV(q, c), n)))
		e.setGuide(e.gdrag, g0.Moved(e.gbody.bones, c, n), e.gdragMirror)
	case e.gdrag >= 0 && !p.left:
		gi := e.gdrag
		e.gdrag = -1
		if e.guides[gi] != e.gdragFrom {
			e.pushUndo(e.dragFrom)
			e.modified = true
			e.msg = "guide moved: " + e.guideInfo(gi)
		}
		e.dragFrom = nil
	case p.ok && p.rightPressed:
		if gi, ok := e.guideAt(p.uv, r); ok {
			e.deleteGuides([]int{gi})
		}
	}
}

// selectGuide selects guide gi; with add, it joins the selection (which
// holds at most two, for a band) or leaves it.
func (e *editor) selectGuide(gi int, add bool) {
	switch {
	case !add:
		e.gsel = []int{gi}
	case slices.Contains(e.gsel, gi):
		e.gsel = slices.DeleteFunc(e.gsel, func(i int) bool { return i == gi })
	default:
		e.gsel = append(e.gsel, gi)
		if len(e.gsel) > 2 {
			e.gsel = e.gsel[len(e.gsel)-2:]
		}
	}
	e.guideGen++
	e.redraw = true
	if len(e.gsel) == 1 {
		e.msg = "guide: " + e.guideInfo(e.gsel[0])
	}
}

// placeGuide puts a guide through the body point at uv, across the
// nearest bone, and its mirror image in mirror mode.
func (e *editor) placeGuide(uv [2]float64) {
	q, ok := e.restPoint(uv)
	if !ok {
		if e.gbody == nil {
			e.msg = "guides wait for the body to load"
		} else {
			e.msg = "click on the skin to place a guide"
		}
		return
	}
	g, ok := e.gbody.bones.Across(q)
	if !ok {
		e.msg = "no bone near"
		return
	}
	before := e.snapshot()
	e.guides = append(e.guides, g)
	gi := len(e.guides) - 1
	if e.mirror {
		if m, ok := g.Mirrored(e.gbody.bones); ok && !samePlane(e.gbody.bones, m, g) {
			e.guides = append(e.guides, m)
		}
	}
	e.gsel = []int{gi}
	e.guidesChanged()
	e.pushUndo(before)
	e.modified = true
	e.msg = "guide placed: " + e.guideInfo(gi)
}

// samePlane reports whether two guides are the same plane.
func samePlane(b *clothing.Bones, g, h clothing.Guide) bool {
	c0, n0, ok0 := g.Plane(b)
	c1, n1, ok1 := h.Plane(b)
	return ok0 && ok1 && math.Abs(vec3.IProd(vec3.SubVV(c1, c0), n0)) < 1e-6 && vec3.IProd(n0, n1) > 1-1e-9
}

// mirrorGuide is the guide other than gi that is g's mirror image, or -1.
func (e *editor) mirrorGuide(g clothing.Guide, gi int) int {
	return mirrorIn(e.gbody.bones, e.guides, g, gi)
}

// mirrorIn is the guide in guides, other than gi, that is g's mirror
// image, or -1.
func mirrorIn(b *clothing.Bones, guides []clothing.Guide, g clothing.Guide, gi int) int {
	m, ok := g.Mirrored(b)
	if !ok {
		return -1
	}
	for i, h := range guides {
		if i != gi && samePlane(b, m, h) {
			return i
		}
	}
	return -1
}

// setGuide sets guide gi to g, and guide mi (if not -1) to its mirror
// image, which keeps its own lock group.
func (e *editor) setGuide(gi int, g clothing.Guide, mi int) {
	e.guides[gi] = g
	if mi >= 0 {
		if m, ok := g.Mirrored(e.gbody.bones); ok {
			m.Parallel = e.guides[mi].Parallel
			e.guides[mi] = m
		}
	}
	e.guidesChanged()
}

// guideInfo describes guide gi: its bone and the length of its cut.
func (e *editor) guideInfo(gi int) string {
	g := e.guides[gi]
	cs := e.curves()
	if gi >= len(cs) || len(cs[gi]) == 0 {
		return fmt.Sprintf("on %s, not cutting the skin", g.Bone)
	}
	l := 0.0
	for _, cv := range cs[gi] {
		l += cv.Length
	}
	info := fmt.Sprintf("on %s, %.1f cm round, in %d lines on the map", g.Bone, l*100, len(cs[gi]))
	if mates := e.lockMates(gi); len(mates) > 0 {
		var names []string
		for _, j := range mates {
			names = append(names, fmt.Sprint(j+1))
		}
		info += ", parallel to " + strings.Join(names, ", ")
	}
	return info
}

// lockMates are the other guides locked parallel to guide gi.
func (e *editor) lockMates(gi int) []int {
	var out []int
	if grp := e.guides[gi].Parallel; grp != 0 {
		for j, h := range e.guides {
			if j != gi && h.Parallel == grp {
				out = append(out, j)
			}
		}
	}
	return out
}

// moveGuides moves the selected guides d meters along their normals.
func (e *editor) moveGuides(d float64) {
	e.editGuides(func(c, n vec3.T) (vec3.T, vec3.T) { return vec3.AddVV(c, vec3.MulVS(n, d)), n })
}

// tiltGuides turns the selected guides by angle a about axis (world
// coordinates) through their centres.
func (e *editor) tiltGuides(axis vec3.T, a float64) {
	r := mh.AxisAngle(axis, a)
	e.editGuides(func(c, n vec3.T) (vec3.T, vec3.T) { return c, mat33.MulMV(r, n) })
}

// editGuides changes the selected guides' planes, each from where it
// was, then brings their lock groups and (in mirror mode) mirror images
// into step: one undo step.
func (e *editor) editGuides(f func(c, n vec3.T) (vec3.T, vec3.T)) {
	if len(e.gsel) == 0 || e.gbody == nil {
		e.msg = "select a guide: click its line"
		return
	}
	before := e.snapshot()
	b := e.gbody.bones
	old := slices.Clone(e.guides)
	for _, gi := range e.gsel {
		c, n, ok := old[gi].Plane(b)
		if !ok {
			continue
		}
		c, n = f(c, n)
		e.guides[gi] = old[gi].Moved(b, c, n)
	}
	e.syncGuides(old, e.gsel)
	e.pushUndo(before)
	e.modified = true
	e.msg = "guide: " + e.guideInfo(e.gsel[0])
}

// syncGuides follows a change to the guides in changed (from old): the
// guides locked to each take its normal, keeping their centres, and in
// mirror mode the mirror image (as it was in old) of every guide that
// changed follows it.
func (e *editor) syncGuides(old []clothing.Guide, changed []int) {
	b := e.gbody.bones
	done := map[int]bool{}
	for _, gi := range changed {
		done[gi] = true
	}
	for _, gi := range changed {
		_, n, ok := e.guides[gi].Plane(b)
		if !ok {
			continue
		}
		for _, j := range e.lockMates(gi) {
			if c, _, ok := e.guides[j].Plane(b); ok && !done[j] {
				e.guides[j] = e.guides[j].Moved(b, c, n)
				done[j] = true
			}
		}
	}
	if e.mirror {
		var moved []int
		for j := range done {
			moved = append(moved, j)
		}
		slices.Sort(moved)
		for _, j := range moved {
			if mi := mirrorIn(b, old, old[j], j); mi >= 0 && !done[mi] {
				if m, ok := e.guides[j].Mirrored(b); ok {
					m.Parallel = e.guides[mi].Parallel
					e.guides[mi] = m
				}
			}
		}
	}
	e.guidesChanged()
}

// toggleParallel locks the selected guides parallel: the others turn to
// the first's normal, each about its centre. If they are locked together
// already, or one locked guide is selected, it unlocks them instead. In
// mirror mode the mirror images are locked (or unlocked) likewise.
func (e *editor) toggleParallel() {
	if len(e.gsel) == 0 || e.gbody == nil {
		e.msg = "select two guides to make them parallel: click one, Ctrl+click the other"
		return
	}
	b := e.gbody.bones
	before := e.snapshot()
	old := slices.Clone(e.guides)
	first := e.guides[e.gsel[0]].Parallel
	together := first != 0
	for _, gi := range e.gsel {
		together = together && e.guides[gi].Parallel == first
	}
	mirrors := func() []int {
		var out []int
		if !e.mirror {
			return nil
		}
		for _, gi := range e.gsel {
			if mi := mirrorIn(b, old, old[gi], gi); mi >= 0 && !slices.Contains(e.gsel, mi) && !slices.Contains(out, mi) {
				out = append(out, mi)
			}
		}
		return out
	}()
	switch {
	case together || len(e.gsel) == 1 && first != 0:
		for _, gi := range append(slices.Clone(e.gsel), mirrors...) {
			e.guides[gi].Parallel = 0
		}
		e.msg = "guides unlocked"
	case len(e.gsel) == 1:
		e.msg = "select two guides to make them parallel: click one, Ctrl+click the other"
		return
	default:
		next := 1
		for _, g := range e.guides {
			next = max(next, g.Parallel+1)
		}
		grp := first
		if grp == 0 {
			grp, next = next, next+1
		}
		_, n, ok := e.guides[e.gsel[0]].Plane(b)
		if !ok {
			return
		}
		for _, gi := range e.gsel {
			if c, _, ok := e.guides[gi].Plane(b); ok {
				e.guides[gi] = e.guides[gi].Moved(b, c, n)
			}
			e.guides[gi].Parallel = grp
		}
		// The rest of the first's group, and the mirror images.
		e.syncGuides(old, e.gsel)
		if len(mirrors) > 1 {
			for _, mi := range mirrors {
				e.guides[mi].Parallel = next
			}
		}
		var names []string
		for _, gi := range e.gsel {
			names = append(names, fmt.Sprint(gi+1))
		}
		e.msg = "guides " + strings.Join(names, ", ") + " locked parallel"
	}
	e.guidesChanged()
	e.pushUndo(before)
	e.modified = true
}

// deleteGuides removes guides.
func (e *editor) deleteGuides(gis []int) {
	if len(gis) == 0 {
		e.msg = "select a guide: click its line"
		return
	}
	before := e.snapshot()
	var keep []clothing.Guide
	for i, g := range e.guides {
		if !slices.Contains(gis, i) {
			keep = append(keep, g)
		}
	}
	e.guides, e.gsel = keep, nil
	e.guidesChanged()
	e.pushUndo(before)
	e.modified = true
	e.msg = fmt.Sprintf("%d guides removed", len(gis))
}

// --- Bands ---

// bandFromGuides makes a piece between the two selected guides on each
// island that both cross from border to border.
func (e *editor) bandFromGuides() {
	if len(e.gsel) != 2 {
		e.msg = "select two guides for a band: click one, Ctrl+click the other"
		return
	}
	cs := e.curves()
	a, b := cs[e.gsel[0]], cs[e.gsel[1]]
	byIsland := func(cvs []clothing.GuideCurve) map[int32][]clothing.GuideCurve {
		m := map[int32][]clothing.GuideCurve{}
		for _, cv := range cvs {
			isl := e.surf.Island[e.surf.TriUVs[cv.Pts[0].Tri][0]]
			m[isl] = append(m[isl], cv)
		}
		return m
	}
	ia, ib := byIsland(a), byIsland(b)
	loops := e.borderLoops()
	before := e.snapshot()
	var made, skipped []string
	islands := make([]int32, 0, len(ia))
	for isl := range ia {
		islands = append(islands, isl)
	}
	slices.Sort(islands)
	for _, isl := range islands {
		ca, cb := ia[isl], ib[isl]
		if len(cb) == 0 {
			continue
		}
		poly, err := bandPolygon(e.surf, loops, ca, cb)
		if err != nil {
			skipped = append(skipped, fmt.Sprintf("island %d: %v", isl, err))
			continue
		}
		o := clothing.Outline{Poly: poly, Stitched: make([]bool, len(poly)), Bare: make([]bool, len(poly)), Edge: e.edge}
		if err := o.Check(); err != nil {
			skipped = append(skipped, fmt.Sprintf("island %d: %v", isl, err))
			continue
		}
		p, err := e.newPiece(o)
		if err != nil {
			skipped = append(skipped, fmt.Sprintf("island %d: %v", isl, err))
			continue
		}
		made = append(made, fmt.Sprint(p.id))
	}
	if len(made) == 0 {
		e.restore(before)
		e.msg = "no band: the guides share no island they both cross"
		if len(skipped) > 0 {
			e.msg = "no band: " + strings.Join(skipped, "; ")
		}
		return
	}
	e.pushUndo(before)
	e.commit()
	e.msg = fmt.Sprintf("band: pieces %s", strings.Join(made, ", "))
	if len(skipped) > 0 {
		e.msg += "; skipped " + strings.Join(skipped, "; ")
	}
}

// borderLoop is one closed island border, as UV indices in order.
type borderLoop []int32

// borderLoops are the surface's island borders: each border UV vertex's
// loop and place in it.
type borderLoops struct {
	loops []borderLoop
	at    map[int32][2]int // UV index -> loop, index
}

// borderLoops returns the island border loops, made when first needed.
func (e *editor) borderLoops() *borderLoops {
	if e.loops != nil {
		return e.loops
	}
	s := e.surf
	uses := map[[2]int32]int{}
	for _, t := range s.TriUVs {
		for k := range 3 {
			uses[[2]int32{min(t[k], t[(k+1)%3]), max(t[k], t[(k+1)%3])}]++
		}
	}
	next := map[int32]int32{}
	for _, t := range s.TriUVs {
		for k := range 3 {
			a, b := t[k], t[(k+1)%3]
			if uses[[2]int32{min(a, b), max(a, b)}] == 1 {
				next[a] = b
			}
		}
	}
	bl := &borderLoops{at: map[int32][2]int{}}
	starts := make([]int32, 0, len(next))
	for a := range next {
		starts = append(starts, a)
	}
	slices.Sort(starts)
	for _, a := range starts {
		if _, done := bl.at[a]; done {
			continue
		}
		var l borderLoop
		for v := a; ; {
			if _, done := bl.at[v]; done {
				break
			}
			bl.at[v] = [2]int{len(bl.loops), len(l)}
			l = append(l, v)
			w, ok := next[v]
			if !ok {
				break
			}
			v = w
		}
		bl.loops = append(bl.loops, l)
	}
	e.loops = bl
	return bl
}

// loopPos places a curve end, on border edge key, along its loop: the
// loop, and the index of the edge's first vertex plus how far along it.
func (bl *borderLoops) pos(s *clothing.Surface, key [2]int32, uv [2]float64) (int, float64, bool) {
	a, b := key[0], key[1]
	la, oka := bl.at[a]
	lb, okb := bl.at[b]
	if !oka || !okb || la[0] != lb[0] {
		return 0, 0, false
	}
	n := len(bl.loops[la[0]])
	if (la[1]+1)%n != lb[1] {
		a, b, la = b, a, lb
		if (la[1]+1)%n != bl.at[b][1] {
			return 0, 0, false
		}
	}
	ab := dist2(s.UVs[a], s.UVs[b])
	f := 0.0
	if ab > 0 {
		f = min(dist2(s.UVs[a], uv)/ab, 1)
	}
	return la[0], float64(la[1]) + f, true
}

// walk lists the border UV points from loop position p to q, forward.
func (bl *borderLoops) walk(s *clothing.Surface, loop int, p, q float64) [][2]float64 {
	l := bl.loops[loop]
	n := len(l)
	var out [][2]float64
	i := int(math.Floor(p)) + 1
	end := int(math.Floor(q))
	if q < p {
		end += n
	}
	for ; i <= end; i++ {
		out = append(out, s.UVs[l[i%n]])
	}
	return out
}

// bandPolygon is the polygon on one island between a guide's curve ca and
// another's cb, each running from border to border: the curves, joined
// along the island's border.
func bandPolygon(s *clothing.Surface, bl *borderLoops, ca, cb []clothing.GuideCurve) ([][2]float64, error) {
	if len(ca) != 1 || len(cb) != 1 {
		return nil, errors.New("a guide crosses the island more than once")
	}
	a, b := ca[0], cb[0]
	if a.Closed || b.Closed {
		return nil, errors.New("a guide goes all round the island: a band there needs a seam")
	}
	type end struct {
		curve, k int // 0 for a, 1 for b; which end
		pos      float64
	}
	var ends []end
	loop := -1
	for ci, cv := range []clothing.GuideCurve{a, b} {
		for k := range 2 {
			uv := cv.UV[0]
			if k == 1 {
				uv = cv.UV[len(cv.UV)-1]
			}
			l, p, ok := bl.pos(s, cv.Ends[k], uv)
			if !ok || loop >= 0 && l != loop {
				return nil, errors.New("the guides end on different borders of the island")
			}
			loop = l
			ends = append(ends, end{ci, k, p})
		}
	}
	n := float64(len(bl.loops[loop]))
	fwd := func(from, to float64) float64 { return math.Mod(to-from+n, n) }
	pts := func(cv clothing.GuideCurve, reverse bool) [][2]float64 {
		p := thin(cv.UV, bandTol)
		if reverse {
			p = slices.Clone(p)
			slices.Reverse(p)
		}
		return p
	}
	// Run a from its end s to its end t, then on along the border: the
	// next ends must be b's two, then a's s.
	for s0 := range 2 {
		as, at := ends[s0], ends[1-s0]
		rest := []end{ends[2], ends[3]}
		slices.SortFunc(rest, func(x, y end) int {
			return int(math.Copysign(1, fwd(at.pos, x.pos)-fwd(at.pos, y.pos)))
		})
		bx, by := rest[0], rest[1]
		if fwd(at.pos, by.pos) > fwd(at.pos, as.pos) {
			continue // a's start comes before b's far end: wrong way
		}
		var poly [][2]float64
		poly = append(poly, pts(a, as.k == 1)...)
		poly = append(poly, bl.walk(s, loop, at.pos, bx.pos)...)
		poly = append(poly, pts(b, bx.k == 1)...)
		poly = append(poly, bl.walk(s, loop, by.pos, as.pos)...)
		return dedupe(poly), nil
	}
	return nil, errors.New("the guides cross on the island")
}

// dedupe drops repeated consecutive points, the last against the first
// too.
func dedupe(p [][2]float64) [][2]float64 {
	var out [][2]float64
	for _, q := range p {
		if len(out) == 0 || dist2(out[len(out)-1], q) > 1e-9 {
			out = append(out, q)
		}
	}
	for len(out) > 1 && dist2(out[0], out[len(out)-1]) <= 1e-9 {
		out = out[:len(out)-1]
	}
	return out
}

// thin drops points of a polyline that lie within tol of the line through
// their neighbours that stay (Douglas–Peucker), keeping both ends.
func thin(p [][2]float64, tol float64) [][2]float64 {
	if len(p) < 3 {
		return p
	}
	keep := make([]bool, len(p))
	keep[0], keep[len(p)-1] = true, true
	var rec func(i, j int)
	rec = func(i, j int) {
		best, bd := -1, tol
		for k := i + 1; k < j; k++ {
			if d := segDist2(p[i], p[j], p[k]); d > bd {
				best, bd = k, d
			}
		}
		if best >= 0 {
			keep[best] = true
			rec(i, best)
			rec(best, j)
		}
	}
	rec(0, len(p)-1)
	var out [][2]float64
	for i, q := range p {
		if keep[i] {
			out = append(out, q)
		}
	}
	return out
}
