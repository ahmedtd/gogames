# Skirts: design and tracker

How skirts move, and the work to build it. The garment pipeline they
build on is in [parametric-clothing.md](parametric-clothing.md); open
materials work is in [materials-library.md](materials-library.md).

## The problem

Every garment so far is skin-bound: each point is a blend of skin points
plus a lift along the normal, so it moves only as the skin does. A skirt
hangs free of the legs, and in a game with physical combat it has to do
things only simulation gives:

- a character dragged across the ground: the skirt drags and trails;
- a character hung by the ankles: the skirt falls down past the chest.

Simulated cloth often looks bad: floaty, and clipping through the body.
Both have causes that can be fixed, so the plan is a coarse simulation tied
to a skinned shape, loosened when the character is thrown around.

## Decisions (agreed)

- **Hybrid: skinned when calm, simulated when needed.** The skirt has a
  skinned shape: its drape at rest, made when the garment is compiled
  (offline, by the same solver run to rest), and posed by skinning. A
  coarse simulation is held near that shape. How far it may go is set per
  particle (nothing at the waistband, more towards the hem) and scaled by
  gameplay: small when standing or walking, so the skirt looks authored;
  large when ragdolled, grabbed, hung or dragged.
- **Coarse grid, thick particles.** The simulation is a grid of about 16
  particles round by 6 down. Each particle is a sphere, which keeps gaps
  between particles from letting colliders through, at the cost of the
  cloth lying a little further off the body. The fine render mesh rides on
  the grid.
- **Simple colliders.** The body is the ragdoll's capsules
  (`lib/ragdoll`: pelvis, thighs, shins and the rest), posed every frame
  from animation or ragdoll; the ground is a plane with friction. No
  cloth-against-mesh collision.
- **No self-collision** at first. A skirt crumpled on the ground may pass
  through itself; a cheap particle-particle pass can come later.

## Why it shouldn't look floaty or clip

- **Small steps (XPBD).** Extended position-based dynamics with 10 to 20
  substeps a frame and one constraint pass each (Macklin et al., "Small
  Steps in Physics Simulation", 2019) holds the cloth's lengths far better
  than a few big steps with many passes, for the same cost. Floaty cloth is
  mostly cloth that stretches.
- **Tethers (long-range attachments).** Each particle may be no further
  from its waistband anchor than its rest distance down the cloth (Kim,
  Chentanez and Müller, "Long Range Attachments", 2012). One constraint
  per particle stops the stretch that makes a skirt bounce like rubber.
- **Capsules, not meshes.** Particle against capsule is a closest point on
  a segment: exact, cheap and robust.
- **Backstop.** A particle may not go further in than a set depth behind
  its skinned position, along the skinned normal: this catches what the
  capsules miss where they fit the body loosely.

## Holding it to the skinned shape

Per particle, each frame:

- **Max distance:** it stays within a radius of its skinned position.
  Zero at the waistband (pinned), growing towards the hem; scaled by the
  gameplay state.
- **Drive:** it is pulled towards its skinned position at a rate, so
  within the radius it settles on the authored shape instead of drifting.
- **Giving way to the body.** A hold must never pull cloth into the
  body: held near a rest shape a leg is passing through, the cloth was
  pulled back into the leg every substep until the leg crossed it. So a
  particle touching a collider, and every particle within two constraints
  of it, is let go: no drive, and its max distance and backstop grow to
  where the collider put it. Once clear, they close back at
  `Cloth.HoldReturn` (0.5 m/s), so it eases back instead of snapping.
- **Gravity against the drape.** The skinned shape already hangs under
  gravity. When the body turns from upright (hung by the ankles, lying
  down), the skinned shape points the wrong way; the drive fades with how
  far the pelvis has turned, as `lib/jiggle` does, so gravity takes over.

### Gameplay scaling (as built)

`clothing.DrapeHold` follows a body and gives a looseness, 0 (held as
authored) to 1 (free); `DrapeRig.Hold` sets a drape's cloth's holds from
it each frame. One serves all a body's drapes. The looseness is the
greatest of:
- **Gameplay's say** (`DrapeHold.Loose`): 1 for a ragdoll, a grab, a
  hang; anything between for a stumble or a hit.
- **The turn from upright:** the pelvis's up against the world's, none
  up to 25 degrees, free by 80 (lying down, hung upside down).
- **A jolt:** the pelvis's acceleration, from 4 m/s² (a walk is under
  it) to free at 12 (a landing, a fall), or its spin, from 2.5 to 7
  radians a second (a turn on the spot flares a skirt). Its velocity
  and spin are smoothed over 50 ms, so a frame's jitter isn't a jolt;
  after a Reset (the body jumped) its velocity is measured before it
  counts.

