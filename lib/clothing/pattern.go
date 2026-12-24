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

// Material kinds: the material table (materials.go) gives each its
// physical parameters and look.
const (
	BodyPaint = "bodypaint"
	Nylon     = "nylon"
	Leather   = "leather"
	Canvas    = "canvas"
	Cotton    = "cotton"
)

// MaterialKinds lists the material kinds, in the editor's order.
var MaterialKinds = []string{Nylon, Leather, BodyPaint, Canvas, Cotton}

// Material is one of a pattern's materials: a kind, in a colour. Regions
// of one kind in different colours use different Materials.
type Material struct {
	Kind string `json:"kind"`
	// Color is linear RGB, each in [0, 1]: the cloth's albedo, body
	// paint's paint.
	Color [3]float64 `json:"color"`
}

// DefaultMaterial is kind in its usual colour.
func DefaultMaterial(kind string) Material {
	spec, _ := MaterialKind(kind)
	return Material{Kind: kind, Color: spec.Color}
}

// DefaultMaterials returns DefaultMaterial of each kind.
func DefaultMaterials(kinds ...string) []Material {
	out := make([]Material, len(kinds))
	for i, k := range kinds {
		out[i] = DefaultMaterial(k)
	}
	return out
}

// Spec returns m's spec: its kind's, in its colour, false if the kind is
// unknown.
func (m Material) Spec() (MaterialSpec, bool) {
	spec, ok := MaterialKind(m.Kind)
	if !ok {
		return spec, false
	}
	spec.Color = m.Color
	if spec.Stitch.Tone > 0 {
		// Thread a shade of the cloth.
		for i := range 3 {
			spec.Stitch.Color[i] = m.Color[i] * spec.Stitch.Tone
		}
	}
	return spec, true
}

// Pattern is one garment as authored.
type Pattern struct {
	Name string
	// Skin names the surface the pattern was drawn on. It is informational:
	// every skin shares the UV layout.
	Skin string
	// Materials are referenced by index from Piece.TriMat.
	Materials []Material
	// Trims are referenced by index from Piece.Trimmed, Gathers from
	// Piece.Gathered.
	Trims   []Trim
	Gathers []Gather
	// Laces are cords and ribbons threaded through eyelets, which may be
	// on different pieces.
	Laces  []Lacing
	Pieces []Piece
	Paint  []PaintStroke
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
	// Trimmed lists border edges with a trim along them, such as lace.
	Trimmed []TrimmedEdge
	// Gathered lists border edges the cloth is gathered along.
	Gathered []GatheredEdge
	Decor    []Decoration
}

// GatheredEdge is a border edge of a piece (a vertex pair) gathered as
// Pattern.Gathers[Gather].
type GatheredEdge struct {
	Edge   [2]int32
	Gather uint16
}

// Gather is how a pattern gathers cloth along an edge: Fullness is how
// much longer the cloth is than the edge (1.8 is a usual gather), and
// Run how far, in meters, its folds run back into the cloth before they
// die out. The material sets the folds' size (GatherSpec); a material
// that can't be gathered ignores it.
type Gather struct {
	Fullness float64 `json:"fullness"`
	Run      float64 `json:"run"`
}

// Gather limits.
const (
	MinFullness, MaxFullness = 1.05, 4.0
	MaxGatherRun             = 0.5
)

// DefaultGather is a usual gather.
var DefaultGather = Gather{Fullness: 1.8, Run: 0.06}

// TrimmedEdge is a border edge of a piece (a vertex pair) with trim
// Pattern.Trims[Trim] along it.
type TrimmedEdge struct {
	Edge [2]int32
	Trim uint16
}

// Trim is one of a pattern's edge trims: a kind (TrimKinds), in a colour
// and a width.
type Trim struct {
	Kind string `json:"kind"`
	// Color is linear RGB, each in [0, 1].
	Color [3]float64 `json:"color"`
	// Width is how far, in meters, the trim stands past the edge.
	Width float64 `json:"width"`
}

// MaxTrimWidth is the widest trim, in meters.
const MaxTrimWidth = 0.1

