# Generated hairstyles: guide strands and cards

Our own hair, grown from the scalp, replacing MakeHuman's hairstyles
(docs/hair.md). A style is painted onto the head in mhviewer's UV view as
regions of hair, each with its own length and colour; regions can be
gathered by a tie into a ponytail. A few hundred guide strands, rooted
on the scalp, are simulated; thousands of cards, laid along strands
interpolated from the guides, are drawn. Every card hangs from a root, so
a body turned upside down has its hair fall away from the whole scalp,
crown included, which MakeHuman's cards can't do.

Eyebrows and eyelashes stay MakeHuman's (docs/hair.md): they are short
and skinned with the head, and nothing here would improve them.

## Decisions

Agreed:

| Question | Decision |
| --- | --- |
| Approach | Guide strands, simulated; render strands interpolated from them, drawn as cards (ribbons) with the existing hair material. |
| Rendering | Triangles only: the two-pass cut-out and fringe, the strand highlight, the colour, and the ray tracer's handling of them, unchanged. Vulkan ray queries stay supported: no curve primitives, no compute rasterizer. |
| Authoring | mhviewer's Hair mode: regions of hair painted on the head in the UV view, each with a length and a colour. |
| Ties | A region, or several, can be gathered by a tie at a set length down their strands: a ponytail. |
| Not now | Braids, buns, curls, cut or layered lengths, a combing brush. |
| MakeHuman's hairstyles | Removed once ours work: the proxy styles, the guide grid and chains (`HairRig`, `JobHair`). Done in stage 5. |

Proposed, to confirm:

| Question | Proposal |
| --- | --- |
| Which way hair grows | Away from a crown whorl, a point at the back of the crown, along the scalp: so it lies down the head without combing. A tied region's hair is combed to its tie instead. A per-style crown point, and later a combing brush, can change it. |
| The tie | A ring the gathered strands pass through. It has a rest place, from combing the strands to a point on the head the author picks; it is held there as the drapes are, and is let go with them. Each strand passes through it as far down itself as it lies along the scalp to that point, and the tie's length more (stage 4 changed this: at the same length from every root, the hair near the point hung in slack loops and the hair from the far side of the head fell short). A tie of no length is a tight ponytail on the head; a longer one gathers the hair there and ties it further down. |
| Where styles live | JSON files; `data/hairstyles/` holds the checked-in ones. |
| Per-region colour | A melanin pair (eumelanin, pheomelanin) as now, with the swatches as presets; one mesh per colour. |

## The scalp

