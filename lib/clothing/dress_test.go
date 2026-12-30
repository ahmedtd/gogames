package clothing

import (
	"math"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/ahmedtd/vmath/vec3"
)

// seamTop is the tube top in two materials, leather on the left of the
// middle column and nylon on its right, sewn together there, with both
// hems stitched.
func seamTop(s *Surface) *Pattern {
	p := tubeTop(s)
	p.Materials = DefaultMaterials(Nylon, Leather)
	pc := &p.Pieces[0]
	const rows, cols, cs = 10, 48, 24
	at := func(r, c int) int32 { return int32(r*(cols+1) + c) }
	for i, tri := range pc.Tris {
		if int(tri[0])%(cols+1) < cs {
			pc.TriMat[i] = 1
		}
	}
	for r := range rows {
		pc.Stitched = append(pc.Stitched, [2]int32{at(r, cs), at(r+1, cs)})
	}
	for c := range cols {
		pc.Stitched = append(pc.Stitched, [2]int32{at(0, c), at(0, c+1)}, [2]int32{at(rows, c), at(rows, c+1)})
	}
	return p
}

// base is a point's place on the garment before its lift.
func base(q Point, verts []vec3.T) vec3.T {
	var x vec3.T
	for k, v := range q.V {
		x = vec3.AddVV(x, vec3.MulVS(verts[v], q.W[k]))
	}
	return x
}

func segDist3(a, b, p vec3.T) float64 {
	d := vec3.SubVV(b, a)
	t := 0.0
	if l2 := vec3.IProd(d, d); l2 > 0 {
		t = min(max(vec3.IProd(vec3.SubVV(p, a), d)/l2, 0), 1)
	}
	return vec3.SubVV(p, vec3.AddVV(a, vec3.MulVS(d, t))).Norm()
}

// nearestEdge is p's distance from the closest of edges, and whether
// that edge joins two faces (faces counts them).
func nearestEdge(p vec3.T, verts []vec3.T, edges map[[2]int32]bool, faces map[[2]int32]int) (float64, bool) {
	best, seam := math.Inf(1), false
	for e := range edges {
		if d := segDist3(verts[e[0]], verts[e[1]], p); d < best {
			best, seam = d, faces[e] == 2
		}
	}
	return best, seam
}

