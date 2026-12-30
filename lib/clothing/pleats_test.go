package clothing

import (
	"math"
	"testing"

	"github.com/ahmedtd/vmath/vec3"
)

// Each pleat's profile runs from 0 back to 0 across it, within [0, 1],
// and is centred on its mean.
func TestPleatShapes(t *testing.T) {
	for _, kind := range PleatKinds {
		sh := pleatShapes[kind]
		if sh.at(0) != 0 || sh.at(1) != 0 {
			t.Errorf("%s: ends at %.2f and %.2f", kind, sh.at(0), sh.at(1))
		}
		const n = 10000
		sum := 0.0
		for i := range n {
			h := sh.at((float64(i) + 0.5) / n)
			if h < 0 || h > 1 {
				t.Fatalf("%s: height %.3f", kind, h)
			}
			sum += h / n
		}
		if math.Abs(sum-sh.mean) > 0.01 {
			t.Errorf("%s: mean %.3f, centred on %.3f", kind, sum, sh.mean)
		}
	}
}

// Splitting a piece splits each triangle in four, in the same place and
// winding, and its edge lists with it.
func TestPieceSplit(t *testing.T) {
	pc := testPanel(t)
	pc.Stitched = pc.Lines[:2]
	pc.Trimmed = []TrimmedEdge{{Edge: pc.Cut[0], Trim: 0}}
	sp := pc.split()
	if len(sp.Tris) != 4*len(pc.Tris) || len(sp.Lines) != 2*len(pc.Lines) || len(sp.Cut) != 2*len(pc.Cut) ||
		len(sp.Stitched) != 4 || len(sp.Trimmed) != 2 {
		t.Fatalf("split: %d tris, %d lines, %d cuts, %d stitched, %d trimmed", len(sp.Tris), len(sp.Lines), len(sp.Cut), len(sp.Stitched), len(sp.Trimmed))
	}
	area := func(p *Piece) float64 {
		a := 0.0
		for _, tr := range p.Tris {
			c := cross2(p.UV[tr[0]], p.UV[tr[1]], p.UV[tr[2]])
			if c <= 0 {
				t.Fatalf("a triangle winds clockwise")
			}
			a += c / 2
		}
		return a
	}
	if a, b := area(pc), area(sp); math.Abs(a-b) > 1e-12 {
		t.Errorf("area %.6f, split %.6f", a, b)
	}
	if err := sp.validatePanel(2, 1); err != nil {
		t.Fatal(err)
	}
	if sl := sp.Slits(); len(sl) != 1 || !sl[0].OK {
		t.Errorf("split slits %+v", sl)
	}
}

// A pleated drape's render mesh is moved along the cloth's normal by the
// pleats: none at the top, where they are pressed flat, most at the hem,
// round its mean; it has a column at each crease, and as many creases as
// pleats. A pleated panel is split finer, and keeps its slit and trims.
func TestDrapePleats(t *testing.T) {
	_, ss := testSurfaces(t)
	s := ss["female"]
	plain := DefaultDrape
	_, _, r0 := dressSkirt(t, s, plain)
	if r0.Fine.Lift != nil || r0.PleatCount() != 0 {
		t.Fatalf("an unpleated drape has lift, or %d pleats", r0.PleatCount())
	}
	for _, kind := range PleatKinds {
		d := DefaultDrape
		d.Pleats = DefaultPleats
		d.Pleats.Kind = kind
		_, dr, r := dressSkirt(t, s, d)
		n := r.PleatCount()
		m := &r.Fine
		t.Logf("%s: %d pleats round %.2f m; fine mesh %d by %d (%d unpleated)", kind, n, r.Width, m.Rows, m.Cols, r0.Fine.Cols)
		if math.Abs(r.Width/float64(n)-d.Pleats.Width) > 0.005 {
			t.Errorf("%s: %d pleats, %.3f m each", kind, n, r.Width/float64(n))
		}
		// The hem's row, and one at the top.
		hem := m.Grid[(m.Rows-1)*m.Cols : m.Rows*m.Cols]
		lifts := m.Lift[(m.Rows-1)*m.Cols : m.Rows*m.Cols]
		lo, hi, mean := 0.0, 0.0, 0.0
		for c, l := range lifts[:len(lifts)-1] {
			lo, hi = min(lo, l), max(hi, l)
			// The mesh is uneven: weight by the column step.
			mean += l * (hem[c+1][1] - hem[c][1]) / float64(r.span())
		}
		t.Logf("  hem lift %.4f to %.4f, mean %.5f", lo, hi, mean)
		if hi-lo < 0.9*d.Pleats.Depth || math.Abs(mean) > 0.1*d.Pleats.Depth {
			t.Errorf("%s: hem lift %.4f to %.4f, mean %.4f; depth %.3f", kind, lo, hi, mean, d.Pleats.Depth)
		}
		for v, g := range m.Grid {
			if r.down(g[0]) < pleatFlat && m.Lift[v] != 0 {
				t.Fatalf("%s: lift %.4f %.3f m down", kind, m.Lift[v], r.down(g[0]))
			}
		}
		// Creases: where the lift drops sharply, from one column to the
		// next; a knife pleat has one, a box pleat two.
		creases := 0
		for c := 1; c < len(lifts); c++ {
			if math.Abs(lifts[c]-lifts[c-1]) > 0.5*(hi-lo) {
				creases++
			}
		}
		if want := map[string]int{KnifePleat: n, BoxPleat: 2 * n}[kind]; creases != want {
			t.Errorf("%s: %d creases on the hem, want %d", kind, creases, want)
		}
		// Placed on the body at rest, each vertex is its lift off the
		// cloth's surface.
		rest := dr.RestDrapes(s.Rest, nil)[0]
		fine := r.FineVerts(rest.X, nil, nil)
		worst := 0.0
		for v, g := range m.Grid {
			worst = max(worst, math.Abs(vec3.SubVV(fine[v], r.GridPoint(rest.X, g)).Norm()-math.Abs(m.Lift[v])))
		}
		if worst > 1e-9 {
			t.Errorf("%s: a vertex %.3g m from its lift off the cloth", kind, worst)
		}
	}

	// On a panel, with a slit and trims.
	p := waistSkirt(s, DefaultDrape)
	p.Drapes[0].Pleats = DefaultPleats
	p.Materials = append(p.Materials, Material{Kind: Cotton, Color: [3]float64{0.8, 0.1, 0.1}})
	p.Trims = []Trim{DefaultTrim(Lace)}
	pc := testPanel(t)
	for _, e := range pc.Cut {
		pc.Trimmed = append(pc.Trimmed, TrimmedEdge{Edge: e}, TrimmedEdge{Edge: [2]int32{e[1], e[0]}})
	}
	p.Drapes[0].Panel = pc
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	g, err := Conform(p, s)
	if err != nil {
		t.Fatal(err)
	}
	dr := g.Dress()
	r := &dr.Drapes[0]
	t.Logf("panel: %d triangles, split to %d; %d fine vertices", len(pc.Tris), len(r.panel.Tris), len(r.Fine.Grid))
	if len(r.panel.Tris) <= len(pc.Tris) || len(r.Slits) != 1 || len(r.Parts) != 1 || r.Fine.Lift == nil {
		t.Fatalf("panel split to %d triangles, %d slits, %d parts", len(r.panel.Tris), len(r.Slits), len(r.Parts))
	}
	rest := dr.RestDrapes(s.Rest, nil)[0]
	fine := r.FineVerts(rest.X, nil, nil)
	for _, v := range fine {
		if !finite(v[0]) || vec3.SubVV(v, vec3.T{}).Norm() > 3 {
			t.Fatalf("fine vertex at %v", v)
		}
	}
}

