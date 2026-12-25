package main

// The clothing construction mode (C, or -edit): the window splits into the
// 3D body and the body's UV map, where garment pieces are drawn as
// polygons. Each piece is meshed (clothing.Outline.Mesh), and the garment
// is re-conformed to every skin in the background after each edit (see
// viewer.compileGarment), so the 3D view follows.
//
// This file holds the editing model: pieces, tools, snapping, undo. It has
// no GPU state; uvview.go draws it and main.go feeds it input.

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ahmedtd/gogames/lib/clothing"
	"github.com/ahmedtd/gogames/lib/imui"
)

// edTool is an editor tool.
type edTool int

const (
	toolPiece    edTool = iota // draw a new piece
	toolEdit                   // select, move and split
	toolRelax                  // brush the relax flag
	toolMaterial               // pick a region's material (regions.go)
	toolStitch                 // mark edges stitched
	toolDecor                  // place rivets, brads and eyelets
	toolGuide                  // place guides (guides.go)
	toolPaint                  // paint strokes (painttool.go)
	toolTrim                   // put trim on edges (trimtool.go)
	toolLace                   // lace through eyelets (lacetool.go)
	toolGather                 // gather edges (gathertool.go)
	toolDrape                  // hang drapes from edges (drapetool.go)
	toolSlit                   // cut slits in a drape's panel (drapepanel.go)
	numTools
)

var toolNames = [numTools]string{"piece", "edit", "relax brush", "material", "stitch", "decor", "guide", "paint", "trim", "lacing", "gather", "drape", "slit"}

// Editor tunables.
const (
	snapPx      = 9     // snapping radius, in UV view pixels
	onBorderTol = 1e-8  // UV distance at which a point is on an island border
	sameUV      = 1e-9  // UV distance at which two points are the same
	rivetSize   = 0.008 // diameter, meters
	bradSize    = 0.01
	eyeletSize  = 0.007
	uvPerMeter  = 0.62  // about, on an adult body (for drawing decor)
	minEdge     = 0.002 // shortest triangle edge, UV units
	maxEdge     = 0.05  // longest
	minBrush    = 0.002 // smallest relax brush radius, UV units
	maxBrush    = 0.1   // largest
	defBrush    = 0.012 // default
	maxUndo     = 200   // snapshots kept
	edgeStep    = 1.25  // , and . scale the edge length by this
	brushStep   = 1.25  // [ and ] scale the brush radius by this
)

// edPiece is one piece being edited: its outline and its mesh.
type edPiece struct {
	id   int
	out  clothing.Outline
	pc   *clothing.Piece
	mat  uint16 // material of new triangles
	twin int    // id of the mirrored piece kept in step, or 0
	// overlap is set when the piece overlaps another; conform needs
	// pieces apart.
	overlap bool
}

func (p *edPiece) clone() *edPiece {
	q := *p
	q.out = p.out.Clone()
	pc := *p.pc
	pc.UV, pc.Tris, pc.TriMat, pc.Relax = slices.Clone(pc.UV), slices.Clone(pc.Tris), slices.Clone(pc.TriMat), slices.Clone(pc.Relax)
	pc.Stitched, pc.Bare, pc.Lines, pc.Decor = slices.Clone(pc.Stitched), slices.Clone(pc.Bare), slices.Clone(pc.Lines), slices.Clone(pc.Decor)
	pc.Trimmed = slices.Clone(pc.Trimmed)
	pc.Gathered = slices.Clone(pc.Gathered)
	pc.Draped = slices.Clone(pc.Draped)
	q.pc = &pc
	return &q
}

// edSnapshot is the editable state, for undo.
type edSnapshot struct {
	pieces    []*edPiece
	nextID    int
	guides    []clothing.Guide
	paint     []clothing.PaintStroke
	materials []clothing.Material
	trims     []clothing.Trim
	gathers   []clothing.Gather
	drapes    []clothing.Drape
	laces     []clothing.Lacing
}

// edPointer is the pointer over the UV view, or over the body (where a
// hit is turned into its UV point).
type edPointer struct {
	uv                         [2]float64
	ok                         bool // over the UV view, or on the body
	left, right                bool // held
	leftPressed, leftReleased  bool
	rightPressed, rightRelease bool
	ctrl, alt                  bool
}

// borderSeg is an island border edge in UV. partner is the index of the
// matching edge on the other island, which runs the same way on the body
// (point t along this edge is point t along that one), or -1 for an open
// edge.
type borderSeg struct {
	a, b    [2]float64
	partner int
}

type editor struct {
	surf    *clothing.Surface
	borders []borderSeg
	// borderPts are the island border vertices, for snapping.
	borderPts [][2]float64

	path string
	name string
	// materials are the pattern's materials as the editor has them:
	// added to as regions take new kinds and colours, kept unused until
	// pattern drops them.
	materials []clothing.Material
	// colorEdit is the material a run of colour edits made, and
	// colorPushes the count of undo steps after it, so the run is one
	// undo step; pushes counts them.
	colorEdit, colorPushes, pushes int
	// trims are the pattern's trims as the editor has them, which
	// outlines' Trim refer to (k for trims[k-1]), kept unused until
	// pattern drops them; trim is the trim tool's, put on the edges it
	// clicks.
	trims []clothing.Trim
	trim  clothing.Trim
	// trimSel is the run of trimmed edges the trim tool selected, or
	// nil; trimEdit and trimPushes are as colorEdit and colorPushes, for
	// a run of edits to its trim.
	trimSel              *trimSel
	trimEdit, trimPushes int
	// laces are the pattern's lacings, with eyelets that may have gone
	// (pattern drops those); lace is the lacing tool's style. laceSel is
	// the selected lacing or -1, and laceDrawing is set while clicks on
	// eyelets add to it; laceEdit and lacePushes are as colorEdit and
	// colorPushes, for a run of edits to its style.
	laces                []clothing.Lacing
	lace                 clothing.Lacing
	laceSel              int
	laceDrawing          bool
	laceEdit, lacePushes int
	// gathers, gather, gatherSel, gatherEdit and gatherPushes are as the
	// trims' fields, for the gather tool (Outline.Gather).
	gathers                  []clothing.Gather
	gather                   clothing.Gather
	gatherSel                *gatherSel
	gatherEdit, gatherPushes int
	// drapes are the drapes outline and line edges hang (Outline.Drape,
	// Line.Drape); each refers to e.materials and e.gathers. drape,
	// drapeSel, drapeEdit and drapePushes are as the gathers' fields, for
	// the drape tool; drape's material is the editor's (toolDrape).
	drapes                 []clothing.Drape
	drape                  clothing.Drape
	drapeSel               *drapeSel
	drapeEdit, drapePushes int
	// decorKind is the kind of decoration the decor tool places.
	decorKind string
	// pieces are the pieces shown: the body's, or while a drape's panel
	// is edited (panel set, drapepanel.go), the panel alone.
	pieces []*edPiece
	panel  *panelState
	nextID int
	sel    int // selected piece id, or 0

	tool   edTool
	mat    uint16 // index into materials, for new pieces and the brush
	edge   float64
	brush  float64
	mirror bool // mirror mode: new pieces get a mirrored twin
	single bool // the relax brush paints one triangle, not a disc
	// region is the region selected with the material tool, or nil.
	region *regionRef

	draft [][2]float64 // the piece being drawn

	// A drag in the edit tool: the moved outline points.
	drag     []dragRef
	dragFrom *edSnapshot // state before the drag or stroke
	stroke   bool        // a brush stroke is under way
	// A drag in the stitch tool, sewing a seam across a piece: where it
	// started (snapped), and where the button went down; sewSingle is
	// set if Ctrl was held, for a click to stitch one edge alone.
	sewing           bool
	sewFrom, sewDown [2]float64
	sewSingle        bool
	// trace is a path of new edges being drawn in the edit tool.
	trace [][2]float64
	// A decoration being dragged, and where it started.
	decorDrag  *decorRef
	decorStart [2]float64

	// Guides (guides.go): the guides, the selected ones, the cut of each
	// (nil when stale) against gbody, and a guide being dragged (-1 for
	// none) with its mirror image (or -1) and where it was.
	guides      []clothing.Guide
	gsel        []int
	gbody       *guideBody
	gcurves     [][]clothing.GuideCurve
	guideGen    int // counts changes to guides, their cuts and selection
	gdrag       int
	gdragMirror int
	gdragFrom   clothing.Guide
	loops       *borderLoops // island borders, for bands; nil until needed

	// Body paint (painttool.go): the strokes; paintGen counts changes to
	// them and to the pieces, for the viewer to paint the skin again;
	// the palette choices; and the strokes being painted, this one and
	// its mirror image (-1 for none), or nil.
	paint                           []clothing.PaintStroke
	paintGen                        int
	paintCol, paintGloss, paintOpac int
	// paintCustom, when set, is the paint colour in place of
	// paintColors[paintCol]: linear RGB.
	paintCustom *[3]float64
	painting    []int

	hover     [2]float64 // snapped pointer, in UV
	hoverOK   bool
	hoverKind string // what it snapped to, or ""
	// rawHover is the pointer unsnapped, and hoverCtrl whether Ctrl is
	// held, for the stitch tool's preview.
	rawHover  [2]float64
	hoverCtrl bool
	partner   [2]float64
	partnerOK bool

	undo, redo []*edSnapshot

	// partners caches the seam partners of outline points, for snapping;
	// nil when stale.
	partners []partnerPt

	// scale is UV view pixels per UV unit, for pixel snapping radii.
	scale float64

	modified bool   // since the last save
	changed  bool   // the geometry changed: conform again
	redraw   bool   // the UV view needs drawing
	msg      string // last message
}

// dragRef is one point of a piece: piece id, l (0 for the outline, k+1
// for line k) and the index in that polygon or line.
type dragRef struct{ id, l, i int }

// pt returns the point d refers to, in p.
func (p *edPiece) pt(d dragRef) *[2]float64 {
	if d.l == 0 {
		return &p.out.Poly[d.i]
	}
	return &p.out.Lines[d.l-1].Pts[d.i]
}

// eachPoint calls fn for every outline and line point of p.
func (p *edPiece) eachPoint(fn func(d dragRef, q [2]float64)) {
	for i, q := range p.out.Poly {
		fn(dragRef{p.id, 0, i}, q)
	}
	for l, ln := range p.out.Lines {
		for i, q := range ln.Pts {
			fn(dragRef{p.id, l + 1, i}, q)
		}
	}
}

// eachSeg calls fn for every outline edge and line segment of p: a and b
// are the refs of its ends.
func (p *edPiece) eachSeg(fn func(a, b dragRef, pa, pb [2]float64)) {
	n := len(p.out.Poly)
	for i := range n {
		fn(dragRef{p.id, 0, i}, dragRef{p.id, 0, (i + 1) % n}, p.out.Poly[i], p.out.Poly[(i+1)%n])
	}
	for l, ln := range p.out.Lines {
		for i := range len(ln.Pts) - 1 {
			fn(dragRef{p.id, l + 1, i}, dragRef{p.id, l + 1, i + 1}, ln.Pts[i], ln.Pts[i+1])
		}
	}
}

