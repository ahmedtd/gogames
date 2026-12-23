// Package clothing builds garments from flat patterns drawn on the body's
// UV layout. See docs/parametric-clothing.md for the design.
//
// A Pattern is what the artist authors: pieces (2D triangle meshes in UV
// space, a material per triangle, stitched edges, decorations) and body
// paint strokes. A Surface is the skin a pattern is fitted to.
package clothing

import (
	"errors"
	"fmt"
	"math"
)

// Material names. The material table that gives them physical parameters
// comes with the steps that use them.
const (
	BodyPaint = "bodypaint"
	Nylon     = "nylon"
	Leather   = "leather"
)

// Pattern is one garment as authored.
type Pattern struct {
	Name string
	// Skin names the surface the pattern was drawn on. It is informational:
	// every skin shares the UV layout.
	Skin string
	// Materials are referenced by index from Piece.TriMat.
	Materials []string
	Pieces    []Piece
	Paint     []PaintStroke
	// Guides are authoring aids (guide.go); conform ignores them.
	Guides []Guide
}

// Piece is one flat pattern piece in body-UV space.
type Piece struct {
	Name string
	UV   [][2]float64
	// Tris are counter-clockwise in UV.
	Tris [][3]int32
	// TriMat is each triangle's index into Pattern.Materials.
	TriMat []uint16
	// Relax marks triangles allowed to lift off the skin.
	Relax []bool
	// Stitched lists stitched edges as vertex pairs; each must be an edge
	// of Tris.
	Stitched [][2]int32
	// Bare lists stitched edges whose thread does not show on one side:
	// the side on the left of e[0] to e[1]. On a border edge that is
	// this piece's side whichever way it runs; on a seam between two
	// pieces, the thread can be on one side only. Each must be in
	// Stitched.
	Bare [][2]int32
	// Lines lists the piece's interior lines (Outline.Lines) as the
	// triangle edges along them: detail the mesh keeps, stitched where
	// they are in Stitched.
	Lines [][2]int32
	Decor []Decoration
}

// Decoration is a small part fixed to a piece, such as a rivet.
type Decoration struct {
	Kind string     `json:"kind"`
	UV   [2]float64 `json:"uv"`
	// Size is the diameter in meters.
	Size float64 `json:"size"`
}

// PaintStroke is freehand body paint: a polyline in UV space.
type PaintStroke struct {
	Color  [4]float64 // linear RGBA
	Gloss  float64
	Radius float64 // in UV units
	Points [][2]float64
}

// Validate checks that every index is in range and every array matches
// its piece's size.
func (p *Pattern) Validate() error {
	var errs []error
	for pi := range p.Pieces {
		if err := p.Pieces[pi].validate(len(p.Materials)); err != nil {
			errs = append(errs, fmt.Errorf("piece %d (%q): %w", pi, p.Pieces[pi].Name, err))
		}
	}
	for si, s := range p.Paint {
		if !finite(s.Radius) || s.Radius <= 0 {
			errs = append(errs, fmt.Errorf("paint stroke %d: radius %v", si, s.Radius))
		}
		for _, pt := range s.Points {
			if !finite(pt[0]) || !finite(pt[1]) {
				errs = append(errs, fmt.Errorf("paint stroke %d: non-finite point", si))
				break
			}
		}
	}
	for gi, g := range p.Guides {
		if err := g.validate(); err != nil {
			errs = append(errs, fmt.Errorf("guide %d: %w", gi, err))
		}
	}
	return errors.Join(errs...)
}

func (pc *Piece) validate(nmat int) error {
	n := len(pc.Tris)
	if len(pc.TriMat) != n {
		return fmt.Errorf("%d materials for %d triangles", len(pc.TriMat), n)
	}
	if len(pc.Relax) != n {
		return fmt.Errorf("%d relax flags for %d triangles", len(pc.Relax), n)
	}
	for _, uv := range pc.UV {
		if !finite(uv[0]) || !finite(uv[1]) {
			return errors.New("non-finite UV")
		}
	}
	edges := map[[2]int32]bool{}
	for ti, t := range pc.Tris {
		for k, v := range t {
			if v < 0 || int(v) >= len(pc.UV) {
				return fmt.Errorf("triangle %d: vertex %d out of range", ti, v)
			}
			w := t[(k+1)%3]
			edges[[2]int32{min(v, w), max(v, w)}] = true
		}
		if t[0] == t[1] || t[1] == t[2] || t[0] == t[2] {
			return fmt.Errorf("triangle %d repeats a vertex", ti)
		}
		if int(pc.TriMat[ti]) >= nmat {
			return fmt.Errorf("triangle %d: material %d out of range", ti, pc.TriMat[ti])
		}
	}
	stitched := map[[2]int32]bool{}
	for _, e := range pc.Stitched {
		k := [2]int32{min(e[0], e[1]), max(e[0], e[1])}
		if !edges[k] {
			return fmt.Errorf("stitched edge %d-%d is not a triangle edge", e[0], e[1])
		}
		stitched[k] = true
	}
	for _, e := range pc.Bare {
		if !stitched[[2]int32{min(e[0], e[1]), max(e[0], e[1])}] {
			return fmt.Errorf("bare edge %d-%d is not stitched", e[0], e[1])
		}
	}
	for _, e := range pc.Lines {
		if !edges[[2]int32{min(e[0], e[1]), max(e[0], e[1])}] {
			return fmt.Errorf("line edge %d-%d is not a triangle edge", e[0], e[1])
		}
	}
	for di, d := range pc.Decor {
		if d.Kind == "" || !finite(d.Size) || d.Size <= 0 || !finite(d.UV[0]) || !finite(d.UV[1]) {
			return fmt.Errorf("decoration %d: bad kind, size or position", di)
		}
	}
	return nil
}

func finite(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) }
