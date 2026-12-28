# Hair, eyebrows and eyelashes

How figures get hair, and how long hair moves. The figures it goes on are
in [figures.md](figures.md). The simulation reuses the drapes' cloth
([drapes.md](drapes.md)).

## The problem

Every figure is bald, with no eyebrows or eyelashes. That is the biggest
gap in how they look. Hair needs to:

- look good and draw cheaply: many figures on screen, not film fidelity;
- come in several styles, in any natural colour;
- **respond physically when the body is upside down.** A figure hung by
  the ankles has long hair falling past the head, not stuck up along the
  back. The same is true, less dramatically, for a figure lying down,
  thrown, or jolted.

## Decisions (agreed)

| Question | Decision |
| --- | --- |
| Geometry | MakeHuman's hair meshes: textured quads ("cards"), fitted to the body with `.mhclo` like the eyes. No strands. |
| Styles | All ten of MakeHuman's 1.x system styles, plus its eyebrows and eyelashes (CC0). |
| Rendering | Two passes: a cut-out at high alpha that writes depth, then a blended pass for the soft edges. A strand-direction highlight (Kajiya-Kay style, two shifted lobes). Raster and ray traced alike. |
| Colour | A parameter. The textures are made grey and tinted. The colour comes from melanin, in keeping with the skin model. |
| Long loose hair | Simulated as a drape: one coarse cloth grid per style (`lib/cloth`), which all its cards ride on. Held to its skinned shape when calm, let go when ragdolled, hung or turned from upright, as skirts are. |
| Braids and ponytails | A chain: a one-column cloth in `lib/cloth`, with the same tethers, colliders and hold. No separate spring-bone system. |
| Short styles, eyebrows, eyelashes | Skinned with the head only. No simulation. |
| Strands | Not planned. Strand rendering needs compute rasterization, order-independent transparency and groomed strand assets. wgpu ray queries only hit triangles. Too much for this fidelity target. |

## What MakeHuman provides

The 1.x system assets (`makehuman_system_assets_cc0.zip`, the same pack
the skin layer maps and the male skin came from) hold:

- **10 hairstyles:** afro01, bob01, bob02, braid01, long01, ponytail01,
  short01 to short04. Each is 500 to 4,200 quads and a 2048² RGBA
  texture. All are CC0 in their file headers.
- **12 eyebrows** and **4 eyelashes**, each a small mesh and a 512² RGBA
  texture.

How they're built:

- **Cards and shells.** For example:
  - long01 is a scalp shell plus 17 strips, each 1 quad wide and 74
    long. They wrap round the head and hang to the waist, stacked in
    layers for volume.
  - braid01 is a scalp shell and a braid of interlinked rope pieces.
  - ponytail01 is a scalp shell and a tail of strips.
  - The short styles, the bobs and the afro sit close to the head.
- **Fitting.** `.mhclo` files, as the eyes use, so the hair follows body
  morphs. The hanging parts of the long styles are fitted to
  `helper-hair`, an invisible shell of the base mesh behind the back
  (428 vertices, down to the waist), skinned to the spine. Eyelashes fit
  to the `helper-*-eyelashes` groups, eyebrows to the body.
- **Material.** Transparent, alpha-to-coverage, not back-face culled.
- **No simulation.** Skinned as MakeHuman has them, long01 stays stuck
  up along the back when the body is upside down.
- **Colour in the texture.** Painted brown, with darker tips.

## Assets

- `third_party/makehuman/data/hair/<style>/`,
  `third_party/makehuman/data/eyebrows/<name>/` and
  `third_party/makehuman/data/eyelashes/<name>/` hold the `.obj`,
  `.mhclo`, `.mhmat` and texture, in MakeHuman's layout.
- The hair textures are scaled down to 1024², the renderer's texture
  layer size, which they'd be scaled to anyway. This keeps the LFS size
  down.
- `.obj` and `.png` are in Git LFS, as the other MakeHuman assets are.

## Colour

A style's texture is turned grey at load: each texel's linear luminance
is divided by the mean luminance of the style's solid texels, so the grey
texture averages one half and keeps the painted variation (darker roots
or tips, strand detail). The mesh's tint is then twice the hair colour,
so the hair's mean albedo is the colour asked for.