The head is its own UV island (docs/parametric-clothing.md, "The body's
UV layout"). In it the face is at the right, and the scalp fans out to the
left with the crown at the fan's tip. The back of the head is split down
the middle from crown to nape: the left half is the island's top, the
right half its bottom. A region painted across the back meets that seam,
so the paint tool's mirror mode (left-right, `MirrorUV`) and painting on
the 3D body both carry over. Regions are rasterized into a mask in UV, as
body paint is (`clothing.PaintLayer`); roots are sampled where the mask
covers a skin triangle, so the seam doesn't matter to them.

## Architecture

A new package, `lib/hairstyle`, holds the style (data), the growing (pure
functions of style and body), and the strand solver; `lib/figure` draws
and steps it; `figurerender` gets one deformer job.

### The style file

```json
{
  "version": 5,
  "name": "ponytail",
  "crown": [0.71, 0.52],
  "regions": [
    {"name": "top", "length": 0.35, "melanin": [0.6, 0.2], "scalp": 0.9, "volume": 0.5,
     "strokes": [{"radius": 0.01, "points": [[0.70, 0.50], [0.72, 0.56]]},
                 {"radius": 0.005, "points": [[0.71, 0.53]], "erase": true}],
     "cuts": [{"height": -0.12, "tilt": 15, "turn": 0}]}
  ],
  "ties": [{"regions": [0], "at": [0.70, 0.215], "length": 0, "radius": 0.012}]
}
```

- Strokes are UV polylines with a radius (as `clothing.PaintStroke`,
  without the colour), painted in order; an `erase` stroke takes away
  what the strokes before it painted (version 2: version 1 erased after
  all the painting, so an erased spot could not be painted again).
  Mirroring is the editor's: a mirrored stroke is saved as a stroke.
- `length` is the strand length in meters; `melanin` the colour;
  `scalp` how far the skin under the region takes the hair's colour, 0
  to 1 (version 3): about 0.9 for a head of hair, 0 for body hair;
  `volume` how much room the hair takes, 0 to 1 (version 5; below,
  "As built: volume"): 0.5 for most hair, 0 lying flat.
- `cuts` trim the region's hair as it hangs at rest where it first
  passes below any of them (version 3). A cut is a plane through the
  point `height` (m) above the head's middle, level at `tilt` 0; `tilt`
  (degrees, at most 80) lowers it towards the front, or with `turn`
  (degrees about the vertical) towards the figure's left at 90, the
  back at 180. A level cut at the chin is a bob; tilted forward, an
  A-line; a region of bangs cut at the brows.
- A tie gathers its regions' strands, combed along the scalp to the UV
  point `at`, into a ring `radius` (m) round, `length` (m) on: each
  strand passes through it as far down itself as it lies along the scalp
  to `at`, and `length` more (version 4). A region is in one tie at most;
  a tie may have none.

### Growing a style on a body (rest pose, once per body shape)

1. **Roots.** Rasterize each region's strokes into a UV mask. On the skin
   triangles the mask covers, sample roots by area: render roots densely
   (about 4 mm apart), guide roots sparsely (about 1.5 cm apart,
   Poisson-disc), both by region. A full head is roughly 400–600 cm² of
   scalp: some 250 guides.
2. **The comb.** At each root, a direction along the scalp: away from the
   crown, or to a tie's point.
3. **Guides.** Each guide is a chain of points about 2.5 cm apart, out to
   its region's length. It is laid out along the comb, on the scalp offset
   by a few millimeters, and then settled in the rest pose under gravity
   by the solver (below), against the head. Where it leaves the skull it
   hangs. A tied guide runs to its tie, then down from it. The settled
   guides are the rest shape: in the head bone's frame, with the bones
   skinning each point (as the drapes' targets).
4. **Render strands.** Each render root takes the three guide roots
   nearest it in its region (by distance on the scalp), with barycentric
   weights, and its offset from their blend. Strands of a tie stay with
   that tie's guides. Clumping pulls the offset in towards the guide
   down the strand; a little noise varies length and offset.
5. **Cards.** Each render strand is a ribbon about 6 mm wide, one quad
   per guide segment, facing out from the head (across is the strand
   tangent crossed with the direction from the head's centre). The
   texture's v runs along the strand, as the hair material wants. The
   texture is ours: generated strands across the card, with tapered tips
   and grey variation, so there is no MakeHuman texture. A full head of
   long hair is some 2,000 cards: about 50,000 vertices.

### The solver

Guides are simple and many, so they get their own solver, not `lib/cloth`
grids:

- **Inextensible.** Follow-the-leader (Müller et al. 2012): root to tip,
  each point is moved back to its segment's length from its parent, with
  the velocity correction that undoes FTL's drag.
- **Rooted.** The first two points are skinned with the head, so the
  strand leaves the scalp in its comb direction.
- **Shape.** Each segment is pulled towards its rest direction in its
  parent's frame, strongest near the root (TressFX's local shape). This
  keeps the style's lie without a hold, and lets it fall when hung.
- **The hold.** As the drapes: towards the skinned rest shape, by a
  max distance growing down the strand, scaled by the figure's
  `clothing.DrapeHold` looseness: calm, the style looks as grown; ragdolled,
  hung or turned over, it is let go.
- **Colliders.** The body's capsules and soft spheres
  (`figure.BodyColliders`), the floor, and a skull: a few spheres fitted
  inside the scalp, so hair lies on the head and not on its capsule.
- **Ties.** A tie is a particle. Each gathered guide's tied point is
  pulled to within the bundle's radius of it, and the tie to their mean.
  Its hold target is its rest place on the head.
- Fixed steps, with the drapes, in `Figure.Step`. About 250 guides of 10
  to 20 points: a few thousand particles, a fraction of a millisecond.

### On the GPU

A deformer job (`JobStrand`, replacing `JobHair`) places each card vertex:
the bones skin its rest place, and its guides' points at its segment
blend it, with its offset in their frame, plus half the card's width
across. An emit job writes the normals, as for the drapes. The CPU sends
the guides' points and the bones. `Place` on the CPU does the same, for
the viewer's fallback and the tests to compare.

### As built: stage 1

`lib/hairstyle` (style.go, grow.go, paint.go, texture.go), drawn by
`figure.Strands` (lib/figure/strands.go) and `JobStrand`:

- **The files.** `data/hairstyles/long.json` (40 cm, brown, combed back
  from a crown on the forehead) and `short.json` (5 cm, dark brown,
  from a whorl behind the crown). Their scalp was painted by a rule,
  not by hand: a hairline elevation round the head's middle, from 28°
  at the forehead through −8° beside the ears to −50° at the nape, as UV
  strokes along rows. Stage 2's painting replaces that.
- **Roots** are sampled 5 mm apart over the painted skin triangles;
  guides are a Poisson-disc subset 1.5 cm apart (the long style on
  the default woman: 127 guides, about 2,400 cards).
- **The comb** is away from the crown along the scalp, turning to down
  below the head's middle: the nape's hair grows down whatever the
  crown (without it a nape strand laid out sideways round the neck).
- **Guides** have at least 4 segments, at most 2.5 cm, and leave the
  scalp at 10°. They are laid along the scalp, 3 mm off it, only while
  over painted skin, then on and turning down; then settled: 120 damped
  steps under gravity, follow-the-leader, against the skin (its nearest
  vertex's tangent plane). Points lying on the scalp stay put (friction);
  hanging points of different guides pushed apart to the guides'
  spacing, or the hair down the back slid into a rope at the spine
  (since replaced by the volume pass: "As built: volume").
- **Render strands** blend their three nearest guides (inverse square
  distance) with an offset in the blend's frame, clumped in by half at
  the tips, up to 8 mm of random volume, 12% random shortening, and
  each row pushed back out of the skin at rest (where guides part,
  their blend cuts into the head).
- **Cards** are 1 cm wide; the texture is ours (`hairstyle.Texture`:
  64 soft strands across, waving, tapering in their last fifth, 44%
  solid), drawn with `figure.HairMaterial` as MakeHuman's cards were.
  The skin under the painted regions is tinted their hair's colour
  (`figure.TintScalp`: 70% as bright, over as much of the skin as the
  region's `scalp` says), so the scalp seen between the cards is the
  hair's.
- **Cuts.** The guides grow to the region's length and settle; each is
  then cut where it first passes below a cut (or to 1 cm, rooted below
  one), keeping its points, closer together along what is left, so a
  render strand still blends its guides segment for segment (on the GPU
  too); and the cut guides settle again (hanging a little straighter,
  their tips sag a few millimetres). A render strand of a cut region
  ends where its own blend passes below the cut, up to 6 mm short at
  random, in place of the 12% shortening: the line stays blunt. Growing
  a cut style settles twice and finds each strand's cut: the long style
  cut at the chin takes about 0.2 s more, twice as long.
- **Moving.** Each step the guides are skinned with their root's bone
  influences (one blend a guide), their out directions set, and sent to
  the GPU; `JobStrand` places the cards and an emit job a colour writes
  its mesh. `Strands.Place` is the same on the CPU (the viewer, and
  `TestStyle`, which compares them).
- **Cost**, one figure with long hair, 640×480 headless: 0.27 ms more
  CPU a step; ray traced, a frame 1.18 → 1.54 ms (the cards' vertices, 54,000
  then and 59,000 since the hairline was lowered beside the ears,
  deformed, and their ray tracing structure rebuilt); raster,
  within the noise. Growing takes 180 ms for long, 70 ms for short.
- **The viewer:** the Hair mode (then Hair (Simulated)) and `-hairstyle`
  (docs/viewer-ui.md): a style chosen from `data/hairstyles`, its
  regions' length and colour edited and saved. The morph worker grows
  it with the body, on the skin shown; an edit makes a new style (the
  workers read the old), and the newest growing finished is drawn.
- **Known looks.** Hair lying on the skull and hair hanging off it meet
  in a ledge at the nape. The long style is flat on top (combed back,
  3 to 11 mm off the scalp). The temples' hair hangs in front of the
  ears, and the skin shows in a stripe between it and the hair behind.

### As built: stage 3, simulated

`hairstyle.Sim` (lib/hairstyle/sim.go), run by `figure.Strands` and the
`Figure` with the drapes, and by mhviewer with its drapes:

- **The solver**, a step of 1/60 s in 2 substeps: the first two points
  of each guide follow their targets (the guide skinned with its root's
  bones); the rest fall under gravity, damped 1.5 a second, then in
  order root to tip: pulled towards their rest lie in their parent
  segment's frame (local shape: the rest segment turned by the least
  rotation that takes the parent's rest direction to its current one,
  half the way a substep at the root, falling off over 4 cm, none past
  1% of that), held to their targets, kept to their segment's length
  from their parent (follow-the-leader, with its velocity correction of
  0.9), and pushed out of the colliders (2 mm points, 30% of their
  velocity lost at a touch). With 4 substeps hair resting on the head
  stuck there, upside down: the friction is a substep's.
- **The hold**, `Strands.Simulate`: calm, a point may be 10% of its
  distance down its guide from its target and is driven back at 8 a
  second; looser, as `clothing.LooseHold` scales a skirt's, by the
  figure's `DrapeHold` (a hop loosens it, a ragdoll or a body turned
  over lets go).
- **Colliders**, `figure.HairColliders`: the ragdoll's capsules but the
  head's, which stands 8 cm off the crown; the soft tissue's spheres;
  the floor; and `figure.HeadSpheres`, up to 24 spheres inside the head
  and neck. Those are fitted per body shape (about 0.1 s): candidates
  1.2 cm apart inside the skin, each as big as fits, chosen greedily to
  cover the most skin (the scalp counting four times): on the default
  woman all the scalp is within 1 cm of one, none of it inside.
  `Strands.FitColliders` then thins, for this hair, any capsule the
  grown hair lies inside (the chest's stands up to 4.6 cm out past the
  back), down to 30% of its radius: else the hair hangs off the body by
  as much.
- **Cost:** about 2 ms a step for the long style's 127 guides (2,200
  points) on one core, most of it the collisions; each run of 4 points
  tests only the capsules listed near it at the step's start.
- **Tested** (`TestStyleHang`): upright and calm, the long style ends
  within 1.1 cm of its grown lie; in a hop, up 15 cm at 2 Hz with the
  head nodding 20°, it stays out of the head; hung upside down, every
  tip falls at least 7 cm past the crown, the lowest point 38 cm. On
  the sphere head (`TestSim`), the segments keep their lengths.
- **The viewer** steps it with the drapes, on the latest pose, and
  draws it on the body drawn (a frame or two behind, from the morph
  worker): `Strands.Shift` moves each guide's points by how far its
  rest points move from the one pose to the other.
- **Not yet:** the render strands don't collide, only their guides.
  (Guides now keep apart while simulated: "As built: volume".)

### As built: stage 4, ties

- **Growing.** A tie's ring rests off the scalp at its point `at`, by
  its radius and the 3 mm lift, and `length` below that. A tied guide
  is laid along the scalp to the point (kept on the skin's surface, 3 mm
  off it), straight to the ring, and down from it; its tied point
  (`Guide.TieAt`) is the one at the ring. A guide too short to reach the
  ring is left loose (on a sphere head, 30 cm hair doesn't reach round
  from the far side); one rooted under the ring is tied at its root's
  end and hangs from it. Settling takes each tied guide through its ring
  (`hairstyle.Reach`: FABRIK from the ring back to the root and out
  again, the point put back into the ring each way, twice, and the tail
  following); the tail hangs from the ring and never lies on the skin,
  and the guides of one tie don't push each other apart, or the bundle
  swells out of the ring onto the scalp. On the default woman a tie adds
  nothing to the growing time.
- **Cuts** cut a tied guide only past its tie, as a ponytail is cut. It
  is tied again at the first point at least as far along as before (the
  hair to the ring is no shorter), and settling again takes it into the
  ring, to within 3 mm of it.
- **Render strands** of a tie (all three of their guides tied) are drawn
  in to the ring down to their tied point, `tieFill`, 80% of its radius,
  at most, and lose their random volume there: the tail is a bundle,
  not a curtain.
- **Simulated.** Each substep, after the guides' constraints, the ring
  moves to the mean of its guides' tied points, driven to its target and
  held within its hold, and each guide is taken through it (`Reach`) and
  its points out of the colliders. `Strands` holds a ring as the hair
  between it and the roots holds it: 5 mm calm, and 10% of the tie's
  length more; loosened with the figure's `DrapeHold` as the hair is.
  Held as loosely as the hair at the tied points (10% of their distance
  down their guides, 1.5 to 2.5 cm), the tail's weight dragged the ring
  down to its limit and pulled the guides out of it.
- **Tested:** `TestTie` (a cap of hair on the sphere head tied at the
  side, at no length and 5 cm: every guide through the ring, the tips
  hanging below it), `TestTieCut` (the same cut 6 cm below the ring: the
  guides still through it, no tip below the cut), `TestSimTie` (held
  calm, and turned upside down: the ring within its hold, the guides
  within 1.4 cm of its middle, the tails falling) and the ponytail in
  `TestStyle` (the GPU's cards match the CPU's).
- **Known looks.** Hair gathered across the scalp to the tie leaves the
  scalp showing in streaks between the cards, where it thins towards the
  point.

### As built: volume

Hair takes room (lib/hairstyle/volume.go), in settling and in the
simulation alike, so the hair grown is the hair the solver holds:

- **The room.** Each guide stands for the strands of its share of its
  region's scalp (its roots' share of the region's area), and they take
  a cross-section of `Volume` × `MaxFill` (0.3) of that share. Strands
  are 0.6% of the scalp they grow from; loosely lying, crossing, they
  take some ten times that, and the grid needs more before the hair on
  the head fills half a cell: `MaxFill` was set by eye.
- **The grid.** Each step the guides' points spread their room
  (cross-section × segment) into a grid of 1.5 cm nodes round the hair,
  trilinearly. A node's fill is its hair's room over a cell's, plus what
  of it is inside the body (from the signed distance to the nearest
  collider, through a cell: the ragdoll's capsules, the head's spheres,
  the floor; while growing, the skin). Its overflow is the fill past 1;
  a node with no hair has none, so only those with hair ask the body,
  and the colliders are bucketed 3 cm a side to answer.
- **The push.** Each point, not a root's nor within 2 points of its
  tie's, is pushed down the overflow's gradient (the nodes' central
  differences, blended at the point): 0.5 of a cell per unit of overflow
  across a cell, at most 0.2 of a cell a step. Only overflow pushes, so
  hair is never drawn together; against the head the body's side is
  full, so crowded hair is pushed outwards. The push moves a point (a
  share each substep) and gives it no speed, and it takes away the
  point's speed against the push, as a collider does: without that,
  gravity's speed gathered past the bounded push and the hair on top
  lay flat on the head. It only takes energy out: held calm, the hair
  is still within a second.
- **Settling** pushes the same way each of its steps, in place of
  pushing hanging guides apart; a lying point pushed off the skin falls
  again until the push holds it.
- **Looks.** On the sphere head (`TestVolume`) the hair on top lies on
  average 3.2 mm off the head at volume 0, 5.1 mm at 0.5 and 9.3 mm at
  1 (its outermost tenth 4.6, 8.7 and 17 mm). On the long style the
  hair over the ears and down the back fills out, and the ledge at the
  nape goes; at 0 the hair, taking no room, falls into strings. A
  ponytail's tail fans out below its tie. Short hair barely changes:
  5 cm of it doesn't gather enough to overflow (fuller short hair wants
  lift at the roots, which this doesn't make).
- **Hung upside down** (`TestStyleHang`), a strand may fold over onto
  the hair hanging below it and lie there: every tip still falls past
  the crown, and all but one of 136 at least 5 cm past it (the test
  allows 2%).
- **Cost:** about 1 ms more a step for the long style on the default
  woman (1.9 ms to 2.9 ms, 2,300 points): building the grid and asking
  the body, then the pushes.
- **Determinism.** The hang test's result varied from run to run, in
  the last bits of the body: `makehuman` added a vertex's bone weights,
  and a body's morph targets, in Go's map order. They are summed in
  order now (by bone, by target name), so the same body skins and
  morphs the same, bit for bit.

### As built: stage 5, cut over

- **The figures testbed** wears ours: the slight woman `long` in blonde,
  the man `short` in dark brown, and the heavier woman `crop`, a new
  style: `short`'s region cut to 3 cm at volume 1, in black. She wore
  MakeHuman's afro01 before; curly hair is not done yet, so `crop`
  stands in. The cast gives each a melanin, which colours every region
  of the loaded style and the eyebrows and eyelashes (`-hairstyles`
  names the directory, by default `data/hairstyles`).
- **Removed:** `figure.HairRig` and its cloth (hairsim.go), its GPU job
  `JobHair` and its WGSL, `Spec.Hair`, `Hair.Curly` (the afro's shading
  without a highlight), `mh.Hair`, and the ten vendored styles
  (`data/third_party/makehuman/data/hair`, 14 MB). docs/hair.md is now about
  the eyebrows and eyelashes, with a note of what was there.
- **The viewer** has one Hair mode: the style's authoring, then the
  eyebrows and eyelashes and their colour, then the highlight and Frame
  the head. `-hair` gave way to `-eyebrows` and `-eyelashes`;
  `-haircolor` colours those. The `simhair` mode name is gone.
- **Known looks.** Black hair under the testbed's key light reads grey
  from across the floor: at an albedo of 0.02 the white highlight is
  most of what is seen, at any volume. To look at.

## The viewer: authoring in the Hair mode

As built (stage 2; docs/viewer-ui.md has the panel):

- **The UV view** takes the right half of the body's place while a
  style is worn, zoomed to the head's island (Fit the head). Each
  region's mask is shaded in a colour of its own, at the masks' 1024²
  (`Style.Painted`, about 25 ms, again only when strokes change or
  another region is chosen); the crown is marked, and each tie's point
  with a double ring.
- **Tools:** Paint and Erase with a radius, on the UV view or the body
  (shift), mirrored with Mirror (`clothing.Surface.MirrorUV`); a
  right-drag erases with either; Crown places the crown with a click,
  on the skin only, and Tie the chosen tie's point (or a new tie's). A drag's strokes are drawn live, and are the
  style's when the button comes up: the style regrows then, not while
  dragging.
