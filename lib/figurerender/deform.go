package figurerender

import (
	"context"
	_ "embed"
	"encoding/binary"
	"fmt"
	"math"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// Deformers make meshes on the GPU each frame from a few points the CPU
// sends, by a chain of jobs (deform.wgsl) over a block of words: a
// cloth's fine mesh from its particles, and the trims placed on it. The
// block holds the jobs' fixed arrays, written once, and the points,
// written each frame (Write); Draw runs a deformer's jobs, in order,
// after a Write.

//go:embed deform.wgsl
var deformWGSL string

// None marks an absent array in a job's arguments.
const None = math.MaxUint32

// JobKind is what a deformer job does (deform.wgsl says how).
type JobKind int

const (
	// JobBlend makes points from weighted taps of source points, lifted
	// along their tapped normals.
	JobBlend JobKind = iota
	// JobPlace places points on a mesh, as clothing.DressPart.Place
	// does.
	JobPlace
	// JobEmit writes a mesh's vertices, with normals from its polygons,
	// into Out.
	JobEmit
	// JobHair skins points by bones and blends them towards their
	// places on a grid of particles (figure.HairRig's).
	JobHair
	// JobStrand places hair cards' points on a blend of guide strands
	// (hairstyle.Grown.Place).
	JobStrand
)

// PointWords is the size, in words, of a JobPlace point, HairWords of a
// JobHair point's, StrandWords of a JobStrand point's.
const (
	PointWords  = 20
	HairWords   = 33
	StrandWords = 10
)

// Job is one of a deformer's jobs: its kind, its count of items, its
// arguments (word offsets into the deformer's block, but for counts and
// None, as deform.wgsl says), and for JobEmit the mesh it writes.
type Job struct {
	Kind  JobKind
	Count int
	Args  [12]uint32
	Out   *Mesh
}

// Deformer is a block of deform words and its jobs.
type Deformer struct {
	first, n uint64
	jobs     []deformJob
	dirty    bool
}

type deformJob struct {
	kind  JobKind
	count int
	out   *Mesh
	buf   *wgpu.Buffer
	bg    *wgpu.BindGroup
}

// deformerKit is the deform passes and their shared buffer.
type deformerKit struct {
	shader             *wgpu.ShaderModule
	shared, jobBGL     *wgpu.BindGroupLayout
	layout             *wgpu.PipelineLayout
	blend, place, emit *wgpu.ComputePipeline
	hair, strand       *wgpu.ComputePipeline
	words              *arena
	bg                 *wgpu.BindGroup
	gens               [2]int
	deformers          []*Deformer
}

func newDeformerKit(r *Renderer) (*deformerKit, error) {
	k := &deformerKit{}
	var err error
	if k.shader, err = r.device.CreateShaderModule(&wgpu.ShaderModuleDescriptor{Label: "figurerender deform", WGSL: deformWGSL}); err != nil {
		return nil, fmt.Errorf("deform shader: %w", err)
	}
	comp := gputypes.ShaderStageCompute
	buf := func(b uint32, t gputypes.BufferBindingType) gputypes.BindGroupLayoutEntry {
		return gputypes.BindGroupLayoutEntry{Binding: b, Visibility: comp, Buffer: &gputypes.BufferBindingLayout{Type: t}}
	}
	if k.shared, err = r.device.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
		Label:   "deform shared",
		Entries: []gputypes.BindGroupLayoutEntry{buf(0, gputypes.BufferBindingTypeStorage), buf(1, gputypes.BufferBindingTypeStorage)},
	}); err != nil {
		return nil, err
	}
	if k.jobBGL, err = r.device.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
		Label:   "deform job",
		Entries: []gputypes.BindGroupLayoutEntry{buf(0, gputypes.BufferBindingTypeUniform)},
	}); err != nil {
		return nil, err
	}
	if k.layout, err = r.device.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{
		BindGroupLayouts: []*wgpu.BindGroupLayout{k.shared, k.jobBGL},
	}); err != nil {
		return nil, err
	}
	for _, p := range []struct {
		entry string
		to    **wgpu.ComputePipeline
	}{{"blend", &k.blend}, {"place", &k.place}, {"emit", &k.emit}, {"hair", &k.hair}, {"strand", &k.strand}} {
		if *p.to, err = r.device.CreateComputePipeline(&wgpu.ComputePipelineDescriptor{
			Label: "deform " + p.entry, Layout: k.layout, Module: k.shader, EntryPoint: p.entry,
		}); err != nil {
			return nil, fmt.Errorf("deform %s pipeline: %w", p.entry, err)
		}
	}
	k.words = &arena{r: r, label: "figurerender deform words", usage: wgpu.BufferUsageStorage, unit: 4, min: 1 << 18}
	return k, nil
}

