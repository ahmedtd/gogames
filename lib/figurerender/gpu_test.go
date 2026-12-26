package figurerender

import (
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// testDevice is a headless Vulkan device, with ray queries if the
// adapter has them, or skips the test without one.
func testDevice(t *testing.T) *wgpu.Device {
	t.Helper()
	instance, err := wgpu.CreateInstance(&wgpu.InstanceDescriptor{Backends: wgpu.BackendsVulkan})
	if err != nil {
		t.Skipf("no Vulkan: %v", err)
	}
	t.Cleanup(instance.Release)
	adapter, err := instance.RequestAdapter(nil)
	if err != nil {
		t.Skipf("no adapter: %v", err)
	}
	t.Cleanup(adapter.Release)
	var features gputypes.Features
	if adapter.Features().Contains(gputypes.FeatureRayQuery) {
		features = gputypes.Features(gputypes.FeatureRayQuery)
	}
	device, err := adapter.RequestDevice(&wgpu.DeviceDescriptor{RequiredFeatures: features})
	if err != nil {
		t.Skipf("no device: %v", err)
	}
	t.Cleanup(device.Release)
	return device
}

// quad is a square facing +z, of side 2 at depth z, as vertices.
func quad(z float32) []byte {
	var b []byte
	for _, p := range [][2]float32{{-1, -1}, {1, -1}, {1, 1}, {-1, 1}} {
		for _, x := range []float32{p[0], p[1], z, 0, 0, 1, (p[0] + 1) / 2, (1 - p[1]) / 2} {
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(x))
		}
	}
	return b
}

var quadIndices = []uint32{0, 1, 2, 0, 2, 3}

func solid(n int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	return img
}

// TestSharedData: meshes made before the shared buffers, records and
// texture arrays grow draw as they did after; meshes removed give their
// room back.
func TestSharedData(t *testing.T) {
	device := testDevice(t)
	r, err := New(device, device.Queue(), gputypes.TextureFormatRGBA8Unorm, Options{TextureSize: 16})
	if err != nil {
		t.Fatal(err)
	}
	matte := Material{Tint: [4]float32{1, 1, 1, 1}, Wrap: 0.2}
	red := matte
	red.Texture = solid(8, color.RGBA{255, 0, 0, 255}) // scaled up
	first, err := r.AddMesh("red", 4, quadIndices, red)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.UploadVertices(first, quad(0)); err != nil {
		t.Fatal(err)
	}
	// Enough to grow everything: vertices, indices, records and layers.
	var filler []*Mesh
	for i := range 70 {
		m := matte
		if i < 6 {
			m.Texture = solid(32, color.RGBA{0, 0, 255, 255}) // scaled down
		}
		n := 4
		if i == 0 {
			n = 70000
		}
		f, err := r.AddMesh("filler", n, make([]uint32, 4000), m)
		if err != nil {
			t.Fatal(err)
		}
		f.Visible = false
		filler = append(filler, f)
	}
	if r.vertices.gen < 2 || r.indices.gen < 2 || r.records.gen < 2 || r.albedo.gen < 2 {
		t.Errorf("generations %d %d %d %d: something didn't grow", r.vertices.gen, r.indices.gen, r.records.gen, r.albedo.gen)
	}
	green := matte
	green.Tint = [4]float32{0, 1, 0, 1}
	second, err := r.AddMesh("green", 4, quadIndices, green)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.UploadVertices(second, quad(0)); err != nil {
		t.Fatal(err)
	}

	view := View{Eye: [3]float64{0, 0, 3}, Right: [3]float64{1, 0, 0}, Up: [3]float64{0, 1, 0}, Back: [3]float64{0, 0, 1}, FovY: 0.8,
		Key: [3]float64{0, 0, 1}, Fill: [3]float64{0, 0, 1}}
	centre := func() color.RGBA {
		t.Helper()
		img, err := r.Capture(16, 16, func(enc *wgpu.CommandEncoder, target *wgpu.TextureView) error {
			return r.Draw(enc, target, 16, 16, Viewport{W: 16, H: 16}, &view)
		})
		if err != nil {
			t.Fatal(err)
		}
		return img.RGBAAt(8, 8)
	}
	second.Visible = false
	if c := centre(); c.R < 100 || c.G > c.R/4 || c.B > c.R/4 {
		t.Errorf("the first mesh is %v, not red", c)
	}
	first.Visible, second.Visible = false, true
	if c := centre(); c.G < 100 || c.R > c.G/4 || c.B > c.G/4 {
		t.Errorf("the second mesh is %v, not green", c)
	}

	// Removed meshes give their room back, a few frames later.
	free := func(a *arena) (n uint64) {
		for _, f := range a.spans.free {
			n += f[1] - f[0]
		}
		return n
	}
	before := free(r.vertices)
	for _, f := range filler {
		r.RemoveMesh(f)
	}
	for range 4 {
		r.Collect()
	}
	if got := free(r.vertices) - before; got != 70000+69*4 {
		t.Errorf("%d vertices given back, want %d", got, 70000+69*4)
	}
	if len(r.albedo.free) != 6 {
		t.Errorf("%d albedo layers given back, want 6", len(r.albedo.free))
	}
	// The green mesh, made after the fillers, splits the room in two.
	if len(r.vertices.spans.free) != 2 {
		t.Errorf("free vertex ranges %v, want two", r.vertices.spans.free)
	}
}