It comes loose at once (30 ms) and tightens over a while (0.6 s), so a
drape shaken loose swings before it settles back. Each row's own
looseness l is the looseness at the hem and its fourth power at the first
free row, so a jolt shakes the hem loose and leaves the top on the hips;
its max distance grows as 1/(1-l) and its drive fades as 1-l; at 1 every
row is free. A narrowed hold never snaps the cloth in: `lib/cloth` gives
way to where each particle is and closes in at `HoldReturn` (0.5 m/s), as
after a contact.

## Authoring: drapes

A skirt is one kind of *drape*: cloth hanging from a run of a garment's
edges. Peplums, aprons and tiers are drapes too. "Drape" is the name in
the code and the editor.

### Decisions (agreed)

- **Drapes hang from edges.** A drape is attached to a run of edges, chosen
  as a trim's are: a piece's outline edge, or a line drawn inside a piece.
  A closed run makes a tube (a skirt); an open one a panel (an apron, a
  peplum's front).
- **Sewn under, alongside trims.** A drape is sewn to the inside of the
  piece's edge, as trims are, so the piece overlaps the join. It doesn't
  exclude a trim on the same edge: a frill along a waistband hides the
  seam between the drape and the piece.
- **Its own UV panel, in metres.** Each drape has a flat panel: across it,
  the distance along the attach line; down it, the distance down from the
  line. It is a rectangle, or a fan for a flared drape. Its texture UVs are
  in metres (not 0 to 1 like body UV), so a weave or a fold's spacing
  means the same on a drape as on a piece. It is *authored* in a
  normalized space (see "The drape's UV panel"), so it follows the
  drape's length and the edges it hangs from as they change.
- **Simulated or not.** A drape that isn't simulated is bound to the skin
  like any piece: a pencil skirt is a drape of medium length and little
  flare with simulation off, and the artist keeps it to animations that
  don't distort it.
- **No layering yet.** Drapes collide with the body only, not with each
  other: no petticoat under a skirt, no drape hung from a drape.

### Settings (the Clothing tab)

- Length, down from the attach line.
- Flare: the hem's width against the attached width.
- Fullness at the top: reusing gathers on the attach line.
- Resolution: the grid's columns and rows, or a target spacing.
- Simulated, and if so how far it may stray from its rest shape while the
  body is animated (the hold), and the cloth's behaviour from its material
  (light cotton, canvas, leather: a `GridSpec` per material kind).

### The drape's UV panel

The UV view switches to a drape's panel, and the usual tools work there:

- **Regions and materials:** several colours or kinds of material.
- **Hem shape:** the panel's outline, cut short of the full rectangle,
  trims the cloth past it: ragged, handkerchief or dipped hems.
- **Slits:** a cut line up from the hem splits the render mesh, and the
  simulation stops joining the grid's columns across it, so a leg pushes
  the two sides apart there.
- **Trims, stitches and decorations** on the drape's edges and in its
  panel, as on pieces: a frill on the hem, lace on a slit (step 7).

As built (step 6):

- **The panel is a piece** (`Drape.Panel`, a `Piece`), in the drape's
  panel space: u from 0 to 1 along the attach run, v from 0 at the attach
  line to -1 at the drape's length. So a slit drawn halfway down stays
  halfway as the drape's length changes, and one drawn at the front stays
  at the front as the waistband changes. Without one, a drape is the whole
  rectangle in its material. Its triangles are the render mesh (each
  vertex placed on the grid at its panel place), their materials the
  cloth's colours; the cloth's behaviour stays the drape's material's.
- **A tube starts at the back centre**, so u is the same place on every
  body: 0 and 1 the back centre, 0.25 the body's right side, 0.5 the front,
  0.75 its left.
- **Slits** are a piece's `Cut` line edges (drape panels only): each from
  the panel's outline into it, unbranched. A slit runs along its nearest
  grid column (the mesh round it warped to put it there), and below its
  top that column is doubled: the twin particles are the right side's,
  the constraints right of the column move to them, those along it are
  doubled, and those over it are dropped. The fine mesh on each side
  rides on its own side's columns. Riding on the extrapolated columns
  past the last particle (a slit between columns) didn't work: the cloth
  buckles at the hem, and the two sides' extrapolations were 5 cm apart
  with the slit shut.

As built (step 7):

- **Made as a piece's are.** Each rig's fine mesh is laid out flat as a
  garment of its own: its surface the panel in metres (the fan), so
  lengths along it are the cloth's; its UVs the grid unrolled at the
  top's width, at about body UV's scale, which the stitch and trim code's
  steps and tolerances are for (a rectangle, where a much flared tube's
  fan would overlap itself). Dress's stitch, trim and decoration code
  runs on it unchanged, and the parts' points are weights of the fine
  mesh's vertices (`DrapeRig.Parts`), so they ride on the cloth wherever
  the simulation takes it. A slit's two sides are drawn apart there
  (0.5 mm in UV), so a point on one side isn't found on the other.
- **Drawn as a sheet.** Thread and decorations lie on the cloth, not on a
  thick material's top; the part of a trim past its edge goes on inside
  the cloth (3 mm in, as it is sewn to the inside), so where a slit's
  sides meet it is under the other side, and in the opening it shows set
  back a little. There are no seam ridges.
- **A slit takes trim on both its sides** (`Line.Trim`, on cut segments:
  `Piece.Trimmed` has each side's edge, the cloth on its left). A trim's
  line ends where it turns back sharper than 120 degrees, so a slit's
  two sides' trims end at its tip instead of folding round it (on pieces
  too, at sharp corners).
- **On a flared hem** the panel's mesh is coarse (edges of 4 cm), so a
  trim's outward direction, taken from the hem vertices 1.2 cm behind
  and ahead, reaches further until they differ (on pieces too).
- A closed tube's panel has its sides at the back centre, so a hem trim
  is a line ending there, not a loop: a lace's pattern and a frill's
  folds meet there as at a seam.

### Compiling a drape

- **Rest shape, offline.** When the garment compiles, the drape is run to
  rest on the body in the rest pose, hanging from its attach line.
- **Not simulated:** the rest shape is bound to the skin like any piece.
- **Simulated:** the grid starts from the rest shape, and is held near it
  (skinned with the body) while the body is animated.
- **Attach line.** The grid's first row is pinned to the garment points
  along the attach line, so it follows the piece it hangs from.
- **Fine mesh.** The render mesh is the panel triangulated at the
  garment's usual triangle size, cut by the hem and slits. Each point
  binds to the grid cell it falls in: its position in the cell, plus an
  offset along the grid's normal, so it rides on the simulation.
- **Clearance.** The particles' radius is the clearance: the render
  surface may sit a little inside it, which is fine for cloth hanging away
  from the legs.
  Where the fine mesh comes near the skin, though, it must clear it: a
  skin-bound drape's particles are 4 mm off the skin, and between them
  the mesh cut across the thighs and buttocks, a pleat's inner folds
  deeper still. The rest solve measures each fine vertex against the skin
  and lifts those within 4 mm out to it, along the cloth's normal
  (`DrapeRest.Lift`); the lift rides on the mesh as the pleats' does.

### Pleats

Pleats are simulated as flat cloth; their shape is in the fine mesh. A
fold field across the panel, as gathers make, but with a sharp, regular
crease profile, running the drape's whole length rather than dying out,
and opening towards a flared hem. Settings: a count or width, a depth,
and knife or box pleats. Where the mesh is too coarse to hold them they
are shading only, as gathers are.

As built (`Drape.Pleats`: kind, width, depth):
- **Profile.** A pleat is a lift of the fine mesh along the cloth's
  normal. A knife pleat ramps up across its width and drops at its fold;
  a box pleat rises at both sides to a flat top. The profile is centred
  on its mean, so the skirt keeps its girth. The count is the drape's top
  width over the pleat width, rounded, so pleats tile the tube exactly.
- **Down the drape.** The depth is pressed flat for the top 5 cm and
  rises with the fit ramp, then opens to the hem: 60% of the depth just
  below the fit, 100% at the hem.
- **The mesh.** Without a panel, the fine columns sit at the profile's
  points, and each fold's column is doubled so its normals are hard: the
  creases are sharp. A panel is split (each triangle into four, at most
  twice) until its triangles are a quarter of a pleat wide at the hem;
  its folds are smooth-shaded. The UV view marks the creases, dashed.
- **Placement.** Each fine vertex's taps on the particles are cached and
  merged, and the lift's direction is the particles' normals blended with
  the same taps: placing the 9072-vertex pleated skirt takes 0.7 ms
  (9.6 ms before), a plain one 0.12 ms (2 ms).

### Later

- Layering: drapes colliding with drapes, and drapes hung from drapes
  (tiers).
- Drapes not resting on the body (a cape spreading wide), which need more
  care in their rest shape.

## Cost

A 16-by-6 skirt (96 free particles, about 550 constraints) against six
capsules and a plane, at 10 substeps: 0.3 ms a frame on one core
(`BenchmarkStep`). Characters can be simulated in parallel; float32 and
fewer bend constraints are there if it needs to be cheaper.

## Steps

1. **`lib/cloth`.** XPBD particles with distance and bending constraints,
   tethers, damping, capsule and plane collision with friction, and the
   per-particle max distance, drive and backstop. Tests: a skirt hanging
   from a pinned ring keeps its length; flipped, it falls the other way;
   dragged over a plane, it trails and stays above it; it stays out of a
   capsule; held, it stays within its radius; the same inputs give the
   same result.
2. **Viewer prototype.** A plain cone skirt round the hips, simulated
   against the ragdoll's capsules: the ragdoll drop (`-ragdoll`), a hang
   by the ankles, and a drag. Measure the cost.
3. **Drape data and format.** `Pattern.Drapes`: the attach run of edges
   and the settings; a format version bump, the examples regenerated.
4. **Compiling drapes.** The rest shape, the grid and the fine mesh from
   the panel; the skin binding for drapes that aren't simulated.
5. **Viewer: drapes.** A drape tool to pick the attach edges, the
   Clothing tab's settings, and simulating worn drapes in place of the
   prototype cone.
6. **The drape UV panel.** Regions and materials, hem cuts, slits.
7. **Trims, stitches and decorations on drapes.**
8. **Pleats.**
9. **Gameplay scaling.** The hold's scale and the drive's fade from the
   body's state (done).

## Limits (expected)

- Self-collision is off, so a skirt crumpling on itself passes through.
- Very tight skirts are better left skin-bound.
- Cloth trapped between the legs (kneeling) is only as good as the
  capsules' fit there.

## Status

- **Step 1, `lib/cloth`: done.** `Cloth.Step` in substeps (10 by
  default): predict with gravity and damping (2 per second), drive towards
  the target, one XPBD pass over the distance constraints, tethers, max
  distance and backstop, then capsule and plane collision with friction
  (relative to the collider's motion), velocities from the moves. Targets
  and capsules move smoothly across the substeps. `Grid` builds a grid
  from rows of points, the first row pinned: constraints along the lines,
  across the cells and over two cells, and a tether down each column.
  - Constraints have a compliance when stretched and another, softer one
    when squeezed (`Constraint.Squeeze`). Rigid both ways, the rings made
    a lampshade that couldn't flip or lie on the ground; real cloth
    buckles into folds the grid can't hold. Squeezed, a flared hem still
    holds most of its flare: the squeeze is how well a skirt keeps its
    shape.
  - Defaults (`DefaultGrid`, light cotton): 0.3 kg, particles 3 cm in
    radius, stretch 0, shear 1e-3, bend 0.5, squeeze 0.2 m/N, tether
    slack 2%.
  - Tests: hanging (keeps its length, settles; its hem ring buckles once,
    at about 2.5 s), flipped (falls past the waist), dragged on a plane
    (trails, on the ground, never under it), a leg swinging through it
    (pushed ahead, never inside), held (within its radius and backstop,
    and pulled back by the drive), deterministic.
- `ragdoll.Ragdoll.Capsules`: the parts' capsules in any pose, without
  simulating, for an animated body.
- **Step 2, viewer prototype: done, and replaced by worn drapes (step 5).**
  The notes below are about the cone; the S key and `-skirt` are gone. S
  put a cone skirt round the
  hips (16 by 7, waistband 8 cm above the hip joints, 50 cm long, 12 cm
  of flare), widened row by row to clear the skin. Standing, it rides
  the pelvis, held within 10 cm at the hem and driven back at 3 per
  second; as a ragdoll it is free. `-skirt`, and with `-ragdoll`:
  `-hold ankles` (spawned upside down, hung by the ankles) and `-hold
  wrists` (dragged by the wrists). The skirt flips down over the torso
  when hung, trails when dragged, and drapes over the legs on a fall.
  - Seen: a leg moved out with the posing tool tore through the skirt
    (see "Giving way to the body"). `TestLegSpread` turns a leg out to
    the side or kicks it forward, to 80 degrees over 8 s or a quarter
    second, under a full and a narrow skirt, free and held: held, the old
    solver tore in every case at 30 to 60 degrees; now none tear. The
    same sweep on the real body's capsules (thigh in six directions to
    120 degrees) tore in four directions held, and now in none. A tear
    while dragging a ragdoll's leg, with the skirt free, isn't
    reproduced yet: free skirts didn't tear in these sweeps.
  - **Grid 24 by 9** (was 16 by 7): the waistband and 8 rows, hem
    particles about 8.5 cm apart. A hung skirt now folds, and a walking
    hem moves like cloth; standing looks the same. A frame costs about
    0.8 ms on one core (16 by 7: 0.33 ms), more than the particles alone
    explain: the holds' release passes over every constraint twice a
    substep, which can be trimmed.
  - **Particles stay 3 cm.** At 2.2 cm, the cloth followed the body's
    capsules closely enough to show where they fall short of the skin:
    hips and buttocks showed through in a kneeling fall.
  - **Soft-tissue spheres.** The ragdoll's capsules leave out the breasts
    and buttocks, and its capsules round only 60% of the skin. Wider
    capsules (95%) were worse: the shallow pelvis's capsule bulged past
    the belly and the fallen skirt rode up. A backstop on the hip rows,
    riding the pelvis, didn't help either: fallen and kneeling, the
    buttocks move with the thighs. A sphere riding each breast and
    buttock bone does: fitted by least squares to the skin the bone
    moves (its weight at least 0.3), as that skin is a cap of the
    tissue's round (breasts 5 cm, buttocks 10 cm on the default female).
    Fitted whole, the buttocks' spheres stand out past the skin at their
    sides and push the skirt out there, so they are shrunk to 0.85 of
    that (at 0.8 the skin shows through a fall again).
    The fall no longer shows skin through the cloth. Hung upside down,
    the skirt drapes on the arms where they stick out past it.
  - The grid draws faceted; the
    fine mesh of a compiled drape (step 4) rides on it. Standing, the cone
    holds its flare like a stiff petticoat; a softer squeeze or a rest
    shape draped offline would hang better.
- **Step 3, drape data and format: done.** `Pattern.Drapes` holds each
  drape's settings, and `Piece.Draped` the edges it hangs from (a border
  edge, or an edge of a line), as an index into it, the way trims and
  gathers are kept. A `Drape` is:
  - `Material`, an index into the pattern's materials (regions come with
    the panel, step 6);
  - `Length` down from the attach line, in metres (to 1.5);
  - `Flare`, the hem's width over the top's (0.5 to 4: below 1 tapers);
  - `Gather`, 0 or a pattern gather plus one, whose fullness makes the
    top longer than the attach line;
  - `Spacing`, the grid's spacing in metres (2 to 15 cm) along the line
    and down it, rather than a count of columns and rows, so a drape keeps
    its resolution as its length or the body changes;
  - `Simulated`, and `Hold`, how far the hem may stray from rest (0 to 1
    m), growing from 0 at the attach line. The cloth's behaviour will
    come from the material kind (step 4).
  - `DefaultDrape` is a 50 cm simulated skirt, flare 1.6, 4.5 cm spacing,
    hold 10 cm.
  - Validation: settings in range, each edge draped once, and on each
    piece a drape's edges make runs (no vertex on three). A drape's edges
    may be on several pieces (a skirt round a front and a back), so
    joining them into one run, and finding it closed or open, is left to
    compiling.
  - The editor keeps drapes through remeshing (`Outline.Drape`,
    `Line.Drape`, both 0 or a drape plus one), splitting, simplifying and
    opening a file; saving keeps only the drapes in use, with their
    materials and gathers remapped. There is no tool to set them yet (step
    5).
  - Format version 6: the drapes in the metadata, `piece.i.draped` [d, 3].
