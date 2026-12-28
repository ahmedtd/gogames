package figurerender

import (
	"encoding/binary"
	"fmt"
	"math"
	"runtime"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// backends is the graphics API that figures are drawn with: the one gogpu
// uses for the apps, which is Metal on macOS and Vulkan elsewhere.
func backends() gputypes.Backends {
	if runtime.GOOS == "darwin" {
		return wgpu.BackendsMetal
	}
	return wgpu.BackendsVulkan
}

// RayQueryAvailable reports whether the default adapter can trace
// rays (gputypes.FeatureRayQuery), so that a device made for a renderer
// can require it: a device can only be made with the features it asks
// for, and asking for one the adapter lacks fails.
func RayQueryAvailable() (bool, error) {
	instance, err := wgpu.CreateInstance(&wgpu.InstanceDescriptor{Backends: backends()})
	if err != nil {
		return false, err
	}
	defer instance.Release()
	adapter, err := instance.RequestAdapter(nil)
	if err != nil {
		return false, err
	}
	defer adapter.Release()
	return adapter.Features().Contains(gputypes.FeatureRayQuery), nil
}

// rayTracer is the ray-traced backend's state.
type rayTracer struct {
	shader   *wgpu.ShaderModule
	bgl      *wgpu.BindGroupLayout
	layout   *wgpu.PipelineLayout
	pipeline *wgpu.RenderPipeline
	uniforms *wgpu.Buffer
	tlas     *wgpu.Tlas
	slots    []wgpu.TlasInstance
	bg       *wgpu.BindGroup
	bgGens   [6]int
	tlasGen  int
}

// rayUniformSize is the size of ray.wgsl's RayUniforms.
const rayUniformSize = 8 * 16

// The instance masks: what kind of surface a mesh is (ray.wgsl's MASK_*).
// A mesh that casts no shadow (Material.NoShadow) has its kind's bits
// shifted up by noShadowShift, where the camera's rays find it and the
// key light's don't.
const (
	maskOpaque = 1 << iota // solid
	maskCutout             // with holes: an alpha cutoff, or lace
	maskSheer              // see-through

	noShadowShift = 3
)

// rayMask is the kind of surface mat makes: a fringed cutout is both a
// cutout, where solid, and sheer, at its fringe.
func rayMask(mat *Material) uint8 {
	var m uint8
	switch {
	case mat.Fringe > 0 && mat.AlphaCutoff > 0:
		m = maskCutout | maskSheer
	case mat.Sheer > 0:
		m = maskSheer
	case mat.AlphaCutoff > 0 || mat.Grain == GrainLace:
		m = maskCutout
	default:
		m = maskOpaque
	}
	if mat.NoShadow {
		m <<= noShadowShift
	}
	return m
}

// opaqueMask reports whether a mesh of mask m is opaque geometry, with
// no candidate hits to test.
func opaqueMask(m uint8) bool { return m == maskOpaque || m == maskOpaque<<noShadowShift }

// CanRayTrace reports whether r's device can trace rays: whether it was
// made with gputypes.FeatureRayQuery (see RayQueryAvailable).
func (r *Renderer) CanRayTrace() bool { return r.rt != nil }

// SetRayTraced picks the backend Draw uses: ray traced, or rasterized.
func (r *Renderer) SetRayTraced(on bool) error {
	if on && r.rt == nil {
		return fmt.Errorf("the device cannot trace rays (it lacks %v)", gputypes.FeatureRayQuery)
	}
	r.rayTraced = on
	return nil
}

// RayTraced reports whether Draw traces rays.
func (r *Renderer) RayTraced() bool { return r.rayTraced }

func newRayTracer(r *Renderer) (*rayTracer, error) {
	rt := &rayTracer{}
	var err error
	if rt.shader, err = r.device.CreateShaderModule(&wgpu.ShaderModuleDescriptor{Label: "figurerender ray", WGSL: rayWGSL}); err != nil {
		return nil, fmt.Errorf("ray shader: %w", err)
	}
	frag := gputypes.ShaderStageFragment
	storage := func(b uint32) gputypes.BindGroupLayoutEntry {
		return gputypes.BindGroupLayoutEntry{Binding: b, Visibility: frag, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeReadOnlyStorage}}
	}
	array := func(b uint32) gputypes.BindGroupLayoutEntry {
		return gputypes.BindGroupLayoutEntry{Binding: b, Visibility: frag, Texture: &gputypes.TextureBindingLayout{
			SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: gputypes.TextureViewDimension2DArray,
		}}
	}
	if rt.bgl, err = r.device.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
		Label: "ray scene",
		Entries: []gputypes.BindGroupLayoutEntry{
			{Binding: 0, Visibility: frag, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform}},
			storage(1),
			array(2),
			{Binding: 3, Visibility: frag, Sampler: &gputypes.SamplerBindingLayout{Type: gputypes.SamplerBindingTypeFiltering}},
			array(4),
			storage(5),
			storage(6),
			{Binding: 7, Visibility: frag, AccelerationStructure: &gputypes.AccelerationStructureBindingLayout{}},
		},
	}); err != nil {
		return nil, fmt.Errorf("ray bind group layout: %w", err)
	}
	if rt.layout, err = r.device.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{
		BindGroupLayouts: []*wgpu.BindGroupLayout{rt.bgl},
	}); err != nil {
		return nil, err
	}
	if rt.pipeline, err = r.device.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
		Label:    "ray",
		Layout:   rt.layout,
		Vertex:   wgpu.VertexState{Module: rt.shader, EntryPoint: "vs_main"},
		Fragment: &wgpu.FragmentState{Module: rt.shader, EntryPoint: "fs_main", Targets: []gputypes.ColorTargetState{{Format: r.format, WriteMask: gputypes.ColorWriteMaskAll}}},
		Primitive: gputypes.PrimitiveState{
			Topology: gputypes.PrimitiveTopologyTriangleList,
		},
		// The pass has the overlays' depth attachment; rays don't use it.
		DepthStencil: &wgpu.DepthStencilState{
			Format:           depthFormat,
			DepthCompare:     gputypes.CompareFunctionAlways,
			StencilReadMask:  0xffffffff,
			StencilWriteMask: 0xffffffff,
		},
		Multisample: gputypes.DefaultMultisampleState(),
	}); err != nil {
		return nil, fmt.Errorf("ray pipeline: %w", err)
	}
	if rt.uniforms, err = r.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "ray camera", Size: rayUniformSize, Usage: wgpu.BufferUsageUniform | wgpu.BufferUsageCopyDst,
	}); err != nil {
		return nil, err
	}
	return rt, nil
}

