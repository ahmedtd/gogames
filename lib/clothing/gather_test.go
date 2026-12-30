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

// gatherTop is the tube top in cotton, gathered along its top hem, and
// along its bottom one too if both.
func gatherTop(s *Surface, both bool) *Pattern {
	p := tubeTop(s)
	p.Materials = DefaultMaterials(Cotton)
	p.Gathers = []Gather{DefaultGather}
	pc := &p.Pieces[0]
	const rows, cols = 10, 48
	at := func(r, c int) int32 { return int32(r*(cols+1) + c) }
	for c := range cols {
		pc.Gathered = append(pc.Gathered, GatheredEdge{Edge: [2]int32{at(rows, c+1), at(rows, c)}})
		if both {
			pc.Gathered = append(pc.Gathered, GatheredEdge{Edge: [2]int32{at(0, c), at(0, c+1)}})
		}
	}
	return p
}

// TestDressGather: gathered hems fold the cloth near them, as deep as the
// fullness asks, dying out over the run, and don't lift the hems.
func TestDressGather(t *testing.T) {
	_, ss := testSurfaces(t)
	s := ss["female"]
	for _, both := range []bool{false, true} {
		g, err := Conform(gatherTop(s, both), s)
		if err != nil {
			t.Fatal(err)
		}
		d := g.Dress()
		i := slices.IndexFunc(d.Parts, func(p DressPart) bool { return p.Kind == Cotton })
		if i < 0 {
			t.Fatal("no cotton part")
		}
		cloth := d.Parts[i]
		spec, _ := MaterialKind(Cotton)
		// Deepest a fold gets: the widest spacing, the deepest variation.
		f := DefaultGather.Fullness
		deepest := spec.Gather.Pitch * (1 + spec.Gather.Vary) / 4 * math.Sqrt(f*f-1) * 1.3
		folded, maxDepth := 0, 0.0
		for _, fi := range cloth.FaceUVs {
			for _, k := range fi {
				dp := cloth.UVs[k][1] / FoldDepthUV
				maxDepth = max(maxDepth, dp)
				if dp > 0 {
					folded++
				}
			}
		}
		if maxDepth <= 0.3*deepest || maxDepth > deepest {
			t.Errorf("both %v: deepest fold %.2f mm, want up to %.2f", both, maxDepth*1000, deepest*1000)
		}
		if folded == 0 {
			t.Errorf("both %v: no folds", both)
		}
		// Folds reach no farther than the run: none at the hem opposite a
		// single gathered one, the band's height away.
		if !both {
			for ti, u := range g.TriUVs {
				for k, uv := range u {
					if math.Abs(g.UVs[uv][1]-tubeLo) < 1e-6 && cloth.UVs[cloth.FaceUVs[ti][k]][1] > 0 {
						t.Fatalf("a fold at the ungathered hem")
					}
				}
			}
		}
		// Folds lift the cloth only where the mesh holds them, never at
		// the hems.
		atHem := 0.0
		for ti, tr := range g.Tris {
			for k, v := range tr {
				if vv := g.UVs[g.TriUVs[ti][k]][1]; d.Lift != nil && (math.Abs(vv-tubeLo) < 1e-6 || math.Abs(vv-tubeHi) < 1e-6) {
					atHem = max(atHem, d.Lift[v])
				}
			}
		}
		if atHem > 0.001 {
			t.Errorf("lifted %.1f mm at a hem", atHem*1000)
		}
		t.Logf("both %v: deepest fold %.2f mm", both, maxDepth*1000)
	}
}

// TestGatherSide: a gathered line folds the cloth on its left only.
func TestGatherSide(t *testing.T) {
	_, ss := testSurfaces(t)
	s := ss["female"]
	g, err := Conform(gatherTop(s, false), s)
	if err != nil {
		t.Fatal(err)
	}
	b := &dresser{g: g, grid: newUVGrid(g.UVs, g.TriUVs)}
	b.specs = []MaterialSpec{{Gather: GatherSpec{Pitch: 0.01}}}
	l := gatherLine{uv: [][2]float64{{0.35, 0.65}, {0.41, 0.65}}, arc: []float64{0, 0.1}, phase: []float64{0, 10}, depth: []float64{0.003, 0.003}, run: 0.05}
	f := &gatherField{lines: []gatherLine{l}}
	if fa := f.at(b, [2]float64{0.38, 0.66}); fa.depth <= 0 || math.Abs(fa.phase-5) > 1e-9 {
		t.Errorf("on the left: %+v", fa)
	}
	if fa := f.at(b, [2]float64{0.38, 0.64}); fa.depth != 0 {
		t.Errorf("on the right: %+v", fa)
	}
}

