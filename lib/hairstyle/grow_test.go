package hairstyle

import (
	"math"
	"testing"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/vec3"
)

// sphere is a head: a sphere of radius r about c, with latitude and
// longitude as its UVs (u round from behind, v from the bottom up).
func sphere(c vec3.T, r float64, n int) *Body {
	b := &Body{Head: c}
	for i := 0; i <= n; i++ {
		v := float64(i) / float64(n)
		lat := math.Pi * (v - 0.5)
		for j := 0; j <= 2*n; j++ {
			u := float64(j) / float64(2*n)
			lon := 2 * math.Pi * u
			b.Verts = append(b.Verts, vec3.AddVV(c, vec3.MulVS(vec3.T{-math.Cos(lat) * math.Sin(lon), math.Sin(lat), -math.Cos(lat) * math.Cos(lon)}, r)))
			b.UVs = append(b.UVs, [2]float64{u, v})
		}
	}
	at := func(i, j int) int32 { return int32(i*(2*n+1) + j) }
	for i := range n {
		for j := range 2 * n {
			// Counter-clockwise from outside.
			f := []int32{at(i, j), at(i, j+1), at(i+1, j+1), at(i+1, j)}
			b.Faces = append(b.Faces, f)
			b.FaceUVs = append(b.FaceUVs, f)
		}
	}
	return b
}

// capStyle is hair over the sphere's top half, length long, growing from
// a crown at the top.
func capStyle(long float64) *Style {
	var strokes []Stroke
	for v := 0.55; v <= 1; v += 0.05 {
		strokes = append(strokes, Stroke{Radius: 0.04, Points: [][2]float64{{0, v}, {1, v}}})
	}
	return &Style{Version: Version, Name: "cap", Crown: [2]float64{0.5, 0.99},
		Regions: []Region{{Name: "all", Length: long, Melanin: [2]float64{2.4, 0}, Scalp: 0.9, Strokes: strokes}}}
}

func TestGrow(t *testing.T) {
	c, r := vec3.T{0, 1.6, 0}, 0.09
	b := sphere(c, r, 40)
	g, err := Grow(capStyle(0.3), b)
	if err != nil {
		t.Fatal(err)
	}
	// The top half's area over the guides' and the render strands'.
	area := 2 * math.Pi * r * r
	t.Logf("%d guides of %d points, %d card vertices in %d groups", len(g.Guides), g.Guides[0].N, len(g.Verts), len(g.Groups))
	if want := area / (GuideSpacing * GuideSpacing); float64(len(g.Guides)) < 0.3*want || float64(len(g.Guides)) > want {
		t.Errorf("%d guides, want about %.0f", len(g.Guides), 0.6*want)
	}
	for _, gd := range g.Guides {
		for j := 1; j < gd.N; j++ {
			if l := vec3.SubVV(g.Rest[gd.First+j], g.Rest[gd.First+j-1]).Norm(); math.Abs(l-gd.Seg) > 1e-9 {
				t.Fatalf("a segment %v long, want %v", l, gd.Seg)
			}
		}
		for j := range gd.N {
			if d := vec3.SubVV(g.Rest[gd.First+j], c).Norm(); d < r-1e-3 {
				t.Fatalf("a guide point %.4f from the middle, inside the sphere of %v", d, r)
			}
		}
		// Settled: the tips hang below their roots.
		if tip, rt := g.Rest[gd.First+gd.N-1], g.Rest[gd.First]; tip[1] > rt[1] {
			t.Errorf("a tip at %.3f above its root at %.3f", tip[1], rt[1])
		}
	}
	// Placed on the rest guides, each card's root row is either side of
	// its root, CardWidth apart, Lift off the sphere.
	x := g.Place(g.Rest, g.Normals(g.Rest, nil), nil)
	for i := 0; i < len(g.Verts); i++ {
		v := &g.Verts[i]
		if v.UV[1] != 0 || i%2 != 0 {
			continue
		}
		mid := vec3.MulVS(vec3.AddVV(x[i], x[i+1]), 0.5)
		if d := vec3.SubVV(mid, c).Norm() - r; d < 0 || d > 2*Lift {
			t.Fatalf("card root %.4f off the sphere, want about %v", d, Lift)
		}
		if w := vec3.SubVV(x[i], x[i+1]).Norm(); math.Abs(w-CardWidth) > 1e-6 {
			t.Fatalf("card root %v wide, want %v", w, CardWidth)
		}
	}
	// Turned and moved with the head, the cards move with it.
	rot := mh.AxisAngle(vec3.T{1, 0, 0}, 1)
	xf := mh.Affine{R: rot, T: vec3.T{0.3, 0, 0}}
	moved := make([]vec3.T, len(g.Rest))
	for i, p := range g.Rest {
		moved[i] = xf.Apply(p)
	}
	head := g.Head
	g.Head = xf.Apply(head)
	y := g.Place(moved, g.Normals(moved, nil), nil)
	g.Head = head
	for i := range x {
		if d := vec3.SubVV(y[i], xf.Apply(x[i])).Norm(); d > 1e-6 {
			t.Fatalf("vertex %d %v off where the head took it", i, d)
		}
	}
	// The same style grows the same hair.
	g2, _ := Grow(capStyle(0.3), b)
	if len(g2.Verts) != len(g.Verts) || g2.Rest[len(g2.Rest)-1] != g.Rest[len(g.Rest)-1] {
		t.Error("growing again grew other hair")
	}
}