- **Step 4, compiling drapes: done in `lib/clothing` (drape.go).**
  - `Conform` keeps draped edges as UV segments (`Garment.Draped`,
    `DrapeSeg`), marked border or line.
  - `Dress` joins each drape's segments into runs (`Dressing.Drapes`, a
    `DrapeRig` each): chains that meet in UV, followed over the garment
    in 2 mm steps, and joined where their ends meet on the body (within 2
    cm), which carries a run across the UV seam at the spine; a run whose
    ends meet is closed. Too short a run, or a material with no
    `DrapeSpec`, counts in `Dressing.Skipped`. The rig is the same on
    every body:
    - the grid: columns from the run's length and the spacing (at the
      mean of the top's and the hem's widths), rows from the length;
    - the attach points (`Point`s, row 0) evenly along the run: on a
      border sewn 1 cm in under the piece, on a line on top of the cloth;
      the grid faces the way the body does there;
    - the panel: a fan, its columns straight out from a centre, its
      width from the run's length times the gather's fullness at the top
      to the flare times that at the hem; the cloth's rest lengths come
      from it;
    - the fine mesh: each grid cell split to about 1.25 cm, bound to the
      grid by a fractional row and column and placed by Catmull-Rom
      through the particles (`FineVerts`, `FineNormals`), so it is smooth
      where the grid is coarse; its UVs are its panel place, in metres.
  - `DrapeRig.Rest` (or `Dressing.RestDrapes`) hangs it on one body in
    the rest pose, in about 0.3 s: a starting shape down from the attach
    points, row by row, each row pushed out of the body (looking up to 15
    cm in), then 2 s of `lib/cloth` under gravity, kept its clearance off
    the skin (3 cm simulated, 4 mm skin-bound). The skin is found as its
    nearest vertex, then the closest point on that vertex's triangles.
    - **Ease from the body.** A panel widening evenly from the waist is
      narrower than the hips plus the clearance: rigid rings squeezed
      and slid up the body to the waist, and the hem rose above it. Real
      skirts are cut to the hips with darts and ease; here the cloth's
      rest lengths are the panel's, or the rest shape's where those are
      longer (`NewCloth`). The texture (panel UVs) doesn't see the ease.
    - Each particle is skinned as its attach point is, blending to the
      nearest skin's bone weights as it lies within 5 cm of its
      clearance, smoothed over the grid in three passes (so neighbours on
      either thigh don't pull apart), at most four bones.
    - `Targets` skins it by a pose: the targets a simulated drape is held
      near, or a skin-bound drape's place. `NewCloth` makes the runtime
      cloth with the hold growing down the rows and the drive at 3/s.
  - Material `DrapeSpec`s (starting values, untuned): cotton 0.45 kg/m²
    (as the prototype), nylon 0.25 and softer, canvas 0.7 and leather 1
    and stiffer.
  - Tests: a waistband with its lower edge draped is one closed run round
    the waist, about a metre, facing out, the panel as wide as the run at
    the top and 1.6 times it at the hem. Hung at rest (simulated,
    skin-bound, gathered): it hangs from the waist, at least 60% of its
    length, wider at the hem, nothing touching the skin and all but a
    few particles (in creases) at their clearance; a skin-bound one lies
    close to the hips; the rest pose skins to the rest shape, a moved
    body moves it; the fine mesh passes through the particles, its seam
    closed, its normals out. An apron (the band's front half) is open; a
    peplum on a line across the band hangs from the line.
  - Left for later: the gather's folds shaded into the top of the fine
    mesh, as gathered pieces have; a closed rig's seam has duplicate fine
    vertices for its UVs, smoothed in `FineNormals`; the fine mesh
    doesn't yet sit inside the clearance.
- **Step 5, viewer: drapes: done.**
  - The drape tool (V) hangs the tool's drape from an outline edge or a
    line's edge: a click takes the run of edges up to a corner (Ctrl+click:
    one edge) and selects it; a click on edges that already have it, or a
    right-click, takes it off. The UV view draws draped edges as a fringe on
    the side the drape hangs, and previews what a click would do.
  - The Clothing tab's Drapes section edits the selected drape, or the
    tool's settings: length, flare, gathered (a fullness; below 1.05 is
    none), material, simulated, hold (when simulated) and spacing. A
    slider drag is one undo step.
  - Worn drapes (drapes.go) replace the cone: built in the background
    when the garment, the skin or the body changes (the rest solve), then
    stepped on the main thread at 60 steps a second against the ragdoll's
    capsules, the soft-tissue spheres and the floor. Standing they are
    held near their skinned targets; as a ragdoll (`-ragdoll`, `-hold
    ankles|wrists`) they are free. Skin-bound drapes are placed by their
    targets. The fine mesh is drawn two-sided (the inside 0.6 mm in,
    normals flipped) in its material, without gathers or grain.
  - `data/garments/skirt.garment` (`TestExampleSkirt`): a canvas
    waistband with a cotton skirt and a frill on its lower edge. On the
    default female it is a 13 by 27 grid with 8296 fine vertices. It hangs
    A-line from the band standing, drapes over the legs on a fall, flips
    over the torso hung by the ankles and trails when dragged.
  - **The fitted top.** At first every row below the attach line kept
    the full 3 cm clearance: the top stood off the body like a shelf
    under the waistband, and hid the frill. Now the top 10 cm
    (`drapeFit`) hugs the body, as a skirt does from its waistband to the
    high hip: the clearance grows smoothly from 4 mm at the attach line
    to the particles' 3 cm (`DrapeRig.Clearance`), the rows above
    `drapeFit` are placed on the skin at it (in hollows too) and pinned
    there, skinned to the skin's bones (`Fitted`), and the cone's
    widening (flare, gather) comes in below them. The holds grow from
    the first free row. With 4.5 cm spacing that is two rows.
  - Seen: in a fall the band's inside shows its thread marks.
  - Left for later: the gather's folds at the top (step 4); the fine mesh
    inside the clearance; each frame places the whole garment to find the
    targets, which could be cut to the attach points' bones.