func TestGatherRoundTrip(t *testing.T) {
	_, ss := testSurfaces(t)
	p := gatherTop(ss["female"], true)
	p.Gathers = []Gather{{Fullness: 2.2, Run: 0.1}}
	var buf bytes.Buffer
	if err := WriteGarment(&buf, p); err != nil {
		t.Fatal(err)
	}
	q, err := ReadGarment(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(q.Gathers, p.Gathers) || !reflect.DeepEqual(q.Pieces[0].Gathered, p.Pieces[0].Gathered) {
		t.Errorf("gathers %+v %v, want %+v %v", q.Gathers, len(q.Pieces[0].Gathered), p.Gathers, len(p.Pieces[0].Gathered))
	}
	// And back through an outline.
	o, err := PieceOutline(&q.Pieces[0])
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for i := range o.Poly {
		if o.GatherAt(i) > 0 {
			n++
		}
	}
	if n == 0 {
		t.Error("the outline lost its gathers")
	}
}

func TestValidateGathers(t *testing.T) {
	_, ss := testSurfaces(t)
	for _, c := range []struct {
		name string
		edit func(p *Pattern)
		want string
	}{
		{"fullness", func(p *Pattern) { p.Gathers[0].Fullness = 1 }, "fullness"},
		{"run", func(p *Pattern) { p.Gathers[0].Run = 0 }, "run"},
		{"style", func(p *Pattern) { p.Pieces[0].Gathered[0].Gather = 1 }, "out of range"},
		{"twice", func(p *Pattern) {
			p.Pieces[0].Gathered = append(p.Pieces[0].Gathered, p.Pieces[0].Gathered[0])
		}, "gathered twice"},
		{"interior", func(p *Pattern) { p.Pieces[0].Gathered[0].Edge = [2]int32{50, 51} }, "not a border edge"},
	} {
		p := gatherTop(ss["female"], false)
		c.edit(p)
		if err := p.Validate(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
}

func TestNoise1(t *testing.T) {
	lo, hi := 1.0, 0.0
	for i := range 1000 {
		x := float64(i) * 0.037
		n := noise1(x, 7)
		if n != noise1(x, 7) {
			t.Fatal("not repeatable")
		}
		lo, hi = min(lo, n), max(hi, n)
	}
	if lo < 0 || hi >= 1 || hi-lo < 0.5 {
		t.Errorf("noise in [%v, %v]", lo, hi)
	}
}

// TestRelaxLoft: cotton lofts without a relax flag, held to the skin in a
// band along its hems and puffing out between them, within its stretch
// limit where nothing is gathered; gathering gives it slack to puff more.
func TestRelaxLoft(t *testing.T) {
	_, ss := testSurfaces(t)
	s := ss["female"]
	spec, _ := MaterialKind(Cotton)
	var tops [2]float64
	for i, both := range []bool{false, true} {
		p := gatherTop(s, both)
		if !both {
			p.Pieces[0].Gathered, p.Gathers = nil, nil
		}
		if slices.Contains(p.Pieces[0].Relax, true) {
			t.Fatal("the tube top is relax-flagged")
		}
		g, err := Conform(p, s)
		if err != nil {
			t.Fatal(err)
		}
		if !g.Relaxes() {
			t.Fatal("cotton doesn't relax")
		}
		r := g.Relax(s.Rest)
		if r == nil {
			t.Fatal("no relaxation")
		}
		// The hems' band stays on the skin.
		hem := map[int32]bool{}
		for ti, u := range g.TriUVs {
			for k, uv := range u {
				if vv := g.UVs[uv][1]; math.Abs(vv-tubeLo) < 1e-6 || math.Abs(vv-tubeHi) < 1e-6 {
					hem[g.Tris[ti][k]] = true
				}
			}
		}
		for v := range hem {
			if l := r.Offsets[v].Norm(); l > 1e-9 {
				t.Fatalf("both %v: hem vertex %d lifted %.2f mm", both, v, l*1000)
			}
		}
		if r.MaxLift < 0.005 || r.MaxLift > spec.Relax.MaxLift+1e-9 {
			t.Errorf("both %v: puffs %.1f mm, want 5 to %.0f", both, r.MaxLift*1000, spec.Relax.MaxLift*1000)
		}
		// How much it puffs: its mean lift, as the highest point is at the
		// bust, where the body holds the cloth up gathered or not.
		sum := 0.0
		for _, o := range r.Offsets {
			sum += o.Norm()
		}
		tops[i] = sum / float64(r.Free)
		if !both {
			on, x := g.Fit(s.Rest), g.FitRelaxed(s.Rest, r)
			// The body holds the cloth up where it is rounded: it puffs
			// over the bust, not across the flat back.
			var lifts [2]float64
			var counts [2]int
			for v, o := range r.Offsets {
				if l := o.Norm(); l > 0 {
					k := 0
					if on[v][2] < 0 {
						k = 1
					}
					lifts[k] += l
					counts[k]++
				}
			}
			front, back := lifts[0]/float64(counts[0]), lifts[1]/float64(counts[1])
			t.Logf("front %.1f mm, back %.1f mm", front*1000, back*1000)
			if front < 2*back {
				t.Errorf("puffs %.1f mm in front, %.1f across the back", front*1000, back*1000)
			}
			var over []float64
			for _, tr := range g.Tris {
				for k := range 3 {
					a, b := tr[k], tr[(k+1)%3]
					over = append(over, vec3.SubVV(x[a], x[b]).Norm()/vec3.SubVV(on[a], on[b]).Norm())
				}
			}
			slices.Sort(over)
			if q := over[len(over)*99/100]; q > spec.Relax.MaxStretch*1.02 {
				t.Errorf("edges stretch %.3f, past %.2f", q, spec.Relax.MaxStretch)
			}
		}
		t.Logf("both %v: free %d, puff %.1f mm, mean %.1f mm", both, r.Free, r.MaxLift*1000, tops[i]*1000)
	}
	if tops[1] <= tops[0] {
		t.Errorf("gathered puffs %.1f mm on average, no more than ungathered %.1f", tops[1]*1000, tops[0]*1000)
	}
}