// partnerPt is the seam partner of an outline point.
type partnerPt struct {
	of dragRef
	at [2]float64
}

// partnerPoints returns the seam partners of every outline point.
func (e *editor) partnerPoints() []partnerPt {
	if e.partners == nil {
		e.partners = []partnerPt{}
		for _, p := range e.pieces {
			for i, q := range p.out.Poly {
				if m, ok := e.partnerOf(q); ok {
					e.partners = append(e.partners, partnerPt{dragRef{p.id, 0, i}, m})
				}
			}
		}
	}
	return e.partners
}

func newEditor(surf *clothing.Surface, path string) (*editor, error) {
	e := &editor{path: path, edge: clothing.DefaultEdge, brush: defBrush, nextID: 1, scale: 900, redraw: true, gdrag: -1}
	e.name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	e.setSurface(surf)
	e.materials = clothing.DefaultMaterials(clothing.MaterialKinds...)
	e.trim = clothing.DefaultTrim(clothing.Lace)
	e.lace = clothing.DefaultLacing(clothing.Cord)
	e.gather, e.gatherEdit = clothing.DefaultGather, -1
	e.drape, e.drapeEdit = clothing.DefaultDrape, -1
	e.decorKind = clothing.Rivet
	e.colorEdit, e.trimEdit, e.laceSel, e.laceEdit = -1, -1, -1, -1
	p, err := clothing.LoadGarment(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		e.msg = "new garment " + path
		e.tool = toolPiece
	case err != nil:
		return nil, err
	default:
		if err := e.load(p); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		e.msg = fmt.Sprintf("opened %s: %d pieces", path, len(e.pieces))
		e.tool = toolEdit
	}
	e.changed = true
	return e, nil
}

// load takes the pieces of a pattern.
func (e *editor) load(p *clothing.Pattern) error {
	e.name = p.Name
	e.materials = slices.Clone(p.Materials)
	e.trims = slices.Clone(p.Trims)
	e.gathers = slices.Clone(p.Gathers)
	e.drapes = slices.Clone(p.Drapes)
	e.laces = cloneLaces(p.Laces)
	e.guides = slices.Clone(p.Guides)
	e.paint = clonePaint(p.Paint)
	for _, k := range clothing.MaterialKinds {
		e.materialIndex(clothing.DefaultMaterial(k))
	}
	for i := range p.Pieces {
		pc := p.Pieces[i]
		pc.TriMat = slices.Clone(pc.TriMat)
		pc.EvenMaterials() // files from before materials went by region
		o, err := clothing.PieceOutline(&pc)
		if err != nil {
			return fmt.Errorf("piece %d: %w", i, err)
		}
		o = simplify(o)
		o.Edge = meanEdge(&pc)
		if clothing.PolygonArea(o.Poly) < 0 {
			o = o.Reversed()
		}
		ep := &edPiece{id: e.nextID, out: o, pc: &pc}
		if len(pc.TriMat) > 0 {
			ep.mat = pc.TriMat[0]
		}
		e.nextID++
		e.pieces = append(e.pieces, ep)
	}
	e.checkOverlaps()
	return nil
}

// meanEdge is the mean triangle edge length of a piece, clamped to the
// editor's range.
func meanEdge(pc *clothing.Piece) float64 {
	sum, n := 0.0, 0
	for _, t := range pc.Tris {
		for k := range 3 {
			sum += dist2(pc.UV[t[k]], pc.UV[t[(k+1)%3]])
			n++
		}
	}
	if n == 0 {
		return clothing.DefaultEdge
	}
	return min(max(sum/float64(n), minEdge), maxEdge)
}

// setSurface switches the skin that snapping and mirroring use.
func (e *editor) setSurface(s *clothing.Surface) {
	e.surf = s
	e.borders, e.borderPts = nil, nil
	e.loops, e.gbody, e.gcurves = nil, nil, nil // the viewer gives the new skin's body
	seen := map[int32]bool{}
	pt := func(i int32) {
		if !seen[i] {
			seen[i] = true
			e.borderPts = append(e.borderPts, s.UVs[i])
		}
	}
	for _, sm := range s.Seams {
		n := len(e.borders)
		e.borders = append(e.borders,
			borderSeg{a: s.UVs[sm.A[0]], b: s.UVs[sm.A[1]], partner: n + 1},
			borderSeg{a: s.UVs[sm.B[0]], b: s.UVs[sm.B[1]], partner: n})
		for _, i := range append(sm.A[:], sm.B[:]...) {
			pt(i)
		}
	}
	for _, o := range s.Open {
		e.borders = append(e.borders, borderSeg{a: s.UVs[o[0]], b: s.UVs[o[1]], partner: -1})
		pt(o[0])
		pt(o[1])
	}
	e.redraw = true
}

// pattern is the garment as authored, for conforming and saving: with
// only the materials its triangles use, and the trims its edges use.
func (e *editor) pattern() *clothing.Pattern {
	p := &clothing.Pattern{Name: e.name, Skin: e.surf.Name, Guides: slices.Clone(e.guides), Paint: clonePaint(e.paint)}
	remap := make([]int, len(e.materials))
	for i := range remap {
		remap[i] = -1
	}
	trimRemap := make([]int, len(e.trims))
	for i := range trimRemap {
		trimRemap[i] = -1
	}
	gatherRemap := make([]int, len(e.gathers))
	for i := range gatherRemap {
		gatherRemap[i] = -1
	}
	material := func(m uint16) uint16 {
		if remap[m] < 0 {
			remap[m] = len(p.Materials)
			p.Materials = append(p.Materials, e.materials[m])
		}
		return uint16(remap[m])
	}
	trim := func(t uint16) uint16 {
		if trimRemap[t] < 0 {
			trimRemap[t] = len(p.Trims)
			p.Trims = append(p.Trims, e.trims[t])
		}
		return uint16(trimRemap[t])
	}
	gather := func(g uint16) uint16 {
		if gatherRemap[g] < 0 {
			gatherRemap[g] = len(p.Gathers)
			p.Gathers = append(p.Gathers, e.gathers[g])
		}
		return uint16(gatherRemap[g])
	}
	drapeRemap := make([]int, len(e.drapes))
	for i := range drapeRemap {
		drapeRemap[i] = -1
	}
	for i, ep := range e.bodyPieces() {
		pc := *ep.clone().pc
		if pc.Name == "" {
			pc.Name = fmt.Sprintf("piece %d", i+1)
		}
		for ti, m := range pc.TriMat {
			pc.TriMat[ti] = material(m)
		}
		for k, te := range pc.Trimmed {
			pc.Trimmed[k].Trim = trim(te.Trim)
		}
		for k, ge := range pc.Gathered {
			pc.Gathered[k].Gather = gather(ge.Gather)
		}
		for k, de := range pc.Draped {
			if drapeRemap[de.Drape] < 0 {
				d := e.drapes[de.Drape]
				d.Material = material(d.Material)
				d.Panel = panelPattern(d.Panel, material, trim)
				if d.Gather > 0 {
					d.Gather = gather(d.Gather-1) + 1
				}
				drapeRemap[de.Drape] = len(p.Drapes)
				p.Drapes = append(p.Drapes, d)
			}
			pc.Draped[k].Drape = uint16(drapeRemap[de.Drape])
		}
		p.Pieces = append(p.Pieces, pc)
	}
	p.Laces = e.liveLaces()
	return p
}

// materialIndex returns m's index in e.materials, adding it if it is
// new.
func (e *editor) materialIndex(m clothing.Material) uint16 {
	if i := slices.Index(e.materials, m); i >= 0 {
		return uint16(i)
	}
	e.materials = append(e.materials, m)
	return uint16(len(e.materials) - 1)
}

// materialName names material i: its kind, and its colour if it is not
// the kind's usual one.
func (e *editor) materialName(i uint16) string {
	m := e.materials[i]
	name := materialLabel(m.Kind)
	if m != clothing.DefaultMaterial(m.Kind) {
		name += " " + imui.Hex(toSRGB(m.Color))
	}
	return name
}

// withKind is material i as kind: in kind's usual colour if i is in its
// own kind's usual colour, otherwise keeping its colour.
func (e *editor) withKind(i uint16, kind string) uint16 {
	m := e.materials[i]
	if m == clothing.DefaultMaterial(m.Kind) {
		return e.materialIndex(clothing.DefaultMaterial(kind))
	}
	return e.materialIndex(clothing.Material{Kind: kind, Color: m.Color})
}

// nextKind is the kind after kind in the editor's order.
func nextKind(kind string) string {
	ks := clothing.MaterialKinds
	return ks[(slices.Index(ks, kind)+1)%len(ks)]
}

// save writes the garment to its file.
func (e *editor) save() error {
	p := e.pattern()
	if err := p.Validate(); err != nil {
		return err
	}
	if err := clothing.SaveGarment(e.path, p); err != nil {
		return err
	}
	e.modified = false
	e.msg = fmt.Sprintf("saved %s", e.path)
	return nil
}

// piece returns the piece with an id, or nil.
func (e *editor) piece(id int) *edPiece {
	for _, p := range e.pieces {
		if p.id == id {
			return p
		}
	}
	return nil
}

// snapshot captures the state for undo.
func (e *editor) snapshot() *edSnapshot {
	s := &edSnapshot{nextID: e.nextID, guides: slices.Clone(e.guides), paint: clonePaint(e.paint), materials: slices.Clone(e.materials), trims: slices.Clone(e.trims), gathers: slices.Clone(e.gathers), drapes: slices.Clone(e.drapes), laces: cloneLaces(e.laces)}
	for _, p := range e.bodyPieces() {
		s.pieces = append(s.pieces, p.clone())
	}
	return s
}

func (e *editor) restore(s *edSnapshot) {
	var body []*edPiece
	for _, p := range s.pieces {
		body = append(body, p.clone())
	}
	e.nextID = s.nextID
	e.materials = slices.Clone(s.materials)
	e.trims = slices.Clone(s.trims)
	e.gathers = slices.Clone(s.gathers)
	e.drapes = slices.Clone(s.drapes)
	if e.panel != nil {
		e.restorePanel(body)
	} else {
		e.pieces = body
	}
	e.laces = cloneLaces(s.laces)
	e.colorEdit, e.trimEdit, e.laceEdit, e.gatherEdit, e.drapeEdit = -1, -1, -1, -1, -1
	if e.laceSel >= len(e.laces) || e.laceDrawing && len(e.laces[e.laceSel].Eyelets) == 0 {
		e.laceSel, e.laceDrawing = -1, false
	}
	e.partners = nil
	e.guides = slices.Clone(s.guides)
	e.paint = clonePaint(s.paint)
	e.paintGen++
	e.gsel = slices.DeleteFunc(e.gsel, func(i int) bool { return i >= len(e.guides) })
	e.guidesChanged()
	if e.piece(e.sel) == nil {
		e.sel = 0
	}
}