func TestTexture(t *testing.T) {
	img := Texture(256)
	var solid, half int
	for i := 0; i < len(img.Pix); i += 4 {
		if img.Pix[i+3] >= 128 {
			solid++
		}
		if img.Pix[i+3] > 0 {
			half++
		}
	}
	frac := float64(solid) / float64(256*256)
	t.Logf("%.0f%% solid, %.0f%% covered", 100*frac, 100*float64(half)/float64(256*256))
	if frac < 0.3 || frac > 0.9 {
		t.Errorf("%.0f%% of the texture solid, want 30 to 90%%", 100*frac)
	}
}

// TestStrokeOrder: strokes paint in order, so a spot erased can be
// painted again.
func TestStrokeOrder(t *testing.T) {
	p := [2]float64{0.5, 0.5}
	dot := func(r float64, erase bool) Stroke { return Stroke{Radius: r, Points: [][2]float64{p}, Erase: erase} }
	r := Region{Strokes: []Stroke{dot(0.02, false), dot(0.01, true)}}
	if newMask(&r).at(p) {
		t.Error("erased, yet painted")
	}
	r.Strokes = append(r.Strokes, dot(0.005, false))
	if !newMask(&r).at(p) {
		t.Error("painted again, yet bare")
	}
	if m := newMask(&r); !m.at([2]float64{0.515, 0.5}) || m.at([2]float64{0.508, 0.5}) {
		t.Error("the ring the erase left")
	}
}

// TestCut: hair cut by a level plane below the head's middle ends at it,
// bluntly, guides and cards; tilted, it is longer in front.
func TestCut(t *testing.T) {
	c, r := vec3.T{0, 1.6, 0}, 0.09
	b := sphere(c, r, 40)
	s := capStyle(0.3)
	cut := Cut{Height: -0.12}
	s.Regions[0].Cuts = []Cut{cut}
	g, err := Grow(s, b)
	if err != nil {
		t.Fatal(err)
	}
	full := 0.3
	var cutN int
	for _, gd := range g.Guides {
		l := gd.Seg * float64(gd.N-1)
		if l > full+1e-9 {
			t.Fatalf("guide %+v longer than the region's hair", gd)
		}
		// Settled again once cut, a guide hangs a little straighter, its
		// tip a few millimetres lower; the cards are cut after that.
		tip := g.Rest[gd.First+gd.N-1]
		if a := cut.Above(c, tip); a < -0.006 {
			t.Errorf("guide tip %.3f m below the cut", -a)
		}
		if l < full-1e-9 {
			cutN++
			if a := cut.Above(c, tip); a > 0.02 {
				t.Errorf("a cut guide's tip %.3f m above the cut", a)
			}
		}
	}
	if cutN < len(g.Guides)/2 {
		t.Errorf("%d of %d guides cut", cutN, len(g.Guides))
	}
	pts := g.Place(g.Rest, g.Normals(g.Rest, nil), nil)
	low := math.Inf(1)
	for _, p := range pts {
		low = min(low, cut.Above(c, p))
	}
	if low < -0.012 {
		t.Errorf("cards reach %.3f m below the cut", -low)
	}

	// Tilted: the front's hair (+z) hangs lower than the back's.
	s.Regions[0].Cuts = []Cut{{Height: -0.12, Tilt: 20}}
	if g, err = Grow(s, b); err != nil {
		t.Fatal(err)
	}
	var front, back float64 = math.Inf(1), math.Inf(1)
	for _, gd := range g.Guides {
		tip := g.Rest[gd.First+gd.N-1]
		root := g.Rest[gd.First]
		if root[2]-c[2] > 0.04 {
			front = min(front, tip[1])
		} else if root[2]-c[2] < -0.04 {
			back = min(back, tip[1])
		}
	}
	if front > back-0.02 {
		t.Errorf("tilted: lowest tip %.3f in front, %.3f behind", front-c[1], back-c[1])
	}
}