// TestSpans: ranges are taken first fit and merge when given back.
func TestSpans(t *testing.T) {
	var s spans
	s.release(0, 100)
	a, _ := s.alloc(10)
	b, _ := s.alloc(20)
	c, _ := s.alloc(30)
	if a != 0 || b != 10 || c != 30 {
		t.Fatalf("got %d %d %d", a, b, c)
	}
	s.release(b, 20)
	if d, _ := s.alloc(15); d != 10 {
		t.Errorf("first fit at %d, want 10", d)
	}
	if _, ok := s.alloc(41); ok {
		t.Error("41 fit in 40")
	}
	s.release(10, 15)
	s.release(a, 10)
	s.release(c, 30)
	if len(s.free) != 1 || s.free[0] != [2]uint64{0, 100} {
		t.Errorf("free %v after giving all back", s.free)
	}
}

// TestFitImage: scaling keeps a solid colour, through sRGB.
func TestFitImage(t *testing.T) {
	for _, n := range []int{3, 16, 64} {
		img := fitImage(solid(n, color.RGBA{200, 100, 50, 255}), 16, true)
		if b := img.Bounds(); b.Dx() != 16 || b.Dy() != 16 {
			t.Fatalf("%d: size %v", n, b)
		}
		if c := img.RGBAAt(5, 11); c != (color.RGBA{200, 100, 50, 255}) {
			t.Errorf("%d: %v", n, c)
		}
	}
}

