// Package figurerender draws bodies and their outfits: meshes of 32-byte
// vertices in the materials of Material (skin, cloth, leather, lace,
// metal, sheer layers, body paint), lit by a key and a fill light and a
// sky. Meshes are deformed on the CPU and uploaded, or skinned on the GPU
// by bones (SetSkin). docs/raytracing.md describes the ray-traced
// backend.
package figurerender

import (
	"encoding/binary"
	"fmt"
	"image"
	"slices"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// VertexStride is the size of a vertex: position, normal and UV, as
// float32. The UV's v runs down the texture, as image rows do (MakeHuman's
// is flipped).
const VertexStride = 32

const depthFormat = gputypes.TextureFormatDepth32Float

// Renderer draws meshes, rasterized: opaque ones, then sheer ones blended
// over them, then overlays. The meshes share a vertex and an index buffer,
// a range each, and texture arrays, a layer each; each has a record
// (meshRecord) of its material and where its data is. Bind group 0 holds
// the camera and the shared data, bind group 1 a mesh's slot. It is used
// from one goroutine.
type Renderer struct {
	device *wgpu.Device
	queue  *wgpu.Queue
	srgb   bool

	shader   *wgpu.ShaderModule
	sceneBGL *wgpu.BindGroupLayout
	meshBGL  *wgpu.BindGroupLayout
	layout   *wgpu.PipelineLayout
	pipeline *wgpu.RenderPipeline
	overlay  *wgpu.RenderPipeline // no depth test: bones show through
	sheer    *wgpu.RenderPipeline // depth test, no depth write, blended
	uniforms *wgpu.Buffer
	sampler  *wgpu.Sampler

	// The shared data, and the bind group over it, made again when any
	// of it moves to a larger buffer or texture (gens).
	vertices, indices, records *arena
	albedo, surface            *layerArray
	sceneBG                    *wgpu.BindGroup
	sceneGens                  [5]int

	meshes []*Mesh

	depth          *wgpu.Texture
	depthView      *wgpu.TextureView
	depthW, depthH uint32

	format gputypes.TextureFormat // of the frames drawn

	// rt is the ray-traced backend, nil if the device can't trace rays;
	// rayTraced says Draw uses it.
	rt        *rayTracer
	rayTraced bool

	// skin poses skinned meshes (SetSkin); deform runs deformers
	// (AddDeformer).
	skin   *skinner
	deform *deformerKit

	frames int // drawn, for RemoveMesh
	dead   []retired
}

// Options are a renderer's settings.
type Options struct {
	// TextureSize is the size of the texture arrays' layers: textures of
	// other sizes are scaled to it. 0 is 1024.
	TextureSize int
}

// Mesh is one mesh: its ranges of the shared buffers, its texture layers
// and its record. AddMesh makes one.
type Mesh struct {
	// Visible meshes are drawn; Overlay ones after everything else,
	// through it (as bones are).
	Visible, Overlay bool

	sheer bool // drawn blended, after the opaque meshes
	// fringe meshes are drawn in both: solid, then their fringe blended.
	fringe bool
	// firstVertex and nverts are its vertices' range, firstIndex and icap
	// its indices', and nindex the indices drawn.
	firstVertex, nverts uint64
	firstIndex, icap    uint64
	nindex              uint32
	// slot is its record's index; albedo and surface its layers.
	slot            uint64
	hasSlot         bool
	albedo, surface int
	ubuf            *wgpu.Buffer // its slot, for the shader
	bindGroup       *wgpu.BindGroup
	// blas is its triangles for tracing rays, made when it is first
	// traced and built again when blasDirty (it changed since).
	blas      *wgpu.Blas
	blasDirty bool
	mask      uint8 // the kind of surface, to rays (rayMask)

	// A skinned mesh's bones, rest vertices' and influences' places, and
	// skinning job.
	skinned             bool
	bones               *Bones
	restFirst, infFirst uint64
	jobBuf              *wgpu.Buffer
	jobBG               *wgpu.BindGroup
}

// meshRecordSize is the size of the shaders' MeshRecord: the material,
// then the first vertex and index, and the albedo and surface layers.
const meshRecordSize = materialSize + 16

// New makes a renderer drawing frames of format with device.
func New(device *wgpu.Device, queue *wgpu.Queue, format gputypes.TextureFormat, o Options) (*Renderer, error) {
	r := &Renderer{device: device, queue: queue, srgb: format.IsSrgb(), format: format}
	if o.TextureSize <= 0 {
		o.TextureSize = 1024
	}
	shared := wgpu.BufferUsageStorage
	rays := device.Features().Contains(gputypes.FeatureRayQuery)
	if rays {
		shared |= wgpu.BufferUsageBlasInput
	}
	r.vertices = &arena{r: r, label: "figurerender vertices", usage: wgpu.BufferUsageVertex | shared, unit: VertexStride, min: 1 << 16}
	r.indices = &arena{r: r, label: "figurerender indices", usage: wgpu.BufferUsageIndex | shared, unit: 4, min: 1 << 18}
	r.records = &arena{r: r, label: "figurerender records", usage: wgpu.BufferUsageStorage, unit: meshRecordSize, min: 64}
	var err error
	for _, a := range []*arena{r.vertices, r.indices, r.records} {
		if err := a.grow(0); err != nil {
			return nil, err
		}
	}
	if r.albedo, err = newLayerArray(r, "figurerender albedo", gputypes.TextureFormatRGBA8UnormSrgb, true, o.TextureSize, [4]uint8{255, 255, 255, 255}); err != nil {
		return nil, err
	}
	if r.surface, err = newLayerArray(r, "figurerender surface", gputypes.TextureFormatRGBA8Unorm, false, o.TextureSize, [4]uint8{}); err != nil {
		return nil, err
	}
	if r.shader, err = device.CreateShaderModule(&wgpu.ShaderModuleDescriptor{Label: "figurerender raster", WGSL: rasterWGSL}); err != nil {
		return nil, fmt.Errorf("shader: %w", err)
	}
	array := func(binding uint32) gputypes.BindGroupLayoutEntry {
		return gputypes.BindGroupLayoutEntry{
			Binding:    binding,
			Visibility: gputypes.ShaderStageFragment,
			Texture: &gputypes.TextureBindingLayout{
				SampleType:    gputypes.TextureSampleTypeFloat,
				ViewDimension: gputypes.TextureViewDimension2DArray,
			},
		}
	}
	if r.sceneBGL, err = device.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
		Label: "scene",
		Entries: []gputypes.BindGroupLayoutEntry{
			{
				Binding:    0,
				Visibility: gputypes.ShaderStageVertex | gputypes.ShaderStageFragment,
				Buffer:     &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform},
			},
			{
				Binding:    1,
				Visibility: gputypes.ShaderStageFragment,
				Buffer:     &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeReadOnlyStorage},
			},
			array(2),
			{
				Binding:    3,
				Visibility: gputypes.ShaderStageFragment,
				Sampler:    &gputypes.SamplerBindingLayout{Type: gputypes.SamplerBindingTypeFiltering},
			},
			array(4),
		},
	}); err != nil {
		return nil, fmt.Errorf("scene bind group layout: %w", err)
	}
	if r.meshBGL, err = device.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
		Label: "mesh",
		Entries: []gputypes.BindGroupLayoutEntry{{
			Binding:    0,
			Visibility: gputypes.ShaderStageFragment,
			Buffer:     &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform},
		}},
	}); err != nil {
		return nil, fmt.Errorf("mesh bind group layout: %w", err)
	}
	if r.layout, err = device.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{
		BindGroupLayouts: []*wgpu.BindGroupLayout{r.sceneBGL, r.meshBGL},
	}); err != nil {
		return nil, fmt.Errorf("pipeline layout: %w", err)
	}
	pipeline := func(label, fs string, compare gputypes.CompareFunction, write bool, blend *gputypes.BlendState) (*wgpu.RenderPipeline, error) {
		return device.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
			Label:  label,
			Layout: r.layout,
			Vertex: wgpu.VertexState{
				Module:     r.shader,
				EntryPoint: "vs_main",
				Buffers: []gputypes.VertexBufferLayout{{
					ArrayStride: VertexStride,
					StepMode:    gputypes.VertexStepModeVertex,
					Attributes: []gputypes.VertexAttribute{
						{Format: gputypes.VertexFormatFloat32x3, Offset: 0, ShaderLocation: 0},
						{Format: gputypes.VertexFormatFloat32x3, Offset: 12, ShaderLocation: 1},
						{Format: gputypes.VertexFormatFloat32x2, Offset: 24, ShaderLocation: 2},
					},
				}},
			},
			Fragment: &wgpu.FragmentState{
				Module:     r.shader,
				EntryPoint: fs,
				Targets:    []gputypes.ColorTargetState{{Format: format, Blend: blend, WriteMask: gputypes.ColorWriteMaskAll}},
			},
			Primitive: gputypes.PrimitiveState{
				Topology: gputypes.PrimitiveTopologyTriangleList,
				// The shader flips back-face normals, so winding doesn't matter.
				CullMode: gputypes.CullModeNone,
			},
			DepthStencil: &wgpu.DepthStencilState{
				Format:            depthFormat,
				DepthWriteEnabled: write,
				DepthCompare:      compare,
				StencilReadMask:   0xffffffff,
				StencilWriteMask:  0xffffffff,
			},
			Multisample: gputypes.DefaultMultisampleState(),
		})
	}
	if r.pipeline, err = pipeline("mesh", "fs_main", gputypes.CompareFunctionLess, true, nil); err != nil {
		return nil, fmt.Errorf("pipeline: %w", err)
	}
	if r.overlay, err = pipeline("overlay", "fs_main", gputypes.CompareFunctionAlways, false, nil); err != nil {
		return nil, fmt.Errorf("overlay pipeline: %w", err)
	}
	// Sheer meshes: premultiplied alpha, so a highlight can be bright where
	// the cloth lets most light through.
	over := gputypes.BlendComponent{SrcFactor: gputypes.BlendFactorOne, DstFactor: gputypes.BlendFactorOneMinusSrcAlpha, Operation: gputypes.BlendOperationAdd}
	if r.sheer, err = pipeline("sheer", "fs_blend", gputypes.CompareFunctionLess, false, &gputypes.BlendState{Color: over, Alpha: over}); err != nil {
		return nil, fmt.Errorf("sheer pipeline: %w", err)
	}
	if r.uniforms, err = device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "camera", Size: uniformSize, Usage: wgpu.BufferUsageUniform | wgpu.BufferUsageCopyDst,
	}); err != nil {
		return nil, err
	}
	if r.sampler, err = device.CreateSampler(&wgpu.SamplerDescriptor{
		Label:        "linear",
		AddressModeU: gputypes.AddressModeClampToEdge,
		AddressModeV: gputypes.AddressModeClampToEdge,
		AddressModeW: gputypes.AddressModeClampToEdge,
		MagFilter:    gputypes.FilterModeLinear,
		MinFilter:    gputypes.FilterModeLinear,
		MipmapFilter: gputypes.FilterModeLinear,
	}); err != nil {
		return nil, err
	}
	if rays {
		if r.rt, err = newRayTracer(r); err != nil {
			return nil, err
		}
	}
	if r.skin, err = newSkinner(r); err != nil {
		return nil, err
	}
	if r.deform, err = newDeformerKit(r); err != nil {
		return nil, err
	}
	return r, nil
}

