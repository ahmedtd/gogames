# Drapes: skirts and other free-hanging cloth

How skirts and other drapes are built and move. The garment pipeline they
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
  panel, as on pieces: a frill on the hem, lace on a slit.

As built:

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

As built:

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

## Cost

A 16-by-6 skirt (96 free particles, about 550 constraints) against six
capsules and a plane, at 10 substeps: 0.3 ms a frame on one core
(`BenchmarkStep`). Characters can be simulated in parallel; float32 and
fewer bend constraints are there if it needs to be cheaper.

## Limits

- Self-collision is off, so a skirt crumpling on itself passes through.
- Very tight skirts are better left skin-bound.
- Cloth trapped between the legs (kneeling) is only as good as the
  capsules' fit there.
