package main

import (
	_ "embed"
	"encoding/binary"
	"fmt"
	"image"
	"image/draw"
	"math"
	"slices"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

//go:embed shader.wgsl
var shaderWGSL string

const depthFormat = gputypes.TextureFormatDepth32Float

// renderer draws textured meshes with one pipeline. Bind group 0 holds
// the camera, bind group 1 a mesh's material.
type renderer struct {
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

	meshes []*gpuMesh

	depth          *wgpu.Texture
	depthView      *wgpu.TextureView
	depthW, depthH uint32

	format gputypes.TextureFormat // of the frames drawn

	frames int // drawn, for removeMesh
	dead   []deadMesh
}

// material is the shading of one mesh: an sRGB texture times tint.
type material struct {
	tint        [4]float32
	alphaCutoff float32 // discard below this texture alpha
	wrap        float32 // diffuse wrap, a stand-in for subsurface scattering
	spec        float32 // specular strength
	shininess   float32
	// grain bumps the surface with procedural grain of this strength,
	// grainScale cells per UV unit; 0 is smooth. weave makes it a plain
	// weave instead of leather's pebbles.
	grain, grainScale float32
	weave             bool
	// lace cuts a lace trim's pattern out of the part, whose UVs are the
	// trim's own (clothing.DressPart for a trim kind), repeating every
	// laceRepeat widths along it.
	lace       bool
	laceRepeat float32
	// twist makes the grain a cord's twisted strands, along UVs that run
	// in widths along it and once around it.
	twist bool
	// gather shades folds from UVs that are a fold phase and depth.
	gather bool
	// sheer, for a see-through material, is its opacity seen straight
	// on; 0 is opaque. Sheer meshes are drawn after the opaque ones,
	// blended over them.
	sheer   float32
	texture *image.RGBA // nil: white
	// surface is linear: red is body paint's coverage, green its gloss
	// times coverage (see clothing.PaintLayer). nil: no paint.
	surface *image.RGBA
}

// gpuMesh is one mesh's buffers and material.
type gpuMesh struct {
	vbuf, ibuf *wgpu.Buffer
	nindex     uint32
	icap       uint64 // index buffer size in bytes
	bindGroup  *wgpu.BindGroup
	visible    bool
	overlay    bool // drawn after everything, through it
	sheer      bool // drawn blended, after the opaque meshes
	tex        *wgpu.Texture
	texSize    image.Point
	ubuf       *wgpu.Buffer
	view       *wgpu.TextureView
	surf       *wgpu.Texture // material.surface
	surfSize   image.Point
	surfView   *wgpu.TextureView
}

func newRenderer(device *wgpu.Device, queue *wgpu.Queue, format gputypes.TextureFormat) (*renderer, error) {
	r := &renderer{device: device, queue: queue, srgb: format.IsSrgb(), format: format}
	var err error
	if r.shader, err = device.CreateShaderModule(&wgpu.ShaderModuleDescriptor{Label: "mhviewer", WGSL: shaderWGSL}); err != nil {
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
					ArrayStride: vertexStride,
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

// addMesh creates buffers for a mesh of nverts GPU vertices.
func (r *renderer) addMesh(label string, nverts int, indices []uint32, mat material) (*gpuMesh, error) {
	m := &gpuMesh{nindex: uint32(len(indices)), visible: true, sheer: mat.sheer > 0}
	var err error
	if m.vbuf, err = r.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: label + " vertices", Size: uint64(nverts * vertexStride), Usage: wgpu.BufferUsageVertex | wgpu.BufferUsageCopyDst,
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
		Label: label + " material", Size: 48, Usage: wgpu.BufferUsageUniform | wgpu.BufferUsageCopyDst,
	})
	if err != nil {
		return nil, err
	}
	m.ubuf = ubuf
	var ub []byte
	pattern, scale := b2f(mat.weave), mat.grainScale
	switch {
	case mat.lace:
		pattern, scale = 2, mat.laceRepeat
	case mat.twist:
		pattern = 3
	case mat.gather:
		pattern = 4
	}
	for _, x := range []float32{mat.tint[0], mat.tint[1], mat.tint[2], mat.tint[3], mat.alphaCutoff, mat.wrap, mat.spec, mat.shininess, mat.grain, scale, mat.sheer, pattern} {
		ub = binary.LittleEndian.AppendUint32(ub, math.Float32bits(x))
	}
	if err := r.queue.WriteBuffer(ubuf, 0, ub); err != nil {
		return nil, err
	}
	img := mat.texture
	if img == nil {
		img = image.NewRGBA(image.Rect(0, 0, 1, 1))
		copy(img.Pix, []byte{255, 255, 255, 255})
	}
	m.texSize = img.Bounds().Size()
	if m.tex, m.view, err = r.texture(label, img, gputypes.TextureFormatRGBA8UnormSrgb, true); err != nil {
		return nil, fmt.Errorf("%s texture: %w", label, err)
	}
	surf := mat.surface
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

// mipLevels is the length of a full mip chain for size.
func mipLevels(size image.Point) int {
	n := 1
	for w, h := size.X, size.Y; w > 1 || h > 1; w, h = max(1, w/2), max(1, h/2) {
		n++
	}
	return n
}

// texture makes a texture of img and its mip chain, sRGB-encoded or
// linear, and a view of it.
func (r *renderer) texture(label string, img *image.RGBA, format gputypes.TextureFormat, srgb bool) (*wgpu.Texture, *wgpu.TextureView, error) {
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
	if err := r.writeTexture(tex, mipChain(img, srgb)); err != nil {
		return nil, nil, err
	}
	view, err := r.device.CreateTextureView(tex, nil)
	if err != nil {
		return nil, nil, err
	}
	return tex, view, nil
}

// updateTexture replaces a mesh's texture with an sRGB mip chain (from
// mipChain), which must keep its size.
func (r *renderer) updateTexture(m *gpuMesh, mips []*image.RGBA) error {
	if mips[0].Bounds().Size() != m.texSize {
		return fmt.Errorf("texture is %v, not %v", mips[0].Bounds().Size(), m.texSize)
	}
	return r.writeTexture(m.tex, mips)
}

// updateSurface replaces a mesh's surface texture with a linear mip
// chain, which must keep its size.
func (r *renderer) updateSurface(m *gpuMesh, mips []*image.RGBA) error {
	if mips[0].Bounds().Size() != m.surfSize {
		return fmt.Errorf("surface is %v, not %v", mips[0].Bounds().Size(), m.surfSize)
	}
	return r.writeTexture(m.surf, mips)
}

// writeTexture uploads a mip chain.
func (r *renderer) writeTexture(tex *wgpu.Texture, mips []*image.RGBA) error {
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

// mipChain returns img and its successive 2x box-filtered reductions down
// to 1x1. Filtering of an sRGB image happens in linear light, as the GPU
// will sample it.
func mipChain(img *image.RGBA, srgb bool) []*image.RGBA {
	b := img.Bounds()
	base := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(base, base.Bounds(), img, b.Min, draw.Src)
	var toLin [256]float64
	for i := range toLin {
		toLin[i] = float64(i) / 255
		if srgb {
			toLin[i] = srgbToLinear(toLin[i])
		}
	}
	// Encoding goes through a table fine enough that the darkest sRGB
	// steps (about 1/3300 linear) stay apart.
	const encN = 1 << 14
	var encT [encN + 1]uint8
	for i := range encT {
		c := float64(i) / encN
		if srgb {
			c = linearToSRGB(c)
		}
		encT[i] = uint8(math.Round(255 * c))
	}
	levels := []*image.RGBA{base}
	for cur := base; cur.Bounds().Dx() > 1 || cur.Bounds().Dy() > 1; {
		w, h := max(1, cur.Bounds().Dx()/2), max(1, cur.Bounds().Dy()/2)
		next := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				var acc [4]float64
				for dy := range 2 {
					for dx := range 2 {
						sx, sy := min(2*x+dx, cur.Bounds().Dx()-1), min(2*y+dy, cur.Bounds().Dy()-1)
						p := cur.Pix[sy*cur.Stride+4*sx:]
						for c := range 3 {
							acc[c] += toLin[p[c]]
						}
						acc[3] += float64(p[3]) / 255
					}
				}
				q := next.Pix[y*next.Stride+4*x:]
				for c := range 3 {
					q[c] = encT[int(acc[c]/4*encN+0.5)]
				}
				q[3] = uint8(math.Round(255 * acc[3] / 4))
			}
		}
		levels = append(levels, next)
		cur = next
	}
	return levels
}

func srgbToLinear(c float64) float64 {
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func linearToSRGB(c float64) float64 {
	if c <= 0.0031308 {
		return 12.92 * c
	}
	return 1.055*math.Pow(c, 1/2.4) - 0.055
}

// writeIndices replaces a mesh's triangles with no more than it was made
// with.
func (r *renderer) writeIndices(m *gpuMesh, indices []uint32) error {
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
func (r *renderer) removeMesh(m *gpuMesh) {
	r.meshes = slices.DeleteFunc(r.meshes, func(x *gpuMesh) bool { return x == m })
	r.dead = append(r.dead, deadMesh{m, r.frames + 3})
}

// collect counts a frame and frees removed meshes that are old enough.
func (r *renderer) collect() {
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
	m  *gpuMesh
	at int
}

func (r *renderer) uploadVertices(m *gpuMesh, b []byte) error {
	return r.queue.WriteBuffer(m.vbuf, 0, b)
}

func (r *renderer) ensureDepth(w, h uint32) error {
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

// viewport is a pixel rectangle of the framebuffer.
type viewport struct{ x, y, w, h float32 }

// draw clears the whole framebuffer and draws the meshes into vp.
func (r *renderer) draw(enc *wgpu.CommandEncoder, target *wgpu.TextureView, fbW, fbH int, vp viewport, cam *orbitCamera) error {
	if err := r.ensureDepth(uint32(fbW), uint32(fbH)); err != nil {
		return err
	}
	if err := r.queue.WriteBuffer(r.uniforms, 0, cam.uniforms(vp.w/vp.h, !r.srgb)); err != nil {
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
	pass.SetViewport(gputypes.Viewport{X: vp.x, Y: vp.y, Width: vp.w, Height: vp.h, MinDepth: 0, MaxDepth: 1})
	// Opaque meshes, then sheer ones blended over them (testing depth, not
	// writing it), then overlays.
	for _, stage := range []struct {
		p              *wgpu.RenderPipeline
		overlay, sheer bool
	}{{r.pipeline, false, false}, {r.sheer, false, true}, {r.overlay, true, false}} {
		pass.SetPipeline(stage.p)
		pass.SetBindGroup(0, r.cameraBG, nil)
		for _, m := range r.meshes {
			if !m.visible || m.overlay != stage.overlay || m.sheer != stage.sheer || m.nindex == 0 {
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

// orbitCamera circles a point on the body's vertical axis.
type orbitCamera struct {
	yaw, pitch float64 // radians; yaw 0 looks at the body's front
	dist       float64 // meters
	targetY    float64
	// targetX and targetZ follow the body; see viewer.updatePivot.
	targetX, targetZ float64
	fovY             float64
}

func defaultCamera(height float64) orbitCamera {
	return orbitCamera{yaw: 0, pitch: 0.08, dist: 3.4, targetY: height * 0.52, fovY: 0.62}
}

const uniformSize = 64 + 4*16

type v3 [3]float64

func (a v3) sub(b v3) v3        { return v3{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }
func (a v3) add(b v3) v3        { return v3{a[0] + b[0], a[1] + b[1], a[2] + b[2]} }
func (a v3) scale(s float64) v3 { return v3{a[0] * s, a[1] * s, a[2] * s} }
func (a v3) dot(b v3) float64   { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func (a v3) cross(b v3) v3 {
	return v3{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}
func (a v3) norm() v3 { return a.scale(1 / math.Sqrt(a.dot(a))) }

// frame returns the eye position and the camera's right, up and back axes.
func (c *orbitCamera) frame() (eye, right, up, back v3) {
	cp, sp := math.Cos(c.pitch), math.Sin(c.pitch)
	back = v3{math.Sin(c.yaw) * cp, sp, math.Cos(c.yaw) * cp}
	target := v3{c.targetX, c.targetY, c.targetZ}
	eye = target.add(back.scale(c.dist))
	right = v3{0, 1, 0}.cross(back).norm()
	up = back.cross(right)
	return
}

// viewProj returns the view-projection matrix, row-major.
func (c *orbitCamera) viewProj(aspect float64) [4][4]float64 {
	eye, right, up, back := c.frame()
	// View matrix rows are the camera axes; WGSL wants column-major.
	view := [4][4]float64{
		{right[0], right[1], right[2], -right.dot(eye)},
		{up[0], up[1], up[2], -up.dot(eye)},
		{back[0], back[1], back[2], -back.dot(eye)},
		{0, 0, 0, 1},
	}
	near, far := 0.05, 50.0
	f := 1 / math.Tan(c.fovY/2)
	proj := [4][4]float64{
		{f / aspect, 0, 0, 0},
		{0, f, 0, 0},
		{0, 0, far / (near - far), near * far / (near - far)},
		{0, 0, -1, 0},
	}
	var vp [4][4]float64
	for i := range 4 {
		for j := range 4 {
			for k := range 4 {
				vp[i][j] += proj[i][k] * view[k][j]
			}
		}
	}
	return vp
}

// project returns the framebuffer position of world point p in viewport
// vp, and false if it is behind the camera.
func (c *orbitCamera) project(p v3, vp viewport) (x, y float64, ok bool) {
	m := c.viewProj(float64(vp.w / vp.h))
	var q [4]float64
	for i := range 4 {
		q[i] = m[i][0]*p[0] + m[i][1]*p[1] + m[i][2]*p[2] + m[i][3]
	}
	if q[3] <= 1e-6 {
		return 0, 0, false
	}
	x = float64(vp.x) + (q[0]/q[3]+1)/2*float64(vp.w)
	y = float64(vp.y) + (1-q[1]/q[3])/2*float64(vp.h)
	return x, y, true
}

// ray returns the eye and the unit direction through framebuffer
// position (x, y) of viewport vp.
func (c *orbitCamera) ray(x, y float64, vp viewport) (eye, dir v3) {
	eye, right, up, back := c.frame()
	nx := (x-float64(vp.x))/float64(vp.w)*2 - 1
	ny := 1 - (y-float64(vp.y))/float64(vp.h)*2
	t := math.Tan(c.fovY / 2)
	aspect := float64(vp.w / vp.h)
	dir = back.scale(-1).add(right.scale(nx * t * aspect)).add(up.scale(ny * t)).norm()
	return eye, dir
}

// uniforms packs the Uniforms struct of shader.wgsl.
func (c *orbitCamera) uniforms(aspect float32, gamma bool) []byte {
	eye, right, up, back := c.frame()
	vp := c.viewProj(float64(aspect))
	out := make([]byte, 0, uniformSize)
	put := func(xs ...float64) {
		for _, x := range xs {
			out = binary.LittleEndian.AppendUint32(out, math.Float32bits(float32(x)))
		}
	}
	for col := range 4 {
		put(vp[0][col], vp[1][col], vp[2][col], vp[3][col])
	}
	// Lights ride with the camera: key from upper camera-left, fill from
	// lower right.
	key := right.scale(-0.55).add(up.scale(0.75)).add(back.scale(0.6))
	fill := right.scale(0.8).add(up.scale(-0.1)).add(back.scale(0.45))
	g := 0.0
	if gamma {
		g = 1
	}
	put(eye[0], eye[1], eye[2], 1)
	put(key[0], key[1], key[2], 0)
	put(fill[0], fill[1], fill[2], 0)
	put(g, 0, 0, 0)
	return out
}

func b2f(b bool) float32 {
	if b {
		return 1
	}
	return 0
}
