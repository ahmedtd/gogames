# Parametric clothing: implementation plan

Status: draft, branch `parametric-clothing`.

## Goal

An artist builds garments in mhviewer by laying flat pattern pieces on the
body's UV map. Each piece is a 2D triangle mesh with a physical material per
region, an area its outline and interior lines enclose. They mark stitched edges and place decorations such as rivets. The
system compiles the pattern into a garment that takes on the body's shape:

1. **Conform.** Cut the body surface along the pattern's hard edges, so the
   garment follows the body mesh's geometry and topology inside a piece but
   keeps the artist's straight cut lines at its hems and at edges between
   materials.
2. **Relax.** Where the artist has opted in, lift the cloth off the skin to
   bridge hollows: cleavage, the cleft between the buttocks, the gaps
   between toes.
3. **Thicken.** Give thick materials such as leather a real thickness with
   rims at the edges.
4. **Dress.** Add the stitch thread and seam ridges, rivets and brads, and
   the material shading.

The garment is a pure function of (pattern, skin, body shape). It refits
whenever the body is morphed and follows posing, ragdoll and jiggle through
the body's bone weights.

Terms used below:
- **Garment:** one clothing item, saved as one file. A garment's pieces may
  mix materials: a leather bodice stitched to a nylon skirt is one garment.
- **Outfit:** the set of garments equipped at once. Each garment is
  constructed **independently** against the skin. Garments do not fit to
  each other (shorts over stockings are just two garments drawn in order).
  Equipping two skin-tight garments on the same area will clash, and we
  accept that for now.

This is our own design, written from scratch. MakeHuman's `.mhclo` proxy
format and its AGPL code are not used. `lib/makehuman` already only reads the
CC0 assets, and this keeps it that way.

## Decisions (agreed)

| Question | Decision |
| --- | --- |
| What "straight" means for cut lines | Straight in UV. A line drawn straight in the UV view bends a little on the body where the UV map stretches. A per-edge geodesic option may come later. |
| Relaxation versus posing | Solve once per body shape in the rest pose, store lifted vertices as offsets from the skin, then skin the garment with the body's bone weights. Re-solving per pose is not planned. |
| Stitches | Visible thread or holes, a slight raised seam allowance, and stitch lines that resist stretching during relaxation. |
| Authoring across UV seams | Draw mainly in the UV view, weld across the body's UV seams automatically, also allow placing points by clicking the 3D body, and offer a left-right mirror mode. |
| First milestone | Phases 1–2: conform a hand-written garment (a tube top) and show it in the viewer before building any editor UI. |
| File format | JSON header followed by binary mesh data, laid out like safetensors. Files can live anywhere; `data/garments/` holds the checked-in examples. |
| Layering | Garments are independent and don't fit to each other. Within one garment, different materials join along stitched edges and are solved together. |
| Fitting surface | The anatomically-correct female skin (`proxymeshes/female_generic_with_simplified_genitals_fixed`) by default. The plain hm08 body stays available. The code treats "the skin" generically, because we expect anatomically-correct base models later. MakeHuman's `male_generic` skin is vendored too, and garments fit it through the shared UV layout. |

## The body's UV layout

These are measured facts that shape the design:

- The `body` group has 13,378 quads in **9 UV islands**:
  - torso + arms + legs (3,938 quads)
  - head (3,116)
  - two hands (1,598 each)
  - two feet (1,072 each)
  - mouth interior (398)
  - two small islands (293 each) around the eyes
- 1,122 body vertices sit on a UV seam, meaning they have more than one UV.
- The main island is the **front of the body at the center, with the back
  split down the spine**: a mid-back point maps to both u≈0.156 and u≈0.605.
  The underarms and inner legs are also seams. So every shirt, legging or
  sleeve must cross a seam, and welding across seams is essential, not an
  edge case.
- The helper groups (`helper-tights`, `helper-skirt`, …) have their own UVs
  and share none with the body. We fit to the body surface only and ignore
  the helpers.
- hm08 is left-right symmetric, which gives a vertex mirror map and from it a
  UV mirror map for the mirror editing mode.

**The default female skin** (`female_generic_with_simplified_genitals_fixed`):
- **Size:** 13,916 vertices and 13,914 quads, against hm08's 13,380 body
  vertices.
- **How it attaches to the base mesh:**
  - 11,833 of its vertices copy one base vertex exactly;
  - 2,083 sit on a base triangle with an offset. These are spread over the
    whole body (it is a repaired mesh), not only at the genitals.
- **UVs:**
  - It uses **the same 9-island UV layout as hm08**, so a pattern drawn for
    one fits the other. Of the vertices that copy a base vertex, 605 have
    UVs that differ from the base's, nearly all by under 1e-3. Around 100
    have a different number of UV copies, meaning the seams differ slightly.
  - Its OBJ repeats UV entries: 16,188 `vt` lines hold only 15,030 distinct
    values. **UVs must be welded by value** before islands and seams can be
    found, or every duplicated pair looks like a seam.

  So the pattern format is tied to the shared UV layout, not to one mesh's
  vertex numbering.

## Architecture

```
lib/clothing/          pure Go, no GPU; all the geometry, unit-tested
  pattern.go           Pattern, Piece, Material refs, StitchEdge, Decoration
  format.go            garment file: JSON header + binary tensors (safetensors-style)
  materials.go         material table (body paint, nylon, leather, canvas) and their parameters
  surface.go           the skin as a fitting surface: hm08 body or a replacement skin;
                       triangles, UV weld, seam pairing, mirror map, locator, influences
  conform.go           conform step: cut body triangles by hard edges → Garment topology
  relax.go             quasi-static relaxation with the body as an obstacle
  dress.go             thickness (extrusion, rims), seam ridges, stitches, decorations
  garment.go           compiled Garment: embedding + offsets; Fit(rest), FitPosed(...)
  paint.go             rasterize paint pieces and strokes into UV layer maps
  mesher.go            Outline (editable polygon) → meshed Piece: constrained Delaunay
tools/mhviewer/
  garments.go          the wardrobe: garments conformed to every skin, their GPU meshes
  editor.go            clothing construction mode: pieces, tools, snapping, undo (no GPU)
  uvview.go            the UV view: pan/zoom and a CPU rasterizer
  construct.go         split layout, input, background conform, picking on the 3D body
  painttool.go         the editor's paint tool (strokes, palettes)
  paint.go             the painter: paint laid over the baked skin on a worker goroutine
  shader.wgsl          new material terms (leather, nylon sheen/translucency, stitch decal)
```

`lib/clothing` depends on `lib/makehuman` only. The viewer depends on both.

### Data model (`pattern.go`)

In memory, a garment's pattern is:

```go
type Pattern struct {
    Name   string
    Skin   string          // skin it was authored on, e.g. "female_generic_..."; informational
    Pieces []Piece
    Paint  []PaintStroke   // freehand body paint, rasterized in UV
    Trims  []Trim          // trim styles: kind ("lace"), colour, width
    Laces  []Lacing        // cords and ribbons through eyelets, in order
    Gathers []Gather       // gather styles: fullness, how far folds run
    Drapes  []Drape        // cloth hanging from runs of edges (docs/drapes.md)
}

type Piece struct {
    Name     string
    UV       [][2]float64  // vertices, in the shared body-UV layout
    Tris     [][3]int32
    TriMat   []uint16      // material per triangle, an index into the file's material list; one per region
    Relax    []bool        // per triangle: allowed to lift off the skin
    Stitched [][2]int32    // edges (vertex pairs) marked stitched
    Bare     [][2]int32    // stitched edges with no thread on this piece's side
    Trimmed  []TrimmedEdge // border edges with a trim, an index into Trims
    Gathered []GatheredEdge // border edges gathered, an index into Gathers
    Draped   []DrapedEdge  // border or line edges a drape hangs from, an index into Drapes
    Decor    []Decoration  // rivets etc. at a UV point
}
```

