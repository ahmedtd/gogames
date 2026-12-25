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
	"slices"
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
	// Drapes are cloth hanging from runs of edges, referenced by index
	// from Piece.Draped.
	Drapes []Drape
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
	// Trimmed lists border edges with a trim along them, such as lace,
	// and in a drape's panel cut edges, each side with the cloth on the
	// left of Edge[0] to Edge[1].
	Trimmed []TrimmedEdge
	// Gathered lists border edges the cloth is gathered along.
	Gathered []GatheredEdge
	// Draped lists the edges drapes hang from: border edges, or edges of
	// Lines.
	Draped []DrapedEdge
	// Cut lists line edges the cloth is cut along: slits, only in a
	// drape's panel (Drape.Panel).
	Cut   [][2]int32
	Decor []Decoration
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

// DrapedEdge is an edge of a piece (a vertex pair) that drape
// Pattern.Drapes[Drape] hangs from: a border edge or a line edge.
type DrapedEdge struct {
	Edge  [2]int32
	Drape uint16
}

// Drape is cloth hanging from a run of a garment's edges: a skirt, a
// peplum, an apron (docs/skirts.md). Its edges are listed by the pieces
// in Piece.Draped and may be on several pieces; together they make one
// run, closed (a tube) or open (a panel), which compiling the garment
// finds. It is sewn under the edges, as trims are, so a trim may share
// them.
type Drape struct {
	// Material is the cloth's: an index into Pattern.Materials.
	Material uint16 `json:"material"`
	// Length is how far, in metres, the cloth hangs down from the attach
	// line.
	Length float64 `json:"length"`
	// Flare is the hem's width over the top's: 1 hangs straight, more
	// flares, less tapers.
	Flare float64 `json:"flare"`
	// Gather gathers the top: 0 for none, k for Pattern.Gathers[k-1],
	// whose fullness makes the top that much longer than the attach line.
	Gather uint16 `json:"gather,omitempty"`
	// Spacing is the simulation grid's spacing, in metres, along the
	// line and down it.
	Spacing float64 `json:"spacing"`
	// Simulated drapes are cloth; the others are bound to the skin in
	// their rest shape, as pieces are.
	Simulated bool `json:"simulated"`
	// Hold is how far, in metres, a simulated drape's hem may stray from
	// its rest shape while the body is animated; it grows from 0 at the
	// attach line.
	Hold float64 `json:"hold"`
	// Pleats fold the cloth into pleats down its length, or none.
	Pleats Pleats `json:"pleats,omitzero"`
	// Panel, if set, is the drape's cloth laid flat: a piece in the
	// drape's panel space, where u in [0, 1] runs along the attach run
	// (Dressing's drape rigs say where it starts) and v in [-1, 0] from
	// the attach line at 0 down to Length at -1. Its triangles are the
	// render mesh, their materials the cloth's colours; its outline cut
	// short of the full rectangle shapes the hem, and its Cut lines are
	// slits. Its stitches, trims (on its border and a slit's sides) and
	// decorations ride on the cloth (DrapeRig.Parts). Without one, the
	// drape is the whole rectangle in Material.
	Panel *Piece `json:"-"`
}

// Pleats are a drape's pleats: of a kind (PleatKinds; "" for none), each
// Width across at the top, in metres, standing out Depth at the hem. They
// are simulated as flat cloth: their shape is in the render mesh, pressed
// flat at the top where the drape hugs the body and opening out below.
type Pleats struct {
	Kind  string  `json:"kind"`
	Width float64 `json:"width"`
	Depth float64 `json:"depth"`
}

// Pleat kinds.
const (
	// A knife pleat is folded one way: each pleat's face lies over the
	// next, a sharp crease at its edge.
	KnifePleat = "knife"
	// A box pleat is two knife pleats folded away from each other: a flat
	// box between the creases, and the cloth folded in behind them.
	BoxPleat = "box"
)

// PleatKinds lists the pleat kinds, in the editor's order.
var PleatKinds = []string{KnifePleat, BoxPleat}

// Pleat limits.
const (
	MinPleatWidth, MaxPleatWidth = 0.01, 0.2
	MaxPleatDepth                = 0.05
)

// DefaultPleats are knife pleats 4 cm wide.
var DefaultPleats = Pleats{Kind: KnifePleat, Width: 0.04, Depth: 0.012}

// PanelRect is a drape panel's full extent: u from 0 to 1, v from -1 to
// 0.
var PanelRect = [2][2]float64{{0, -1}, {1, 0}}

// Drape limits.
const (
	MaxDrapeLength                   = 1.5
	MinFlare, MaxFlare               = 0.5, 4.0
	MinDrapeSpacing, MaxDrapeSpacing = 0.02, 0.15
	MaxDrapeHold                     = 1.0
)