// pushUndo records s, the state before an edit.
func (e *editor) pushUndo(s *edSnapshot) {
	e.pushes++
	e.undo = append(e.undo, s)
	if len(e.undo) > maxUndo {
		e.undo = e.undo[1:]
	}
	e.redo = nil
}

// commit ends an edit: the garment is due to be conformed again.
func (e *editor) commit() {
	e.syncPanel()
	e.checkOverlaps()
	e.modified, e.changed, e.redraw = true, true, true
	e.paintGen++ // body-paint pieces
}

func (e *editor) undoEdit() {
	if len(e.undo) == 0 {
		e.msg = "nothing to undo"
		return
	}
	e.redo = append(e.redo, e.snapshot())
	e.restore(e.undo[len(e.undo)-1])
	e.undo = e.undo[:len(e.undo)-1]
	e.msg = "undone"
	e.commit()
}

func (e *editor) redoEdit() {
	if len(e.redo) == 0 {
		e.msg = "nothing to redo"
		return
	}
	e.undo = append(e.undo, e.snapshot())
	e.restore(e.redo[len(e.redo)-1])
	e.redo = e.redo[:len(e.redo)-1]
	e.msg = "redone"
	e.commit()
}

// remesh meshes a piece's outline again, keeping its triangle attributes.
func (e *editor) remesh(p *edPiece) error {
	pc, err := p.out.Mesh(p.pc, p.mat)
	if err != nil {
		return err
	}
	p.pc = pc
	e.partners = nil
	return nil
}

// remeshAll meshes changed pieces again and brings their twins into step.
func (e *editor) remeshAll(changed []*edPiece) error {
	for _, p := range changed {
		if err := e.remesh(p); err != nil {
			return err
		}
	}
	return e.syncTwins(changed)
}

// syncTwins brings the twins of changed pieces into step. A piece whose
// twin changed too is left as it is.
func (e *editor) syncTwins(changed []*edPiece) error {
	var done []int
	for _, p := range changed {
		if p.twin == 0 || slices.Contains(done, p.twin) {
			continue
		}
		if err := e.syncTwin(p); err != nil {
			return err
		}
		done = append(done, p.id)
	}
	return nil
}

// syncTwin makes p's twin its mirror image again.
func (e *editor) syncTwin(p *edPiece) error {
	t := e.piece(p.twin)
	if t == nil {
		p.twin = 0
		return nil
	}
	o, err := e.surf.MirrorOutline(p.out)
	if err != nil {
		return err
	}
	t.out, t.mat = o, p.mat
	return e.remesh(t)
}

// --- Tools ---

func (e *editor) setTool(t edTool) {
	if e.panel != nil && !slices.Contains(panelTools, t) {
		e.msg = "on a drape's panel: the edit, material, slit, stitch, trim and decoration tools; U goes back to the body"
		e.redraw = true
		return
	}
	if e.tool == toolSlit && t != toolSlit {
		e.trace = nil
	}
	if e.tool == toolPiece && t != toolPiece && len(e.draft) > 0 {
		e.draft = nil
		e.msg = "piece abandoned"
	}
	if e.laceDrawing && t != toolLace {
		e.finishLace()
	}
	if e.decorDrag != nil {
		e.restore(e.dragFrom)
		e.decorDrag, e.dragFrom = nil, nil
	}
	if e.gdrag >= 0 {
		e.restore(e.dragFrom)
		e.gdrag, e.dragFrom = -1, nil
	}
	if e.painting != nil {
		e.painting = nil
		e.pushUndo(e.dragFrom)
		e.dragFrom = nil
		e.paintCommit()
	}
	e.tool, e.drag, e.stroke, e.trace = t, nil, false, nil
	e.redraw = true
}

// cycleMaterial picks the next kind of material; in the edit tool it
// also gives it to the whole selected piece.
func (e *editor) cycleMaterial() {
	e.mat = e.withKind(e.mat, nextKind(e.materials[e.mat].Kind))
	e.msg = "material " + e.materialName(e.mat)
	if p := e.piece(e.sel); p != nil && e.tool == toolEdit {
		before := e.snapshot()
		p.mat = e.mat
		for i := range p.pc.TriMat {
			p.pc.TriMat[i] = e.mat
		}
		if t := e.piece(p.twin); t != nil {
			t.mat = e.mat
			for i := range t.pc.TriMat {
				t.pc.TriMat[i] = e.mat
			}
		}
		e.pushUndo(before)
		e.commit()
		e.msg = fmt.Sprintf("piece %d is %s", p.id, e.materialName(e.mat))
	}
	e.redraw = true
}

func (e *editor) scaleEdge(f float64) { e.setEdge(e.edge * f) }

// setEdge sets the triangle size of new pieces and, in the edit tool, of
// the selected piece.
func (e *editor) setEdge(x float64) {
	e.edge = min(max(x, minEdge), maxEdge)
	e.msg = fmt.Sprintf("triangle size %.1f cm", e.edge/uvPerMeter*100)
	if p := e.piece(e.sel); p != nil && e.tool == toolEdit {
		before := e.snapshot()
		p.out.Edge = e.edge
		if err := e.remeshAll([]*edPiece{p}); err != nil {
			e.restore(before)
			e.msg = err.Error()
			return
		}
		e.pushUndo(before)
		e.commit()
	}
	e.redraw = true
}

func (e *editor) scaleBrush(f float64) {
	e.brush = min(max(e.brush*f, minBrush), maxBrush)
	e.msg = fmt.Sprintf("brush radius %.1f cm", e.brush/uvPerMeter*100)
	e.redraw = true
}

func (e *editor) toggleSingle() {
	e.single = !e.single
	if e.single {
		e.msg = "the relax brush paints single triangles"
	} else {
		e.msg = "the relax brush paints a disc"
	}
	e.redraw = true
}

func (e *editor) toggleMirror() {
	if e.panel != nil {
		e.msg = "no mirror mode on a drape's panel"
		e.redraw = true
		return
	}
	e.mirror = !e.mirror
	e.msg = "mirror mode " + onOff(e.mirror)
	e.redraw = true
}

// pointer handles the pointer for the current tool.
func (e *editor) pointer(p edPointer) {
	prevOK, prev, prevCtrl := e.hoverOK, e.rawHover, e.hoverCtrl
	if e.panel != nil {
		p.uv = e.clampPanel(p.uv)
	}
	e.hoverOK, e.rawHover, e.hoverCtrl = p.ok, p.uv, p.ctrl
	if p.ok {
		var skip []dragRef
		if e.drag != nil {
			skip = e.drag
		}
		e.hover, e.hoverKind = p.uv, ""
		if !p.alt && e.tool != toolRelax && e.tool != toolDecor && e.tool != toolGuide && e.tool != toolPaint && e.tool != toolLace {
			e.hover, e.hoverKind = e.snap(p.uv, skip)
		}
		e.partner, e.partnerOK = e.partnerOf(e.hover)
	}
	if prevOK != e.hoverOK || prev != e.rawHover || prevCtrl != e.hoverCtrl {
		e.redraw = true
	}
	switch e.tool {
	case toolPiece:
		e.pieceTool(p)
	case toolEdit:
		e.editTool(p)
	case toolRelax:
		e.brushTool(p)
	case toolMaterial:
		e.materialTool(p)
	case toolStitch:
		e.stitchTool(p)
	case toolDecor:
		e.decorTool(p)
	case toolGuide:
		e.guideTool(p)
	case toolPaint:
		e.paintTool(p)
	case toolTrim:
		e.trimTool(p)
	case toolLace:
		e.laceTool(p)
	case toolGather:
		e.gatherTool(p)
	case toolDrape:
		e.drapeTool(p)
	case toolSlit:
		e.slitTool(p)
	}
}

func (e *editor) pieceTool(p edPointer) {
	if !p.ok || !p.leftPressed {
		return
	}
	r := snapPx / e.scale
	if len(e.draft) >= 3 && dist2(e.hover, e.draft[0]) <= r {
		e.closeDraft()
		return
	}
	if len(e.draft) > 0 && dist2(e.hover, e.draft[len(e.draft)-1]) < sameUV {
		return
	}
	e.draft = append(e.draft, e.hover)
	e.redraw = true
}

// closeDraft makes the drawn polygon a piece (and its twin, in mirror
// mode).
func (e *editor) closeDraft() {
	if len(e.draft) < 3 {
		e.msg = "a piece needs 3 points"
		return
	}
	o := clothing.Outline{Poly: e.draft, Stitched: make([]bool, len(e.draft)), Bare: make([]bool, len(e.draft)), Edge: e.edge}
	if err := o.Check(); err != nil {
		e.msg = "can't close: " + err.Error()
		return
	}
	before := e.snapshot()
	p, err := e.newPiece(o)
	if err != nil {
		e.msg = err.Error()
		return
	}
	if e.mirror {
		if err := e.addTwin(p); err != nil {
			e.restore(before)
			e.msg = err.Error()
			return
		}
	}
	e.draft = nil
	e.sel = p.id
	e.pushUndo(before)
	e.commit()
	e.msg = fmt.Sprintf("piece %d: %d triangles", p.id, len(p.pc.Tris))
}

func (e *editor) newPiece(o clothing.Outline) (*edPiece, error) {
	if clothing.PolygonArea(o.Poly) < 0 {
		o = o.Reversed()
	}
	p := &edPiece{id: e.nextID, out: o, mat: e.mat}
	if err := e.remesh(p); err != nil {
		return nil, err
	}
	e.nextID++
	e.pieces = append(e.pieces, p)
	return p, nil
}

// addTwin adds p's mirror image, kept in step with it.
func (e *editor) addTwin(p *edPiece) error {
	o, err := e.surf.MirrorOutline(p.out)
	if err != nil {
		return err
	}
	if outlinesOverlap(p.out.Poly, o.Poly) {
		return errors.New("the piece crosses the centre line: it is its own mirror")
	}
	t, err := e.newPiece(o)
	if err != nil {
		return err
	}
	t.mat = p.mat
	// Each region takes the material of p's at its mirror image.
	for ti := range t.pc.Tris {
		t.pc.TriMat[ti] = p.mat
		if q, ok := e.surf.MirrorUV(triCentroid(t.pc, ti)); ok {
			if pt := triAt(p.pc, q); pt >= 0 {
				t.pc.TriMat[ti] = p.pc.TriMat[pt]
			}
		}
	}
	t.pc.EvenMaterials()
	for i := range t.pc.Decor {
		t.pc.Decor[i].UV, _ = e.surf.MirrorUV(t.pc.Decor[i].UV)
	}
	p.twin, t.twin = t.id, p.id
	return nil
}