Pieces of one garment must not overlap in UV. The editor flags overlaps.
Different materials within a garment meet edge to edge.

The pattern is defined against the shared UV layout, not one mesh, so one
garment fits every morph and both skins.

### File format (`format.go`) — done

A garment file **is** a safetensors file, so standard tools (for example
Python's `safetensors`) can open it:

```
[8 bytes]  N, little-endian uint64: header length
[N bytes]  UTF-8 JSON header, padded with spaces to a multiple of 8
[rest]     data buffer: tensors back to back, no gaps
```

The header maps each tensor name to `{"dtype", "shape", "data_offsets"}`.
`data_offsets` are relative to the data buffer, and all data is
little-endian. The format allows only strings in `__metadata__`, so it
holds:
- `"format": "gogames-garment"` and `"version": "6"`;
- `"garment"`: a JSON document with everything that isn't an array: the
  name, the authoring skin, the material list (each a kind and a linear
  RGB colour, `{"kind": "canvas", "color": [r, g, b]}`; version 1 had bare
  names), the trim styles (kind, colour, width; new in version 3), the
  lacings (kind, colour, width, the UV points of the eyelets they go
  through and which spans pass under the cloth; new in version 4), the
  gather styles (fullness, run; new in version 5), the drapes
  (material, length, flare, gather, grid spacing, simulated, hold; new in
  version 6), piece names,
  decorations
  (kind, UV point, size), paint stroke settings and guides (kind, bone, how
  far along it, offset, normal, lock group).

Tensors, for piece *i* and paint stroke *j*:

| Tensor | dtype | shape |
| --- | --- | --- |
| `piece.i.uv` | F64 | [n, 2] |
| `piece.i.tris` | I32 | [m, 3] |
| `piece.i.tri_mat` | U16 | [m] |
| `piece.i.relax` | BOOL | [m] |
| `piece.i.stitched` | I32 | [k, 2] |
| `piece.i.bare` | I32 | [b, 2], optional: stitched edges with no thread on their left (on a border edge, this piece's side, whichever way it runs) |
| `piece.i.lines` | I32 | [l, 2], optional: the triangle edges along the piece's interior lines |
| `piece.i.trimmed` | I32 | [t, 3], optional: trimmed border edges, each (a, b, trim style) |
| `piece.i.gathered` | I32 | [g, 3], optional: gathered border edges, each (a, b, gather style) |
| `piece.i.draped` | I32 | [d, 3], optional: border or line edges drapes hang from, each (a, b, drape) |
| `paint.j.points` | F64 | [p, 2] |

The format forbids padding between tensors. Instead, tensors are written
largest element size first, which keeps every tensor aligned to its own
element size.

The reader checks:
- the header length is bounded;
- each dtype is known;
- each shape matches its byte range;
- the tensors tile the data exactly, with no gaps, overlaps or trailing
  bytes;
- the expected tensors exist and no unexpected ones;
- every index is in range (`Pattern.Validate`).

So a damaged file gives an error rather than a panic, and a fuzz test backs
this up. The compiled garment is not stored: it's cheap to rebuild and
depends on the body. The extension is `.garment`. Files can live anywhere.
The checked-in examples (tube top, leather bodice + nylon skirt, body paint)
go in `data/garments/`, and each example is also a round-trip test.

### The skin as a fitting surface (`surface.go`) — done

Measured on load (from `TestSurface*`):

| | hm08 | female skin |
| --- | --- | --- |
| Vertices / triangles | 13,380 / 26,756 | 13,916 / 27,828 |
| Welded UVs / seam vertices | 14,517 / 1,122 | 15,034 / 1,102 |
| Seam edge pairs | 1,133 | 1,114 |
| Open (hole) edges | 0 (closed) | 0 (closed) |
| UV folds (clockwise triangles) | 0 | 24, at the fingertips, toes and mouth |
| Vertices without a mirror | 0 | 2 |

**UV folds:** in fold areas a UV point can lie in two triangles, and
`Locate` returns the deeper one. Folds are listed in `Surface.Folds`.
Conform will have to treat them carefully: toes matter for nylon. Options
are to warn, to skip fold triangles, or to resolve a point by the
neighboring triangle.

A `Surface` is whatever skin is drawn, either the hm08 `body` group or a
replacement skin (`*mh.Proxy`). Garments are fitted to it. It holds:
- **Triangles** with UV corners. UVs are welded by value (tolerance ~1e-6)
  first, because the female skin's OBJ repeats UV entries.
- **A map back to the base mesh.**
  - hm08: each vertex is its own base vertex.
  - Replacement skin: each vertex follows its proxy references (up to 3 base
    vertices plus a scaled offset); `Proxy.Fit` already places these on a
    morphed body.
- **Bone influences per surface vertex.**
  - hm08: the skeleton's weights.
  - Replacement skin: built once by blending the reference vertices'
    influences, as `Proxy.FitPosed` does today.

So the garment pipeline has two levels:

```
base verts --(morph)--> skin verts (Surface.Fit) --(embedding)--> garment verts
```

Posing blends each garment vertex's bone influences from the surface
vertices of its embedding triangle.

Further surface parts:
- **Seam pairing:** for every boundary edge of a UV island, find the edge of
  the other island that shares its two 3D vertices. This is the welding
  table.
- **Locator:** a UV-space grid (or BVH) that finds which body triangle
  contains a UV point, with barycentrics. It serves picking, rasterization and
  the overlay.
- **Mirror map:** match each vertex to the vertex nearest its x-reflection
  (tolerance check; hm08 is exactly symmetric or nearly so), then extend to
  UV through the triangles.
- **3D picking:** turn a ray hit on the body triangle (bary) into a UV point.
  The viewer already raycasts for bone grabbing.

### Conform step (`conform.go`) — done

**As built.** The design below holds, with these specifics:
- **Flattening.** All of a garment's geometry pieces are welded into one
  planar mesh before cutting: vertices are welded by position, and
  T-junctions are split. Pieces that touch therefore share their edges, and
  a join between same-material pieces disappears unless it is stitched.
  Body paint triangles are left out of the geometry.
- **Triangulation.** Each cut surface triangle is re-triangulated by a
  brute-force constrained triangulation: accept the constraints, then the
  shortest edges that cross nothing, then read off the empty triangles.
  The point sets are small, so this is cheap and has no special cases.
- **Seams.** Crossings are keyed by the 3D body edge, not the UV edge, so
  both sides of a UV seam always share the same vertices there and the
  garment is watertight across seams. Hems drawn on the two sides that cross
  the same edge within 3e-3 UV are merged into one vertex.
- **UV folds.** On the female skin, hard-edge pieces that can't be placed
  are dropped and recorded in `Stats.DropTris`. Tests require none on hm08,
  and on the female skin only within 2 cm of a fold.
- **Tests:**
  - the tube top is a closed band (Euler characteristic 0, two border
    loops) on both skins, with every border edge on a hem or an island
    border;
  - garment UV area matches an independent polygon-clipping computation;
  - the T-junction and two-material cases weld;
  - 1,000-patch random stress runs pass (`CLOTHING_TRIALS=1000`).

**Finding: "straight in UV" on the back.** The back halves are turned in
the UV layout, so a horizontal UV line slopes towards the spine on the body.
The tube top's hems meet in a shallow V at the spine, and near the armpits
the band reaches the seam to the underside of the arm and stops there. This
is the agreed semantics, but the editor should help with it:
- show the hem on the 3D body as it is drawn;
- perhaps offer a "level line" or geodesic edge tool later.

#### Design


This is the core algorithm, and it is exact rather than a simulation.

1. **Classify edges.** Within a piece, an edge is *hard* if it is on the
   piece boundary or separates triangles of different materials. It is
   *soft* otherwise, and soft edges disappear. Edges shared between
   different pieces with the same material, and edges matched across a body
   UV seam with the same material on both sides, are also soft. That is the
   welding.
2. **Clip.** Clip the pattern to the UV islands. A piece drawn past an
   island border is cut at the border, and the border edge goes through the
   seam table.
3. **Cut.** Intersect every hard polyline with the body triangles in UV.
   Inside each body triangle that a hard edge touches, run a small
   constrained triangulation of the triangle's corners, the crossing points
   and the interior hard-edge vertices.
4. **Classify faces.** Give each resulting face its material and its relax
   flag from the pattern triangle that contains its centroid. Drop faces that
   no piece covers.
5. **Key vertices topologically,** so the result is watertight with no
   epsilon welding:
   - a surface vertex is keyed by its index;
   - a point on a surface edge by the undirected 3D vertex pair and a
     parameter t, so the two UV copies of a seam edge give the **same**
     vertex;
   - a point inside a surface triangle by the triangle index and
     barycentrics.

   Each garment vertex stores its **embedding**: up to 3 surface vertices and
   their weights.
6. **Snap** pattern vertices that fall within a small UV tolerance of a body
   vertex or edge onto it, so we don't make slivers.

Seam welding across islands has one practical problem. If the hard edge of a
hem crosses the spine seam, the artist draws its two halves on different
islands, and the halves won't meet at exactly the same parameter on the seam
edge. The editor handles this: when a hard edge meets an island border, the
partner point on the other island is shown and snapped to. Mirror mode does
the same for left/right symmetry.

Result: a `Garment` topology (triangles, embeddings, material per face, hard
edge list, relax flags), plus the set of surface triangles the garment's
opaque materials fully cover.

### Fitting and posing (`garment.go`) — done

In the viewer (phase 2):
- `-garment a.garment,b.garment` conforms each garment to every skin at
  startup, then fits and skins it in the morpher alongside the eyes.
- Garment *i* is lifted (i+1)×0.8 mm along its normals.
- Covered skin triangles are hidden by rewriting the skin's index buffer.
- W takes the garments off and puts them on.
- The default skin is now the female skin.

#### Design


- `Fit(skin []vec3.T)` takes the fitted rest-pose skin vertices and places each
  garment vertex as the blend of its embedding's surface vertices, plus its
  stored offset in the local frame of the surface (normal, tangent,
  bitangent from the embedding triangle).
- `FitPosed(skin, surf, g)` blends the surface vertices' bone influences
  through the embedding weights and skins the fitted rest position. This is
  the same blending `Proxy.FitPosed` already uses, so ragdoll and jiggle work
  unchanged.
- Skin triangles that an opaque garment fully covers are hidden from the
  skin draw. This removes skin poking through, and it is exact because the
  overlay already knows the coverage. Partly covered triangles stay, and the
  garment sits on them with a small normal offset (around 0.5 mm) plus a
  depth bias.
- **Several garments equipped:** each one is compiled independently. Their
  coverage masks combine with OR. Garments get an extra ~0.5 mm normal
  offset per place in equip order, so that a later garment draws over an
  earlier one instead of z-fighting. Nothing stops two garments from
  intersecting where both are relaxed or thick. That is the accepted
  limitation.

### Relaxation (`relax.go`) — done (phase 5)

As built, `Garment.Relax(skin)` returns rest-pose offsets per vertex
(`Relaxation`), and `FitRelaxed` / `FitPosedRelaxed` add them before
skinning. It differs from the design below where that did not work:

- **Every move is along the vertex's normal.** The first version shortened
  every edge (pretension) and let vertices move freely. That pulled the
  whole free region towards its pins: on the bodice the hem slid 13 mm down
  the body into a V at the cleft. Later, pushing vertices out of the skin
  along the skin's normal while the membrane moved them along their own
  made them creep across the skin without converging. Now each free vertex
  has one degree of freedom, its height along a normal; the normals are
  smoothed over the free region (20 passes) so they turn gradually and
  point out of a cleft instead of at its walls.
- **Membrane:** Gauss-Seidel with over-relaxation (1.8) towards the
  neighbours' mean. Plain Jacobi steps had not converged after 2,000
  iterations; this converges in 300 (the same result as 1,500). A free
  vertex on the garment's border averages only its border neighbours, so a
  hem pulls straight across a hollow like an elastic edge.
- **Bending:** a Jacobi bilaplacian step, for leather.
- **Stretch cap:** edges may not exceed their skin length × `MaxStretch`.
- **Obstacle:** skin triangles near the free region in a 6 mm grid, each
  listed in every cell within 6 mm of it, so a query reads one cell; a
  vertex is checked again only once it has moved further than its last
  clearance. The offset is 1.5 mm for nylon and 2 mm for leather: at
  0.5 mm, faces between vertices on the curved skin dipped 1 mm into it.
- **Bed:** free vertices start on, and never go below, a bed rather than
  the skin itself. Slits are closed: skin that a 4 or 8 mm ball rolled
  over the region can't touch (the vulva's walls, which take a band of UV
  though the slit has no width in 3D) folds onto the nearest touchable
  skin, its lips; patches of a single vertex are left alone (a crease
  the ball barely misses). Pattern vertices that fell on the walls, up to
  25 mm deep, would otherwise stay there, as moves along normals can't
  bring them out. Folded onto the lips the cloth is crumpled, so those
  vertices are first spread evenly over the bed (`unfold`: 100 passes to
  the neighbours' mean, put back on the bed, the others held); a
  full-vector membrane in the solve instead shrank the sheet. For
  materials with a `Bridge` (canvas 8 mm, leather 10 mm) the bed also has
  its small hollows filled, by lift-only smoothing (40 passes, after
  spreading a closed slit's walls between its lips): stiff cloth spans the
  groove between the lips rather than following the skin into it. A strip
  of canvas down the vulva dipped 7 mm into it before; now under 1 mm
  (`TestRelaxSpansSlit`).
- **Cost:** about 27 ms for a 92-vertex cleavage region on the female skin
  (23 ms before the bed).
- **Offsets are in rest space,** not a local frame: the viewer re-solves
  whenever the body shape changes (the morpher numbers each rest body, and
  the wardrobe caches one solve per garment and shape), and poses reuse
  it, skinned with the garment's own bone weights.
- **Skin under relaxed faces is drawn** (conform no longer counts them as
  covering it), since the cloth may leave it.
- **Stitched edges** (phase 6) are capped at their skin length
  (`stitchStretch` 1.0, whatever the material). In practice this changes
  little: where cloth lifts, a hem bridges the hollow and gets shorter
  (about 6% on the cleavage test), so the cap rarely binds. Since every
  correction moves along a normal, stretch along the surface is only
  partly undone: the worst edges between two free vertices reach about
  1.05 for nylon against its 1.05 limit and 1.07 for leather against 1.01.
  Short edges from a pinned vertex to a free one stretch more (up to 12%),
  because the free one must clear the skin by the offset. Making the cap
  hard would need the solver to move vertices along the surface, which is
  where creep came from.
- **Not yet:** there is no mesh-resolution cap.
- **Authoring note:** the relax region's border is pinned to the skin, so
  paint it a little wider than the hollow; where it ends inside the
  hollow, the hem steps where free vertices meet pinned ones. The example
  bodice relaxes a strip 0.04 UV (about 6 cm) either side of the front
  centre of its nylon band, which then spans the cleavage, lifting up to
  15 mm.

#### Design

This is a static solve, not a cloth simulation: no time stepping, no
velocities, no gravity in v1. It is deterministic, and it converges to the
same shape every time.

- **Free vertices:** the garment vertices inside relax-flagged faces
  (or lofting ones, see Loft).
  Vertices on the region boundary stay pinned to the skin, which keeps them
  from drifting.
- **Energy per material:**
  - *membrane tension*: area or edge length, which pulls the cloth taut
    across hollows;
  - *bending*: dihedral or Laplacian, which makes stiff materials span wider;
  - *stretch limits*: edges may not exceed their conformed length × a
    material factor, so cloth can't lift arbitrarily far.

  Stitch edges get a lower stretch limit, so seams pull.
- **One solve per garment, mixed materials.** All relax-flagged faces of a
  garment are solved together. Each face and edge takes its parameters from
  its own material. Where leather meets nylon, the joining edge is shared
  and normally stitched, so the two materials pull on each other: a stiff
  leather cup holds the nylon next to it up.
- **Obstacle:** the skin only, offset by the face's own material thickness.
  Other garments are ignored.
  After each iteration, any vertex inside is projected out to its closest
  point on the offset surface, found with the body locator plus a local 3D
  search. Lifting is only *outward*: the result never presses into the body.
- **Solver:** projected Gauss–Seidel / XPBD-style constraint iterations with
  a fixed iteration count. `lib/physics` has an XPBD solver, and we may reuse
  its constraint patterns, but this is a separate, static, small problem and
  doesn't need its rigid bodies.
- **Output:** each free vertex's displacement from its conformed position,
  stored in its embedding triangle's local frame, so it travels with morph
  and skinning.
- **Stability:** a mesh-resolution cap (subdivide the relax region if body
  edges are too coarse to span smoothly) and a maximum-lift clamp per
  material.

- **Loft:** a material with `RelaxSpec.Loft` (cotton) relaxes wherever
  it is, flag or not, and is pinned in a band one triangle wide along its
  borders. Each membrane step pushes its free vertices out by Loft times
  their mean squared edge length (on the skin), eased off towards the
  lift cap: a pressure, so the cloth settles into a curve tighter than the
  body's. The push is scaled by what holds the cloth up. One part is how
  rounded the bed is under it: its mean curvature from the umbrella
  Laplacian, smoothed over 60 passes, full for a radius of 10 cm or less
  and a tenth for 20 cm or more. The other is a gather's slack: 40% times
  the square of (slack - 1)/0.8. The larger of the two applies. So cloth
  puffs over a bust and near a gathered edge, and lies close across a
  flat back. Its stretch limit is its ease (cotton 1.25), raised near a
  gathered edge to the gather's fullness, falling back linearly over three
  times its run (geodesic over the lofting edges). Lofting edges' stretch
  limits are solved exactly along the normals, 4 passes an iteration
  (`TestRelaxLoft`).

Expected behavior:
- *Nylon* over cleavage: high tension, almost no bending. A taut sheet
  between the breasts that is pinned at the edges of the relax region.
- *Leather*: high bending, so the cloth spans the small of the back and
  between the breasts as a smooth curved plate.

### Thickness, stitches and decorations (`dress.go`) — done (phase 6)

As built, thickness and dressing are one step, `Garment.Dress()`, which
returns a `Dressing`: drawable parts of fixed topology. Every point of every
part is a `Point`: a weighted sum of garment vertices (a barycentric point
in a garment triangle), lifted along the garment's normal there, and for
rigid parts moved sideways in that triangle's frame. `DressPart.Place`
evaluates the points on the garment as fitted each frame, so everything
follows relaxation, morphs, posing, ragdoll and jiggle without its own
skinning. Conform keeps the pattern's stitched edges (as UV segments) and
decorations on the `Garment` for it.

- **Parts:** one per geometry material, then the thread of each material
  with stitches, then one per trim style (kind `lace` or `frill`), then the
  decorations by kind (`rivet`, `brad`, `eyelet`) and the eyelets' holes,
  then one per lacing (kind `cord` or `ribbon`).
- **Trims:** trimmed segments are joined into lines like stitches and
  measured the same way. Each line gets a strip of three rows: inside the
  edge, on it, and out past it in the tangent plane. A trim is sewn to
  the cloth's inside: the inner row lies 2 mm in and 0.4 mm under the
  cloth, the edge row level with its inner face (under a thick
  material's rim), and the row past it 2 mm up, lifted further if, at
  rest, it would come within that of the skin or cloth under it
  (`TestTrimSewnUnder`). A point's `Frame` names two garment vertices
  whose chord sets the in-plane direction, so the strip stays flat where
  the hem turns. Frames are taken every 6 mm and blended (`Frame2`,
  `Mix`), and a point with one lifts along the mean of its own normal and
  its frame vertices'.
- **Frills:** a trim kind whose spec has a `Gather` is a gathered strip.
  Its folds are sampled along the line as a gathered edge's are, its rows
  five a fold apart, with a fourth point halfway out. Past the edge,
  points lift along the garment's normal: the seam's small folds (shaded
  by the shader from the strip's fold-phase UVs) fade out while waves
  twice as wide and deep take over at the free edge, which also flares
  off the body by a noisy fraction of the width (`TestDressFrill`).
- **Gathers:** each gathered line (its segments chained) makes a field
  over the cloth on its left: folds running back from it, about the
  material's `GatherSpec.Pitch` apart (cotton 12 mm, varied by noise
  along the line), as deep as holding the fullness takes (a zigzag:
  pitch/4 * sqrt(fullness^2 - 1)), dying out over the gather's run. The
  folds, where the mesh's median edge is under a quarter of a fold, move
  the garment vertices out (`Dressing.Lift`,
  applied by `Displace` before every part is placed, so stitches, trims
  and lacing ride on them). The gathered material's UVs become the fold
  phase and depth, from which the shader shades the rest: a bump and dark
  troughs. Where two lines' folds meet, the depth dies out first, as the
  phase jumps there.
- **Lacings:** a span's points blend the garment points at its two
  eyelets (`Point.V2`, `W2`), so it follows posing and morphs. At rest,
  it is lifted to clear what is under it: the cloth, or across a gap the
  skin plus 3 mm, for a garment under it. Its lift is the upper hull of
  those clearances along it, the shape of a string pulled tight over
  them. A cord is a six-sided tube; a ribbon a flat strip that narrows
  to the eyelet's hole at each end, every other span a little higher
  where they cross. Spans under the cloth aren't drawn.
- **Thickness** (`MaterialSpec.Thickness`; leather 2.5 mm): an outer face
  lifted by the thickness, an inner face at the garment (reversed), and a
  rim of quads along every edge where the material ends (hems and joins
  with another material). The rim has its own points, so it creases
  against both faces. Nylon stays a single surface.
- **Lift normals:** points are lifted along the garment's normals smoothed
  over 4 rings of neighbours (`Dressing.Normals`). Offset along the raw
  normals, the leather's outer face folded over itself where the corset
  follows the navel, a hollow tighter than its thickness. This replaces
  the curvature clamp in the design.
- **Stitch lines:** stitched segments are joined into polylines that end at
  free ends and at junctions (three or more segments). Each line is
  measured on the unmorphed skin in 0.3 mm steps. The first version took
  one scale per pattern segment, and the bodice's join, a single long UV
  edge meshed into 1.3 cm segments, got visibly uneven dashes. Thread goes
  on each side of the line that has cloth: dashes of the material's
  `StitchSpec` (nylon 3 mm long, 0.8 mm wide, 1.5 mm gaps, 3 mm in;
  leather 4 mm long, 1.2 mm wide, 2 mm gaps, 4 mm in, in a contrasting
  cream thread), centred along the line, stopping short at junctions so
  crossing lines meet at a corner. The step across the line is measured in
  the skin triangle under each point and smoothed along the line; unsmoothed,
  it is faceted and set stitches in and out by a millimetre.
- **Finding a side:** a point on a stitched line looks for the cloth just
  beside it. The nudge must exceed conform's snapping (it uses twice
  `snapDist`): conform moves hard-edge points onto nearby skin vertices,
  so the real edge can lie off the pattern line, and with a smaller nudge
  both sides of the bodice's join found the nylon.
- **Thread sides:** a seam between two pieces can show its thread on one
  side only. Each piece lists its stitched edges that are `Bare` on its
  side; conform turns that into `Stitch.Thread` (left and right of the
  segment), and dashes are left out where their side has none. The ridge
  stays on both sides. A `Bare` edge is directed (no thread on its left),
  which matters on a piece's interior lines, where the piece is on both
  sides; on a border edge either direction means this piece's side.
- **Seam ridge** (`RidgeSpec`; nylon 0.5 mm high over 2 mm, leather 1 mm
  over 3 mm): where both sides of a stitched line have cloth, a strip in
  each side's cloth part rises from the cloth to a crest 0.25 mm from the
  seam. Hems get thread but no ridge.
- **Decorations:** a rivet is a brass dome 0.3 of its diameter high; a brad
  a nickel head with a flat rim and a low dome; an eyelet a brass ring
  with a rolled lip, round a dark disc for its hole (part kind `hole`). A head is rigid: rings of
  points about its centre in the garment's tangent frame (`Point.Off`).
  The first version placed the rings by UV, and on the female preset,
  whose waist is narrower than the unmorphed body's, the heads came out
  25% taller than wide. Thread and cloth do stretch with the skin.
- **Cost:** about 9 ms to dress the bodice per skin, done with the
  conform on the background goroutine; placing it is about 1.4 ms per
  skin per frame on the morpher.
- **Not yet:** holes for leather stitching, beveled rims, and decorations
  on body paint. Leather conformed into the navel shows it, and the hem
  stitches dip there; painting the relax brush over it would bridge it.

### Body paint (`paint.go`)

Body paint is not geometry. Its pieces, and freehand strokes painted in the
UV view or on the 3D body, are **rasterized into a UV-space paint layer**.
The paint layer is composited over the baked skin (`lib/skin`'s output is
already in this UV layout). Paint has color, opacity and a gloss value, so it
can change both the albedo and the specular strength. Paint applied to a
piece triangle simply means "rasterize this area".

**As built (phase 4) — done:**
- **Layer:** `PaintLayer` is the skin texture's size (1024²). Each texel
  holds premultiplied linear colour, coverage, and gloss times coverage.
  Row 0 is at v = 1, as in the skin texture.
- **Order:** `Add` lays each worn garment's paint in equip order: first its
  body-paint triangles (in `MaterialSpec.Color` and `Gloss`, a satin red),
  then its strokes in order. Each coat is composited "over" what is there.
- **Strokes:** a stroke is a disc of its radius swept along its points,
  with the edge antialiased over a texel. Its coverage is the maximum over
  its segments, so a stroke that crosses itself is laid on once.
- **Triangles:** a texel's coverage is the fraction of a 4×4 grid of
  samples inside a piece's triangles. Triangles sharing an edge split the
  texels along it. The first version summed edge-distance coverage, which
  double-counts near shared vertices and left teeth along the edges.
- **Composite:** `Composite(base)` returns the painted sRGB texture and a
  linear surface image: red is coverage, green is gloss times coverage.
- **Viewer:**
  - A painter goroutine composites over the latest bake and builds both
    mip chains, about 35 ms in all; like the baker, only the latest
    request matters.
  - The skin meshes get the painted texture and the surface texture, a
    second material binding that every other mesh fills with 1×1 black.
  - The edited garment's paint is taken live from the editor, so strokes
    show as they are drawn.
  - Without layer maps the skin is a plain texture of the skin tint, so
    paint still has something to lie on.
- **Shading:** under paint, coverage blends the skin's diffuse wrap toward
  0.12, as the film scatters less. Gloss sets the highlight: strength
  0.03–0.7 and shininess 8–90, from matte to wet. Glossy paint also
  mirrors a sky gradient and the key light as a softbox, with Fresnel
  (0.06 straight on, rising at a slant). The lights ride with the camera,
  so on a flat belly seen straight on gloss shows little; it shows at the
  body's turning edges.
- **Not yet:** brush softness and per-piece paint colours (body-paint
  pieces all take the material's colour); paint at more than the skin
  texture's resolution; decorations on paint.

### Materials (`materials.go`)

| | Body paint | Nylon | Leather |
| --- | --- | --- | --- |
| Geometry | none (texture layer) | single surface | extruded, rims |
| Thickness | 0 | none, a single surface | 2.5 mm (`MaterialSpec.Thickness`) |
| Tension / bending | n/a | high / ~0 | medium / high |
| Stretch limit | n/a | 1.3× | 1.05× |
| Shading | over skin albedo + gloss (done, phase 4) | sheer, opacity 0.5 seen straight on (done, phase 7) | albedo + pebbled grain bump (done, phase 6) |

**Sheer nylon (phase 7) — done:**
- Shading: opacity rises toward grazing angles, as real hosiery denier does,
  with skin visible through it.
- Drawing: after the opaque pass, with depth test on, no depth write, and
  alpha blending.
- Skin under nylon is never hidden by the coverage cull.

As built:
- `MaterialSpec.Sheer` is a material's opacity seen straight on (nylon
  0.5, about 30 denier); nylon is no longer `Opaque`, so conform's
  coverage cull keeps the skin under it.
- The shader treats it as a thin layer letting through `1 - a0` of the
  light head-on and `(1 - a0)^(1/cos θ)` at angle θ, as the path through
  it grows: the cloth goes dark at its silhouette, as black hosiery does.
  The output is premultiplied (blend One, OneMinusSrcAlpha), so the sheen
  sits on top of whatever shows through. Opaque materials still return
  alpha 1.
- Sheer meshes are drawn in their own pass between the opaque meshes and
  the overlays, in mesh order (garments inner first), so overlapping
  sheer layers of different garments blend in that order. Thread, seam
  ridges on leather, and decorations stay opaque; a nylon seam's ridge is
  nylon too, so it is sheer.
- The sheen is broad and low (specular 0.14, shininess 24): stronger, it
  greyed the black knit to a haze.
- **Not yet:** thinning where the knit stretches (stretched nylon is more
  sheer), sheerness per garment (a denier setting), and sorting sheer
  layers of one garment that overlap themselves.

**Leather grain (phase 6):** procedural, in the shader. Cellular noise in
body UV (1,400 cells per UV unit, about a millimetre) gives pebbles parted
by creases. Its height bumps the normal through screen-space derivatives
(bump mapping without tangents), and darkens the creases. It fades out
where cells shrink below a pixel, which would only shimmer. Thread is
matte, metal sharp and bright.

**Materials for a dirndl's top** (the materials-library work; its open
points are in [materials-library.md](materials-library.md)):
- **Instances:** a pattern's materials are kind-and-colour pairs
  (`Material{Kind, Color}`); `Material.Spec` gives an instance's spec, with
  thread dyed to match where the kind's `StitchSpec.Tone` is set.
- **Canvas:** opaque, 1.2 mm thick, stretch cap 1.02, tension 0.6, bend
  0.08, bridge 8 mm; matte (wrap 0.25, specular 0.06). A coarse, uneven
  plain weave of threads about 1 mm apart (each thread thicker or thinner,
  with slubs) bumps the normal and darkens between threads, fading to its
  mean shade as a thread nears a pixel. Default colour a dirndl red.
- **Cotton:** thin, soft and matte (off-white), with a `GatherSpec` (folds
  12 mm apart, 40% varied) and a loft (see Relaxation). Its weave is too
  fine to show, so its UVs carry the gathers' fold phase and depth for the
  shader.
- **Lace** (a trim kind): openwork in the shader, alpha-tested: a scalloped
  edge, a header with eyelets, a flower motif, and a net that closes up in
  the distance. It repeats every 6 cm, a whole number of times on a closed
  loop.
- **Frill** (a trim kind): fine cotton, 3 cm wide, 15% sewn on, with its
  own `Gather` (folds 10 mm apart), `Fullness` 2 and `Flare` 0.25; shaded
  like a gathered material (see Frills under Thickness, stitches and
  decorations).
- **Lacings:** a cord is a six-sided tube with twisted strands in the
  shader; a ribbon a flat satin strip that narrows into the eyelets.

Material parameters live in a small Go table first. They move to data only
if we find we want to tweak them often.

### Viewer: clothing construction mode — done (phase 3)

As built:
- **C** toggles construction mode on the `-edit` garment (default
  `untitled.garment`, made on the first Ctrl+S); `-construct` starts in it.
  (Since folded into the panel's Garment mode, which loads and edits
  several garments: docs/viewer-ui.md.)
  The window splits into the 3D body (left), the UV view (middle) and the
  slider panel (right), whose status lines become the editor's.
- **UV view:** drawn on the CPU (`uvview.go`) into an image uploaded like
  the panel, not a new GPU pipeline. The backdrop (dimmed skin texture,
  island borders, and the body's triangles once zoomed in) is cached until
  the view moves. Pieces are filled by material, relax triangles hatched,
  stitched edges dashed green, overlapping pieces outlined red, rivets
  drawn as rings. Wheel zooms, middle-drag (or right-drag in tools that
  don't use the right button) pans, F fits.
- **Pieces** are `clothing.Outline`s: a polygon, stitched flags per edge and
  a triangle size. `Outline.Mesh` (`lib/clothing/mesher.go`) splits the
  edges, puts points on a triangular grid inside, and makes a constrained
  Delaunay triangulation. A remesh keeps triangle attributes (material,
  relax) by triangle centre, so moving a point doesn't lose brush work;
  then each region takes the material covering most of it. A
  loaded piece's outline is recovered from its border loop and its
  straight runs merged.
- **Tools:** N piece (click points; click the first or Enter closes), E
  edit (drag points, moving coincident points of other pieces with them;
  Ctrl+click starts new edges (below), Ctrl+click twice on an edge adds a
  point to every piece sharing that edge;
  Delete removes a point or the piece; M sets the selected piece's
  material), R relax brush, A materials (below), S stitch
  (toggles an edge on every piece sharing it), D decor (rivets, brads,
  eyelets), G guides, P paint, B trim (lace on free edges), J lacing
  (through eyelets), H gather (edges into folds). `,`/`.`
  change the triangle size, `[`/`]` the brush radius, and both are also
  sliders on the panel's Clothing tab (they never morph the body). T makes
  the relax brush paint single triangles, highlighting the one under the
  pointer. Ctrl+Z / Ctrl+Y undo and redo (whole-state snapshots), Ctrl+S
  saves.
- **Help:** the panel lists every key on its own line and wraps long lines;
  the status area grows and the slider list moves down to fit. The relax,
  stitch and decor tools say what they do on the body.
- **Seams within a piece:** in the stitch tool, dragging from one point of
  a piece's outline to another splits the piece there, into two pieces
  joined by a stitched seam. An end on an edge adds a point there, to
  every piece sharing that edge. Both halves are meshed again with the
  piece's materials and relax marks, and each keeps the decorations on it.
  The two ends must not be neighbouring points, and the line must stay
  inside the piece. In a mirrored pair the twin is split too. A click
  (no drag) still stitches the edge.
- **Thread sides:** clicking a seam between two pieces steps it from
  unstitched to thread on both sides, on the clicked side only (the piece
  under the pointer), on the other side only, and off again. Hems just
  toggle. The UV view draws thread as a dashed line just inside each
  piece, and a seam with no thread on a piece's side as a solid line.
- **New edges:** in the edit tool, Ctrl+click on a point or an edge of a
  piece (outline or line) starts a path; each click adds an edge, and a
  click that lands on a piece's outline or one of its lines ends it (an
  end on an edge or segment adds a point there). Enter or a right-click
  stops it where it is, Backspace takes a point back, Esc abandons it.
  - Inside a piece, the path becomes one of its **lines**
    (`Outline.Lines`): a polyline the mesh follows, its points split to
    the triangle size, inserted, and its edges recovered by flipping and
    fixed (`mesher.recover`); grid points keep clear of it as of the
    border. A line may stop inside the piece. Lines are saved as
    `Piece.Lines` and chained back on load, split where lines meet. The
    stitch tool stitches a line segment like a seam (both sides, the
    clicked side, the other side, off): thread along a line of one piece,
    detail across it, or the boundary between two materials.
  - Outside every piece, from one point of a piece's outline to another,
    the path **extends the piece** with the panel between it and the
    outline; of the two arcs of the outline, the one giving a panel that
    overlaps no piece and grows the piece is taken (the smaller panel if
    both do). The old outline there stays as a line, keeping its stitching
    (a hem becomes a seam inside the piece). In a mirrored pair the twin
    follows.
  - Anything else (a path leaving a piece, or a panel that doesn't come
    back to its piece) is refused and undone. Sewing a piece in two
    hands each line to the half it is in, and refuses a seam crossing one.
- **Decorations** (phase 6): click places the kind chosen on the Clothing
  tab: a rivet, a brad (drawn as a double ring in the UV view) or an
  eyelet (a triple ring); right-click removes one, and
  a drag moves one, onto another piece too (dropped off every piece, it
  goes back). Each change rebuilds the garment. In mirror mode the mirror
  image is placed, moved and removed with it. Lacing through a moved
  eyelet follows it; one through a removed eyelet skips it.
- **Lacing:** a click on an eyelet starts a lacing, and each click on
  another adds it (Ctrl+click: the span to it goes under the cloth); a
  click off the eyelets, Enter or a right-click finishes, Backspace takes
  back the last eyelet. A click on a span selects its lacing, which the
  Clothing tab restyles (kind, colour, width); Delete or a right-click
  removes it.
- **Snapping,** within 9 px, in order: outline and line points, their seam
  partners, island border vertices, outline edges and line segments,
  island borders. Alt turns it off.
  Hovering a border shows the matching point on the partner island.
- **Mirror:** Y gives the selected piece a mirrored twin, which is rebuilt
  from it after every edit (either can be edited). X is mirror mode: new
  pieces, brush strokes and rivets get mirrored too. A piece across the
  centre line is refused, as its own mirror.
- **3D drawing:** with Shift held, the pointer over the body acts in the
  editor at the UV point it hits (a ray cast against the posed skin).
- **Recompile:** each committed edit (mouse release, or a key) conforms the
  garment to every skin on a worker goroutine (about 50–300 ms); the result
  replaces the garment's meshes in the wardrobe. The wardrobe is guarded by
  a lock and a version number, so the morpher never uploads garments packed
  before a change into meshes made after it. Removed meshes are freed a few
  frames later.
- **`-capture` is headless:** it makes its own Vulkan device and needs no
  window, so it works with the screen locked. With `-construct` it shows
  the body, the UV view and the panel; `-uvfocus u,v,zoom` frames the UV
  view.
- **Example:** `data/garments/bodice.garment` (leather corset, nylon bust
  band stitched to it, rivets, a relaxed patch over the cleavage) is
  authored by `tools/mhviewer/examples_test.go` through the editor's own
  operations, and checked against them (`-update` rewrites it). So is
  `data/garments/bodypaint.garment`: a body-paint band round the hips and
  mirrored strokes over the belly.
- **Paint tool (P):**
  - A left-drag paints a stroke, in the map or on the body with Shift.
    Points are added every 0.3 radius. A move longer than 0.05 UV, such as
    across a seam when painting on the body, starts another stroke.
  - Right-click removes the last-painted stroke under the pointer.
  - M, O and I step through the colour, gloss (satin, gloss, matte) and
    opacity (100, 60, 30%) palettes. `[` and `]` set the width.
  - In mirror mode a mirrored stroke follows. A stroke is one undo step.
  - Paint edits don't conform the garment again.
  - Body paint is also a material for pieces (M in the edit tool, or the
    material tool).
- **Materials by region (A):**
  - A material covers a whole region of a piece: an area its outline and
    interior lines enclose (`Piece.Regions`, triangles joined across every
    edge not on a line; a dangling line splits nothing). Triangulation
    edges line up with nothing on the body, so a material boundary is a
    line the artist draws (Ctrl+click in the edit tool).
  - A click inside a region, or on the outline or line around it within
    the snapping radius, selects it. The selection is outlined in the UV
    view, and the region under the pointer is traced as it moves.
  - The panel's Clothing tab, which the tool brings up, has a button per
    material, the region's lit. M picks the next. Right-click or Esc
    deselects. In mirror mode the region at the mirror image follows.
  - The selection is a piece and a point in the region, so it survives a
    remesh. Setting a material is one undo step.
  - `Outline.Mesh` and loading even out materials per region (by area),
    so older files painted per triangle come in one material per region.
  - A mirrored twin takes the materials of the regions at its mirror
    image, not the material for new pieces.
  - The buttons choose the region's kind; a colour picker under them its
    colour (see [materials-library.md](materials-library.md)). The
    pattern's materials are kind-and-colour pairs, so regions of one kind
    can differ in colour. Other parameters (leather thickness, grain) may
    join them later.

Not yet: a file name prompt (the file is the
`-edit` path); stage caching in the compile loop (there is one stage so
far); other equipped garments are drawn normally rather than dimmed.

#### Design

- **Mode:** a new panel tab and a key (e.g. `C`) toggle construction mode.
  The window splits:
  - **left:** the 3D view with the garment being edited, and any other
    equipped garments shown dimmed;
  - **right:** the UV view.
- **UV view rendering:** a new minimal 2D pipeline (`gpu2d.go`) for crisp
  pan and zoom: flat-colored triangles plus screen-space thick lines. It
  shows:
  - the skin texture as a backdrop, dimmed;
  - the body UV wireframe, faint;
  - the island borders, with the matching seam partner highlighted on hover;
  - the pieces, colored by material;
  - hard edges in bold and stitched edges dashed;
  - relax-flagged triangles hatched;
  - decorations as icons.
- **Tools:**
  - **Piece:** click points to draw a polygon, which is then triangulated
    (constrained Delaunay with a target edge length).
  - **Edit:** move vertices, split edges, delete.
  - **Material:** select a region (an area the outline and lines
    enclose) and set its material.
  - **Relax brush:** turn the relax flag on or off per triangle.
  - **Stitch:** click edges to mark them stitched.
  - **Trim** (key B): click a free edge to put a lace trim on the run of
    edges to the next corner (Ctrl+click: one edge). The Clothing tab sets
    the trim's kind, colour and width. See
    [materials-library.md](materials-library.md) for how lace is dressed
    and drawn.
  - **Decor:** click to place a rivet, brad or eyelet.
  - **Lacing** (key J): click eyelets in turn to lace a cord or ribbon
    through them.
  - **Gather** (key H): click an edge to gather the run to the next
    corner, on a seam the side clicked; the Clothing tab sets the
    fullness and the folds' run. The Clothing tab shows each of these
    tools' settings while the tool is active.
  - **Paint:** freehand body-paint strokes.
- **Snapping:**
  - to body vertices and edges, within a few pixels;
  - to the seam partner when a point lands on an island border;
  - mirror mode, which edits a piece and its reflection together.
- **3D drawing:** in the Piece, Paint and Decor tools, a click on the 3D
  body is raycast to a UV point and acts like a click in the UV view.
- **Compile loop:** every edit marks the garment dirty, and the garment is
  recompiled in the background like the existing `morpher`. Order: conform →
  relax → thicken → dress, run on the current rest body, then skinned every
  frame like the eyes. Cache by stage: material or stitch edits reuse the
  conform result where possible.
- Undo and redo, and save and load: Ctrl+S, and a file name prompt in the
  panel.
- New flags:
  - `-garment a.garment,b.garment` equips garments in that order;
  - `-edit a.garment` opens one in construction mode;
  - `-capture` works with both, for headless screenshots and regression
    images.

**Skins:** the viewer's default skin becomes the female skin (`-skin`
already exists). Garments fit whichever skin is shown, because the `Surface`
is built from it. When you switch skins, the garment is recompiled against
the new surface. The shared UV layout makes the pattern carry over, with
small differences where the two meshes' seams differ.

### Guides: 3D placement aids (`guide.go`, editor `guides.go`) — done (phase 8)

Some garments are easiest to place in 3D: a collar sits where a plane
through the neck meets the skin, a bracelet where one cuts the wrist, a
belt between two planes across the hips. On the UV map those lines are
hard to guess, because the islands are split and stretched. Guides are
shapes placed in the 3D view whose intersection with the skin is drawn on
the UV view, for drawing pieces against.

Design:
- **Kinds:** a plane to start with (a centre and a normal). Other shapes
  could come later if wanted, such as a cylinder for a sleeve hem, or a
  sphere around a point. A pair of parallel planes makes a band, for belts
  and cuffs.
- **Placement:** a guide tool in construction mode. Shift+click on the
  body puts a plane through the point hit, facing the camera or across the
  nearest bone. Handles or keys then move it along its normal and tilt it.
  The 3D view draws it as a translucent quad clipped to the body's
  neighbourhood.
- **Attached to the body:** a guide is stored relative to a bone, as an
  offset in its rest frame, so it follows changes of body shape and stays
  meaningful when the pattern is fitted to another body. It is cut against
  the rest-pose skin, like conform.
- **Intersection:** each skin triangle the plane crosses gives a segment,
  from the two edges it cuts. The ends are barycentric points of the
  triangle, so they map to UV through the triangle's own UVs. That splits
  the curve at island borders by itself, and the seam partners match.
  Segments are chained into polylines per island.
- **UV view:** guides are drawn as lines in their own colour, and the
  snapping order gains guide curves (points where they cross island
  borders, then the curves) after outline points. A piece drawn by clicking
  along a guide therefore follows the cut.
- **Help beyond drawing:** the status line shows the curve's 3D length,
  for example the neck's circumference at the collar. "Band from guides"
  makes a piece between two guides directly, closing it across island
  borders where needed (or one piece per island).
- **Saving:** guides go in the garment's JSON header as optional entries
  (kind, bone, offset, normal). They are an authoring aid only: conform
  and dressing ignore them.

As built:
- **Guide** (`lib/clothing/guide.go`): a plane through the point `T` of
  the way along a bone, moved by `Offset` (meters, rest pose), facing
  `Normal`. `Plane` gives the centre and normal on a body's `Bones` (its
  rest-pose bone ends), so a guide follows the body's shape: the centre
  rides on its bone. `Across` makes one through a skin point facing along
  the nearest bone; `Moved` and `Mirrored` (.L and .R swapped) move it.
  Guides are held only to the body's large bones (`BodyBones`): the face
  rig, the fingers and the toes would be nearer the skin at the neck or
  the wrist than the bone that matters there.
- **Cut** (`Surface.CutPlane`): every skin triangle with vertices on both
  sides gives a segment between the two edges it crosses, its ends kept
  as barycentric points (`SurfacePoint`), so each maps to UV through that
  triangle's UVs. A plane cuts the body in several places (at the waist
  it also cuts both arms), so only the connected cut nearest the centre
  is kept; segments join into one body-wide cut through shared vertex
  edges, then into `GuideCurve`s per island through shared UV edges. Open
  curves end on island borders, matching across seams. Each curve has its
  length on the body.
