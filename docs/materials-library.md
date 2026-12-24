# Materials library: tracker

Open work on the materials artists can draw garments in, aimed first at a
dirndl's top. The five steps for the top (material instances and canvas,
lace trim, eyelets and lacing, gathered cotton with loft, frill trim) are
done. They are described in [parametric-clothing.md](parametric-clothing.md)
(Materials, Relaxation, and Thickness, stitches and decorations) and in
the git history. The examples are `lacedbodice.garment` and
`dirndltop.garment`.

## Decisions (agreed)

- **No back-compatibility.** There are no garment files outside the
  repo's examples. Format changes bump `GarmentVersion` and the examples
  are regenerated (`go test ./lib/clothing ./tools/mhviewer -run
  Example -update`).
- **Game budgets.** Garments go into a game: geometry stays coarse, and
  detail (folds' highlights and shadows, weave) goes into shading where it
  can.
- **Gathers from hints.** Gathered cloth is not simulated. The artist marks
  gathered edges and a fullness; the pipeline makes plausible folds, with
  repeatable random variation. A buckling solver is not planned.
- **Loft as it is.** The loft's push is full where the body under the
  cloth is rounded and near a gathered edge, a tenth across flat skin. The
  drape over the bust looks right; leave it unless a garment shows a
  problem.

## Next

- **Skirts.** A skirt hanging free of the legs needs drape, which the
  skin-bound pipeline doesn't have: every garment point is a blend of
  skin points plus a lift along the normal. This is its own design step.

## Open points

- **Cotton under another garment.** The relax solve sees only the skin,
  not other garments, so lofting cotton under a bodice would puff through
  it. For now a blouse that runs under the bodice needs the covered part
  pinned: a different material there, or a piece edge at the bodice's.
  A fix would give the solve an outer obstacle (the garment worn over
  it), or a "covered" flag on the faces under it.
- **Per-trim frill settings.** A frill's fullness, fold spacing and flare
  are the kind's (`TrimKind(Frill)`); a trim style sets only colour and
  width. They would join `clothing.Trim`, the Clothing tab's trim
  controls, and the format (a version bump).
- **Squash under stiff cloth.** Canvas and leather should flatten the
  nipples and press the breasts slightly. The relax bed is the place: it
  is the skin smoothed, so far only upwards (filling hollows). Letting it
  also go down, by up to a per-material depth (a few millimetres for
  nipples, less for the breast), would press stiff cloth into soft tissue
  where the skin pokes up. Needed with it: the depth tapering to nothing
  at the region's pinned border; and the skin under the cloth hidden (the
  coverage cull) or pushed in with it, or it pokes through. Only relaxed
  regions would squash, unless stiff materials are made free everywhere.
- **Trims on clipped island borders.** The bodice's back top edge is where
  the band meets the island border to the arm (the back halves are turned
  in UV; see the design doc's "straight in UV on the back"). It isn't an
  outline edge, so it can't be trimmed or stitched. Allowing trims on
  clipped island borders, or a level-line edge tool, would fix it.
- **Lacing bow and ends.** Still to come: the bow and the hanging ends,
  which need some idea of hanging in a pose. Also, a span's clearance is
  computed at rest, so a pose that folds the body under it can bring it
  close; and the cord's cross-section lies in the body's tangent plane,
  so it flattens a little where it dips into an eyelet.
- **Frill limits.** A frill has five times the rows of lace (one every
  1.2 mm of edge): fine for a neckline, costly round a long skirt hem. Its
  waves lift along the garment's normal only, so the free edge doesn't
  move sideways, and it doesn't hang under gravity. Where two lines end
  together (a seam where the pattern wraps round, as at a neckline's
  back), the waves and flare taper to nothing, so the ends meet flat at
  an angle.
- **Gather limits.** At the default triangle size the folds are shading
  only, so a gathered edge's outline stays smooth (a finer mesh near it
  shows them). Folds run straight back from the edge; they don't merge or
  fan out. Where a line's nearest point jumps (a concave corner, or a UV
  seam crossing a gathered line) the fold phase jumps too. The loft is a
  push per vertex scaled by its squared edge lengths, so lifts vary a
  little between neighbours where the cut leaves uneven triangles.
- **Weave direction.** Canvas weave and leather grain follow body UV, so
  their direction and scale bend with the UV layout's distortion; a
  per-piece flattening would fix it (see the design doc's risks).
- **Embroidery** on canvas (the dirndl's hem band) is not planned yet; it
  would likely be a texture or a trim kind.
- **Material parameters.** Should the material tool set parameters other
  than colour (a canvas's weight, a ribbon's width)? Not until a garment
  needs it.