// blasSize describes a mesh's triangles to its BLAS: n indices of them.
// Only opaque ones are opaque geometry: the others' hits are candidates
// for the shader to keep or pass.
func (m *Mesh) blasSize(n uint64) *gputypes.BlasTriangleGeometrySizeDescriptor {
	format := gputypes.IndexFormatUint32
	count := uint32(n)
	var flags gputypes.AccelerationStructureGeometryFlags
	if opaqueMask(m.mask) {
		flags = gputypes.ASGeometryFlagOpaque
	}
	return &gputypes.BlasTriangleGeometrySizeDescriptor{
		VertexFormat: gputypes.VertexFormatFloat32x3,
		VertexCount:  uint32(m.nverts),
		IndexFormat:  &format,
		IndexCount:   &count,
		Flags:        flags,
	}
}

// buildScene makes and rebuilds the BLASes of the meshes to trace, and
// fills the TLAS with them, for enc to build.
func (r *Renderer) buildScene(enc *wgpu.CommandEncoder) error {
	rt := r.rt
	var builds []wgpu.BlasBuildEntry
	rt.slots = rt.slots[:0]
	for _, m := range r.meshes {
		if !m.Visible || m.Overlay || m.nindex == 0 {
			continue
		}
		if m.blas == nil {
			// Made for all its indices; built from those drawn.
			blas, err := r.device.CreateBlas(&gputypes.CreateBlasDescriptor{
				Flags:      gputypes.ASFlagPreferFastTrace,
				UpdateMode: gputypes.AccelerationStructureUpdateModeBuild,
			}, gputypes.BlasGeometrySizeDescriptors{Triangles: []gputypes.BlasTriangleGeometrySizeDescriptor{*m.blasSize(m.icap)}})
			if err != nil {
				return fmt.Errorf("BLAS: %w", err)
			}
			m.blas, m.blasDirty = blas, true
		}
		if m.blasDirty {
			first := uint32(m.firstIndex)
			builds = append(builds, wgpu.BlasBuildEntry{Blas: m.blas, Geometry: wgpu.BlasGeometries{Triangles: []wgpu.BlasTriangleGeometry{{
				Size:         m.blasSize(uint64(m.nindex)),
				VertexBuffer: r.vertices.buf,
				FirstVertex:  uint32(m.firstVertex),
				VertexStride: VertexStride,
				IndexBuffer:  r.indices.buf,
				FirstIndex:   &first,
			}}}})
			m.blasDirty = false
		}
		rt.slots = append(rt.slots, wgpu.NewTlasInstance(m.blas, [12]float32{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0}, uint32(m.slot), m.mask))
	}
	if rt.tlas == nil || int(rt.tlas.MaxInstances()) < len(rt.slots) {
		tlas, err := r.device.CreateTlas(&gputypes.CreateTlasDescriptor{
			Flags:        gputypes.ASFlagPreferFastTrace,
			UpdateMode:   gputypes.AccelerationStructureUpdateModeBuild,
			MaxInstances: uint32(max(64, 2*len(rt.slots))),
		})
		if err != nil {
			return fmt.Errorf("TLAS: %w", err)
		}
		if rt.tlas != nil {
			r.retire(rt.tlas.Release)
		}
		rt.tlas = tlas
		rt.tlasGen++
	}
	all := make([]wgpu.TlasInstance, rt.tlas.MaxInstances())
	copy(all, rt.slots)
	rt.tlas.SetAll(all)
	enc.BuildAccelerationStructures(builds, []*wgpu.Tlas{rt.tlas})
	return nil
}