The colour comes from two melanin concentrations, as real hair's does
(d'Eon et al., "An Energy-Conserving Hair Reflectance Model", 2011):

- eumelanin (brown to black) absorbs about σ = (0.419, 0.697, 1.37) per
  unit;
- pheomelanin (red to yellow) about σ = (0.187, 0.4, 1.05) per unit;
- the albedo is about exp(−(e·σ_eu + p·σ_pheo)).

So black is high eumelanin, brown medium, blonde low, red is pheomelanin
with little eumelanin, and grey or white hair has almost none.
`figure.HairColor(eumelanin, pheomelanin)` gives the linear albedo, and
there are presets for the common colours (`BlackHair`, `DarkBrownHair`,
`BrownHair`, `BlondeHair`, `RedHair`, `GreyHair`).

As built:

- Light seen from a head of hair has crossed a few fibres, which deepens
  the colour: the absorption is doubled (`hairPath`).
- A little light reflects off the fibres' surfaces uncoloured: an albedo
  floor of 0.02. Hair with no melanin is 0.75.
- The grey texture's scale is found by bisection over a histogram of its
  luminance, so its solid texels average one half even where bright
  texels clip at white. It takes about 10 ms a style.
- Eyebrows take the hair's colour at 0.6 of it, eyelashes at 0.25:
  their hairs are coarser and denser.
- The simple absorption model saturates: `BrownHair` reads a little
  auburn under the testbed's lights. `DarkBrownHair` is a plainer brown.

## Rendering

### Two passes

Cut-out alpha alone has hard, aliased edges, and the renderer has no
multisampling or temporal anti-aliasing. So hair draws twice:

1. **Solid:** in the opaque pass, texels at or above the cutoff, writing
   depth.
2. **Fringe:** in the blended pass, texels below the cutoff and above a
   floor, blended by their alpha, testing depth but not writing it.

A material marks itself as having a fringe (`Material.Fringe`, the floor).
The renderer draws such a mesh in both passes.

Ray traced, the same split:

- primary and shadow rays take the solid texels as cut-out hits;
- the fringe texels are see-through layers, like sheer cloth, with the
  texel's alpha as their opacity;
- shadow rays are dimmed by them, as by sheer cloth.

### Strand-direction highlight

Hair's highlight runs across the strands, a band that moves as the head
turns. It comes from the strands' direction, not the surface's normal
(Kajiya and Kay, 1989; Scheuermann, "Hair Rendering and Shading", 2004):

- **The strand direction** is the texture's v direction on the surface.
  MakeHuman's hair textures run their strands along v. Raster, it comes
  from screen derivatives of the position and UV. Ray traced, it is the
  hit's UV gradient, which hits already compute for bumps.
- **Two lobes:**
  - a primary, white, shifted a little towards the root;
  - a secondary, tinted with the hair colour and broader, shifted
    towards the tip.
- **Diffuse** is wrapped, as the skin's is, so the hair isn't flat where
  the light grazes it.

A Grain kind, `GrainHair`, selects this shading.

As built:

- `figure.HairMaterial`: cutoff 0.6, fringe floor 0.08, wrap 0.3, the
  first lobe's strength 0.12 at exponent 60, the second half as strong
  at a quarter of the exponent, shifted by 0.1.
- **Curly hair has no highlight.** The afro's strands run along v only
  in short runs, so a highlight across them lands in patches that follow
  its cards. A style tagged `afro` is `Hair.Curly`, and shades with
  wrapped diffuse alone.
- **Eyebrows and eyelashes cast no shadow** (`Material.NoShadow`), ray
  traced. Their shadows on the face were as dark as the key light makes
  them, and looked strange: a real scene's ambient light washes them
  out. Such a mesh's instance mask is its kind shifted up three bits,
  which the camera's rays look for and the key light's don't.
  `TestNoShadow` checks a quad in the key light's way, casting and not.
- **No rim light.** The general shading adds a rim at grazing angles.
  On hair, cards seen edge-on caught it as thin light lines along their
  seams, so hair's shading leaves it out.
- `figurerender`'s test `TestFringe` checks a fringed quad, raster and
  ray traced: clear below the floor, solid above the cutoff, and blended
  by the texel's alpha (0.3) between.

## Simulation

### Long loose hair: a guide grid

A long style gets one coarse cloth grid, which all its cards ride on:

- **The grid.** Fitted to the style's hanging part at rest: rows down
  from the nape and the edge of the scalp, columns round the back of the
  head, about 12 round by 6 to 8 down. The first row is pinned to the
  skinned scalp.
- **Binding.** Each card vertex binds to the grid point nearest it, plus
  an offset along the grid's normal. This is the drapes' binding (its
  fine mesh rides on its grid). The layers keep their offsets, so they
  can't pass through each other, however the grid moves.
- **Upper vertices.** Vertices above the grid's first row (the scalp
  shell, the top of the cards) stay skinned. The binding blends from
  skinned to grid-bound over the first row, so there is no seam.