func TestDressSeam(t *testing.T) {
	_, ss := testSurfaces(t)
	s := ss["female"]
	g, err := Conform(seamTop(s), s)
	if err != nil {
		t.Fatal(err)
	}
	stitched := g.StitchedEdges()
	faces := map[[2]int32]int{}
	for _, tr := range g.Tris {
		for k := range 3 {
			faces[edgeKey(tr[k], tr[(k+1)%3])]++
		}
	}
	seamEdges := map[[2]int32]bool{}
	for e := range stitched {
		if faces[e] == 2 {
			seamEdges[e] = true
		}
	}
	seams := len(seamEdges)
	if seams == 0 || seams == len(stitched) {
		t.Fatalf("%d of %d stitched edges join two faces; want the seam's and the hems'", seams, len(stitched))
	}

	start := time.Now()
	d := g.Dress()
	t.Logf("dressed in %v", time.Since(start))
	if d.Skipped != 0 {
		t.Errorf("%d skipped", d.Skipped)
	}
	verts := g.Fit(s.Rest)
	normals := d.Normals(verts)
	byKind := map[string][]*DressPart{}
	for i := range d.Parts {
		p := &d.Parts[i]
		byKind[p.Kind] = append(byKind[p.Kind], p)
		// Every point lands at its lift from the garment.
		for j, x := range p.Place(verts, normals) {
			if got := vec3.SubVV(x, base(p.Points[j], verts)).Norm(); math.Abs(got-math.Abs(p.Points[j].Lift)) > 1e-9 {
				t.Fatalf("%s point %d is %v from the garment, want %v", p.Kind, j, got, p.Points[j].Lift)
			}
		}
		for _, f := range p.FaceUVs {
			for _, u := range f {
				if u < 0 || int(u) >= len(p.UVs) {
					t.Fatalf("%s: UV index %d of %d", p.Kind, u, len(p.UVs))
				}
			}
		}
	}
	if len(byKind[Nylon]) != 1 || len(byKind[Leather]) != 1 || len(byKind[Thread]) != 2 {
		t.Fatalf("parts %v, want nylon, leather and two threads", len(d.Parts))
	}

	// Leather: an outer and an inner face per triangle, and a rim.
	leather, _ := MaterialKind(Leather)
	nl := 0
	for _, m := range g.TriMat {
		if g.Materials[m].Kind == Leather {
			nl++
		}
	}
	lp := byKind[Leather][0]
	var outer, inner, rim, ridge int
	for _, f := range lp.Faces {
		l := [3]float64{lp.Points[f[0]].Lift, lp.Points[f[1]].Lift, lp.Points[f[2]].Lift}
		switch {
		case l == [3]float64{leather.Thickness, leather.Thickness, leather.Thickness}:
			outer++
		case l == [3]float64{}:
			inner++
		case max(l[0], l[1], l[2]) > leather.Thickness:
			ridge++
		default:
			rim++
		}
	}
	if outer != nl || inner != nl || rim == 0 || rim%2 != 0 {
		t.Errorf("leather faces: %d outer, %d inner, %d rim; want %d, %d and pairs", outer, inner, rim, nl, nl)
	}
	if ridge == 0 {
		t.Errorf("no seam ridge on the leather")
	}

	// Thread runs at its inset from a stitched edge; the ridge stays on
	// the seam.
	for _, p := range byKind[Thread] {
		mat := Nylon
		if p.Color == leather.Stitch.Color {
			mat = Leather
		}
		sp, _ := MaterialKind(mat)
		n := 0
		for _, q := range p.Points {
			dist, _ := nearestEdge(base(q, verts), verts, stitched, faces)
			if dist < sp.Stitch.Inset-sp.Stitch.Width/2-0.001 || dist > sp.Stitch.Inset+sp.Stitch.Width/2+0.001 {
				t.Errorf("%s thread %v from the stitched edge, want %v", mat, dist, sp.Stitch.Inset)
				break
			}
			n++
		}
		// Two hems on each side, each about 40 cm here.
		if dashes := len(p.Faces) / 2; dashes < 100 {
			t.Errorf("%s: %d stitches", mat, dashes)
		}
	}
	for _, p := range []*DressPart{lp, byKind[Nylon][0]} {
		sp, _ := MaterialKind(p.Kind)
		for _, q := range p.Points {
			if q.Lift <= sp.Thickness+layerGap/2 {
				continue
			}
			if dist, _ := nearestEdge(base(q, verts), verts, seamEdges, faces); dist > sp.Ridge.Width+0.001 {
				t.Fatalf("%s ridge point %v from the seam", p.Kind, dist)
			}
		}
	}

	if !reflect.DeepEqual(d, g.Dress()) {
		t.Error("Dress is not deterministic")
	}
}

