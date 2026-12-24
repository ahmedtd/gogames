// Package wgpuimui draws imui draw lists with wgpu.
//
// A Renderer owns a pipeline, the font atlas's texture, and growable
// vertex and index buffers. Each frame, Render records one render pass
// drawing a list into a target view. Other textures (images shown with
// imui.Context.Image or DrawList.Image) are registered with
// RegisterTexture, which gives the imui.TextureID to draw them with.
//
// Colors and textures are taken to be sRGB-encoded, as the UI's colors
// are: give RegisterTexture views of RGBA8Unorm (not RGBA8UnormSrgb)
// textures holding sRGB bytes. With an sRGB target the shader decodes
// them to linear, so the UI looks the same on either kind of target.
package wgpuimui

import (
	_ "embed"
	"encoding/binary"
	"fmt"
	"image"
	"math"

	"github.com/ahmedtd/gogames/lib/imui"
	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

//go:embed shader.wgsl
var shaderWGSL string

// Renderer draws imui draw lists into targets of one format.
type Renderer struct {
	device *wgpu.Device
	queue  *wgpu.Queue
	format gputypes.TextureFormat

	shader   *wgpu.ShaderModule
	globals  *wgpu.BindGroupLayout
	texBGL   *wgpu.BindGroupLayout
	layout   *wgpu.PipelineLayout
	pipeline *wgpu.RenderPipeline
	sampler  *wgpu.Sampler
	uniforms *wgpu.Buffer
	globalBG *wgpu.BindGroup

	vbuf, ibuf *wgpu.Buffer
	vbytes     []byte
	ibytes     []byte

	// The font atlas: which font and generation it holds.
	atlasFont *imui.Font
	atlasGen  int
	atlasTex  *wgpu.Texture
	atlasSize image.Point

	textures map[imui.TextureID]*wgpu.BindGroup
	next     imui.TextureID
}

// New makes a renderer for targets of format.
func New(device *wgpu.Device, queue *wgpu.Queue, format gputypes.TextureFormat) (*Renderer, error) {
	r := &Renderer{device: device, queue: queue, format: format, textures: map[imui.TextureID]*wgpu.BindGroup{}, next: imui.FontTexture + 1}
	var err error
	if r.shader, err = device.CreateShaderModule(&wgpu.ShaderModuleDescriptor{Label: "imui", WGSL: shaderWGSL}); err != nil {
		return nil, fmt.Errorf("imui shader: %w", err)
	}
	if r.globals, err = device.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
		Label: "imui globals",
		Entries: []gputypes.BindGroupLayoutEntry{
			{
				Binding:    0,
				Visibility: gputypes.ShaderStageVertex | gputypes.ShaderStageFragment,
				Buffer:     &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform},
			},
			{
				Binding:    1,
				Visibility: gputypes.ShaderStageFragment,
				Sampler:    &gputypes.SamplerBindingLayout{Type: gputypes.SamplerBindingTypeFiltering},
			},
		},
	}); err != nil {
		return nil, err
	}
	if r.texBGL, err = device.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
		Label: "imui texture",
		Entries: []gputypes.BindGroupLayoutEntry{{
			Binding:    0,
			Visibility: gputypes.ShaderStageFragment,
			Texture: &gputypes.TextureBindingLayout{
				SampleType:    gputypes.TextureSampleTypeFloat,
				ViewDimension: gputypes.TextureViewDimension2D,
			},
		}},
	}); err != nil {
		return nil, err
	}
	if r.layout, err = device.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{
		Label:            "imui",
		BindGroupLayouts: []*wgpu.BindGroupLayout{r.globals, r.texBGL},
	}); err != nil {
		return nil, err
	}
	blend := &gputypes.BlendState{
		Color: gputypes.BlendComponent{SrcFactor: gputypes.BlendFactorSrcAlpha, DstFactor: gputypes.BlendFactorOneMinusSrcAlpha, Operation: gputypes.BlendOperationAdd},
		Alpha: gputypes.BlendComponent{SrcFactor: gputypes.BlendFactorOne, DstFactor: gputypes.BlendFactorOneMinusSrcAlpha, Operation: gputypes.BlendOperationAdd},
	}
	if r.pipeline, err = device.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
		Label:  "imui",
		Layout: r.layout,
		Vertex: wgpu.VertexState{
			Module:     r.shader,
			EntryPoint: "vs_main",
			Buffers: []gputypes.VertexBufferLayout{{
				ArrayStride: imui.VertexSize,
				StepMode:    gputypes.VertexStepModeVertex,
				Attributes: []gputypes.VertexAttribute{
					{Format: gputypes.VertexFormatFloat32x2, Offset: 0, ShaderLocation: 0},
					{Format: gputypes.VertexFormatFloat32x2, Offset: 8, ShaderLocation: 1},
					{Format: gputypes.VertexFormatUnorm8x4, Offset: 16, ShaderLocation: 2},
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
			CullMode: gputypes.CullModeNone,
		},
		Multisample: gputypes.DefaultMultisampleState(),
	}); err != nil {
		return nil, fmt.Errorf("imui pipeline: %w", err)
	}
	// Nearest: the UI is drawn texel for pixel. Repeat, so that a small
	// texture can tile (DrawList.Mesh); the UI's own quads stay inside
	// their textures.
	if r.sampler, err = device.CreateSampler(&wgpu.SamplerDescriptor{
		Label:        "imui",
		AddressModeU: gputypes.AddressModeRepeat,
		AddressModeV: gputypes.AddressModeRepeat,
		AddressModeW: gputypes.AddressModeRepeat,
		MagFilter:    gputypes.FilterModeNearest,
		MinFilter:    gputypes.FilterModeNearest,
	}); err != nil {
		return nil, err
	}
	if r.uniforms, err = device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "imui uniforms", Size: 16, Usage: wgpu.BufferUsageUniform | wgpu.BufferUsageCopyDst,
	}); err != nil {
		return nil, err
	}
	if r.globalBG, err = device.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Label:  "imui globals",
		Layout: r.globals,
		Entries: []wgpu.BindGroupEntry{
			{Binding: 0, Buffer: r.uniforms},
			{Binding: 1, Sampler: r.sampler},
		},
	}); err != nil {
		return nil, err
	}
	return r, nil
}

