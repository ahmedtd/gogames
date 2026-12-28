package figurerender

import (
	"encoding/binary"
	"image"
	"math"
)

// Grain is the kind of relief a material's surface has, at its
// Material.GrainStrength. Their values are the shader's.
type Grain int

const (
	// GrainPebbles is leather's pebbled grain: rounded cells parted by
	// creases.
	GrainPebbles Grain = iota
	// GrainWeave is a plain weave of uneven, slubbed threads.
	GrainWeave
	// GrainLace cuts a lace trim's pattern out of the mesh, whose UVs are
	// the trim's own: u along it in repeats, v across it. GrainScale is a
	// repeat's length in widths. It needs no GrainStrength.
	GrainLace
	// GrainTwist is a cord's twisted strands, along UVs that run in widths
	// along it and once around it.
	GrainTwist
	// GrainGather shades gathered folds from UVs that are a fold phase and
	// a depth (clothing.FoldDepthUV); GrainScale is the fold spacing in
	// meters.
	GrainGather
	// GrainHair shades hair cards whose strands run along the texture's
	// v: a highlight across the strands (Kajiya-Kay) in two lobes, a
	// white one shifted towards the root by HairShift and one tinted
	// with the albedo shifted the other way. Spec and Shininess are the
	// first lobe's; the second is broader. It needs no GrainStrength.
	GrainHair
)

// Material is the shading of a mesh: its texture times its tint, lit by
// wrapped diffuse and a specular highlight, with an optional grain.
type Material struct {
	// Tint multiplies the texture, in linear colour.
	Tint [4]float32
	// AlphaCutoff discards the texture's texels of lower alpha.
	AlphaCutoff float32
	// Wrap lights a surface past its terminator, a cheap stand-in for
	// subsurface scattering; 0 is Lambertian.
	Wrap float32
	// Spec and Shininess are the highlight's strength and exponent.
	Spec, Shininess float32
	// Grain is the surface's relief, GrainStrength its depth (0 is
	// smooth, except for lace) and GrainScale its cells per UV unit
	// (see the Grain kinds for theirs).
	Grain                     Grain
	GrainStrength, GrainScale float32
	// Sheer, for a see-through material, is its opacity seen straight on;
	// 0 is opaque. Sheer meshes are drawn after the opaque ones, over
	// them.
	Sheer float32
	// Fringe, with an AlphaCutoff, draws the texels the cutoff discards
	// too, down to this alpha, blended by their alpha after the opaque
	// meshes (soft edges for hair; ray traced, they are see-through
	// layers). 0 is none.
	Fringe float32
	// HairShift is GrainHair's lobe shift along the normal, as a
	// fraction of the strand direction.
	HairShift float32
	// NoShadow meshes cast no shadow (ray traced; the rasterizer casts
	// none): fine detail such as eyebrows and eyelashes, whose shadows a
	// real scene's ambient light would wash out.
	NoShadow bool
	// Texture is the albedo, sRGB; nil is white.
	Texture *image.RGBA
	// Surface is linear: red is body paint's coverage, green its gloss
	// times coverage (see clothing.PaintLayer). nil is no paint.
	Surface *image.RGBA
}

// materialSize is the size of the shader's Material.
const materialSize = 64

// pack is m as the shader's Material.
func (m *Material) pack() []byte {
	var b []byte
	for _, x := range []float32{
		m.Tint[0], m.Tint[1], m.Tint[2], m.Tint[3],
		m.AlphaCutoff, m.Wrap, m.Spec, m.Shininess,
		m.GrainStrength, m.GrainScale, m.Sheer, float32(m.Grain),
		m.Fringe, m.HairShift, 0, 0,
	} {
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(x))
	}
	return b
}