// DefaultDrape is a knee-length simulated skirt in the pattern's first
// material.
var DefaultDrape = Drape{Length: 0.5, Flare: 1.6, Spacing: 0.045, Simulated: true, Hold: 0.1}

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
	for di, d := range p.Drapes {
		if d.Panel != nil {
			if err := d.Panel.validatePanel(len(p.Materials), len(p.Trims)); err != nil {
				errs = append(errs, fmt.Errorf("drape %d's panel: %w", di, err))
			}
		}
		if int(d.Material) >= len(p.Materials) {
			errs = append(errs, fmt.Errorf("drape %d: material %d out of range", di, d.Material))
		}
		if !finite(d.Length) || d.Length <= 0 || d.Length > MaxDrapeLength {
			errs = append(errs, fmt.Errorf("drape %d: length %v", di, d.Length))
		}
		if !finite(d.Flare) || d.Flare < MinFlare || d.Flare > MaxFlare {
			errs = append(errs, fmt.Errorf("drape %d: flare %v", di, d.Flare))
		}
		if int(d.Gather) > len(p.Gathers) {
			errs = append(errs, fmt.Errorf("drape %d: gather %d out of range", di, d.Gather))
		}
		if !finite(d.Spacing) || d.Spacing < MinDrapeSpacing || d.Spacing > MaxDrapeSpacing {
			errs = append(errs, fmt.Errorf("drape %d: spacing %v", di, d.Spacing))
		}
		if !finite(d.Hold) || d.Hold < 0 || d.Hold > MaxDrapeHold {
			errs = append(errs, fmt.Errorf("drape %d: hold %v", di, d.Hold))
		}
		if pl := d.Pleats; pl != (Pleats{}) {
			switch {
			case !slices.Contains(PleatKinds, pl.Kind):
				errs = append(errs, fmt.Errorf("drape %d: pleat kind %q", di, pl.Kind))
			case !finite(pl.Width) || pl.Width < MinPleatWidth || pl.Width > MaxPleatWidth:
				errs = append(errs, fmt.Errorf("drape %d: pleat width %v", di, pl.Width))
			case !finite(pl.Depth) || pl.Depth <= 0 || pl.Depth > MaxPleatDepth:
				errs = append(errs, fmt.Errorf("drape %d: pleat depth %v", di, pl.Depth))
			}
		}
	}
	errs = append(errs, p.validateLaces()...)
	for pi := range p.Pieces {
		pc := &p.Pieces[pi]
		if err := pc.validate(len(p.Materials), len(p.Trims), len(p.Gathers), len(p.Drapes)); err != nil {
			errs = append(errs, fmt.Errorf("piece %d (%q): %w", pi, pc.Name, err))
		} else if len(pc.Cut) > 0 {
			errs = append(errs, fmt.Errorf("piece %d (%q): cuts are only in drape panels", pi, pc.Name))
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

func (pc *Piece) validate(nmat, ntrim, ngather, ndrape int) error {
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
	lines := map[[2]int32]bool{}
	for _, e := range pc.Lines {
		k := [2]int32{min(e[0], e[1]), max(e[0], e[1])}
		if !edges[k] {
			return fmt.Errorf("line edge %d-%d is not a triangle edge", e[0], e[1])
		}
		lines[k] = true
	}
	cuts := map[[2]int32]bool{}
	for _, e := range pc.Cut {
		cuts[[2]int32{min(e[0], e[1]), max(e[0], e[1])}] = true
	}
	// styled checks edges given a style (a trim, a gather): border edges,
	// each once, with a style in range; if onCuts, also cut edges, each
	// side once.
	styled := func(what string, n, nstyle int, onCuts bool, at func(i int) ([2]int32, uint16)) error {
		seen := map[[2]int32]bool{}
		for i := range n {
			e, s := at(i)
			k := [2]int32{min(e[0], e[1]), max(e[0], e[1])}
			cut := onCuts && cuts[k]
			if cut {
				k = e
			}
			switch {
			case uses[k] != 1 && !cut:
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
	if err := styled("trimmed", len(pc.Trimmed), ntrim, true, func(i int) ([2]int32, uint16) { return pc.Trimmed[i].Edge, pc.Trimmed[i].Trim }); err != nil {
		return err
	}
	if err := styled("gathered", len(pc.Gathered), ngather, false, func(i int) ([2]int32, uint16) { return pc.Gathered[i].Edge, pc.Gathered[i].Gather }); err != nil {
		return err
	}
	// Draped edges: border or line edges, each once, a drape's edges a
	// run (no vertex on more than two of them).
	draped := map[[2]int32]bool{}
	ends := map[[2]int32]int{} // (drape, vertex) -> edges
	for _, de := range pc.Draped {
		e := de.Edge
		k := [2]int32{min(e[0], e[1]), max(e[0], e[1])}
		switch {
		case uses[k] != 1 && !lines[k]:
			return fmt.Errorf("draped edge %d-%d is not a border or line edge", e[0], e[1])
		case int(de.Drape) >= ndrape:
			return fmt.Errorf("draped edge %d-%d: drape %d out of range", e[0], e[1], de.Drape)
		case draped[k]:
			return fmt.Errorf("edge %d-%d is draped twice", e[0], e[1])
		}
		draped[k] = true
		for _, v := range e {
			if ends[[2]int32{int32(de.Drape), v}]++; ends[[2]int32{int32(de.Drape), v}] > 2 {
				return fmt.Errorf("drape %d branches at vertex %d", de.Drape, v)
			}
		}
	}
	for _, e := range pc.Cut {
		if !lines[[2]int32{min(e[0], e[1]), max(e[0], e[1])}] {
			return fmt.Errorf("cut edge %d-%d is not a line edge", e[0], e[1])
		}
	}
	for di, d := range pc.Decor {
		if d.Kind == "" || !finite(d.Size) || d.Size <= 0 || !finite(d.UV[0]) || !finite(d.UV[1]) {
			return fmt.Errorf("decoration %d: bad kind, size or position", di)
		}
	}
	return nil
}

// validatePanel checks a drape's panel: a piece within PanelRect, with
// no gathers or drapes; each slit (a chain of cut edges) reaches the
// outline at one end only.
func (pc *Piece) validatePanel(nmat, ntrim int) error {
	if len(pc.Gathered) > 0 || len(pc.Draped) > 0 {
		return errors.New("gathers and drapes aren't on panels")
	}
	if err := pc.validate(nmat, ntrim, 0, 0); err != nil {
		return err
	}
	if len(pc.Tris) == 0 {
		return errors.New("no triangles")
	}
	const tol = 1e-9
	for _, uv := range pc.UV {
		if uv[0] < PanelRect[0][0]-tol || uv[0] > PanelRect[1][0]+tol || uv[1] < PanelRect[0][1]-tol || uv[1] > PanelRect[1][1]+tol {
			return fmt.Errorf("point (%g, %g) outside the panel", uv[0], uv[1])
		}
	}
	for _, s := range pc.Slits() {
		if !s.OK {
			return errors.New("a slit must run from the outline into the panel, unbranched")
		}
	}
	return nil
}

// Slit is a chain of a panel's cut edges: Path its vertices, from its
// end on the outline to its tip inside. OK is false for a chain that
// doesn't have just its first vertex on the outline, or branches.
type Slit struct {
	Path []int32
	OK   bool
}

// Slits chains the piece's cut edges.
func (pc *Piece) Slits() []Slit {
	if len(pc.Cut) == 0 {
		return nil
	}
	uses := map[[2]int32]int{}
	for _, t := range pc.Tris {
		for k := range 3 {
			uses[edgeKey(t[k], t[(k+1)%3])]++
		}
	}
	onBorder := map[int32]bool{}
	for e, n := range uses {
		if n == 1 {
			onBorder[e[0]], onBorder[e[1]] = true, true
		}
	}
	adj := map[int32][]int32{}
	for _, e := range pc.Cut {
		adj[e[0]] = append(adj[e[0]], e[1])
		adj[e[1]] = append(adj[e[1]], e[0])
	}
	verts := make([]int32, 0, len(adj))
	for v := range adj {
		verts = append(verts, v)
	}
	slices.Sort(verts)
	seen := map[int32]bool{}
	var out []Slit
	// Chains start at an end on the outline, then at any end, then
	// anywhere (loops).
	for pass := range 3 {
		for _, v := range verts {
			end := len(adj[v]) == 1
			if seen[v] || pass == 0 && !(end && onBorder[v]) || pass == 1 && !end {
				continue
			}
			sl := Slit{Path: []int32{v}, OK: end && onBorder[v]}
			seen[v] = true
			for at := v; ; {
				if len(adj[at]) > 2 {
					sl.OK = false
				}
				next := int32(-1)
				for _, w := range adj[at] {
					if !seen[w] {
						next = w
						break
					}
				}
				if next < 0 {
					break
				}
				if onBorder[next] {
					sl.OK = false
				}
				sl.Path = append(sl.Path, next)
				seen[next] = true
				at = next
			}
			out = append(out, sl)
		}
	}
	return out
}

func finite(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) }
