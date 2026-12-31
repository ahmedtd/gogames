# Eyebrows and eyelashes

How figures get eyebrows and eyelashes: MakeHuman's, fitted and skinned
with the head. The figures they go on are in [figures.md](figures.md).
Hairstyles are our own, grown from the scalp and simulated:
[hairstyles.md](hairstyles.md). They share the colour and the shading
below.

## Decisions (agreed)

| Question | Decision |
| --- | --- |
| Geometry | MakeHuman's eyebrow and eyelash meshes: textured quads ("cards"), fitted to the body with `.mhclo` like the eyes. |
| Rendering | Two passes: a cut-out at high alpha that writes depth, then a blended pass for the soft edges. A strand-direction highlight (Kajiya-Kay style, two shifted lobes). Raster and ray traced alike. |
| Colour | A parameter. The textures are made grey and tinted. The colour comes from melanin, in keeping with the skin model. |
| Motion | Skinned with the head only, like the eyes. No simulation. |
| Hairstyles | Ours (hairstyles.md). MakeHuman's ten hairstyles, their guide grid and chains (`HairRig`, `JobHair`) were here first, and were removed when ours replaced them (History, below). |

## What MakeHuman provides

The 1.x system assets (`makehuman_system_assets_cc0.zip`, the same pack
the skin layer maps and the male skin came from) hold **12 eyebrows**
and **4 eyelashes**, each a small mesh and a 512² RGBA texture, CC0 in
their file headers.

- **Fitting.** `.mhclo` files, as the eyes use, so they follow body
  morphs. Eyelashes fit to the `helper-*-eyelashes` groups, eyebrows to
  the body.
- **Material.** Transparent, alpha-to-coverage, not back-face culled.
- **Colour in the texture.** Painted dark.

## Assets

- `data/third_party/makehuman/data/eyebrows/<name>/` and
  `data/third_party/makehuman/data/eyelashes/<name>/` hold the `.obj`,
  `.mhclo`, `.mhmat` and texture, in MakeHuman's layout.
- `.obj` and `.png` are in Git LFS, as the other MakeHuman assets are.

## Colour

A proxy's texture is turned grey at load: each texel's linear luminance
is divided by the mean luminance of its solid texels, so the grey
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
  texels clip at white. It takes about 10 ms a texture.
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


Grown hairstyles use the same material (`figure.HairMaterial`) on their
strand cards, with their own texture (hairstyles.md).

## Exploring: the viewer's Hair mode

mhviewer's Hair mode (docs/viewer-ui.md) holds the hairstyle's
authoring (hairstyles.md) and, below it, picks the eyebrows and
eyelashes and sets their colour by swatch or melanin; the strand
highlight turns off to compare. `-eyebrows eyebrow001`, `-eyelashes
eyelashes01` and `-haircolor blonde` choose them at the start, for
captures. They are fitted with the body on the viewer's morph worker,
so they follow the sliders, the poses and the ragdoll.

The morph results carry a sequence number, and the viewer only takes
the newest: a capture had drawn the body from a ragdoll step before the
last one and the hair from the last, and the scalp had shown bald where
they disagreed.

## History

Figures first wore MakeHuman's ten system hairstyles as well (afro01,
bob01, bob02, braid01, long01, ponytail01, short01 to short04): cards
and a scalp shell, fitted like the eyebrows. Long hair was simulated
on a coarse cloth grid that the cards rode on (`figure.HairRig`, placed
on the GPU by `JobHair`), and braids and ponytails on a one-column
chain; the figures testbed wore long01, afro01 and short02. It worked,
but upside down the hair folded sharply at the nape, with nothing above
the grid to say how it would fall from the scalp, and the afro's cards
could take no highlight. Our own hairstyles, grown from the scalp
strand by strand, replaced them (hairstyles.md, stage 5); the commits
before that one hold the old code and assets.

## State

- [x] Static hair
- [x] Long hair simulated (since replaced: hairstyles.md)
- [x] Chains (since replaced)
- [x] Hairstyles cut over to ours; eyebrows and eyelashes remain