// RegisterTexture makes view drawable by the ID it returns.
func (r *Renderer) RegisterTexture(view *wgpu.TextureView) (imui.TextureID, error) {
	id := r.next
	if err := r.SetTexture(id, view); err != nil {
		return 0, err
	}
	r.next++
	return id, nil
}

// SetTexture points id, from RegisterTexture, at another view, such as
// one of a texture remade at a new size.
func (r *Renderer) SetTexture(id imui.TextureID, view *wgpu.TextureView) error {
	bg, err := r.device.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Label:   "imui texture",
		Layout:  r.texBGL,
		Entries: []wgpu.BindGroupEntry{{Binding: 0, TextureView: view}},
	})
	if err != nil {
		return err
	}
	if old := r.textures[id]; old != nil {
		old.Release()
	}
	r.textures[id] = bg
	return nil
}

// ReleaseTexture forgets id.
func (r *Renderer) ReleaseTexture(id imui.TextureID) {
	if bg := r.textures[id]; bg != nil && id != imui.FontTexture {
		bg.Release()
		delete(r.textures, id)
	}
}

// syncAtlas uploads font's atlas if it changed since the last upload.
func (r *Renderer) syncAtlas(font *imui.Font) error {
	img, gen := font.Atlas()
	if font == r.atlasFont && gen == r.atlasGen && r.atlasTex != nil {
		return nil
	}
	size := img.Bounds().Size()
	if r.atlasTex == nil || size != r.atlasSize {
		tex, err := r.device.CreateTexture(&wgpu.TextureDescriptor{
			Label:         "imui font atlas",
			Size:          wgpu.Extent3D{Width: uint32(size.X), Height: uint32(size.Y), DepthOrArrayLayers: 1},
			MipLevelCount: 1,
			SampleCount:   1,
			Dimension:     gputypes.TextureDimension2D,
			Format:        gputypes.TextureFormatRGBA8Unorm,
			Usage:         gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopyDst,
		})
		if err != nil {
			return err
		}
		view, err := r.device.CreateTextureView(tex, nil)
		if err != nil {
			tex.Release()
			return err
		}
		if err := r.SetTexture(imui.FontTexture, view); err != nil {
			return err
		}
		view.Release() // the bind group holds it
		if r.atlasTex != nil {
			r.atlasTex.Release()
		}
		r.atlasTex, r.atlasSize = tex, size
	}
	if err := r.queue.WriteTexture(
		&wgpu.ImageCopyTexture{Texture: r.atlasTex, Aspect: gputypes.TextureAspectAll},
		img.Pix,
		&wgpu.ImageDataLayout{BytesPerRow: uint32(img.Stride), RowsPerImage: uint32(size.Y)},
		&wgpu.Extent3D{Width: uint32(size.X), Height: uint32(size.Y), DepthOrArrayLayers: 1},
	); err != nil {
		return err
	}
	r.atlasFont, r.atlasGen = font, gen
	return nil
}

// ensure grows *buf to hold n bytes.
func (r *Renderer) ensure(buf **wgpu.Buffer, n int, usage gputypes.BufferUsage, label string) error {
	if *buf != nil && (*buf).Size() >= uint64(n) {
		return nil
	}
	size := uint64(4096)
	for size < uint64(n) {
		size *= 2
	}
	b, err := r.device.CreateBuffer(&wgpu.BufferDescriptor{Label: label, Size: size, Usage: usage | wgpu.BufferUsageCopyDst})
	if err != nil {
		return err
	}
	if *buf != nil {
		(*buf).Release()
	}
	*buf = b
	return nil
}