// tieStyle is capStyle gathered into a ponytail at the side of the head,
// tied length below where each strand reaches the gather point. Hair
// must be long enough to reach round the head to it: 30 cm is not, from
// the far side.
func tieStyle(long, length float64) *Style {
	st := capStyle(long)
	st.Ties = []Tie{{Regions: []int{0}, At: [2]float64{0.25, 0.6}, Length: length, Radius: 0.012}}
	return st
}

func TestTie(t *testing.T) {
	c, r := vec3.T{0, 1.6, 0}, 0.09
	for _, length := range []float64{0, 0.05} {
		g, err := Grow(tieStyle(0.45, length), sphere(c, r, 40))
		if err != nil {
			t.Fatal(err)
		}
		if len(g.Ties) != 1 || len(g.Ties[0].Guides) != len(g.Guides) {
			t.Fatalf("length %v: %d ties, want 1 with all %d guides", length, len(g.Ties), len(g.Guides))
		}
		tie := &g.Ties[0]
		worst, below := 0.0, 0
		for _, gd := range g.Guides {
			if gd.Tie != 0 || gd.TieAt < 1 || gd.TieAt >= gd.N-1 {
				t.Fatalf("length %v: a guide tied at point %d of %d (tie %d)", length, gd.TieAt, gd.N, gd.Tie)
			}
			worst = max(worst, vec3.SubVV(g.Rest[gd.First+gd.TieAt], tie.Rest).Norm())
			if g.Rest[gd.First+gd.N-1][1] < tie.Rest[1]-0.05 {
				below++
			}
		}
		if worst > tie.Radius+0.002 {
			t.Errorf("length %v: a guide passes %.4f m from the ring's middle, outside its %.3f m", length, worst, tie.Radius)
		}
		if below < len(g.Guides)*9/10 {
			t.Errorf("length %v: %d of %d tips hang 5 cm below the ring", length, below, len(g.Guides))
		}
		// The ring sits Length below the gather point, off the head.
		if d := vec3.SubVV(tie.Rest, c).Norm(); d < r {
			t.Errorf("length %v: the ring %.4f m inside the head", length, r-d)
		}
		t.Logf("length %v: ring at %.3f, guides within %.4f m of it, %d of %d tips below", length, tie.Rest, worst, below, len(g.Guides))
	}
}

// TestTieCut cuts a ponytail level below its ring: the tail is cut, and
// the guides still pass through the ring.
func TestTieCut(t *testing.T) {
	c, r := vec3.T{0, 1.6, 0}, 0.09
	st := tieStyle(0.45, 0)
	// 6 cm below the ring, at 1.632; the head is at 1.6.
	st.Regions[0].Cuts = []Cut{{Height: -0.028}}
	g, err := Grow(st, sphere(c, r, 40))
	if err != nil {
		t.Fatal(err)
	}
	tie := &g.Ties[0]
	worst, low, under := 0.0, math.Inf(1), 0
	for _, gd := range g.Guides {
		if gd.Tie != 0 {
			t.Fatalf("a guide untied by the cut")
		}
		if gd.TieAt == 1 {
			// Rooted under the ring: it hangs from its root, and its root's
			// segment, shorter cut, hangs lower than it lay.
			under++
			continue
		}
		worst = max(worst, vec3.SubVV(g.Rest[gd.First+gd.TieAt], tie.Rest).Norm())
		low = min(low, g.Rest[gd.First+gd.N-1][1])
	}
	// Settling again after the cut leaves a few millimetres' slack.
	if worst > tie.Radius+0.004 {
		t.Errorf("a cut guide passes %.4f m from the ring's middle, outside its %.3f m", worst, tie.Radius)
	}
	if want := tie.Rest[1] - 0.06; low < want-0.006 {
		t.Errorf("the lowest tip at %.3f, below the cut at %.3f", low, want)
	}
	t.Logf("guides within %.4f m of the ring, the lowest tip at %.3f (cut at %.3f); %d of %d rooted under it", worst, low, tie.Rest[1]-0.06, under, len(g.Guides))
}
