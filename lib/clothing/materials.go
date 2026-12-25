package clothing

// MaterialSpec is what the garment pipeline knows about a material.
type MaterialSpec struct {
	Name string
	// Geometry is false for materials that are not a mesh: body paint is
	// painted into the skin's texture instead.
	Geometry bool
	// Opaque materials hide the skin under them, so fully covered skin
	// triangles are not drawn.
	Opaque bool
	// Sheer, for a see-through material, is its opacity seen straight on;
	// it rises toward grazing angles, as the light's path through the
	// thin layer grows. Zero is opaque.
	Sheer float64
	// Color is a display colour, linear RGB; body paint's paint colour.
	Color [3]float64
	// Gloss, for body paint, is how glossy its pieces are: 0 is matte,
	// 1 a wet shine.
	Gloss float64
	// Relax is how it lifts off the skin where the pattern allows.
	Relax RelaxSpec
	// Thickness, in meters, is how far Dress extrudes the material: it
	// gets an outer face, an inner face and a rim at its edges. Zero
	// draws a single surface.
	Thickness float64
	// Stitch is the thread sewn along the material's stitched edges.
	Stitch StitchSpec
	// Ridge is the raised seam allowance where two pieces are sewn
	// together.
	Ridge RidgeSpec
	// Gather is how the material folds where it is gathered; a zero
	// Pitch can't be gathered.
	Gather GatherSpec
	// Drape is how it hangs as a drape's cloth.
	Drape DrapeSpec
}

// GatherSpec is how a material folds when gathered: folds about Pitch
// meters apart, varying by up to Vary of that either way, along a
// gathered edge.
type GatherSpec struct {
	Pitch, Vary float64
}

// StitchSpec is a line of stitches: dashes of thread on the surface,
// lengths in meters.
type StitchSpec struct {
	Color [3]float64 // linear RGB
	// Width and Length are a stitch's size, Gap the space between two.
	Width, Length, Gap float64
	// Inset is how far the line runs inside the stitched edge.
	Inset float64
	// Tone, if set, makes the thread a shade of the cloth's colour, this
	// fraction of it, in place of Color: thread dyed to match.
	Tone float64
}

// RidgeSpec is a seam's raised bead: the cloth rises by Height at the
// seam and falls back over Width on each side. Lengths are in meters.
type RidgeSpec struct {
	Height, Width float64
}

var materials = map[string]MaterialSpec{
	// Cotton is a thin, soft woven cotton, as in a dirndl's blouse: matte,
	// hardly stiff, and easily gathered into fine folds. It lofts, held
	// to the skin only at its edges, and gathers give it the slack to
	// puff out. Its weave is too fine to see.
	Cotton: {Name: Cotton, Geometry: true, Opaque: true, Color: [3]float64{0.82, 0.8, 0.75},
		Relax:  RelaxSpec{Tension: 0.8, Bend: 0.04, MaxStretch: 1.25, MaxLift: 0.04, Offset: 0.0015, Bridge: 0.02, Loft: 12},
		Stitch: StitchSpec{Width: 0.0006, Length: 0.002, Gap: 0.001, Inset: 0.003, Tone: 0.8},
		Ridge:  RidgeSpec{Height: 0.0005, Width: 0.002},
		Gather: GatherSpec{Pitch: 0.012, Vary: 0.4},
		Drape:  DrapeSpec{Density: 0.45, Shear: 1e-3, Bend: 0.5, Squeeze: 0.2}},
	// Body paint pieces are a satin red; strokes have their own colour.
	BodyPaint: {Name: BodyPaint, Color: [3]float64{0.42, 0.025, 0.03}, Gloss: 0.4},
	// Nylon is a taut membrane with no stiffness: a flat sheet across
	// hollows. It is sheer, about 30 denier: skin shows through it, most
	// where it faces the eye.
	Nylon: {Name: Nylon, Geometry: true, Sheer: 0.5, Color: [3]float64{0.02, 0.02, 0.025},
		Relax:  RelaxSpec{Tension: 1, MaxStretch: 1.05, MaxLift: 0.05, Offset: 0.0015},
		Stitch: StitchSpec{Color: [3]float64{0.1, 0.1, 0.11}, Width: 0.0008, Length: 0.003, Gap: 0.0015, Inset: 0.003},
		Ridge:  RidgeSpec{Height: 0.0005, Width: 0.002},
		Drape:  DrapeSpec{Density: 0.25, Shear: 2e-3, Bend: 1, Squeeze: 0.4}},
	// Leather hardly stretches and resists bending: a smooth curved
	// plate. Its saddle stitching is a contrasting waxed thread.
	Leather: {Name: Leather, Geometry: true, Opaque: true, Color: [3]float64{0.16, 0.07, 0.03},
		Relax:     RelaxSpec{Tension: 0.5, Bend: 0.15, MaxStretch: 1.01, MaxLift: 0.04, Offset: 0.002, Bridge: 0.01},
		Thickness: 0.0025,
		Stitch:    StitchSpec{Color: [3]float64{0.62, 0.5, 0.32}, Width: 0.0012, Length: 0.004, Gap: 0.002, Inset: 0.004},
		Ridge:     RidgeSpec{Height: 0.001, Width: 0.003},
		Drape:     DrapeSpec{Density: 1, Shear: 2e-4, Bend: 0.05, Squeeze: 0.03}},
	// Canvas is a heavy woven cotton, as in a dirndl's bodice and skirt:
	// it hardly stretches and is fairly stiff, though less than leather,
	// and is matte. Its stitches are thread dyed a shade darker.
	Canvas: {Name: Canvas, Geometry: true, Opaque: true, Color: [3]float64{0.45, 0.02, 0.025},
		Relax:     RelaxSpec{Tension: 0.6, Bend: 0.08, MaxStretch: 1.02, MaxLift: 0.04, Offset: 0.0015, Bridge: 0.008},
		Thickness: 0.0012,
		Stitch:    StitchSpec{Width: 0.0007, Length: 0.0025, Gap: 0.0012, Inset: 0.003, Tone: 0.6},
		Ridge:     RidgeSpec{Height: 0.0008, Width: 0.0025},
		Drape:     DrapeSpec{Density: 0.7, Shear: 5e-4, Bend: 0.15, Squeeze: 0.08}},
}

// MaterialKind returns the spec of a material kind, in its usual colour.
func MaterialKind(kind string) (MaterialSpec, bool) {
	m, ok := materials[kind]
	return m, ok
}
