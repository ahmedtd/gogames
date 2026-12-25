package cloth

import (
	"math"
	"testing"

	"github.com/ahmedtd/gogames/lib/physics"
	"github.com/ahmedtd/gogames/lib/vmath/vec3"
)

// legLength is a straight leg's, hip to ankle; legRadius its capsule's.
const (
	legLength = 0.8
	legRadius = 0.065
	hipX      = 0.09
)

// legs are both legs' capsules, the right one (+x) turned by out radians
// about its hip: out to the side, or forward (-z).
func legs(out float64, forward bool) []physics.Capsule {
	l := physics.Capsule{P0: vec3.T{-hipX, 0, 0}, P1: vec3.T{-hipX, -legLength, 0}, Radius: legRadius}
	foot := vec3.T{hipX + legLength*math.Sin(out), -legLength * math.Cos(out), 0}
	if forward {
		foot = vec3.T{hipX, -legLength * math.Cos(out), -legLength * math.Sin(out)}
	}
	r := physics.Capsule{P0: vec3.T{hipX, 0, 0}, P1: foot, Radius: legRadius}
	return []physics.Capsule{l, r}
}

// segmentHitsTriangle reports whether segment p-q crosses triangle a b c.
func segmentHitsTriangle(p, q, a, b, c vec3.T) bool {
	d := vec3.SubVV(q, p)
	e1, e2 := vec3.SubVV(b, a), vec3.SubVV(c, a)
	h := vec3.CProd(d, e2)
	det := vec3.IProd(e1, h)
	if math.Abs(det) < 1e-12 {
		return false
	}
	s := vec3.SubVV(p, a)
	u := vec3.IProd(s, h) / det
	if u < 0 || u > 1 {
		return false
	}
	qq := vec3.CProd(s, e1)
	v := vec3.IProd(d, qq) / det
	if v < 0 || u+v > 1 {
		return false
	}
	t := vec3.IProd(e2, qq) / det
	return t >= 0 && t <= 1
}

// torn reports whether a leg's axis crosses the skirt's surface: the leg
// has gone through the cloth instead of out under the hem.
func torn(c *Cloth, leg physics.Capsule) bool {
	for i := range rings - 1 {
		for j := range cols {
			at := func(i, j int) vec3.T { return c.X[i*cols+j%cols] }
			a, b, cc, d := at(i, j), at(i+1, j), at(i, j+1), at(i+1, j+1)
			if segmentHitsTriangle(leg.P0, leg.P1, a, b, cc) || segmentHitsTriangle(leg.P0, leg.P1, cc, b, d) {
				return true
			}
		}
	}
	return false
}

// spread turns the right leg out to 80 degrees over secs seconds, then
// holds it there half a second, and returns the angle, in degrees, at
// which it first tears through the skirt, or -1.
func spread(c *Cloth, secs float64, forward bool) int {
	col := Colliders{Capsules: legs(0, forward)}
	run(c, 1, col, nil)
	steps := int(math.Round(secs / frame))
	for s := 1; s <= steps+30; s++ {
		deg := 80 * min(1, float64(s)/float64(steps))
		col.Capsules = legs(deg*math.Pi/180, forward)
		c.Step(frame, col)
		if torn(c, col.Capsules[1]) {
			return int(deg)
		}
	}
	return -1
}

// TestLegSpread: a leg turned out to the side or kicked forward, slowly or
// fast, pushes the skirt aside, never through it: full or narrow, free or
// held near its rest shape as an animated body's is. Held, a skirt used to
// tear at 30 to 40 degrees, its holds pulling the cloth back into the leg;
// now holds let go round a contact.
func TestLegSpread(t *testing.T) {
	for _, hem := range []float64{0.3, 0.22} {
		for _, held := range []bool{false, true} {
			for _, secs := range []float64{8, 0.25} {
				for _, forward := range []bool{false, true} {
					c := Grid(cone(0.08, 0.17, hem, 0.5), true, DefaultGrid)
					if held {
						for i := range c.X {
							f := float64(i/cols) / (rings - 1)
							c.MaxDist[i], c.Drive[i] = 0.1*f, 3
						}
					}
					if deg := spread(c, secs, forward); deg >= 0 {
						t.Errorf("hem %.2f m, held %v, over %.2f s, forward %v: tore through at %d degrees", hem, held, secs, forward, deg)
					}
				}
			}
		}
	}
}
