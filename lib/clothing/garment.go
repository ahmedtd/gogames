package clothing

import (
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/vec3"
)

// Fit places the garment on surface vertices skin (from Surface.Fit).
func (g *Garment) Fit(skin []vec3.T) []vec3.T {
	out := make([]vec3.T, len(g.Embed))
	for i, e := range g.Embed {
		out[i] = vec3.AddVV(vec3.AddVV(vec3.MulVS(skin[e.Verts[0]], e.W[0]), vec3.MulVS(skin[e.Verts[1]], e.W[1])), vec3.MulVS(skin[e.Verts[2]], e.W[2]))
	}
	return out
}

// FitPosed places the garment on the rest-pose surface vertices skin,
// then poses it by the bone transforms xf, each vertex with its blended
// bone weights.
func (g *Garment) FitPosed(skin []vec3.T, xf []mh.Affine) []vec3.T {
	return g.pose(g.Fit(skin), xf)
}

// pose skins rest-pose garment vertices by the bone transforms xf, in
// place.
func (g *Garment) pose(out []vec3.T, xf []mh.Affine) []vec3.T {
	for i, p := range out {
		var q vec3.T
		for _, in := range g.Influences[i] {
			q = vec3.AddVV(q, vec3.MulVS(xf[in.Bone].Apply(p), in.Weight))
		}
		if len(g.Influences[i]) > 0 {
			out[i] = q
		}
	}
	return out
}

// Normals returns area-weighted vertex normals of the garment at verts.
func (g *Garment) Normals(verts []vec3.T) []vec3.T {
	n := make([]vec3.T, len(verts))
	for _, t := range g.Tris {
		a, b, c := verts[t[0]], verts[t[1]], verts[t[2]]
		fn := vec3.CProd(vec3.SubVV(b, a), vec3.SubVV(c, a))
		for _, v := range t {
			n[v] = vec3.AddVV(n[v], fn)
		}
	}
	for i := range n {
		n[i] = vec3.Normalize(n[i])
	}
	return n
}

// Lift moves verts out along the garment's normals by d meters, in place,
// so the garment draws over the skin it lies on.
func (g *Garment) Lift(verts []vec3.T, d float64) {
	for i, n := range g.Normals(verts) {
		verts[i] = vec3.AddVV(verts[i], vec3.MulVS(n, d))
	}
}