// TestDressOneSidedThread: two pieces, leather and nylon, sewn together
// with the thread on the nylon side only.
func TestDressOneSidedThread(t *testing.T) {
	_, ss := testSurfaces(t)
	s := ss["female"]
	p := seamTop(s)
	const rows, cols, cs = 10, 48, 24
	at := func(r, c int) int32 { return int32(r*(cols+1) + c) }
	// Split the band at the seam column: the leather piece and the nylon
	// piece share its vertices (they weld by UV).
	whole := p.Pieces[0]
	left, right := Piece{Name: "leather", UV: whole.UV}, Piece{Name: "nylon", UV: whole.UV}
	for i, tri := range whole.Tris {
		pc := &right
		if whole.TriMat[i] == 1 {
			pc = &left
		}
		pc.Tris = append(pc.Tris, tri)
		pc.TriMat = append(pc.TriMat, whole.TriMat[i])
		pc.Relax = append(pc.Relax, false)
	}
	for r := range rows {
		e := [2]int32{at(r, cs), at(r+1, cs)}
		left.Stitched = append(left.Stitched, e)
		left.Bare = append(left.Bare, e)
		right.Stitched = append(right.Stitched, e)
	}
	p.Pieces = []Piece{left, right}
	g, err := Conform(p, s)
	if err != nil {
		t.Fatal(err)
	}
	stitched := g.StitchedEdges()
	faces := map[[2]int32]int{}
	for _, tr := range g.Tris {
		for k := range 3 {
			faces[edgeKey(tr[k], tr[(k+1)%3])]++
		}
	}
	seam, hems := map[[2]int32]bool{}, map[[2]int32]bool{}
	for e := range stitched {
		if faces[e] == 2 {
			seam[e] = true
		} else {
			hems[e] = true
		}
	}
	if len(seam) == 0 {
		t.Fatal("no seam")
	}
	d := g.Dress()
	verts := g.Fit(s.Rest)
	ridges := map[string]bool{}
	near := map[string]int{}
	for _, dp := range d.Parts {
		switch dp.Kind {
		case Thread:
			mat := Nylon
			if lm, _ := MaterialKind(Leather); dp.Color == lm.Stitch.Color {
				mat = Leather
			}
			for _, q := range dp.Points {
				// By the seam, away from the corners where the hems'
				// thread meets it.
				x := base(q, verts)
				ds, _ := nearestEdge(x, verts, seam, faces)
				dh, _ := nearestEdge(x, verts, hems, faces)
				if ds < 0.006 && dh > 0.01 {
					near[mat]++
				}
			}
		case Nylon, Leather:
			sp, _ := MaterialKind(dp.Kind)
			for _, q := range dp.Points {
				if q.Lift > sp.Thickness+layerGap/2 {
					ridges[dp.Kind] = true
				}
			}
		}
	}
	if near[Leather] != 0 || near[Nylon] == 0 {
		t.Errorf("thread points by the seam: %v; want nylon only", near)
	}
	if !ridges[Leather] || !ridges[Nylon] {
		t.Errorf("seam ridges on %v; want both sides", ridges)
	}
}

