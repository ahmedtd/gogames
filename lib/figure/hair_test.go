package figure

import (
	"testing"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// TestHairColor: the presets run from black to grey in lightness, red is
// the reddest, and grey nearly neutral.
func TestHairColor(t *testing.T) {
	lum := func(c [3]float64) float64 { return 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2] }
	order := []struct {
		name string
		c    [3]float64
	}{{"black", BlackHair}, {"dark brown", DarkBrownHair}, {"brown", BrownHair}, {"blonde", BlondeHair}, {"grey", GreyHair}}
	for i := 1; i < len(order); i++ {
		if lum(order[i].c) <= lum(order[i-1].c) {
			t.Errorf("%s (%.3f) is no lighter than %s (%.3f)", order[i].name, lum(order[i].c), order[i-1].name, lum(order[i-1].c))
		}
	}
	red := func(c [3]float64) float64 { return c[0] / c[1] }
	for _, o := range order {
		if red(RedHair) <= red(o.c) {
			t.Errorf("red hair (%.2f) is no redder than %s (%.2f)", red(RedHair), o.name, red(o.c))
		}
	}
	if g := GreyHair; g[2] < 0.85*g[0] {
		t.Errorf("grey hair is %v, not near neutral", g)
	}
}

// TestHairTexture: a style's grey texture averages one half over its
// solid texels, linear, and keeps the texture's alpha.
func TestHairTexture(t *testing.T) {
	a := testAssets(t)
	for _, n := range []string{"long01", "afro01", "short02"} {
		h, err := a.Hair(mh.Hair, n)
		if err != nil {
			t.Fatal(err)
		}
		var sum float64
		var k int
		for i := 0; i < len(h.Texture.Pix); i += 4 {
			px := h.Texture.Pix[i : i+4]
			if px[0] != px[1] || px[1] != px[2] {
				t.Fatalf("%s: texel %d is not grey: %v", n, i/4, px)
			}
			if px[3] >= 128 {
				sum += srgbToLinear(px[0])
				k++
			}
		}
		// Within the 8-bit encoding's rounding.
		if mean := sum / float64(k); mean < 0.49 || mean > 0.51 {
			t.Errorf("%s: solid texels average %.3f", n, mean)
		}
	}
	if h, _ := a.Hair(mh.Hair, "afro01"); !h.Curly {
		t.Error("afro01 isn't curly")
	}
	if h, _ := a.Hair(mh.Hair, "long01"); h.Curly {
		t.Error("long01 is curly")
	}
}