- **The cloth.** `lib/cloth` as the skirts use it:
  - XPBD in small substeps;
  - a tether per particle to its column's top;
  - particles as spheres against the body's capsules (the ragdoll's
    head, neck, shoulders, torso and arms) and the soft-tissue spheres;
  - a backstop behind the skinned shape.
- **The hold.** The skirts' `clothing.DrapeHold`:
  - held to the skinned shape when standing or walking, so the hair
    looks as authored;
  - let go by gameplay (ragdolled, hung, grabbed), by the turn from
    upright, and by a jolt.

  Each row's max distance grows down the hair, as a skirt's does from
  waistband to hem. Upside down, the hold is fully let go, and gravity
  takes the hair down past the head.
- **Rendering.** The grid's particles go to the GPU each frame, and the
  deformer jobs place the card vertices from them, as for a drape's fine
  mesh.

As built (`figure.HairRig`, lib/figure/hairsim.go):

- **Which styles.** A style is rigged if some of its pieces (connected
  runs of faces) hang at least 10 cm below the base of the skull. Of the
  vendored styles the scalp shells, the bobs and the short styles reach
  at most 8 cm below it, and the tails at least 14, so the gap is wide.
  That is long01, braid01 and ponytail01. Only the hanging pieces' vertices
  are bound; the rest stay skinned. A style whose hanging part is
  narrower than 12 cm gets a chain (below) and not a grid.
