package figurerender

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/gogpu/naga"
	"github.com/gogpu/naga/spirv"
	"github.com/gogpu/naga/valid"
)

// TestMaterialPack: the shader's Material, field for field.
func TestMaterialPack(t *testing.T) {
	m := Material{Tint: [4]float32{0.1, 0.2, 0.3, 1}, AlphaCutoff: 0.5, Wrap: 0.25, Spec: 0.3, Shininess: 30,
		Grain: GrainGather, GrainStrength: 1, GrainScale: 0.02, Sheer: 0.4}
	b := m.pack()
	if len(b) != materialSize {
		t.Fatalf("%d bytes, want %d", len(b), materialSize)
	}
	want := []float32{0.1, 0.2, 0.3, 1, 0.5, 0.25, 0.3, 30, 1, 0.02, 0.4, 4}
	for i, w := range want {
		if got := math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:])); got != w {
			t.Errorf("float %d is %v, want %v", i, got, w)
		}
	}
}

// TestViewProj: a point ahead of the eye lands mid-screen, at a depth in
// (0, 1); one behind it has w <= 0.
func TestViewProj(t *testing.T) {
	v := View{Eye: [3]float64{0, 1, 3}, Right: [3]float64{1, 0, 0}, Up: [3]float64{0, 1, 0}, Back: [3]float64{0, 0, 1}, FovY: 0.6}
	m := v.ViewProj(1.5)
	clip := func(p [3]float64) [4]float64 {
		var q [4]float64
		for i := range 4 {
			q[i] = m[i][0]*p[0] + m[i][1]*p[1] + m[i][2]*p[2] + m[i][3]
		}
		return q
	}
	q := clip([3]float64{0, 1, 0})
	if math.Abs(q[0]/q[3]) > 1e-9 || math.Abs(q[1]/q[3]) > 1e-9 || q[2]/q[3] <= 0 || q[2]/q[3] >= 1 {
		t.Errorf("ahead: clip %v", q)
	}
	// At the top edge of the field of view.
	q = clip([3]float64{0, 1 + 3*math.Tan(0.3), 0})
	if math.Abs(q[1]/q[3]-1) > 1e-9 {
		t.Errorf("top edge at y %v", q[1]/q[3])
	}
	if q = clip([3]float64{0, 1, 5}); q[3] > 0 {
		t.Errorf("behind: w %v", q[3])
	}
}

// TestShaders: the joined shaders compile (to SPIR-V, as for Vulkan).
func TestShaders(t *testing.T) {
	for name, src := range map[string]string{"raster": rasterWGSL, "ray": rayWGSL, "skin": skinWGSL, "deform": deformWGSL} {
		// SPIR-V 1.4 and the ray query capability, as Vulkan ray queries need.
		o := naga.CompileOptions{Capabilities: valid.CapRayQuery}
		o.SPIRV.Version = spirv.Version1_4
		if _, err := naga.CompileWithOptions(src, o); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