// Render records a pass drawing dl into target, which is w by h pixels,
// with font's glyphs (the font dl was made with: imui.Context.Font). A
// non-nil clear clears the target first; otherwise the list is drawn
// over what is there.
//
// The renderer's buffers are rewritten by each call, so submit the
// encoder before the next Render.
func (r *Renderer) Render(enc *wgpu.CommandEncoder, target *wgpu.TextureView, w, h int, dl *imui.DrawList, font *imui.Font, clear *gputypes.Color) error {
	if err := r.syncAtlas(font); err != nil {
		return fmt.Errorf("imui atlas: %w", err)
	}
	var u [16]byte
	binary.LittleEndian.PutUint32(u[0:], math.Float32bits(float32(w)))
	binary.LittleEndian.PutUint32(u[4:], math.Float32bits(float32(h)))
	if r.format.IsSrgb() {
		binary.LittleEndian.PutUint32(u[8:], math.Float32bits(1))
	}
	if err := r.queue.WriteBuffer(r.uniforms, 0, u[:]); err != nil {
		return err
	}
	if len(dl.Idx) > 0 {
		r.vbytes = r.vbytes[:0]
		for _, v := range dl.Vtx {
			r.vbytes = binary.LittleEndian.AppendUint32(r.vbytes, math.Float32bits(v.X))
			r.vbytes = binary.LittleEndian.AppendUint32(r.vbytes, math.Float32bits(v.Y))
			r.vbytes = binary.LittleEndian.AppendUint32(r.vbytes, math.Float32bits(v.U))
			r.vbytes = binary.LittleEndian.AppendUint32(r.vbytes, math.Float32bits(v.V))
			r.vbytes = binary.LittleEndian.AppendUint32(r.vbytes, v.Col)
		}
		r.ibytes = r.ibytes[:0]
		for _, i := range dl.Idx {
			r.ibytes = binary.LittleEndian.AppendUint32(r.ibytes, i)
		}
		if err := r.ensure(&r.vbuf, len(r.vbytes), wgpu.BufferUsageVertex, "imui vertices"); err != nil {
			return err
		}
		if err := r.ensure(&r.ibuf, len(r.ibytes), wgpu.BufferUsageIndex, "imui indices"); err != nil {
			return err
		}
		if err := r.queue.WriteBuffer(r.vbuf, 0, r.vbytes); err != nil {
			return err
		}
		if err := r.queue.WriteBuffer(r.ibuf, 0, r.ibytes); err != nil {
			return err
		}
	}

	att := wgpu.RenderPassColorAttachment{View: target, LoadOp: gputypes.LoadOpLoad, StoreOp: gputypes.StoreOpStore}
	if clear != nil {
		att.LoadOp, att.ClearValue = gputypes.LoadOpClear, *clear
	}
	pass, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{Label: "imui", ColorAttachments: []wgpu.RenderPassColorAttachment{att}})
	if err != nil {
		return err
	}
	if len(dl.Idx) > 0 {
		pass.SetPipeline(r.pipeline)
		pass.SetBindGroup(0, r.globalBG, nil)
		pass.SetVertexBuffer(0, r.vbuf, 0)
		pass.SetIndexBuffer(r.ibuf, gputypes.IndexFormatUint32, 0)
		bounds := imui.Rect{X0: 0, Y0: 0, X1: float32(w), Y1: float32(h)}
		for _, cmd := range dl.Cmds {
			bg := r.textures[cmd.Texture]
			if cmd.Count == 0 || bg == nil {
				continue
			}
			c := cmd.Clip.Intersect(bounds)
			x0, y0 := math.Floor(float64(c.X0)), math.Floor(float64(c.Y0))
			x1, y1 := math.Ceil(float64(c.X1)), math.Ceil(float64(c.Y1))
			if x1 <= x0 || y1 <= y0 {
				continue
			}
			pass.SetScissorRect(gputypes.ScissorRect{X: uint32(x0), Y: uint32(y0), Width: uint32(x1 - x0), Height: uint32(y1 - y0)})
			pass.SetBindGroup(1, bg, nil)
			pass.DrawIndexed(gputypes.DrawIndexedArgs{IndexCount: cmd.Count, InstanceCount: 1, FirstIndex: cmd.First})
		}
	}
	return pass.End()
}

// Release frees the renderer's GPU objects. Textures given to
// RegisterTexture are the caller's.
func (r *Renderer) Release() {
	for id := range r.textures {
		r.textures[id].Release()
	}
	clear(r.textures)
	for _, b := range []*wgpu.Buffer{r.vbuf, r.ibuf, r.uniforms} {
		if b != nil {
			b.Release()
		}
	}
	if r.atlasTex != nil {
		r.atlasTex.Release()
	}
	r.globalBG.Release()
	r.sampler.Release()
	r.pipeline.Release()
	r.layout.Release()
	r.texBGL.Release()
	r.globals.Release()
	r.shader.Release()
}
