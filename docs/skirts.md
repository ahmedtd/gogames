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

## Binding the garment

- The waistband stays skin-bound, as now.
- Below a line, each render point binds to a cell of the grid (its
  position in the cell, plus an offset along the grid's normal), so the
  fine mesh rides on the simulation.
- The particles' radius is the clearance: the render surface may sit a
  little inside it, which is fine for a skirt hanging away from the legs.
- The current skin-bound result becomes the rest shape the simulation
  starts from, its skinned target and its backstop.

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
3. **Garment binding.** A skirt region in the pattern: the grid built from
   the garment, render points bound to it, the rest shape from the
   skin-bound fit.
4. **Gameplay scaling.** The max-distance scale and drive fade from the
   body's state.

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
- **Step 2, viewer prototype: working.** S puts a cone skirt round the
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
    garment binding (step 3) puts a fine mesh on it. Standing, the cone
    holds its flare like a stiff petticoat; a softer squeeze or a rest
    shape draped offline would hang better.
