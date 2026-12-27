package physics

import (
	"math"
	"testing"

	"github.com/ahmedtd/gogames/lib/vmath/quat"
	"github.com/ahmedtd/gogames/lib/vmath/vec3"
)

func TestCapsuleMass(t *testing.T) {
	// A sphere: I = 2/5 m r^2.
	s := Capsule{Radius: 0.5}.Mass(1000)
	want := 4.0 / 3.0 * math.Pi * 0.125 * 1000
	if math.Abs(s.Mass-want) > 1e-9 {
		t.Errorf("sphere mass %v, want %v", s.Mass, want)
	}
	for i := 0; i < 9; i += 4 {
		if got := s.Inertia[i]; math.Abs(got-0.4*want*0.25) > 1e-9 {
			t.Errorf("sphere inertia[%d] = %v, want %v", i, got, 0.4*want*0.25)
		}
	}
	// A long thin capsule along x is nearly a rod: I = m L^2 / 12 across
	// it, ~0 along it.
	r := Capsule{P0: vec3.T{-1, 0, 0}, P1: vec3.T{1, 0, 0}, Radius: 0.01}.Mass(1000)
	rod := r.Mass * 4 / 12
	if math.Abs(r.Inertia[4]-rod)/rod > 0.02 || math.Abs(r.Inertia[8]-rod)/rod > 0.02 {
		t.Errorf("rod inertia %v, want %v across", r.Inertia, rod)
	}
	if r.Inertia[0] > rod*1e-3 {
		t.Errorf("rod axial inertia %v, want ~0", r.Inertia[0])
	}
}

func TestSegmentDistance(t *testing.T) {
	for _, c := range []struct {
		p1, q1, p2, q2, w1, w2 vec3.T
	}{
		// Crossing at right angles, 1 apart.
		{vec3.T{-1, 0, 0}, vec3.T{1, 0, 0}, vec3.T{0, 1, -1}, vec3.T{0, 1, 1}, vec3.T{0, 0, 0}, vec3.T{0, 1, 0}},
		// End to end.
		{vec3.T{0, 0, 0}, vec3.T{1, 0, 0}, vec3.T{2, 0, 0}, vec3.T{3, 0, 0}, vec3.T{1, 0, 0}, vec3.T{2, 0, 0}},
		// A point and a segment.
		{vec3.T{0.5, 2, 0}, vec3.T{0.5, 2, 0}, vec3.T{0, 0, 0}, vec3.T{1, 0, 0}, vec3.T{0.5, 2, 0}, vec3.T{0.5, 0, 0}},
	} {
		a, b := segmentDistance(c.p1, c.q1, c.p2, c.q2)
		if vec3.SubVV(a, c.w1).Norm() > 1e-9 || vec3.SubVV(b, c.w2).Norm() > 1e-9 {
			t.Errorf("segmentDistance(%v %v, %v %v) = %v %v, want %v %v", c.p1, c.q1, c.p2, c.q2, a, b, c.w1, c.w2)
		}
	}
}

func TestCollideCapsules(t *testing.T) {
	a := Capsule{P0: vec3.T{-1, 0, 0}, P1: vec3.T{1, 0, 0}, Radius: 0.1}
	// Crossed, overlapping by 0.05.
	m := collideCapsules(a, Capsule{P0: vec3.T{0, 0.15, -1}, P1: vec3.T{0, 0.15, 1}, Radius: 0.1}, 0.01)
	if m.count != 1 || math.Abs(m.points[0].separation+0.05) > 1e-9 || vec3.SubVV(m.normal, vec3.T{0, 1, 0}).Norm() > 1e-9 {
		t.Errorf("crossed capsules: %+v", m)
	}
	// Parallel: two points.
	m = collideCapsules(a, Capsule{P0: vec3.T{-0.5, 0.15, 0}, P1: vec3.T{2, 0.15, 0}, Radius: 0.1}, 0.01)
	if m.count != 2 {
		t.Fatalf("parallel capsules: %d points, want 2", m.count)
	}
	if m.points[0].point[0] != -0.5 || m.points[1].point[0] != 1 {
		t.Errorf("parallel contact points %v %v, want x = -0.5 and 1", m.points[0].point, m.points[1].point)
	}
}

var floor = Plane{Normal: vec3.T{0, 1, 0}}

func TestSphereRests(t *testing.T) {
	w := NewWorld()
	w.Planes = []Plane{floor}
	b := NewCapsuleBody(Capsule{P0: vec3.T{0, 1, 0}, P1: vec3.T{0, 1, 0}, Radius: 0.1}, 1000)
	w.AddBody(b)
	for range 120 {
		w.Step(1.0 / 60)
	}
	if math.Abs(b.Pos[1]-0.1) > 1e-3 {
		t.Errorf("sphere rests at y = %v, want 0.1", b.Pos[1])
	}
	if v := b.Vel.Norm(); v > 1e-2 {
		t.Errorf("resting sphere moves at %v m/s", v)
	}
}

