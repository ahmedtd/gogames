package hairstyle

import (
	"math"
	"testing"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// TestSim: on the sphere head, held calm the hair keeps its grown lie;
// turned upside down and free, it falls past the roots; its segments
// keep their lengths and it stays out of the head.
func TestSim(t *testing.T) {
	c, r := mh.V3{0, 1.6, 0}, 0.09
	g, err := Grow(capStyle(0.3), sphere(c, r, 40))
	if err != nil {
		t.Fatal(err)
	}
	head := []Capsule{{A: c, B: c, R: r}}
	run := func(rot mh.M3, maxDist float64, steps int) *Sim {
		xf := mh.RotateAbout(rot, c)
		pts := make([]mh.V3, len(g.Rest))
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
				if l := s.X[i].Sub(s.X[i-1]).Len(); math.Abs(l-gd.Seg) > 0.02*gd.Seg+0.002 {
					t.Fatalf("%s: segment %.4f m, want %.4f", name, l, gd.Seg)
				}
			}
		}
		for i, p := range s.X {
			if d := p.Sub(head[0].A).Len(); d < r-0.001 && s.Along[i] > 0 {
				// The head turns about its middle: A is the same point.
				t.Fatalf("%s: a point %.4f m inside the head", name, r-d)
			}
		}
	}

	calm := run(mh.Identity3(), 0.2, 180)
	check("calm", calm)
	far := 0.0
	for i, p := range calm.X {
		far = max(far, p.Sub(g.Rest[i]).Len()/max(calm.Along[i], 0.05))
	}
	if far > 0.25 {
		t.Errorf("calm, held: a point %.0f%% of its distance down its guide from where it grew", 100*far)
	}

	down := run(mh.AxisAngle(mh.V3{0, 0, 1}, math.Pi), math.Inf(1), 240)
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

// BenchmarkSim is a step of 40 cm hair on the sphere head.
func BenchmarkSim(b *testing.B) {
	c, r := mh.V3{0, 1.6, 0}, 0.09
	g, err := Grow(capStyle(0.4), sphere(c, r, 40))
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
}
