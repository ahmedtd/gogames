package main

import (
	"encoding/binary"
	"io/fs"
	"maps"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// vertexStride is the size of one GPU vertex: position, normal and UV,
// as float32.
const vertexStride = 32

// morphResult is one morphed body, ready to upload.
type morphResult struct {
	// skins holds the packed vertices of every skin choice: the base
	// skin, then each replacement skin. eyes is nil without eyes.
	skins [][]byte
	eyes  []byte
	// garments holds, per skin, the packed garment parts (see
	// wardrobe.pack), of wardrobe version garmentsVersion.
	garments        [][][]byte
	garmentsVersion int
	// posed holds every skin's vertices as drawn, less ground, for
	// picking on the body.
	posed  [][]mh.V3
	height float64
	// centerZ is the middle of the body's front-to-back extent in
	// centerBins slices of its height, bottom to top: the camera pivots
	// there.
	centerZ []float64
	// joints are the rest-pose joint positions, and ground the height
	// subtracted from every vertex: the bones are drawn from these.
	joints []mh.V3
	ground float64
	// rest is the rest-pose body (the base mesh's body vertices), for
	// fitting the ragdoll.
	rest []mh.V3
	// restSkins holds every skin's vertices in the rest pose (not less
	// ground), for cutting guides; restGen counts body shapes.
	restSkins [][]mh.V3
	restGen   int
	targets   int
	err       error
}

// morphRequest is a body to make: modifier values and a pose, or bone
// transforms (from the ragdoll) that replace the pose.
type morphRequest struct {
	vals mh.Values
	pose mh.Pose
	g    []mh.Affine
}

// morpher morphs the body on a worker goroutine so slider drags never
// stall the frame. Only the latest request matters: a new request replaces
// one not yet started.
type morpher struct {
	model *mh.Model
	mods  *mh.Modifiers
	eyes  *mh.Proxy   // or nil
	skins []*mh.Proxy // replacement skins
	wear  *wardrobe   // or nil
	req   chan morphRequest

	mu     sync.Mutex
	latest *morphResult

	// preload progress, for the info line.
	loaded, total atomic.Int64
}

func newMorpher(model *mh.Model, mods *mh.Modifiers, eyes *mh.Proxy, skins []*mh.Proxy, wear *wardrobe) *morpher {
	m := &morpher{model: model, mods: mods, eyes: eyes, skins: skins, wear: wear, req: make(chan morphRequest, 1)}
	go m.run()
	return m
}

func (m *morpher) request(v mh.Values, pose mh.Pose, g []mh.Affine) {
	r := morphRequest{vals: make(mh.Values, len(v)), pose: make(mh.Pose, len(pose)), g: slices.Clone(g)}
	for k, x := range v {
		r.vals[k] = x
	}
	for k, x := range pose {
		r.pose[k] = x
	}
	for {
		select {
		case m.req <- r:
			return
		default:
			select {
			case <-m.req:
			default:
			}
		}
	}
}

// take returns a result finished since the last call, or nil.
func (m *morpher) take() *morphResult {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.latest
	m.latest = nil
	return r
}

func (m *morpher) run() {
	body := bodyTopology(m.model)
	var eyes *topology
	if m.eyes != nil {
		eyes = proxyTopology(m.eyes)
	}
	var skinTopos []*topology
	for _, p := range m.skins {
		skinTopos = append(skinTopos, proxyTopology(p))
	}
	// The morphed rest body is kept: a pose change only re-skins it.
	var (
		lastW        map[string]float64
		rest, joints []mh.V3
		lo, hi       float64
		centerZ      []float64
		targets      int
		skel         = m.model.Skeleton
		posed        = make([]mh.V3, 0)
		restGen      int // counts body shapes, for the garments' relaxation
		restSkins    [][]mh.V3
	)
	for req := range m.req {
		r := &morphResult{}
		w := m.mods.Targets(req.vals)
		if rest == nil || !maps.Equal(w, lastW) {
			verts, err := m.model.Morph(w)
			if err != nil {
				r.err = err
				m.mu.Lock()
				m.latest = r
				m.mu.Unlock()
				continue
			}
			rest, lastW = verts, w
			restGen++
			lo, hi = math.Inf(1), math.Inf(-1)
			for _, p := range rest[:m.model.BodyVerts] {
				lo, hi = min(lo, p[1]), max(hi, p[1])
			}
			centerZ = depthCenters(rest[:m.model.BodyVerts], lo, hi)
			joints = skel.JointPositions(rest)
			restSkins = [][]mh.V3{rest[:m.model.BodyVerts]}
			for _, p := range m.skins {
				restSkins = append(restSkins, p.Fit(rest))
			}
			targets = 0
			for _, x := range w {
				if x != 0 {
					targets++
				}
			}
		}
		r.targets, r.height, r.centerZ, r.joints, r.ground = targets, hi-lo, centerZ, joints, lo
		r.rest = rest[:m.model.BodyVerts]
		r.restSkins, r.restGen = restSkins, restGen
		verts := rest
		fit := func(p *mh.Proxy) []mh.V3 { return p.Fit(rest) }
		var xf []mh.Affine // nil: the rest pose
		if req.g != nil || len(req.pose) > 0 {
			g := req.g
			if g == nil {
				g = skel.Solve(joints, req.pose)
			}
			xf = g
			posed = slices.Grow(posed[:0], m.model.BodyVerts)[:m.model.BodyVerts]
			skel.Skin(rest, m.model.BodyVerts, g, posed, nil)
			verts = posed
			fit = func(p *mh.Proxy) []mh.V3 { return p.FitPosed(rest, skel, g) }
		}
		// Every skin stands on the rest body's ground, so switching skins
		// or lifting a foot doesn't make the body jump.
		drawn := func(vs []mh.V3) []mh.V3 {
			out := make([]mh.V3, len(vs))
			for i, p := range vs {
				out[i] = mh.V3{p[0], p[1] - lo, p[2]}
			}
			return out
		}
		r.skins = append(r.skins, body.pack(verts[:m.model.BodyVerts], lo))
		r.posed = append(r.posed, drawn(verts[:m.model.BodyVerts]))
		for i, p := range m.skins {
			vs := fit(p)
			r.skins = append(r.skins, skinTopos[i].pack(vs, lo))
			r.posed = append(r.posed, drawn(vs))
		}
		if eyes != nil {
			r.eyes = eyes.pack(fit(m.eyes), lo)
		}
		if m.wear != nil {
			ver, packed := m.wear.pack(0, rest[:m.model.BodyVerts], restGen, xf, lo)
			r.garments, r.garmentsVersion = append(r.garments, packed), ver
			for i := range m.skins {
				v, packed := m.wear.pack(i+1, restSkins[i+1], restGen, xf, lo)
				if v != ver {
					ver = -1 // changed while packing: stale
				}
				r.garments = append(r.garments, packed)
			}
			r.garmentsVersion = ver
		}
		m.mu.Lock()
		m.latest = r
		m.mu.Unlock()
	}
}

const centerBins = 64

func depthCenters(skin []mh.V3, lo, hi float64) []float64 {
	zlo, zhi := make([]float64, centerBins), make([]float64, centerBins)
	for i := range zlo {
		zlo[i], zhi[i] = math.Inf(1), math.Inf(-1)
	}
	for _, p := range skin {
		b := min(int((p[1]-lo)/(hi-lo)*centerBins), centerBins-1)
		zlo[b], zhi[b] = min(zlo[b], p[2]), max(zhi[b], p[2])
	}
	out := make([]float64, centerBins)
	for i := range out {
		if zlo[i] <= zhi[i] {
			out[i] = (zlo[i] + zhi[i]) / 2
		} else if i > 0 {
			out[i] = out[i-1]
		}
	}
	return out
}

// preload parses every target in the background so the first drag of a
// slider doesn't wait on disk.
func (m *morpher) preload() {
	root := filepath.Join(m.model.DataDir, "targets")
	var rels []string
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".target") {
			rel, _ := filepath.Rel(root, p)
			rels = append(rels, filepath.ToSlash(rel))
		}
		return nil
	})
	m.total.Store(int64(len(rels)))
	for _, rel := range rels {
		m.model.Target(rel) // errors resurface when the target is used
		m.loaded.Add(1)
	}
}

