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
}

// StitchSpec is a line of stitches: dashes of thread on the surface,
// lengths in meters.
type StitchSpec struct {
	Color [3]float64 // linear RGB
	// Width and Length are a stitch's size, Gap the space between two.
	Width, Length, Gap float64
	// Inset is how far the line runs inside the stitched edge.
	Inset float64
}

// RidgeSpec is a seam's raised bead: the cloth rises by Height at the
// seam and falls back over Width on each side. Lengths are in meters.
type RidgeSpec struct {
	Height, Width float64
}

var materials = map[string]MaterialSpec{
	// Body paint pieces are a satin red; strokes have their own colour.
	BodyPaint: {Name: BodyPaint, Color: [3]float64{0.42, 0.025, 0.03}, Gloss: 0.4},
	// Nylon is a taut membrane with no stiffness: a flat sheet across
	// hollows. It is sheer, about 30 denier: skin shows through it, most
	// where it faces the eye.
	Nylon: {Name: Nylon, Geometry: true, Sheer: 0.5, Color: [3]float64{0.02, 0.02, 0.025},
		Relax:  RelaxSpec{Tension: 1, MaxStretch: 1.05, MaxLift: 0.05, Offset: 0.0015},
		Stitch: StitchSpec{Color: [3]float64{0.1, 0.1, 0.11}, Width: 0.0008, Length: 0.003, Gap: 0.0015, Inset: 0.003},
		Ridge:  RidgeSpec{Height: 0.0005, Width: 0.002}},
	// Leather hardly stretches and resists bending: a smooth curved
	// plate. Its saddle stitching is a contrasting waxed thread.
	Leather: {Name: Leather, Geometry: true, Opaque: true, Color: [3]float64{0.16, 0.07, 0.03},
		Relax:     RelaxSpec{Tension: 0.5, Bend: 0.15, MaxStretch: 1.01, MaxLift: 0.04, Offset: 0.002},
		Thickness: 0.0025,
		Stitch:    StitchSpec{Color: [3]float64{0.62, 0.5, 0.32}, Width: 0.0012, Length: 0.004, Gap: 0.002, Inset: 0.004},
		Ridge:     RidgeSpec{Height: 0.001, Width: 0.003}},
}

// Material returns the spec of a named material.
func Material(name string) (MaterialSpec, bool) {
	m, ok := materials[name]
	return m, ok
}
