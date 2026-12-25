package cloth

import (
	"math"
	"testing"

	"github.com/ahmedtd/gogames/lib/physics"
	"github.com/ahmedtd/gogames/lib/vmath/vec3"
)

const (
	frame = 1.0 / 60
	cols  = 16
	rings = 6
)

// cone is a skirt's rows: rings round the y axis from a waist of radius
// top at height y0 down to a hem of radius bottom length below, each
// anticlockwise seen from above.
func cone(y0, top, bottom, length float64) [][]vec3.T {
	rows := make([][]vec3.T, rings)
	for i := range rings {
		f := float64(i) / (rings - 1)
		r := top + (bottom-top)*f
		y := y0 - length*f
		rows[i] = make([]vec3.T, cols)
		for j := range cols {
			a := 2 * math.Pi * float64(j) / cols
			rows[i][j] = vec3.T{r * math.Cos(a), y, -r * math.Sin(a)}
		}
	}
	return rows
}

func run(c *Cloth, seconds float64, col Colliders, each func()) {
	for range int(math.Round(seconds / frame)) {
		c.Step(frame, col)
		if each != nil {
			each()
		}
	}
}

func hem(c *Cloth) vec3.T {
	var m vec3.T
	for j := range cols {
		m = vec3.AddVV(m, c.X[(rings-1)*cols+j])
	}
	return vec3.DivVS(m, cols)
}

// stretch is the largest ratio of a constraint's length to its rest
// length, over those along the grid's lines (compliance 0).
func stretch(c *Cloth) float64 {
	worst := 0.0
	for _, k := range c.Constraints {
		if k.Compliance == 0 {
			worst = max(worst, vec3.SubVV(c.X[k.B], c.X[k.A]).Norm()/k.Rest)
		}
	}
	return worst
}

func checkFinite(t *testing.T, c *Cloth) {
	t.Helper()
	for i, x := range c.X {
		for _, v := range x {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				t.Fatalf("particle %d at %v", i, x)
			}
		}
	}
}

// TestGridNormals: a cone's normals point outward.
func TestGridNormals(t *testing.T) {
	c := Grid(cone(0, 0.15, 0.3, 0.5), true, DefaultGrid)
	for i, n := range c.Normal {
		radial := vec3.Normalize(vec3.T{c.X[i][0], 0, c.X[i][2]})
		if vec3.IProd(n, radial) < 0.8 {
			t.Fatalf("particle %d: normal %v at %v", i, n, c.X[i])
		}
	}
}

// TestHang: a flared skirt pinned at its waist falls in under gravity,
// its hem hanging the cloth's length below, without stretching.
func TestHang(t *testing.T) {
	c := Grid(cone(0, 0.15, 0.3, 0.5), true, DefaultGrid)
	// Its hem ring buckles at about 2.5 s, then it settles.
	run(c, 7, Colliders{}, nil)
	checkFinite(t, c)
	h := hem(c)
	slant := math.Hypot(0.5, 0.15)
	if h[1] > -0.9*slant || h[1] < -slant*1.05 {
		t.Errorf("hem at %.3f, want about %.3f", h[1], -slant)
	}
	if s := stretch(c); s > 1.03 {
		t.Errorf("stretches %.3f", s)
	}
	// Settled: it barely moves.
	for i, v := range c.V {
		if v.Norm() > 0.02 {
			t.Fatalf("particle %d still moving at %.3f m/s", i, v.Norm())
		}
	}
}

// TestFlip: hung upside down, the skirt falls the other way, past its
// waist.
func TestFlip(t *testing.T) {
	c := Grid(cone(0, 0.15, 0.3, 0.5), true, DefaultGrid)
	// A little off straight, as it never is exactly.
	c.Gravity = vec3.MulVS(vec3.Normalize(vec3.T{0.05, 1, 0}), 9.81)
	run(c, 3, Colliders{}, nil)
	checkFinite(t, c)
	if h := hem(c); h[1] < 0.4 {
		t.Errorf("hem at %.3f, want it above the waist", h[1])
	}
	if s := stretch(c); s > 1.03 {
		t.Errorf("stretches %.3f", s)
	}
}

// TestDrag: a skirt whose waist is dragged along just above the ground
// trails behind it, on the ground and never through it.
func TestDrag(t *testing.T) {
	c := Grid(cone(0.1, 0.15, 0.3, 0.5), true, DefaultGrid)
	ground := Colliders{Planes: []physics.Plane{{Normal: vec3.T{0, 1, 0}}}}
	waist := append([]vec3.T(nil), c.Target[:cols]...)
	run(c, 1, ground, nil) // settle on the ground
	low := math.Inf(1)
	tm := 0.0
	run(c, 1.5, ground, func() {
		tm += frame
		for j := range cols {
			c.Target[j] = vec3.AddVV(waist[j], vec3.T{2 * tm, 0, 0})
		}
		for _, x := range c.X {
			low = min(low, x[1])
		}
	})
	checkFinite(t, c)
	if low < c.Radius-1e-6 {
		t.Errorf("a particle went %.4f m into the ground", c.Radius-low)
	}
	if h := hem(c); h[0] > 2*tm-0.2 {
		t.Errorf("hem at x %.3f, waist at %.3f: it doesn't trail", h[0], 2*tm)
	}
	touching := 0
	for _, x := range c.X {
		if x[1] < c.Radius+0.005 {
			touching++
		}
	}
	if touching < cols {
		t.Errorf("%d particles on the ground", touching)
	}
}

