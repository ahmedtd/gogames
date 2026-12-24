package clothing

import (
	"math"
	"slices"
	"testing"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// laceTop is the tube top with lace along one hem (the row of vertices at
// v = tubeHi).
func laceTop(s *Surface, color [3]float64) *Pattern {
	p := tubeTop(s)
	p.Trims = []Trim{{Kind: Lace, Color: color, Width: 0.025}}
	pc := &p.Pieces[0]
	const rows, cols = 10, 48
	at := func(r, c int) int32 { return int32(r*(cols+1) + c) }
	for c := range cols {
		pc.Trimmed = append(pc.Trimmed, TrimmedEdge{Edge: [2]int32{at(rows, c+1), at(rows, c)}})
	}
	return p
}

func TestDressLace(t *testing.T) {
	_, ss := testSurfaces(t)
	s := ss["female"]
	color := [3]float64{0.9, 0.1, 0.2}
	g, err := Conform(laceTop(s, color), s)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Trimmed) != 48 {
		t.Fatalf("%d trimmed segments, want 48", len(g.Trimmed))
	}
	d := g.Dress()
	i := slices.IndexFunc(d.Parts, func(p DressPart) bool { return p.Kind == Lace })
	if i < 0 {
		t.Fatal("no lace part")
	}
	lace := d.Parts[i]
	if lace.Color != color {
		t.Errorf("lace colour %v, want %v", lace.Color, color)
	}
	verts := g.Fit(s.Rest)
	x := lace.Place(verts, d.Normals(verts))

	// The hem, as the garment's edges along the top row's UV.
	var hem [][2]mh.V3
	for ti, tr := range g.Tris {
		for k := range 3 {
			a, b := g.UVs[g.TriUVs[ti][k]], g.UVs[g.TriUVs[ti][(k+1)%3]]
			if math.Abs(a[1]-tubeHi) < 1e-6 && math.Abs(b[1]-tubeHi) < 1e-6 {
				hem = append(hem, [2]mh.V3{verts[tr[k]], verts[tr[(k+1)%3]]})
			}
		}
	}
	if len(hem) == 0 {
		t.Fatal("no hem edges")
	}
	nearHem := func(p mh.V3) float64 {
		best := math.Inf(1)
		for _, h := range hem {
			best = min(best, segDist3(h[0], h[1], p))
		}
		return best
	}
	// Rows of three: on the cloth, at the hem, past it. Coarse: about one
	// row every 6 mm.
	if len(x)%3 != 0 {
		t.Fatalf("%d lace points, not rows of 3", len(x))
	}
	rows := len(x) / 3
	t.Logf("%d rows, %d faces", rows, len(lace.Faces))
	if rows < 20 || rows > 200 {
		t.Errorf("%d rows of lace points", rows)
	}
	want := 0.025 * (1 - 0.15)
	for r := range rows {
		edge, outer := x[3*r+1], x[3*r+2]
		if d := nearHem(edge); d > 0.001 {
			t.Errorf("row %d: edge point %.1f mm from the hem", r, 1000*d)
		}
		// The outer point stands its width past the edge, away from the
		// cloth: no nearer to any garment vertex than most of that.
		if d := outer.Sub(edge).Len(); math.Abs(d-want) > 0.002 {
			t.Errorf("row %d: lace %.1f mm wide past the edge, want %.1f", r, 1000*d, 1000*want)
		}
		nearest := math.Inf(1)
		for _, v := range verts {
			nearest = min(nearest, outer.Sub(v).Len())
		}
		if nearest < 0.6*want {
			t.Errorf("row %d: lace's outer edge %.1f mm from the cloth: over it, not past the hem", r, 1000*nearest)
		}
	}
	for _, uv := range lace.UVs {
		if uv[1] < 0 || uv[1] > 1 {
			t.Fatalf("lace UV %v: v not in [0, 1]", uv)
		}
	}
}

func TestTrimRoundTrip(t *testing.T) {
	_, ss := testSurfaces(t)
	p := laceTop(ss["female"], [3]float64{0.5, 0.5, 0.5})
	o, err := PieceOutline(&p.Pieces[0])
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for i := range o.Poly {
		if o.TrimAt(i) == 1 {
			n++
		}
	}
	if n != 48 {
		t.Errorf("outline has %d trimmed edges, want 48", n)
	}
	pc, err := o.Mesh(nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(pc.Trimmed) < 48 {
		t.Errorf("meshed piece has %d trimmed edges, want at least 48", len(pc.Trimmed))
	}
	// Reversed and back keeps each edge's trim.
	r := o.Reversed().Reversed()
	if !slices.Equal(r.Trim, o.Trim) {
		t.Error("reversing twice changes the trims")
	}
}

func TestValidateTrims(t *testing.T) {
	_, ss := testSurfaces(t)
	for name, mod := range map[string]func(p *Pattern){
		"kind":     func(p *Pattern) { p.Trims[0].Kind = "felt" },
		"width":    func(p *Pattern) { p.Trims[0].Width = 0 },
		"wide":     func(p *Pattern) { p.Trims[0].Width = 1 },
		"colour":   func(p *Pattern) { p.Trims[0].Color[1] = 2 },
		"index":    func(p *Pattern) { p.Pieces[0].Trimmed[0].Trim = 1 },
		"interior": func(p *Pattern) { p.Pieces[0].Trimmed[0].Edge = [2]int32{50, 51} },
		"twice":    func(p *Pattern) { p.Pieces[0].Trimmed[1] = p.Pieces[0].Trimmed[0] },
	} {
		p := laceTop(ss["female"], [3]float64{0.5, 0.5, 0.5})
		if err := p.Validate(); err != nil {
			t.Fatalf("valid pattern: %v", err)
		}
		mod(p)
		if p.Validate() == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