func TestCapsuleOnSlope(t *testing.T) {
	for _, c := range []struct {
		deg   float64
		slide bool
	}{{20, false}, {40, true}} {
		w := NewWorld()
		th := c.deg * math.Pi / 180
		// The slope falls toward +x; the capsule lies down it, so it can
		// only slide, not roll.
		n := vec3.T{math.Sin(th), math.Cos(th), 0}
		w.Planes = []Plane{{Normal: n}}
		down := vec3.T{math.Cos(th), -math.Sin(th), 0}
		mid := vec3.MulVS(n, 0.1)
		b := NewCapsuleBody(Capsule{P0: vec3.MulAdd(mid, -0.3, down), P1: vec3.MulAdd(mid, 0.3, down), Radius: 0.1}, 1000)
		w.AddBody(b)
		start := b.Pos
		for range 60 {
			w.Step(1.0 / 60)
		}
		moved := vec3.SubVV(b.Pos, start).Norm()
		if c.slide && moved < 0.5 {
			t.Errorf("%v deg slope: capsule moved %v m, want it to slide", c.deg, moved)
		}
		if !c.slide && moved > 0.01 {
			t.Errorf("%v deg slope: capsule moved %v m, want it to stick", c.deg, moved)
		}
	}
}

func TestPendulum(t *testing.T) {
	w := NewWorld()
	// A ball on a massless 1 m rod, released horizontal.
	b := NewCapsuleBody(Capsule{P0: vec3.T{1, 0, 0}, P1: vec3.T{1, 0, 0}, Radius: 0.05}, 1000)
	w.AddBody(b)
	j := &Joint{Child: b, ChildAnchor: vec3.T{-1, 0, 0}}
	w.AddJoint(j)
	g := w.Gravity.Norm()
	e0 := b.Mass() * g * b.Pos[1]
	maxErr, lowest := 0.0, 0.0
	for range 120 {
		w.Step(1.0 / 60)
		maxErr = max(maxErr, w.AnchorError(j))
		lowest = min(lowest, b.Pos[1])
	}
	if maxErr > 1e-3 {
		t.Errorf("pendulum anchor drifted %v m", maxErr)
	}
	// It swings down to (nearly) the bottom, without gaining energy.
	if lowest > -0.99 {
		t.Errorf("pendulum's lowest point %v, want ~-1", lowest)
	}
	if e := w.KineticEnergy() + b.Mass()*g*b.Pos[1]; e > e0+1e-3*b.Mass() {
		t.Errorf("pendulum energy grew from %v to %v", e0, e)
	}
}

// hinge limits rotations to [lo, hi] radians about z.
type hinge struct{ lo, hi float64 }

func (h hinge) Clamp(rel quat.T) quat.T {
	// Twist about z, clamped.
	a := 2 * math.Atan2(rel[2], rel[3])
	if a > math.Pi {
		a -= 2 * math.Pi
	}
	return quat.AxisAngle(vec3.T{0, 0, 1}, min(max(a, h.lo), h.hi))
}

func TestHingeLimit(t *testing.T) {
	w := NewWorld()
	// A rod hanging out sideways from a world hinge about z: gravity
	// swings it down, the limit stops it at -30 degrees.
	b := NewCapsuleBody(Capsule{P0: vec3.T{0, 0, 0}, P1: vec3.T{1, 0, 0}, Radius: 0.05}, 1000)
	w.AddBody(b)
	j := &Joint{Child: b, ParentAnchor: vec3.T{0, 0, 0}, ChildAnchor: vec3.T{-0.5, 0, 0}, Limit: hinge{-math.Pi / 6, math.Pi / 6}}
	w.AddJoint(j)
	// Push it off the hinge plane too: the limit must hold it about z.
	b.AngVel = vec3.T{3, 0, 0}
	worst := 0.0
	for range 120 {
		w.Step(1.0 / 60)
		rel := w.RelativeRotation(j)
		rv := quat.RotationVector(rel)
		worst = max(worst, math.Abs(rv[0]), math.Abs(rv[1]), -rv[2]-math.Pi/6)
	}
	if worst > 0.01 {
		t.Errorf("hinge left its limit by %v rad", worst)
	}
	rv := quat.RotationVector(w.RelativeRotation(j))
	if math.Abs(rv[2]+math.Pi/6) > 0.02 {
		t.Errorf("hinge settles at %v rad, want -pi/6", rv[2])
	}
}

