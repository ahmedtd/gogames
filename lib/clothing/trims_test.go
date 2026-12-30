package clothing

import (
	"math"
	"slices"
	"testing"

	"github.com/ahmedtd/vmath/vec3"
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
	var hem [][2]vec3.T
	for ti, tr := range g.Tris {
		for k := range 3 {
			a, b := g.UVs[g.TriUVs[ti][k]], g.UVs[g.TriUVs[ti][(k+1)%3]]
			if math.Abs(a[1]-tubeHi) < 1e-6 && math.Abs(b[1]-tubeHi) < 1e-6 {
				hem = append(hem, [2]vec3.T{verts[tr[k]], verts[tr[(k+1)%3]]})
			}
		}
	}
	if len(hem) == 0 {
		t.Fatal("no hem edges")
	}
	nearHem := func(p vec3.T) float64 {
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
		if d := vec3.SubVV(outer, edge).Norm(); math.Abs(d-want) > 0.002 {
			t.Errorf("row %d: lace %.1f mm wide past the edge, want %.1f", r, 1000*d, 1000*want)
		}
		nearest := math.Inf(1)
		for _, v := range verts {
			nearest = min(nearest, vec3.SubVV(outer, v).Norm())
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

// TestDressFrill: a frill is rows of four points, fine enough to hold its
// folds; past the edge it waves, deeper at its free edge than at the
// seam, and flares off the body; its UVs carry the folds' phase.
func TestDressFrill(t *testing.T) {
	_, ss := testSurfaces(t)
	s := ss["female"]
	p := laceTop(s, [3]float64{})
	p.Trims = []Trim{DefaultTrim(Frill)}
	g, err := Conform(p, s)
	if err != nil {
		t.Fatal(err)
	}
	d := g.Dress()
	i := slices.IndexFunc(d.Parts, func(p DressPart) bool { return p.Kind == Frill })
	if i < 0 {
		t.Fatal("no frill part")
	}
	f := d.Parts[i]
	spec, _ := TrimKind(Frill)
	if len(f.Points)%4 != 0 {
		t.Fatalf("%d frill points, not rows of 4", len(f.Points))
	}
	rows := len(f.Points) / 4
	verts := g.Fit(s.Rest)
	x := f.Place(verts, d.Normals(verts))
	// Rows about a fifth of the closest fold spacing apart.
	gap := 0.0
	for r := 1; r < rows; r++ {
		gap = max(gap, vec3.SubVV(x[4*r+1], x[4*r-3]).Norm())
	}
	if want := spec.Gather.Pitch / frillRows * 1.5; gap > want {
		t.Errorf("rows up to %.1f mm apart, want under %.1f", gap*1000, want*1000)
	}
	// The lifts: the seam's least, the free edge's waving most.
	spread := func(k int) float64 {
		lo, hi := math.Inf(1), math.Inf(-1)
		for r := range rows {
			l := f.Points[4*r+k].Lift
			lo, hi = min(lo, l), max(hi, l)
		}
		return hi - lo
	}
	seam, free := spread(1), spread(3)
	if free <= 2*seam || free < 0.004 {
		t.Errorf("lift spread %.1f mm at the seam, %.1f mm at the free edge", seam*1000, free*1000)
	}
	// Phase along the edge: increasing, a fold per fold spacing.
	last := f.UVs[4*(rows-1)][0]
	for r := 1; r < rows; r++ {
		if f.UVs[4*r][0] < f.UVs[4*r-4][0] {
			t.Fatalf("phase falls at row %d", r)
		}
	}
	t.Logf("%d rows, %.0f folds, lift spread %.1f / %.1f mm", rows, last, seam*1000, free*1000)
	if last < 10 {
		t.Errorf("only %.0f folds", last)
	}
}

// TestTrimSewnUnder: a trim is sewn to the cloth's inside. On leather its
// sewn-on row lies under the cloth and it comes out from under the edge,
// below the rim, not from the outer face; past the edge it clears the
// skin.
func TestTrimSewnUnder(t *testing.T) {
	_, ss := testSurfaces(t)
	s := ss["female"]
	leather, _ := MaterialKind(Leather)
	for _, kind := range TrimKinds {
		p := laceTop(s, [3]float64{})
		p.Materials = DefaultMaterials(Leather)
		p.Trims = []Trim{DefaultTrim(kind)}
		g, err := Conform(p, s)
		if err != nil {
			t.Fatal(err)
		}
		d := g.Dress()
		i := slices.IndexFunc(d.Parts, func(p DressPart) bool { return p.Kind == kind })
		if i < 0 {
			t.Fatalf("no %s part", kind)
		}
		tp := d.Parts[i]
		per := 3
		if kind == Frill {
			per = 4
		}
		for r := 0; r < len(tp.Points)/per; r++ {
			inner, edge := tp.Points[per*r], tp.Points[per*r+1]
			if inner.Lift >= 0 || edge.Lift >= leather.Thickness/2 {
				t.Fatalf("%s row %d: sewn row lifts %.2f mm, edge %.2f mm, on leather %.1f mm thick", kind, r, inner.Lift*1000, edge.Lift*1000, leather.Thickness*1000)
			}
			if out := tp.Points[per*r+per-1]; out.Lift < trimLift {
				t.Fatalf("%s row %d: free edge lifts %.2f mm", kind, r, out.Lift*1000)
			}
		}
	}
}

// Trimmed segments join into lines where one ends as the next starts,
// round a loop too, but not round a turn back as sharp as a slit's tip.
func TestTrimLines(t *testing.T) {
	seg := func(a, b [2]float64) TrimSeg { return TrimSeg{UV: [2][2]float64{a, b}} }
	// Up a slit's left side, over its tip and down its right side, then
	// on along the hem: listed out of order.
	segs := []TrimSeg{
		seg([2]float64{0.5, -0.5}, [2]float64{0.5001, -0.8}),
		seg([2]float64{0.5, -1}, [2]float64{0.5, -0.8}),
		seg([2]float64{0.5001, -0.8}, [2]float64{0.5001, -1}),
		seg([2]float64{0.5, -0.8}, [2]float64{0.5, -0.5}),
		seg([2]float64{0.5001, -1}, [2]float64{0.7, -1}),
	}
	lines := trimLines(segs)
	if len(lines) != 2 || len(lines[0])+len(lines[1]) != 7 {
		t.Fatalf("lines %v, want up to the tip and down from it", lines)
	}
	for _, l := range lines {
		if l[0] != [2]float64{0.5, -1} && l[0] != [2]float64{0.5, -0.5} {
			t.Errorf("a line starts at %v", l[0])
		}
	}
	// A square loop, its corners 90 degrees: one line, closed.
	sq := [][2]float64{{0, 0}, {1, 0}, {1, 1}, {0, 1}}
	segs = nil
	for i := range sq {
		segs = append(segs, seg(sq[(i+1)%4], sq[(i+2)%4]))
	}
	if lines := trimLines(segs); len(lines) != 1 || len(lines[0]) != 5 || lines[0][0] != lines[0][4] {
		t.Errorf("square: lines %v", lines)
	}
}
