package clothing

import (
	"math"
	"reflect"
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

// Remeshing keeps triangle attributes where the old piece covered.
func TestRemeshKeepsAttributes(t *testing.T) {
	o := Outline{Poly: square([2]float64{0.4, 0.5}, 0.05), Stitched: make([]bool, 4), Edge: 0.01}
	pc, err := o.Mesh(nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i, tr := range pc.Tris {
		if pc.UV[tr[0]][0] < 0.4 && pc.UV[tr[1]][0] < 0.4 && pc.UV[tr[2]][0] < 0.4 {
			pc.Relax[i], pc.TriMat[i] = true, 1
		}
	}
	o.Edge = 0.007
	o.Poly[1][0] += 0.02 // stretch the right side
	np, err := o.Mesh(pc, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i, tr := range np.Tris {
		c := (np.UV[tr[0]][0] + np.UV[tr[1]][0] + np.UV[tr[2]][0]) / 3
		if c < 0.39 && (!np.Relax[i] || np.TriMat[i] != 1) {
			t.Fatalf("triangle at u=%.3f lost its attributes", c)
		}
		if c > 0.41 && (np.Relax[i] || np.TriMat[i] != 0) {
			t.Fatalf("triangle at u=%.3f gained attributes", c)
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
