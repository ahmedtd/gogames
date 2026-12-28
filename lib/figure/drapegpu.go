package figure

import (
	"math"

	"github.com/ahmedtd/gogames/lib/clothing"
	fr "github.com/ahmedtd/gogames/lib/figurerender"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/vec3"
)

// A drape's fine mesh and the parts placed on it are made on the GPU
// each frame from its particles (figurerender's deformers): the CPU
// sends the particles and their normals, and the jobs blend the fine
// mesh from them (FineVerts), emit it two-sided into each material's
// mesh with its normals (FineNormals, DrapeVertices), and place each part
// on it (DressPart.Place) and emit that.

// words lays out a deformer's block.
type words struct{ w []uint32 }

// at is the offset of the next words.
func (b *words) at() uint32 { return uint32(len(b.w)) }

func (b *words) u32s(xs ...uint32) uint32 {
	at := b.at()
	b.w = append(b.w, xs...)
	return at
}

func (b *words) f32s(xs ...float64) uint32 {
	at := b.at()
	for _, x := range xs {
		b.w = append(b.w, math.Float32bits(float32(x)))
	}
	return at
}

// space reserves n words, zero.
func (b *words) space(n int) uint32 {
	at := b.at()
	b.w = append(b.w, make([]uint32, n)...)
	return at
}

// polys lays out polygons over n points for an emit job: each point's
// polygons, then the polygons' points, as compressed lists. seam pairs
// points whose normals are one: each gets both's polygons.
func (b *words) polys(n int, faces [][3]int32, seam [][2]int32) (incStart, inc, polyStart, polyVerts uint32) {
	fs := make([][]int32, len(faces))
	for i := range faces {
		fs[i] = faces[i][:]
	}
	return b.polyList(n, fs, seam)
}

// polyList is polys for polygons of any size.
func (b *words) polyList(n int, faces [][]int32, seam [][2]int32) (incStart, inc, polyStart, polyVerts uint32) {
	by := make([][]uint32, n)
	for fi, f := range faces {
		for _, v := range f {
			by[v] = append(by[v], uint32(fi))
		}
	}
	for _, e := range seam {
		both := append(append([]uint32(nil), by[e[0]]...), by[e[1]]...)
		by[e[0]], by[e[1]] = both, both
	}
	starts := make([]uint32, 0, n+1)
	var all []uint32
	for _, l := range by {
		starts = append(starts, uint32(len(all)))
		all = append(all, l...)
	}
	starts = append(starts, uint32(len(all)))
	incStart, inc = b.u32s(starts...), b.u32s(all...)
	ps := make([]uint32, 0, len(faces)+1)
	pv := make([]uint32, 0, 3*len(faces))
	for _, f := range faces {
		ps = append(ps, uint32(len(pv)))
		for _, v := range f {
			pv = append(pv, uint32(v))
		}
	}
	ps = append(ps, uint32(len(pv)))
	return incStart, inc, b.u32s(ps...), b.u32s(pv...)
}

// gpuDrape is a drape's deformer and where its particles go.
type gpuDrape struct {
	d          *fr.Deformer
	x, n       int  // the particles' and their normals' words
	needNormal bool // the blend lifts along them
	buf        []uint32
}