// AddMesh adds a mesh of nverts vertices (see UploadVertices) and these
// triangles, which index its vertices from 0, in mat. It is visible.
func (r *Renderer) AddMesh(label string, nverts int, indices []uint32, mat Material) (m *Mesh, err error) {
	m = &Mesh{Visible: true, sheer: mat.Sheer > 0, fringe: mat.Fringe > 0 && mat.AlphaCutoff > 0, mask: rayMask(&mat), nindex: uint32(len(indices))}
	defer func() {
		if err != nil {
			err = fmt.Errorf("%s: %w", label, err)
			r.free(m)
		}
	}()
	// Each range is noted once it is held, for free to give back.
	if m.firstVertex, err = r.vertices.alloc(uint64(nverts)); err != nil {
		return nil, err
	}
	m.nverts = uint64(nverts)
	if m.firstIndex, err = r.indices.alloc(uint64(len(indices))); err != nil {
		return nil, err
	}
	m.icap = uint64(len(indices))
	if err := r.indices.write(m.firstIndex, indexBytes(indices)); err != nil {
		return nil, err
	}
	if m.slot, err = r.records.alloc(1); err != nil {
		return nil, err
	}
	m.hasSlot = true
	if mat.Texture != nil {
		if m.albedo, err = r.albedo.add(mat.Texture); err != nil {
			return nil, err
		}
	}
	if mat.Surface != nil {
		if m.surface, err = r.surface.add(mat.Surface); err != nil {
			return nil, err
		}
	}
	rec := mat.pack()
	for _, x := range []uint32{uint32(m.firstVertex), uint32(m.firstIndex), uint32(m.albedo), uint32(m.surface)} {
		rec = binary.LittleEndian.AppendUint32(rec, x)
	}
	if err := r.records.write(m.slot, rec); err != nil {
		return nil, err
	}
	if m.ubuf, err = r.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: label + " slot", Size: 16, Usage: wgpu.BufferUsageUniform | wgpu.BufferUsageCopyDst,
	}); err != nil {
		return nil, err
	}
	if err := r.queue.WriteBuffer(m.ubuf, 0, binary.LittleEndian.AppendUint32(make([]byte, 0, 16), uint32(m.slot))[:16:16]); err != nil {
		return nil, err
	}
	if m.bindGroup, err = r.device.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Layout:  r.meshBGL,
		Entries: []wgpu.BindGroupEntry{{Binding: 0, Buffer: m.ubuf}},
	}); err != nil {
		return nil, err
	}
	r.meshes = append(r.meshes, m)
	return m, nil
}

