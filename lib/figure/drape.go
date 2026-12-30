package figure

import (
	"slices"

	"github.com/ahmedtd/gogames/lib/clothing"
	fr "github.com/ahmedtd/gogames/lib/figurerender"
	"github.com/ahmedtd/vmath/vec3"
)

// drapeInner is how far inside its outer face a drape's inner face is
// drawn, in meters: drapes are seen from inside when they hang.
const drapeInner = 0.0006

// DrapeIndices are a drape's triangles in material m, over the vertices
// DrapeVertices packs: its outer faces, then its inner faces wound the
// other way.
func DrapeIndices(r *clothing.DrapeRig, m uint16) []uint32 {
	n := uint32(len(r.Fine.Grid))
	var idx []uint32
	for fi, f := range r.Fine.Faces {
		if r.Fine.Mats[fi] == m {
			idx = append(idx, uint32(f[0]), uint32(f[1]), uint32(f[2]))
		}
	}
	for fi, f := range r.Fine.Faces {
		if r.Fine.Mats[fi] == m {
			idx = append(idx, n+uint32(f[0]), n+uint32(f[2]), n+uint32(f[1]))
		}
	}
	return idx
}

// DrapeVertices packs a drape's fine mesh (DrapeRig.FineVerts and
// FineNormals), shifted down by ground, reusing out's storage: its outer
// face, then its inner face a little inside, facing in. UVs are its
// panel's, at body UV's scale.
func DrapeVertices(out []byte, r *clothing.DrapeRig, fine, normals []vec3.T, ground float64) []byte {
	out = slices.Grow(out[:0], 2*len(fine)*fr.VertexStride)
	uvs := r.Fine.UVs
	for side := range 2 {
		for i, p := range fine {
			n := normals[i]
			if side == 1 {
				p, n = vec3.SubVV(p, vec3.MulVS(n, drapeInner)), vec3.MulVS(n, -1)
			}
			out = putFloats(out, p[0], p[1]-ground, p[2], n[0], n[1], n[2], uvs[i][0]*clothing.UVPerMeter, -uvs[i][1]*clothing.UVPerMeter)
		}
	}
	return out
}
