package ragdoll

import (
	"math"
	"os"
	"testing"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/gogames/lib/physics"
	"github.com/ahmedtd/gogames/lib/vmath/quat"
	"github.com/ahmedtd/gogames/lib/vmath/vec3"
)

type fixture struct {
	model  *mh.Model
	rest   []mh.V3
	joints []mh.V3
	lim    mh.Limits
	ground float64
}

func load(t *testing.T) fixture {
	t.Helper()
	dir := os.Getenv("MAKEHUMAN_DATA")
	if dir == "" {
		var err error
		if dir, err = mh.FindDataDir(); err != nil {
			t.Skip(err)
		}
	}
	if b, err := os.ReadFile(dir + "/3dobjs/base.obj"); err != nil || len(b) < 1000 {
		t.Skip("MakeHuman base mesh missing or not fetched from Git LFS")
	}
	m, err := mh.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	rest, err := m.Morph(nil)
	if err != nil {
		t.Fatal(err)
	}
	joints := m.Skeleton.JointPositions(rest)
	ground := math.Inf(1)
	for _, p := range rest[:m.BodyVerts] {
		ground = min(ground, p[1])
	}
	return fixture{m, rest[:m.BodyVerts], joints, m.Skeleton.Limits(joints), ground}
}

func TestFit(t *testing.T) {
	f := load(t)
	r, err := New(f.model.Skeleton, f.rest, f.joints, f.lim, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Parts) != 16 {
		t.Fatalf("%d parts, want 16", len(r.Parts))
	}
	total := 0.0
	for _, p := range r.Parts {
		c := p.Body.Capsule
		l := vec3.SubVV(c.P1, c.P0).Norm()
		t.Logf("%-10s mass %5.2f kg  radius %.3f  length %.3f", p.Name, p.Body.Mass(), c.Radius, l)
		if c.Radius < 0.02 || c.Radius > 0.2 {
			t.Errorf("%s radius %v", p.Name, c.Radius)
		}
		total += p.Body.Mass()
		// The part's root bone starts within (or at the edge of) its
		// capsule or its parent's.
		head := vec3.T(f.joints[f.model.Skeleton.Bones[p.Root].HeadJoint])
		dist := func(b *physics.Body) float64 {
			return (physics.Capsule{P0: head, P1: head}).Distance(b.WorldCapsule())
		}
		d := dist(p.Body)
		if p.Parent >= 0 {
			d = min(d, dist(r.Parts[p.Parent].Body))
		}
		if d > 0.03 {
			t.Errorf("%s: root bone head %.3f m outside its capsules", p.Name, d)
		}
	}
	if math.Abs(total-65) > 1e-6 {
		t.Errorf("total mass %v, want 65", total)
	}
}

func TestSpawnKeepsPose(t *testing.T) {
	f := load(t)
	s := f.model.Skeleton
	r, err := New(s, f.rest, f.joints, f.lim, Options{})
	if err != nil {
		t.Fatal(err)
	}
	pose := mh.Pose{}
	f.lim.SetAngles(pose, s.Bone("upperleg01.L"), 60, 0, 0)
	f.lim.SetAngles(pose, s.Bone("lowerleg01.L"), 70, 0, 0)
	f.lim.SetAngles(pose, s.Bone("lowerarm01.R"), 80, 0, 0)
	f.lim.SetAngles(pose, s.Bone("finger2-2.R"), 60, 0, 0)
	g := s.Solve(f.joints, pose)
	r.Spawn(physics.NewWorld(), g)
	got := r.Transforms()
	for b := range g {
		p := mh.V3(f.joints[s.Bones[b].TailJoint])
		if d := g[b].Apply(p).Sub(got[b].Apply(p)).Len(); d > 1e-9 {
			t.Errorf("%s moved %v m on spawning", s.Bones[b].Name, d)
		}
	}
}

// TestCapsules: the posed capsules are where Spawn puts the parts.
func TestCapsules(t *testing.T) {
	f := load(t)
	s := f.model.Skeleton
	r, err := New(s, f.rest, f.joints, f.lim, Options{})
	if err != nil {
		t.Fatal(err)
	}
	pose := mh.Pose{}
	f.lim.SetAngles(pose, s.Bone("upperleg01.L"), 60, 0, 0)
	f.lim.SetAngles(pose, s.Bone("lowerleg01.L"), 70, 0, 0)
	g := s.Solve(f.joints, pose)
	got := r.Capsules(g)
	r.Spawn(physics.NewWorld(), g)
	for i, p := range r.Parts {
		want := p.Body.WorldCapsule()
		if d := max(vec3.SubVV(want.P0, got[i].P0).Norm(), vec3.SubVV(want.P1, got[i].P1).Norm()); d > 1e-9 || want.Radius != got[i].Radius {
			t.Errorf("%s: capsule %v, spawned at %v", p.Name, got[i], want)
		}
	}
}

