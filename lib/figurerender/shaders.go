package figurerender

import _ "embed"

// The shaders: the materials, shared, and each backend's entry points.
// WGSL has no includes, so they are joined here.
var (
	//go:embed material.wgsl
	materialWGSL string
	//go:embed raster.wgsl
	rasterOnly string

	rasterWGSL = materialWGSL + "\n" + rasterOnly
)