// group is the shared bind group, made again if the buffers moved.
func (k *deformerKit) group(r *Renderer) (*wgpu.BindGroup, error) {
	gens := [2]int{k.words.gen, r.vertices.gen}
	if k.bg != nil && gens == k.gens {
		return k.bg, nil
	}
	bg, err := r.device.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Layout:  k.shared,
		Entries: []wgpu.BindGroupEntry{{Binding: 0, Buffer: k.words.buf}, {Binding: 1, Buffer: r.vertices.buf}},
	})
	if err != nil {
		return nil, err
	}
	if k.bg != nil {
		r.retire(k.bg.Release)
	}
	k.bg, k.gens = bg, gens
	return bg, nil
}

// AddDeformer adds a deformer of a block of n words, initially words (at
// most n of them; the rest are zero), running jobs. A job's word offsets
// are into the block; an emitting job's Out must hold its vertices (two
// faces' for a two-sided one) and is drawn from them, so it takes no
// UploadVertices.
func (r *Renderer) AddDeformer(n int, words []uint32, jobs []Job) (d *Deformer, err error) {
	k := r.deform
	if len(words) > n {
		return nil, fmt.Errorf("%d words for a deformer of %d", len(words), n)
	}
	at, err := k.words.alloc(uint64(n))
	if err != nil {
		return nil, err
	}
	d = &Deformer{first: at, n: uint64(n), dirty: true}
	defer func() {
		if err != nil {
			r.freeDeformer(d)
		}
	}()
	if err := d.write(r, 0, words); err != nil {
		return nil, err
	}
	for i, j := range jobs {
		if j.Kind == JobEmit {
			if j.Out == nil {
				return nil, fmt.Errorf("job %d emits into no mesh", i)
			}
			if need := uint64(j.Count) * uint64(max(j.Args[7], 1)); need > j.Out.nverts {
				return nil, fmt.Errorf("job %d emits %d vertices into a mesh of %d", i, need, j.Out.nverts)
			}
		}
		u := make([]byte, 0, 64)
		u = binary.LittleEndian.AppendUint32(u, uint32(j.Count))
		var out uint32
		if j.Out != nil {
			out = uint32(j.Out.firstVertex)
		}
		u = binary.LittleEndian.AppendUint32(u, out)
		for a, x := range j.Args {
			// Offsets into the block; counts, flags and None as they are.
			if x != None && isOffset(j.Kind, a) {
				if uint64(x) >= d.n {
					return nil, fmt.Errorf("job %d argument %d: word %d of %d", i, a, x, d.n)
				}
				x += uint32(d.first)
			}
			u = binary.LittleEndian.AppendUint32(u, x)
		}
		u = append(u, make([]byte, 8)...)
		buf, err := r.device.CreateBuffer(&wgpu.BufferDescriptor{Label: "deform job", Size: 64, Usage: wgpu.BufferUsageUniform | wgpu.BufferUsageCopyDst})
		if err != nil {
			return nil, err
		}
		dj := deformJob{kind: j.Kind, count: j.Count, out: j.Out, buf: buf}
		d.jobs = append(d.jobs, dj)
		if err := r.queue.WriteBuffer(buf, 0, u); err != nil {
			return nil, err
		}
		if d.jobs[i].bg, err = r.device.CreateBindGroup(&wgpu.BindGroupDescriptor{
			Layout: k.jobBGL, Entries: []wgpu.BindGroupEntry{{Binding: 0, Buffer: buf}},
		}); err != nil {
			return nil, err
		}
	}
	k.deformers = append(k.deformers, d)
	return d, nil
}

