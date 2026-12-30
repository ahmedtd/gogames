package figure

import (
	"encoding/binary"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	fr "github.com/ahmedtd/gogames/lib/figurerender"
	"github.com/ahmedtd/gogames/lib/hairstyle"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/vec3"
	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

var (
	assetsOnce sync.Once
	assets     *Assets
	assetsErr  error
)

func testAssets(t testing.TB) *Assets {
	t.Helper()
	assetsOnce.Do(func() { assets, assetsErr = LoadAssets("", AssetOptions{}) })
	if assetsErr != nil {
		t.Skipf("no MakeHuman data: %v", assetsErr)
	}
	return assets
}

func testRenderer(t *testing.T, a *Assets) *fr.Renderer {
	t.Helper()
	device, release, err := fr.HeadlessDevice()
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(release)
	r, err := fr.New(device, device.Queue(), gputypes.TextureFormatRGBA8UnormSrgb, fr.Options{TextureSize: a.TextureSize()})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func garments(names ...string) []string {
	var out []string
	for _, n := range names {
		out = append(out, filepath.Join("..", "..", "data", "garments", n+".garment"))
	}
	return out
}

// yaw turns about +y by a, then moves to (x, 0, z).
func yaw(a, x, z float64) mh.Affine {
	return mh.Affine{R: mh.AxisAngle(vec3.T{0, 1, 0}, a), T: vec3.T{x, 0, z}}
}

// TestFigure places two dressed figures, steps them on their own
// goroutines, and checks the skin and the skirt are where they were
// placed, on the floor, and drawn. The third is a man on MakeHuman's male
// skin, so the garments must fit a skin they were not authored on.
func TestFigure(t *testing.T) {
	a := testAssets(t)
	r := testRenderer(t, a)
	style := func(name string) *hairstyle.Style {
		st, err := hairstyle.Load("../../data/hairstyles/" + name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	specs := []Spec{
		{Body: mh.Values{"macrodetails/Gender": 0}, Garments: garments("dirndltop", "pleatedskirt"),
			Style: style("long"), Eyebrows: "eyebrow001", Eyelashes: "eyelashes01", HairColor: BlondeHair},
		{Body: mh.Values{"macrodetails/Gender": 0, "macrodetails/Age": 0.8, "skin/melanin": 1}, Garments: garments("lacedbodice", "skirt"),
			Style: style("short"), HairColor: BlackHair},
		{Body: mh.Values{"macrodetails/Gender": 1}, Skin: "male_generic", Garments: garments("skirt")},
	}
	places := []mh.Affine{yaw(0, -0.6, 0), yaw(math.Pi/2, 0.6, 0), yaw(math.Pi, 0, 1.5)}
	var figs []*Figure
	for i, s := range specs {
		f, err := New(r, a, "figure", s)
		if err != nil {
			t.Fatal(err)
		}
		if len(f.drapes) == 0 {
			t.Fatalf("figure %d: no drapes", i)
		}
		if want := len(slices.DeleteFunc([]string{s.Eyebrows, s.Eyelashes}, func(n string) bool { return n == "" })); len(f.hair) != want {
			t.Fatalf("figure %d: %d eyebrow and eyelash meshes, want %d", i, len(f.hair), want)
		}
		if (f.style != nil) != (s.Style != nil) {
			t.Fatalf("figure %d: style grown %v, given %v", i, f.style != nil, s.Style != nil)
		}
		skin, _ := a.Skin(s.Skin)
		if n := len(f.restSkin); n != len(skin.Proxy.Verts) {
			t.Fatalf("figure %d: %d skin vertices, want %s's %d", i, n, skin.Name, len(skin.Proxy.Verts))
		}
		figs = append(figs, f)
	}
	walk, _ := PoseByName("walk")
	relaxed, _ := PoseByName("relaxed")
	for frame := range 40 {
		var wg sync.WaitGroup
		for i, f := range figs {
			g, err := f.Pose(Blend(relaxed, walk, float64(frame)/39))
			if err != nil {
				t.Fatal(err)
			}
			wg.Go(func() { f.Step(1.0/60, g, places[i]) })
		}
		wg.Wait()
		for _, f := range figs {
			if err := f.Upload(); err != nil {
				t.Fatal(err)
			}
		}
	}
	for i, f := range figs {
		f.skinS.pose(f.xf) // as the GPU poses it
		lo, x := math.Inf(1), 0.0
		for _, p := range f.skinS.posed {
			lo = min(lo, p[1])
			x += p[0]
		}
		x /= float64(len(f.skinS.posed))
		if lo < -0.01 || lo > 0.05 {
			t.Errorf("figure %d: lowest skin at %.3f m, not on the floor", i, lo)
		}
		if math.Abs(x-places[i].T[0]) > 0.15 {
			t.Errorf("figure %d: skin centred at x %.3f, placed at %.3f", i, x, places[i].T[0])
		}
		for _, d := range f.drapes {
			for _, p := range d.x {
				if p[1] < -0.002 || math.Abs(p[0]-places[i].T[0]) > 0.6 {
					t.Fatalf("figure %d: drape particle at %v", i, p)
				}
			}
		}
	}

	view := fr.View{Eye: [3]float64{0, 1, 4}, Right: [3]float64{1, 0, 0}, Up: [3]float64{0, 1, 0}, Back: [3]float64{0, 0, 1},
		FovY: 0.7, Key: [3]float64{-0.4, 0.8, 0.5}, Fill: [3]float64{0.7, -0.1, 0.5}}
	view.Eye[1] = 0.9
	const w, h = 320, 240
	img, err := r.Capture(w, h, func(enc *wgpu.CommandEncoder, target *wgpu.TextureView) error {
		return r.Draw(enc, target, w, h, fr.Viewport{W: w, H: h}, &view)
	})
	if err != nil {
		t.Fatal(err)
	}
	// The drapes made on the GPU are as the CPU makes them.
	for i, f := range figs {
		for _, d := range f.drapes {
			fine := d.rig.FineVerts(d.x, d.rest, nil)
			fineN := d.rig.FineNormals(fine, nil)
			want := DrapeVertices(nil, d.rig, fine, fineN, 0)
			for _, m := range d.meshes {
				compareVertices(t, fmt.Sprintf("figure %d drape", i), r, m, want)
			}
			for _, p := range d.parts {
				compareVertices(t, fmt.Sprintf("figure %d drape part %s", i, p.dress.Kind), r, p.mesh, p.topo.Pack(p.dress.Place(fine, fineN), 0))
			}
		}
	}
	// The hair's cards on the GPU are as the CPU places them: TestStyle.
	bg := img.RGBAAt(2, 2)
	for i, f := range figs {
		// The middle of each figure, its hips, on screen.
		sx := int(float64(w)/2 + places[i].T[0]/(4*math.Tan(0.35))*float64(h)/2)
		if c := img.RGBAAt(sx, h/2); c == bg {
			t.Errorf("figure %d: background at its middle (%d, %d)", i, sx, h/2)
		}
		f.Remove()
	}
	r.Collect()
}

// BenchmarkStep steps a figure in a skirt through a turn.
func BenchmarkStep(b *testing.B) {
	t := &testing.T{}
	a := testAssets(t)
	if a == nil {
		b.Skip("no MakeHuman data")
	}
	device, release, err := fr.HeadlessDevice()
	if err != nil {
		b.Skip(err)
	}
	defer release()
	r, err := fr.New(device, device.Queue(), gputypes.TextureFormatRGBA8UnormSrgb, fr.Options{TextureSize: a.TextureSize()})
	if err != nil {
		b.Fatal(err)
	}
	f, err := New(r, a, "bench", Spec{Body: mh.Values{"macrodetails/Gender": 0}, Garments: garments("dirndltop", "pleatedskirt")})
	if err != nil {
		b.Fatal(err)
	}
	walk, _ := PoseByName("walk")
	g, err := f.Pose(walk)
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := range b.N {
		f.Step(1.0/60, g, yaw(0.01*float64(i), 0, 0))
	}
}

// compareVertices checks mesh m's vertices on the GPU against want:
// positions to a tenth of a millimetre, normals to a degree, but for a
// few normals of slivers.
func compareVertices(t *testing.T, what string, r *fr.Renderer, m *fr.Mesh, want []byte) {
	t.Helper()
	got, err := r.ReadVertices(m)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("%s: %d bytes of vertices, want %d", what, len(got), len(want))
	}
	fl := func(b []byte, i int) float64 {
		return float64(math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:])))
	}
	n := len(want) / fr.VertexStride
	badN := 0
	for v := range n {
		for c := range 8 {
			g, w := fl(got, 8*v+c), fl(want, 8*v+c)
			tol := 1e-4
			if c >= 3 && c < 6 {
				tol = 0.02
			}
			if math.Abs(g-w) > tol {
				if c >= 3 && c < 6 {
					badN++
					break
				}
				t.Fatalf("%s: vertex %d of %d, float %d: %g, want %g", what, v, n, c, g, w)
			}
		}
	}
	if badN > n/1000 {
		t.Errorf("%s: %d of %d normals off", what, badN, n)
	}
}
