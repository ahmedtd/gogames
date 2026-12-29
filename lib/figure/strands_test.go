package figure

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"testing"
	"time"

	"github.com/gogpu/wgpu"

	fr "github.com/ahmedtd/gogames/lib/figurerender"
	"github.com/ahmedtd/gogames/lib/hairstyle"
)

// TestStyle grows the checked-in styles on a figure, walks it, and checks
// the cards the GPU places are where Strands.Place puts them.
// HAIRSTYLE_CAPTURE, set to a directory, writes each style's frame there.
func TestStyle(t *testing.T) {
	a := testAssets(t)
	r := testRenderer(t, a)
	// bob is long, cut at the chin and lower in front; ponytail long,
	// tied low on the back of the head.
	for _, name := range []string{"long", "short", "bob", "ponytail"} {
		file := name
		if name == "bob" || name == "ponytail" {
			file = "long"
		}
		st, err := hairstyle.Load("../../data/hairstyles/" + file + ".json")
		if err != nil {
			t.Fatal(err)
		}
		switch name {
		case "bob":
			st.Regions[0].Cuts = []hairstyle.Cut{{Height: -0.1, Tilt: 15}}
		case "ponytail":
			st.Ties = []hairstyle.Tie{{Regions: []int{0}, At: [2]float64{0.70, 0.215}, Radius: 0.012}}
		}
		start := time.Now()
		f, err := New(r, a, "figure", Spec{Body: map[string]float64{"macrodetails/Gender": 0}, Style: st,
			Eyebrows: "eyebrow001", Eyelashes: "eyelashes01"})
		if err != nil {
			t.Fatal(err)
		}
		g := f.style.s.G
		n := 0
		for _, grp := range g.Groups {
			n += len(grp.Src)
		}
		t.Logf("%s: %d guides, %d cards' vertices, figure made in %v", name, len(g.Guides), n, time.Since(start).Round(time.Millisecond))
		walk, _ := PoseByName("walk")
		relaxed, _ := PoseByName("relaxed")
		turn := yaw(0.6, 0, 0)
		for frame := range 10 {
			pose, err := f.Pose(Blend(relaxed, walk, float64(frame)/9))
			if err != nil {
				t.Fatal(err)
			}
			f.Step(1.0/60, pose, turn)
			if err := f.Upload(); err != nil {
				t.Fatal(err)
			}
		}
		view := fr.View{Eye: [3]float64{0, 1.55, 0.9}, Right: [3]float64{1, 0, 0}, Up: [3]float64{0, 1, 0}, Back: [3]float64{0, 0, 1},
			FovY: 0.5, Key: [3]float64{-0.4, 0.8, 0.5}, Fill: [3]float64{0.7, -0.1, 0.5}}
		const w, h = 480, 480
		img, err := r.Capture(w, h, func(enc *wgpu.CommandEncoder, target *wgpu.TextureView) error {
			return r.Draw(enc, target, w, h, fr.Viewport{W: w, H: h}, &view)
		})
		if err != nil {
			t.Fatal(err)
		}
		if dir := os.Getenv("HAIRSTYLE_CAPTURE"); dir != "" {
			out, err := os.Create(fmt.Sprintf("%s/style_%s.png", dir, name))
			if err != nil {
				t.Fatal(err)
			}
			png.Encode(out, img)
			out.Close()
		}
		// The cards on the guides as the last step simulated them.
		s := f.style.s
		x := s.Place(nil)
		for i, m := range f.style.meshes {
			compareVertices(t, fmt.Sprintf("%s colour %d", name, i), r, m, s.Topology(i).Pack(x, 0))
		}
		f.Remove()
	}
	r.Collect()
}

// TestTintScalp: a region tints the skin under it by its Scalp; at 0 it
// leaves the skin as it is.
func TestTintScalp(t *testing.T) {
	base := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for i := range base.Pix {
		base.Pix[i] = 200
	}
	st := &hairstyle.Style{Version: hairstyle.Version, Name: "t", Crown: [2]float64{0.5, 0.5}, Regions: []hairstyle.Region{{
		Name: "r", Length: 0.1, Melanin: [2]float64{8, 0}, Scalp: 0.9,
		Strokes: []hairstyle.Stroke{{Radius: 0.1, Points: [][2]float64{{0.5, 0.5}}}},
	}}}
	at := 4 * (32*64 + 32) // the stroke's middle
	if got := TintScalp(base, st).Pix[at]; got > 100 {
		t.Errorf("tinted black at 90%%: %d", got)
	}
	st.Regions[0].Scalp = 0
	if got := TintScalp(base, st).Pix[at]; got != 200 {
		t.Errorf("tint 0: %d, want 200", got)
	}
}
