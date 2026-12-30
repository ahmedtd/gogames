package hairstyle

import (
	"fmt"
	"math"
	"testing"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// TestSim: on the sphere head, held calm the hair keeps its grown lie;
// turned upside down and free, it falls past the roots; its segments
// keep their lengths and it stays out of the head.
func TestSim(t *testing.T) {
	c, r := vec3.T{0, 1.6, 0}, 0.09
	g, err := Grow(capStyle(0.3), sphere(c, r, 40))
	if err != nil {
		t.Fatal(err)
	}
	head := []Capsule{{A: c, B: c, R: r}}
	run := func(rot mat33.T, maxDist float64, steps int) *Sim {
		xf := mh.RotateAbout(rot, c)
		pts := make([]vec3.T, len(g.Rest))
		for i, p := range g.Rest {
			pts[i] = xf.Apply(p)
		}
		s := NewSim(g, pts)
		for i := range s.MaxDist {
			s.MaxDist[i] = maxDist * s.Along[i]
		}
		col := Colliders{Capsules: []Capsule{{A: xf.Apply(c), B: xf.Apply(c), R: r}}}
		for range steps {
			s.Step(1.0/60, col)
		}
		return s
	}
	check := func(name string, s *Sim) {
		for _, gd := range g.Guides {
			for j := 1; j < gd.N; j++ {
				i := gd.First + j
				if l := vec3.SubVV(s.X[i], s.X[i-1]).Norm(); math.Abs(l-gd.Seg) > 0.02*gd.Seg+0.002 {
					t.Fatalf("%s: segment %.4f m, want %.4f", name, l, gd.Seg)
				}
			}
		}
		for i, p := range s.X {
			if d := vec3.SubVV(p, head[0].A).Norm(); d < r-0.001 && s.Along[i] > 0 {
				// The head turns about its middle: A is the same point.
				t.Fatalf("%s: a point %.4f m inside the head", name, r-d)
			}
		}
	}

	calm := run(mat33.Identity(), 0.2, 180)
	check("calm", calm)
	far := 0.0
	for i, p := range calm.X {
		far = max(far, vec3.SubVV(p, g.Rest[i]).Norm()/max(calm.Along[i], 0.05))
	}
	if far > 0.25 {
		t.Errorf("calm, held: a point %.0f%% of its distance down its guide from where it grew", 100*far)
	}

	down := run(mh.AxisAngle(vec3.T{0, 0, 1}, math.Pi), math.Inf(1), 240)
	check("upside down", down)
	falls := 0
	for _, gd := range g.Guides {
		root, tip := down.X[gd.First], down.X[gd.First+gd.N-1]
		if tip[1] < root[1]-0.05 {
			falls++
		}
	}
	if falls < len(g.Guides)*9/10 {
		t.Errorf("upside down: %d of %d guides' tips hang 5 cm below their roots", falls, len(g.Guides))
	}
	t.Logf("calm: at most %.0f%% of a point's distance down from where it grew; upside down, %d of %d tips fallen", 100*far, falls, len(g.Guides))
}

// BenchmarkSim is a step of 40 cm hair on the sphere head, with no
// volume and with the style files' (volume.go's pass).
func BenchmarkSim(b *testing.B) {
	c, r := vec3.T{0, 1.6, 0}, 0.09
	for _, v := range []float64{0, 0.5} {
		b.Run(fmt.Sprintf("volume%g", v), func(b *testing.B) {
			st := capStyle(0.4)
			st.Regions[0].Volume = v
			g, err := Grow(st, sphere(c, r, 40))
			if err != nil {
				b.Fatal(err)
			}
			s := NewSim(g, g.Rest)
			col := Colliders{Capsules: []Capsule{{A: c, B: c, R: r}}}
			for range 60 {
				s.Step(1.0/60, col)
			}
			b.ReportMetric(float64(len(s.X)), "points")
			for b.Loop() {
				s.Step(1.0/60, col)
			}
		})
	}
}

// TestSimTie holds a ponytail's ring with the head, turned upright and
// upside down: the guides keep through the ring, and the tail falls.
func TestSimTie(t *testing.T) {
	c, r := vec3.T{0, 1.6, 0}, 0.09
	g, err := Grow(tieStyle(0.45, 0), sphere(c, r, 40))
	if err != nil {
		t.Fatal(err)
	}
	gt := &g.Ties[0]
	for _, tc := range []struct {
		name string
		rot  mat33.T
	}{{"calm", mat33.Identity()}, {"upside down", mh.AxisAngle(vec3.T{0, 0, 1}, math.Pi)}} {
		xf := mh.RotateAbout(tc.rot, c)
		pts := make([]vec3.T, len(g.Rest))
		for i, p := range g.Rest {
			pts[i] = xf.Apply(p)
		}
		s := NewSim(g, pts)
		ring := xf.Apply(gt.Rest)
		s.ResetTies([]vec3.T{ring})
		// Held as lib/figure holds a tie at the head.
		s.Ties[0].Drive, s.Ties[0].MaxDist = 8, 0.005
		col := Colliders{Capsules: []Capsule{{A: c, B: c, R: r}}}
		for range 240 {
			s.Step(1.0/60, col)
		}
		tie := s.Ties[0].Pos
		if d := vec3.SubVV(tie, ring).Norm(); d > 0.005+1e-9 {
			t.Errorf("%s: the ring %.4f m from its target", tc.name, d)
		}
		worst, falls := 0.0, 0
		for _, gd := range g.Guides {
			worst = max(worst, vec3.SubVV(s.X[gd.First+gd.TieAt], tie).Norm())
			if s.X[gd.First+gd.N-1][1] < tie[1]-0.05 {
				falls++
			}
		}
		if worst > gt.Radius+0.003 {
			t.Errorf("%s: a guide %.4f m from the ring's middle, outside its %.3f m", tc.name, worst, gt.Radius)
		}
		if falls < len(g.Guides)*9/10 {
			t.Errorf("%s: %d of %d tips hang 5 cm below the ring", tc.name, falls, len(g.Guides))
		}
		t.Logf("%s: ring %.4f m from its target, guides within %.4f m of it, %d of %d tips below", tc.name, vec3.SubVV(tie, ring).Norm(), worst, falls, len(g.Guides))
	}
}
