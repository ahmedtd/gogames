package makehuman

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sync"

	"github.com/ahmedtd/vmath/vec3"
)

// Model is the base mesh and skeleton plus a cache of loaded targets.
type Model struct {
	DataDir  string
	Base     *Base
	Skeleton *Skeleton
	// BodyVerts is the number of leading vertices the skin uses.
	BodyVerts int
	// BodyQuads are the skin quads; BodyQuadUVs their UV indices into
	// Base.UVs, which every MakeHuman skin texture is painted against.
	BodyQuads   [][4]int32
	BodyQuadUVs [][4]int32

	mu      sync.Mutex
	targets map[string]*Target
}

// Load reads the base mesh and skeleton from a MakeHuman data directory
// (the makehuman/data folder of a MakeHuman 1.x checkout).
func Load(dataDir string) (*Model, error) {
	b, err := LoadBase(dataDir)
	if err != nil {
		return nil, err
	}
	s, err := LoadSkeleton(dataDir, len(b.Verts))
	if err != nil {
		return nil, err
	}
	if err := s.addGlutes(b.Verts, b.BodyVertexCount()); err != nil {
		return nil, err
	}
	quads, quadUVs := b.GroupQuads(BodyGroup)
	return &Model{
		DataDir:     dataDir,
		Base:        b,
		Skeleton:    s,
		BodyVerts:   b.BodyVertexCount(),
		BodyQuads:   quads,
		BodyQuadUVs: quadUVs,
		targets:     map[string]*Target{},
	}, nil
}

// Target loads (once) a target by its path relative to targets/.
func (m *Model) Target(rel string) (*Target, error) {
	m.mu.Lock()
	t, ok := m.targets[rel]
	m.mu.Unlock()
	if ok {
		return t, nil
	}
	// Parse outside the lock so concurrent loads of different targets
	// don't serialize. Two goroutines may parse the same file; the first
	// to finish wins.
	t, err := LoadTarget(filepath.Join(m.DataDir, "targets", rel))
	if err != nil {
		return nil, fmt.Errorf("target %s: %w", rel, err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if prev, ok := m.targets[rel]; ok {
		return prev, nil
	}
	m.targets[rel] = t
	return t, nil
}

// Morph returns the base vertices with the weighted targets added, in
// the targets' order by name: the same weights morph the same, bit for
// bit.
func (m *Model) Morph(weights map[string]float64) ([]vec3.T, error) {
	v := append([]vec3.T(nil), m.Base.Verts...)
	for _, rel := range slices.Sorted(maps.Keys(weights)) {
		w := weights[rel]
		t, err := m.Target(rel)
		if err != nil {
			return nil, err
		}
		t.AddTo(v, w)
	}
	return v, nil
}

// Triangles splits the body quads into triangles.
func (m *Model) Triangles() [][3]int32 {
	out := make([][3]int32, 0, 2*len(m.BodyQuads))
	for _, q := range m.BodyQuads {
		out = append(out, [3]int32{q[0], q[1], q[2]}, [3]int32{q[0], q[2], q[3]})
	}
	return out
}
