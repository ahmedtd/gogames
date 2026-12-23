package clothing

// MaterialSpec is what the garment pipeline knows about a material. More
// fields (thickness, stitches) arrive with the steps that use them.
type MaterialSpec struct {
	Name string
	// Geometry is false for materials that are not a mesh: body paint is
	// painted into the skin's texture instead.
	Geometry bool
	// Opaque materials hide the skin under them, so fully covered skin
	// triangles are not drawn.
	Opaque bool
	// Color is a display colour, linear RGB.
	Color [3]float64
	// Relax is how it lifts off the skin where the pattern allows.
	Relax RelaxSpec
}

var materials = map[string]MaterialSpec{
	BodyPaint: {Name: BodyPaint, Color: [3]float64{0.6, 0.1, 0.1}},
	// Nylon is drawn opaque until sheer shading exists.
	// Nylon is a taut membrane with no stiffness: a flat sheet across
	// hollows.
	Nylon: {Name: Nylon, Geometry: true, Opaque: true, Color: [3]float64{0.02, 0.02, 0.025},
		Relax: RelaxSpec{Tension: 1, MaxStretch: 1.05, MaxLift: 0.05, Offset: 0.0015}},
	// Leather hardly stretches and resists bending: a smooth curved
	// plate.
	Leather: {Name: Leather, Geometry: true, Opaque: true, Color: [3]float64{0.16, 0.07, 0.03},
		Relax: RelaxSpec{Tension: 0.5, Bend: 0.15, MaxStretch: 1.01, MaxLift: 0.04, Offset: 0.002}},
}

// Material returns the spec of a named material.
func Material(name string) (MaterialSpec, bool) {
	m, ok := materials[name]
	return m, ok
}
