package figurerender

import (
	_ "embed"
	"strings"
)

// The shaders: the materials, shared, and each backend's entry points.
// WGSL has no includes, so they are joined here.
var (
	//go:embed material.wgsl
	materialWGSL string
	//go:embed raster.wgsl
	rasterOnly string
	//go:embed ray.wgsl
	rayOnly string

	rasterWGSL = materialWGSL + "\n" + rasterOnly
	// enable directives must come first.
	rayWGSL = "enable wgpu_ray_query;\n" + materialWGSL + "\n" + strings.Replace(rayOnly, "enable wgpu_ray_query;", "", 1)
)
