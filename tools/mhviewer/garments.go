package main

// Garments (see lib/clothing): -garment loads .garment files, which are
// conformed to every skin and then fitted, posed and drawn with the
// body. W takes them off and puts them on. The construction mode
// (editor.go) edits one of them and re-conforms it after each change.

import (
	"fmt"
	"log"
	"slices"
	"sync"

	"github.com/ahmedtd/gogames/lib/clothing"
	"github.com/ahmedtd/gogames/lib/figure"
	fr "github.com/ahmedtd/gogames/lib/figurerender"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/vec3"
)

// wardrobe is the worn garments, conformed to each skin.
//
// Only the main goroutine changes it, under mu; the morpher reads it (in
// pack) under mu's read lock. version counts changes, so garments packed
// before a change are not uploaded into the meshes made after it.
type wardrobe struct {
	mu      sync.RWMutex
	version int

	surfaces []*clothing.Surface // by skin, in viewer.skins order
	patterns []*clothing.Pattern
	// paths are the garments' files (where they were loaded from, or
	// will be saved); hidden marks garments taken off one by one.
	paths  []string
	hidden []bool
	// bySkin[s][i] is garment i conformed to skin s, and parts[s][i] its
	// meshes, one per material.
	bySkin [][]*clothing.Garment
	parts  [][][]*garmentPart
	// covered[s] marks skin s's triangles under an opaque garment.
	covered [][]bool
	worn    bool

	// stale are replaced parts whose meshes are still to be removed.
	stale []*garmentPart

	// relaxed caches each garment's relaxation for the current body
	// shape (restGen); only the morpher uses it.
	relaxMu  sync.Mutex
	relaxGen int
	relaxed  map[*clothing.Garment]*clothing.Relaxation
}

// garmentPart is one mesh of one garment on one skin: a material, or the
// thread or decorations (see clothing.Dress).
type garmentPart struct {
	dressing *clothing.Dressing // the garment's, which this is part of
	dress    *clothing.DressPart
	topo     *figure.Topology
	mesh     *fr.Mesh // nil until syncMeshes
	// ready is set once the mesh has vertices; it is hidden until then.
	ready bool
}

func newWardrobe(surfaces []*clothing.Surface) *wardrobe {
	w := &wardrobe{worn: true, surfaces: surfaces}
	w.bySkin = make([][]*clothing.Garment, len(surfaces))
	w.parts = make([][][]*garmentPart, len(surfaces))
	w.covered = make([][]bool, len(surfaces))
	for s, surf := range surfaces {
		w.covered[s] = make([]bool, len(surf.Tris))
	}
	return w
}

// loadWardrobe reads the garment files and conforms each to every skin.
func loadWardrobe(paths []string, surfaces []*clothing.Surface) (*wardrobe, error) {
	w := newWardrobe(surfaces)
	for _, path := range paths {
		p, err := clothing.LoadGarment(path)
		if err != nil {
			return nil, err
		}
		gs, parts, err := w.conform(p)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		w.add(path, p, gs, parts)
	}
	return w, nil
}

// conform fits p to every skin and dresses it. It only reads the
// surfaces, so it can run on any goroutine.
func (w *wardrobe) conform(p *clothing.Pattern) ([]*clothing.Garment, [][]*garmentPart, error) {
	gs := make([]*clothing.Garment, len(w.surfaces))
	for s, surf := range w.surfaces {
		g, err := clothing.Conform(p, surf)
		if err != nil {
			return nil, nil, fmt.Errorf("on %s: %w", surf.Name, err)
		}
		if g.Stats.Dropped > 0 {
			log.Printf("%s on %s: %d hard-edge pieces dropped (at UV folds)", p.Name, surf.Name, g.Stats.Dropped)
		}
		gs[s] = g
	}
	return gs, dressAll(gs), nil
}

// dressAll dresses each of gs.
func dressAll(gs []*clothing.Garment) [][]*garmentPart {
	parts := make([][]*garmentPart, len(gs))
	for s, g := range gs {
		parts[s] = garmentParts(g)
	}
	return parts
}

