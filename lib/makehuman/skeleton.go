package makehuman

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// Bone is one bone of the default skeleton.
type Bone struct {
	Name   string
	Parent int // -1 for the root
	// HeadJoint and TailJoint index Skeleton.Joints.
	HeadJoint, TailJoint int
}

// Joint is a skeleton joint, located at the mean of some base mesh vertices
// (a helper cube, or a single skin vertex).
type Joint struct {
	Name  string
	Verts []int32
}

// Influence is one bone's skin weight on a vertex.
type Influence struct {
	Bone   int32
	Weight float64
}

// Skeleton is the default MakeHuman rig with its skin weights.
type Skeleton struct {
	// Bones are ordered parents first.
	Bones  []Bone
	Joints []Joint
	// Weights[v] are the influences on base vertex v, summing to 1 (empty
	// for vertices no bone influences).
	Weights [][]Influence
	byName  map[string]int
}

// LoadSkeleton reads rigs/default.mhskel and rigs/default_weights.mhw.
// nverts is the base mesh vertex count.
func LoadSkeleton(dataDir string, nverts int) (*Skeleton, error) {
	var skel struct {
		Bones map[string]struct {
			Head, Tail, Parent string
		} `json:"bones"`
		Joints map[string][]int32 `json:"joints"`
	}
	if err := readJSON(filepath.Join(dataDir, "rigs", "default.mhskel"), &skel); err != nil {
		return nil, err
	}
	var wf struct {
		Weights map[string][][2]float64 `json:"weights"`
	}
	if err := readJSON(filepath.Join(dataDir, "rigs", "default_weights.mhw"), &wf); err != nil {
		return nil, err
	}

	s := &Skeleton{byName: map[string]int{}}
	jointIdx := map[string]int{}
	jointNames := make([]string, 0, len(skel.Joints))
	for n := range skel.Joints {
		jointNames = append(jointNames, n)
	}
	sort.Strings(jointNames)
	for _, n := range jointNames {
		jointIdx[n] = len(s.Joints)
		s.Joints = append(s.Joints, Joint{Name: n, Verts: skel.Joints[n]})
	}

	// Order bones parents first; ties broken by name for determinism.
	names := make([]string, 0, len(skel.Bones))
	for n := range skel.Bones {
		names = append(names, n)
	}
	sort.Strings(names)
	placed := map[string]bool{}
	for len(placed) < len(names) {
		progress := false
		for _, n := range names {
			b := skel.Bones[n]
			if placed[n] || (b.Parent != "" && !placed[b.Parent]) {
				continue
			}
			hj, ok1 := jointIdx[b.Head]
			tj, ok2 := jointIdx[b.Tail]
			if !ok1 || !ok2 {
				return nil, fmt.Errorf("bone %s: unknown joint", n)
			}
			parent := -1
			if b.Parent != "" {
				parent = s.byName[b.Parent]
			}
			s.byName[n] = len(s.Bones)
			s.Bones = append(s.Bones, Bone{Name: n, Parent: parent, HeadJoint: hj, TailJoint: tj})
			placed[n] = true
			progress = true
		}
		if !progress {
			return nil, fmt.Errorf("skeleton: bone parents form a cycle or name missing bones")
		}
	}

	s.Weights = make([][]Influence, nverts)
	for bn, ws := range wf.Weights {
		bi, ok := s.byName[bn]
		if !ok {
			return nil, fmt.Errorf("weights for unknown bone %s", bn)
		}
		for _, p := range ws {
			v := int(p[0])
			if v < 0 || v >= nverts {
				return nil, fmt.Errorf("weight for bone %s on vertex %d out of range", bn, v)
			}
			s.Weights[v] = append(s.Weights[v], Influence{Bone: int32(bi), Weight: p[1]})
		}
	}
	// The file's bones come from a map, in no order: sorted, the same
	// body skins the same, bit for bit.
	for _, ws := range s.Weights {
		slices.SortFunc(ws, func(a, b Influence) int { return int(a.Bone) - int(b.Bone) })
	}
	for v, ws := range s.Weights {
		var sum float64
		for _, w := range ws {
			sum += w.Weight
		}
		for k := range ws {
			s.Weights[v][k].Weight /= sum
		}
		sort.Slice(ws, func(a, b int) bool { return ws[a].Bone < ws[b].Bone })
	}
	return s, nil
}

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// Bone returns the index of the named bone, or -1.
func (s *Skeleton) Bone(name string) int {
	if i, ok := s.byName[name]; ok {
		return i
	}
	return -1
}

// JointPositions locates every joint on the given (morphed, unposed) vertices.
func (s *Skeleton) JointPositions(verts []vec3.T) []vec3.T {
	out := make([]vec3.T, len(s.Joints))
	for i, j := range s.Joints {
		var c vec3.T
		for _, v := range j.Verts {
			c = vec3.AddVV(c, verts[v])
		}
		out[i] = vec3.MulVS(c, 1/float64(len(j.Verts)))
	}
	return out
}

// Pose holds per-bone rotations, each about the bone's head and expressed in
// the rest-pose (world) axes. Bones not in the map are not rotated relative
// to their parent.
type Pose map[int]mat33.T

// Solve returns each bone's world transform from the rest pose, given the
// joint positions of the morphed rest mesh.
func (s *Skeleton) Solve(joints []vec3.T, pose Pose) []Affine {
	g := make([]Affine, len(s.Bones))
	for i, b := range s.Bones {
		local := IdentityAffine()
		if r, ok := pose[i]; ok {
			local = RotateAbout(r, joints[b.HeadJoint])
		}
		if b.Parent >= 0 {
			g[i] = local.Then(g[b.Parent])
		} else {
			g[i] = local
		}
	}
	return g
}

// SkinVertex returns rest vertex v (at position p) posed by the bone
// transforms.
func (s *Skeleton) SkinVertex(v int, p vec3.T, g []Affine) vec3.T {
	ws := s.Weights[v]
	if len(ws) == 0 {
		return p
	}
	var out vec3.T
	for _, w := range ws {
		out = vec3.AddVV(out, vec3.MulVS(g[w.Bone].Apply(p), w.Weight))
	}
	return out
}

// Descendants reports, per bone, whether it is root or below it.
func (s *Skeleton) Descendants(root int) []bool {
	out := make([]bool, len(s.Bones))
	for i, b := range s.Bones {
		out[i] = i == root || (b.Parent >= 0 && out[b.Parent])
	}
	return out
}

// Skin applies linear blend skinning to verts[:n] with the bone transforms.
// It returns the posed positions and, per vertex, the blended linear part
// (the Jacobian of the posed position with respect to the rest position).
func (s *Skeleton) Skin(verts []vec3.T, n int, g []Affine, out []vec3.T, lin []mat33.T) {
	for v := 0; v < n; v++ {
		ws := s.Weights[v]
		if len(ws) == 0 {
			out[v] = verts[v]
			if lin != nil {
				lin[v] = mat33.Identity()
			}
			continue
		}
		var p vec3.T
		var m mat33.T
		for _, w := range ws {
			t := g[w.Bone]
			p = vec3.AddVV(p, vec3.MulVS(t.Apply(verts[v]), w.Weight))
			for k := range m {
				m[k] += t.R[k] * w.Weight
			}
		}
		out[v] = p
		if lin != nil {
			lin[v] = m
		}
	}
}
