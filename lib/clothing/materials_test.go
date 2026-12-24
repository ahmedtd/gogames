package clothing

import (
	"strings"
	"testing"
)

func TestMaterialSpec(t *testing.T) {
	green := [3]float64{0.1, 0.4, 0.05}
	sp, ok := Material{Kind: Canvas, Color: green}.Spec()
	if !ok || sp.Color != green || sp.Name != Canvas {
		t.Fatalf("canvas spec %v %v", sp.Color, ok)
	}
	// Canvas thread is dyed a shade of the cloth.
	for i := range 3 {
		if want := green[i] * sp.Stitch.Tone; sp.Stitch.Color[i] != want {
			t.Errorf("thread %v, want a %g shade of %v", sp.Stitch.Color, sp.Stitch.Tone, green)
			break
		}
	}
	// Leather's thread contrasts whatever its colour.
	lk, _ := MaterialKind(Leather)
	if sp, _ := (Material{Kind: Leather, Color: green}).Spec(); sp.Stitch.Color != lk.Stitch.Color {
		t.Errorf("leather thread %v, want %v", sp.Stitch.Color, lk.Stitch.Color)
	}
	if _, ok := (Material{Kind: "felt"}).Spec(); ok {
		t.Error("an unknown kind has a spec")
	}
	for _, k := range MaterialKinds {
		if _, ok := MaterialKind(k); !ok {
			t.Errorf("kind %s is not in the table", k)
		}
	}
}

func TestValidateMaterials(t *testing.T) {
	for _, c := range []struct {
		m    Material
		want string
	}{
		{Material{Kind: "felt"}, "unknown kind"},
		{Material{Kind: Canvas, Color: [3]float64{0.5, 1.2, 0}}, "colour"},
		{Material{Kind: Canvas, Color: [3]float64{-0.1, 0, 0}}, "colour"},
	} {
		p := &Pattern{Materials: []Material{c.m}}
		if err := p.Validate(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v, want %q", c.m, err, c.want)
		}
	}
}

// TestDressColors: two canvas materials in different colours make two
// cloth parts in their colours, with thread to match each.
func TestDressColors(t *testing.T) {
	_, ss := testSurfaces(t)
	s := ss["female"]
	p := seamTop(s) // two materials, sewn, hems stitched
	red, blue := [3]float64{0.5, 0.02, 0.02}, [3]float64{0.02, 0.05, 0.5}
	p.Materials = []Material{{Kind: Canvas, Color: red}, {Kind: Canvas, Color: blue}}
	g, err := Conform(p, s)
	if err != nil {
		t.Fatal(err)
	}
	d := g.Dress()
	var cloth [][3]float64
	threads := 0
	for _, dp := range d.Parts {
		switch dp.Kind {
		case Canvas:
			cloth = append(cloth, dp.Color)
		case Thread:
			threads++
			if dp.Color != scale3(red, 0.6) && dp.Color != scale3(blue, 0.6) {
				t.Errorf("thread %v matches neither cloth", dp.Color)
			}
		}
	}
	if len(cloth) != 2 || cloth[0] != red || cloth[1] != blue {
		t.Errorf("cloth parts %v, want red then blue", cloth)
	}
	if threads == 0 {
		t.Error("no thread")
	}
}

func scale3(c [3]float64, f float64) [3]float64 { return [3]float64{c[0] * f, c[1] * f, c[2] * f} }
