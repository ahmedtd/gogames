package main

// Garments (see lib/clothing): -garment loads .garment files, which are
// conformed to every skin at startup and then fitted, posed and drawn
// with the body. W takes them off and puts them on.

import (
	"fmt"
	"log"

	"github.com/ahmedtd/gogames/lib/clothing"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// garmentLift is how far, per place in equip order, a garment sits out
// from the skin, so it draws over the skin and over earlier garments.
const garmentLift = 0.0008

// wardrobe is the worn garments, conformed to each skin.
type wardrobe struct {
	names []string
	// bySkin[s][i] is garment i conformed to skin s (in viewer.skins
	// order), and parts[s][i] its meshes, one per material.
	bySkin [][]*clothing.Garment
	parts  [][][]*garmentPart
	// covered[s] marks skin s's triangles under an opaque garment.
	covered [][]bool
	worn    bool
}

// garmentPart is one material of one garment on one skin.
type garmentPart struct {
	mat  clothing.MaterialSpec
	topo *topology
	mesh *gpuMesh
}

// loadWardrobe reads the garment files and conforms each to every skin.
func loadWardrobe(paths []string, surfaces []*clothing.Surface) (*wardrobe, error) {
	w := &wardrobe{worn: true}
	w.bySkin = make([][]*clothing.Garment, len(surfaces))
	w.parts = make([][][]*garmentPart, len(surfaces))
	w.covered = make([][]bool, len(surfaces))
	for s, surf := range surfaces {
		w.covered[s] = make([]bool, len(surf.Tris))
	}
	for _, path := range paths {
		p, err := clothing.LoadGarment(path)
		if err != nil {
			return nil, err
		}
		w.names = append(w.names, p.Name)
		for s, surf := range surfaces {
			g, err := clothing.Conform(p, surf)
			if err != nil {
				return nil, fmt.Errorf("%s on %s: %w", path, surf.Name, err)
			}
			if g.Stats.Dropped > 0 {
				log.Printf("%s on %s: %d hard-edge pieces dropped (at UV folds)", path, surf.Name, g.Stats.Dropped)
			}
			w.bySkin[s] = append(w.bySkin[s], g)
			w.parts[s] = append(w.parts[s], garmentParts(g))
			for ti, c := range g.Covered {
				w.covered[s][ti] = w.covered[s][ti] || c
			}
		}
	}
	return w, nil
}

// garmentParts splits a garment by material.
func garmentParts(g *clothing.Garment) []*garmentPart {
	var parts []*garmentPart
	for mi, name := range g.Materials {
		spec, _ := clothing.Material(name)
		if !spec.Geometry {
			continue
		}
		var faces, faceUVs [][]int32
		for i, t := range g.Tris {
			if int(g.TriMat[i]) == mi {
				faces = append(faces, []int32{t[0], t[1], t[2]})
				uv := g.TriUVs[i]
				faceUVs = append(faceUVs, []int32{uv[0], uv[1], uv[2]})
			}
		}
		if len(faces) > 0 {
			parts = append(parts, &garmentPart{mat: spec, topo: uvTopology(faces, faceUVs, g.UVs)})
		}
	}
	return parts
}

// garmentMaterial shades a garment material.
func garmentMaterial(m clothing.MaterialSpec) material {
	// The shader works in linear colour.
	c := func(x float64) float32 { return float32(x) }
	mat := material{tint: [4]float32{c(m.Color[0]), c(m.Color[1]), c(m.Color[2]), 1}, wrap: 0.15, spec: 0.3, shininess: 30}
	if m.Name == clothing.Leather {
		mat.wrap, mat.spec, mat.shininess = 0.1, 0.2, 45
	}
	return mat
}

// pack fits, poses and lifts every garment on skin s and packs each part.
// skin holds the rest-pose skin vertices; xf are the bone transforms, or
// nil for the rest pose.
func (w *wardrobe) pack(s int, skin []mh.V3, xf []mh.Affine, ground float64) [][]byte {
	var out [][]byte
	for i, g := range w.bySkin[s] {
		var verts []mh.V3
		if xf != nil {
			verts = g.FitPosed(skin, xf)
		} else {
			verts = g.Fit(skin)
		}
		g.Lift(verts, garmentLift*float64(i+1))
		for _, p := range w.parts[s][i] {
			out = append(out, p.topo.pack(verts, ground))
		}
	}
	return out
}

// addMeshes makes the GPU meshes of every part.
func (w *wardrobe) addMeshes(r *renderer) error {
	for s := range w.parts {
		for i, parts := range w.parts[s] {
			for _, p := range parts {
				var err error
				label := fmt.Sprintf("garment %d %s on skin %d", i, p.mat.Name, s)
				if p.mesh, err = r.addMesh(label, len(p.topo.src), p.topo.indices, garmentMaterial(p.mat)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// upload writes packed parts (from pack) for skin s.
func (w *wardrobe) upload(r *renderer, s int, packed [][]byte) error {
	k := 0
	for _, parts := range w.parts[s] {
		for _, p := range parts {
			if err := r.uploadVertices(p.mesh, packed[k]); err != nil {
				return err
			}
			k++
		}
	}
	return nil
}

// show makes skin s's garments visible (if worn) and the others hidden,
// and draws skin s without the triangles they cover.
func (w *wardrobe) show(r *renderer, s int, skinMesh *gpuMesh, skinTopo *topology) error {
	for t := range w.parts {
		for _, parts := range w.parts[t] {
			for _, p := range parts {
				p.mesh.visible = w.worn && t == s
			}
		}
	}
	idx := skinTopo.indices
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
	return r.writeIndices(skinMesh, idx)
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
