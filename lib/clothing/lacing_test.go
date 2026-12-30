package clothing

import (
	"bytes"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ahmedtd/vmath/vec3"
)

// Front opening of lacedTop: a gap of 2*gapHalf in UV across the front
// centre, with eyelets eyeletIn in from its edges.
const gapHalf, eyeletIn = 0.012, 0.006

// lacedTop is the tube top with an opening down the front, eyelets down
// both its edges and a cord laced across it in a zigzag: left 1, right 1,
// left 2, and so on.
func lacedTop(s *Surface) *Pattern {
	p := tubeTop(s)
	pc := &p.Pieces[0]
	fc := chestUV[0]
	var tris [][3]int32
	for _, t := range pc.Tris {
		u := (pc.UV[t[0]][0] + pc.UV[t[1]][0] + pc.UV[t[2]][0]) / 3
		if math.Abs(u-fc) > gapHalf {
			tris = append(tris, t)
		}
	}
	pc.Tris = tris
	pc.TriMat = make([]uint16, len(tris))
	pc.Relax = make([]bool, len(tris))
	// The opening's edges are where the kept columns end.
	left, right := math.Inf(-1), math.Inf(1)
	for _, t := range tris {
		for _, v := range t {
			u := pc.UV[v][0]
			if u < fc {
				left = max(left, u)
			} else {
				right = min(right, u)
			}
		}
	}
	l := DefaultLacing(Cord)
	for k := range 4 {
		v := tubeLo + 0.012 + 0.016*float64(k)
		lu := [2]float64{left - eyeletIn, v}
		ru := [2]float64{right + eyeletIn, v}
		pc.Decor = append(pc.Decor, Decoration{Kind: Eyelet, UV: lu, Size: 0.007}, Decoration{Kind: Eyelet, UV: ru, Size: 0.007})
		l.Eyelets = append(l.Eyelets, lu, ru)
	}
	p.Laces = []Lacing{l}
	return p
}

func TestDressLacing(t *testing.T) {
	_, ss := testSurfaces(t)
	s := ss["female"]
	p := lacedTop(s)
	g, err := Conform(p, s)
	if err != nil {
		t.Fatal(err)
	}
	d := g.Dress()
	if d.Skipped != 0 {
		t.Errorf("%d skipped", d.Skipped)
	}
	part := func(kind string) *DressPart {
		i := slices.IndexFunc(d.Parts, func(p DressPart) bool { return p.Kind == kind })
		if i < 0 {
			t.Fatalf("no %s part", kind)
		}
		return &d.Parts[i]
	}
	cord := part(Cord)
	if cord.Color != p.Laces[0].Color {
		t.Errorf("cord colour %v", cord.Color)
	}
	if n := len(part(Hole).Faces); n != 8*decorSegments {
		t.Errorf("%d hole faces, want %d", n, 8*decorSegments)
	}
	if len(cord.Points)%laceSides != 0 {
		t.Fatalf("%d cord points, not rows of %d", len(cord.Points), laceSides)
	}
	verts := g.Fit(s.Rest)
	x := cord.Place(verts, d.Normals(verts))

	// Every row's centre stays off the skin by at least the gap (less
	// near the eyelets, where it goes into the cloth), and the rows over
	// the opening by the gap and the cord's radius.
	r := p.Laces[0].Width / 2
	rows := len(x) / laceSides
	over := 0
	for i := range rows {
		var c [3]float64
		for k := range laceSides {
			for j := range 3 {
				c[j] += x[i*laceSides+k][j] / laceSides
			}
		}
		// The skin under the centre: its UV is the blend of the eyelets'.
		uv := blendUV(g, cord.Points[i*laceSides])
		if math.Abs(uv[0]-chestUV[0]) > gapHalf*0.8 {
			continue
		}
		over++
		st, bc, ok := s.Locate(uv)
		if !ok {
			t.Fatal("no skin under the opening")
		}
		_, _, n := surfaceJacobian(s, int32(st))
		skin := s.PointAt(s.Rest, st, bc)
		h := 0.0
		for j := range 3 {
			h += (c[j] - skin[j]) * n[j]
		}
		if h < laceGap+r*0.8 {
			t.Errorf("row %d: %.2f mm off the skin over the opening, want %.2f", i, h*1000, (laceGap+r)*1000)
		}
	}
	if over == 0 {
		t.Error("no rows over the opening")
	}
	t.Logf("%d rows, %d over the opening, %d faces", rows, over, len(cord.Faces))

	// Hidden spans draw nothing.
	p.Laces[0].Under = make([]bool, len(p.Laces[0].Eyelets)-1)
	for i := 1; i < len(p.Laces[0].Under); i += 2 {
		p.Laces[0].Under[i] = true
	}
	g2, err := Conform(p, s)
	if err != nil {
		t.Fatal(err)
	}
	d2 := g2.Dress()
	i := slices.IndexFunc(d2.Parts, func(p DressPart) bool { return p.Kind == Cord })
	if i < 0 || len(d2.Parts[i].Faces) >= len(cord.Faces) {
		t.Errorf("hiding spans left %d faces of %d", len(d2.Parts[i].Faces), len(cord.Faces))
	}
}

