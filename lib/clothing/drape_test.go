package clothing

import (
	"math"
	"testing"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// Waistband, in UV v: about 8 to 15 cm above the crotch at the front.
const waistLo, waistHi = 0.50, 0.54

// waistSkirt is a cotton waistband round the body, made as the tube top
// is, with a drape hung from its lower edge.
func waistSkirt(s *Surface, d Drape) *Pattern {
	ti, _, _ := s.Locate(chestUV)
	isl := s.Island[s.TriUVs[ti][0]]
	const rows, cols = 4, 48
	pc := Piece{Name: "waistband"}
	for r := 0; r <= rows; r++ {
		v := waistLo + (waistHi-waistLo)*float64(r)/rows
		lo, hi := islandSpan(s, isl, chestUV[0], v, 0.006)
		for c := 0; c <= cols; c++ {
			pc.UV = append(pc.UV, [2]float64{lo + (hi-lo)*float64(c)/cols, v})
		}
	}
	at := func(r, c int) int32 { return int32(r*(cols+1) + c) }
	for r := range rows {
		for c := range cols {
			pc.Tris = append(pc.Tris, [3]int32{at(r, c), at(r, c+1), at(r+1, c+1)}, [3]int32{at(r, c), at(r+1, c+1), at(r+1, c)})
		}
	}
	pc.TriMat = make([]uint16, len(pc.Tris))
	pc.Relax = make([]bool, len(pc.Tris))
	for c := range cols {
		pc.Draped = append(pc.Draped, DrapedEdge{Edge: [2]int32{at(0, c), at(0, c+1)}})
	}
	return &Pattern{Name: "skirt", Skin: s.Name, Materials: DefaultMaterials(Cotton), Drapes: []Drape{d}, Pieces: []Piece{pc}}
}

// dressSkirt conforms and dresses a waist skirt, with one rig.
func dressSkirt(t *testing.T, s *Surface, d Drape) (*Garment, *Dressing, *DrapeRig) {
	t.Helper()
	g, err := Conform(waistSkirt(s, d), s)
	if err != nil {
		t.Fatal(err)
	}
	dr := g.Dress()
	if len(dr.Drapes) != 1 || dr.Skipped != 0 {
		t.Fatalf("%d rigs, %d skipped; want 1, 0", len(dr.Drapes), dr.Skipped)
	}
	return g, dr, &dr.Drapes[0]
}

// The waistband's drape is one closed run round the body, sewn under the
// band's lower edge, its grid facing out.
func TestDressDrape(t *testing.T) {
	_, ss := testSurfaces(t)
	s := ss["female"]
	g, dr, r := dressSkirt(t, s, DefaultDrape)
	t.Logf("run %.3f m, %d by %d, fine mesh %d by %d", r.Length, r.Rows, r.Cols, r.Fine.Rows, r.Fine.Cols)
	if !r.Closed {
		t.Fatal("the run round the waist is open")
	}
	if r.Length < 0.6 || r.Length > 1.2 {
		t.Errorf("run %.3f m round the waist", r.Length)
	}
	if want := 1 + int(math.Ceil(DefaultDrape.Length/DefaultDrape.Spacing)); r.Rows != want {
		t.Errorf("%d rows, want %d", r.Rows, want)
	}
	verts := g.Fit(s.Rest)
	dr.Displace(verts)
	top, topN := r.Top(verts, dr.Normals(verts))
	// At the band's lower edge, a little above it (sewn in under it).
	edgeY := func(v float64) float64 {
		ti, bc, _ := s.Locate([2]float64{chestUV[0], v})
		return s.PointAt(s.Rest, ti, bc)[1]
	}
	lo, hi := edgeY(waistLo)-0.01, edgeY(waistLo)+drapeTuck+0.01
	var c mh.V3
	for j, p := range top {
		if p[1] < lo-0.03 || p[1] > hi+0.03 {
			t.Errorf("attach point %d at height %.3f, the band's edge %.3f", j, p[1], edgeY(waistLo))
		}
		c = c.Add(p.Scale(1 / float64(len(top))))
	}
	// Facing out: the grid's front (down × across) away from the body,
	// and the attach points' normals too.
	for j := range r.Cols {
		across := top[(j+1)%r.Cols].Sub(top[(j+r.Cols-1)%r.Cols])
		front := mh.V3{0, -1, 0}.Cross(across)
		out := top[j].Sub(c)
		out[1] = 0
		if front.Dot(out) <= 0 || topN[j].Dot(out) <= 0 {
			t.Errorf("column %d faces in", j)
		}
	}
	// The panel: as wide as the run at the top, the flare wider at the
	// hem, as long as the drape.
	width := func(i int) float64 {
		w := 0.0
		for j := range r.Cols {
			w += r.panelDist(int32(i*r.Cols+j), int32(i*r.Cols+(j+1)%r.Cols))
		}
		return w
	}
	if w := width(0); math.Abs(w-r.Width)/r.Width > 0.01 {
		t.Errorf("panel top %.3f m, want %.3f", w, r.Width)
	}
	if w := width(r.Rows - 1); math.Abs(w/width(0)-DefaultDrape.Flare) > 0.02 {
		t.Errorf("panel hem %.3f m, %.2f of the top; want %.2f", w, w/width(0), DefaultDrape.Flare)
	}
	if d := r.panelDist(0, int32((r.Rows-1)*r.Cols)); math.Abs(d-DefaultDrape.Length) > 1e-9 {
		t.Errorf("panel column %.4f m, want %.4f", d, DefaultDrape.Length)
	}
}

// Hung at rest, the skirt hangs from the waist, flares, keeps clear of
// the skin, and skins back to its rest shape in the rest pose. The fine
// mesh passes through the particles.
func TestDrapeRest(t *testing.T) {
	_, ss := testSurfaces(t)
	s := ss["female"]
	for _, tc := range []struct {
		name string
		d    Drape
	}{
		{"simulated", DefaultDrape},
		{"skin-bound", Drape{Length: 0.35, Flare: 1.2, Spacing: 0.04}},
		{"gathered", Drape{Length: 0.4, Flare: 1.3, Gather: 1, Spacing: 0.045, Simulated: true, Hold: 0.1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := waistSkirt(s, tc.d)
			p.Gathers = []Gather{DefaultGather}
			g, err := Conform(p, s)
			if err != nil {
				t.Fatal(err)
			}
			dr := g.Dress()
			if len(dr.Drapes) != 1 {
				t.Fatalf("%d rigs", len(dr.Drapes))
			}
			r := &dr.Drapes[0]
			rests := dr.RestDrapes(s.Rest, nil)
			x := rests[0].X
			ring := func(i int) (y, around float64) {
				for j := range r.Cols {
					y += x[i*r.Cols+j][1] / float64(r.Cols)
					around += x[i*r.Cols+j].Sub(x[i*r.Cols+(j+1)%r.Cols]).Len()
				}
				return y, around
			}
			topY, topW := ring(0)
			hemY, hemW := ring(r.Rows - 1)
			t.Logf("top %.3f m round at %.3f, hem %.3f m round at %.3f", topW, topY, hemW, hemY)
			if drop := topY - hemY; drop < 0.6*tc.d.Length || drop > tc.d.Length+0.01 {
				t.Errorf("hem %.3f m below the top, drape %.2f m long", drop, tc.d.Length)
			}
			if hemW < topW {
				t.Errorf("hem %.3f m round, narrower than the top's %.3f", hemW, topW)
			}
			// Clear of the skin: all but a few in creases (between the
			// legs) by their row's clearance, and none touching. The
			// fitted rows hug the body: within 1 cm of their clearance.
			ds := newDrapeSkin(s, s.Rest)
			worst, close, near := math.Inf(1), 0, 0
			fit, loose := r.Fitted(), 0
			for k := r.Cols; k < len(x); k++ {
				if q, n, _, _, ok := ds.closest(x[k], 0.06); ok {
					d, c := x[k].Sub(q).Dot(n), r.Clearance(k/r.Cols)
					worst = min(worst, d)
					if d < c-0.003 {
						close++
					}
					if d < c+0.01 {
						near++
					} else if k/r.Cols < fit {
						loose++
					}
				} else if k/r.Cols < fit {
					loose++
				}
			}
			t.Logf("closest particle %.4f m off the skin, %d of %d short of the clearance, %d within 1 cm of it; %d fitted rows, %d loose", worst, close, len(x)-r.Cols, near, fit-1, loose)
			// Skin-bound, it lies on the hips and the buttocks: the rows
			// down to the thighs, but for the gap between them.
			if !tc.d.Simulated && near < (len(x)-r.Cols)/3 {
				t.Errorf("%d of %d particles near the body", near, len(x)-r.Cols)
			}
			if worst < 0.002 || close > (len(x)-r.Cols)/20 {
				t.Errorf("a particle %.4f m off the skin, %d short of their clearance", worst, close)
			}
			if fit < 2 || loose > (fit-1)*r.Cols/10 {
				t.Errorf("%d fitted rows, %d particles of them loose", fit-1, loose)
			}
			// The rest pose skins to the rest shape.
			id := make([]mh.Affine, 200)
			for i := range id {
				id[i] = mh.Affine{R: mh.Identity3()}
			}
			for _, rs := range rests[0].Influences {
				for _, in := range rs {
					if int(in.Bone) >= len(id) {
						t.Fatalf("bone %d", in.Bone)
					}
				}
			}
			tg := r.Targets(rests[0], id, x[:r.Cols], nil)
			for k := range x {
				if d := tg[k].Sub(x[k]).Len(); d > 1e-9 {
					t.Fatalf("particle %d skins %.3g m from its rest place", k, d)
				}
			}
			// The body moved, its targets move with it.
			move := mh.V3{0.1, -0.2, 0.3}
			for i := range id {
				id[i].T = move
			}
			moved := make([]mh.V3, r.Cols)
			for j := range moved {
				moved[j] = x[j].Add(move)
			}
			tg = r.Targets(rests[0], id, moved, tg)
			for k := range x {
				if d := tg[k].Sub(x[k].Add(move)).Len(); d > 1e-9 {
					t.Fatalf("particle %d moved %.3g m off the body's move", k, d)
				}
			}
			// The fine mesh, through the particles at the grid's points.
			fine := r.FineVerts(x, nil)
			m := r.Fine
			k := (m.Rows - 1) / (r.Rows - 1)
			for i := range r.Rows {
				for j := range r.Cols {
					if d := fine[i*k*m.Cols+j*k].Sub(x[i*r.Cols+j]).Len(); d > 1e-9 {
						t.Fatalf("fine vertex at grid %d, %d is %.3g m off its particle", i, j, d)
					}
				}
			}
			if r.Closed {
				for a := range m.Rows {
					if d := fine[a*m.Cols].Sub(fine[a*m.Cols+m.Cols-1]).Len(); d > 1e-9 {
						t.Fatalf("fine mesh seam open by %.3g m at row %d", d, a)
					}
				}
			}
			n := r.FineNormals(fine, nil)
			out := 0
			for i, p := range fine {
				d := p.Sub(fine[(i/m.Cols)*m.Cols : (i/m.Cols+1)*m.Cols][0].Add(fine[(i/m.Cols)*m.Cols+m.Cols/2]).Scale(0.5))
				d[1] = 0
				if n[i].Dot(d) > 0 {
					out++
				}
			}
			t.Logf("%d of %d fine normals face out", out, len(fine))
			if out < len(fine)*8/10 {
				t.Errorf("%d of %d fine normals face out", out, len(fine))
			}
		})
	}
}

// An apron: a drape on the front half of the band's lower edge is an
// open run, facing out; a peplum on a line across the band hangs from
// the line, over the band.
func TestDrapeOpenAndLine(t *testing.T) {
	_, ss := testSurfaces(t)
	s := ss["female"]
	const cols = 48
	at := func(r, c int) int32 { return int32(r*(cols+1) + c) }
	for _, tc := range []struct {
		name  string
		edges func(pc *Piece)
		open  bool
		v     float64 // the attach line's UV v
	}{
		{"apron", func(pc *Piece) {
			pc.Draped = nil
			for c := 16; c < 32; c++ {
				pc.Draped = append(pc.Draped, DrapedEdge{Edge: [2]int32{at(0, c), at(0, c+1)}})
			}
		}, true, waistLo},
		{"peplum", func(pc *Piece) {
			pc.Draped = nil
			for c := range cols {
				e := [2]int32{at(2, c), at(2, c+1)}
				pc.Lines = append(pc.Lines, e)
				pc.Draped = append(pc.Draped, DrapedEdge{Edge: e})
			}
		}, false, (waistLo + waistHi) / 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := waistSkirt(s, DefaultDrape)
			tc.edges(&p.Pieces[0])
			g, err := Conform(p, s)
			if err != nil {
				t.Fatal(err)
			}
			dr := g.Dress()
			if len(dr.Drapes) != 1 {
				t.Fatalf("%d rigs, %d skipped", len(dr.Drapes), dr.Skipped)
			}
			r := &dr.Drapes[0]
			if r.Closed == tc.open {
				t.Fatalf("closed %v, want %v", r.Closed, !tc.open)
			}
			t.Logf("run %.3f m, %d by %d", r.Length, r.Rows, r.Cols)
			verts := g.Fit(s.Rest)
			dr.Displace(verts)
			normals := dr.Normals(verts)
			top, topN := r.Top(verts, normals)
			ti, bc, _ := s.Locate([2]float64{chestUV[0], tc.v})
			lineY := s.PointAt(s.Rest, ti, bc)[1]
			for j, p := range top {
				if math.Abs(p[1]-lineY) > 0.04 {
					t.Errorf("attach point %d at height %.3f, the line at %.3f", j, p[1], lineY)
				}
				if tc.open && p[2] < 0 {
					t.Errorf("apron attach point %d at the back (%.3f)", j, p)
				}
			}
			// The grid faces the way the body does.
			for j := range r.Cols {
				lo, hi := max(j-1, 0), min(j+1, r.Cols-1)
				if r.Closed {
					lo, hi = (j+r.Cols-1)%r.Cols, (j+1)%r.Cols
				}
				if front := (mh.V3{0, -1, 0}).Cross(top[hi].Sub(top[lo])); front.Dot(topN[j]) <= 0 {
					t.Errorf("column %d faces in", j)
				}
			}
			rest := dr.RestDrapes(s.Rest, nil)[0]
			hem := 0.0
			for j := range r.Cols {
				hem += rest.X[(r.Rows-1)*r.Cols+j][1] / float64(r.Cols)
			}
			if drop := lineY - hem; drop < 0.6*DefaultDrape.Length {
				t.Errorf("hem %.3f m below the line", drop)
			}
		})
	}
}