- **Editor** (G): a click on the skin, in the map or on the body with
  Shift, places a guide across the nearest bone. A click on a guide's line
  selects it (Ctrl adds a second), a drag moves it along its normal to the
  body point under the pointer, a right-click or Delete removes it. Up and
  Down move the selected guides 5 mm along their normals, Left/Right tilt
  them 5° about the body's left-right axis and Page Up/Down about its
  front-back axis. In mirror mode a new guide gets its mirror image, and
  moves of either go to both.
- **Parallel guides:** L locks the selected guides together (`Parallel`, a
  lock group saved with each guide): the others turn to the first one's
  normal, each about its own centre, and from then on tilting any of them
  tilts them all, while each still moves along the normal on its own. L on
  guides locked together (or on one locked guide) unlocks them. In mirror
  mode their mirror images are locked as a group of their own, and follow. Guides are cut against the current body
  shape's rest-pose skin (the viewer's morpher hands it over, fitted to
  each skin), so their lines move on the map when the body changes shape;
  pieces don't. Every edit is an undo step. The status lines give each
  selected guide's bone and cut length (the neck about 31 cm, the waist
  about 68 cm on the unmorphed body).
- **UV view:** guide lines in magenta (selected ones pale), in every tool.
  Snapping gains a guide's ends on island borders (after seam partners)
  and its lines (after outline edges and lines).