- **Step 6, the drape's UV panel: done.** The data and compiling are as
  in "The drape's UV panel" above; format version 7 (`drape.d.*`: a
  drape's panel, as a piece; `piece.i.cut`).
  - The editor: with a drape selected in the drape tool (V), U shows its
    panel in the UV view in place of the body's map, about its size on
    the body (as wide as its edges times their gather, as long as the
    drape), with ticks at a tube's back, sides and front; U goes back.
    On the panel only the edit, material and slit tools work: the edit
    tool shapes the hem and draws lines across it (Ctrl+click), the
    material tool gives the regions materials, the slit tool (L) cuts a
    slit from a click on the outline to a click inside (through lines it
    crosses, as a hem band's), and takes one out with a click on it.
    Deleting the panel makes it the whole rectangle again. Edits write
    the panel back to its drape normalized; undo stays on the panel. A
    panel is never changed in place, so drapes sharing one (a restyled
    drape keeps its panel) and undo steps are safe. `-panel` opens the
    first drape's panel at start.
  - The viewer draws a drape in each of its materials.
  - `data/garments/skirt.garment` now has a cream band round its hem and
    a slit up its left side, 22 cm. Standing, the slit opens a little
    (the skirt flares); seen from the side the leg shows through it; in a
    fall the band follows the hem.
  - Tests: a tube's column 0 is at the back centre and its middle at the
    front; a panel's mesh is the render mesh in its materials, its seam
    closed; a slit doubles its column below its top, no constraint
    joins its sides, shut it is open under 1 cm on a straight drape and
    3 to 4 cm on a flared one (its folds part it: nothing holds the sides
    together), and parting the cloth either side by 10 cm opens it 10 cm.
    The editor opens and closes a panel, bands and slits it, undoes on
    it, and its pattern compiles to a rig with the slit.
  - Left for later: the panel is shown as a rectangle, not the fan the
    flare makes (its texture follows the fan); the cloth past a cut hem
    is still simulated, unseen; a panel's mesh is meshed at the body's
    triangle size in the shown panel, so a flared hem's triangles are
    wider (2689 fine vertices on the skirt, from 8296 without a panel);
    a closed slit has nothing holding its sides together.
- **Step 7, trims, stitches and decorations on drapes: done.** As in
  "The drape's UV panel" above; format version 8 (the metadata's
  `panels`: each drape's panel's name and decorations).
  - The editor: on a drape's panel, the stitch (S), trim (B) and
    decoration (D) tools work as on a piece: topstitch a band's line,
    trim the hem and edges, put rivets on it. The trim tool trims a slit
    too, both its sides at once. The UV view draws a slit's trim either
    side of it.
  - The viewer draws each drape's parts on its fine mesh as placed.
  - `data/garments/skirt.garment`: the cream band's line topstitched
    (thread in each side's shade), and ivory lace round the hem and up
    both sides of the slit. Standing, the slit's lace shows in the
    opening, the leg through it; a frill on the hem (tried, not in the
    example) waves and flares, and both follow the hem in a fall.
  - Tests: a panel's lace, thread and rivet are where they were put on
    the grid (the hem's on its last row, the slit's by its column, the
    thread either side of the band's line); parted 10 cm, no trim's face
    spans the slit. The editor trims, stitches and decorates a panel,
    and the pattern compiles to a rig with the parts, reads back the
    same, and reopens with the slit's trim. Trimmed segments join into
    lines but not round a slit's tip. The format rejects trim on a
    panel's inner edges, a slit side trimmed twice, and gathers.
  - Left for later: near a slit's tip, where its sides overlap at rest
    (the slit gapes out of its plane), one side's lace can show over the
    other's cloth; tapering a slit's trim to its tip would hide it.
    Lacing through a panel's eyelets isn't offered (the lacing tool
    takes the body's).
- **Step 8, pleats: done.** As in "Pleats" above; format version 9
  (`pleats` on a drape: `kind`, `width`, `depth`).
  - The editor: the drape tool's settings have No, Knife and Box pleats,
    a pleat width (1 to 20 cm) and a depth (up to 5 cm).
  - `data/garments/pleatedskirt.garment`: a navy band, stitched, and a
    dark green canvas drape, 48 cm, knife-pleated at 4 cm and 1.2 cm
    deep: 23 pleats. Its creases are crisp standing, and they follow the
    cloth walking and in a fall. A box-pleated variant (8 cm, 1.5 cm) was
    tried and looks right too.
  - Tests: the profiles' creases and means; splitting a piece keeps its
    lines, cuts, trims and regions; a pleated drape's lift is in range,
    centred, zero at the top, with one crease a pleat (two for box), and
    each vertex is its lift off the surface; a pleated panel with a slit
    and lace is split and keeps both.
  - Left for later: a panel's pleats are soft-shaded and its mesh up to
    16 times finer; its crease marks in the UV view are approximate where
    the panel is split unevenly. Pleats aren't simulated, so they don't
    swing open as real ones do.
- **Step 9, gameplay scaling: done.** As in "Gameplay scaling" above.
  - The viewer: a body's drapes follow its root bone; a ragdoll is
    gameplay's 1, standing the View tab's "Drape looseness" (0 by
    default), with a readout of the looseness and its turn and jolt
    parts. A hop (H, `-hop`) now steps the drapes: each landing loosens
    them to about 40 to 60%, and the hem swings; a fall and a hang are
    free as before (turned and gameplay both 1).
  - Tests: standing, leaning 20 degrees, walking (1.3 m/s, a 2 cm bob, a
    15 degree sway) and turning slowly are held; bent 50 degrees is
    about 30% loose; lying and hung are free; falling is about 80% loose,
    spinning at 8 rad/s free. Let go by gameplay it is free at once,
    still 70% loose 0.1 s after, and held 3 s later; a Reset and a jump
    elsewhere isn't a jolt. The rig's holds scale as above, the hem by
    the looseness, the rows above less. A hold narrowed on cloth 30 cm
    off its targets closes in no faster than `HoldReturn`.
  - Left for later: at a hop's landing the skirt's top rides over the
    band's frill (it did before, held as authored); the thresholds are
    first guesses, untuned against real animations, which the viewer
    doesn't have (only poses, the hop and the ragdoll).
- **Skin-bound drapes clear the skin.** The pleated skirt, not simulated,
  showed skin through it at the front of the thighs and the top of the
  buttocks' cleft: the fine mesh between particles 4 mm off the skin cut
  into the body's curves (2.5 mm at worst plain), and the pleats' inner
  folds dipped deeper. `DrapeRest.Lift` lifts each fine vertex to clear
  the skin by 4 mm at rest (`FineVerts` takes the rest); the cloth still
  follows the cleft. `TestDrapeRestLift`: a plain and a pleated
  skin-bound skirt, 187 and 411 fine vertices inside the skin unlifted,
  none lifted. Posed away from rest a skin-bound drape can still meet the
  legs, as any skin-bound garment can.
