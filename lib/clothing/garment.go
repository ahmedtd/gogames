package clothing

import (
	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// Fit places the garment on surface vertices skin (from Surface.Fit).
func (g *Garment) Fit(skin []mh.V3) []mh.V3 {
	out := make([]mh.V3, len(g.Embed))
	for i, e := range g.Embed {
		out[i] = skin[e.Verts[0]].Scale(e.W[0]).Add(skin[e.Verts[1]].Scale(e.W[1])).Add(skin[e.Verts[2]].Scale(e.W[2]))
	}
	return out
}

// FitPosed places the garment on the rest-pose surface vertices skin,
// then poses it by the bone transforms xf, each vertex with its blended
// bone weights.
func (g *Garment) FitPosed(skin []mh.V3, xf []mh.Affine) []mh.V3 {
	return g.pose(g.Fit(skin), xf)
}

// pose skins rest-pose garment vertices by the bone transforms xf, in
// place.
func (g *Garment) pose(out []mh.V3, xf []mh.Affine) []mh.V3 {
	for i, p := range out {
		var q mh.V3
		for _, in := range g.Influences[i] {
			q = q.Add(xf[in.Bone].Apply(p).Scale(in.Weight))
		}
		if len(g.Influences[i]) > 0 {
			out[i] = q
		}
	}
	return out
}

// Normals returns area-weighted vertex normals of the garment at verts.
func (g *Garment) Normals(verts []mh.V3) []mh.V3 {
	n := make([]mh.V3, len(verts))
	for _, t := range g.Tris {
		a, b, c := verts[t[0]], verts[t[1]], verts[t[2]]
		fn := b.Sub(a).Cross(c.Sub(a))
		for _, v := range t {
			n[v] = n[v].Add(fn)
		}
	}
	for i := range n {
		n[i] = n[i].Normalize()
	}
	return n
}

// Lift moves verts out along the garment's normals by d meters, in place,
// so the garment draws over the skin it lies on.
func (g *Garment) Lift(verts []mh.V3, d float64) {
	for i, n := range g.Normals(verts) {
		verts[i] = verts[i].Add(n.Scale(d))
	}
}