// BenchmarkPleatedFineVerts places a pleated panel's fine mesh, as the
// viewer does each frame.
func BenchmarkPleatedFineVerts(b *testing.B) {
	t := &testing.T{}
	_, ss := testSurfaces(t)
	s := ss["female"]
	for _, pleats := range []Pleats{{}, DefaultPleats} {
		p := waistSkirt(s, DefaultDrape)
		p.Drapes[0].Pleats = pleats
		p.Materials = append(p.Materials, Material{Kind: Cotton, Color: [3]float64{0.8, 0.1, 0.1}})
		p.Drapes[0].Panel = testPanel(t)
		g, err := Conform(p, s)
		if err != nil {
			b.Fatal(err)
		}
		dr := g.Dress()
		r := &dr.Drapes[0]
		rest := dr.RestDrapes(s.Rest, nil)[0]
		name := "plain"
		if pleats.Kind != "" {
			name = "pleated"
		}
		b.Run(name, func(b *testing.B) {
			var out, n []vec3.T
			for b.Loop() {
				out = r.FineVerts(rest.X, nil, out)
				n = r.FineNormals(out, n)
			}
			b.ReportMetric(float64(len(r.Fine.Grid)), "verts")
			b.ReportMetric(float64(len(r.fineTaps.k))/float64(len(r.Fine.Grid)), "taps/vert")
		})
	}
}

// TestDrapeRestLift: a skin-bound drape's fine mesh, plain or pleated,
// clears the skin at rest: between the particles it would cut across
// the body's curves (the thighs, the buttocks), and a pleat's inner
// folds would dip into it.
func TestDrapeRestLift(t *testing.T) {
	_, ss := testSurfaces(t)
	s := ss["female"]
	for _, c := range []struct {
		name string
		d    Drape
	}{
		{"plain", Drape{Length: 0.48, Flare: 1.3, Spacing: 0.045}},
		{"pleated", Drape{Length: 0.48, Flare: 1.3, Spacing: 0.045, Pleats: DefaultPleats}},
	} {
		g, err := Conform(waistSkirt(s, c.d), s)
		if err != nil {
			t.Fatal(err)
		}
		dr := g.Dress()
		r := &dr.Drapes[0]
		rest := dr.RestDrapes(s.Rest, nil)[0]
		ds := newDrapeSkin(s, s.Rest)
		depth := func(fine []vec3.T) (worst float64, inside int) {
			worst = math.Inf(1)
			for _, p := range fine {
				if q, n, _, _, ok := ds.closest(p, 0.08); ok {
					d := vec3.IProd(vec3.SubVV(p, q), n)
					worst = min(worst, d)
					if d < 0 {
						inside++
					}
				}
			}
			return worst, inside
		}
		w0, in0 := depth(r.FineVerts(rest.X, nil, nil))
		w, in := depth(r.FineVerts(rest.X, rest, nil))
		t.Logf("%s: unlifted %.4f m off the skin at worst (%d inside), lifted %.4f (%d)", c.name, w0, in0, w, in)
		if in0 == 0 {
			t.Errorf("%s: unlifted, nothing is inside the skin: the test doesn't test", c.name)
		}
		if in > 0 || w < 0.9*drapeFineClear {
			t.Errorf("%s: lifted, %d vertices inside the skin, worst %.4f m off it", c.name, in, w)
		}
	}
}
