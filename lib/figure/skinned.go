package figure

import (
	"slices"

	fr "github.com/ahmedtd/gogames/lib/figurerender"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// skinned is a mesh baked at rest, posed by linear blend skinning alone:
// each position's rest place and normal, and its bone influences.
type skinned struct {
	topo   *Topology // GPU vertices over the positions; nil to pose only
	pos    []vec3.T
	normal []vec3.T
	inf    [][]mh.Influence

	// The last pose's positions and normals.
	posed, posedN []vec3.T
}

// newSkinned bakes positions pos with influences inf; the normals are
// topo's at rest (as Pack computes them), or normals if given.
func newSkinned(topo *Topology, pos, normals []vec3.T, inf [][]mh.Influence) *skinned {
	if normals == nil {
		normals = topo.normals(pos)
	}
	return &skinned{topo: topo, pos: pos, normal: normals, inf: inf}
}

// pose skins the positions and normals by the bone transforms xf. A
// normal turns with the blended linear part.
func (s *skinned) pose(xf []mh.Affine) {
	if len(s.posed) != len(s.pos) {
		s.posed, s.posedN = make([]vec3.T, len(s.pos)), make([]vec3.T, len(s.pos))
	}
	for i, p := range s.pos {
		var t mh.Affine
		for _, in := range s.inf[i] {
			b, w := &xf[in.Bone], in.Weight
			for j := range t.R {
				t.R[j] += b.R[j] * w
			}
			t.T = vec3.AddVV(t.T, vec3.MulVS(b.T, w))
		}
		s.posed[i] = t.Apply(p)
		s.posedN[i] = vec3.Normalize(mat33.MulMV(t.R, s.normal[i]))
	}
}

// restVertices are the GPU vertices at rest, for figurerender.SetSkin.
func (s *skinned) restVertices() []byte {
	t := s.topo
	out := make([]byte, 0, len(t.Src)*fr.VertexStride)
	for gi, i := range t.Src {
		v, n := s.pos[i], s.normal[i]
		out = putFloats(out, v[0], v[1], v[2], n[0], n[1], n[2], float64(t.UVs[gi][0]), float64(t.UVs[gi][1]))
	}
	return out
}

// gpuInfluences are the GPU vertices' influences, for SetSkin.
func (s *skinned) gpuInfluences() []fr.Influence {
	out := make([]fr.Influence, len(s.topo.Src)*fr.MaxInfluences)
	for gi, i := range s.topo.Src {
		for k, in := range s.inf[i] {
			out[gi*fr.MaxInfluences+k] = fr.Influence{Bone: uint32(in.Bone), Weight: float32(in.Weight)}
		}
	}
	return out
}

// normals are smooth area-weighted normals of the polygons at verts
// (Newell's method: the area vector of a polygon, planar or not).
func (t *Topology) normals(verts []vec3.T) []vec3.T {
	normals := make([]vec3.T, len(verts))
	for _, f := range t.Polys {
		var n vec3.T
		for k, i := range f {
			a, b := verts[i], verts[f[(k+1)%len(f)]]
			n = vec3.AddVV(n, vec3.CProd(a, b))
		}
		for _, i := range f {
			normals[i] = vec3.AddVV(normals[i], n)
		}
	}
	for i := range normals {
		normals[i] = vec3.Normalize(normals[i])
	}
	return normals
}

// blend merges influence lists, each scaled by its weight, into one
// normalized list of the strongest, at most fr.MaxInfluences. With none,
// it is fallback's, all of it.
func blend(lists [][]mh.Influence, weights []float64, fallback int) []mh.Influence {
	var out []mh.Influence
	for k, l := range lists {
		w := weights[k]
		if w == 0 {
			continue
		}
		for _, in := range l {
			j := slices.IndexFunc(out, func(o mh.Influence) bool { return o.Bone == in.Bone })
			if j < 0 {
				out = append(out, mh.Influence{Bone: in.Bone})
				j = len(out) - 1
			}
			out[j].Weight += w * in.Weight
		}
	}
	// The strongest, as many as the GPU takes.
	slices.SortStableFunc(out, func(a, b mh.Influence) int {
		switch {
		case a.Weight > b.Weight:
			return -1
		case a.Weight < b.Weight:
			return 1
		}
		return 0
	})
	out = out[:min(len(out), fr.MaxInfluences)]
	var sum float64
	for _, in := range out {
		sum += in.Weight
	}
	if sum <= 1e-9 {
		return []mh.Influence{{Bone: int32(fallback), Weight: 1}}
	}
	for j := range out {
		out[j].Weight /= sum
	}
	return out
}

// proxyInfluences are a proxy's vertices' bone influences: the blend of
// its reference vertices' (as mh.Proxy.FitPosed skins them).
func proxyInfluences(sk *mh.Skeleton, p *mh.Proxy, root int) [][]mh.Influence {
	w := sk.Weights
	out := make([][]mh.Influence, len(p.Ref))
	for i, r := range p.Ref {
		out[i] = blend([][]mh.Influence{w[r[0]], w[r[1]], w[r[2]]}, p.Weight[i][:], root)
	}
	return out
}
