package main

// The material tool: materials are chosen per region, an area a piece's
// outline and interior lines enclose (clothing.Piece.Regions). A click on
// a region, or on the outline or line around it, selects it; the
// material buttons on the panel's Clothing tab (or M) then set its
// material. To give part of a piece another material, draw a line across
// it first (Ctrl+click in the edit tool).

import (
	"fmt"
	"math"
	"slices"

	"github.com/ahmedtd/gogames/lib/clothing"
)

// regionRef is a selected region: a piece, and a point inside the region,
// which finds it again after the piece is meshed again.
type regionRef struct {
	id int
	at [2]float64
}

// regionAt returns the region at uv: the one containing it, or else the
// nearest within the snapping radius (a click on an outline or a line
// selects the region beside it). ok is false if there is none.
func (e *editor) regionAt(uv [2]float64) (regionRef, bool) {
	for _, p := range e.pieces {
		if triAt(p.pc, uv) >= 0 {
			return regionRef{p.id, uv}, true
		}
	}
	best, bd := regionRef{}, snapPx/e.scale
	found := false
	for _, p := range e.pieces {
		pc := p.pc
		for ti, t := range pc.Tris {
			a, b, c := pc.UV[t[0]], pc.UV[t[1]], pc.UV[t[2]]
			d := math.Min(segDist2(a, b, uv), math.Min(segDist2(b, c, uv), segDist2(c, a, uv)))
			if d < bd {
				best, bd, found = regionRef{p.id, triCentroid(pc, ti)}, d, true
			}
		}
	}
	return best, found
}

// regionTris resolves r: its piece and the region's triangles, or nil if
// the piece or the region is gone.
func (e *editor) regionTris(r regionRef) (*edPiece, []int) {
	p := e.piece(r.id)
	if p == nil {
		return nil, nil
	}
	ti := triAt(p.pc, r.at)
	if ti < 0 {
		return nil, nil
	}
	region, _ := p.pc.Regions()
	var tris []int
	for i, g := range region {
		if g == region[ti] {
			tris = append(tris, i)
		}
	}
	return p, tris
}

// selectedRegion is the selected region's piece and triangles, or nil;
// it drops a selection that no longer resolves.
func (e *editor) selectedRegion() (*edPiece, []int) {
	if e.region == nil {
		return nil, nil
	}
	p, tris := e.regionTris(*e.region)
	if p == nil {
		e.region = nil
	}
	return p, tris
}

// regionMaterial is the selected region's material, or -1.
func (e *editor) regionMaterial() int {
	p, tris := e.selectedRegion()
	if p == nil {
		return -1
	}
	return int(p.pc.TriMat[tris[0]])
}

// materialTool: a click selects the region under the pointer, or
// deselects off the pieces.
func (e *editor) materialTool(p edPointer) {
	if !p.ok || !(p.leftPressed || p.rightPressed) {
		return
	}
	e.redraw = true
	r, ok := e.regionAt(p.uv)
	if !ok || p.rightPressed {
		e.region = nil
		return
	}
	e.region = &r
	q, tris := e.regionTris(r)
	if q == nil {
		e.region = nil
		return
	}
	e.mat = q.pc.TriMat[tris[0]]
	e.msg = fmt.Sprintf("region of piece %d: %s, %d triangles", q.id, e.materialName(e.mat), len(tris))
}

// setRegionMaterial gives the selected region material m; in mirror mode
// the region at its mirror image gets it too.
func (e *editor) setRegionMaterial(m uint16) {
	if int(m) >= len(e.materials) {
		return
	}
	p, tris := e.selectedRegion()
	if p == nil {
		e.msg = "select a region first (click one with the material tool)"
		e.redraw = true
		return
	}
	before := e.snapshot()
	changed := setTris(p, tris, m)
	if e.mirror {
		if q, ok := e.surf.MirrorUV(e.region.at); ok {
			if mr, ok := e.regionAt(q); ok {
				if mp, mt := e.regionTris(mr); mp != nil {
					changed = setTris(mp, mt, m) || changed
				}
			}
		}
	}
	e.mat = m
	e.redraw = true
	if !changed {
		return
	}
	e.pushUndo(before)
	e.commit()
	e.msg = "region is " + e.materialName(m)
}

// setRegionKind makes the selected region kind of material, keeping its
// colour if it has its own.
func (e *editor) setRegionKind(kind string) {
	m := e.regionMaterial()
	if m < 0 {
		e.setRegionMaterial(0) // explains
		return
	}
	e.setRegionMaterial(e.withKind(uint16(m), kind))
}

// setRegionColor gives the selected region its kind in colour c (linear).
// Edits in a row, as a drag in the colour picker makes, change one
// material in place, one undo step for the lot.
func (e *editor) setRegionColor(c [3]float64) {
	m := e.regionMaterial()
	if m < 0 {
		e.setRegionMaterial(0) // explains
		return
	}
	if m == e.colorEdit && e.pushes == e.colorPushes {
		e.materials[m].Color = c
		e.mat = uint16(m)
		e.msg = "region is " + e.materialName(uint16(m))
		e.commit()
		return
	}
	// A new material, unless there is one in this colour already, so that
	// changing it changes only this region.
	nm := clothing.Material{Kind: e.materials[m].Kind, Color: c}
	i := slices.Index(e.materials, nm)
	fresh := i < 0
	if fresh {
		e.materials = append(e.materials, nm)
		i = len(e.materials) - 1
	}
	e.setRegionMaterial(uint16(i))
	e.colorEdit, e.colorPushes = -1, e.pushes
	if fresh {
		e.colorEdit = i
	}
}

// setTris gives triangles of p material m and reports whether any
// changed. A piece that is all one material takes it for new triangles.
func setTris(p *edPiece, tris []int, m uint16) bool {
	changed := false
	for _, ti := range tris {
		if p.pc.TriMat[ti] != m {
			p.pc.TriMat[ti], changed = m, true
		}
	}
	if len(tris) == len(p.pc.Tris) {
		p.mat = m
	}
	return changed
}

// cycleRegionMaterial gives the selected region the next kind of
// material.
func (e *editor) cycleRegionMaterial() {
	m := e.regionMaterial()
	if m < 0 {
		e.setRegionMaterial(0) // explains
		return
	}
	e.setRegionKind(nextKind(e.materials[m].Kind))
}

// regionBorder returns the edges of triangles tris of pc that bound them:
// those that only one of them has.
func regionBorder(pc *clothing.Piece, in []int) [][2][2]float64 {
	count := map[[2]int32]int{}
	for _, ti := range in {
		t := pc.Tris[ti]
		for k := range 3 {
			a, b := t[k], t[(k+1)%3]
			count[[2]int32{min(a, b), max(a, b)}]++
		}
	}
	var out [][2][2]float64
	for e, n := range count {
		if n == 1 {
			out = append(out, [2][2]float64{pc.UV[e[0]], pc.UV[e[1]]})
		}
	}
	return out
}
