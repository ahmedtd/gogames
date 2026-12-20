package main

import (
	"encoding/binary"
	"io/fs"
	"math"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// vertexStride is the size of one GPU vertex: position and normal, 3
// float32 each.
const vertexStride = 24

// morphResult is one morphed body, ready to upload.
type morphResult struct {
	vertices []byte // interleaved position/normal, float32
	height   float64
	targets  int
	err      error
}

// morpher morphs the body on a worker goroutine so slider drags never
// stall the frame. Only the latest request matters: a new request replaces
// one not yet started.
type morpher struct {
	model *mh.Model
	mods  *mh.Modifiers
	req   chan mh.Values

	mu     sync.Mutex
	latest *morphResult

	// preload progress, for the info line.
	loaded, total atomic.Int64
}

func newMorpher(model *mh.Model, mods *mh.Modifiers) *morpher {
	m := &morpher{model: model, mods: mods, req: make(chan mh.Values, 1)}
	go m.run()
	return m
}

func (m *morpher) request(v mh.Values) {
	vc := make(mh.Values, len(v))
	for k, x := range v {
		vc[k] = x
	}
	for {
		select {
		case m.req <- vc:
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
	topo := newTopology(m.model)
	for v := range m.req {
		r := &morphResult{}
		w := m.mods.Targets(v)
		for _, x := range w {
			if x != 0 {
				r.targets++
			}
		}
		verts, err := m.model.Morph(w)
		if err != nil {
			r.err = err
		} else {
			r.vertices, r.height = topo.pack(verts[:m.model.BodyVerts])
		}
		m.mu.Lock()
		m.latest = r
		m.mu.Unlock()
	}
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

// topology is the body's triangle list and what pack needs to compute
// normals.
type topology struct {
	quads   [][4]int32
	indices []uint32
}

func newTopology(model *mh.Model) *topology {
	t := &topology{quads: model.BodyQuads}
	for _, tri := range model.Triangles() {
		t.indices = append(t.indices, uint32(tri[0]), uint32(tri[1]), uint32(tri[2]))
	}
	return t
}

// pack grounds the body (lowest vertex at y = 0), computes smooth
// area-weighted normals, and interleaves both as float32.
func (t *topology) pack(verts []mh.V3) ([]byte, float64) {
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, v := range verts {
		lo = min(lo, v[1])
		hi = max(hi, v[1])
	}
	normals := make([]mh.V3, len(verts))
	for _, q := range t.quads {
		// The cross product of the diagonals is twice the quad's area
		// vector, also for non-planar quads.
		n := verts[q[2]].Sub(verts[q[0]]).Cross(verts[q[3]].Sub(verts[q[1]]))
		for _, i := range q {
			normals[i] = normals[i].Add(n)
		}
	}
	out := make([]byte, 0, len(verts)*vertexStride)
	put := func(x float64) {
		out = binary.LittleEndian.AppendUint32(out, math.Float32bits(float32(x)))
	}
	for i, v := range verts {
		n := normals[i].Normalize()
		put(v[0])
		put(v[1] - lo)
		put(v[2])
		put(n[0])
		put(n[1])
		put(n[2])
	}
	return out, hi - lo
}
