package clothing

// Guides are authoring aids placed against the body in 3D: the editor
// draws where they cut the skin on the UV map, to draw pieces against. A
// collar sits where a plane through the neck meets the skin, a bracelet
// where one cuts the wrist. Conform and dressing ignore them.

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/vec3"
)

// GuidePlane is the plane guide kind, the only one so far.
const GuidePlane = "plane"

// Guide is a plane held to a bone: through the point T of the way from
// the bone's head to its tail, moved by Offset (meters, in the rest pose),
// facing Normal. Held to a bone, it follows changes of body shape.
type Guide struct {
	Kind   string     `json:"kind"`
	Bone   string     `json:"bone"`
	T      float64    `json:"t"`
	Offset [3]float64 `json:"offset"`
	Normal [3]float64 `json:"normal"`
	// Parallel locks guides together: those with the same nonzero
	// number share a normal (the editor keeps them so).
	Parallel int `json:"parallel,omitempty"`
}

func (g Guide) validate() error {
	if g.Kind != GuidePlane {
		return fmt.Errorf("unknown kind %q", g.Kind)
	}
	if g.Bone == "" {
		return errors.New("no bone")
	}
	for _, x := range append([]float64{g.T}, append(g.Offset[:], g.Normal[:]...)...) {
		if !finite(x) {
			return errors.New("non-finite value")
		}
	}
	if vec3.T(g.Normal).Norm() < 1e-9 {
		return errors.New("zero normal")
	}
	if g.Parallel < 0 {
		return errors.New("negative lock group")
	}
	return nil
}

// Bones are a body's rest-pose bones, which guides are held to.
type Bones struct {
	Names        []string
	Heads, Tails []vec3.T
}

// SkeletonBones returns the rest-pose bones of skeleton s with joints at
// joints; only the bones in use, if given.
func SkeletonBones(s *mh.Skeleton, joints []vec3.T, use []int) *Bones {
	if use == nil {
		for i := range s.Bones {
			use = append(use, i)
		}
	}
	b := &Bones{}
	for _, i := range use {
		bn := s.Bones[i]
		b.Names = append(b.Names, bn.Name)
		b.Heads = append(b.Heads, joints[bn.HeadJoint])
		b.Tails = append(b.Tails, joints[bn.TailJoint])
	}
	return b
}

// guideBones are the bone name prefixes guides are held to: the body's
// large bones, not the face rig, fingers or toes, which would be nearer
// the skin of the neck or the wrist than the bone that matters there.
var guideBones = []string{"clavicle", "foot", "head", "lowerarm", "lowerleg", "neck", "pelvis", "root", "shoulder", "spine", "upperarm", "upperleg", "wrist"}

// BodyBones returns the rest-pose bones guides are held to, of skeleton
// s with joints at joints.
func BodyBones(s *mh.Skeleton, joints []vec3.T) *Bones {
	var use []int
	for i, b := range s.Bones {
		if slices.ContainsFunc(guideBones, func(p string) bool { return strings.HasPrefix(b.Name, p) }) {
			use = append(use, i)
		}
	}
	return SkeletonBones(s, joints, use)
}

// Index is the bone named name, or -1.
func (b *Bones) Index(name string) int { return slices.Index(b.Names, name) }

func (b *Bones) at(i int, t float64) vec3.T {
	return vec3.AddVV(b.Heads[i], vec3.MulVS(vec3.SubVV(b.Tails[i], b.Heads[i]), t))
}

// Nearest is the bone nearest p, and how far along it p is closest.
func (b *Bones) Nearest(p vec3.T) (int, float64) {
	best, bt, bd := -1, 0.0, math.Inf(1)
	for i := range b.Names {
		d := vec3.SubVV(b.Tails[i], b.Heads[i])
		t := 0.0
		if l := vec3.IProd(d, d); l > 0 {
			t = min(max(vec3.IProd(vec3.SubVV(p, b.Heads[i]), d)/l, 0), 1)
		}
		if dd := vec3.SubVV(p, b.at(i, t)).Norm(); dd < bd {
			best, bt, bd = i, t, dd
		}
	}
	return best, bt
}

// Across returns a guide through p across the nearest bone (facing along
// it).
func (b *Bones) Across(p vec3.T) (Guide, bool) {
	i, t := b.Nearest(p)
	if i < 0 {
		return Guide{}, false
	}
	n := vec3.SubVV(b.Tails[i], b.Heads[i])
	if n.Norm() < 1e-9 {
		return Guide{}, false
	}
	return Guide{Kind: GuidePlane, Bone: b.Names[i], T: t, Offset: vec3.SubVV(p, b.at(i, t)), Normal: vec3.Normalize(n)}, true
}

// Plane returns the guide's centre and unit normal on these bones.
func (g Guide) Plane(b *Bones) (c, n vec3.T, ok bool) {
	i := b.Index(g.Bone)
	if i < 0 {
		return vec3.T{}, vec3.T{}, false
	}
	return vec3.AddVV(b.at(i, g.T), g.Offset), vec3.Normalize(vec3.T(g.Normal)), true
}

// Moved returns the guide with its plane through c facing n, on the same
// bone.
func (g Guide) Moved(b *Bones, c, n vec3.T) Guide {
	if i := b.Index(g.Bone); i >= 0 {
		g.Offset = vec3.SubVV(c, b.at(i, g.T))
	}
	g.Normal = vec3.Normalize(n)
	return g
}