func TestFall(t *testing.T) {
	f := load(t)
	s := f.model.Skeleton
	r, err := New(s, f.rest, f.joints, f.lim, Options{})
	if err != nil {
		t.Fatal(err)
	}
	w := physics.NewWorld()
	w.Planes = []physics.Plane{{Normal: vec3.T{0, 1, 0}, Offset: f.ground}}
	r.Spawn(w, s.Solve(f.joints, mh.Pose{}))
	// A shove backwards at the chest.
	chest := r.Parts[2].Body
	chest.Vel = vec3.T{0, 0, -1.5}

	worstAnchor, worstLimit, lowest := 0.0, 0.0, math.Inf(1)
	worstJoint := ""
	const fps = 60
	for i := range 4 * fps {
		w.Step(1.0 / fps)
		for _, p := range r.Parts {
			b := p.Body
			for _, x := range append(b.Pos[:], b.Rot[:]...) {
				if math.IsNaN(x) || math.IsInf(x, 0) {
					t.Fatalf("step %d: %s went to %v", i, p.Name, b.Pos)
				}
			}
			c := b.WorldCapsule()
			lowest = min(lowest, c.P0[1]-c.Radius-f.ground, c.P1[1]-c.Radius-f.ground)
			if p.Joint == nil {
				continue
			}
			worstAnchor = max(worstAnchor, w.AnchorError(p.Joint))
			if p.Joint.Limit != nil {
				rel := w.RelativeRotation(p.Joint)
				lim := p.Joint.Limit.Clamp(rel)
				if e := quat.RotationVector(quat.Mul(lim, quat.Conjugate(rel))).Norm(); e > worstLimit {
					worstLimit, worstJoint = e, p.Name
				}
			}
		}
	}
	t.Logf("worst anchor gap %.4f m, worst limit excess %.2f deg (%s), lowest point %.4f m",
		worstAnchor, worstLimit*180/math.Pi, worstJoint, lowest)
	if worstAnchor > 0.01 {
		t.Errorf("joints pulled %v m apart", worstAnchor)
	}
	if worstLimit > 3*math.Pi/180 {
		t.Errorf("joints left their limits by %v deg", worstLimit*180/math.Pi)
	}
	if lowest < -0.02 {
		t.Errorf("a part sank %v m into the floor", -lowest)
	}
	// It fell over and came to rest.
	if y := r.Parts[3].Body.Pos[1] - f.ground; y > 0.4 {
		t.Errorf("head still %v m up", y)
	}
	if e := w.KineticEnergy(); e > 1 {
		t.Errorf("still moving: kinetic energy %v J", e)
	}
}

// TestNoEnergyGain checks that a fallen ragdoll only ever loses energy:
// joint limits pressed against the floor once pumped it in, so that the
// body twitched and bounced.
func TestNoEnergyGain(t *testing.T) {
	f := load(t)
	s := f.model.Skeleton
	g := 9.81
	for k := range 8 {
		a := 2 * math.Pi * float64(k) / 8
		push := vec3.T{2 * math.Sin(a), 0, 2 * math.Cos(a)}
		r, err := New(s, f.rest, f.joints, f.lim, Options{})
		if err != nil {
			t.Fatal(err)
		}
		w := physics.NewWorld()
		w.Planes = []physics.Plane{{Normal: vec3.T{0, 1, 0}, Offset: f.ground}}
		r.Spawn(w, s.Solve(f.joints, mh.Pose{}))
		r.Part("chest").Body.Vel = push
		energy := func() float64 {
			e := w.KineticEnergy()
			for _, p := range r.Parts {
				e += p.Body.Mass() * g * (p.Body.Pos[1] - f.ground)
			}
			return e
		}
		gain, last := 0.0, energy()
		for i := range 300 {
			w.Step(1.0 / 60)
			e := energy()
			if i >= 60 { // after the fall's first impacts
				gain += max(e-last, 0)
			}
			last = e
		}
		t.Logf("push %.1f m/s at %3.0f deg: gained %.2f J after 1 s, %.3f J left", push.Norm(), a*180/math.Pi, gain, w.KineticEnergy())
		if gain > 10 {
			t.Errorf("push at %.0f deg: the fallen body gained %.1f J", a*180/math.Pi, gain)
		}
		if e := w.KineticEnergy(); e > 0.5 {
			t.Errorf("push at %.0f deg: still moving after 5 s, %.2f J", a*180/math.Pi, e)
		}
	}
}