// rayGroup is the ray tracer's bind group, made again if what it binds
// moved.
func (r *Renderer) rayGroup() (*wgpu.BindGroup, error) {
	rt := r.rt
	gens := [6]int{r.vertices.gen, r.indices.gen, r.records.gen, r.albedo.gen, r.surface.gen, rt.tlasGen}
	if rt.bg != nil && gens == rt.bgGens {
		return rt.bg, nil
	}
	bg, err := r.device.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Layout: rt.bgl,
		Entries: []wgpu.BindGroupEntry{
			{Binding: 0, Buffer: rt.uniforms},
			{Binding: 1, Buffer: r.records.buf},
			{Binding: 2, TextureView: r.albedo.view},
			{Binding: 3, Sampler: r.sampler},
			{Binding: 4, TextureView: r.surface.view},
			{Binding: 5, Buffer: r.vertices.buf},
			{Binding: 6, Buffer: r.indices.buf},
			{Binding: 7, AccelerationStructure: rt.tlas},
		},
	})
	if err != nil {
		return nil, err
	}
	if rt.bg != nil {
		r.retire(rt.bg.Release)
	}
	rt.bg, rt.bgGens = bg, gens
	return bg, nil
}

// rayUniforms packs ray.wgsl's RayUniforms.
func (v *View) rayUniforms(vp Viewport, gamma bool, textureSize int) []byte {
	out := make([]byte, 0, rayUniformSize)
	put := func(xs ...float64) {
		for _, x := range xs {
			out = binary.LittleEndian.AppendUint32(out, math.Float32bits(float32(x)))
		}
	}
	g := 0.0
	if gamma {
		g = 1
	}
	put(v.Eye[0], v.Eye[1], v.Eye[2], math.Tan(v.FovY/2))
	put(v.Right[0], v.Right[1], v.Right[2], float64(vp.W/vp.H))
	put(v.Up[0], v.Up[1], v.Up[2], 0)
	put(v.Back[0], v.Back[1], v.Back[2], 0)
	put(v.Key[0], v.Key[1], v.Key[2], 0)
	put(v.Fill[0], v.Fill[1], v.Fill[2], 0)
	put(float64(vp.X), float64(vp.Y), float64(vp.W), float64(vp.H))
	put(g, Near, Far, float64(textureSize))
	return out
}
