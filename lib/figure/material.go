package figure

import (
	"github.com/ahmedtd/gogames/lib/clothing"
	fr "github.com/ahmedtd/gogames/lib/figurerender"
)

var (
	// SkinMaterial is skin: a wide diffuse wrap for the light under it.
	// Its tint is the skin colour without a baked texture.
	SkinMaterial = fr.Material{Tint: [4]float32{0.72, 0.47, 0.36, 1}, Wrap: 0.35, Spec: 0.10, Shininess: 40}
	// EyeMaterial is wet: a tight, bright highlight. The texture's
	// transparent corner is mapped onto the cornea faces, which are cut
	// away.
	EyeMaterial = fr.Material{Tint: [4]float32{1, 1, 1, 1}, AlphaCutoff: 0.5, Wrap: 0.1, Spec: 0.6, Shininess: 150}
)

// GarmentMaterial shades a garment part.
func GarmentMaterial(p *clothing.DressPart) fr.Material {
	// The shader works in linear colour.
	c := func(x float64) float32 { return float32(x) }
	mat := fr.Material{Tint: [4]float32{c(p.Color[0]), c(p.Color[1]), c(p.Color[2]), 1}, Wrap: 0.15, Spec: 0.3, Shininess: 30}
	if spec, ok := clothing.MaterialKind(p.Kind); ok {
		mat.Sheer = float32(spec.Sheer)
	}
	switch p.Kind {
	case clothing.Nylon:
		// A broad sheen across the knit.
		mat.Wrap, mat.Spec, mat.Shininess = 0.2, 0.14, 24
	case clothing.Leather:
		// Pebbled grain, about a millimeter across in body UV.
		mat.Wrap, mat.Spec, mat.Shininess = 0.1, 0.25, 40
		mat.GrainStrength, mat.GrainScale = 0.35, 1400
	case clothing.Canvas:
		// Matte, with a coarse plain weave of threads about 1 mm apart.
		mat.Wrap, mat.Spec, mat.Shininess = 0.25, 0.06, 10
		mat.Grain, mat.GrainStrength, mat.GrainScale = fr.GrainWeave, 1, 1600
	case clothing.Cotton:
		// Matte and soft, with the gathers' folds shaded in.
		mat.Wrap, mat.Spec, mat.Shininess = 0.35, 0.05, 10
		spec, _ := clothing.MaterialKind(p.Kind)
		mat.Grain, mat.GrainStrength, mat.GrainScale = fr.GrainGather, 1, float32(spec.Gather.Pitch)
	case clothing.Thread:
		mat.Wrap, mat.Spec, mat.Shininess = 0.3, 0.08, 12
	case clothing.Lace:
		// Cotton thread: matte, lit through from behind a little.
		mat.Wrap, mat.Spec, mat.Shininess = 0.4, 0.05, 8
		spec, _ := clothing.TrimKind(p.Kind)
		mat.Grain, mat.GrainScale = fr.GrainLace, float32(spec.Repeat)
	case clothing.Frill:
		// Cotton like the blouse's, its folds shaded like a gather's.
		mat.Wrap, mat.Spec, mat.Shininess = 0.35, 0.05, 10
		spec, _ := clothing.TrimKind(p.Kind)
		mat.Grain, mat.GrainStrength, mat.GrainScale = fr.GrainGather, 1, float32(spec.Gather.Pitch)
	case clothing.Metal:
		mat.Wrap, mat.Spec, mat.Shininess = 0, 1.4, 90
	case clothing.Hole:
		mat.Wrap, mat.Spec, mat.Shininess = 0, 0, 1
	case clothing.Cord:
		// Twisted cotton strands, matte with a soft sheen on each.
		mat.Wrap, mat.Spec, mat.Shininess = 0.3, 0.12, 14
		mat.Grain, mat.GrainStrength, mat.GrainScale = fr.GrainTwist, 1, 1
	case clothing.Ribbon:
		// Satin: a bright, tight sheen.
		mat.Wrap, mat.Spec, mat.Shininess = 0.2, 0.6, 60
	}
	return mat
}

// DrapeMaterial shades a drape's cloth of material m of g. A drape's
// UVs are its panel's, not body UV: no gathers' folds, and no grain laid
// out for body UV.
func DrapeMaterial(g *clothing.Garment, m uint16) fr.Material {
	spec, _ := g.Materials[m].Spec()
	mat := GarmentMaterial(&clothing.DressPart{Kind: spec.Name, Color: spec.Color})
	if mat.Grain == fr.GrainGather {
		mat.Grain = fr.GrainPebbles
	}
	mat.GrainStrength = 0
	return mat
}
