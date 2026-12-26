// Package figurerender draws bodies and their outfits: meshes of 32-byte
// vertices in the materials of Material (skin, cloth, leather, lace,
// metal, sheer layers, body paint), lit by a key and a fill light and a
// sky. The meshes are deformed on the CPU and uploaded each frame. See
// docs/raytracing.md for the ray-traced backend to come.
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
// over them, then overlays. Bind group 0 holds the camera, bind group 1
// a mesh's material. It is used from one goroutine.
type Renderer struct {
	device *wgpu.Device
	queue  *wgpu.Queue
	srgb   bool

	shader      *wgpu.ShaderModule
	cameraBGL   *wgpu.BindGroupLayout
	materialBGL *wgpu.BindGroupLayout
	layout      *wgpu.PipelineLayout
	pipeline    *wgpu.RenderPipeline
	overlay     *wgpu.RenderPipeline // no depth test: bones show through
	sheer       *wgpu.RenderPipeline // depth test, no depth write, blended
	uniforms    *wgpu.Buffer
	cameraBG    *wgpu.BindGroup
	sampler     *wgpu.Sampler

	meshes []*Mesh

	depth          *wgpu.Texture
	depthView      *wgpu.TextureView
	depthW, depthH uint32

	format gputypes.TextureFormat // of the frames drawn

	frames int // drawn, for RemoveMesh
	dead   []deadMesh
}

// Mesh is one mesh's buffers and material, made by AddMesh.
type Mesh struct {
	vbuf, ibuf *wgpu.Buffer
	nindex     uint32
	icap       uint64 // index buffer size in bytes
	bindGroup  *wgpu.BindGroup
	// Visible meshes are drawn; Overlay ones after everything else,
	// through it (as bones are).
	Visible, Overlay bool
	sheer            bool // drawn blended, after the opaque meshes
	tex              *wgpu.Texture
	texSize          image.Point
	ubuf             *wgpu.Buffer
	view             *wgpu.TextureView
	surf             *wgpu.Texture // Material.Surface
	surfSize         image.Point
	surfView         *wgpu.TextureView
}

// New makes a renderer drawing frames of format with device.
func New(device *wgpu.Device, queue *wgpu.Queue, format gputypes.TextureFormat) (*Renderer, error) {
	r := &Renderer{device: device, queue: queue, srgb: format.IsSrgb(), format: format}
	var err error
	if r.shader, err = device.CreateShaderModule(&wgpu.ShaderModuleDescriptor{Label: "figurerender raster", WGSL: rasterWGSL}); err != nil {
		return nil, fmt.Errorf("shader: %w", err)
	}
	if r.cameraBGL, err = device.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
		Label: "camera",
		Entries: []gputypes.BindGroupLayoutEntry{{
			Binding:    0,
			Visibility: gputypes.ShaderStageVertex | gputypes.ShaderStageFragment,
			Buffer:     &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform},
		}},
	}); err != nil {
		return nil, fmt.Errorf("camera bind group layout: %w", err)
	}
	if r.materialBGL, err = device.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
		Label: "material",
		Entries: []gputypes.BindGroupLayoutEntry{
			{
				Binding:    0,
				Visibility: gputypes.ShaderStageFragment,
				Buffer:     &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform},
			},
			{
				Binding:    1,
				Visibility: gputypes.ShaderStageFragment,
				Texture: &gputypes.TextureBindingLayout{
					SampleType:    gputypes.TextureSampleTypeFloat,
					ViewDimension: gputypes.TextureViewDimension2D,
				},
			},
			{
				Binding:    2,
				Visibility: gputypes.ShaderStageFragment,
				Sampler:    &gputypes.SamplerBindingLayout{Type: gputypes.SamplerBindingTypeFiltering},
			},
			{
				Binding:    3,
				Visibility: gputypes.ShaderStageFragment,
				Texture: &gputypes.TextureBindingLayout{
					SampleType:    gputypes.TextureSampleTypeFloat,
					ViewDimension: gputypes.TextureViewDimension2D,
				},
			},
		},
	}); err != nil {
		return nil, fmt.Errorf("material bind group layout: %w", err)
	}
	if r.layout, err = device.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{
		BindGroupLayouts: []*wgpu.BindGroupLayout{r.cameraBGL, r.materialBGL},
	}); err != nil {
		return nil, fmt.Errorf("pipeline layout: %w", err)
	}
	pipeline := func(label string, compare gputypes.CompareFunction, write bool, blend *gputypes.BlendState) (*wgpu.RenderPipeline, error) {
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
				EntryPoint: "fs_main",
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
	if r.pipeline, err = pipeline("mesh", gputypes.CompareFunctionLess, true, nil); err != nil {
		return nil, fmt.Errorf("pipeline: %w", err)
	}
	if r.overlay, err = pipeline("overlay", gputypes.CompareFunctionAlways, false, nil); err != nil {
		return nil, fmt.Errorf("overlay pipeline: %w", err)
	}
	// Sheer meshes: premultiplied alpha, so a highlight can be bright where
	// the cloth lets most light through.
	over := gputypes.BlendComponent{SrcFactor: gputypes.BlendFactorOne, DstFactor: gputypes.BlendFactorOneMinusSrcAlpha, Operation: gputypes.BlendOperationAdd}
	if r.sheer, err = pipeline("sheer", gputypes.CompareFunctionLess, false, &gputypes.BlendState{Color: over, Alpha: over}); err != nil {
		return nil, fmt.Errorf("sheer pipeline: %w", err)
	}
	if r.uniforms, err = device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "camera", Size: uniformSize, Usage: wgpu.BufferUsageUniform | wgpu.BufferUsageCopyDst,
	}); err != nil {
		return nil, err
	}
	if r.cameraBG, err = device.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Layout:  r.cameraBGL,
		Entries: []wgpu.BindGroupEntry{{Binding: 0, Buffer: r.uniforms}},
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
	return r, nil
}

