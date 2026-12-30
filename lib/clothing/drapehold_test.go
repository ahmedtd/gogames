package clothing

import (
	"math"
	"testing"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// runHold steps h for secs seconds at 60 Hz with the body at t, and
// returns the looseness's least and greatest over the last second.
func runHold(h *DrapeHold, secs float64, body func(t float64) mh.Affine) (lo, hi float64) {
	const dt = 1.0 / 60
	n := int(math.Round(secs / dt))
	lo, hi = 1, 0
	for i := range n {
		h.Step(dt, body(float64(i)*dt), vec3.T{0, 1, 0})
		if float64(n-i)*dt <= 1 {
			lo, hi = min(lo, h.Looseness()), max(hi, h.Looseness())
		}
	}
	return lo, hi
}

func still(r mat33.T, p vec3.T) func(float64) mh.Affine {
	return func(float64) mh.Affine { return mh.Affine{R: r, T: p} }
}

// TestDrapeHold: a calm, upright body holds its drapes; turned over,
// thrown, spun or let go by gameplay it frees them; calm again it holds
// them again, over a while.
func TestDrapeHold(t *testing.T) {
	id := mat33.Identity()
	tilt := func(deg float64) mat33.T { return mh.AxisAngle(vec3.T{0, 0, 1}, deg*math.Pi/180) }
	for _, c := range []struct {
		name   string
		body   func(float64) mh.Affine
		lo, hi float64
	}{
		{"standing", still(id, vec3.T{}), 0, 0},
		{"leaning 20°", still(tilt(20), vec3.T{}), 0, 0},
		{"bent 50°", still(tilt(50), vec3.T{}), 0.2, 0.7},
		{"lying", still(tilt(90), vec3.T{}), 1, 1},
		{"hung", still(tilt(180), vec3.T{}), 1, 1},
		// Walking: 1.3 m/s, bobbing 2 cm at two steps a second, turning
		// 15° each way.
		{"walking", func(t float64) mh.Affine {
			return mh.Affine{
				R: mh.AxisAngle(vec3.T{0, 1, 0}, 0.26*math.Sin(2*math.Pi*t)),
				T: vec3.T{0, 0.02 * math.Sin(4*math.Pi*t), 1.3 * t},
			}
		}, 0, 0.05},
		{"falling", func(t float64) mh.Affine {
			return mh.Affine{R: id, T: vec3.T{0, -4.9 * t * t, 0}}
		}, 0.6, 1},
		{"spinning", func(t float64) mh.Affine {
			return mh.Affine{R: mh.AxisAngle(vec3.T{0, 1, 0}, 8*t), T: vec3.T{}}
		}, 0.95, 1},
		{"turning slowly", func(t float64) mh.Affine {
			return mh.Affine{R: mh.AxisAngle(vec3.T{0, 1, 0}, 1*t), T: vec3.T{}}
		}, 0, 0},
	} {
		var h DrapeHold
		lo, hi := runHold(&h, 2, c.body)
		t.Logf("%s: %.3f to %.3f (turned %.2f, jolted %.2f)", c.name, lo, hi, h.Turned(), h.Jolted())
		if lo < c.lo-1e-9 || hi > c.hi+1e-9 {
			t.Errorf("%s: looseness %.3f to %.3f, want within %.2f to %.2f", c.name, lo, hi, c.lo, c.hi)
		}
	}

	// Gameplay lets go at once, and calm again the hold comes back over a
	// while.
	var h DrapeHold
	h.Loose = 1
	runHold(&h, 0.2, still(id, vec3.T{}))
	if h.Looseness() != 1 {
		t.Errorf("let go, looseness %.3f, want 1", h.Looseness())
	}
	h.Loose = 0
	runHold(&h, 0.1, still(id, vec3.T{}))
	if l := h.Looseness(); l < 0.7 {
		t.Errorf("0.1 s after gameplay's let go ended, looseness %.3f: the hold snapped back", l)
	}
	runHold(&h, 3, still(id, vec3.T{}))
	if l := h.Looseness(); l > 0.01 {
		t.Errorf("3 s calm, looseness %.3f, want held", l)
	}
	// A jump to elsewhere, after Reset, isn't a jolt.
	h.Reset()
	h.Step(1.0/60, mh.Affine{R: tilt(10), T: vec3.T{5, 0, 0}}, vec3.T{0, 1, 0})
	runHold(&h, 0.5, still(tilt(10), vec3.T{5, 0, 0}))
	if l := h.Looseness(); l > 0.01 {
		t.Errorf("reset and moved, looseness %.3f", l)
	}
}

// TestDrapeRigHold: a looseness scales the holds NewCloth gives, the hem
// by it and the rows above less; free, the drape has none; its fitted
// rows stay pinned.
func TestDrapeRigHold(t *testing.T) {
	_, ss := testSurfaces(t)
	_, _, r := dressSkirt(t, ss["female"], DefaultDrape)
	c := r.NewCloth(make([]vec3.T, r.Rows*r.Cols))
	dist := append([]float64(nil), c.MaxDist...)
	drive := append([]float64(nil), c.Drive...)
	fit := r.Fitted()
	for _, loose := range []float64{0, 0.5, 0.9, 1} {
		r.Hold(c, loose)
		last := -1.0 // the last row's own looseness
		for k := range c.X {
			row := r.grid(k) / r.Cols
			if row < fit {
				if c.W[k] != 0 {
					t.Fatalf("loose %.1f: fitted particle %d isn't pinned", loose, k)
				}
				continue
			}
			if loose == 1 {
				if !math.IsInf(c.MaxDist[k], 1) || c.Drive[k] != 0 {
					t.Fatalf("free, particle %d has max %.4f, drive %.3f", k, c.MaxDist[k], c.Drive[k])
				}
				continue
			}
			l := 1 - c.Drive[k]/drive[k]
			if math.Abs(c.MaxDist[k]*(1-l)-dist[k]) > 1e-12 {
				t.Fatalf("loose %.1f: particle %d max %.4f, drive %.3f, from %.4f, %.3f", loose, k, c.MaxDist[k], c.Drive[k], dist[k], drive[k])
			}
			if l > loose+1e-12 || k%r.Cols == 0 && l < last-1e-12 {
				t.Fatalf("loose %.1f: row %d held %.3f loose", loose, row, l)
			}
			if k%r.Cols == 0 {
				last = l
			}
			if row == r.Rows-1 && math.Abs(l-loose) > 1e-12 {
				t.Errorf("loose %.1f: hem held %.3f loose", loose, l)
			}
			if row == fit && loose > 0 && l > loose*loose {
				t.Errorf("loose %.1f: first free row held %.3f loose", loose, l)
			}
		}
	}
	if last := len(c.X) - 1; dist[last] != DefaultDrape.Hold {
		t.Errorf("hem's hold %.3f, want the drape's %.3f", dist[last], DefaultDrape.Hold)
	}
}
