package figurerender

import (
	"encoding/binary"
	"fmt"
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

// testDevice is a headless device, with ray queries if the
// adapter has them, or skips the test without one.
func testDevice(t *testing.T) *wgpu.Device {
	t.Helper()
	device, release, err := HeadlessDevice()
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(release)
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

// readVertices reads mesh m's vertices back from the GPU.
func readVertices(t *testing.T, r *Renderer, m *Mesh) []float32 {
	t.Helper()
	b, err := r.ReadVertices(m)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return out
}

// TestSkin skins a quad by two bones on the GPU, checks its vertices
// against the same skinning on the CPU, and draws it, rastered and
// traced, as a quad uploaded posed is drawn.
func TestSkin(t *testing.T) {
	device := testDevice(t)
	r, err := New(device, device.Queue(), gputypes.TextureFormatRGBA8Unorm, Options{TextureSize: 16})
	if err != nil {
		t.Fatal(err)
	}
	mat := Material{Tint: [4]float32{0.8, 0.5, 0.3, 1}, Wrap: 0.2, Spec: 0.3, Shininess: 20}
	m, err := r.AddMesh("skinned", 4, quadIndices, mat)
	if err != nil {
		t.Fatal(err)
	}
	bones, err := r.AddBones(3)
	if err != nil {
		t.Fatal(err)
	}
	// The bottom two vertices follow bone 1; the top two are half bone 1,
	// half bone 2.
	inf := make([]Influence, 4*MaxInfluences)
	for v := range 4 {
		inf[v*MaxInfluences] = Influence{Bone: 1, Weight: 1}
		if v >= 2 {
			inf[v*MaxInfluences] = Influence{Bone: 1, Weight: 0.5}
			inf[v*MaxInfluences+3] = Influence{Bone: 2, Weight: 0.5}
		}
	}
	rest := quad(0)
	if err := r.SetSkin(m, bones, rest, inf); err != nil {
		t.Fatal(err)
	}
	c, s := float32(math.Cos(0.6)), float32(math.Sin(0.6))
	xf := []BoneTransform{
		{1, 0, 0, 9, 0, 1, 0, 9, 0, 0, 1, 9}, // unused
		{1, 0, 0, 0.1, 0, 1, 0, -0.2, 0, 0, 1, 0},
		{c, 0, s, 0, 0, 1, 0, 0.3, -s, 0, c, 0}, // turned about y
	}
	if err := r.SetBones(bones, xf); err != nil {
		t.Fatal(err)
	}
	// The same on the CPU.
	var want []byte
	for v := range 4 {
		var t3 [12]float32
		for k := range MaxInfluences {
			in := inf[v*MaxInfluences+k]
			for j := range t3 {
				t3[j] += xf[in.Bone][j] * in.Weight
			}
		}
		f := func(i int) float32 {
			return math.Float32frombits(binary.LittleEndian.Uint32(rest[v*VertexStride+4*i:]))
		}
		p, n := [3]float32{f(0), f(1), f(2)}, [3]float32{f(3), f(4), f(5)}
		var q, nn [3]float32
		for row := range 3 {
			q[row] = t3[4*row]*p[0] + t3[4*row+1]*p[1] + t3[4*row+2]*p[2] + t3[4*row+3]
			nn[row] = t3[4*row]*n[0] + t3[4*row+1]*n[1] + t3[4*row+2]*n[2]
		}
		l := float32(math.Sqrt(float64(nn[0]*nn[0] + nn[1]*nn[1] + nn[2]*nn[2])))
		for _, x := range []float32{q[0], q[1], q[2], nn[0] / l, nn[1] / l, nn[2] / l, f(6), f(7)} {
			want = binary.LittleEndian.AppendUint32(want, math.Float32bits(x))
		}
	}
	posed, err := r.AddMesh("uploaded", 4, quadIndices, mat)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.UploadVertices(posed, want); err != nil {
		t.Fatal(err)
	}
	view := View{Eye: [3]float64{0, 0, 4}, Right: [3]float64{1, 0, 0}, Up: [3]float64{0, 1, 0}, Back: [3]float64{0, 0, 1},
		FovY: 0.8, Key: [3]float64{-0.3, 0.5, 0.8}, Fill: [3]float64{0.5, 0, 0.8}}
	draw := func() *image.RGBA {
		img, err := r.Capture(64, 64, func(enc *wgpu.CommandEncoder, target *wgpu.TextureView) error {
			return r.Draw(enc, target, 64, 64, Viewport{W: 64, H: 64}, &view)
		})
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	posed.Visible = false
	modes := []bool{false}
	if r.CanRayTrace() {
		modes = append(modes, true)
	}
	for _, traced := range modes {
		if err := r.SetRayTraced(traced); err != nil {
			t.Fatal(err)
		}
		bones.dirty = true // pose again, in this mode's frame
		m.Visible, posed.Visible = true, false
		got := draw()
		m.Visible, posed.Visible = false, true
		ref := draw()
		if !slices.Equal(got.Pix, ref.Pix) {
			t.Errorf("traced %v: the skinned quad draws unlike the uploaded one", traced)
		}
		if c := got.RGBAAt(32, 32); c.R < 60 {
			t.Errorf("traced %v: centre %v, not the quad", traced, c)
		}
	}
	gotV, wantV := readVertices(t, r, m), readVertices(t, r, posed)
	for i := range wantV {
		if d := gotV[i] - wantV[i]; d > 1e-5 || d < -1e-5 {
			t.Fatalf("vertex %d float %d: %g, want %g", i/8, i%8, gotV[i], wantV[i])
		}
	}
	// New bones pose it again.
	xf[1][3] = 0.5
	if err := r.SetBones(bones, xf); err != nil {
		t.Fatal(err)
	}
	draw()
	if got := readVertices(t, r, m); math.Abs(float64(got[0]-(-1+0.5))) > 1e-5 {
		t.Errorf("moved: x %g, want -0.5", got[0])
	}
}

// TestFringe: a fringed cutout (hair) is solid where its texture's alpha
// is at the cutoff or above, clear below its floor, and blended by its
// alpha between, raster and ray traced alike.
func TestFringe(t *testing.T) {
	device := testDevice(t)
	r, err := New(device, device.Queue(), gputypes.TextureFormatRGBA8Unorm, Options{TextureSize: 16})
	if err != nil {
		t.Fatal(err)
	}
	// Three bands across: clear, fringe (alpha 0.3) and solid.
	tex := solid(16, color.RGBA{230, 200, 150, 255})
	for y := range 16 {
		for x := range 16 {
			a := uint8(255)
			switch {
			case x < 6:
				a = 0
			case x < 11:
				a = 77
			}
			tex.Pix[y*tex.Stride+4*x+3] = a
		}
	}
	mesh, err := r.AddMesh("hair", 4, quadIndices, Material{Tint: [4]float32{1, 1, 1, 1}, AlphaCutoff: 0.6, Fringe: 0.1,
		Grain: GrainHair, Wrap: 0.3, Spec: 0.12, Shininess: 60, HairShift: 0.1, Texture: tex})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.UploadVertices(mesh, quad(0)); err != nil {
		t.Fatal(err)
	}
	view := View{Eye: [3]float64{0, 0, 3}, Right: [3]float64{1, 0, 0}, Up: [3]float64{0, 1, 0}, Back: [3]float64{0, 0, 1}, FovY: 0.9,
		Key: [3]float64{0.3, 0.5, 1}, Fill: [3]float64{-0.7, -0.1, 0.5}}
	const w, h = 64, 48
	check := func(traced bool) {
		if traced && !r.CanRayTrace() {
			return
		}
		if err := r.SetRayTraced(traced); err != nil {
			t.Fatal(err)
		}
		img, err := r.Capture(w, h, func(enc *wgpu.CommandEncoder, target *wgpu.TextureView) error {
			return r.Draw(enc, target, w, h, Viewport{X: 0, Y: 0, W: w, H: h}, &view)
		})
		if err != nil {
			t.Fatal(err)
		}
		// The bands' middles: u 0.17, 0.53 and 0.85 across the quad.
		bg, mid, full := img.RGBAAt(2, 2), img.RGBAAt(33, 24), img.RGBAAt(44, 24)
		if clear := img.RGBAAt(21, 24); clear != bg {
			t.Errorf("traced %v: the clear band is %v, not the background %v", traced, clear, bg)
		}
		// The rays blend in linear light, then encode gamma; the
		// rasterizer, drawing to this target (not sRGB), blends the
		// encoded values.
		lin := func(c uint8) float64 {
			if traced {
				return math.Pow(float64(c)/255, 2.2)
			}
			return float64(c) / 255
		}
		f := (lin(mid.R) - lin(bg.R)) / (lin(full.R) - lin(bg.R))
		t.Logf("traced %v: background %v, fringe %v, solid %v: the fringe %.2f of the way", traced, bg, mid, full, f)
		if full.R < bg.R+60 || math.Abs(f-0.3) > 0.1 {
			t.Errorf("traced %v: the fringe is %.2f of the way from the background to the solid band", traced, f)
			writePNG(t, fmt.Sprintf("fringe_%v.png", traced), img)
		}
	}
	check(false)
	check(true)
}

// TestSetMaterial: a mesh's tint changes in place, keeping its texture,
// and its kind of surface can't change.
func TestSetMaterial(t *testing.T) {
	device := testDevice(t)
	r, err := New(device, device.Queue(), gputypes.TextureFormatRGBA8Unorm, Options{TextureSize: 16})
	if err != nil {
		t.Fatal(err)
	}
	mat := Material{Tint: [4]float32{1, 0, 0, 1}, Texture: solid(16, color.RGBA{255, 255, 255, 255})}
	mesh, err := r.AddMesh("quad", 4, quadIndices, mat)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.UploadVertices(mesh, quad(0)); err != nil {
		t.Fatal(err)
	}
	view := View{Eye: [3]float64{0, 0, 3}, Right: [3]float64{1, 0, 0}, Up: [3]float64{0, 1, 0}, Back: [3]float64{0, 0, 1}, FovY: 0.9,
		Key: [3]float64{0, 0, 1}, Fill: [3]float64{0, 0, 1}}
	centre := func() color.RGBA {
		img, err := r.Capture(16, 16, func(enc *wgpu.CommandEncoder, target *wgpu.TextureView) error {
			return r.Draw(enc, target, 16, 16, Viewport{X: 0, Y: 0, W: 16, H: 16}, &view)
		})
		if err != nil {
			t.Fatal(err)
		}
		return img.RGBAAt(8, 8)
	}
	if c := centre(); c.R < 100 || c.B > 40 {
		t.Fatalf("red quad drawn %v", c)
	}
	mat.Tint = [4]float32{0, 0, 1, 1}
	if err := r.SetMaterial(mesh, mat); err != nil {
		t.Fatal(err)
	}
	if c := centre(); c.B < 100 || c.R > 40 {
		t.Errorf("blue quad drawn %v", c)
	}
	mat.Sheer = 0.5
	if err := r.SetMaterial(mesh, mat); err == nil {
		t.Error("an opaque mesh became sheer")
	}
}

// TestNoShadow: ray traced, a quad between the key light and a wall
// shadows it, unless it casts no shadow (Material.NoShadow); either way
// the camera sees it.
func TestNoShadow(t *testing.T) {
	device := testDevice(t)
	// The wall at the centre of the frame, seen from the side, so the
	// small quad in front of it (in the key light's way) is off to the
	// side.
	view := View{Eye: [3]float64{2.4, 0, 3}, Right: [3]float64{0.781, 0, -0.625}, Up: [3]float64{0, 1, 0}, Back: [3]float64{0.625, 0, 0.781}, FovY: 0.9,
		Key: [3]float64{0, 0, 1}, Fill: [3]float64{0, 1, 0}}
	const w, h = 48, 48
	frame := func(blocker bool, noShadow bool) (centre color.RGBA, seen bool) {
		r, err := New(device, device.Queue(), gputypes.TextureFormatRGBA8Unorm, Options{TextureSize: 16})
		if err != nil {
			t.Fatal(err)
		}
		if !r.CanRayTrace() {
			t.Skip("no ray queries")
		}
		if err := r.SetRayTraced(true); err != nil {
			t.Fatal(err)
		}
		add := func(m Material, verts []byte) {
			mesh, err := r.AddMesh("quad", 4, quadIndices, m)
			if err != nil {
				t.Fatal(err)
			}
			if err := r.UploadVertices(mesh, verts); err != nil {
				t.Fatal(err)
			}
		}
		add(Material{Tint: [4]float32{0.8, 0.8, 0.8, 1}}, quad(0))
		if blocker {
			add(Material{Tint: [4]float32{0.1, 0.9, 0.1, 1}, NoShadow: noShadow}, shifted(quad(1), 0, 0, 0.3))
		}
		img, err := r.Capture(w, h, func(enc *wgpu.CommandEncoder, target *wgpu.TextureView) error {
			return r.Draw(enc, target, w, h, Viewport{X: 0, Y: 0, W: w, H: h}, &view)
		})
		if err != nil {
			t.Fatal(err)
		}
		for y := range h {
			for x := range w {
				if c := img.RGBAAt(x, y); c.G > c.R+60 {
					seen = true
				}
			}
		}
		return img.RGBAAt(w/2, h/2), seen
	}
	lit, _ := frame(false, false)
	shadowed, seen1 := frame(true, false)
	unshadowed, seen2 := frame(true, true)
	t.Logf("wall lit %v, behind a quad %v, behind one casting no shadow %v", lit, shadowed, unshadowed)
	if !seen1 || !seen2 {
		t.Errorf("the quad isn't drawn: %v %v", seen1, seen2)
	}
	if int(shadowed.R)+40 > int(lit.R) {
		t.Errorf("the quad doesn't shadow the wall: %v against %v", shadowed, lit)
	}
	if unshadowed != lit {
		t.Errorf("a quad casting no shadow shadows the wall: %v against %v", unshadowed, lit)
	}
}