// indexBytes is indices as the GPU reads them.
func indexBytes(indices []uint32) []byte {
	b := make([]byte, 0, 4*len(indices))
	for _, i := range indices {
		b = binary.LittleEndian.AppendUint32(b, i)
	}
	return b
}

// SetMaterial changes a mesh's shading (as a hair colour changes). It
// keeps the mesh's textures, whatever mat's are, and its kind of surface
// may not change: opaque, cut out, sheer or fringed (rayMask), drawn
// blended or not.
func (r *Renderer) SetMaterial(m *Mesh, mat Material) error {
	if rayMask(&mat) != m.mask || (mat.Sheer > 0) != m.sheer || (mat.Fringe > 0 && mat.AlphaCutoff > 0) != m.fringe {
		return fmt.Errorf("a mesh's kind of surface can't change")
	}
	rec := mat.pack()
	for _, x := range []uint32{uint32(m.firstVertex), uint32(m.firstIndex), uint32(m.albedo), uint32(m.surface)} {
		rec = binary.LittleEndian.AppendUint32(rec, x)
	}
	return r.records.write(m.slot, rec)
}

// UpdateTexture replaces a mesh's albedo with an sRGB mip chain (from
// MipChain). The mesh must have been made with a texture.
func (r *Renderer) UpdateTexture(m *Mesh, mips []*image.RGBA) error {
	if m.albedo == 0 {
		return fmt.Errorf("mesh has no texture")
	}
	return r.albedo.write(m.albedo, mips)
}