// newGPUDrape makes drape d's deformer, emitting into its meshes and
// parts' meshes.
func newGPUDrape(r *fr.Renderer, d *drape) (*gpuDrape, error) {
	rig := d.rig
	nf, np := len(rig.Fine.Grid), len(d.rest.X)
	var b words
	start, k, w := rig.FineTaps()
	us := make([]uint32, len(start))
	for i, x := range start {
		us[i] = uint32(x)
	}
	tapStart := b.u32s(us...)
	ks := make([]uint32, len(k))
	for i, x := range k {
		ks[i] = uint32(x)
	}
	tapK := b.u32s(ks...)
	tapW := b.f32s(w...)
	lift := uint32(fr.None)
	g := &gpuDrape{}
	if rig.Fine.Lift != nil || d.rest.Lift != nil {
		ls := make([]float64, nf)
		for i := range ls {
			if rig.Fine.Lift != nil {
				ls[i] += rig.Fine.Lift[i]
			}
			if d.rest.Lift != nil {
				ls[i] += d.rest.Lift[i]
			}
		}
		lift, g.needNormal = b.f32s(ls...), true
	}
	g.x, g.n = int(b.space(3*np)), int(b.space(3*np))
	finePos, fineN := b.space(3*nf), b.space(3*nf)
	fs, fi, fps, fpv := b.polys(nf, rig.Fine.Faces, rig.Fine.Seam)
	uvs := make([]float64, 0, 2*nf)
	for _, uv := range rig.Fine.UVs {
		uvs = append(uvs, uv[0]*clothing.UVPerMeter, -uv[1]*clothing.UVPerMeter)
	}
	fineUV := b.f32s(uvs...)
	jobs := []fr.Job{{Kind: fr.JobBlend, Count: nf, Args: [12]uint32{tapStart, tapK, tapW, lift, uint32(g.x), uint32(g.n), finePos}}}
	for i, m := range d.meshes {
		out := fineN
		if i > 0 {
			out = fr.None
		}
		jobs = append(jobs, fr.Job{Kind: fr.JobEmit, Count: nf, Out: m,
			Args: [12]uint32{finePos, fs, fi, fps, fpv, fr.None, fineUV, 2, math.Float32bits(drapeInner), out}})
	}
	for _, p := range d.parts {
		pts := p.dress.Points
		rec := make([]uint32, 0, fr.PointWords*len(pts))
		for _, q := range pts {
			idx := func(v int32) uint32 { return uint32(max(v, 0)) }
			f := func(x float64) uint32 { return math.Float32bits(float32(x)) }
			// An index is read only where its weight isn't 0.
			rec = append(rec, idx(q.V[0]), idx(q.V[1]), idx(q.V[2]), f(q.W[0]), f(q.W[1]), f(q.W[2]),
				idx(q.V2[0]), idx(q.V2[1]), idx(q.V2[2]), f(q.W2[0]), f(q.W2[1]), f(q.W2[2]),
				f(q.Lift), f(q.Off[0]), f(q.Off[1]), idx(q.Frame[0]), idx(q.Frame[1]), idx(q.Frame2[0]), idx(q.Frame2[1]), f(q.Mix))
		}
		points := b.u32s(rec...)
		pos := b.space(3 * len(pts))
		ps, pi, pps, ppv := b.polys(len(pts), p.dress.Faces, nil)
		src := make([]uint32, len(p.topo.Src))
		puv := make([]float64, 0, 2*len(p.topo.Src))
		for gi, s := range p.topo.Src {
			src[gi] = uint32(s)
			puv = append(puv, float64(p.topo.UVs[gi][0]), float64(p.topo.UVs[gi][1]))
		}
		srcAt, uvAt := b.u32s(src...), b.f32s(puv...)
		jobs = append(jobs,
			fr.Job{Kind: fr.JobPlace, Count: len(pts), Args: [12]uint32{points, finePos, fineN, pos}},
			fr.Job{Kind: fr.JobEmit, Count: len(src), Out: p.mesh,
				Args: [12]uint32{pos, ps, pi, pps, ppv, srcAt, uvAt, 1, 0, fr.None}})
	}
	var err error
	if g.d, err = r.AddDeformer(len(b.w), b.w, jobs); err != nil {
		return nil, err
	}
	return g, nil
}

// write sends the drape's particles, x, and their normals if the blend
// needs them.
func (g *gpuDrape) write(r *fr.Renderer, rig *clothing.DrapeRig, x []mh.V3) error {
	g.buf = g.buf[:0]
	for _, p := range x {
		g.buf = append(g.buf, math.Float32bits(float32(p[0])), math.Float32bits(float32(p[1])), math.Float32bits(float32(p[2])))
	}
	if g.needNormal {
		xs := make([]vec3.T, len(x))
		for k, p := range x {
			xs[k] = vec3.T(p)
		}
		for _, n := range rig.Normals(xs, nil) {
			g.buf = append(g.buf, math.Float32bits(float32(n[0])), math.Float32bits(float32(n[1])), math.Float32bits(float32(n[2])))
		}
	}
	return r.Write(g.d, g.x, g.buf)
}