- **Bands:** Enter, with two guides selected, makes a piece on each island
  that both cross from border to border: the two curves (thinned to
  2e-5 UV), joined along the island's border loop between their ends. An
  island one guide goes all round (a closed curve, which would make a
  ring) or crosses twice is skipped, with a message.
- **3D view:** each guide's cut is a thin tube on the posed body, 1.2 mm
  off the skin, and its plane a 24 cm square frame with a 4 cm arrow
  along its normal, both held to the bone so they follow the pose. They
  are drawn with depth, as there is no translucent pass yet (phase 7):
  the frame shows where it is outside the body.
- **Not yet:** other shapes (cylinders, spheres), handles in the 3D view,
  and a ring band where a guide goes all round one island.

## Phases

Each phase ends with tests passing and a `-capture` screenshot.

1. **Surface and garment I/O.** (done)
   - Work: `surface.go` for hm08 and the female skin (UV weld, locator,
     seam pairing, mirror map, composed influences); `pattern.go`;
     `format.go`.
   - Tests:
     - every island border edge pairs with exactly one partner, on both
       skins;
     - mirror map round-trips;
     - locator round-trips UV → bary → UV;
     - garment file round-trips;
     - a corrupt garment file gives an error, not a panic.
2. **Conform.** (done)
   - Work: `conform.go` and `garment.go` `Fit`/`FitPosed`.
   - Tests:
     - watertight: every non-hard edge has exactly two faces;
     - UV area of the garment equals the pattern area clipped to the
       islands;
     - a piece crossing the spine seam has no gap.
   - Viewer: make the female skin the default; load a tube-top `.garment`
     (written by a small generator in a test, since the format is binary)
     with `-garment`, and draw it opaque on the skin with the coverage cull,
     following pose, ragdoll and jiggle, on both skins.
