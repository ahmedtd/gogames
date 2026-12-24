# Materials library: tracker

The work to widen the materials artists can draw garments in, aimed first
at a dirndl's top: a canvas bodice, a gathered cotton blouse, lacing
across the front, and lace trim. This file tracks it across sessions; the
design of the pipeline it builds on is in
[parametric-clothing.md](parametric-clothing.md).

## Decisions (agreed)

- **No back-compatibility.** There are no garment files outside the
  repo's examples. Format changes bump `GarmentVersion` and the examples
  are regenerated (`go test ./lib/clothing ./tools/mhviewer -run
  Example -update`).
- **Colour per region.** A pattern's materials are kind-and-colour pairs
  (`clothing.Material`); a region picks one, so two regions of one kind can
  differ in colour.
- **Game budgets.** Garments go into a game: geometry stays coarse, and
  detail (folds' highlights and shadows, weave) goes into shading where it
  can.
- **Gathers from hints.** Gathered cloth is not simulated. The artist marks
  gathered edges and a fullness; the pipeline makes plausible folds, with
  repeatable random variation in their widths so they don't look regular.
  A buckling solver is not planned.
- **Skirts later.** A skirt hanging free of the legs needs drape, which the
  skin-bound pipeline doesn't have. It is a separate step after the top's
  materials.

## Steps

Each step ends with tests passing and a capture.

1. **Material instances and canvas.** (done)
   - `clothing.Material{Kind, Color}`; `Pattern.Materials` is a list of
     them; `MaterialKind` gives a kind's spec, `Material.Spec` an
     instance's (its colour, and thread dyed to match where the kind's
     `StitchSpec.Tone` is set). Format version 2.
   - Canvas: opaque, 1.2 mm thick, stretch cap 1.02, tension 0.6, bend
     0.08, bridge 8 mm; matte (wrap 0.25, specular 0.06); a coarse plain
     weave of threads about 1 mm apart, uneven (each thread thicker or
     thinner, with slubs along it), as a bump and a darkening between
     threads, which fades by the pixel's size on the body (nearer to a
     pixel it beats into moiré) to its mean shade; thread a 0.6 shade of
     the cloth. Default colour a dirndl red.
   - Editor: the material tool's buttons choose the region's kind, a
     colour picker its colour, and "Usual colour" resets it. A new kind
     keeps a region's own colour; a region in its kind's usual colour
     takes the new kind's. A run of colour edits (a drag in the picker) is
     one undo step. The editor keeps unused materials until it builds the
     pattern, which keeps only those in use. The UV view fills regions in
     their colour.
   - Tests: `TestMaterialSpec`, `TestValidateMaterials`, `TestDressColors`
     (lib/clothing); `TestRegionColor` (viewer).
   - Follow-ups (done): stiff cloth no longer creases into the vulva (the
     relax solver's bed: slits closed, small hollows filled up to a
     material's `Bridge`; see the design doc's relaxation notes), and the
     weave is coarser and uneven so it reads at a normal viewing distance.
   - Follow-up (open): stiff cloth squashing soft tissue. See the open
     points.