// mirrorSelected gives the selected piece a mirrored twin.
func (e *editor) mirrorSelected() {
	p := e.piece(e.sel)
	if p == nil {
		e.msg = "select a piece to mirror"
		return
	}
	if e.piece(p.twin) != nil {
		e.msg = "the piece already has a mirror"
		return
	}
	before := e.snapshot()
	if err := e.addTwin(p); err != nil {
		e.restore(before)
		e.msg = err.Error()
		return
	}
	t := e.piece(p.twin)
	t.pc.Decor = nil
	for _, d := range p.pc.Decor {
		if q, ok := e.surf.MirrorUV(d.UV); ok {
			d.UV = q
			t.pc.Decor = append(t.pc.Decor, d)
		}
	}
	for i, r := range p.pc.Relax {
		if !r {
			continue
		}
		c := triCentroid(p.pc, i)
		if q, ok := e.surf.MirrorUV(c); ok {
			setTrisNear(t.pc, q, 1e-9, func(ti int) { t.pc.Relax[ti] = true })
		}
	}
	e.pushUndo(before)
	e.commit()
	e.msg = fmt.Sprintf("piece %d mirrored as piece %d", p.id, t.id)
}

func (e *editor) editTool(p edPointer) {
	r := snapPx / e.scale
	switch {
	case p.ok && p.leftPressed && len(e.trace) > 0:
		e.traceClick()
	case p.ok && p.rightPressed && len(e.trace) > 0:
		e.finishTrace(false)
	case len(e.trace) > 0:
		e.redraw = true // the path follows the pointer
	case p.ok && p.leftPressed && p.ctrl:
		e.startTrace()
	case p.ok && p.leftPressed:
		if refs := e.pointsAt(p.uv, r); refs != nil {
			e.drag, e.dragFrom = refs, e.snapshot()
			if !slices.ContainsFunc(refs, func(d dragRef) bool { return d.id == e.sel }) {
				e.sel = refs[0].id
			}
		} else if id := e.pieceAt(p.uv); id != 0 {
			e.sel = id
		} else {
			e.sel = 0
		}
		e.redraw = true
	case e.drag != nil && p.left && p.ok:
		e.moveDrag(e.hover)
	case e.drag != nil && !p.left:
		e.endDrag()
	}
}

// pointsAt finds the outline point nearest uv within r, preferring the
// selected piece, and every point at the same place.
func (e *editor) pointsAt(uv [2]float64, r float64) []dragRef {
	best, bd := dragRef{}, math.Inf(1)
	for _, p := range e.pieces {
		p.eachPoint(func(r dragRef, q [2]float64) {
			d := dist2(q, uv)
			if p.id == e.sel {
				d *= 0.5
			}
			if d < bd {
				best, bd = r, d
			}
		})
	}
	if bd > r {
		return nil
	}
	at := *e.piece(best.id).pt(best)
	refs := []dragRef{best}
	for _, p := range e.pieces {
		p.eachPoint(func(r dragRef, q [2]float64) {
			if r != best && dist2(q, at) < sameUV {
				refs = append(refs, r)
			}
		})
	}
	// A twin follows its piece (syncTwin), so it is not dragged itself:
	// its points are renumbered each time it is made again.
	var out []dragRef
	for _, r := range refs {
		tw := e.piece(r.id).twin
		if tw == 0 || !slices.ContainsFunc(out, func(o dragRef) bool { return o.id == tw }) {
			out = append(out, r)
		}
	}
	return out
}

// pieceAt is the id of the piece under uv, or 0. Later pieces are on top.
func (e *editor) pieceAt(uv [2]float64) int {
	for i := len(e.pieces) - 1; i >= 0; i-- {
		if insidePoly(e.pieces[i].out.Poly, uv) {
			return e.pieces[i].id
		}
	}
	return 0
}

func (e *editor) moveDrag(to [2]float64) {
	moved := false
	for _, d := range e.drag {
		if q := e.piece(d.id).pt(d); *q != to {
			*q = to
			moved = true
		}
	}
	if !moved {
		return
	}
	// Remesh what is valid as it moves; endDrag checks the rest.
	for _, p := range e.dragPieces() {
		if p.out.Check() == nil && e.remesh(p) == nil {
			e.syncTwins([]*edPiece{p}) //nolint:errcheck // endDrag checks
		}
	}
	e.partners = nil
	e.redraw = true
}