// add wears another garment, from path, outermost, conformed and
// dressed (by conform) on every skin, and returns its index. Call
// syncMeshes after.
func (w *wardrobe) add(path string, p *clothing.Pattern, gs []*clothing.Garment, parts [][]*garmentPart) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.patterns = append(w.patterns, p)
	w.paths = append(w.paths, path)
	w.hidden = append(w.hidden, false)
	for s, g := range gs {
		w.bySkin[s] = append(w.bySkin[s], g)
		w.parts[s] = append(w.parts[s], parts[s])
	}
	w.changed()
	return len(w.patterns) - 1
}

// set replaces garment i. Call syncMeshes after.
func (w *wardrobe) set(i int, p *clothing.Pattern, gs []*clothing.Garment, parts [][]*garmentPart) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.patterns[i] = p
	for s, g := range gs {
		w.bySkin[s][i] = g
		w.stale = append(w.stale, w.parts[s][i]...)
		w.parts[s][i] = parts[s]
	}
	w.changed()
}

// remove takes garment i out. Call syncMeshes after.
func (w *wardrobe) remove(i int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.patterns = slices.Delete(w.patterns, i, i+1)
	w.paths = slices.Delete(w.paths, i, i+1)
	w.hidden = slices.Delete(w.hidden, i, i+1)
	for s := range w.bySkin {
		w.stale = append(w.stale, w.parts[s][i]...)
		w.bySkin[s] = slices.Delete(w.bySkin[s], i, i+1)
		w.parts[s] = slices.Delete(w.parts[s], i, i+1)
	}
	w.changed()
}

// setHidden takes garment i off, or puts it on again.
func (w *wardrobe) setHidden(i int, hidden bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.hidden[i] = hidden
	w.changed()
}

// emptyGarments is an empty pattern's garment on each surface.
func (w *wardrobe) emptyGarments(p *clothing.Pattern) []*clothing.Garment {
	var gs []*clothing.Garment
	for _, s := range w.surfaces {
		gs = append(gs, &clothing.Garment{Name: p.Name, Surface: s, Covered: make([]bool, len(s.Tris))})
	}
	return gs
}

// changed recomputes the covered skin and counts a change.
func (w *wardrobe) changed() {
	for s := range w.covered {
		clear(w.covered[s])
		for i, g := range w.bySkin[s] {
			if w.hidden[i] {
				continue
			}
			for ti, c := range g.Covered {
				w.covered[s][ti] = w.covered[s][ti] || c
			}
		}
	}
	w.version++
}

// dressing is garment i's dressing on skin s: its parts', or for a
// garment with none, dressed again.
func (w *wardrobe) dressing(s, i int) *clothing.Dressing {
	if parts := w.parts[s][i]; len(parts) > 0 {
		return parts[0].dressing
	}
	return w.bySkin[s][i].Dress()
}

// names lists the worn garments.
func (w *wardrobe) names() []string {
	var out []string
	for _, p := range w.patterns {
		out = append(out, p.Name)
	}
	return out
}

// garmentParts dresses a garment: its materials, extruded where thick,
// its stitches and its decorations.
func garmentParts(g *clothing.Garment) []*garmentPart {
	d := g.Dress()
	if d.Skipped > 0 {
		log.Printf("%s: %d decorations, lacing spans or drapes not on the garment", g.Name, d.Skipped)
	}
	var parts []*garmentPart
	for i := range d.Parts {
		dp := &d.Parts[i]
		faces := make([][]int32, len(dp.Faces))
		faceUVs := make([][]int32, len(dp.Faces))
		for k := range dp.Faces {
			faces[k], faceUVs[k] = dp.Faces[k][:], dp.FaceUVs[k][:]
		}
		parts = append(parts, &garmentPart{dressing: d, dress: dp, topo: figure.UVTopology(faces, faceUVs, dp.UVs)})
	}
	return parts
}

