package figure

import (
	"math"

	fr "github.com/ahmedtd/gogames/lib/figurerender"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/vec3"
)

// A long hairstyle's vertices are made on the GPU each frame
// (figurerender's deformers), as a drape's are: the CPU sends the bone
// transforms and the grid's particles and their directions, a hair job
// skins each vertex and places it on the grid (HairRig.Place), and an
// emit job writes the mesh with its normals.

// gpuHair is a hairstyle's deformer and where its frame's words go: the
// bone transforms, then the grid's points, its directions across and
// down.
type gpuHair struct {
	d   *fr.Deformer
	at  int
	buf []uint32
}

// newGPUHair makes rig's deformer for nbones bones, emitting into mesh,
// which draws topo over the rig's vertices.
func newGPUHair(r *fr.Renderer, rig *HairRig, topo *Topology, mesh *fr.Mesh, nbones int) (*gpuHair, error) {
	n := len(rig.pos)
	byVertex := make([]int, n)
	for i := range byVertex {
		byVertex[i] = -1
	}
	for bi, b := range rig.binds {
		byVertex[b.v] = bi
	}
	f := func(x float64) uint32 { return math.Float32bits(float32(x)) }
	rec := make([]uint32, 0, fr.HairWords*n)
	for i, p := range rig.pos {
		var bones, weights [fr.MaxInfluences]uint32
		for k, in := range rig.vinf[i] {
			bones[k], weights[k] = uint32(in.Bone), f(in.Weight)
		}
		rec = append(rec, bones[:]...)
		rec = append(rec, weights[:]...)
		rec = append(rec, f(p[0]), f(p[1]), f(p[2]))
		var g [14]uint32
		if bi := byVertex[i]; bi >= 0 {
			b := &rig.binds[bi]
			g = [14]uint32{f(b.w), uint32(b.i0), uint32(b.j0),
				f(b.wu[0]), f(b.wu[1]), f(b.wu[2]), f(b.wu[3]),
				f(b.wv[0]), f(b.wv[1]), f(b.wv[2]), f(b.wv[3]),
				f(b.off[0]), f(b.off[1]), f(b.off[2])}
		}
		rec = append(rec, g[:]...)
	}
	var b words
	points := b.u32s(rec...)
	np := rig.Rows * rig.Cols
	g := &gpuHair{at: int(b.space(12*nbones + 9*np))}
	bonesAt := uint32(g.at)
	gridAt := bonesAt + uint32(12*nbones)
	out := b.space(3 * n)
	ps, pi, pps, ppv := b.polyList(n, topo.Polys, nil)
	src := make([]uint32, len(topo.Src))
	uvs := make([]float64, 0, 2*len(topo.Src))
	for gi, s := range topo.Src {
		src[gi] = uint32(s)
		uvs = append(uvs, float64(topo.UVs[gi][0]), float64(topo.UVs[gi][1]))
	}
	srcAt, uvAt := b.u32s(src...), b.f32s(uvs...)
	jobs := []fr.Job{
		{Kind: fr.JobHair, Count: n, Args: [12]uint32{points, bonesAt, gridAt, gridAt + uint32(3*np), gridAt + uint32(6*np), uint32(rig.Cols), uint32(rig.Rows), out}},
		{Kind: fr.JobEmit, Count: len(topo.Src), Out: mesh, Args: [12]uint32{out, ps, pi, pps, ppv, srcAt, uvAt, 1, 0, fr.None}},
	}
	var err error
	if g.d, err = r.AddDeformer(len(b.w), b.w, jobs); err != nil {
		return nil, err
	}
	return g, nil
}

// pack lays out a frame's words: the bone transforms (bones, as on the
// GPU, of xf), and the grid's particles x and their directions (which it
// sets on rig).
func (g *gpuHair) pack(rig *HairRig, xf []mh.Affine, bones []fr.BoneTransform, x []vec3.T) {
	rig.frames(x, xf)
	g.buf = g.buf[:0]
	for _, t := range bones {
		for _, v := range t {
			g.buf = append(g.buf, math.Float32bits(v))
		}
	}
	for _, vs := range [][]vec3.T{x, rig.across, rig.down} {
		for _, p := range vs {
			g.buf = append(g.buf, math.Float32bits(float32(p[0])), math.Float32bits(float32(p[1])), math.Float32bits(float32(p[2])))
		}
	}
}

// write sends the last pack's words.
func (g *gpuHair) write(r *fr.Renderer) error { return r.Write(g.d, g.at, g.buf) }