// isOffset reports whether argument a of a job of kind is a word offset
// (rather than a count, a flag or a float).
func isOffset(kind JobKind, a int) bool {
	switch kind {
	case JobBlend:
		return a <= 6
	case JobPlace:
		return a <= 3
	case JobEmit:
		return a <= 6 || a == 9
	case JobHair:
		return a <= 4 || a == 7
	case JobStrand:
		return a <= 3
	}
	return false
}

// Write writes words into the deformer's block at word at; its jobs run
// at the next Draw.
func (r *Renderer) Write(d *Deformer, at int, words []uint32) error {
	return d.write(r, at, words)
}

func (d *Deformer) write(r *Renderer, at int, words []uint32) error {
	if uint64(at+len(words)) > d.n {
		return fmt.Errorf("words %d to %d of a deformer of %d", at, at+len(words), d.n)
	}
	b := make([]byte, 0, 4*len(words))
	for _, w := range words {
		b = binary.LittleEndian.AppendUint32(b, w)
	}
	d.dirty = true
	return r.deform.words.write(d.first+uint64(at), b)
}

// RemoveDeformer stops running a deformer and frees it a few frames
// later. Remove its meshes too.
func (r *Renderer) RemoveDeformer(d *Deformer) {
	k := r.deform
	for i, x := range k.deformers {
		if x == d {
			k.deformers = append(k.deformers[:i], k.deformers[i+1:]...)
			break
		}
	}
	r.retire(func() { r.freeDeformer(d) })
}

func (r *Renderer) freeDeformer(d *Deformer) {
	r.deform.words.spans.release(d.first, d.n)
	for _, j := range d.jobs {
		if j.bg != nil {
			j.bg.Release()
		}
		if j.buf != nil {
			j.buf.Release()
		}
	}
}

// runDeformers runs the jobs of the deformers written since they last
// ran.
func (r *Renderer) runDeformers(enc *wgpu.CommandEncoder) error {
	k := r.deform
	var due []*Deformer
	for _, d := range k.deformers {
		if d.dirty {
			due = append(due, d)
		}
	}
	if len(due) == 0 {
		return nil
	}
	bg, err := k.group(r)
	if err != nil {
		return err
	}
	pass, err := enc.BeginComputePass(&wgpu.ComputePassDescriptor{Label: "deform"})
	if err != nil {
		return err
	}
	pass.SetBindGroup(0, bg, nil)
	for _, d := range due {
		for _, j := range d.jobs {
			switch j.kind {
			case JobBlend:
				pass.SetPipeline(k.blend)
			case JobPlace:
				pass.SetPipeline(k.place)
			case JobEmit:
				pass.SetPipeline(k.emit)
				j.out.blasDirty = true
			case JobHair:
				pass.SetPipeline(k.hair)
			case JobStrand:
				pass.SetPipeline(k.strand)
			}
			pass.SetBindGroup(1, j.bg, nil)
			pass.Dispatch(uint32((j.count+skinGroupSize-1)/skinGroupSize), 1, 1)
		}
		d.dirty = false
	}
	return pass.End()
}

// ReadVertices reads a mesh's vertices back from the GPU, as drawn: for
// tests and tools. It waits for the GPU.
func (r *Renderer) ReadVertices(m *Mesh) ([]byte, error) {
	size := m.nverts * VertexStride
	buf, err := r.device.CreateBuffer(&wgpu.BufferDescriptor{Label: "vertex readback", Size: size, Usage: wgpu.BufferUsageMapRead | wgpu.BufferUsageCopyDst})
	if err != nil {
		return nil, err
	}
	defer buf.Release()
	enc, err := r.device.CreateCommandEncoder(&wgpu.CommandEncoderDescriptor{Label: "vertex readback"})
	if err != nil {
		return nil, err
	}
	enc.CopyBufferToBuffer(r.vertices.buf, m.firstVertex*VertexStride, buf, 0, size)
	cmd, err := enc.Finish()
	if err != nil {
		return nil, err
	}
	if _, err := r.queue.Submit(cmd); err != nil {
		return nil, err
	}
	if err := buf.Map(context.Background(), wgpu.MapModeRead, 0, size); err != nil {
		return nil, err
	}
	defer buf.Unmap()
	mr, err := buf.MappedRange(0, size)
	if err != nil {
		return nil, err
	}
	return append([]byte(nil), mr.Bytes()...), nil
}
