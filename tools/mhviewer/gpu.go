package main

import (
	_ "embed"
	"encoding/binary"
	"fmt"
	"math"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

//go:embed shader.wgsl
var shaderWGSL string

const depthFormat = gputypes.TextureFormatDepth32Float

// renderer draws the body mesh.
type renderer struct {
	device *wgpu.Device
	queue  *wgpu.Queue
	srgb   bool

	shader    *wgpu.ShaderModule
	bgl       *wgpu.BindGroupLayout
	layout    *wgpu.PipelineLayout
	pipeline  *wgpu.RenderPipeline
	uniforms  *wgpu.Buffer
	bindGroup *wgpu.BindGroup
	vbuf      *wgpu.Buffer
	ibuf      *wgpu.Buffer
	nindex    uint32

	depth          *wgpu.Texture
	depthView      *wgpu.TextureView
	depthW, depthH uint32
}

func newRenderer(device *wgpu.Device, queue *wgpu.Queue, format gputypes.TextureFormat, nverts int, indices []uint32) (*renderer, error) {
	r := &renderer{device: device, queue: queue, srgb: format.IsSrgb(), nindex: uint32(len(indices))}
	var err error
	if r.shader, err = device.CreateShaderModule(&wgpu.ShaderModuleDescriptor{Label: "mhviewer", WGSL: shaderWGSL}); err != nil {
		return nil, fmt.Errorf("shader: %w", err)
	}
	if r.bgl, err = device.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
		Entries: []gputypes.BindGroupLayoutEntry{{
			Binding:    0,
			Visibility: gputypes.ShaderStageVertex | gputypes.ShaderStageFragment,
			Buffer:     &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform},
		}},
	}); err != nil {
		return nil, fmt.Errorf("bind group layout: %w", err)
	}
	if r.layout, err = device.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{
		BindGroupLayouts: []*wgpu.BindGroupLayout{r.bgl},
	}); err != nil {
		return nil, fmt.Errorf("pipeline layout: %w", err)
	}
	if r.pipeline, err = device.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
		Label:  "body",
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
				},
			}},
		},
		Fragment: &wgpu.FragmentState{
			Module:     r.shader,
			EntryPoint: "fs_main",
			Targets:    []gputypes.ColorTargetState{{Format: format, WriteMask: gputypes.ColorWriteMaskAll}},
		},
		Primitive: gputypes.PrimitiveState{
			Topology: gputypes.PrimitiveTopologyTriangleList,
			// The shader flips back-face normals, so winding doesn't matter.
			CullMode: gputypes.CullModeNone,
		},
		DepthStencil: &wgpu.DepthStencilState{
			Format:            depthFormat,
			DepthWriteEnabled: true,
			DepthCompare:      gputypes.CompareFunctionLess,
			StencilReadMask:   0xffffffff,
			StencilWriteMask:  0xffffffff,
		},
		Multisample: gputypes.DefaultMultisampleState(),
	}); err != nil {
		return nil, fmt.Errorf("pipeline: %w", err)
	}
	if r.uniforms, err = device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "uniforms", Size: uniformSize, Usage: wgpu.BufferUsageUniform | wgpu.BufferUsageCopyDst,
	}); err != nil {
		return nil, err
	}
	if r.bindGroup, err = device.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Layout:  r.bgl,
		Entries: []wgpu.BindGroupEntry{{Binding: 0, Buffer: r.uniforms}},
	}); err != nil {
		return nil, err
	}
	if r.vbuf, err = device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "vertices", Size: uint64(nverts * vertexStride), Usage: wgpu.BufferUsageVertex | wgpu.BufferUsageCopyDst,
	}); err != nil {
		return nil, err
	}
	ib := make([]byte, 0, 4*len(indices))
	for _, i := range indices {
		ib = binary.LittleEndian.AppendUint32(ib, i)
	}
	if r.ibuf, err = device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "indices", Size: uint64(len(ib)), Usage: wgpu.BufferUsageIndex | wgpu.BufferUsageCopyDst,
	}); err != nil {
		return nil, err
	}
	if err := queue.WriteBuffer(r.ibuf, 0, ib); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *renderer) uploadVertices(b []byte) error {
	return r.queue.WriteBuffer(r.vbuf, 0, b)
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

// draw clears the whole framebuffer and draws the body into vp.
func (r *renderer) draw(enc *wgpu.CommandEncoder, target *wgpu.TextureView, fbW, fbH int, vp viewport, cam *orbitCamera) error {
	if err := r.ensureDepth(uint32(fbW), uint32(fbH)); err != nil {
		return err
	}
	if err := r.queue.WriteBuffer(r.uniforms, 0, cam.uniforms(vp.w/vp.h, !r.srgb)); err != nil {
		return err
	}
	pass, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{
		Label: "body",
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
	pass.SetPipeline(r.pipeline)
	pass.SetBindGroup(0, r.bindGroup, nil)
	pass.SetVertexBuffer(0, r.vbuf, 0)
	pass.SetIndexBuffer(r.ibuf, gputypes.IndexFormatUint32, 0)
	pass.DrawIndexed(gputypes.DrawIndexedArgs{IndexCount: r.nindex, InstanceCount: 1})
	return pass.End()
}

// orbitCamera circles a point on the body's vertical axis.
type orbitCamera struct {
	yaw, pitch float64 // radians; yaw 0 looks at the body's front
	dist       float64 // meters
	targetY    float64
	fovY       float64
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
	target := v3{0, c.targetY, 0}
	eye = target.add(back.scale(c.dist))
	right = v3{0, 1, 0}.cross(back).norm()
	up = back.cross(right)
	return
}

// uniforms packs the Uniforms struct of shader.wgsl.
func (c *orbitCamera) uniforms(aspect float32, gamma bool) []byte {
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
		{f / float64(aspect), 0, 0, 0},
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