2. **Edge trim: lace.** Done.
   - `Pattern.Trims` holds trim styles: a kind (only `lace` so far), a
     colour and a width (up to 10 cm). `Piece.Trimmed` lists the trimmed
     border edges and their style. Format version 3.
   - The trim tool (key B) works like the stitch tool: a click trims the
     run of free edges to the next corner, Ctrl+click one edge, and a
     click on an already-trimmed run or a right-click takes it off. Seams
     between pieces can't be trimmed. The Clothing tab sets the kind,
     colour and width, and restyles the selected run.
   - Dressing: a strip per trimmed line. It starts just inside the edge
     (an overlap of 15% of its width, 0.8 mm above the cloth) and stands
     out past the edge in the body's tangent plane. The strip's direction
     is a chord along the hem (12 mm each way), so it doesn't fold where
     the hem turns.
   - Lace's openwork is in the shader and alpha-tested: scalloped edge,
     header with eyelets, flower motif, and a net that closes up in the
     distance. The pattern repeats every 6 cm, rounded to a whole number
     on a closed loop.
   - The bodice example has lace along the bust band's top hem.
   - Limit: the bodice's back top edge is where the band meets the
     island border to the arm (the back halves are turned in UV; see the
     design doc's "straight in UV on the back"). It isn't an outline edge,
     so it can't be trimmed or stitched. Allowing trims on clipped island
     borders, or a level-line edge tool, would fix it.
3. **Eyelets and lacing.** Done.
   - An eyelet decoration: a brass ring with a rolled lip round a dark
     hole. The decor tool places the kind chosen on the Clothing tab
     (Ctrl+click no longer places a brad).
   - `Pattern.Laces`: each a kind (`cord` or `ribbon`), a colour, a width
     and the UV points of the eyelets it goes through, in order, with a
     flag per span for spans under the cloth (not drawn). Format version
     4. A lacing through a missing eyelet skips it.
   - Dressing: a span blends the garment points at its two eyelets, so it
     follows the garment. At rest it is lifted to clear the cloth, or the
     skin plus 3 mm over a gap, along the upper hull of those clearances:
     taut, like a string pulled over them. A cord is a six-sided tube
     with twisted strands in the shader; a ribbon a flat satin strip that
     narrows into the eyelets. Both dip into the eyelets' holes.
   - The lacing tool (key J): click eyelets in turn; Ctrl+click for a
     span under the cloth; a click off the eyelets, Enter or a
     right-click finishes. A click on a span selects its lacing for the
     Clothing tab's kind, colour and width; Delete or a right-click
     removes it.
   - Example: `lacedbodice.garment`, a canvas bodice in mirrored halves
     open down the front, with five eyelets a side and a cream cord in a
     zigzag.
   - Limits: the clearance is computed at rest, so a pose that folds the
     body under a span can bring it close; the cord's cross-section lies
     in the body's tangent plane, so it flattens a little where it dips
     into an eyelet. Still to come: the bow and the hanging ends, which
     need some idea of hanging in a pose.
4. **Gathered cotton.** Done.
   - `cotton`: a thin, soft, matte cotton (off-white), with a
     `GatherSpec`: folds 12 mm apart, varying 40% either way. Its weave is
     too fine to show, so its UVs are free to carry the folds.
   - Loft (`RelaxSpec.Loft`, cotton 12): cotton relaxes wherever it is,
     with no relax flag, and puffs out as if filled with air: the relax
     membrane gets an outward push, so the cloth settles into a curve
     tighter than the body's, spanning the cleavage and the hollow under
     the bust. It is held flat to the skin in a band one triangle wide
     along its borders, where it is sewn, gathered or tucked, so the trims
     past its edge stay on the skin. It has ease (stretch up to 1.25), and
     near a gathered edge its edges may stretch up to the fullness, falling
     back over three times the run. The push eases off towards the lift cap
     (4 cm), so the cloth rounds over instead of flattening on it. Over
     lofting edges the stretch limit is solved exactly along the normals,
     4 passes an iteration, as the push would otherwise outrun it.
     The loft's strength may need tuning later.
   - Loft follows the body: air doesn't hold a blouse up, the body and
     the gathered fabric do. With an even push the flat back puffed
     into two cushions higher than the front. The push is now full where
     the bed under the cloth is rounded (a radius of 10 cm or less,
     smoothed so it spreads from the bust to the cloth hanging off it)
     and a tenth where it is flat (20 cm or more). Near a gathered edge it
     gets up to 40% from the gather's slack, falling off as its square.
     `TestRelaxLoft` checks that the ungathered tube top puffs at least
     twice as much in front as at the back, and that gathering adds to
     the mean lift.
     - Tried first: capping the lift by distance from the held edges.
       It flattened the back, but the bust sits a few cm above the
       bodice's edge, so the front clung again.
   - Gathered edges: `Pattern.Gathers` (fullness, run) and
     `Piece.Gathered`, set with the gather tool (key H) on runs of edges,
     a seam's clicked side only. Format version 5.
   - Folds: phase along the gathered line with noise in the spacing and
     depth; depth from the fullness (a zigzag holding the extra cloth),
     dying out over the run. Geometry takes the folds only where the mesh
     can hold them (its median edge under a quarter of a fold); the shader
     shades the rest from the part's UVs (fold phase, depth). The folds
     displace the garment before its parts are placed, so stitches, lace
     and lacing ride on them.
   - Example: `dirndltop.garment`, the laced bodice with a cotton blouse
     above it and in its front opening, gathered and lace-trimmed along
     the neckline.
   - Limits:
     - At the default triangle size the folds are shading only, so the
       gathered edge's outline stays smooth; a finer mesh near it shows
       them in the outline.
     - Folds run straight back from the edge; they don't merge or fan
       out.
     - Where a line's nearest point jumps (a concave corner, or a UV seam
       crossing a gathered line) the fold phase jumps too.
     - The loft spans the bust's contact points, the nipples, from the
       neckline: they still tent the cloth a little there. See the squash
       open point.
     - Another garment over lofting cloth isn't known to the relax solve:
       cotton under a bodice would puff through it. A blouse that runs
       under the bodice needs the covered part pinned (a different
       material, or a piece edge at the bodice's).
     - The loft is a push per vertex scaled by its squared edge lengths,
       so the shape depends a little on the mesh: lifts vary between
       neighbours where the cut leaves uneven triangles.
5. **Frill trim.** Done.
   - `frill`, a second trim kind (the trim tool's kind buttons): a strip
     of fine cotton, 3 cm wide by default, 15% of it sewn onto the cloth.
     `TrimSpec` gains `Gather` (folds 10 mm apart, 40% varied), `Fullness`
     (2) and `Flare` (0.25 of the width past the edge).
   - Reusing step 4: the folds' phase and depth come from the same
     sampler as a gathered edge's (`sampleGather`). The rows are close
     enough to hold them (five a fold, so about 1.2 mm apart, where lace
     has one every 6 mm), with a fourth point halfway out. Small folds at
     the seam open out into waves twice as wide and deep at the free
     edge. The free edge also flares off the body, by an amount that
     varies with noise along it. The strip's UVs are a gathered
     material's (fold phase, depth), so the shader shades the small
     folds; the waves are in the geometry.
   - Limits:
     - The fullness, fold spacing and flare are the kind's, not settable
       per trim yet (the trim's settings are colour and width).
     - A frill has five times the rows of lace (one every 1.2 mm of
       edge): fine for a neckline, costly round a long skirt hem.
     - The waves lift along the garment's normal only, so the free edge
       doesn't move sideways; and a frill doesn't hang under gravity.
     - Where two lines end together (a seam where the pattern wraps
       round, as at a neckline's back), the waves and flare taper to
       nothing over a fold, so the ends meet flat, at an angle.
   - Every trim is sewn to the cloth's inside: its sewn-on row lies 2 mm
     in, just under the cloth, and it comes out from under the edge level
     with the cloth's inner face, so on leather or canvas the rim shows
     above it. Past the edge it is lifted 2 mm (was 0.8) and, at rest, clear
     of the skin or cloth under it. Its outward direction is taken from
     garment vertices on the hem every 6 mm and blended between, and it
     lifts along the mean of its own normal and those vertices': a frill's
     close rows otherwise showed each switch of vertices, and the noise
     of the slivers a cut leaves along a hem, as tears.

## Open points

- **Squash under stiff cloth.** Canvas and leather should flatten the
  nipples and press the breasts slightly. The relax bed is the place: it
  is the skin smoothed, so far only upwards (filling hollows); letting it
  also go down, by up to a per-material depth (a few millimetres for
  nipples, less for the breast), would press stiff cloth into soft tissue
  where the skin pokes up. Needed with it: the depth tapering to nothing
  at the region's pinned border; and the skin under the cloth hidden (the
  coverage cull) or pushed in with it, or it pokes through. Only relaxed
  regions would squash, unless stiff materials are made free everywhere.

- Canvas weave and leather grain follow body UV, so their direction and
  scale bend with the UV layout's distortion; a per-piece flattening would
  fix it (see the design doc's risks).
- Embroidery on canvas (the dirndl's hem band) is not planned yet; it would
  likely be a texture or a trim kind.
- Should the material tool also set parameters other than colour (a
  canvas's weight, a ribbon's width)? Not until a garment needs it.