// dragPieces are the pieces the drag moves.
func (e *editor) dragPieces() []*edPiece {
	var out []*edPiece
	for _, d := range e.drag {
		if p := e.piece(d.id); !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

func (e *editor) endDrag() {
	from := e.dragFrom
	pieces := e.dragPieces()
	e.drag, e.dragFrom = nil, nil
	if from == nil {
		return
	}
	var err error
	for _, p := range pieces {
		if err = p.out.Check(); err != nil {
			break
		}
		if err = e.remesh(p); err != nil {
			break
		}
	}
	if err == nil {
		err = e.syncTwins(pieces)
	}
	if err != nil {
		e.restore(from)
		e.msg = "move undone: " + err.Error()
		e.redraw = true
		return
	}
	if !e.sameOutlines(from) {
		e.pushUndo(from)
		e.commit()
		e.msg = "moved"
	}
}

// sameOutlines reports whether every outline is as in s.
func (e *editor) sameOutlines(s *edSnapshot) bool {
	if len(s.pieces) != len(e.pieces) {
		return false
	}
	for i, p := range e.pieces {
		o := s.pieces[i].out
		if !slices.Equal(p.out.Poly, o.Poly) || len(p.out.Lines) != len(o.Lines) {
			return false
		}
		for l, ln := range p.out.Lines {
			if !slices.Equal(ln.Pts, o.Lines[l].Pts) {
				return false
			}
		}
	}
	return true
}

// splitEdgeAt adds an outline point on the edge nearest uv, in every piece
// with an edge there (so pieces sharing an edge stay joined).
func (e *editor) splitEdgeAt(uv [2]float64) {
	r := snapPx / e.scale
	_, _, at, d := e.nearestEdge(uv)
	if d > r {
		e.msg = "Ctrl+click on a piece's edge to add a point"
		return
	}
	before := e.snapshot()
	var changed []*edPiece
	for _, p := range e.pieces {
		poly := p.out.Poly
		for i := range poly {
			a, b := poly[i], poly[(i+1)%len(poly)]
			if segDist2(a, b, at) < sameUV && dist2(a, at) > sameUV && dist2(b, at) > sameUV {
				insertPoint(&p.out, i, at)
				changed = append(changed, p)
				break
			}
		}
	}
	if err := e.remeshAll(changed); err != nil {
		e.restore(before)
		e.msg = err.Error()
		return
	}
	e.pushUndo(before)
	e.commit()
	e.msg = fmt.Sprintf("point added to %d pieces", len(changed))
}

// nearestEdge finds the outline edge nearest uv: its piece, its index,
// the nearest point on it and the distance.
func (e *editor) nearestEdge(uv [2]float64) (id, edge int, at [2]float64, d float64) {
	d = math.Inf(1)
	for _, p := range e.pieces {
		poly := p.out.Poly
		for i := range poly {
			a, b := poly[i], poly[(i+1)%len(poly)]
			q := closestOnSeg(a, b, uv)
			if dd := dist2(q, uv); dd < d || (p.id == e.sel && dd <= d) {
				id, edge, at, d = p.id, i, q, dd
			}
		}
	}
	return
}

// deleteAtHover removes the hovered point of the selected piece, or the
// selected piece.
func (e *editor) deleteAtHover() {
	p := e.piece(e.sel)
	if p == nil {
		e.msg = "nothing selected"
		return
	}
	before := e.snapshot()
	r := snapPx / e.scale
	if e.hoverOK {
		for l, ln := range p.out.Lines {
			for i, q := range ln.Pts {
				if dist2(q, e.hover) > r {
					continue
				}
				if ln = ln.Clone(); len(ln.Pts) <= 2 {
					p.out.Lines = slices.Delete(p.out.Lines, l, l+1)
					e.msg = "line removed"
				} else {
					deleteLinePoint(&ln, i)
					p.out.Lines[l] = ln
					e.msg = "line point removed"
				}
				if err := p.out.Check(); err != nil {
					e.restore(before)
					e.msg = "can't remove the point: " + err.Error()
					return
				}
				if err := e.remeshAll([]*edPiece{p}); err != nil {
					e.restore(before)
					e.msg = err.Error()
					return
				}
				e.pushUndo(before)
				e.commit()
				return
			}
		}
		for i, q := range p.out.Poly {
			if dist2(q, e.hover) <= r {
				if len(p.out.Poly) <= 3 {
					break // delete the piece instead
				}
				deletePoint(&p.out, i)
				if err := p.out.Check(); err != nil {
					e.restore(before)
					e.msg = "can't remove the point: " + err.Error()
					return
				}
				if err := e.remeshAll([]*edPiece{p}); err != nil {
					e.restore(before)
					e.msg = err.Error()
					return
				}
				e.pushUndo(before)
				e.commit()
				e.msg = "point removed"
				return
			}
		}
	}
	if e.panel != nil {
		// A panel can't go: it starts again as the whole rectangle.
		e.drapes[e.panel.drape].Panel = nil
		e.restorePanel(e.panel.body)
		e.pushUndo(before)
		e.commit()
		e.msg = "the panel is whole again"
		return
	}
	e.pieces = slices.DeleteFunc(e.pieces, func(q *edPiece) bool { return q.id == p.id })
	if t := e.piece(p.twin); t != nil {
		t.twin = 0
	}
	e.sel = 0
	e.pushUndo(before)
	e.commit()
	e.msg = fmt.Sprintf("piece %d deleted", p.id)
}

func (e *editor) brushTool(p edPointer) {
	if p.ok && (p.leftPressed || p.rightPressed) && !e.stroke {
		e.stroke, e.dragFrom = true, e.snapshot()
	}
	if e.stroke && p.ok && (p.left || p.right) {
		e.dab(p.uv, p.left)
		if e.mirror {
			if q, ok := e.surf.MirrorUV(p.uv); ok {
				e.dab(q, p.left)
			}
		}
	}
	if e.stroke && !p.left && !p.right {
		e.stroke = false
		from := e.dragFrom
		e.dragFrom = nil
		if from != nil && !e.sameAttrs(from) {
			e.pushUndo(from)
			e.commit()
		}
	}
}

// dab applies the relax brush at uv: on sets relax, off clears it.
func (e *editor) dab(uv [2]float64, on bool) {
	for _, p := range e.pieces {
		near := func(fn func(ti int)) { setTrisNear(p.pc, uv, e.brush, fn) }
		if e.single {
			near = func(fn func(ti int)) {
				if ti := triAt(p.pc, uv); ti >= 0 {
					fn(ti)
				}
			}
		}
		near(func(ti int) {
			if p.pc.Relax[ti] != on {
				p.pc.Relax[ti] = on
				e.redraw = true
			}
		})
	}
}

// sameAttrs reports whether every relax flag is as in s.
func (e *editor) sameAttrs(s *edSnapshot) bool {
	for i, p := range e.pieces {
		if !slices.Equal(p.pc.Relax, s.pieces[i].pc.Relax) {
			return false
		}
	}
	return true
}

// stitchTool: a click on an edge steps the stitching of it and the edges
// running on from it (Ctrl+click: of it alone); a drag from one point of a
// piece's outline to another sews a seam across the piece.
func (e *editor) stitchTool(p edPointer) {
	switch {
	case p.ok && p.leftPressed:
		e.sewing, e.sewFrom, e.sewDown, e.sewSingle = true, e.hover, p.uv, p.ctrl
	case e.sewing && (p.leftReleased || !p.left):
		e.sewing = false
		e.redraw = true
		to := e.hover
		if !p.ok || dist2(to, e.sewFrom) <= snapPx/e.scale {
			e.toggleStitch(e.sewDown, e.sewSingle)
			return
		}
		e.sew(e.sewFrom, to)
	case e.sewing:
		e.redraw = true
	}
}

// edgeRef is an outline edge: edge k of piece q.
type edgeRef struct {
	q *edPiece
	k int
}

// cornerTurn is the turn between edges, in radians, at which a run of
// them (stitchTarget) ends. Along a guide's curve the edges turn a few
// degrees; at a band's corners, near 90.
const cornerTurn = 30 * math.Pi / 180

// turn is the angle between ab and bc.
func turn(a, b, c [2]float64) float64 {
	d1, d2 := sub2(b, a), sub2(c, b)
	return math.Abs(math.Atan2(d1[0]*d2[1]-d1[1]*d2[0], d1[0]*d2[0]+d1[1]*d2[1]))
}

// stitchTarget is what a click in the stitch tool changes: a run of edges
// of q's outline, or of segments of one of its lines, that stitch as one.
type stitchTarget struct {
	q    *edPiece
	line int   // the line, or -1 for the outline
	k    int   // the edge or segment clicked
	run  []int // the edges or segments changed, k among them
}

// stitchTargetAt finds what a click at uv stitches: the outline edge or
// line segment nearest uv, and the edges or segments that run on from it
// without a corner (or, on the outline, without a change in the pieces
// sharing the edge), unless single. An outline edge is taken on the side
// of the piece under uv, if that piece has it.
func (e *editor) stitchTargetAt(uv [2]float64, single bool) (stitchTarget, bool) {
	r := snapPx / e.scale
	id, i, _, d := e.nearestEdge(uv)
	if lp, l, li, ld := e.nearestLine(uv); ld <= r && ld < d {
		t := stitchTarget{q: lp, line: l, k: li, run: []int{li}}
		if !single {
			t.run = lineRun(lp.out.Lines[l].Pts, li)
		}
		return t, true
	}
	if d > r {
		return stitchTarget{}, false
	}
	t := stitchTarget{q: e.piece(id), line: -1, k: i}
	if at := e.pieceAt(uv); at != id {
		for _, s := range e.sharers(t.q, i) {
			if s.q.id == at {
				t.q, t.k = s.q, s.k
			}
		}
	}
	t.run = []int{t.k}
	if !single {
		t.run = e.outlineRun(t.q, t.k)
	}
	return t, true
}

// segs returns t's edges or segments, for drawing.
func (t stitchTarget) segs() [][2][2]float64 {
	var out [][2][2]float64
	for _, k := range t.run {
		if t.line >= 0 {
			pts := t.q.out.Lines[t.line].Pts
			out = append(out, [2][2]float64{pts[k], pts[k+1]})
			continue
		}
		poly := t.q.out.Poly
		out = append(out, [2][2]float64{poly[k], poly[(k+1)%len(poly)]})
	}
	return out
}

// sharers returns the other pieces' outline edges that are edge k of q.
func (e *editor) sharers(q *edPiece, k int) []edgeRef {
	poly := q.out.Poly
	a, b := poly[k], poly[(k+1)%len(poly)]
	var refs []edgeRef
	for _, o := range e.pieces {
		if o == q {
			continue
		}
		op := o.out.Poly
		for j := range op {
			c, d := op[j], op[(j+1)%len(op)]
			if (dist2(a, c) < sameUV && dist2(b, d) < sameUV) || (dist2(a, d) < sameUV && dist2(b, c) < sameUV) {
				refs = append(refs, edgeRef{o, j})
			}
		}
	}
	return refs
}

// outlineRun returns the edges of q's outline that run on from edge k in
// both directions with no corner between them and shared with the same
// pieces as k.
func (e *editor) outlineRun(q *edPiece, k int) []int {
	poly := q.out.Poly
	n := len(poly)
	sharedWith := func(j int) []int {
		var ids []int
		for _, s := range e.sharers(q, j) {
			ids = append(ids, s.q.id)
		}
		slices.Sort(ids)
		return ids
	}
	with := sharedWith(k)
	// joins reports whether edge j+1 continues edge j.
	joins := func(j int) bool {
		next := (j + 1) % n
		return turn(poly[j], poly[next], poly[(next+1)%n]) < cornerTurn && slices.Equal(sharedWith(next), with)
	}
	run := []int{k}
	for j := k; len(run) < n && joins(j); j = (j + 1) % n {
		run = append(run, (j+1)%n)
	}
	for j := k; len(run) < n && joins((j+n-1)%n); j = (j + n - 1) % n {
		run = append(run, (j+n-1)%n)
	}
	return run
}

// lineRun returns the segments of the polyline pts that run on from
// segment k with no corner between them.
func lineRun(pts [][2]float64, k int) []int {
	run := []int{k}
	for j := k + 1; j+1 < len(pts) && turn(pts[j-1], pts[j], pts[j+1]) < cornerTurn; j++ {
		run = append(run, j)
	}
	for j := k - 1; j >= 0 && turn(pts[j], pts[j+1], pts[j+2]) < cornerTurn; j-- {
		run = append(run, j)
	}
	return run
}

// stitchStep is a stitching state, which a click steps to the next.
type stitchStep int

const (
	stitchOff stitchStep = iota
	stitchBoth
	stitchThis  // thread on the clicked side only
	stitchOther // on the other side only
)

func (s stitchStep) next(shared bool) stitchStep {
	if !shared && s == stitchBoth {
		return stitchOff
	}
	return (s + 1) % 4
}

// toggleStitch steps the stitching of what a click at uv stitches
// (stitchTargetAt). A border edge is stitched or not. A seam between two
// pieces, or a line, goes from unstitched to thread on both sides, then on
// the side clicked only, then on the other side only, then unstitched
// again. The run takes the clicked edge's next state, all of it.
func (e *editor) toggleStitch(uv [2]float64, single bool) {
	t, ok := e.stitchTargetAt(uv, single)
	if !ok {
		e.msg = "click on a piece's edge or line to stitch it"
		return
	}
	if t.line >= 0 {
		e.toggleLineStitch(t, uv)
		return
	}
	before := e.snapshot()
	o := t.q.out
	// The clicked edge's state.
	others := e.sharers(t.q, t.k)
	bareOther := false
	for _, r := range others {
		bareOther = bareOther || r.q.out.BareAt(r.k)
	}
	cur := stitchOff
	switch {
	case !o.Stitched[t.k]:
	case len(others) == 0 || (!o.BareAt(t.k) && !bareOther):
		cur = stitchBoth
	case !o.BareAt(t.k):
		cur = stitchThis
	default:
		cur = stitchOther
	}
	step := cur.next(len(others) > 0)

	set := func(r edgeRef, stitched, bare bool) {
		if r.q.out.Bare == nil {
			r.q.out.Bare = make([]bool, len(r.q.out.Poly))
		}
		r.q.out.Stitched[r.k], r.q.out.Bare[r.k] = stitched, bare
	}
	changed := []*edPiece{t.q}
	for _, k := range t.run {
		this := edgeRef{t.q, k}
		set(this, step != stitchOff, step == stitchOther)
		for _, r := range e.sharers(t.q, k) {
			set(r, step != stitchOff, step == stitchThis)
			if !slices.Contains(changed, r.q) {
				changed = append(changed, r.q)
			}
		}
	}
	switch {
	case step == stitchOff:
		e.msg = "stitch removed"
	case len(others) == 0:
		e.msg = "edge stitched"
	case step == stitchBoth:
		e.msg = "seam stitched: thread on both sides"
	case step == stitchThis:
		e.msg = "seam: thread on this side only"
	default:
		e.msg = "seam: thread on the other side only"
	}
	if len(t.run) > 1 {
		e.msg += fmt.Sprintf(" (%d edges)", len(t.run))
	}
	if err := e.remeshAll(changed); err != nil {
		e.restore(before)
		e.msg = err.Error()
		return
	}
	e.pushUndo(before)
	e.commit()
}

// sew splits the piece the line from a to b crosses along it, into two
// pieces joined by a stitched seam. Its ends become outline points: an
// end on an edge adds a point there, to every piece sharing the edge. In
// a mirrored pair, the twin is split the same way.
func (e *editor) sew(a, b [2]float64) {
	id := e.pieceAt(lerp2v(a, b, 0.5))
	if id == 0 {
		e.msg = "drag across a piece, from one point of its outline to another"
		return
	}
	before := e.snapshot()
	fail := func(msg string) {
		e.restore(before)
		e.msg = "can't sew: " + msg
	}
	p := e.piece(id)
	r := snapPx / e.scale
	var changed []*edPiece
	ends := [2][2]float64{a, b}
	for k, x := range ends {
		at, added, ok := e.outlinePoint(p, x, r)
		if !ok {
			fail("start and end the seam on the piece's outline")
			return
		}
		ends[k] = at
		for _, q := range added {
			if !slices.Contains(changed, q) {
				changed = append(changed, q)
			}
		}
	}
	if err := e.remeshAll(changed); err != nil {
		fail(err.Error())
		return
	}
	q, err := e.splitAt(p, ends)
	if err != nil {
		fail(err.Error())
		return
	}
	if t := e.piece(p.twin); t != nil {
		var mends [2][2]float64
		for k, x := range ends {
			m, ok := e.surf.MirrorUV(x)
			if !ok {
				fail("the seam has no mirror image on the skin")
				return
			}
			mends[k] = m
		}
		tq, err := e.splitAt(t, mends)
		if err != nil {
			fail("the mirror image: " + err.Error())
			return
		}
		// Pair the halves by where they are.
		c, _ := e.surf.MirrorUV(polyCentroid(p.out.Poly))
		if !insidePoly(t.out.Poly, c) {
			t, tq = tq, t
		}
		p.twin, t.twin, q.twin, tq.twin = t.id, p.id, tq.id, q.id
		if err := e.syncTwins([]*edPiece{p, q}); err != nil {
			fail(err.Error())
			return
		}
	}
	e.sel = p.id
	e.pushUndo(before)
	e.commit()
	e.msg = fmt.Sprintf("piece %d split, piece %d made; the new seam is stitched", p.id, q.id)
}

// outlinePoint puts x on p's outline: at the point within r of it, or
// else at the nearest point of an edge within r, which is added to every
// piece with an edge there (returned).
func (e *editor) outlinePoint(p *edPiece, x [2]float64, r float64) ([2]float64, []*edPiece, bool) {
	best, bd := -1, r
	for i, q := range p.out.Poly {
		if d := dist2(q, x); d <= bd {
			best, bd = i, d
		}
	}
	if best >= 0 {
		return p.out.Poly[best], nil, true
	}
	var at [2]float64
	bd = math.Inf(1)
	poly := p.out.Poly
	for i := range poly {
		q := closestOnSeg(poly[i], poly[(i+1)%len(poly)], x)
		if d := dist2(q, x); d < bd {
			at, bd = q, d
		}
	}
	if bd > r {
		return x, nil, false
	}
	var added []*edPiece
	for _, q := range e.pieces {
		poly := q.out.Poly
		for i := range poly {
			c, d := poly[i], poly[(i+1)%len(poly)]
			if segDist2(c, d, at) < sameUV && dist2(c, at) > sameUV && dist2(d, at) > sameUV {
				insertPoint(&q.out, i, at)
				added = append(added, q)
				break
			}
		}
	}
	return at, added, true
}

// splitAt splits p along the line between two of its outline points,
// ends, into p and a new piece after it, both meshed again with p's
// triangle attributes and each keeping the decorations on it. The line
// becomes a stitched edge of both.
func (e *editor) splitAt(p *edPiece, ends [2][2]float64) (*edPiece, error) {
	o := p.out
	n := len(o.Poly)
	idx := [2]int{-1, -1}
	for k, x := range ends {
		for i, q := range o.Poly {
			if dist2(q, x) < sameUV {
				idx[k] = i
			}
		}
		if idx[k] < 0 {
			return nil, errors.New("the seam's ends are not on the outline")
		}
	}
	i, j := min(idx[0], idx[1]), max(idx[0], idx[1])
	if j-i < 2 || i == 0 && j == n-1 {
		return nil, errors.New("the ends must not be neighbouring points: that edge is there already")
	}
	// half runs from point from forward to point to, then back along the
	// seam.
	half := func(from, to int) clothing.Outline {
		h := clothing.Outline{Edge: o.Edge}
		for k := from; ; k = (k + 1) % n {
			h.Poly = append(h.Poly, o.Poly[k])
			if k == to {
				h.Stitched, h.Bare, h.Trim, h.Gather, h.Drape = append(h.Stitched, true), append(h.Bare, false), append(h.Trim, 0), append(h.Gather, 0), append(h.Drape, 0)
				break
			}
			h.Stitched, h.Bare, h.Trim, h.Gather, h.Drape = append(h.Stitched, o.Stitched[k]), append(h.Bare, o.BareAt(k)), append(h.Trim, o.TrimAt(k)), append(h.Gather, o.GatherAt(k)), append(h.Drape, o.DrapeAt(k))
		}
		return h
	}
	halves := [2]clothing.Outline{half(i, j), half(j, i)}
	// Each line goes to the half it is in.
	in := func(poly [][2]float64, q [2]float64) bool {
		return insidePoly(poly, q) || polyBoundaryDist(poly, q) < sameUV
	}
	for _, ln := range o.Lines {
		k := slices.IndexFunc(halves[:], func(h clothing.Outline) bool {
			for s := range len(ln.Pts) - 1 {
				if !in(h.Poly, ln.Pts[s]) || !in(h.Poly, ln.Pts[s+1]) || !in(h.Poly, lerp2v(ln.Pts[s], ln.Pts[s+1], 0.5)) {
					return false
				}
			}
			return true
		})
		if k < 0 {
			return nil, errors.New("the seam crosses a line of the piece")
		}
		halves[k].Lines = append(halves[k].Lines, ln.Clone())
	}
	var pcs [2]*clothing.Piece
	for k, h := range halves {
		if clothing.PolygonArea(h.Poly) <= 0 {
			return nil, errors.New("the seam must run inside the piece")
		}
		if err := h.Check(); err != nil {
			return nil, errors.New("the seam must run inside the piece")
		}
		pc, err := h.Mesh(p.pc, p.mat)
		if err != nil {
			return nil, err
		}
		pc.Decor = slices.DeleteFunc(pc.Decor, func(d clothing.Decoration) bool { return !insidePoly(h.Poly, d.UV) })
		pcs[k] = pc
	}
	p.out, p.pc = halves[0], pcs[0]
	q := &edPiece{id: e.nextID, out: halves[1], pc: pcs[1], mat: p.mat}
	e.nextID++
	at := slices.Index(e.pieces, p)
	e.pieces = slices.Insert(e.pieces, at+1, q)
	e.partners = nil
	return q, nil
}

// polyCentroid is the mean of a polygon's points.
func polyCentroid(poly [][2]float64) [2]float64 {
	var c [2]float64
	for _, q := range poly {
		c[0] += q[0] / float64(len(poly))
		c[1] += q[1] / float64(len(poly))
	}
	return c
}

// key handles a key that only the editor uses; Enter, Backspace and Esc
// act on the piece being drawn.
func (e *editor) enter() {
	switch {
	case e.tool == toolPiece:
		e.closeDraft()
	case len(e.trace) > 0:
		e.finishTrace(false)
	case e.tool == toolGuide:
		e.bandFromGuides()
	case e.tool == toolLace && e.laceDrawing:
		e.finishLace()
	}
}

func (e *editor) backspace() {
	if e.tool == toolPiece && len(e.draft) > 0 {
		e.draft = e.draft[:len(e.draft)-1]
		e.redraw = true
		return
	}
	if len(e.trace) > 0 {
		e.trace = e.trace[:len(e.trace)-1]
		e.redraw = true
		return
	}
	if e.tool == toolEdit {
		e.deleteAtHover()
	}
	if e.tool == toolGuide {
		e.deleteGuides(e.gsel)
	}
	if e.tool == toolLace {
		switch li := e.selectedLace(); {
		case li >= 0 && e.laceDrawing:
			e.unlaceLast()
		case li >= 0:
			e.removeLace(li)
		}
	}
}

func (e *editor) escape() {
	switch {
	case len(e.draft) > 0:
		e.draft = nil
		e.msg = "piece abandoned"
	case len(e.trace) > 0:
		e.trace = nil
		e.msg = "new edges abandoned"
	case e.drag != nil:
		e.restore(e.dragFrom)
		e.drag, e.dragFrom = nil, nil
		e.msg = "move cancelled"
	case e.tool == toolGuide && len(e.gsel) > 0:
		e.gsel = nil
		e.guideGen++
	case e.tool == toolMaterial && e.region != nil:
		e.region = nil
	case e.tool == toolTrim && e.trimSel != nil:
		e.trimSel = nil
	case e.tool == toolGather && e.gatherSel != nil:
		e.gatherSel = nil
	case e.tool == toolDrape && e.drapeSel != nil:
		e.drapeSel = nil
	case e.tool == toolLace && e.laceDrawing:
		e.finishLace()
	case e.tool == toolLace && e.laceSel >= 0:
		e.laceSel = -1
	default:
		e.sel = 0
	}
	e.redraw = true
}

// --- Snapping and seams ---

// snap moves uv to what is near it, within snapPx: in order, an outline or
// line point (except those in skip) or a draft or trace point, a seam
// partner of one, a guide's end on an island border, an island border
// vertex, an outline edge or line segment, a guide's line, an island
// border edge.
func (e *editor) snap(uv [2]float64, skip []dragRef) ([2]float64, string) {
	r := snapPx / e.scale
	best, bd := uv, r
	try := func(q [2]float64) bool {
		if d := dist2(q, uv); d <= bd {
			best, bd = q, d
			return true
		}
		return false
	}
	found := false
	for _, p := range e.pieces {
		p.eachPoint(func(d dragRef, q [2]float64) {
			if !slices.Contains(skip, d) {
				found = try(q) || found
			}
		})
	}
	for _, q := range e.draft {
		found = try(q) || found
	}
	for _, q := range e.trace {
		found = try(q) || found
	}
	if found {
		return best, "point"
	}
	for _, pp := range e.partnerPoints() {
		if !slices.Contains(skip, pp.of) {
			found = try(pp.at) || found
		}
	}
	for _, q := range e.draft {
		if m, ok := e.partnerOf(q); ok {
			found = try(m) || found
		}
	}
	if found {
		return best, "seam partner"
	}
	// Where guides meet island borders.
	for _, cs := range e.curves() {
		for _, cv := range cs {
			if !cv.Closed {
				found = try(cv.UV[0]) || found
				found = try(cv.UV[len(cv.UV)-1]) || found
			}
		}
	}
	if found {
		return best, "guide end"
	}
	for _, q := range e.borderPts {
		if dist2(q, uv) <= bd {
			found = try(q) || found
		}
	}
	if found {
		return best, "border vertex"
	}
	for _, p := range e.pieces {
		p.eachSeg(func(a, b dragRef, pa, pb [2]float64) {
			if !slices.Contains(skip, a) && !slices.Contains(skip, b) {
				found = try(closestOnSeg(pa, pb, uv)) || found
			}
		})
	}
	if found {
		return best, "edge"
	}
	for _, cs := range e.curves() {
		for _, cv := range cs {
			n := len(cv.UV)
			segs := n - 1
			if cv.Closed {
				segs = n
			}
			for i := range segs {
				found = try(closestOnSeg(cv.UV[i], cv.UV[(i+1)%n], uv)) || found
			}
		}
	}
	if found {
		return best, "guide"
	}
	for _, s := range e.borders {
		found = try(closestOnSeg(s.a, s.b, uv)) || found
	}
	if found {
		return best, "border"
	}
	return uv, ""
}

// partnerOf finds the point matching uv across a UV seam, if uv is on an
// island border edge that has a partner.
func (e *editor) partnerOf(uv [2]float64) ([2]float64, bool) {
	for _, s := range e.borders {
		if s.partner < 0 {
			continue
		}
		if segDist2(s.a, s.b, uv) > onBorderTol {
			continue
		}
		ab := sub2(s.b, s.a)
		t := dot2(sub2(uv, s.a), ab) / dot2(ab, ab)
		o := e.borders[s.partner]
		return lerp2v(o.a, o.b, t), true
	}
	return uv, false
}

// checkOverlaps flags pieces that overlap one another.
func (e *editor) checkOverlaps() {
	for _, p := range e.pieces {
		p.overlap = false
	}
	n := 0
	for i, p := range e.pieces {
		for _, q := range e.pieces[i+1:] {
			if piecesOverlap(p, q) {
				p.overlap, q.overlap = true, true
				n++
			}
		}
	}
	if n > 0 {
		e.msg = fmt.Sprintf("%d overlapping pairs of pieces (red)", n)
	}
}

// piecesOverlap reports whether some triangle of one piece has its centre
// inside the other.
func piecesOverlap(p, q *edPiece) bool {
	for _, pair := range [2][2]*edPiece{{p, q}, {q, p}} {
		a, b := pair[0], pair[1]
		for ti := range a.pc.Tris {
			c := triCentroid(a.pc, ti)
			if insidePoly(b.out.Poly, c) && polyBoundaryDist(b.out.Poly, c) > 1e-7 {
				return true
			}
		}
	}
	return false
}

// --- Geometry helpers ---

// outlinesOverlap reports whether two simple polygons overlap by more
// than a touch: a vertex or the centre of either is inside the other, or
// two edges cross.
func outlinesOverlap(a, b [][2]float64) bool {
	inside := func(p, q [][2]float64) bool {
		var c [2]float64
		for _, x := range p {
			c[0] += x[0] / float64(len(p))
			c[1] += x[1] / float64(len(p))
			if insidePoly(q, x) && polyBoundaryDist(q, x) > 1e-6 {
				return true
			}
		}
		return insidePoly(q, c) && insidePoly(p, c)
	}
	if inside(a, b) || inside(b, a) {
		return true
	}
	for i := range a {
		for j := range b {
			if properCross2(a[i], a[(i+1)%len(a)], b[j], b[(j+1)%len(b)]) {
				return true
			}
		}
	}
	return false
}

// properCross2 reports whether segments ab and cd cross at a point inside
// both.
func properCross2(a, b, c, d [2]float64) bool {
	o := func(p, q, r [2]float64) float64 { return (q[0]-p[0])*(r[1]-p[1]) - (q[1]-p[1])*(r[0]-p[0]) }
	d1, d2, d3, d4 := o(a, b, c), o(a, b, d), o(c, d, a), o(c, d, b)
	return d1*d2 < 0 && d3*d4 < 0
}

// insertPoint adds point at in o, after point i: both halves of edge i
// keep its flags.
func insertPoint(o *clothing.Outline, i int, at [2]float64) {
	if o.Bare == nil {
		o.Bare = make([]bool, len(o.Poly))
	}
	o.Poly = slices.Insert(o.Poly, i+1, at)
	o.Stitched = slices.Insert(o.Stitched, i+1, o.Stitched[i])
	o.Bare = slices.Insert(o.Bare, i+1, o.Bare[i])
	if o.Trim != nil {
		o.Trim = slices.Insert(o.Trim, i+1, o.Trim[i])
	}
	if o.Gather != nil {
		o.Gather = slices.Insert(o.Gather, i+1, o.Gather[i])
	}
	if o.Drape != nil {
		o.Drape = slices.Insert(o.Drape, i+1, o.Drape[i])
	}
}

// deletePoint removes point i of o: edge i-1 takes the place of both
// edges at it.
func deletePoint(o *clothing.Outline, i int) {
	o.Poly = slices.Delete(o.Poly, i, i+1)
	o.Stitched = slices.Delete(o.Stitched, i, i+1)
	if o.Bare != nil {
		o.Bare = slices.Delete(o.Bare, i, i+1)
	}
	if o.Trim != nil {
		o.Trim = slices.Delete(o.Trim, i, i+1)
	}
	if o.Gather != nil {
		o.Gather = slices.Delete(o.Gather, i, i+1)
	}
	if o.Drape != nil {
		o.Drape = slices.Delete(o.Drape, i, i+1)
	}
}

// simplify drops outline and line points where the outline or line runs
// straight on and both edges are stitched alike (a meshed piece's border
// has a point at every triangle), keeping the points where lines meet.
func simplify(o clothing.Outline) clothing.Outline {
	// joint reports whether a line other than skip has a point at p.
	joint := func(p [2]float64, skip int) bool {
		for l, ln := range o.Lines {
			if l != skip && slices.ContainsFunc(ln.Pts, func(q [2]float64) bool { return dist2(p, q) < sameUV }) {
				return true
			}
		}
		return false
	}
	for changed := true; changed && len(o.Poly) > 3; {
		changed = false
		n := len(o.Poly)
		for i := range n {
			prev, next := (i+n-1)%n, (i+1)%n
			if straight(o.Poly[prev], o.Poly[i], o.Poly[next]) && o.Stitched[prev] == o.Stitched[i] && o.BareAt(prev) == o.BareAt(i) && o.TrimAt(prev) == o.TrimAt(i) && o.GatherAt(prev) == o.GatherAt(i) && o.DrapeAt(prev) == o.DrapeAt(i) && !joint(o.Poly[i], -1) {
				deletePoint(&o, i)
				changed = true
				break
			}
		}
	}
	for l := range o.Lines {
		ln := o.Lines[l].Clone()
		for changed := true; changed; {
			changed = false
			for i := 1; i < len(ln.Pts)-1; i++ {
				if straight(ln.Pts[i-1], ln.Pts[i], ln.Pts[i+1]) && ln.Stitched[i-1] == ln.Stitched[i] &&
					ln.BareAt(i-1, 0) == ln.BareAt(i, 0) && ln.BareAt(i-1, 1) == ln.BareAt(i, 1) && ln.DrapeAt(i-1) == ln.DrapeAt(i) && !joint(ln.Pts[i], l) {
					deleteLinePoint(&ln, i)
					changed = true
					break
				}
			}
		}
		o.Lines[l] = ln
	}
	return o
}

// straight reports whether p lies on the segment from a to b, between
// them.
func straight(a, p, b [2]float64) bool {
	ab := sub2(b, a)
	l := math.Hypot(ab[0], ab[1])
	cr := (p[0]-a[0])*ab[1] - (p[1]-a[1])*ab[0]
	return l > 0 && math.Abs(cr)/l < 1e-9 && dot2(sub2(p, a), ab) > 0 && dot2(sub2(b, p), ab) > 0
}

// deleteLinePoint removes point i of l: the segment before it takes the
// place of both segments at it (an end takes its segment with it).
func deleteLinePoint(l *clothing.Line, i int) {
	seg := i // the segment after point i goes
	if i == len(l.Pts)-1 {
		seg = i - 1
	}
	l.Pts = slices.Delete(l.Pts, i, i+1)
	l.Stitched = slices.Delete(l.Stitched, seg, seg+1)
	if l.Bare != nil {
		l.Bare = slices.Delete(l.Bare, seg, seg+1)
	}
	if l.Drape != nil {
		l.Drape = slices.Delete(l.Drape, seg, seg+1)
	}
}

func triCentroid(pc *clothing.Piece, ti int) [2]float64 {
	t := pc.Tris[ti]
	a, b, c := pc.UV[t[0]], pc.UV[t[1]], pc.UV[t[2]]
	return [2]float64{(a[0] + b[0] + c[0]) / 3, (a[1] + b[1] + c[1]) / 3}
}

// triAt is the triangle of pc holding uv, or -1.
func triAt(pc *clothing.Piece, uv [2]float64) int {
	for ti, t := range pc.Tris {
		a, b, c := pc.UV[t[0]], pc.UV[t[1]], pc.UV[t[2]]
		d1 := (b[0]-a[0])*(uv[1]-a[1]) - (b[1]-a[1])*(uv[0]-a[0])
		d2 := (c[0]-b[0])*(uv[1]-b[1]) - (c[1]-b[1])*(uv[0]-b[0])
		d3 := (a[0]-c[0])*(uv[1]-c[1]) - (a[1]-c[1])*(uv[0]-c[0])
		if (d1 >= 0 && d2 >= 0 && d3 >= 0) || (d1 <= 0 && d2 <= 0 && d3 <= 0) {
			return ti
		}
	}
	return -1
}

// hoverTri is the piece and triangle under the pointer, for the
// single-triangle brush's highlight.
func (e *editor) hoverTri() (*edPiece, int) {
	if !e.hoverOK {
		return nil, -1
	}
	for i := len(e.pieces) - 1; i >= 0; i-- {
		if ti := triAt(e.pieces[i].pc, e.hover); ti >= 0 {
			return e.pieces[i], ti
		}
	}
	return nil, -1
}

// setTrisNear calls fn for each triangle of pc whose centre is within r of
// uv.
func setTrisNear(pc *clothing.Piece, uv [2]float64, r float64, fn func(ti int)) {
	for ti := range pc.Tris {
		if dist2(triCentroid(pc, ti), uv) <= r {
			fn(ti)
		}
	}
}

func sub2(a, b [2]float64) [2]float64 { return [2]float64{a[0] - b[0], a[1] - b[1]} }
func dot2(a, b [2]float64) float64    { return a[0]*b[0] + a[1]*b[1] }
func dist2(a, b [2]float64) float64   { return math.Hypot(a[0]-b[0], a[1]-b[1]) }
func lerp2v(a, b [2]float64, t float64) [2]float64 {
	return [2]float64{a[0] + (b[0]-a[0])*t, a[1] + (b[1]-a[1])*t}
}

// closestOnSeg is the point of segment ab nearest p.
func closestOnSeg(a, b, p [2]float64) [2]float64 {
	ab := sub2(b, a)
	l := dot2(ab, ab)
	if l == 0 {
		return a
	}
	t := min(max(dot2(sub2(p, a), ab)/l, 0), 1)
	return lerp2v(a, b, t)
}

func segDist2(a, b, p [2]float64) float64 { return dist2(closestOnSeg(a, b, p), p) }

// insidePoly reports whether p is inside poly (even-odd rule).
func insidePoly(poly [][2]float64, p [2]float64) bool {
	in := false
	for i, j := 0, len(poly)-1; i < len(poly); j, i = i, i+1 {
		a, b := poly[i], poly[j]
		if (a[1] > p[1]) != (b[1] > p[1]) && p[0] < (b[0]-a[0])*(p[1]-a[1])/(b[1]-a[1])+a[0] {
			in = !in
		}
	}
	return in
}

func polyBoundaryDist(poly [][2]float64, p [2]float64) float64 {
	d := math.Inf(1)
	for i := range poly {
		d = min(d, segDist2(poly[i], poly[(i+1)%len(poly)], p))
	}
	return d
}

// statusLines are all the editor's help: the tool's, then the keys'.
func (e *editor) statusLines(compile string) []string {
	mod := ""
	if e.modified {
		mod = " (modified)"
	}
	lines := []string{fmt.Sprintf("EDITING: %s%s", filepath.Base(e.path), mod)}
	return append(append(lines, e.toolHelp()...), e.keyHelp(compile)...)
}

// toolHelp is the help for the editor's tool (and its drape panel, if
// one is open): one instruction per line (the panel wraps them).
func (e *editor) toolHelp() []string {
	var lines []string
	if st := e.panel; st != nil {
		d := e.drapes[st.drape]
		lines = append(lines,
			fmt.Sprintf("PANEL of the drape %s: U goes back to the body", e.drapeName(d)),
			"  The drape's cloth laid flat: the attach line along the top, the hem at the bottom; shown about its size on the body",
			"  On a tube (a skirt), the ticks along the top are its back centre at both ends, its right side, its front and its left side",
			"  Shape the hem by moving the outline's points, and add points (Ctrl+click an edge twice) for a dipped or ragged hem; the cloth past it is cut away",
			"  Draw lines across it (Ctrl+click in the edit tool) to make regions for the material tool (A)",
			"  Cut slits up from the hem with the slit tool (L)",
			"  Stitch (S), trim (B) and decorate (D) it as a piece: topstitch a band, lace the hem or a slit's sides, rivet it")
	}
	lines = append(lines, "Tool: "+toolNames[e.tool]+":")
	switch e.tool {
	case toolPiece:
		lines = append(lines,
			"  Click to place points",
			"  Click the first point, or press Enter, to close the piece",
			"  Backspace removes the last point, Esc abandons the piece")
		if len(e.draft) > 0 {
			lines = append(lines, fmt.Sprintf("  %d points placed", len(e.draft)))
		}
	case toolEdit:
		if len(e.trace) > 0 {
			lines = append(lines,
				fmt.Sprintf("  New edges: %d points", len(e.trace)),
				"  Click to add a point; a click on a piece's outline or line finishes",
				"  Enter or right-click stops here, Backspace takes the last point back, Esc cancels")
			break
		}
		lines = append(lines,
			"  Click a piece to select it",
			"  Drag a point to move it (shared points move together)",
			"  Ctrl+click a point or an edge to start new edges, click to add more, and click on the piece again to finish (Enter or right-click stops anywhere, Esc cancels): inside a piece they make a line the mesh follows, which can be stitched; outside, from one point of the outline to another, they extend the piece with a new panel",
			"  Ctrl+click an edge twice to add a point to it",
			"  Delete removes the point under the pointer, or the piece",
			"  M gives the selected piece the next material")
	case toolRelax:
		lines = append(lines,
			"  Left-drag marks triangles that may lift off the skin",
			"  Right-drag clears the mark",
			"  The cloth lifts across hollows once the garment is conformed again; nylon spans flat, leather curves")
	case toolMaterial:
		lines = append(lines,
			"  Click a region of a piece (inside it, or on the outline or line around it) to select it",
			"  Then pick its material with the buttons on the Clothing tab, or M for the next one",
			"  A region is an area the outline and lines enclose: to give part of a piece another material, draw a line across it (Ctrl+click in the edit tool)",
			"  In mirror mode the mirror image's region follows",
			"  Esc or right-click deselects")
		if p, tris := e.selectedRegion(); p != nil {
			lines = append(lines, fmt.Sprintf("  Selected: a region of piece %d, %s, %d triangles", p.id, e.materialName(p.pc.TriMat[tris[0]]), len(tris)))
		}
	case toolStitch:
		lines = append(lines,
			"  Click an edge or a line to stitch it; on a seam between two pieces, or a line, click again for thread only on the side you clicked, again for the other side only, again to unstitch",
			"  A click takes the edges running on from the one clicked, up to a corner (as along a guide's line); Ctrl+click takes the one edge",
			"  Drag from one point of a piece's outline to another to sew a seam across it: the piece splits in two there",
			"  Stitched edges get thread on the body, and a raised seam where two pieces meet")
	case toolTrim:
		lines = append(lines,
			"  Click a piece's free edge to put the trim on it (lace or a frill, set on the Clothing tab); click edges with it to take it off, or right-click",
			"  A click takes the edges running on from the one clicked, up to a corner; Ctrl+click takes the one edge",
			"  The clicked edges stay selected: the Clothing tab's settings change their trim; Esc deselects",
			"  Lace stands past the edge, flat, as the cloth would go on; a frill is gathered cloth, waving and flaring at its free edge")
		if e.panel != nil {
			lines = append(lines, "  On a drape's panel: its hem and edges, and its slits (both sides)")
		}
		if q, line, run, k := e.selectedTrim(); q != nil {
			what := fmt.Sprintf("%d edges of piece %d", len(run), q.id)
			switch {
			case q.id == panelID && line >= 0:
				what = fmt.Sprintf("%d segments of a slit", len(run))
			case q.id == panelID:
				what = fmt.Sprintf("%d edges of the panel", len(run))
			}
			lines = append(lines, fmt.Sprintf("  Selected: %s, %s", what, trimName(e.trims[k])))
		}
	case toolGather:
		lines = append(lines,
			"  Click a piece's edge to gather the cloth along it, into folds (cotton gathers); click gathered edges to ungather them, or right-click",
			"  On a seam, the side clicked is gathered: a skirt into its waistband, a sleeve into its armhole",
			"  A click takes the edges running on from the one clicked, up to a corner; Ctrl+click takes the one edge",
			"  The clicked edges stay selected: the Clothing tab sets their fullness and how far the folds run; Esc deselects",
			"  Cotton puffs out between its edges; gathering gives it the slack to puff more")
		if q, run, k := e.selectedGather(); q != nil {
			lines = append(lines, fmt.Sprintf("  Selected: %d edges of piece %d, %s", len(run), q.id, gatherName(e.gathers[k])))
		}
	case toolDrape:
		lines = append(lines,
			"  Click a piece's edge, or a line inside it, to hang a drape from it: a skirt from a waistband, a peplum from a waist line; click draped edges to take it off, or right-click",
			"  A click takes the edges running on from the one clicked, up to a corner; Ctrl+click takes the one edge",
			"  The clicked edges stay selected: the Clothing tab sets their drape's length, flare, gather, pleats, material and simulation; Esc deselects",
			"  The drape is sewn in under the edge, so a trim on the same edge hides the seam; edges that meet, on any pieces, make one drape, and a closed run makes a tube",
			"  Wear the garment (W) to see it hang; simulated drapes swing with the body and fall with the ragdoll",
			"  U opens the selected drape's panel: its cloth laid flat, for its hem, materials, slits and trims (its pleats' creases marked)")
		if q, line, run, k := e.selectedDrape(); q != nil {
			what := "edges"
			if line >= 0 {
				what = "line segments"
			}
			lines = append(lines, fmt.Sprintf("  Selected: %d %s of piece %d, %s", len(run), what, q.id, e.drapeName(e.drapes[k])))
		}
	case toolSlit:
		lines = append(lines,
			"  Click the panel's edge where a slit opens (the hem), then inside where it ends: the cloth is cut there, so a leg parts it",
			"  Click a slit, or right-click, to take it out; Esc stops a slit being cut",
			"  A slit runs along the simulation's nearest column, so it opens on the body within half its spacing of where it is drawn")
		if e.panel == nil {
			lines = append(lines, "  Open a drape's panel first: select the drape with the drape tool (V), then press U")
		}
	case toolDecor:
		lines = append(lines,
			"  Click on a piece to place a "+e.decorKind+" (the Clothing tab picks rivets, brads or eyelets)",
			"  Drag one to move it; lacing through an eyelet follows it",
			"  Right-click removes one",
			"  In mirror mode, the mirror image follows")
	case toolLace:
		lines = append(lines,
			"  Click an eyelet to start a lacing, then each eyelet it goes through in turn",
			"  Ctrl+click an eyelet: the span to it goes under the cloth, unseen",
			"  Click off the eyelets, Enter or right-click finishes it; Backspace takes back the last eyelet",
			"  Click a lacing's span to select it: the Clothing tab's settings change its kind, colour and width; Delete or right-click removes it",
			"  Place eyelets with the decor tool (D), choosing them on the Clothing tab")
		if li := e.selectedLace(); li >= 0 {
			l := e.laces[li]
			state := "Selected"
			if e.laceDrawing {
				state = "Drawing"
			}
			lines = append(lines, fmt.Sprintf("  %s: %s through %d eyelets", state, laceName(l), len(l.Eyelets)))
		}
	case toolGuide:
		lines = append(lines,
			"  Click on the skin (in the map, or on the body with Shift) to place a guide: a plane across the nearest bone, whose cut through the skin shows on the map for drawing against",
			"  Click a guide's line to select it, Ctrl+click to select a second; drag a line to move its guide there",
			"  Up and Down move the selected guides 5 mm along their normals",
			"  Left and Right tilt them about the body's left-right axis, Page Up and Page Down about its front-back axis",
			"  L locks the selected guides parallel (the others turn to the first's normal), so tilting one tilts them all; L again unlocks them",
			"  Enter makes a band: a piece between two selected guides on each island they cross",
			"  Delete or right-click removes guides, Esc deselects",
			"  In mirror mode, new guides and their moves are mirrored")
		for _, gi := range e.gsel {
			lines = append(lines, fmt.Sprintf("  Guide %d: %s", gi+1, e.guideInfo(gi)))
		}
		if e.gbody == nil {
			lines = append(lines, "  (waiting for the body)")
		}
	case toolPaint:
		lines = append(lines,
			"  Left-drag paints a stroke on the skin, in the map or on the body with Shift",
			"  Right-click removes the stroke under the pointer",
			"  M picks the next colour, O the gloss, I the opacity",
			"  [ and ] set the stroke's width; in mirror mode a mirrored stroke follows",
			"  Paint: "+e.paintLabel(),
			fmt.Sprintf("  %d strokes", len(e.paint)))
	}
	return lines
}

// keyHelp is the editor's keys, settings and the garment's state, with
// compile the last conform's status.
func (e *editor) keyHelp(compile string) []string {
	tris := 0
	for _, p := range e.pieces {
		tris += len(p.pc.Tris)
	}
	sel := "none"
	if p := e.piece(e.sel); p != nil {
		sel = fmt.Sprintf("piece %d, %s, %d triangles", p.id, e.materialName(p.mat), len(p.pc.Tris))
		if p.twin != 0 {
			sel += fmt.Sprintf(", mirrored by piece %d", p.twin)
		}
	}
	cm := func(uv float64) string { return fmt.Sprintf("%.1f cm", uv/uvPerMeter*100) }
	brush := "disc of radius " + cm(e.brush)
	if e.single {
		brush = "single triangles"
	}
	lines := []string{
		"Tools:",
		"  N  draw a piece",
		"  E  edit pieces",
		"  R  relax brush",
		"  A  materials",
		"  S  stitch edges",
		"  D  rivets and brads",
		"  G  guides",
		"  P  paint",
		"  B  trim edges (lace)",
		"  J  lacing through eyelets",
		"  H  gather edges",
		"  V  hang drapes from edges",
		"  U  the selected drape's panel, and back",
		"  L  cut slits (in a drape's panel)",
		"  Tab  next tool",
		"Settings (also in the Garment mode):",
		"  M  material: " + e.materialName(e.mat),
		"  , and .  triangle size: " + cm(e.edge),
		"  [ and ]  brush size: " + brush,
		"  T  relax brush paints single triangles: " + onOff(e.single),
		"  X  mirror mode: " + onOff(e.mirror),
		"  Y  mirror the selected piece",
		"Keys:",
		"  Ctrl+Z  undo",
		"  Ctrl+Y  redo",
		"  Ctrl+S  save",
		"  Hold Alt to stop snapping",
		"  Shift+click on the body to work there",
		"  Wheel zooms, middle-drag pans, F fits the map",
		"Garment:",
		fmt.Sprintf("  %d pieces, %d triangles", len(e.pieces), tris),
		"  Selected: " + sel,
		"  " + compile,
	}
	if e.msg != "" {
		lines = append(lines, "  "+e.msg)
	}
	return lines
}