- **The panel:** New, Save, Revert, Save as (into `data/hairstyles`,
  naming the style for its file: the strands' randomness follows the
  name); the regions with a colour, a button to paint each and Shown
  (hidden regions are left out of the style grown and tinted, to see
  under them; the viewer's, not the file's); Add region (with the
  painted one's length, colour and tint) and Remove region; the painted
  region's name, length, colour, scalp tint, volume and cuts (each with its
  height, tilt and turn; Add cut and Remove); the ties, a button to
  choose each, Add tie (the painted region's, low on the back of the
  head, and the Tie tool to place it) and Remove tie, and the chosen
  one's regions (checking a region takes it from another tie), length
  and radius. The painted region's cuts are drawn in the 3D view as
  gridded squares about the head, moving with it, and the chosen tie as
  a ring where it rests.
- **Undo** keeps whole styles (they are never changed in place), up to
  200; a slider's drag folds into one step. Loading or New forgets it.
- The simulation picks up each regrowth, starting at rest on the new
  guides. A hidden region leaves its tie in the style worn (`Style.Keep`
  numbers the ties' regions afresh), as a removed one leaves the style.

## Stages

1. **Grown and drawn, static.** The style file and a hand-written style
   or two; roots, comb, guides settled at rest, render strands, cards
   and their texture; `JobStrand` and its CPU twin; skinned with the head,
   not yet simulated. Drawn and ray traced in mhviewer (`-hairstyle
   file`) and in a test.
2. **Authoring.** The Hair mode's UV view, tools, panel and files; live
   regrowing.
3. **Simulated.** The solver, its colliders and the hold, in `Figure` and
   in the viewer. Tested hung by the ankles and in a hop.
4. **Ties.** The ponytail.
5. **Cut over.** The figures testbed's styles authored as ours; MakeHuman's
   hairstyles, `HairRig` and `JobHair` removed; docs/hair.md updated.

## Risks

- **Looks.** Procedural cards look plain without care: clumping, a
  little variation in length and width, and layering are where the work
  is. Close up, the scalp may show between cards; a darker scalp tint
  under the hair (body paint) hides it.
- **Hair lying on the head.** The skull's spheres must sit close to the
  scalp, or hair floats above it or sinks in. They are fitted per body.
- **Cost.** 50,000 vertices per figure deformed and their ray tracing
  structure rebuilt each frame: to measure in stage 1.
- **The part.** Hair grown from one crown has no part line; a style that
  wants one needs the combing brush, not planned yet.

## State

- [x] Grown and drawn, static
- [x] Authoring
- [x] Simulated
- [x] Ties
- [x] Cut over