func TestDressDecorations(t *testing.T) {
	_, ss := testSurfaces(t)
	s := ss["female"]
	p := tubeTop(s)
	const size = 0.008
	p.Pieces[0].Decor = []Decoration{
		{Kind: "rivet", UV: chestUV, Size: size},
		{Kind: "brad", UV: [2]float64{chestUV[0] + 0.03, chestUV[1] + 0.03}, Size: size},
		{Kind: Eyelet, UV: [2]float64{chestUV[0] - 0.03, chestUV[1] + 0.03}, Size: size},
		{Kind: "rivet", UV: [2]float64{0.95, 0.95}, Size: size}, // off the garment
		{Kind: "button", UV: chestUV, Size: size},               // unknown
	}
	g, err := Conform(p, s)
	if err != nil {
		t.Fatal(err)
	}
	d := g.Dress()
	if d.Skipped != 2 {
		t.Errorf("%d skipped, want 2", d.Skipped)
	}
	verts := g.Fit(s.Rest)
	normals := d.Normals(verts)
	var metal []*DressPart
	for i := range d.Parts {
		if d.Parts[i].Kind == Metal {
			metal = append(metal, &d.Parts[i])
		}
	}
	if len(metal) != len(DecorKinds) {
		t.Fatalf("%d metal parts, want one of each kind", len(metal))
	}
	if i := slices.IndexFunc(d.Parts, func(p DressPart) bool { return p.Kind == Hole }); i < 0 || len(d.Parts[i].Faces) != decorSegments {
		t.Errorf("no eyelet hole of %d faces", decorSegments)
	}
	for i, kind := range DecorKinds {
		spec, _ := Decor(kind)
		mp := metal[i]
		rings := len(spec.Profile) - 1
		want := decorSegments * (2*(rings-1) + 1) // quads between rings, a cap
		if spec.Hole > 0 {
			want = decorSegments * 2 * rings // quads only, round a hole
		}
		if len(mp.Faces) != want {
			t.Errorf("%s: %d faces, want %d", kind, len(mp.Faces), want)
		}
		// The head is round and as wide as asked, on the unmorphed body and
		// on one squashed sideways: it is rigid.
		for _, squash := range []float64{1, 0.7} {
			vs := slices.Clone(verts)
			for i := range vs {
				vs[i][0] *= squash
			}
			x := mp.Place(vs, d.Normals(vs))
			for k := range decorSegments / 2 {
				d := vec3.SubVV(x[k], x[k+decorSegments/2]).Norm()
				if want := 2 * spec.Profile[0][0] * size; math.Abs(d-want) > 1e-9 {
					t.Fatalf("%s squashed %v: width %v across, want %v", kind, squash, d, want)
				}
			}
		}
		// As high as its profile. The top (a dome's centre) is lifted
		// straight out.
		x := mp.Place(verts, normals)
		h, top := 0.0, 0.0
		for k, q := range mp.Points {
			h = max(h, q.Lift)
			if q.Off == [2]float64{} {
				if l := vec3.SubVV(x[k], base(q, verts)).Norm(); math.Abs(l-q.Lift) > 1e-9 {
					t.Errorf("%s: centre %v out, lifted %v", kind, l, q.Lift)
				}
			}
		}
		for _, pr := range spec.Profile {
			top = max(top, pr[1])
		}
		if want := top*size + layerGap; math.Abs(h-want) > 1e-9 {
			t.Errorf("%s: height %v, want %v", kind, h, want)
		}
	}
}

// TestRelaxStitchedHem: a stitched hem is held at least as tight as a
// plain one where the cloth lifts, and gets no longer.
func TestRelaxStitchedHem(t *testing.T) {
	_, ss := testSurfaces(t)
	s := ss["female"]
	skin := s.Fit(femalePreset(t))
	var hem map[[2]int32]bool
	// worst and total stretch of the hem's edges between moved vertices.
	stretch := func(stitch bool) (worst, total float64) {
		p := cleavageTop(s, 0.03, Nylon)
		const rows, cols = 10, 48
		if stitch {
			for c := range cols {
				p.Pieces[0].Stitched = append(p.Pieces[0].Stitched, [2]int32{int32(rows*(cols+1) + c), int32(rows*(cols+1) + c + 1)})
			}
		}
		g, err := Conform(p, s)
		if err != nil {
			t.Fatal(err)
		}
		if stitch {
			// Stitching only marks border edges, so both garments have the
			// same vertices.
			hem = g.StitchedEdges()
		}
		r := g.Relax(skin)
		x0, x := g.Fit(skin), g.FitRelaxed(skin, r)
		var l0, l float64
		for e := range hem {
			if r.Offsets[e[0]].Norm() == 0 || r.Offsets[e[1]].Norm() == 0 {
				continue
			}
			a, b := vec3.SubVV(x0[e[0]], x0[e[1]]).Norm(), vec3.SubVV(x[e[0]], x[e[1]]).Norm()
			worst = max(worst, b/a)
			l0, l = l0+a, l+b
		}
		if l0 == 0 {
			t.Fatal("no hem edge lifts")
		}
		return worst, l / l0
	}
	sewnWorst, sewn := stretch(true)
	if len(hem) < 48 {
		t.Fatalf("%d stitched edges along a hem of 48", len(hem))
	}
	freeWorst, free := stretch(false)
	t.Logf("lifted hem: worst edge %.4f stitched, %.4f plain; length %.4f stitched, %.4f plain", sewnWorst, freeWorst, sewn, free)
	if sewnWorst > freeWorst+1e-9 || sewn > 1 {
		t.Errorf("stitched hem stretches more than a plain one, or gets longer")
	}
}