// pack fits, relaxes, poses and lifts every garment on skin s and packs
// each part, for the morpher; version is the wardrobe's, for upload. skin
// holds the rest-pose skin vertices, of body shape restGen (which changes
// whenever the shape does); xf are the bone transforms, or nil for the
// rest pose.
func (w *wardrobe) pack(s int, skin []vec3.T, restGen int, xf []mh.Affine, ground float64) (version int, out [][]byte) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	for i, g := range w.bySkin[s] {
		r := w.relaxation(g, skin, restGen)
		var verts []vec3.T
		if xf != nil {
			verts = g.FitPosedRelaxed(skin, r, xf)
		} else {
			verts = g.FitRelaxed(skin, r)
		}
		g.Lift(verts, figure.GarmentLift*float64(i+1))
		var normals []vec3.T
		for _, p := range w.parts[s][i] {
			if normals == nil {
				p.dressing.Displace(verts)
				normals = p.dressing.Normals(verts)
			}
			out = append(out, p.topo.Pack(p.dress.Place(verts, normals), ground))
		}
	}
	return w.version, out
}

// relaxation returns g relaxed on skin, solving it once per body shape.
func (w *wardrobe) relaxation(g *clothing.Garment, skin []vec3.T, restGen int) *clothing.Relaxation {
	if !g.Relaxes() {
		return nil
	}
	w.relaxMu.Lock()
	defer w.relaxMu.Unlock()
	if w.relaxGen != restGen || w.relaxed == nil || len(w.relaxed) > 64 {
		w.relaxGen, w.relaxed = restGen, map[*clothing.Garment]*clothing.Relaxation{}
	}
	r, ok := w.relaxed[g]
	if !ok {
		r = g.Relax(skin)
		w.relaxed[g] = r
	}
	return r
}

// syncMeshes removes the meshes of replaced parts and makes meshes for
// new ones.
func (w *wardrobe) syncMeshes(r *fr.Renderer) error {
	for _, p := range w.stale {
		if p.mesh != nil {
			r.RemoveMesh(p.mesh)
			p.mesh = nil
		}
	}
	w.stale = nil
	for s := range w.parts {
		for i, parts := range w.parts[s] {
			for _, p := range parts {
				if p.mesh != nil {
					continue
				}
				var err error
				label := fmt.Sprintf("garment %d %s on skin %d", i, p.dress.Kind, s)
				if p.mesh, err = r.AddMesh(label, len(p.topo.Src), p.topo.Indices, figure.GarmentMaterial(p.dress)); err != nil {
					return err
				}
				p.mesh.Visible = false
			}
		}
	}
	return nil
}

// upload writes packed parts (from pack) for skin s. It reports whether
// they were current (packed since the last change), and whether a part
// got its first vertices, so show is due.
func (w *wardrobe) upload(r *fr.Renderer, s, version int, packed [][]byte) (current, first bool, err error) {
	if version != w.version {
		return false, false, nil
	}
	k := 0
	for _, parts := range w.parts[s] {
		for _, p := range parts {
			if err := r.UploadVertices(p.mesh, packed[k]); err != nil {
				return true, first, err
			}
			first = first || !p.ready
			p.ready = true
			k++
		}
	}
	return true, first, nil
}

// show makes skin s's garments visible (if worn) and the others hidden,
// and draws skin s without the triangles they cover.
func (w *wardrobe) show(r *fr.Renderer, s int, skinMesh *fr.Mesh, skinTopo *figure.Topology) error {
	for t := range w.parts {
		for i, parts := range w.parts[t] {
			for _, p := range parts {
				if p.mesh != nil {
					p.mesh.Visible = w.worn && !w.hidden[i] && t == s && p.ready
				}
			}
		}
	}
	idx := skinTopo.Indices
	if w.worn {
		cov := w.covered[s]
		if len(cov)*3 != len(idx) {
			return fmt.Errorf("skin %d: %d triangles drawn, %d in its surface", s, len(idx)/3, len(cov))
		}
		var kept []uint32
		for ti, c := range cov {
			if !c {
				kept = append(kept, idx[3*ti:3*ti+3]...)
			}
		}
		idx = kept
	}
	return r.WriteIndices(skinMesh, idx)
}

// coveredCount is the number of skin s's triangles under garments.
func (w *wardrobe) coveredCount(s int) int {
	n := 0
	for _, c := range w.covered[s] {
		if c {
			n++
		}
	}
	return n
}