// DefaultTrim is kind in its usual colour and width.
func DefaultTrim(kind string) Trim {
	spec, _ := TrimKind(kind)
	return Trim{Kind: kind, Color: spec.Color, Width: spec.Width}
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
	for mi, m := range p.Materials {
		if _, ok := MaterialKind(m.Kind); !ok {
			errs = append(errs, fmt.Errorf("material %d: unknown kind %q", mi, m.Kind))
		}
		for _, c := range m.Color {
			if !finite(c) || c < 0 || c > 1 {
				errs = append(errs, fmt.Errorf("material %d: colour %v", mi, m.Color))
				break
			}
		}
	}
	for ti, t := range p.Trims {
		if _, ok := TrimKind(t.Kind); !ok {
			errs = append(errs, fmt.Errorf("trim %d: unknown kind %q", ti, t.Kind))
		}
		for _, c := range t.Color {
			if !finite(c) || c < 0 || c > 1 {
				errs = append(errs, fmt.Errorf("trim %d: colour %v", ti, t.Color))
				break
			}
		}
		if !finite(t.Width) || t.Width <= 0 || t.Width > MaxTrimWidth {
			errs = append(errs, fmt.Errorf("trim %d: width %v", ti, t.Width))
		}
	}
	for gi, g := range p.Gathers {
		if !finite(g.Fullness) || g.Fullness < MinFullness || g.Fullness > MaxFullness {
			errs = append(errs, fmt.Errorf("gather %d: fullness %v", gi, g.Fullness))
		}
		if !finite(g.Run) || g.Run <= 0 || g.Run > MaxGatherRun {
			errs = append(errs, fmt.Errorf("gather %d: run %v", gi, g.Run))
		}
	}
	errs = append(errs, p.validateLaces()...)
	for pi := range p.Pieces {
		if err := p.Pieces[pi].validate(len(p.Materials), len(p.Trims), len(p.Gathers)); err != nil {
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

func (pc *Piece) validate(nmat, ntrim, ngather int) error {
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
	uses := map[[2]int32]int{}
	for ti, t := range pc.Tris {
		for k, v := range t {
			if v < 0 || int(v) >= len(pc.UV) {
				return fmt.Errorf("triangle %d: vertex %d out of range", ti, v)
			}
			w := t[(k+1)%3]
			edges[[2]int32{min(v, w), max(v, w)}] = true
			uses[[2]int32{min(v, w), max(v, w)}]++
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
	// styled checks edges given a style (a trim, a gather): border edges,
	// each once, with a style in range.
	styled := func(what string, n, nstyle int, at func(i int) ([2]int32, uint16)) error {
		seen := map[[2]int32]bool{}
		for i := range n {
			e, s := at(i)
			k := [2]int32{min(e[0], e[1]), max(e[0], e[1])}
			switch {
			case uses[k] != 1:
				return fmt.Errorf("%s edge %d-%d is not a border edge", what, e[0], e[1])
			case int(s) >= nstyle:
				return fmt.Errorf("%s edge %d-%d: style %d out of range", what, e[0], e[1], s)
			case seen[k]:
				return fmt.Errorf("edge %d-%d is %s twice", e[0], e[1], what)
			}
			seen[k] = true
		}
		return nil
	}
	if err := styled("trimmed", len(pc.Trimmed), ntrim, func(i int) ([2]int32, uint16) { return pc.Trimmed[i].Edge, pc.Trimmed[i].Trim }); err != nil {
		return err
	}
	if err := styled("gathered", len(pc.Gathered), ngather, func(i int) ([2]int32, uint16) { return pc.Gathered[i].Edge, pc.Gathered[i].Gather }); err != nil {
		return err
	}
	for di, d := range pc.Decor {
		if d.Kind == "" || !finite(d.Size) || d.Size <= 0 || !finite(d.UV[0]) || !finite(d.UV[1]) {
			return fmt.Errorf("decoration %d: bad kind, size or position", di)
		}
	}
	return nil
}

func finite(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) }