// UpdateSurface replaces a mesh's surface texture with a linear mip
// chain. The mesh must have been made with one.
func (r *Renderer) UpdateSurface(m *Mesh, mips []*image.RGBA) error {
	if m.surface == 0 {
		return fmt.Errorf("mesh has no surface texture")
	}
	return r.surface.write(m.surface, mips)
}

// WriteIndices replaces a mesh's triangles with no more than it was made
// with.
func (r *Renderer) WriteIndices(m *Mesh, indices []uint32) error {
	if uint64(len(indices)) > m.icap {
		return fmt.Errorf("%d indices do not fit a mesh of %d", len(indices), m.icap)
	}
	if err := r.indices.write(m.firstIndex, indexBytes(indices)); err != nil {
		return err
	}
	m.nindex = uint32(len(indices))
	m.blasDirty = true
	return nil
}

// UploadVertices replaces a mesh's vertices (VertexStride bytes each),
// no more than it was made with.
func (r *Renderer) UploadVertices(m *Mesh, b []byte) error {
	if uint64(len(b)) > m.nverts*VertexStride {
		return fmt.Errorf("%d vertices do not fit a mesh of %d", len(b)/VertexStride, m.nverts)
	}
	m.blasDirty = true
	return r.vertices.write(m.firstVertex, b)
}

