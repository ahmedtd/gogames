# Ray-traced figures

A ray-traced 3D view for the viewer (`tools/mhviewer`). The camera's rays
are cast with WGPU ray queries, as in `games/wgputest/cmd/windowtest`, with
shadow rays for the key light. Its renderer becomes a library that a
WGPU game engine in this repository can draw bodies and outfits with.
This is the plan and its state; open items are at the end.

## The library: `lib/figurerender`

The viewer's renderer (it was `tools/mhviewer/gpu.go` and `shader.wgsl`)
is now `lib/figurerender`. Its interface is what the viewer used:

- `New(device, queue, format)` makes a renderer; `Capture` draws a frame
  offscreen and reads it back.
- `AddMesh(label, vertices, indices, Material)` returns a `*Mesh`. A
  mesh's `Visible` and `Overlay` (drawn last, through everything, as the
  bones are) are fields. `SetIndexCount` draws only some of a mesh's
  indices, for meshes of a varying number of triangles.
- `UploadVertices`, `WriteIndices`, `UpdateTexture`, `UpdateSurface` and
  `RemoveMesh` (freed a few frames later, by `Collect`) change meshes.
- `Draw(encoder, target, width, height, Viewport, View)` clears the frame
  and draws the meshes into the viewport.
- A vertex is 32 bytes: position, normal and UV as float32
  (`VertexStride`). A UV's v runs down the texture, as image rows do.

`Material` is the viewer's old `material`: tint, alpha cutoff, diffuse
wrap, specular strength and shininess, the grain (leather's pebbles, a
plain weave, lace, a cord's twist, gathered folds) with its strength (0:
smooth) and scale, the sheer opacity, the albedo texture (sRGB) and the
body paint surface texture (linear). `MipChain` and the sRGB conversions
go with it.

`View` is the camera as the renderer needs it: the eye, its right, up and
back axes, the vertical field of view, and the key and fill lights'
directions. The viewer's orbit camera, picking rays and projection stay
in the viewer and make a `View` each frame. An engine makes its own.

The skin model is unaffected. `lib/skin` bakes the skin's colour into a
texture on the CPU; on the GPU, skin is a textured material with a wide
diffuse wrap.

The shader is split: `material.wgsl` has the materials' parameters,
grain heights, lace and lighting (`light`), shared by both backends, and
`raster.wgsl` the raster backend's entry points. WGSL has no includes, so
Go joins the sources (`shaders.go`).

## The ray-traced backend

`figurerender` gets a second backend behind the same interface, chosen
per frame. The viewer flips between them; an engine uses whichever it
wants.

### Scene

- **Mesh pool.** All meshes' vertices sit in one vertex buffer and their
  indices in one index buffer, sub-allocated per mesh, so one shader can
  read any mesh's triangles. Both buffers are also BLAS inputs and storage
  buffers. The raster backend draws from the same pool, at each mesh's
  offset.
- **Materials** are an array in a storage buffer, indexed per mesh.
- **Textures.** The vendored naga's WGSL front end has no
  `binding_array`, so the albedo and surface textures go in 2D texture
  arrays, one layer per texture, resampled to the array's size. Untextured
  meshes (most garments) point at a white layer.
- **Acceleration structures.** Each mesh has a BLAS. It is rebuilt when
  its vertices change, which for the posed skin and the simulated drapes
  is most frames, and recreated when its triangle count changes. Every
  frame the TLAS is rebuilt over the visible, non-overlay meshes. An
  instance's custom index is its mesh's slot in the pool. Its mask says
  what the mesh is:
  - opaque (bit 0), alpha-tested or lace (bit 1, non-opaque geometry),
  - sheer (bit 2).

### Shading without screen derivatives

The raster shader uses `dpdx` and `fwidth` for bump mapping without
tangents, and to fade grain that shrinks below a pixel. A full-screen ray
pass has neither, so:

- **Pixel footprint** comes from a ray cone: its width at a hit is the
  hit distance times the pixel's angle, widened by the slant. It replaces
  the screen derivatives of the world position, and picks texture mip
  levels (`textureSampleLevel`), through the triangle's UV-to-world
  scale.
- **Bump mapping** uses the hit triangle's tangent frame, from its
  positions and UVs. The procedural height's gradient is taken by finite
  differences at about the footprint's scale. Gathered folds' phase runs
  along u, so their bumps use the same frame.
- **Alpha cutoff and lace** use a candidate loop: a non-opaque candidate
  is confirmed only where its texture's alpha (or the lace's cover) keeps
  it. Shadow rays do the same, so lace casts lace-shaped shadows.