3. **UV editor.** (done)
   - Work: split view, 2D pipeline, Piece and Edit tools, material and relax
     brushes, snapping, seam partners, mirror, undo, save. Live recompile.
   - Exit criterion: the example garments can be authored in the viewer.
4. **Body paint.** (done)
   - Work: paint layer rasterization and compositing, stroke tool, 3D
     painting.
   - Tests:
     - a stroke covers its swept discs once, corners included;
     - paint over paint composites "over";
     - a body-paint piece is solid across its shared edges, with its area;
     - composite leaves unpainted texels alone;
     - the paint tool's strokes, mirror, jumps, removal, undo and save.
5. **Relaxation.** (done)
   - Work: `relax.go` with nylon parameters.
   - Tests:
     - no vertex inside the body;
     - pinned boundary unchanged;
     - deterministic output;
     - a cleavage bridge on the female preset lifts in the cleft and stays
       on the skin outside it.
6. **Thickness, stitches, decorations, leather shading.** (done)
   - Work: `dress.go` (thickness too), stitch stiffness in relaxation,
     leather grain, thread and metal shading, brads in the editor.
   - Tests:
     - every point lands at its lift from the garment;
     - leather has an outer and an inner face per triangle and a rim;
     - thread runs at its inset from a stitched edge, ridges stay on the
       seam;
     - decoration heads are round and their size on a squashed body;
     - a stitched hem is never looser than a plain one;
     - deterministic.