// TestCapsule: a leg swinging forward through a skirt pushes it ahead and
// never gets inside it.
func TestCapsule(t *testing.T) {
	c := Grid(cone(0, 0.15, 0.3, 0.5), true, DefaultGrid)
	leg := physics.Capsule{P0: vec3.T{0.08, -0.05, 0}, P1: vec3.T{0.08, -0.8, 0}, Radius: 0.06}
	col := Colliders{Capsules: []physics.Capsule{leg}}
	run(c, 1, col, nil)
	worst := 0.0
	tm := 0.0
	run(c, 1, col, func() {
		tm += frame
		cp := col.Capsules[0]
		for _, x := range c.X[cols:] {
			q := vec3.Lerp(cp.P0, cp.P1, segmentParam(cp.P0, cp.P1, x))
			worst = max(worst, cp.Radius+c.Radius-vec3.SubVV(x, q).Norm())
		}
		// The foot swings 40 degrees forward (-z) about the hip.
		a := 0.7 * math.Sin(math.Pi/2*tm)
		col.Capsules[0].P1 = vec3.T{0.08, -0.05 - 0.75*math.Cos(a), -0.75 * math.Sin(a)}
	})
	checkFinite(t, c)
	if worst > 1e-6 {
		t.Errorf("a particle went %.4f m into the leg", worst)
	}
	front := 0.0
	for _, x := range c.X[(rings-1)*cols:] {
		front = min(front, x[2])
	}
	if front > -0.4 {
		t.Errorf("hem's front at z %.3f: the leg didn't push it forward", front)
	}
}

// TestHold: held within a distance of its targets, the skirt stays
// there whichever way gravity pulls; a backstop keeps it from going
// behind them.
func TestHold(t *testing.T) {
	c := Grid(cone(0, 0.15, 0.3, 0.5), true, DefaultGrid)
	for i := range c.MaxDist {
		c.MaxDist[i] = 0.02
		c.Backstop[i] = 0.005
	}
	c.Gravity = vec3.T{0, 9.81, 0}
	worst, behind := 0.0, 0.0
	run(c, 2, Colliders{}, func() {
		for i, x := range c.X {
			e := vec3.SubVV(x, c.Target[i])
			worst = max(worst, e.Norm())
			behind = max(behind, -vec3.IProd(e, c.Normal[i]))
		}
	})
	if worst > 0.02+1e-9 {
		t.Errorf("a particle went %.4f m from its target", worst)
	}
	if behind > 0.005+1e-9 {
		t.Errorf("a particle went %.4f m behind its target", behind)
	}
	// A drive pulls it back onto the targets.
	for i := range c.Drive {
		c.Drive[i] = 30
	}
	c.Gravity = vec3.T{}
	run(c, 1, Colliders{}, nil)
	for i, x := range c.X {
		if d := vec3.SubVV(x, c.Target[i]).Norm(); d > 0.002 {
			t.Fatalf("driven particle %d is %.4f m from its target", i, d)
		}
	}
}

// TestHoldNarrowed: a hold narrowed on cloth far from its targets (a
// drape held again after a fall) closes in at HoldReturn, not at once.
func TestHoldNarrowed(t *testing.T) {
	c := Grid(cone(0, 0.15, 0.3, 0.5), true, DefaultGrid)
	c.Gravity = vec3.T{}
	off := vec3.T{0.3, 0, 0}
	// Nothing pinned, so it stays where it is put until held.
	for i := range c.X {
		c.W[i] = c.W[len(c.W)-1]
		c.X[i] = vec3.AddVV(c.X[i], off)
	}
	run(c, frame, Colliders{}, nil)
	far := func() float64 {
		d := 0.0
		for i, x := range c.X {
			d = max(d, vec3.SubVV(x, c.Target[i]).Norm())
		}
		return d
	}
	start := far()
	for i := range c.MaxDist {
		c.MaxDist[i] = 0.02
	}
	last := start
	run(c, 1, Colliders{}, func() {
		d := far()
		if d < last-c.HoldReturn*frame-1e-6 {
			t.Fatalf("the hold closed %.4f m in a frame, from %.3f m", last-d, last)
		}
		last = d
	})
	if last > 0.02+1e-9 {
		t.Errorf("after a second the cloth is %.3f m from its targets (started %.3f)", last, start)
	}
}

// TestDeterministic: the same inputs give the same result.
func TestDeterministic(t *testing.T) {
	var out [2][]vec3.T
	for k := range out {
		c := Grid(cone(0.1, 0.15, 0.3, 0.5), true, DefaultGrid)
		col := Colliders{
			Capsules: []physics.Capsule{{P0: vec3.T{0.08, 0, 0}, P1: vec3.T{0.08, -0.8, 0}, Radius: 0.06}},
			Planes:   []physics.Plane{{Normal: vec3.T{0, 1, 0}}},
		}
		run(c, 1, col, nil)
		out[k] = c.X
	}
	for i := range out[0] {
		if out[0][i] != out[1][i] {
			t.Fatalf("particle %d: %v, then %v", i, out[0][i], out[1][i])
		}
	}
}

// BenchmarkStep: a frame of a 16-by-6 skirt against six capsules and the
// ground.
func BenchmarkStep(b *testing.B) {
	c := Grid(cone(0.9, 0.15, 0.3, 0.5), true, DefaultGrid)
	col := Colliders{Planes: []physics.Plane{{Normal: vec3.T{0, 1, 0}}}}
	for k := range 6 {
		x := 0.08 * float64(k%2*2-1)
		col.Capsules = append(col.Capsules, physics.Capsule{P0: vec3.T{x, 0.9 - 0.4*float64(k/2), 0}, P1: vec3.T{x, 0.5 - 0.4*float64(k/2), 0}, Radius: 0.06})
	}
	for b.Loop() {
		c.Step(frame, col)
	}
}