- **Sheer layers.** The camera ray first finds the nearest opaque hit,
  skipping sheer meshes. Then it collects the sheer layers in front of
  that hit, nearest first, up to four, and composites them front to back.
  Each layer lets through what the raster shader's alpha says. A shadow
  ray through a sheer layer keeps that fraction of the light.
- **Front and back faces** come from the intersection's `front_face`, as
  the raster shader's `front_facing`.

### Lighting

The key light casts shadows. The fill and the sky stay unshadowed, as
today, so the ray-traced image reads like the raster one plus shadows.
Comparing the two images for a capture shows where the substitutions
above drift.

Wrapped diffuse lights a surface a little past its terminator, where the
key's shadow ray would say it is in shadow. Shadow rays start a little
off the surface, along the normal (scaled by the footprint), and the
shadow fades in across the wrapped band. Low-poly meshes need this to
hide their facets in the shadow.

### Overlays

Bones and the other overlays are drawn through everything, so they need
no depth. The raster backend draws them over the ray-traced frame.

### Device

The example requires `FeatureRayQuery` when the device is made, and gogpu
can only require features, not ask for them if present. The viewer probes
the adapter itself first, and requires the feature only where the
adapter has it. Without it, the ray-traced view is greyed out, with the
reason in its tooltip. Ray queries are on Vulkan only here.

## The viewer

- A "Ray traced" checkbox in the View mode, and a `-render raster|ray`
  flag.
- `-capture` works with both, so the same shot can be compared.

## Risks

- gogpu's ray tracing is young: its examples build acceleration
  structures once, and BLAS updates (refits) are only in its internals.
  Rebuilding the skin's and the drapes' BLAS every frame may be slow; if
  it is, refits are the next thing to try, or to fix upstream.
- Large storage buffers and texture arrays are bounded by the device's
  limits (storage bindings default to 128 MiB).

## State

- [x] `lib/figurerender`: the raster renderer moved out of the viewer,
  with the viewer drawing through it. Captures match the old renderer's
  pixel for pixel.
- [x] The mesh pool, and the material and texture arrays, under the raster
  backend. Each mesh has a record (`MeshRecord`: its material, first
  vertex and index, and texture layers) in a storage buffer; the raster
  shader reads its mesh's from a per-mesh slot. The pool's buffers, the
  records and the arrays grow by copying to ones twice as large, and the
  scene's bind group follows. The arrays' layers are the skin texture's
  size (`Options.TextureSize`); the floor's texture is doubled to it,
  which moves its shading by up to 9/255 where it is magnified. Captures
  of the body and garments match the old renderer's pixel for pixel.
- [x] Device probing; the ray-traced backend: BLAS and TLAS, primary
  rays, opaque materials. `RayQueryAvailable` probes the adapter; a
  renderer whose device has the feature can `SetRayTraced`. A mesh's
  BLAS is made for all its indices when it is first traced, and built
  again from those drawn after its vertices or indices change. The TLAS
  is rebuilt every frame. Back faces are told by the triangle's winding
  seen from the eye, as the rasterizer does. Textures are sampled at
  their top mip level for now. The viewer's View mode has a "Ray traced"
  checkbox, and `-render ray` starts with it. A test draws a scene both
  ways and compares them.
- [x] Alpha cutoff and lace; sheer layers; key-light shadows. Only
  opaque meshes are opaque geometry; the others' hits are candidates
  the shader keeps (a cutout where it is solid) or passes (a sheer layer,
  collected for compositing). Shadow rays start from the hit lifted onto
  its corners' tangent planes (Hanika's fix for the shadow terminator),
  and the shadow fades in across the wrapped band by the smooth normal:
  by the facets' normals, it showed them in streaks. Mip levels and
  lace's net come from a ray cone already (a pixel's footprint over the
  triangle's UV-to-world scale).
- [x] Ray cones: grain fading and bumps. The grain is one function,
  `grain()` in `material.wgsl`, given a pixel's size on the surface in
  meters and grain cells and the fold phase's change across it: the
  raster shader measures those with screen derivatives (its output is
  unchanged), the ray tracer from the ray cone and the triangle's UV
  gradients. The traced bump is the height's surface gradient, by central
  differences a pixel apart.
- [x] Comparison captures of the viewer's garments, both ways
  (`-render raster` and `-render ray`, the same shot).

Not yet measured: the cost of a traced frame, with the skin's and the
drapes' BLASes rebuilt as they move.