7. **Sheer nylon.** (done)
   - Work: translucent pass and grazing-angle opacity.
8. **Guides.** (done)
   - Work: guide planes placed in the 3D view, held to bones, cut against
     the rest skin, drawn and snapped to in the UV view; curve length;
     band from two guides; saved in the garment header.
   - Tests:
     - the cut of a plane through the neck makes closed loops on the body,
       with segment ends matching across seam partners;
     - every UV point of the curve maps back to 3D within tolerance of the
       plane;
     - a guide held to a bone follows a change of body shape;
     - guides round-trip through the garment file, and conform ignores
       them.
   - Viewer: a capture of a collar drawn against a neck guide, in both
     views.

Phases 1–2 are the risky geometry. Phase 3 is the most code. Phases 4–8 are
fairly independent once 1–3 exist.

## Risks and open points

- **Overlay robustness.** Near-degenerate intersections, where a pattern
  vertex lands almost on a body edge, are the classic failure. Mitigations:
  snapping, topological vertex keys, and fuzz tests with random pieces.
- **UV distortion.** Cut lines are straight in UV, as agreed, but stitch
  strips and leather grain need real 3D lengths. Their spacing is computed
  from 3D edge lengths, not UV.
- **Relaxation and skinning.** Offsets are stored in the local frame of one
  embedding triangle. Large bridges over joints, such as nylon between the
  legs, may tear or sag when the body is posed. We accepted this limit, and
  we'll watch the crotch and the armpits.
- **Garments clashing.** Garments are deliberately independent. Two
  skin-tight garments on the same area rely on the equip-order offset, and
  a relaxed or thick garment can pass through another. If this becomes a
  problem, the natural next step is to relax a later garment against the
  fitted shape of the earlier ones.
- **Skin variants.** The female skin's seams differ slightly from hm08's
  (around 100 vertices with a different number of UV copies). A seam weld
  that works on one skin can leave a small gap on the other. We test the
  example garments on both skins.
- **Texture coordinates for the garment.** Leather grain or nylon weave in
  body UV would stretch with the UV distortion. v1 uses body UV scaled per
  island by texel density. A per-piece flattening (LSCM) is a later option.