// TestRayTraced: the ray tracer draws what the rasterizer does: a
// textured quad, lit, partly behind another; one with holes cut by its
// texture's alpha, and a sheer one; and an overlay over them. The key
// light is about where the eye is, so the shadows the rasterizer lacks
// fall mostly out of sight.
func TestRayTraced(t *testing.T) {
	device := testDevice(t)
	r, err := New(device, device.Queue(), gputypes.TextureFormatRGBA8Unorm, Options{TextureSize: 16})
	if err != nil {
		t.Fatal(err)
	}
	if !r.CanRayTrace() {
		t.Skip("no ray queries")
	}
	checker := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			c := color.RGBA{220, 60, 40, 255}
			if (x/4+y/4)%2 == 0 {
				c = color.RGBA{40, 160, 220, 255}
			}
			checker.SetRGBA(x, y, c)
		}
	}
	add := func(m Material, verts []byte) *Mesh {
		mesh, err := r.AddMesh("quad", 4, quadIndices, m)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.UploadVertices(mesh, verts); err != nil {
			t.Fatal(err)
		}
		return mesh
	}
	add(Material{Tint: [4]float32{1, 1, 1, 1}, Wrap: 0.3, Spec: 0.3, Shininess: 20, Texture: checker}, quad(0))
	// A smaller grey quad in front, tilted.
	var front []byte
	for _, p := range [][3]float32{{-0.5, -0.5, 0.5}, {0.2, -0.5, 1}, {0.2, 0.2, 1}, {-0.5, 0.2, 0.5}} {
		for _, x := range []float32{p[0], p[1], p[2], 0.58, 0, 0.81, 0, 0} {
			front = binary.LittleEndian.AppendUint32(front, math.Float32bits(x))
		}
	}
	add(Material{Tint: [4]float32{0.6, 0.6, 0.6, 1}, Wrap: 0.1, Spec: 0.5, Shininess: 40}, front)
	// A cutout: its texture's left half transparent.
	half := solid(16, color.RGBA{250, 250, 120, 255})
	for y := range 16 {
		for x := range 8 {
			half.Pix[y*half.Stride+4*x+3] = 0
		}
	}
	add(Material{Tint: [4]float32{1, 1, 1, 1}, AlphaCutoff: 0.5, Texture: half}, shifted(quad(0.3), -0.8, -0.9, 0.45))
	// A sheer layer over the checker's right side.
	add(Material{Tint: [4]float32{0.2, 0.9, 0.3, 1}, Sheer: 0.5, Wrap: 0.2}, shifted(quad(0.6), 0.55, 0.1, 0.4))
	over := add(Material{Tint: [4]float32{1, 0.5, 0, 1}}, quad(-1))
	over.Overlay = true
	// Shrink the overlay to a corner.
	var small []byte
	for _, p := range [][2]float32{{0.6, 0.6}, {0.9, 0.6}, {0.9, 0.9}, {0.6, 0.9}} {
		for _, x := range []float32{p[0], p[1], 0, 0, 0, 1, 0, 0} {
			small = binary.LittleEndian.AppendUint32(small, math.Float32bits(x))
		}
	}
	if err := r.UploadVertices(over, small); err != nil {
		t.Fatal(err)
	}

	view := View{Eye: [3]float64{0.3, 0.2, 3}, Right: [3]float64{1, 0, 0}, Up: [3]float64{0, 1, 0}, Back: [3]float64{0, 0, 1}, FovY: 0.9,
		Key: [3]float64{0.1, 0.07, 1}, Fill: [3]float64{0.7, -0.1, 0.5}}
	const w, h = 64, 48
	frame := func(traced bool) *image.RGBA {
		t.Helper()
		if err := r.SetRayTraced(traced); err != nil {
			t.Fatal(err)
		}
		img, err := r.Capture(w, h, func(enc *wgpu.CommandEncoder, target *wgpu.TextureView) error {
			return r.Draw(enc, target, w, h, Viewport{X: 0, Y: 0, W: w, H: h}, &view)
		})
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	raster := frame(false)
	frame(true)
	traced := frame(true) // a scene built before, drawn again
	// The two differ where texture filtering does (the rays sample the
	// top mip level) and along edges.
	bad := 0
	for y := range h {
		for x := range w {
			a, b := raster.RGBAAt(x, y), traced.RGBAAt(x, y)
			d := max(absDiff(a.R, b.R), absDiff(a.G, b.G), absDiff(a.B, b.B))
			if d > 24 {
				bad++
			}
		}
	}
	if bad > w*h/20 {
		t.Errorf("%d of %d pixels differ", bad, w*h)
		writePNG(t, "raster.png", raster)
		writePNG(t, "traced.png", traced)
	}
}

// shifted is quad vertices moved by (dx, dy) and scaled about their
// centre by k.
func shifted(b []byte, dx, dy, k float32) []byte {
	out := slices.Clone(b)
	for v := 0; v < len(out); v += VertexStride {
		for c, d := range []float32{dx, dy} {
			x := math.Float32frombits(binary.LittleEndian.Uint32(out[v+4*c:]))
			binary.LittleEndian.PutUint32(out[v+4*c:], math.Float32bits(x*k+d))
		}
	}
	return out
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

// writePNG saves img in $FIGURERENDER_OUT, if set, for looking at.
func writePNG(t *testing.T, name string, img image.Image) {
	t.Helper()
	dir := os.Getenv("FIGURERENDER_OUT")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}
