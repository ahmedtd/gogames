package figurerender

import (
	_ "embed"
	"encoding/binary"
	"fmt"
	"math"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// Skinning on the GPU: a skinned mesh keeps its rest vertices and their
// bone influences on the GPU, and a compute pass poses it by its Bones
// into its vertices before a frame draws, whenever the bones have changed.

//go:embed skin.wgsl
var skinWGSL string

// MaxInfluences is the most bones a skinned vertex follows.
const MaxInfluences = 8

// Influence is a bone a skinned vertex follows, and how much: a vertex's
// weights sum to 1, and unused ones are 0.
type Influence struct {
	Bone   uint32
	Weight float32
}

// BoneTransform is an affine transform's three rows, row-major: x' =
// (R00 R01 R02 T0) . (x, 1), and so on.
type BoneTransform [12]float32

// boneSize is a bone's size on the GPU, influenceSize a vertex's
// influences', and jobSize a skinned mesh's job uniform's.
const (
	boneSize      = 48
	influenceSize = 8 * MaxInfluences
	jobSize       = 32
	skinGroupSize = 64 // the shader's workgroup size
)

// Bones are a set of bone transforms on the GPU that skinned meshes
// follow: a figure's skeleton.
type Bones struct {
	first, n uint64
	dirty    bool // set since the meshes were last posed
}

// skinner is the skinning pass and the skinned meshes' shared data.
type skinner struct {
	pipeline       *wgpu.ComputePipeline
	shared, jobBGL *wgpu.BindGroupLayout
	layout         *wgpu.PipelineLayout
	shader         *wgpu.ShaderModule

	rest, influences, bones *arena
	bg                      *wgpu.BindGroup
	gens                    [4]int
}

func newSkinner(r *Renderer) (*skinner, error) {
	s := &skinner{}
	var err error
	if s.shader, err = r.device.CreateShaderModule(&wgpu.ShaderModuleDescriptor{Label: "figurerender skin", WGSL: skinWGSL}); err != nil {
		return nil, fmt.Errorf("skin shader: %w", err)
	}
	comp := gputypes.ShaderStageCompute
	storage := func(b uint32, t gputypes.BufferBindingType) gputypes.BindGroupLayoutEntry {
		return gputypes.BindGroupLayoutEntry{Binding: b, Visibility: comp, Buffer: &gputypes.BufferBindingLayout{Type: t}}
	}
	ro := gputypes.BufferBindingTypeReadOnlyStorage
	if s.shared, err = r.device.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
		Label: "skin shared",
		Entries: []gputypes.BindGroupLayoutEntry{
			storage(0, ro), storage(1, ro), storage(2, ro), storage(3, gputypes.BufferBindingTypeStorage),
		},
	}); err != nil {
		return nil, err
	}
	if s.jobBGL, err = r.device.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
		Label:   "skin job",
		Entries: []gputypes.BindGroupLayoutEntry{storage(0, gputypes.BufferBindingTypeUniform)},
	}); err != nil {
		return nil, err
	}
	if s.layout, err = r.device.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{
		BindGroupLayouts: []*wgpu.BindGroupLayout{s.shared, s.jobBGL},
	}); err != nil {
		return nil, err
	}
	if s.pipeline, err = r.device.CreateComputePipeline(&wgpu.ComputePipelineDescriptor{
		Label: "skin", Layout: s.layout, Module: s.shader, EntryPoint: "skin",
	}); err != nil {
		return nil, fmt.Errorf("skin pipeline: %w", err)
	}
	st := wgpu.BufferUsageStorage
	s.rest = &arena{r: r, label: "figurerender rest vertices", usage: st, unit: VertexStride, min: 1 << 16}
	s.influences = &arena{r: r, label: "figurerender influences", usage: st, unit: influenceSize, min: 1 << 16}
	s.bones = &arena{r: r, label: "figurerender bones", usage: st, unit: boneSize, min: 1 << 10}
	return s, nil
}

// group is the shared bind group, made again if the shared data moved.
func (s *skinner) group(r *Renderer) (*wgpu.BindGroup, error) {
	gens := [4]int{s.rest.gen, s.influences.gen, s.bones.gen, r.vertices.gen}
	if s.bg != nil && gens == s.gens {
		return s.bg, nil
	}
	bg, err := r.device.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Layout: s.shared,
		Entries: []wgpu.BindGroupEntry{
			{Binding: 0, Buffer: s.rest.buf},
			{Binding: 1, Buffer: s.influences.buf},
			{Binding: 2, Buffer: s.bones.buf},
			{Binding: 3, Buffer: r.vertices.buf},
		},
	})
	if err != nil {
		return nil, err
	}
	if s.bg != nil {
		r.retire(s.bg.Release)
	}
	s.bg, s.gens = bg, gens
	return bg, nil
}

// AddBones adds a set of n bones, at identity.
func (r *Renderer) AddBones(n int) (*Bones, error) {
	s := r.skin
	at, err := s.bones.alloc(uint64(n))
	if err != nil {
		return nil, err
	}
	b := &Bones{first: at, n: uint64(n)}
	id := make([]BoneTransform, n)
	for i := range id {
		id[i] = BoneTransform{0: 1, 5: 1, 10: 1}
	}
	if err := r.SetBones(b, id); err != nil {
		return nil, err
	}
	return b, nil
}

