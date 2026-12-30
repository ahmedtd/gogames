package figure

import (
	"encoding/binary"
	"math"
	"slices"

	fr "github.com/ahmedtd/gogames/lib/figurerender"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/vec3"
)

// Topology says how to turn a mesh's vertex positions into GPU vertices.
// GPU vertices are split where UVs differ (texture seams), so each one
// names the position it takes and its own UV.
type Topology struct {
	Polys   [][]int32 // position indices, for normals
	Src     []int32   // GPU vertex -> position index
	UVs     [][2]float32
	Indices []uint32 // triangles over GPU vertices
}

// BodyTopology draws the base skin with its UVs.
func BodyTopology(model *mh.Model) *Topology {
	faces := make([][]int32, len(model.BodyQuads))
	faceUVs := make([][]int32, len(model.BodyQuads))
	for i := range model.BodyQuads {
		faces[i] = model.BodyQuads[i][:]
		faceUVs[i] = model.BodyQuadUVs[i][:]
	}
	return UVTopology(faces, faceUVs, model.Base.UVs)
}

// ProxyTopology draws a proxy mesh with its UVs.
func ProxyTopology(p *mh.Proxy) *Topology {
	return UVTopology(p.Faces, p.FaceUVs, p.UVs)
}

// UVTopology makes one GPU vertex per distinct (position, UV) pair, and
// fans the polygons into triangles. OBJ UVs have v up; textures have v
// down.
func UVTopology(faces, faceUVs [][]int32, uvs [][2]float64) *Topology {
	t := &Topology{Polys: faces}
	ids := map[[2]int32]uint32{}
	vertex := func(v, uv int32) uint32 {
		k := [2]int32{v, uv}
		if id, ok := ids[k]; ok {
			return id
		}
		id := uint32(len(t.Src))
		ids[k] = id
		t.Src = append(t.Src, v)
		var c [2]float32
		if uv >= 0 && int(uv) < len(uvs) {
			c = [2]float32{float32(uvs[uv][0]), float32(1 - uvs[uv][1])}
		}
		t.UVs = append(t.UVs, c)
		return id
	}
	for fi, f := range faces {
		fu := faceUVs[fi]
		for k := 1; k+1 < len(f); k++ {
			for _, c := range [3]int{0, k, k + 1} {
				t.Indices = append(t.Indices, vertex(f[c], fu[c]))
			}
		}
	}
	return t
}

// Pack shifts positions down by ground, computes smooth area-weighted
// normals, and interleaves position, normal and UV as float32.
func (t *Topology) Pack(verts []vec3.T, ground float64) []byte {
	return t.PackInto(nil, verts, ground)
}

// PackInto is Pack, reusing out's storage.
func (t *Topology) PackInto(out []byte, verts []vec3.T, ground float64) []byte {
	normals := make([]vec3.T, len(verts))
	for _, f := range t.Polys {
		// Newell's method: the area vector of a polygon, planar or not.
		var n vec3.T
		for k, i := range f {
			a, b := verts[i], verts[f[(k+1)%len(f)]]
			n = vec3.AddVV(n, vec3.CProd(a, b))
		}
		for _, i := range f {
			normals[i] = vec3.AddVV(normals[i], n)
		}
	}
	out = slices.Grow(out[:0], len(t.Src)*fr.VertexStride)
	for gi, i := range t.Src {
		v, n := verts[i], vec3.Normalize(normals[i])
		out = putFloats(out, v[0], v[1]-ground, v[2], n[0], n[1], n[2], float64(t.UVs[gi][0]), float64(t.UVs[gi][1]))
	}
	return out
}

func putFloats(out []byte, xs ...float64) []byte {
	for _, x := range xs {
		out = binary.LittleEndian.AppendUint32(out, math.Float32bits(float32(x)))
	}
	return out
}
