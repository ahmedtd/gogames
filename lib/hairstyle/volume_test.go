package hairstyle

import (
	"math"
	"slices"
	"testing"

	"github.com/ahmedtd/vmath/vec3"
)

// TestVolume grows the cap of hair on the sphere head with more and more
// volume: the hair on top stands further off the head, and simulated
// from where it grew it stays there, still.
func TestVolume(t *testing.T) {
	c, r := vec3.T{0, 1.6, 0}, 0.09
	b := sphere(c, r, 40)
	last := 0.0
	for _, v := range []float64{0, 0.5, 1} {
		st := capStyle(0.3)
		st.Regions[0].Volume = v
		g, err := Grow(st, b)
		if err != nil {
			t.Fatal(err)
		}
		// How far off the head the hair over its top half is: on average,
		// and the outermost tenth.
		var offs []float64
		for _, gd := range g.Guides {
			for j := 2; j < gd.N; j++ {
				if p := g.Rest[gd.First+j]; p[1] > c[1] {
					offs = append(offs, vec3.SubVV(p, c).Norm()-r)
				}
			}
		}
		mean, top := meanTop(offs)
		if mean < last {
			t.Errorf("volume %v: hair %.1f mm off the head on average, less than with less volume (%.1f mm)", v, 1000*mean, 1000*last)
		}
		last = mean

		s := NewSim(g, g.Rest)
		for i := range s.MaxDist {
			s.MaxDist[i], s.Drive[i] = 0.1*s.Along[i], 8
		}
		col := Colliders{Capsules: []Capsule{{A: c, B: c, R: r}}}
		for range 170 {
			s.Step(1.0/60, col)
		}
		// How fast the points still move (not V, which keeps the speed the
		// head takes away from hair resting on it).
		before := slices.Clone(s.X)
		for range 10 {
			s.Step(1.0/60, col)
		}
		moved, fast := 0.0, 0.0
		for i, p := range s.X {
			moved = max(moved, vec3.SubVV(p, g.Rest[i]).Norm())
			fast = max(fast, vec3.SubVV(p, before[i]).Norm()*6)
		}
		t.Logf("volume %v: on top, %.1f mm off the head on average, %.1f mm the outermost tenth; simulated 3 s, moved at most %.1f mm, at most %.1f mm/s at the end", v, 1000*mean, 1000*top, 1000*moved, 1000*fast)
		if fast > 0.02 {
			t.Errorf("volume %v: a point still moving at %.1f mm/s, held calm", v, 1000*fast)
		}
		if moved > 0.03 {
			t.Errorf("volume %v: a point %.1f mm from where it grew, held calm", v, 1000*moved)
		}
	}
	if last < 0.008 {
		t.Errorf("volume 1: hair %.1f mm off the head on average, want 8 mm or more", 1000*last)
	}
}

// meanTop is xs' mean and the mean of its top tenth.
func meanTop(xs []float64) (float64, float64) {
	if len(xs) == 0 {
		return 0, 0
	}
	sum := 0.0
	for _, x := range xs {
		sum += x
	}
	s := append([]float64(nil), xs...)
	// Partial sort is plenty: the top tenth by selection.
	k := max(1, len(s)/10)
	top := 0.0
	for range k {
		bi := 0
		for i, x := range s {
			if x > s[bi] {
				bi = i
			}
		}
		top += s[bi]
		s[bi] = math.Inf(-1)
	}
	return sum / float64(len(xs)), top / float64(k)
}