func TestDrive(t *testing.T) {
	w := NewWorld()
	// A stiff drive holds a 1 m rod level against gravity.
	b := NewCapsuleBody(Capsule{P0: vec3.T{0, 0, 0}, P1: vec3.T{1, 0, 0}, Radius: 0.05}, 1000)
	w.AddBody(b)
	j := &Joint{Child: b, ChildAnchor: vec3.T{-0.5, 0, 0}, Drive: true, DriveTarget: quat.Identity(), DriveCompliance: 1e-5, Damping: 5}
	w.AddJoint(j)
	for range 120 {
		w.Step(1.0 / 60)
	}
	// Sag is about torque times compliance: m g L/2 alpha.
	sag := quat.RotationVector(w.RelativeRotation(j)).Norm()
	want := b.Mass() * w.Gravity.Norm() * 0.5 * 1e-5
	if sag > 2*want+1e-3 {
		t.Errorf("driven rod sags %v rad, want about %v", sag, want)
	}
}

// maxTorque is a drive's cap, the same about every axis.
type maxTorque float64

func (m maxTorque) MaxTorque(vec3.T) float64 { return float64(m) }

// TestDriveLimit: a rigid drive capped above the torque that holds a rod
// level holds it level; capped below, it can't, and the rod hangs where
// gravity's torque is the cap (m g L/2 cos θ = cap).
func TestDriveLimit(t *testing.T) {
	for _, frac := range []float64{1.3, 0.5} {
		w := NewWorld()
		b := NewCapsuleBody(Capsule{P0: vec3.T{0, 0, 0}, P1: vec3.T{1, 0, 0}, Radius: 0.05}, 1000)
		w.AddBody(b)
		hold := b.Mass() * w.Gravity.Norm() * 0.5
		j := &Joint{Child: b, ChildAnchor: vec3.T{-0.5, 0, 0}, Limit: hinge{-math.Pi, math.Pi}, Drive: true, DriveTarget: quat.Identity(), DriveLimit: maxTorque(frac * hold), Damping: 5}
		w.AddJoint(j)
		for range 600 { // the damping makes it creep the last of the way
			w.Step(1.0 / 60)
		}
		droop := -quat.RotationVector(w.RelativeRotation(j))[2]
		if frac > 1 {
			if math.Abs(droop) > 0.01 {
				t.Errorf("capped above the need, the rod droops %.3f rad", droop)
			}
			continue
		}
		if want := math.Acos(frac); math.Abs(droop-want) > 0.01 {
			t.Errorf("capped at %.1f of the need, the rod droops %.3f rad, want %.3f", frac, droop, want)
		}
	}
}

func TestRayCast(t *testing.T) {
	w := NewWorld()
	b := NewCapsuleBody(Capsule{P0: vec3.T{0, 0, -1}, P1: vec3.T{0, 0, 1}, Radius: 0.2}, 1000)
	w.AddBody(b)
	hit, ok := w.RayCast(vec3.T{-5, 0, 0.5}, vec3.T{1, 0, 0}, 10)
	if !ok || hit.Body != b || math.Abs(hit.Distance-4.8) > 1e-9 {
		t.Errorf("side hit: %+v %v", hit, ok)
	}
	hit, ok = w.RayCast(vec3.T{0, 0, 5}, vec3.T{0, 0, -1}, 10)
	if !ok || math.Abs(hit.Distance-3.8) > 1e-9 {
		t.Errorf("cap hit: %+v %v", hit, ok)
	}
	if _, ok = w.RayCast(vec3.T{-5, 0.3, 0}, vec3.T{1, 0, 0}, 10); ok {
		t.Errorf("ray above the capsule hit it")
	}
}

func TestRollingResistance(t *testing.T) {
	for _, rr := range []float64{0, 0.3} {
		w := NewWorld()
		w.Planes = []Plane{floor}
		b := NewCapsuleBody(Capsule{P0: vec3.T{0, 0.1, -0.3}, P1: vec3.T{0, 0.1, 0.3}, Radius: 0.1}, 1000)
		b.RollingResistance = rr
		// Rolling along x without slipping: v = w r.
		b.Vel, b.AngVel = vec3.T{1, 0, 0}, vec3.T{0, 0, -10}
		w.AddBody(b)
		for range 120 {
			w.Step(1.0 / 60)
		}
		if rr == 0 && b.Pos[0] < 1.5 {
			t.Errorf("free capsule rolled only %v m in 2 s", b.Pos[0])
		}
		if rr > 0 && (b.Pos[0] > 0.5 || b.AngVel.Norm() > 0.1) {
			t.Errorf("resisted capsule rolled %v m, still turning at %v rad/s", b.Pos[0], b.AngVel.Norm())
		}
	}
}
