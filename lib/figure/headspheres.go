package figure

import (
	"math"
	"slices"
	"strings"

	"github.com/ahmedtd/gogames/lib/hairstyle"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/gogames/lib/physics"
	"github.com/ahmedtd/gogames/lib/ragdoll"
	"github.com/ahmedtd/vmath/vec3"
)

// Fitting the head's spheres: candidates headGrid apart inside the head
// and neck, each as big as fits inside the skin; then up to headSpheres
// of them, greedily, each covering the most skin not yet covered (within
// headCover of its surface; the scalp, above the head's middle, counts
// headScalp times), till one would cover under headEnough of it.
const (
	headGrid    = 0.012
	headMinR    = 0.015
	headCover   = 0.006
	headSpheres = 24
	headEnough  = 0.002
	headScalp   = 4
	// headCell is the cell of the hash finding the nearest vertex.
	headCell = 0.03
)

// HeadSpheres fits spheres inside the skin of the head and neck of the
// rest body (its base mesh's vertices), each moving with the head or a
// neck bone: hair collides with them in place of the ragdoll's head
// capsule, which stands well off the scalp, so hair lies on the head.
func HeadSpheres(m *mh.Model, rest []vec3.T) []SoftSphere {
	sk := m.Skeleton
	head := sk.Bone("head")
	if head < 0 {
		return nil
	}
	// The bones: the head and those under it (as the head), and the neck.
	owner := make([]int, len(sk.Bones))
	for b := range sk.Bones {
		owner[b] = -1
		if strings.HasPrefix(sk.Bones[b].Name, "neck") {
			owner[b] = b
		}
		for p := b; p >= 0; p = sk.Bones[p].Parent {
			if p == head {
				owner[b] = head
				break
			}
		}
	}
	n := min(m.BodyVerts, len(sk.Weights), len(rest))
	normals := make([]vec3.T, n)
	for _, q := range m.BodyQuads {
		a, b, c, d := rest[q[0]], rest[q[1]], rest[q[2]], rest[q[3]]
		nn := vec3.CProd(vec3.SubVV(c, a), vec3.SubVV(d, b))
		for _, v := range q {
			if int(v) < n {
				normals[v] = vec3.AddVV(normals[v], nn)
			}
		}
	}
	var skin []int32 // the head's and neck's
	bone := make([]int, n)
	lo, hi := vec3.T{math.Inf(1), math.Inf(1), math.Inf(1)}, vec3.T{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	for v := range n {
		bone[v] = -1
		best := 0.0
		for _, w := range sk.Weights[v] {
			if w.Weight > best {
				best, bone[v] = w.Weight, owner[w.Bone]
			}
		}
		if bone[v] < 0 {
			continue
		}
		skin = append(skin, int32(v))
		for k := range 3 {
			lo[k], hi[k] = min(lo[k], rest[v][k]), max(hi[k], rest[v][k])
		}
	}
	if len(skin) == 0 {
		return nil
	}
	// The skin near them bounds the spheres too (the shoulders the
	// neck's).
	var near []int32
	for v := range n {
		p := rest[v]
		if p[0] > lo[0]-0.05 && p[0] < hi[0]+0.05 && p[1] > lo[1]-0.05 && p[1] < hi[1]+0.05 && p[2] > lo[2]-0.05 && p[2] < hi[2]+0.05 {
			near = append(near, int32(v))
		}
	}
	// The near vertices by cell, for the nearest.
	cellOf := func(p vec3.T) [3]int32 {
		return [3]int32{int32(math.Floor(p[0] / headCell)), int32(math.Floor(p[1] / headCell)), int32(math.Floor(p[2] / headCell))}
	}
	cells := map[[3]int32][]int32{}
	for _, v := range near {
		k := cellOf(rest[v])
		cells[k] = append(cells[k], v)
	}
	nearest := func(c vec3.T) (int32, float64) {
		k := cellOf(c)
		nv, nd := int32(-1), math.Inf(1)
		for ring := int32(0); ring < 6; ring++ {
			for dx := -ring; dx <= ring; dx++ {
				for dy := -ring; dy <= ring; dy++ {
					for dz := -ring; dz <= ring; dz++ {
						if max(abs32(dx), abs32(dy), abs32(dz)) != ring {
							continue
						}
						for _, v := range cells[[3]int32{k[0] + dx, k[1] + dy, k[2] + dz}] {
							if d := vec3.SubVV(rest[v], c); vec3.IProd(d, d) < nd {
								nv, nd = v, vec3.IProd(d, d)
							}
						}
					}
				}
			}
			// Past this ring, all are further than ring cells.
			if nv >= 0 && math.Sqrt(nd) <= float64(ring)*headCell {
				break
			}
		}
		return nv, nd
	}
	type cand struct {
		c      vec3.T
		r      float64
		bone   int
		covers []int32 // indices into skin
	}
	var cands []cand
	for x := lo[0]; x <= hi[0]; x += headGrid {
		for y := lo[1]; y <= hi[1]; y += headGrid {
			for z := lo[2]; z <= hi[2]; z += headGrid {
				c := vec3.T{x, y, z}
				nv, nd := nearest(c)
				// Inside: behind the nearest vertex's surface.
				if nv < 0 || vec3.IProd(vec3.SubVV(c, rest[nv]), normals[nv]) >= 0 || bone[nv] < 0 {
					continue
				}
				if r := math.Sqrt(nd); r >= headMinR {
					cands = append(cands, cand{c: c, r: r, bone: bone[nv]})
				}
			}
		}
	}
	for ci := range cands {
		cd := &cands[ci]
		reach := cd.r + headCover
		for si, v := range skin {
			if d := vec3.SubVV(rest[v], cd.c); vec3.IProd(d, d) <= reach*reach {
				cd.covers = append(cd.covers, int32(si))
			}
		}
	}
	// The scalp counts more: hair lies there.
	weight := make([]int, len(skin))
	total := 0
	midY := (lo[1] + hi[1]) / 2
	for si, v := range skin {
		weight[si] = 1
		if bone[v] == head && rest[v][1] > midY {
			weight[si] = headScalp
		}
		total += weight[si]
	}
	covered := make([]bool, len(skin))
	var out []SoftSphere
	for len(out) < headSpheres {
		best, bn := -1, 0
		for ci, cd := range cands {
			k := 0
			for _, si := range cd.covers {
				if !covered[si] {
					k += weight[si]
				}
			}
			if k > bn {
				best, bn = ci, k
			}
		}
		if best < 0 || float64(bn) < headEnough*float64(total) {
			break
		}
		cd := cands[best]
		for _, si := range cd.covers {
			covered[si] = true
		}
		out = append(out, SoftSphere{Bone: cd.bone, Center: cd.c, Radius: cd.r})
		cands = slices.Delete(cands, best, best+1)
	}
	return out
}

// HairColliders are what grown hair collides with on a body posed by xf:
// its ragdoll's capsules but the head's, spheres round its soft tissue,
// the head's spheres (HeadSpheres), and planes.
func HairColliders(rd *ragdoll.Ragdoll, soft, head []SoftSphere, xf []mh.Affine, planes []physics.Plane) hairstyle.Colliders {
	var col hairstyle.Colliders
	for i, c := range rd.Capsules(xf) {
		if rd.Parts[i].Name == "head" {
			continue
		}
		col.Capsules = append(col.Capsules, hairstyle.Capsule{A: c.P0, B: c.P1, R: c.Radius})
	}
	for _, sps := range [][]SoftSphere{soft, head} {
		for _, sp := range sps {
			p := xf[sp.Bone].Apply(sp.Center)
			col.Capsules = append(col.Capsules, hairstyle.Capsule{A: p, B: p, R: sp.Radius})
		}
	}
	for _, pl := range planes {
		col.Planes = append(col.Planes, hairstyle.Plane{N: pl.Normal, D: pl.Offset})
	}
	return col
}

func abs32(x int32) int32 {
	if x < 0 {
		return -x
	}
	return x
}
