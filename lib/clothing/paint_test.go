package clothing

import (
	"image"
	"math"
	"testing"
)

func TestPaintStroke(t *testing.T) {
	l := NewPaintLayer(256)
	if !l.Empty() {
		t.Fatal("new layer is not empty")
	}
	red := [4]float64{0.8, 0.05, 0.05, 1}
	l.Add(&Pattern{Paint: []PaintStroke{{Color: red, Gloss: 0.7, Radius: 0.02, Points: [][2]float64{{0.3, 0.5}, {0.6, 0.5}, {0.6, 0.7}}}}})
	if l.Empty() {
		t.Fatal("stroke painted nothing")
	}
	for _, c := range []struct {
		uv    [2]float64
		cover float64
	}{
		{[2]float64{0.3, 0.5}, 1},   // the start
		{[2]float64{0.45, 0.51}, 1}, // inside the first segment
		{[2]float64{0.6, 0.6}, 1},   // the second
		{[2]float64{0.6, 0.5}, 1},   // the corner, painted by both: once
		{[2]float64{0.45, 0.53}, 0}, // past the radius
		{[2]float64{0.45, 0.4}, 0},  // well off
		{[2]float64{0.3 - 0.03, 0.5}, 0},
	} {
		col, cover, gloss := l.At(c.uv)
		if math.Abs(cover-c.cover) > 1e-6 {
			t.Errorf("at %v: coverage %v, want %v", c.uv, cover, c.cover)
		}
		if c.cover > 0 && (math.Abs(col[0]-red[0]) > 1e-5 || math.Abs(gloss-0.7) > 1e-5) {
			t.Errorf("at %v: colour %v gloss %v", c.uv, col, gloss)
		}
	}
	// The stroke's area is its swept discs': edges antialiased, not
	// doubled where segments overlap.
	area := 0.0
	for i := 3; i < len(l.Pix); i += paintChans {
		area += float64(l.Pix[i])
	}
	area /= float64(l.N * l.N)
	r := 0.02
	lo, hi := 2*r*0.5, 2*r*0.5+math.Pi*r*r
	if area < lo || area > hi {
		t.Errorf("area %.5f, want between %.5f and %.5f", area, lo, hi)
	}

	// Half-opaque paint over it lets half the red through.
	blue := [4]float64{0, 0, 1, 0.5}
	l.Add(&Pattern{Paint: []PaintStroke{{Color: blue, Gloss: 0, Radius: 0.01, Points: [][2]float64{{0.45, 0.5}}}}})
	col, cover, gloss := l.At([2]float64{0.45, 0.5})
	if math.Abs(cover-1) > 1e-6 || math.Abs(col[0]-0.4) > 1e-5 || math.Abs(col[2]-0.525) > 1e-5 || math.Abs(gloss-0.35) > 1e-5 {
		t.Errorf("blue over red: colour %v cover %v gloss %v", col, cover, gloss)
	}
}

func TestPaintPieces(t *testing.T) {
	// A square of two body-paint triangles, and one of leather.
	sq := func(u0, v0, s float64, mat uint16) Piece {
		return Piece{
			UV:     [][2]float64{{u0, v0}, {u0 + s, v0}, {u0 + s, v0 + s}, {u0, v0 + s}},
			Tris:   [][3]int32{{0, 1, 2}, {0, 2, 3}},
			TriMat: []uint16{mat, mat},
			Relax:  []bool{false, false},
		}
	}
	p := &Pattern{Materials: DefaultMaterials(BodyPaint, Leather), Pieces: []Piece{sq(0.2, 0.2, 0.2, 0), sq(0.6, 0.6, 0.2, 1)}}
	l := NewPaintLayer(200)
	l.Add(p)
	spec, _ := MaterialKind(BodyPaint)
	// Solid along the shared diagonal: the triangles' half-covered texels
	// there add up.
	for i := 1; i < 20; i++ {
		f := 0.2 + 0.2*float64(i)/20
		col, cover, gloss := l.At([2]float64{f, f})
		if math.Abs(cover-1) > 1e-6 || math.Abs(col[1]-spec.Color[1]) > 1e-5 || math.Abs(gloss-spec.Gloss) > 1e-5 {
			t.Fatalf("diagonal at %v: colour %v cover %v gloss %v", f, col, cover, gloss)
		}
	}
	if _, cover, _ := l.At([2]float64{0.7, 0.7}); cover != 0 {
		t.Errorf("leather painted: %v", cover)
	}
	if _, cover, _ := l.At([2]float64{0.19, 0.3}); cover != 0 {
		t.Errorf("painted outside the piece: %v", cover)
	}
	area := 0.0
	for i := 3; i < len(l.Pix); i += paintChans {
		area += float64(l.Pix[i])
	}
	area /= float64(l.N * l.N)
	if math.Abs(area-0.04) > 0.001 {
		t.Errorf("area %.5f, want 0.04", area)
	}
}

func TestPaintComposite(t *testing.T) {
	n := 64
	base := image.NewRGBA(image.Rect(0, 0, n, n))
	for i := range base.Pix {
		base.Pix[i] = 188 // sRGB 0.5 linear, about
	}
	l := NewPaintLayer(n)
	l.Add(&Pattern{Paint: []PaintStroke{{Color: [4]float64{1, 0, 0, 0.5}, Gloss: 1, Radius: 0.1, Points: [][2]float64{{0.5, 0.5}}}}})
	albedo, surf := l.Composite(base)
	at := func(img *image.RGBA, uv [2]float64) []uint8 {
		x, y := int(uv[0]*float64(n)), int((1-uv[1])*float64(n))
		return img.Pix[y*img.Stride+4*x:][:4]
	}
	if got := at(albedo, [2]float64{0.1, 0.1}); got[0] != 188 || got[1] != 188 {
		t.Errorf("unpainted texel changed: %v", got)
	}
	if got := at(surf, [2]float64{0.1, 0.1}); got[0] != 0 || got[1] != 0 {
		t.Errorf("unpainted surface %v", got)
	}
	g := at(albedo, [2]float64{0.5, 0.5})
	lin := decodeSRGB(188.0 / 255)
	wantR := uint8(math.Round(255 * encodeSRGB(0.5+0.5*lin)))
	wantG := uint8(math.Round(255 * encodeSRGB(0.5*lin)))
	if d := int(g[0]) - int(wantR); d < -1 || d > 1 {
		t.Errorf("red %d, want %d", g[0], wantR)
	}
	if d := int(g[1]) - int(wantG); d < -1 || d > 1 {
		t.Errorf("green %d, want %d", g[1], wantG)
	}
	if s := at(surf, [2]float64{0.5, 0.5}); s[0] < 127 || s[0] > 128 || s[1] < 127 || s[1] > 128 {
		t.Errorf("surface %v, want coverage and gloss 0.5", s)
	}
}