- **The grid** is fitted to the hair at rest, by angle round the head's
  vertical axis and by height:
  - The first row is at the middle of the neck (`neck02`'s joint).
    Higher, at the base of the skull, the hair beside the ears would
    need the grid to wrap round to them. Rows narrowing down the back
    to follow it were tried: cards falling across a row's edge were
    torn between skinned and simulated, and stuck out as sheets.
  - The columns span the hair below the first cell, about 5 cm apart;
    the rows are about 6 cm apart, down to the tips. long01 on the
    default woman is 10 rows by 7 columns.
  - Each grid point is at the hair's mean radius near it, and takes the
    bone influences of the hair near it, which skin its target.
- **Binding.** The grid's surface is Catmull-Rom over the particles.
  Each vertex below the first row is bound to its closest point on the
  rest surface (a few Gauss-Newton steps from its angle and height),
  with its offset in the surface's frame there (down, across, out),
  so the offset is almost all along the normal. A vertex beside the
  grid's edge by more than 1.5 cm fades back to skinned over as far
  again: an offset in the surface's plane is a lever that would swing
  it out.
- **The cloth:** `figure.HairGrid`, 0.15 kg, particles 2 cm across,
  rigid along the lines, soft to fold. Its tips may be 8 cm from their
  targets when held, pulled back at 3 per second; looser, scaled as a
  skirt's (`clothing.LooseHold`). It shares the figure's hold, its
  colliders (the ragdoll's capsules, the soft spheres, the floor) and
  its fixed steps with the drapes.
- **On the GPU.** A deformer job (`JobHair`) skins each vertex by the
  bone transforms and blends it to its place on the grid; an emit job
  writes the mesh with its normals. The CPU sends the bones and the
  grid's points and directions, and steps the cloth: about 0.25 ms a
  frame for long01. Placing the vertices on the CPU (`HairRig.Place`,
  which the viewer uses, and the tests compare against) took about 1 ms
  more.
- **Clear of the body.** Before binding, the rest grid's points are
  pushed out of the body's colliders at rest (`figure.BodyColliders`:
  the ragdoll's capsules and the soft spheres, as the cloth collides
  with), so the hold's targets are places the cloth can reach. braid01
  lies on the back, and its points were up to 3 cm inside the chest's
  capsule: held, it was pushed 10 cm off its targets.
- **Tests.** `TestHairRig`: long01 gets a grid and braid01 and
  ponytail01 chains, and the short styles and bobs aren't rigged; placed
  on its rest grid the hair is where it was fitted; the normals face
  out. `TestHairHang`, for each: upright, the cloth settles within the
  hold's 8 cm of its targets; turned upside down, the tips fall 25 cm
  past the crown. `TestFigure` checks the GPU's hair against `Place`,
  for long01 and ponytail01.
- **Known looks.**
  - Upside down, the hair folds sharply over the first row, at the
    nape: from behind, the fold reads as a cut edge. Above it the hair
    is skinned as authored, standing up off the inverted head. A
    MakeHuman style is only cards and a shell, with no roots or strands
    to say how it would fall from the scalp.
  - Lying on her back, the hair is squeezed out from under her onto the
    floor by the shoulder: the torso's capsule rests on the floor and
    leaves it no room.

### Braids and ponytails: a chain

A braid or a ponytail's tail is one particle column: the same `lib/cloth`
grid with one column. It is pinned at the tie, tethered and held the same
way, and colliding with the same capsules. The tail's vertices bind to the
chain, with their offset in the chain's frame.

As built, a chain is a `HairRig` one column wide, with the grid's
binding, cloth, hold and GPU job:

- **The centreline** starts at the top of the hanging pieces (a
  ponytail's tie, the top of the braid) and runs through the middle of
  their vertices in 1 cm slices down to the tip, resampled every 6 cm.
  braid01 is 9 points, ponytail01 9.
- **The frame.** A column has no across direction of its own, so it is
  the body's left-right, carried by the bones that skin each point; out
  is square to both, away from the body. A vertex's offset is in that
  frame, and it fades to skinned beside the chain only by its distance
  across.
- **Hung by the ankles,** braid01 and ponytail01 fall past the head, as
  long01 does. Upright, the braid swings up to 10 cm from its targets as
  it starts and settles at 6 cm: it is long and the hold is loose.

### Not simulated

Short styles, the bobs at first, eyebrows and eyelashes are skinned with
the head, like the eyes.

## Stages

1. **Static hair.** Vendor the assets; load and fit them; draw them
   skinned with the two passes, the strand highlight and the colour.
   `figure.Spec` gets a hairstyle, eyebrows, eyelashes and a hair colour
   (`Hair`, `Eyebrows`, `Eyelashes`, `HairColor`); the figures testbed
   gets a style each: long01 blonde, afro01 black, short02 dark brown.
2. **Long hair simulated:** the guide grid for long01. Tested hung by the
   ankles (mhviewer's `-ragdoll -hold ankles`) and in the figures game.
3. **Chains** for braid01 and ponytail01.
4. Later, if wanted: the bobs swinging a little; our own procedural hair
   cards, made like the parametric clothing, for more styles.

## Exploring: the viewer's Hair mode

mhviewer's Hair mode (docs/viewer-ui.md) picks a hairstyle, eyebrows and
eyelashes, sets their colour by swatch or melanin, and turns the strand
highlight off to compare. `-hair long01,eyebrow001,eyelashes01` and
`-haircolor blonde` choose them at the start, for captures. The hair is
fitted with the body on the viewer's morph worker, so it follows the
sliders, the poses and the ragdoll (`-ragdoll 2 -hold ankles` hangs the
body, the test for stage 2).

The morph results carry a sequence number, and the viewer only takes
the newest: a capture had drawn the body from a ragdoll step before the
last one and the hair from the last, and the scalp had shown bald where
they disagreed. The simulated hair is skinned with the bone transforms
of the body drawn, not the latest pose, for the same reason: in a hop
the scalp had led the head by a frame and cut into it.

## State

- [x] Static hair
- [x] Long hair simulated
- [x] Chains