// RemoveMesh stops drawing a mesh and frees it a few frames later, once
// the GPU is surely done with it (see Collect).
func (r *Renderer) RemoveMesh(m *Mesh) {
	r.meshes = slices.DeleteFunc(r.meshes, func(x *Mesh) bool { return x == m })
	r.retire(func() { r.free(m) })
}

// free gives back what a mesh holds.
func (r *Renderer) free(m *Mesh) {
	r.vertices.spans.release(m.firstVertex, m.nverts)
	r.indices.spans.release(m.firstIndex, m.icap)
	if m.hasSlot {
		r.records.spans.release(m.slot, 1)
	}
	if m.ubuf != nil {
		m.ubuf.Release()
	}
	r.albedo.release(m.albedo)
	r.surface.release(m.surface)
	if m.bindGroup != nil {
		m.bindGroup.Release()
	}
	if m.blas != nil {
		m.blas.Release()
	}
	r.freeSkin(m)
}

// retire runs release a few frames from now, once the GPU is surely done
// with what it frees (see Collect).
func (r *Renderer) retire(release func()) {
	r.dead = append(r.dead, retired{release, r.frames + 3})
}

// Collect counts a frame and frees what was removed long enough ago.
func (r *Renderer) Collect() {
	r.frames++
	r.dead = slices.DeleteFunc(r.dead, func(d retired) bool {
		if d.at > r.frames {
			return false
		}
		d.release()
		return true
	})
}

// retired is something to free at frame at.
type retired struct {
	release func()
	at      int
}

// sceneGroup is bind group 0, made again if the shared data moved.
func (r *Renderer) sceneGroup() (*wgpu.BindGroup, error) {
	gens := [5]int{r.vertices.gen, r.indices.gen, r.records.gen, r.albedo.gen, r.surface.gen}
	if r.sceneBG != nil && gens == r.sceneGens {
		return r.sceneBG, nil
	}
	bg, err := r.device.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Layout: r.sceneBGL,
		Entries: []wgpu.BindGroupEntry{
			{Binding: 0, Buffer: r.uniforms},
			{Binding: 1, Buffer: r.records.buf},
			{Binding: 2, TextureView: r.albedo.view},
			{Binding: 3, Sampler: r.sampler},
			{Binding: 4, TextureView: r.surface.view},
		},
	})
	if err != nil {
		return nil, err
	}
	if r.sceneBG != nil {
		old := r.sceneBG
		r.retire(old.Release)
	}
	r.sceneBG, r.sceneGens = bg, gens
	return bg, nil
}

func (r *Renderer) ensureDepth(w, h uint32) error {
	if r.depth != nil && r.depthW == w && r.depthH == h {
		return nil
	}
	if r.depthView != nil {
		r.depthView.Release()
		r.depth.Release()
	}
	var err error
	if r.depth, err = r.device.CreateTexture(&wgpu.TextureDescriptor{
		Label:         "depth",
		Size:          wgpu.Extent3D{Width: w, Height: h, DepthOrArrayLayers: 1},
		MipLevelCount: 1,
		SampleCount:   1,
		Dimension:     gputypes.TextureDimension2D,
		Format:        depthFormat,
		Usage:         gputypes.TextureUsageRenderAttachment,
	}); err != nil {
		return err
	}
	if r.depthView, err = r.device.CreateTextureView(r.depth, nil); err != nil {
		return err
	}
	r.depthW, r.depthH = w, h
	return nil
}

