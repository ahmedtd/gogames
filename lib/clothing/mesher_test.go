package clothing

import (
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func square(c [2]float64, r float64) [][2]float64 {
	return [][2]float64{{c[0] - r, c[1] - r}, {c[0] + r, c[1] - r}, {c[0] + r, c[1] + r}, {c[0] - r, c[1] + r}}
}

// checkMesh checks that a piece is a valid triangulation of its outline.
func checkMesh(t *testing.T, o Outline, pc *Piece) {
	t.Helper()
	var area float64
	minAngle := math.Pi
	for _, tr := range pc.Tris {
		a, b, c := pc.UV[tr[0]], pc.UV[tr[1]], pc.UV[tr[2]]
		ar := cross2(a, b, c) / 2
		if ar <= 0 {
			t.Fatalf("triangle %v is not counter-clockwise (area %g)", tr, ar)
		}
		area += ar
		for k := range 3 {
			p, q, r := pc.UV[tr[k]], pc.UV[tr[(k+1)%3]], pc.UV[tr[(k+2)%3]]
			u := [2]float64{q[0] - p[0], q[1] - p[1]}
			v := [2]float64{r[0] - p[0], r[1] - p[1]}
			minAngle = min(minAngle, math.Acos((u[0]*v[0]+u[1]*v[1])/math.Hypot(u[0], u[1])/math.Hypot(v[0], v[1])))
		}
	}
	if want := math.Abs(PolygonArea(o.Poly)); math.Abs(area-want) > 1e-9*want+1e-15 {
		t.Errorf("triangles cover %g, outline %g", area, want)
	}
	g := &Garment{Embed: make([]Embedding, len(pc.UV))}
	for _, tr := range pc.Tris {
		g.Tris = append(g.Tris, tr)
	}
	euler, border := topology(t, g)
	if n := loops(t, border); euler != 1 || n != 1 {
		t.Errorf("Euler characteristic %d with %d border loops; a disk has 1 and 1", euler, n)
	}
	t.Logf("%d points, %d triangles, smallest angle %.1f°", len(pc.UV), len(pc.Tris), minAngle*180/math.Pi)
	if minAngle < 10*math.Pi/180 {
		t.Errorf("smallest angle %.1f°", minAngle*180/math.Pi)
	}
}

func TestMeshOutline(t *testing.T) {
	for name, poly := range map[string][][2]float64{
		"square":    square([2]float64{0.4, 0.5}, 0.05),
		"triangle":  {{0.3, 0.3}, {0.5, 0.32}, {0.38, 0.45}},
		"L":         {{0.3, 0.3}, {0.5, 0.3}, {0.5, 0.35}, {0.35, 0.35}, {0.35, 0.5}, {0.3, 0.5}},
		"clockwise": {{0.3, 0.3}, {0.3, 0.4}, {0.4, 0.4}, {0.4, 0.3}},
		"v-neck":    {{0.30, 0.30}, {0.50, 0.30}, {0.50, 0.50}, {0.42, 0.50}, {0.40, 0.42}, {0.38, 0.50}, {0.30, 0.50}},
	} {
		t.Run(name, func(t *testing.T) {
			o := Outline{Poly: poly, Stitched: make([]bool, len(poly)), Edge: 0.01}
			o.Stitched[0] = true
			pc, err := o.Mesh(nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			checkMesh(t, o, pc)
			for _, tr := range pc.Tris {
				for k := range 3 {
					if l := dist2(pc.UV[tr[k]], pc.UV[tr[(k+1)%3]]); l > 2*o.Edge {
						t.Fatalf("edge of length %.4f, target %.4f", l, o.Edge)
					}
				}
			}
			if len(pc.Stitched) == 0 {
				t.Errorf("stitched outline edge lost")
			}
			// The outline read back from the mesh traces the same shape,
			// with the stitched edge's pieces still stitched.
			back, err := PieceOutline(pc)
			if err != nil {
				t.Fatal(err)
			}
			if math.Abs(PolygonArea(back.Poly)-math.Abs(PolygonArea(poly))) > 1e-12 {
				t.Errorf("outline area %g, want %g", PolygonArea(back.Poly), math.Abs(PolygonArea(poly)))
			}
			n := 0
			for _, s := range back.Stitched {
				if s {
					n++
				}
			}
			if n != len(pc.Stitched) {
				t.Errorf("%d stitched outline edges read back, %d in the mesh", n, len(pc.Stitched))
			}
		})
	}
}

func TestOutlineRejects(t *testing.T) {
	for name, poly := range map[string][][2]float64{
		"bowtie": {{0, 0}, {1, 1}, {1, 0}, {0, 1}},
		"line":   {{0, 0}, {1, 0}, {2, 0}},
		"two":    {{0, 0}, {1, 0}},
		"repeat": {{0, 0}, {1, 0}, {1, 0}, {0, 1}},
	} {
		o := Outline{Poly: poly, Stitched: make([]bool, len(poly))}
		if _, err := o.Mesh(nil, 0); err == nil {
			t.Errorf("%s: meshed", name)
		}
	}
}

func TestOutlineReversed(t *testing.T) {
	// The bottom edge is stitched with no thread on this side.
	o := Outline{Poly: [][2]float64{{0, 0}, {1, 0}, {1, 1}, {0, 1}}, Stitched: []bool{true, false, false, true}, Bare: []bool{true, false, false, false}}
	r := o.Reversed()
	for i := range r.Poly {
		a, b := r.Poly[i], r.Poly[(i+1)%4]
		if want := a == [2]float64{1, 0} && b == [2]float64{0, 0}; r.BareAt(i) != want {
			t.Errorf("reversed edge %v-%v bare %v, want %v", a, b, r.BareAt(i), want)
		}
	}
	// The edge from (0,0) to (1,0) is now from (1,0) to (0,0).
	for i := range r.Poly {
		a, b := r.Poly[i], r.Poly[(i+1)%4]
		if want := (a == [2]float64{1, 0} && b == [2]float64{0, 0}) || (a == [2]float64{0, 0} && b == [2]float64{0, 1}); r.Stitched[i] != want {
			t.Errorf("reversed edge %v-%v stitched %v, want %v", a, b, r.Stitched[i], want)
		}
	}
	if rr := r.Reversed(); !reflect.DeepEqual(rr, o) {
		t.Errorf("reversing twice gave %+v", rr)
	}
}

// Remeshing keeps triangle attributes where the old piece covered: the
// relax flag per triangle, the material per region.
func TestRemeshKeepsAttributes(t *testing.T) {
	// A line down the middle parts the square in two regions.
	o := Outline{Poly: [][2]float64{{0.35, 0.45}, {0.4, 0.45}, {0.45, 0.45}, {0.45, 0.55}, {0.4, 0.55}, {0.35, 0.55}}, Stitched: make([]bool, 6), Edge: 0.01,
		Lines: []Line{{Pts: [][2]float64{{0.4, 0.45}, {0.4, 0.55}}, Stitched: []bool{false}}}}
	pc, err := o.Mesh(nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	region, n := pc.Regions()
	if n != 2 {
		t.Fatalf("%d regions, want 2", n)
	}
	left := int32(-1)
	for i, tr := range pc.Tris {
		if c := (pc.UV[tr[0]][0] + pc.UV[tr[1]][0] + pc.UV[tr[2]][0]) / 3; c < 0.4 {
			if left >= 0 && region[i] != left {
				t.Fatal("left of the line is two regions")
			}
			left = region[i]
			pc.Relax[i], pc.TriMat[i] = c < 0.39, 1
		}
	}
	o.Edge = 0.007
	o.Poly[2][0] += 0.02 // stretch the right side, and tilt the line
	o.Poly[1][0] += 0.005
	o.Lines[0].Pts[0][0] += 0.005
	np, err := o.Mesh(pc, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i, tr := range np.Tris {
		c := (np.UV[tr[0]][0] + np.UV[tr[1]][0] + np.UV[tr[2]][0]) / 3
		left := cross2(o.Lines[0].Pts[0], o.Lines[0].Pts[1], [2]float64{c, (np.UV[tr[0]][1] + np.UV[tr[1]][1] + np.UV[tr[2]][1]) / 3}) > 0
		if left != (np.TriMat[i] == 1) {
			t.Fatalf("triangle at u=%.3f, left %v, is material %d", c, left, np.TriMat[i])
		}
		if c < 0.385 && !np.Relax[i] {
			t.Fatalf("triangle at u=%.3f lost its relax flag", c)
		}
		if c > 0.41 && np.Relax[i] {
			t.Fatalf("triangle at u=%.3f gained the relax flag", c)
		}
	}
}

// A material painted on single triangles evens out to its regions; a
// dangling line splits nothing.
func TestEvenMaterials(t *testing.T) {
	o := Outline{Poly: square([2]float64{0.4, 0.5}, 0.05), Stitched: make([]bool, 4), Edge: 0.01,
		Lines: []Line{{Pts: [][2]float64{{0.37, 0.5}, {0.4, 0.5}}, Stitched: []bool{false}}}}
	pc, err := o.Mesh(nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, n := pc.Regions(); n != 1 {
		t.Fatalf("a dangling line made %d regions", n)
	}
	pc.TriMat[0] = 1
	pc.EvenMaterials()
	for i, m := range pc.TriMat {
		if m != 0 {
			t.Fatalf("triangle %d kept material %d", i, m)
		}
	}
}

func TestMirrorOutline(t *testing.T) {
	forEachSurface(t, func(t *testing.T, s *Surface) {
		o := Outline{Poly: square([2]float64{chestUV[0] - 0.06, chestUV[1]}, 0.03), Stitched: []bool{true, false, false, false}}
		m, err := s.MirrorOutline(o)
		if err != nil {
			t.Fatal(err)
		}
		if PolygonArea(m.Poly) <= 0 {
			t.Errorf("mirrored outline is not counter-clockwise")
		}
		if m.Poly[0][0] < chestUV[0] == (o.Poly[0][0] < chestUV[0]) {
			t.Errorf("mirror stayed on the same side: %v", m.Poly)
		}
		back, err := s.MirrorOutline(m)
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(PolygonArea(back.Poly)-PolygonArea(o.Poly)) > 1e-3*PolygonArea(o.Poly) {
			t.Errorf("mirroring twice changed the area: %g -> %g", PolygonArea(o.Poly), PolygonArea(back.Poly))
		}
		n := 0
		for _, st := range m.Stitched {
			if st {
				n++
			}
		}
		if n != 1 {
			t.Errorf("%d stitched edges after mirroring, want 1", n)
		}
	})
}

// TestMeshLines: lines become fixed mesh edges, stitched where marked,
// with their bare sides directed, and come back from the meshed piece.
func TestMeshLines(t *testing.T) {
	poly := square([2]float64{0.4, 0.5}, 0.05)
	o := Outline{Poly: poly, Stitched: make([]bool, 4), Edge: 0.01, Lines: []Line{
		// Corner to corner, stitched with no thread on its left.
		{Pts: [][2]float64{poly[0], {0.41, 0.49}, poly[2]}, Stitched: []bool{true, true}, Bare: [][2]bool{{true, false}, {true, false}}},
		// From a corner into the piece, stopping there.
		{Pts: [][2]float64{poly[1], {0.425, 0.48}}, Stitched: []bool{false}},
	}}
	if err := o.Check(); err != nil {
		t.Fatal(err)
	}
	pc, err := o.Mesh(nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	checkMesh(t, o, pc)
	p := &Pattern{Materials: DefaultMaterials(Nylon), Pieces: []Piece{*pc}}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	// Every line edge lies on a line.
	onLine := func(q [2]float64) bool {
		for _, l := range o.Lines {
			for i := range len(l.Pts) - 1 {
				if segDist(l.Pts[i], l.Pts[i+1], q) < 1e-12 {
					return true
				}
			}
		}
		return false
	}
	for _, e := range pc.Lines {
		if !onLine(pc.UV[e[0]]) || !onLine(pc.UV[e[1]]) {
			t.Fatalf("line edge %v is off the lines", e)
		}
	}
	// The stitched line's bare edges are directed: its left only.
	stitchedLine := 0
	for _, e := range pc.Stitched {
		if segDist(o.Lines[0].Pts[0], o.Lines[0].Pts[1], pc.UV[e[0]]) < 1e-12 || segDist(o.Lines[0].Pts[1], o.Lines[0].Pts[2], pc.UV[e[0]]) < 1e-12 {
			stitchedLine++
		}
	}
	if stitchedLine == 0 || len(pc.Bare) != stitchedLine {
		t.Errorf("%d stitched line edges, %d bare", stitchedLine, len(pc.Bare))
	}
	f, err := flatten(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range pc.Bare {
		// The left of the line runs from poly[0] towards poly[2]: above
		// it, where u is smaller.
		a, b := pc.UV[e[0]], pc.UV[e[1]]
		n := 0
		for k := range f.bare {
			if f.uv[k[0]] == a && f.uv[k[1]] == b || f.uv[k[0]] == b && f.uv[k[1]] == a {
				n++
			}
		}
		if n != 1 {
			t.Errorf("line edge %v: bare in %d directions, want 1", e, n)
		}
	}

	back, err := PieceOutline(pc)
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Lines) != 2 {
		t.Fatalf("%d lines back, want 2", len(back.Lines))
	}
	for _, l := range back.Lines {
		ends := [2][2]float64{l.Pts[0], l.Pts[len(l.Pts)-1]}
		var want Line
		for _, w := range o.Lines {
			if ends == [2][2]float64{w.Pts[0], w.Pts[len(w.Pts)-1]} {
				want = w
			} else if ends == [2][2]float64{w.Pts[len(w.Pts)-1], w.Pts[0]} {
				want = w.Reversed()
			}
		}
		if want.Pts == nil {
			t.Fatalf("line %v..%v back is not one of the lines", ends[0], ends[1])
		}
		for i := range len(l.Pts) - 1 {
			if l.Stitched[i] != want.Stitched[0] || l.BareAt(i, 0) != want.BareAt(0, 0) || l.BareAt(i, 1) != want.BareAt(0, 1) {
				t.Errorf("segment %d back: stitched %v bare %v, want %v %v", i, l.Stitched[i], l.Bare[i], want.Stitched[0], want.Bare)
			}
		}
	}
	// Meshing what came back gives the same lines.
	back.Edge = o.Edge
	again, err := back.Mesh(nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Lines) != len(pc.Lines) || len(again.Bare) != len(pc.Bare) {
		t.Errorf("meshed again: %d line edges, %d bare; want %d, %d", len(again.Lines), len(again.Bare), len(pc.Lines), len(pc.Bare))
	}
}

func TestCheckLines(t *testing.T) {
	poly := square([2]float64{0.4, 0.5}, 0.05)
	for name, c := range map[string]struct {
		lines []Line
		want  string
	}{
		"leaves":       {[]Line{{Pts: [][2]float64{poly[0], {0.47, 0.5}, poly[2]}, Stitched: []bool{false, false}}}, "point 1 is not inside"},
		"crosses":      {[]Line{{Pts: [][2]float64{poly[0], poly[2]}, Stitched: []bool{false}}, {Pts: [][2]float64{poly[1], poly[3]}, Stitched: []bool{false}}}, "cross"},
		"edge end":     {[]Line{{Pts: [][2]float64{{0.4, 0.45}, {0.4, 0.5}}, Stitched: []bool{false}}}, "an end must be"},
		"along border": {[]Line{{Pts: [][2]float64{poly[0], poly[1]}, Stitched: []bool{false}}}, "leaves"},
		"flags":        {[]Line{{Pts: [][2]float64{poly[0], {0.4, 0.5}}}}, "stitch flags"},
		"on a segment": {[]Line{{Pts: [][2]float64{poly[0], poly[2]}, Stitched: []bool{false}}, {Pts: [][2]float64{poly[1], {0.4, 0.5}}, Stitched: []bool{false}}}, "cross"},
	} {
		t.Run(name, func(t *testing.T) {
			o := Outline{Poly: poly, Stitched: make([]bool, 4), Lines: c.lines}
			err := o.Check()
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("Check: %v, want %q", err, c.want)
			}
		})
	}
	// Lines meeting at a point of each are fine.
	o := Outline{Poly: poly, Stitched: make([]bool, 4), Lines: []Line{
		{Pts: [][2]float64{poly[0], {0.4, 0.5}, poly[2]}, Stitched: []bool{false, true}},
		{Pts: [][2]float64{poly[1], {0.4, 0.5}}, Stitched: []bool{true}},
	}}
	if err := o.Check(); err != nil {
		t.Fatal(err)
	}
	pc, err := o.Mesh(nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	back, err := PieceOutline(pc)
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Lines) != 3 {
		t.Errorf("%d lines back, want 3 (split where they meet)", len(back.Lines))
	}
}

// Drapes hang from outline edges and lines: meshing puts them on the
// triangle edges along them, and PieceOutline gets them back.
func TestMeshDrapes(t *testing.T) {
	poly := square([2]float64{0.4, 0.5}, 0.05)
	// The bottom edge hangs drape 1 (index 2), the diagonal drape 0.
	o := Outline{Poly: poly, Stitched: make([]bool, 4), Drape: []uint16{2, 0, 0, 0}, Edge: 0.01, Lines: []Line{
		{Pts: [][2]float64{poly[3], poly[1]}, Stitched: []bool{false}, Drape: []uint16{1}},
	}}
	if err := o.Check(); err != nil {
		t.Fatal(err)
	}
	pc, err := o.Mesh(nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	p := &Pattern{Materials: DefaultMaterials(Cotton), Drapes: []Drape{DefaultDrape, DefaultDrape}, Pieces: []Piece{*pc}}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	bottom := func(q [2]float64) bool { return math.Abs(q[1]-poly[0][1]) < 1e-12 }
	n := [2]int{}
	for _, de := range pc.Draped {
		a, b := pc.UV[de.Edge[0]], pc.UV[de.Edge[1]]
		if want := uint16(0); bottom(a) && bottom(b) {
			want = 1
			if de.Drape != want {
				t.Errorf("bottom edge %v-%v drape %d, want %d", a, b, de.Drape, want)
			}
		} else if de.Drape != want {
			t.Errorf("line edge %v-%v drape %d, want %d", a, b, de.Drape, want)
		}
		n[de.Drape]++
	}
	if n[0] != len(pc.Lines) || n[1] == 0 {
		t.Errorf("%d line edges draped of %d, %d bottom edges", n[0], len(pc.Lines), n[1])
	}

	back, err := PieceOutline(pc)
	if err != nil {
		t.Fatal(err)
	}
	for i := range back.Poly {
		a, b := back.Poly[i], back.Poly[(i+1)%len(back.Poly)]
		if want := map[bool]uint16{true: 2}[bottom(a) && bottom(b)]; back.DrapeAt(i) != want {
			t.Errorf("edge %v-%v back: drape %d, want %d", a, b, back.DrapeAt(i), want)
		}
	}
	if len(back.Lines) != 1 {
		t.Fatalf("%d lines back, want 1", len(back.Lines))
	}
	for i := range len(back.Lines[0].Pts) - 1 {
		if back.Lines[0].DrapeAt(i) != 1 {
			t.Errorf("line segment %d back: drape %d, want 1", i, back.Lines[0].DrapeAt(i))
		}
	}
	// Reversed, the drapes stay on their edges.
	r := o.Reversed()
	for i := range r.Poly {
		a, b := r.Poly[i], r.Poly[(i+1)%4]
		if want := map[bool]uint16{true: 2}[bottom(a) && bottom(b)]; r.DrapeAt(i) != want {
			t.Errorf("reversed edge %v-%v drape %d, want %d", a, b, r.DrapeAt(i), want)
		}
	}
	if rl := o.Lines[0].Reversed(); rl.DrapeAt(0) != 1 {
		t.Errorf("reversed line drape %d", rl.DrapeAt(0))
	}
	back.Edge = o.Edge
	again, err := back.Mesh(nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	// The edges split differently, but the same length hangs each drape.
	length := func(pc *Piece) (l [2]float64) {
		for _, de := range pc.Draped {
			l[de.Drape] += dist2(pc.UV[de.Edge[0]], pc.UV[de.Edge[1]])
		}
		return l
	}
	if got, want := length(again), length(pc); math.Abs(got[0]-want[0]) > 1e-9 || math.Abs(got[1]-want[1]) > 1e-9 {
		t.Errorf("meshed again: drapes %v long, want %v", got, want)
	}
}

// A cut line meshes to cut edges, which PieceOutline gives back.
func TestMeshCut(t *testing.T) {
	o := Outline{
		Poly:     [][2]float64{{0, -1}, {0.5, -1}, {1, -1}, {1, 0}, {0, 0}},
		Stitched: make([]bool, 5),
		Edge:     0.05,
		Lines:    []Line{{Pts: [][2]float64{{0.5, -1}, {0.5, -0.4}}, Stitched: []bool{false}, Cut: []bool{true}, Trim: []uint16{1}}},
	}
	pc, err := o.Mesh(nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(pc.Cut) == 0 || len(pc.Cut) != len(pc.Lines) {
		t.Fatalf("%d cut edges of %d line edges", len(pc.Cut), len(pc.Lines))
	}
	// The slit's trim is on both its sides.
	if len(pc.Trimmed) != 2*len(pc.Cut) {
		t.Fatalf("%d trimmed edges for %d cut edges", len(pc.Trimmed), len(pc.Cut))
	}
	if err := pc.validatePanel(1, 1); err != nil {
		t.Fatal(err)
	}
	if sl := pc.Slits(); len(sl) != 1 || !sl[0].OK || pc.UV[sl[0].Path[len(sl[0].Path)-1]][1] != -0.4 {
		t.Fatalf("slits %+v", sl)
	}
	back, err := PieceOutline(pc)
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Lines) != 1 || !slices.Equal(back.Lines[0].Cut, slices.Repeat([]bool{true}, len(back.Lines[0].Cut))) ||
		!slices.Equal(back.Lines[0].Trim, slices.Repeat([]uint16{1}, len(back.Lines[0].Cut))) {
		t.Fatalf("lines %+v", back.Lines)
	}
}