// AddMesh creates buffers for a mesh of nverts GPU vertices.
func (r *Renderer) AddMesh(label string, nverts int, indices []uint32, mat Material) (*Mesh, error) {
	m := &Mesh{nindex: uint32(len(indices)), Visible: true, sheer: mat.Sheer > 0}
	var err error
	if m.vbuf, err = r.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: label + " vertices", Size: uint64(nverts * VertexStride), Usage: wgpu.BufferUsageVertex | wgpu.BufferUsageCopyDst,
	}); err != nil {
		return nil, err
	}
	ib := make([]byte, 0, 4*len(indices))
	for _, i := range indices {
		ib = binary.LittleEndian.AppendUint32(ib, i)
	}
	if m.ibuf, err = r.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: label + " indices", Size: uint64(len(ib)), Usage: wgpu.BufferUsageIndex | wgpu.BufferUsageCopyDst,
	}); err != nil {
		return nil, err
	}
	m.icap = uint64(len(ib))
	if err := r.queue.WriteBuffer(m.ibuf, 0, ib); err != nil {
		return nil, err
	}

	ubuf, err := r.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: label + " material", Size: materialSize, Usage: wgpu.BufferUsageUniform | wgpu.BufferUsageCopyDst,
	})
	if err != nil {
		return nil, err
	}
	m.ubuf = ubuf
	ub := mat.pack()
	if err := r.queue.WriteBuffer(ubuf, 0, ub); err != nil {
		return nil, err
	}
	img := mat.Texture
	if img == nil {
		img = image.NewRGBA(image.Rect(0, 0, 1, 1))
		copy(img.Pix, []byte{255, 255, 255, 255})
	}
	m.texSize = img.Bounds().Size()
	if m.tex, m.view, err = r.texture(label, img, gputypes.TextureFormatRGBA8UnormSrgb, true); err != nil {
		return nil, fmt.Errorf("%s texture: %w", label, err)
	}
	surf := mat.Surface
	if surf == nil {
		surf = image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	m.surfSize = surf.Bounds().Size()
	if m.surf, m.surfView, err = r.texture(label+" surface", surf, gputypes.TextureFormatRGBA8Unorm, false); err != nil {
		return nil, fmt.Errorf("%s surface: %w", label, err)
	}
	if m.bindGroup, err = r.device.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Layout: r.materialBGL,
		Entries: []wgpu.BindGroupEntry{
			{Binding: 0, Buffer: ubuf},
			{Binding: 1, TextureView: m.view},
			{Binding: 2, Sampler: r.sampler},
			{Binding: 3, TextureView: m.surfView},
		},
	}); err != nil {
		return nil, err
	}
	r.meshes = append(r.meshes, m)
	return m, nil
}

// texture makes a texture of img and its mip chain, sRGB-encoded or
// linear, and a view of it.
func (r *Renderer) texture(label string, img *image.RGBA, format gputypes.TextureFormat, srgb bool) (*wgpu.Texture, *wgpu.TextureView, error) {
	size := img.Bounds().Size()
	tex, err := r.device.CreateTexture(&wgpu.TextureDescriptor{
		Label:         label,
		Size:          wgpu.Extent3D{Width: uint32(size.X), Height: uint32(size.Y), DepthOrArrayLayers: 1},
		MipLevelCount: uint32(mipLevels(size)),
		SampleCount:   1,
		Dimension:     gputypes.TextureDimension2D,
		Format:        format,
		Usage:         gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopyDst,
	})
	if err != nil {
		return nil, nil, err
	}
	if err := r.writeTexture(tex, MipChain(img, srgb)); err != nil {
		return nil, nil, err
	}
	view, err := r.device.CreateTextureView(tex, nil)
	if err != nil {
		return nil, nil, err
	}
	return tex, view, nil
}