// topology says how to turn a mesh's vertex positions into GPU vertices.
// GPU vertices are split where UVs differ (texture seams), so each one
// names the position it takes and its own UV.
type topology struct {
	polys   [][]int32 // position indices, for normals
	src     []int32   // GPU vertex -> position index
	uvs     [][2]float32
	indices []uint32 // triangles over GPU vertices
}

// bodyTopology draws the base skin with its UVs.
func bodyTopology(model *mh.Model) *topology {
	faces := make([][]int32, len(model.BodyQuads))
	faceUVs := make([][]int32, len(model.BodyQuads))
	for i := range model.BodyQuads {
		faces[i] = model.BodyQuads[i][:]
		faceUVs[i] = model.BodyQuadUVs[i][:]
	}
	return uvTopology(faces, faceUVs, model.Base.UVs)
}

// proxyTopology draws a proxy mesh with its UVs.
func proxyTopology(p *mh.Proxy) *topology {
	return uvTopology(p.Faces, p.FaceUVs, p.UVs)
}

// uvTopology makes one GPU vertex per distinct (position, UV) pair, and
// fans the polygons into triangles. OBJ UVs have v up; textures have v
// down.
func uvTopology(faces, faceUVs [][]int32, uvs [][2]float64) *topology {
	t := &topology{polys: faces}
	ids := map[[2]int32]uint32{}
	vertex := func(v, uv int32) uint32 {
		k := [2]int32{v, uv}
		if id, ok := ids[k]; ok {
			return id
		}
		id := uint32(len(t.src))
		ids[k] = id
		t.src = append(t.src, v)
		var c [2]float32
		if uv >= 0 && int(uv) < len(uvs) {
			c = [2]float32{float32(uvs[uv][0]), float32(1 - uvs[uv][1])}
		}
		t.uvs = append(t.uvs, c)
		return id
	}
	for fi, f := range faces {
		fu := faceUVs[fi]
		for k := 1; k+1 < len(f); k++ {
			for _, c := range [3]int{0, k, k + 1} {
				t.indices = append(t.indices, vertex(f[c], fu[c]))
			}
		}
	}
	return t
}

// pack shifts positions down by ground, computes smooth area-weighted
// normals, and interleaves position, normal and UV as float32.
func (t *topology) pack(verts []mh.V3, ground float64) []byte {
	normals := make([]mh.V3, len(verts))
	for _, f := range t.polys {
		// Newell's method: the area vector of a polygon, planar or not.
		var n mh.V3
		for k, i := range f {
			a, b := verts[i], verts[f[(k+1)%len(f)]]
			n = n.Add(a.Cross(b))
		}
		for _, i := range f {
			normals[i] = normals[i].Add(n)
		}
	}
	out := make([]byte, 0, len(t.src)*vertexStride)
	put := func(x float64) {
		out = binary.LittleEndian.AppendUint32(out, math.Float32bits(float32(x)))
	}
	for gi, i := range t.src {
		v, n := verts[i], normals[i].Normalize()
		put(v[0])
		put(v[1] - ground)
		put(v[2])
		put(n[0])
		put(n[1])
		put(n[2])
		put(float64(t.uvs[gi][0]))
		put(float64(t.uvs[gi][1]))
	}
	return out
}