// Draw clears the whole framebuffer and draws the meshes into vp.
func (r *Renderer) Draw(enc *wgpu.CommandEncoder, target *wgpu.TextureView, fbW, fbH int, vp Viewport, view *View) error {
	if err := r.ensureDepth(uint32(fbW), uint32(fbH)); err != nil {
		return err
	}
	if err := r.pose(enc); err != nil {
		return err
	}
	if err := r.runDeformers(enc); err != nil {
		return err
	}
	if err := r.queue.WriteBuffer(r.uniforms, 0, view.uniforms(vp.W/vp.H, !r.srgb)); err != nil {
		return err
	}
	sceneBG, err := r.sceneGroup()
	if err != nil {
		return err
	}
	var rayBG *wgpu.BindGroup
	if r.rayTraced {
		if err := r.queue.WriteBuffer(r.rt.uniforms, 0, view.rayUniforms(vp, !r.srgb, r.albedo.size)); err != nil {
			return err
		}
		if err := r.buildScene(enc); err != nil {
			return err
		}
		if rayBG, err = r.rayGroup(); err != nil {
			return err
		}
	}
	pass, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{
		Label: "meshes",
		ColorAttachments: []wgpu.RenderPassColorAttachment{{
			View:       target,
			LoadOp:     gputypes.LoadOpClear,
			StoreOp:    gputypes.StoreOpStore,
			ClearValue: gputypes.Color{R: 0.035, G: 0.04, B: 0.05, A: 1},
		}},
		DepthStencilAttachment: &wgpu.RenderPassDepthStencilAttachment{
			View:            r.depthView,
			DepthLoadOp:     gputypes.LoadOpClear,
			DepthStoreOp:    gputypes.StoreOpDiscard,
			DepthClearValue: 1,
		},
	})
	if err != nil {
		return err
	}
	pass.SetViewport(gputypes.Viewport{X: vp.X, Y: vp.Y, Width: vp.W, Height: vp.H, MinDepth: 0, MaxDepth: 1})
	// Opaque meshes, then sheer ones and fringes blended over them
	// (testing depth, not writing it), then overlays. Traced, the rays
	// draw all but the overlays.
	type stage struct {
		p              *wgpu.RenderPipeline
		overlay, sheer bool
	}
	stages := []stage{{r.pipeline, false, false}, {r.sheer, false, true}, {r.overlay, true, false}}
	if r.rayTraced {
		pass.SetPipeline(r.rt.pipeline)
		pass.SetBindGroup(0, rayBG, nil)
		pass.Draw(gputypes.DrawArgs{VertexCount: 3, InstanceCount: 1})
		stages = stages[2:]
	}
	for _, stage := range stages {
		pass.SetPipeline(stage.p)
		pass.SetBindGroup(0, sceneBG, nil)
		for _, m := range r.meshes {
			drawn := m.sheer == stage.sheer || (m.fringe && stage.sheer && !m.Overlay)
			if !m.Visible || m.Overlay != stage.overlay || !drawn || m.nindex == 0 {
				continue
			}
			pass.SetBindGroup(1, m.bindGroup, nil)
			pass.SetVertexBuffer(0, r.vertices.buf, m.firstVertex*VertexStride)
			pass.SetIndexBuffer(r.indices.buf, gputypes.IndexFormatUint32, m.firstIndex*4)
			pass.DrawIndexed(gputypes.DrawIndexedArgs{IndexCount: m.nindex, InstanceCount: 1})
		}
	}
	return pass.End()
}

// Device, Queue and Format are what r draws with, for drawing more
// (as the viewer's UV view does) on the same device.
func (r *Renderer) Device() *wgpu.Device           { return r.device }
func (r *Renderer) Queue() *wgpu.Queue             { return r.queue }
func (r *Renderer) Format() gputypes.TextureFormat { return r.format }

// SetIndexCount draws only the first n of a mesh's indices (no more
// than it has), as for a mesh of a varying number of triangles made with
// enough indices for the most.
func (m *Mesh) SetIndexCount(n int) {
	m.nindex = uint32(min(uint64(n), m.icap))
	m.blasDirty = true
}