// SetBones sets the bones' transforms: the meshes following them are
// posed by them at the next Draw.
func (r *Renderer) SetBones(b *Bones, xf []BoneTransform) error {
	if uint64(len(xf)) != b.n {
		return fmt.Errorf("%d bone transforms for %d bones", len(xf), b.n)
	}
	out := make([]byte, 0, len(xf)*boneSize)
	for _, t := range xf {
		for _, x := range t {
			out = binary.LittleEndian.AppendUint32(out, math.Float32bits(x))
		}
	}
	b.dirty = true
	return r.skin.bones.write(b.first, out)
}

// RemoveBones frees the bones a few frames later (see Collect). Remove
// the meshes following them first.
func (r *Renderer) RemoveBones(b *Bones) {
	r.retire(func() { r.skin.bones.spans.release(b.first, b.n) })
}

// SetSkin makes m follow bones b: rest is its vertices at rest (as
// UploadVertices takes them), and influences its vertices' influences,
// MaxInfluences each. From the next Draw, m's vertices are rest posed by
// b, whenever b changes; UploadVertices would be overwritten.
func (r *Renderer) SetSkin(m *Mesh, b *Bones, rest []byte, influences []Influence) error {
	if uint64(len(rest)) != m.nverts*VertexStride || uint64(len(influences)) != m.nverts*MaxInfluences {
		return fmt.Errorf("skin of %d vertices and %d influences for a mesh of %d vertices", len(rest)/VertexStride, len(influences), m.nverts)
	}
	for _, in := range influences {
		if in.Weight != 0 && uint64(in.Bone) >= b.n {
			return fmt.Errorf("influence of bone %d of %d", in.Bone, b.n)
		}
	}
	s := r.skin
	if m.skinned {
		return fmt.Errorf("mesh already skinned")
	}
	var err error
	if m.restFirst, err = s.rest.alloc(m.nverts); err != nil {
		return err
	}
	if m.infFirst, err = s.influences.alloc(m.nverts); err != nil {
		s.rest.spans.release(m.restFirst, m.nverts)
		return err
	}
	m.skinned = true
	if err := s.rest.write(m.restFirst, rest); err != nil {
		return err
	}
	ib := make([]byte, 0, len(influences)*8)
	for _, in := range influences {
		ib = binary.LittleEndian.AppendUint32(ib, in.Bone)
		ib = binary.LittleEndian.AppendUint32(ib, math.Float32bits(in.Weight))
	}
	if err := s.influences.write(m.infFirst, ib); err != nil {
		return err
	}
	if m.jobBuf, err = r.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "skin job", Size: jobSize, Usage: wgpu.BufferUsageUniform | wgpu.BufferUsageCopyDst,
	}); err != nil {
		return err
	}
	job := make([]byte, 0, jobSize)
	for _, x := range []uint64{m.restFirst, m.infFirst, m.firstVertex, m.nverts, b.first, 0, 0, 0} {
		job = binary.LittleEndian.AppendUint32(job, uint32(x))
	}
	if err := r.queue.WriteBuffer(m.jobBuf, 0, job); err != nil {
		return err
	}
	if m.jobBG, err = r.device.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Layout:  s.jobBGL,
		Entries: []wgpu.BindGroupEntry{{Binding: 0, Buffer: m.jobBuf}},
	}); err != nil {
		return err
	}
	m.bones = b
	b.dirty = true
	return nil
}

// freeSkin gives back what a skinned mesh holds for skinning.
func (r *Renderer) freeSkin(m *Mesh) {
	if !m.skinned {
		return
	}
	r.skin.rest.spans.release(m.restFirst, m.nverts)
	r.skin.influences.spans.release(m.infFirst, m.nverts)
	if m.jobBG != nil {
		m.jobBG.Release()
	}
	if m.jobBuf != nil {
		m.jobBuf.Release()
	}
}

// pose runs the skinning pass for the meshes whose bones changed.
func (r *Renderer) pose(enc *wgpu.CommandEncoder) error {
	var due []*Mesh
	for _, m := range r.meshes {
		if m.bones != nil && m.bones.dirty {
			due = append(due, m)
		}
	}
	if len(due) == 0 {
		return nil
	}
	bg, err := r.skin.group(r)
	if err != nil {
		return err
	}
	pass, err := enc.BeginComputePass(&wgpu.ComputePassDescriptor{Label: "skin"})
	if err != nil {
		return err
	}
	pass.SetPipeline(r.skin.pipeline)
	pass.SetBindGroup(0, bg, nil)
	for _, m := range due {
		pass.SetBindGroup(1, m.jobBG, nil)
		pass.Dispatch(uint32((m.nverts+skinGroupSize-1)/skinGroupSize), 1, 1)
		m.blasDirty = true
	}
	if err := pass.End(); err != nil {
		return err
	}
	for _, m := range due {
		m.bones.dirty = false
	}
	return nil
}