// updateTexture replaces a mesh's texture with an sRGB mip chain (from
// MipChain), which must keep its size.
func (r *Renderer) UpdateTexture(m *Mesh, mips []*image.RGBA) error {
	if mips[0].Bounds().Size() != m.texSize {
		return fmt.Errorf("texture is %v, not %v", mips[0].Bounds().Size(), m.texSize)
	}
	return r.writeTexture(m.tex, mips)
}

// updateSurface replaces a mesh's surface texture with a linear mip
// chain, which must keep its size.
func (r *Renderer) UpdateSurface(m *Mesh, mips []*image.RGBA) error {
	if mips[0].Bounds().Size() != m.surfSize {
		return fmt.Errorf("surface is %v, not %v", mips[0].Bounds().Size(), m.surfSize)
	}
	return r.writeTexture(m.surf, mips)
}

// writeTexture uploads a mip chain.
func (r *Renderer) writeTexture(tex *wgpu.Texture, mips []*image.RGBA) error {
	for l, m := range mips {
		w, h := m.Bounds().Dx(), m.Bounds().Dy()
		if err := r.queue.WriteTexture(
			&wgpu.ImageCopyTexture{Texture: tex, MipLevel: uint32(l), Aspect: gputypes.TextureAspectAll},
			m.Pix,
			&wgpu.ImageDataLayout{BytesPerRow: uint32(4 * w), RowsPerImage: uint32(h)},
			&wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1},
		); err != nil {
			return fmt.Errorf("mip %d: %w", l, err)
		}
	}
	return nil
}

// writeIndices replaces a mesh's triangles with no more than it was made
// with.
func (r *Renderer) WriteIndices(m *Mesh, indices []uint32) error {
	ib := make([]byte, 0, 4*len(indices))
	for _, i := range indices {
		ib = binary.LittleEndian.AppendUint32(ib, i)
	}
	if uint64(len(ib)) > m.icap {
		return fmt.Errorf("%d indices do not fit a buffer of %d", len(indices), m.icap/4)
	}
	if len(ib) > 0 {
		if err := r.queue.WriteBuffer(m.ibuf, 0, ib); err != nil {
			return err
		}
	}
	m.nindex = uint32(len(indices))
	return nil
}

// removeMesh stops drawing a mesh and frees it a few frames later, once
// the GPU is surely done with it (see collect).
func (r *Renderer) RemoveMesh(m *Mesh) {
	r.meshes = slices.DeleteFunc(r.meshes, func(x *Mesh) bool { return x == m })
	r.dead = append(r.dead, deadMesh{m, r.frames + 3})
}

// collect counts a frame and frees removed meshes that are old enough.
func (r *Renderer) Collect() {
	r.frames++
	r.dead = slices.DeleteFunc(r.dead, func(d deadMesh) bool {
		if d.at > r.frames {
			return false
		}
		m := d.m
		m.bindGroup.Release()
		m.view.Release()
		m.tex.Release()
		m.surfView.Release()
		m.surf.Release()
		m.ubuf.Release()
		m.vbuf.Release()
		m.ibuf.Release()
		return true
	})
}

// deadMesh is a removed mesh to free at frame at.
type deadMesh struct {
	m  *Mesh
	at int
}

// UploadVertices replaces a mesh's vertices (VertexStride bytes each),
// no more than it was made with.
func (r *Renderer) UploadVertices(m *Mesh, b []byte) error {
	return r.queue.WriteBuffer(m.vbuf, 0, b)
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

// draw clears the whole framebuffer and draws the meshes into vp.
func (r *Renderer) Draw(enc *wgpu.CommandEncoder, target *wgpu.TextureView, fbW, fbH int, vp Viewport, view *View) error {
	if err := r.ensureDepth(uint32(fbW), uint32(fbH)); err != nil {
		return err
	}
	if err := r.queue.WriteBuffer(r.uniforms, 0, view.uniforms(vp.W/vp.H, !r.srgb)); err != nil {
		return err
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
	// Opaque meshes, then sheer ones blended over them (testing depth, not
	// writing it), then overlays.
	for _, stage := range []struct {
		p              *wgpu.RenderPipeline
		overlay, sheer bool
	}{{r.pipeline, false, false}, {r.sheer, false, true}, {r.overlay, true, false}} {
		pass.SetPipeline(stage.p)
		pass.SetBindGroup(0, r.cameraBG, nil)
		for _, m := range r.meshes {
			if !m.Visible || m.Overlay != stage.overlay || m.sheer != stage.sheer || m.nindex == 0 {
				continue
			}
			pass.SetBindGroup(1, m.bindGroup, nil)
			pass.SetVertexBuffer(0, m.vbuf, 0)
			pass.SetIndexBuffer(m.ibuf, gputypes.IndexFormatUint32, 0)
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
	m.nindex = uint32(min(uint64(n), m.icap/4))
}
