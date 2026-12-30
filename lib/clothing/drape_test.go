package clothing

import (
	"math"
	"testing"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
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
	var c vec3.T
	for j, p := range top {
		if p[1] < lo-0.03 || p[1] > hi+0.03 {
			t.Errorf("attach point %d at height %.3f, the band's edge %.3f", j, p[1], edgeY(waistLo))
		}
		c = vec3.AddVV(c, vec3.MulVS(p, 1/float64(len(top))))
	}
	// Facing out: the grid's front (down × across) away from the body,
	// and the attach points' normals too.
	for j := range r.Cols {
		across := vec3.SubVV(top[(j+1)%r.Cols], top[(j+r.Cols-1)%r.Cols])
		front := vec3.CProd(vec3.T{0, -1, 0}, across)
		out := vec3.SubVV(top[j], c)
		out[1] = 0
		if vec3.IProd(front, out) <= 0 || vec3.IProd(topN[j], out) <= 0 {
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
					around += vec3.SubVV(x[i*r.Cols+j], x[i*r.Cols+(j+1)%r.Cols]).Norm()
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
					d, c := vec3.IProd(vec3.SubVV(x[k], q), n), r.Clearance(k/r.Cols)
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
				id[i] = mh.Affine{R: mat33.Identity()}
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
				if d := vec3.SubVV(tg[k], x[k]).Norm(); d > 1e-9 {
					t.Fatalf("particle %d skins %.3g m from its rest place", k, d)
				}
			}
			// The body moved, its targets move with it.
			move := vec3.T{0.1, -0.2, 0.3}
			for i := range id {
				id[i].T = move
			}
			moved := make([]vec3.T, r.Cols)
			for j := range moved {
				moved[j] = vec3.AddVV(x[j], move)
			}
			tg = r.Targets(rests[0], id, moved, tg)
			for k := range x {
				if d := vec3.SubVV(tg[k], vec3.AddVV(x[k], move)).Norm(); d > 1e-9 {
					t.Fatalf("particle %d moved %.3g m off the body's move", k, d)
				}
			}
			// The fine mesh, through the particles at the grid's points.
			fine := r.FineVerts(x, nil, nil)
			m := r.Fine
			k := (m.Rows - 1) / (r.Rows - 1)
			for i := range r.Rows {
				for j := range r.Cols {
					if d := vec3.SubVV(fine[i*k*m.Cols+j*k], x[i*r.Cols+j]).Norm(); d > 1e-9 {
						t.Fatalf("fine vertex at grid %d, %d is %.3g m off its particle", i, j, d)
					}
				}
			}
			if r.Closed {
				for a := range m.Rows {
					if d := vec3.SubVV(fine[a*m.Cols], fine[a*m.Cols+m.Cols-1]).Norm(); d > 1e-9 {
						t.Fatalf("fine mesh seam open by %.3g m at row %d", d, a)
					}
				}
			}
			n := r.FineNormals(fine, nil)
			out := 0
			for i, p := range fine {
				d := vec3.SubVV(p, vec3.MulVS(vec3.AddVV(fine[(i/m.Cols)*m.Cols : (i/m.Cols+1)*m.Cols][0], fine[(i/m.Cols)*m.Cols+m.Cols/2]), 0.5))
				d[1] = 0
				if vec3.IProd(n[i], d) > 0 {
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
				if front := vec3.CProd((vec3.T{0, -1, 0}), vec3.SubVV(top[hi], top[lo])); vec3.IProd(front, topN[j]) <= 0 {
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

// testPanel is a drape panel: the whole rectangle, a band across it at
// v -0.8 in material 1, and a slit up the middle from the hem to v -0.6.
func testPanel(t *testing.T) *Piece {
	t.Helper()
	o := Outline{
		Poly:     [][2]float64{{0, -1}, {0.5, -1}, {1, -1}, {1, -0.8}, {1, 0}, {0, 0}, {0, -0.8}},
		Stitched: make([]bool, 7),
		Edge:     0.02,
		Lines: []Line{
			{Pts: [][2]float64{{0, -0.8}, {0.5, -0.8}, {1, -0.8}}, Stitched: []bool{false, false}},
			{Pts: [][2]float64{{0.5, -1}, {0.5, -0.8}, {0.5, -0.6}}, Stitched: []bool{false, false}, Cut: []bool{true, true}},
		},
	}
	pc, err := o.Mesh(nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for ti, tr := range pc.Tris {
		if (pc.UV[tr[0]][1]+pc.UV[tr[1]][1]+pc.UV[tr[2]][1])/3 < -0.8 {
			pc.TriMat[ti] = 1
		}
	}
	return pc
}

// A tube's panel starts at the back centre. A drape's panel is its render
// mesh, in its materials; a slit doubles the grid's column below its
// top, its sides joined by no constraint, and opens when the cloth
// either side of it parts.
func TestDrapePanel(t *testing.T) {
	_, ss := testSurfaces(t)
	s := ss["female"]
	p := waistSkirt(s, DefaultDrape)
	p.Materials = append(p.Materials, Material{Kind: Cotton, Color: [3]float64{0.8, 0.1, 0.1}})
	p.Drapes[0].Panel = testPanel(t)
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	g, err := Conform(p, s)
	if err != nil {
		t.Fatal(err)
	}
	dr := g.Dress()
	if len(dr.Drapes) != 1 {
		t.Fatalf("%d rigs", len(dr.Drapes))
	}
	r := &dr.Drapes[0]
	verts := g.Fit(s.Rest)
	dr.Displace(verts)
	top, _ := r.Top(verts, dr.Normals(verts))
	var c vec3.T
	for _, q := range top {
		c = vec3.AddVV(c, vec3.MulVS(q, 1/float64(len(top))))
	}
	back, front, side := vec3.SubVV(top[0], c), vec3.SubVV(top[r.Cols/2], c), vec3.SubVV(top[r.Cols/4], c)
	t.Logf("column 0 at %.3f, column %d at %.3f, column %d at %.3f (from the middle)", back, r.Cols/2, front, r.Cols/4, side)
	if back[2] > -0.05 || math.Abs(back[0]) > 0.03 || front[2] < 0.05 {
		t.Errorf("column 0 not at the back centre, or the middle not at the front")
	}

	// The mesh: the panel's, both materials, its seam and its slit.
	pc := p.Drapes[0].Panel
	if len(r.Fine.Faces) != len(pc.Tris) {
		t.Errorf("%d faces, panel has %d", len(r.Fine.Faces), len(pc.Tris))
	}
	mats := map[uint16]int{}
	for _, m := range r.Fine.Mats {
		mats[m]++
	}
	if mats[0] == 0 || mats[1] == 0 || len(mats) != 2 {
		t.Errorf("face materials %v", mats)
	}
	if len(r.Slits) != 1 {
		t.Fatalf("%d slits", len(r.Slits))
	}
	sl := r.Slits[0]
	t.Logf("slit at column %d from row %.2f; %d seam pairs, %d fine vertices for %d panel points", sl.Col, sl.Top, len(r.Fine.Seam), len(r.Fine.Grid), len(pc.UV))
	if math.Abs(float64(sl.Col)-float64(r.Cols)/2) > 0.5 || math.Abs(sl.Top-0.6*float64(r.Rows-1)) > 0.01 {
		t.Errorf("slit at column %d from row %.3f; want %.1f from %.3f", sl.Col, sl.Top, float64(r.Cols)/2, 0.6*float64(r.Rows-1))
	}
	if len(r.Fine.Seam) < 10 {
		t.Errorf("%d seam pairs", len(r.Fine.Seam))
	}
	doubled := len(r.Fine.Grid) - len(pc.UV)
	if doubled < 5 {
		t.Errorf("%d slit vertices doubled", doubled)
	}

	// The grid: below the slit's top its column is doubled, and no
	// constraint joins its sides.
	if want := r.Rows - int(math.Floor(sl.Top)) - 1; len(r.Twins) != want {
		t.Errorf("%d twins, want %d", len(r.Twins), want)
	}
	from := int(math.Floor(sl.Top)) + 1
	cl := r.NewCloth(make([]vec3.T, r.Rows*r.Cols))
	if len(cl.X) != r.Particles() {
		t.Fatalf("%d particles, want %d", len(cl.X), r.Particles())
	}
	sideOf := func(k int32) int { // -1 left, 1 right, 0 above the top or away
		g := r.grid(int(k))
		if g/r.Cols < from {
			return 0
		}
		if int(k) != g {
			return 1
		}
		switch d := r.dcol(sl.Col, g%r.Cols); {
		case d == 0 || d < 0 && d > -3:
			return -1
		case d > 0 && d < 3:
			return 1
		}
		return 0
	}
	twinJoined := 0
	for _, cn := range cl.Constraints {
		a, b := sideOf(cn.A), sideOf(cn.B)
		if a*b < 0 {
			t.Fatalf("constraint %d-%d joins the slit's sides", cn.A, cn.B)
		}
		if int(cn.A) >= r.Rows*r.Cols || int(cn.B) >= r.Rows*r.Cols {
			twinJoined++
		}
	}
	t.Logf("%d constraints on the twins", twinJoined)
	if twinJoined < 3*len(r.Twins) {
		t.Errorf("%d constraints on %d twins", twinJoined, len(r.Twins))
	}

	// At rest the slit is shut and the seam closed; parting the cloth
	// opens the slit.
	rest := dr.RestDrapes(s.Rest, nil)[0]
	fine := r.FineVerts(rest.X, nil, nil)
	for _, e := range r.Fine.Seam {
		if d := vec3.SubVV(fine[e[0]], fine[e[1]]).Norm(); d > 1e-9 {
			t.Fatalf("seam open by %.3g m", d)
		}
	}
	pairs := [][2]int32{}
	for v := len(pc.UV); v < len(r.Fine.Grid); v++ {
		g := r.Fine.Grid[v]
		for w := range pc.UV {
			if o := r.Fine.Grid[w]; math.Abs(o[0]-g[0]) < 1e-9 && math.Abs(o[1]-g[1]) < 1e-5 {
				pairs = append(pairs, [2]int32{int32(w), int32(v)})
			}
		}
	}
	if len(pairs) != doubled {
		t.Fatalf("%d slit pairs for %d doubled vertices", len(pairs), doubled)
	}
	worst := 0.0
	for _, e := range pairs {
		worst = max(worst, vec3.SubVV(fine[e[0]], fine[e[1]]).Norm())
	}
	// Nothing holds the sides together: a flared drape's folds part them
	// a little (a straight one's, under 1 cm).
	t.Logf("slit open by %.4f m at rest", worst)
	if worst > 0.05 {
		t.Errorf("slit open by %.4f m at rest", worst)
	}
	parted := append([]vec3.T(nil), rest.X...)
	for k := range parted {
		g := r.grid(k)
		if i, d := g/r.Cols, r.dcol(sl.Col, g%r.Cols); float64(i) > sl.Top && (d > 0 && d < r.Cols/4 || k != g) {
			parted[k] = vec3.AddVV(parted[k], vec3.T{0, 0, 0.1})
		}
	}
	fine = r.FineVerts(parted, nil, fine)
	least := math.Inf(1)
	for _, e := range pairs {
		if g := r.Fine.Grid[e[0]]; g[0] > sl.Top+1 {
			least = min(least, vec3.SubVV(fine[e[0]], fine[e[1]]).Norm())
		}
	}
	t.Logf("parted 10 cm, the slit opens at least %.4f m below its top's row", least)
	if least < 0.05 {
		t.Errorf("slit opens %.4f m, parted 10 cm", least)
	}
}

// A panel's stitches, trims and decorations ride on the drape's fine
// mesh: lace along its hem and both sides of its slit, thread either
// side of its band's line, a rivet where it was put. Each side of the
// slit's lace follows its own side when the slit opens.
func TestDrapePanelDetails(t *testing.T) {
	_, ss := testSurfaces(t)
	s := ss["female"]
	p := waistSkirt(s, DefaultDrape)
	p.Materials = append(p.Materials, Material{Kind: Cotton, Color: [3]float64{0.8, 0.1, 0.1}})
	p.Trims = []Trim{DefaultTrim(Lace), {Kind: Lace, Color: [3]float64{0.1, 0.1, 0.1}, Width: 0.02}}
	o := Outline{
		Poly:     [][2]float64{{0, -1}, {0.5, -1}, {1, -1}, {1, -0.8}, {1, 0}, {0, 0}, {0, -0.8}},
		Stitched: make([]bool, 7),
		Trim:     []uint16{1, 1, 0, 0, 0, 0, 0},
		Edge:     0.02,
		Lines: []Line{
			{Pts: [][2]float64{{0, -0.8}, {0.5, -0.8}, {1, -0.8}}, Stitched: []bool{true, true}},
			{Pts: [][2]float64{{0.5, -1}, {0.5, -0.8}, {0.5, -0.6}}, Stitched: []bool{false, false}, Cut: []bool{true, true}, Trim: []uint16{2, 2}},
		},
	}
	pc, err := o.Mesh(nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	pc.Decor = []Decoration{{Kind: Rivet, UV: [2]float64{0.25, -0.5}, Size: 0.01}}
	p.Drapes[0].Panel = pc
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	g, err := Conform(p, s)
	if err != nil {
		t.Fatal(err)
	}
	dr := g.Dress()
	if len(dr.Drapes) != 1 || dr.Skipped != 0 {
		t.Fatalf("%d rigs, %d skipped", len(dr.Drapes), dr.Skipped)
	}
	r := &dr.Drapes[0]
	kinds := map[string]int{}
	for _, part := range r.Parts {
		kinds[part.Kind]++
		for _, q := range part.Points {
			for k, v := range q.V {
				if q.W[k] != 0 && int(v) >= len(r.Fine.Grid) {
					t.Fatalf("%s point on vertex %d of %d", part.Kind, v, len(r.Fine.Grid))
				}
			}
		}
	}
	t.Logf("parts %v", kinds)
	if kinds[Thread] != 1 || kinds[Lace] != 2 || kinds[Metal] != 1 {
		t.Fatalf("parts %v, want a thread, two laces and a metal", kinds)
	}
	// Where each part is on the grid.
	at := func(q Point) [2]float64 {
		var a [2]float64
		for k, v := range q.V {
			a[0] += q.W[k] * r.Fine.Grid[v][0]
			a[1] += q.W[k] * r.Fine.Grid[v][1]
		}
		return a
	}
	band := 0.8 * float64(r.Rows-1)
	sl := r.Slits[0]
	for _, part := range r.Parts {
		switch {
		case part.Kind == Thread:
			above, below := 0, 0
			for _, q := range part.Points {
				a := at(q)
				if math.Abs(a[0]-band) > 0.25 {
					t.Fatalf("thread at row %.2f, the band's line at %.2f", a[0], band)
				}
				if a[0] < band {
					above++
				} else {
					below++
				}
			}
			if above == 0 || below == 0 {
				t.Errorf("thread on one side of the line: %d above, %d below", above, below)
			}
		case part.Kind == Metal:
			a := at(part.Points[0])
			if want := [2]float64{0.5 * float64(r.Rows-1), 0.25 * float64(r.span())}; math.Abs(a[0]-want[0]) > 0.01 || math.Abs(a[1]-want[1]) > 0.01 {
				t.Errorf("rivet at %.2f, want %.2f", a, want)
			}
		case part.Color == p.Trims[0].Color:
			// The hem's: on the bottom row.
			for _, q := range part.Points {
				if a := at(q); a[0] < float64(r.Rows-1)-0.5 {
					t.Fatalf("hem lace at row %.2f of %d", a[0], r.Rows)
				}
			}
		default:
			// The slit's: by its column, below its top.
			for _, q := range part.Points {
				if a := at(q); math.Abs(a[1]-float64(sl.Col)) > 0.5 || a[0] < sl.Top-0.5 {
					t.Fatalf("slit lace at %.2f, the slit at column %d from row %.2f", a, sl.Col, sl.Top)
				}
			}
		}
	}

	// On the body, parted as TestDrapePanel parts it: no trim's face
	// spans the slit.
	rest := dr.RestDrapes(s.Rest, nil)[0]
	parted := append([]vec3.T(nil), rest.X...)
	for k := range parted {
		g := r.grid(k)
		if i, d := g/r.Cols, r.dcol(sl.Col, g%r.Cols); float64(i) > sl.Top && (d > 0 && d < r.Cols/4 || k != g) {
			parted[k] = vec3.AddVV(parted[k], vec3.T{0, 0, 0.1})
		}
	}
	for _, x := range [][]vec3.T{rest.X, parted} {
		fine := r.FineVerts(x, nil, nil)
		normals := r.FineNormals(fine, nil)
		for _, part := range r.Parts {
			if part.Kind == Thread || part.Kind == Metal {
				continue
			}
			pts := part.Place(fine, normals)
			worst := 0.0
			for _, f := range part.Faces {
				for k := range 3 {
					worst = max(worst, vec3.SubVV(pts[f[k]], pts[f[(k+1)%3]]).Norm())
				}
			}
			t.Logf("%s %v: widest face %.4f m", part.Kind, part.Color, worst)
			if worst > 0.04 {
				t.Errorf("a %s face %.3f m across", part.Kind, worst)
			}
		}
	}
}