// blendUV is a lacing point's UV: the blend of its vertices'.
func blendUV(g *Garment, p Point) [2]float64 {
	var uv [2]float64
	// Garment vertices' UVs, from the triangles that use them.
	vuv := map[int32][2]float64{}
	for ti, t := range g.Tris {
		for k, v := range t {
			vuv[v] = g.UVs[g.TriUVs[ti][k]]
		}
	}
	for k := range 3 {
		a, c := vuv[p.V[k]], vuv[p.V2[k]]
		for j := range 2 {
			uv[j] += p.W[k]*a[j] + p.W2[k]*c[j]
		}
	}
	return uv
}

func TestDressRibbon(t *testing.T) {
	_, ss := testSurfaces(t)
	s := ss["female"]
	p := lacedTop(s)
	p.Laces[0] = Lacing{Kind: Ribbon, Color: [3]float64{0.2, 0.3, 0.4}, Width: 0.01, Eyelets: p.Laces[0].Eyelets}
	g, err := Conform(p, s)
	if err != nil {
		t.Fatal(err)
	}
	d := g.Dress()
	i := slices.IndexFunc(d.Parts, func(p DressPart) bool { return p.Kind == Ribbon })
	if i < 0 {
		t.Fatal("no ribbon part")
	}
	rb := d.Parts[i]
	verts := g.Fit(s.Rest)
	x := rb.Place(verts, d.Normals(verts))
	// Rows of two; narrow at the eyelets, full width between.
	widest, narrowest := 0.0, math.Inf(1)
	for i := 0; i+1 < len(x); i += 2 {
		w := vec3.SubVV(x[i], x[i+1]).Norm()
		widest, narrowest = max(widest, w), min(narrowest, w)
	}
	if math.Abs(widest-0.01) > 0.001 {
		t.Errorf("widest %.2f mm, want 10", widest*1000)
	}
	hole := 0.007 * decorations[Eyelet].Hole * 2
	if math.Abs(narrowest-hole) > 0.0005 {
		t.Errorf("narrowest %.2f mm, want the hole's %.2f", narrowest*1000, hole*1000)
	}
}

func TestLacingRoundTrip(t *testing.T) {
	_, ss := testSurfaces(t)
	p := lacedTop(ss["female"])
	p.Laces[0].Under = []bool{false, true, false, true, false, true, false}
	var buf bytes.Buffer
	if err := WriteGarment(&buf, p); err != nil {
		t.Fatal(err)
	}
	q, err := ReadGarment(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(q.Laces, p.Laces) {
		t.Errorf("laces %+v, want %+v", q.Laces, p.Laces)
	}
}

func TestValidateLaces(t *testing.T) {
	_, ss := testSurfaces(t)
	for _, c := range []struct {
		name string
		edit func(l *Lacing)
		want string
	}{
		{"kind", func(l *Lacing) { l.Kind = "chain" }, "unknown kind"},
		{"width", func(l *Lacing) { l.Width = 0 }, "width"},
		{"one eyelet", func(l *Lacing) { l.Eyelets = l.Eyelets[:1] }, "1 eyelets"},
		{"not an eyelet", func(l *Lacing) { l.Eyelets[2][0] += 0.001 }, "not an eyelet"},
		{"repeat", func(l *Lacing) { l.Eyelets[1] = l.Eyelets[0] }, "repeats"},
		{"under", func(l *Lacing) { l.Under = []bool{true} }, "under flags"},
	} {
		p := lacedTop(ss["female"])
		c.edit(&p.Laces[0])
		err := p.Validate()
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
	if err := lacedTop(ss["female"]).Validate(); err != nil {
		t.Error(err)
	}
}

func TestTautHull(t *testing.T) {
	got := tautHull([]float64{0, 1, 0.5, 2, 0, 0})
	want := []float64{0, 1, 1.5, 2, 1, 0}
	for i := range want {
		if math.Abs(got[i]-want[i]) > 1e-12 {
			t.Fatalf("tautHull %v, want %v", got, want)
		}
	}
}