// Mirrored returns the guide reflected across x = 0, held to the mirror
// bone (.L and .R swapped) if there is one, and in no lock group.
func (g Guide) Mirrored(b *Bones) (Guide, bool) {
	c, n, ok := g.Plane(b)
	if !ok {
		return Guide{}, false
	}
	c[0], n[0] = -c[0], -n[0]
	m := g
	m.Parallel = 0
	switch {
	case strings.HasSuffix(g.Bone, ".L"):
		m.Bone = strings.TrimSuffix(g.Bone, ".L") + ".R"
	case strings.HasSuffix(g.Bone, ".R"):
		m.Bone = strings.TrimSuffix(g.Bone, ".R") + ".L"
	}
	if b.Index(m.Bone) < 0 {
		m.Bone = g.Bone
	}
	return m.Moved(b, c, n), true
}

// SurfacePoint is a point on the skin: barycentrics in a surface
// triangle.
type SurfacePoint struct {
	Tri  int32
	Bary [3]float64
}

// GuideCurve is one piece of a guide's cut on the UV map: a polyline on
// one island, running from island border to island border, or a loop.
type GuideCurve struct {
	Pts    []SurfacePoint
	UV     [][2]float64
	Closed bool
	// Ends are the island border edges (UV index pairs) the ends lie on,
	// for an open curve.
	Ends [2][2]int32
	// Length is the curve's length on the body, in meters.
	Length float64
}

// cutEnd is one end of a cut segment: where the plane crosses a triangle
// edge.
type cutEnd struct {
	uvKey, vKey [2]int32
	pt          SurfacePoint
	uv          [2]float64
	p           vec3.T
}

// CutPlane cuts the skin, with vertices verts, by the plane through c
// facing n, and returns the cut nearest c (the plane can cut the body in
// several places: an arm as well as the waist) as curves on the UV map.
func (s *Surface) CutPlane(verts []vec3.T, c, n vec3.T) []GuideCurve {
	n = vec3.Normalize(n)
	d := make([]float64, len(verts))
	for i, p := range verts {
		d[i] = vec3.IProd(vec3.SubVV(p, c), n)
	}
	var segs [][2]cutEnd
	for ti, t := range s.Tris {
		u := s.TriUVs[ti]
		var ends []cutEnd
		for k := range 3 {
			a, b := t[k], t[(k+1)%3]
			// A vertex on the plane counts as in front of it.
			if (d[a] >= 0) == (d[b] >= 0) {
				continue
			}
			w := d[a] / (d[a] - d[b])
			var bary [3]float64
			bary[k], bary[(k+1)%3] = 1-w, w
			ua, ub := s.UVs[u[k]], s.UVs[u[(k+1)%3]]
			ends = append(ends, cutEnd{
				uvKey: edgeKey(u[k], u[(k+1)%3]),
				vKey:  edgeKey(a, b),
				pt:    SurfacePoint{int32(ti), bary},
				uv:    lerp2(ua, ub, w),
				p:     vec3.AddVV(vec3.MulVS(verts[a], 1-w), vec3.MulVS(verts[b], w)),
			})
		}
		if len(ends) == 2 {
			segs = append(segs, [2]cutEnd{ends[0], ends[1]})
		}
	}
	if len(segs) == 0 {
		return nil
	}
	// The connected cuts on the body, joined through shared edges: keep
	// the one nearest c.
	parent := make([]int, len(segs))
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	byV := map[[2]int32]int{}
	for i, sg := range segs {
		for _, e := range sg {
			if j, ok := byV[e.vKey]; ok {
				parent[find(i)] = find(j)
			} else {
				byV[e.vKey] = i
			}
		}
	}
	best, bd := -1, math.Inf(1)
	for i, sg := range segs {
		for _, e := range sg {
			if dd := vec3.SubVV(e.p, c).Norm(); dd < bd {
				best, bd = find(i), dd
			}
		}
	}
	var keep [][2]cutEnd
	for i, sg := range segs {
		if find(i) == best {
			keep = append(keep, sg)
		}
	}
	return chainCut(keep)
}

// chainCut joins segments sharing a UV edge into curves.
func chainCut(segs [][2]cutEnd) []GuideCurve {
	byUV := map[[2]int32][]int{}
	for i, sg := range segs {
		for _, e := range sg {
			byUV[e.uvKey] = append(byUV[e.uvKey], i)
		}
	}
	used := make([]bool, len(segs))
	// walk follows the curve from segment i, entering it at end k.
	walk := func(i, k int) GuideCurve {
		var cv GuideCurve
		start := segs[i][k]
		cv.Ends[0] = start.uvKey
		cv.Pts, cv.UV = append(cv.Pts, start.pt), append(cv.UV, start.uv)
		prev := start.p
		for {
			used[i] = true
			e := segs[i][1-k]
			cv.Length += vec3.SubVV(e.p, prev).Norm()
			prev = e.p
			if e.uvKey == start.uvKey {
				cv.Closed = true
				return cv
			}
			cv.Pts, cv.UV = append(cv.Pts, e.pt), append(cv.UV, e.uv)
			next := -1
			for _, j := range byUV[e.uvKey] {
				if !used[j] {
					next = j
				}
			}
			if next < 0 {
				cv.Ends[1] = e.uvKey
				return cv
			}
			i = next
			k = 0
			if segs[i][1].uvKey == e.uvKey {
				k = 1
			}
		}
	}
	var out []GuideCurve
	// Open curves first, from their ends; then loops.
	for _, open := range []bool{true, false} {
		for i, sg := range segs {
			if used[i] {
				continue
			}
			for k, e := range sg {
				if used[i] || open && len(byUV[e.uvKey]) != 1 {
					continue
				}
				out = append(out, walk(i, k))
			}
		}
	}
	slices.SortStableFunc(out, func(a, b GuideCurve) int { return cmp.Compare(b.Length, a.Length) })
	return out
}
