# Figures in a game

The first step towards the engine (docs/raytracing.md says why): a program
under `games/` that draws dressed figures with `lib/figurerender`,
without the viewer. What it needs from the viewer goes into a library,
`lib/figure`, which the viewer uses too, so there is one copy.

## `lib/figure`

A `Figure` is one person: a body shape, a skin, eyes and an outfit,
posed each frame and drawn by a `figurerender.Renderer`.

- `LoadAssets(dataDir, AssetOptions)` loads what every figure shares, once:
  the MakeHuman model and modifiers, the default skin mesh (by default
  `clothing.DefaultSkin`) and its clothing surface, the eyes and their
  texture, and the skin layer maps. `Assets.Skin(name)` loads another
  skin mesh once, on first use: `base`, or one in `data/proxymeshes`.
- `New(renderer, assets, Spec)` makes a figure. A `Spec` is the body's
  values (modifiers, and the skin tone under `skin/` IDs, as in the
  viewer), the garment files, innermost first, and the skin mesh (""
  for the assets' default; `male_generic` for a man). Every skin shares
  hm08's UV layout, so garments fit any of them. It also names a
  hairstyle, eyebrows and eyelashes, and their colour (docs/hair.md),
  or carries a grown style (`Style`, docs/hairstyles.md) in place of
  the hairstyle, simulated with the drapes and held as loosely.
  `New` morphs the body,
  bakes its skin (and body paint), conforms and dresses the garments,
  hangs the drapes at rest, and adds the meshes. It is slow (a second or
  so): a game does it while loading.
- Each frame:
  - `Step(dt, g, place)` takes the bone transforms (from `Solve` on a
    `mh.Pose`, or a ragdoll's) and where the figure stands (`place`, an
    affine transform of the figure's own frame, feet on y = 0, facing
    +z), swings the soft tissue, skins the skin, eyes and garments, and
    steps the simulated drapes and hair against the body and the
    floor (y = 0 in the world). It only touches the figure, so figures can step on their
    own goroutines.
  - `Upload()` writes the step's vertices into the renderer's meshes, on
    the renderer's goroutine.
- `Remove()` takes the meshes out.

Positions are world positions: the renderer draws every mesh untransformed,
and a figure's place is folded into its bone transforms, so the skinning,
the garments, the drapes' targets and their colliders all agree.

What moves from the viewer:

- the mesh topology and vertex packing (`topology`, `pack`),
- the materials of skin, eyes and garments (`garmentMaterial`),
- the drapes' meshes, their fitting and stepping, and the soft spheres,
- the skin tone's sliders and `toneOf`, and body paint's compositing,
- the preset poses, with a blend between two of them;
- animations' motions (`Motion`, from a bake), their `Player`, which
  fades one into the next, and `SolveMotion` for the figure's body
  (docs/animation.md).

The viewer keeps its own wardrobe, morpher and drapes state (it swaps
skins, edits garments and hangs a ragdoll), but calls these.

Not yet: levels of detail, sharing one body shape between figures,
moving the skinning to the GPU, a walk cycle.

Cost, on a Ryzen 9 3900X: the assets load in about 0.4 s and each figure
takes 0.5 to 0.7 s to make. A step of a figure in a dirndl and a pleated
skirt takes about 11 ms of one core, spread over skinning and fitting
the skin, placing the garments' parts, packing vertices and the drapes;
no one part dominates, so the next big saving is skinning on the GPU.
Baked at rest (below), the step takes about 6.3 ms: skinning is 56% of
it and the drapes 40%. Frames are the same but for the skirts' swing,
which the cloth simulation amplifies from tiny differences at the waist.
Skinned on the GPU, the step takes about 2.8 ms, all of it the drapes
(the cloth's steps, the fine mesh and its packing), and frames match the
CPU's to a level of colour.

`figurerender` skins on the GPU: `AddBones` makes a set of bone
transforms, `SetSkin` gives a mesh its rest vertices and influences (at
most `MaxInfluences`, eight) and the bones it follows, and `SetBones`
sets the transforms, which pose the mesh at the next `Draw` in a compute
pass before the frame (and before the ray tracer rebuilds its
acceleration structures).

A drape's fine mesh, its two faces, and the trims and stitches on it are
made by a deformer (`AddDeformer`): a block of words holding fixed
arrays and the particles, which the figure writes each frame (`Write`),
and a chain of jobs the next `Draw` runs in a compute pass: a blend of
the fine vertices from their particles (`FineVerts`), an emit of the
fine mesh with its normals into each material's mesh, and for each part
a place (`DressPart.Place`) and an emit. The CPU sends a drape's
particles and their normals, a few thousand floats, instead of its
meshes. A figure's step falls to about 1.6 ms, all of it the cloth's
steps; frames match to a level of colour. Normals are taken about each
polygon's first point: in f32, positions a metre out would swamp a
thread's millimetres.

## Skinning on the GPU

A figure's shape is fixed once it is made: the body, the garments' fit
and relaxation, the lift that keeps each garment over the one under it,
the gathers' puffing out, and where each part (a thick material's
extrusion, stitches, trims, eyelets, lacing) sits on its garment. Only
the pose changes. The viewer re-applies all of these to the posed
garment every frame, because its garments change as they are edited; a
game's do not.

So a figure bakes every mesh at rest when it is made: each vertex gets
its rest position, its rest normal and its bone influences, merged from
what it is built on (a replacement skin's vertex from its reference
vertices', a part's point from the garment vertices it is placed on).
A frame is then the same linear blend skinning of every mesh, which a
compute shader can do. Offsets out from the surface (lifts, gathers,
trims) turn with the blended bones rather than following the posed
surface's normal; at sharply bent joints that may thin or thicken them
a little.

Steps:

1. Bake at rest, skin on the CPU. Compare frames with the old way.
2. Skin on the GPU: the rest positions, normals and influences (at most
   eight a vertex, the strongest, renormalized) in storage buffers, the
   bone transforms in a uniform or storage buffer, and a compute pass
   that writes the posed vertices into the renderer's shared vertex
   buffer before the frame draws (and the ray tracer's acceleration
   structures are rebuilt from it).
3. The drapes: their targets and the garment tops they hang from are
   skinned on the CPU (a few hundred points), and the cloth stays on the
   CPU. The fine mesh and the parts placed on it are made on the GPU
   from the particles (figurerender's deformers, below).

## The program: `games/figures/cmd/figures`

A few figures with different bodies and outfits on a floor, seen through
an orbit camera (drag to orbit, wheel to zoom, WASD to move): the
testbed for `lib/humanrig` (docs/humanrig.md). The bodies differ: a
slight woman, a heavier one with larger breasts, and a man on the male
skin (bare-chested in a skirt, as the garments are all women's). Each
figure's rig walks them to their move target and keeps them looking at
their focus, both balls with handles to drag about, so the skirts swing
as they go. A figure plays a stock motion's bake where it fits the body
(the default woman's), else the keys' interpolation while the animation
is solved for the body in the background (a second or so each, one at
a time), faded into when done; `-nosolve` skips the solves. K knocks
them out: each falls as their powered ragdoll, legs limp, the arms still holding
the pose (docs/animation.md); K again stands them up. F lets the
planted feet slide as the motions alone put them, to compare, and F
again holds them. Space has them run (`-run` starts them running), and
Space again walk. They breathe harder the more they have been running;
`-exert` starts them spent. It is ray traced
where the GPU has ray queries, else rastered (`-render`); R toggles.
`-capture` renders a frame offscreen to a PNG, after the solves and
`-time` seconds of motion (knocked out at `-limp` seconds, if given);
`-move`, `-focus` and the camera's flags set the scene for it.

## State

- [x] `lib/figure`, and the viewer on it
- [x] `games/figures` (`games/figures/cmd/figures`)
- [x] Skinning at rest, on the CPU
- [x] Skinning on the GPU
- [x] Drapes' fine meshes and parts on the GPU
