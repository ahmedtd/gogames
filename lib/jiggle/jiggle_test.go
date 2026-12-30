package jiggle

import (
	"math"
	"os"
	"testing"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

func load(t *testing.T) (*mh.Model, []vec3.T) {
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
	verts, err := m.Morph(mh.DefaultFemale().Targets())
	if err != nil {
		t.Fatal(err)
	}
	return m, m.Skeleton.JointPositions(verts)
}

// moved returns the rest-pose transforms moved rigidly by a.
func moved(s *mh.Skeleton, joints []vec3.T, a mh.Affine) []mh.Affine {
	g := s.Solve(joints, mh.Pose{})
	for i := range g {
		g[i] = g[i].Then(a)
	}
	return g
}

// swing returns how far (radians) jiggle bone b turned in g from the
// animated transform a.
func swing(s *mh.Skeleton, joints []vec3.T, g []mh.Affine, a mh.Affine, b int) float64 {
	sb := s.Bones[b]
	h, tl := joints[sb.HeadJoint], joints[sb.TailJoint]
	want := vec3.Normalize(vec3.SubVV(a.Apply(tl), a.Apply(h)))
	got := vec3.Normalize(vec3.SubVV(g[b].Apply(tl), g[b].Apply(h)))
	return math.Acos(min(1, vec3.IProd(want, got)))
}

func TestSteadyMotionStays(t *testing.T) {
	m, joints := load(t)
	s := m.Skeleton
	sim := New(s, joints, Bones(s, mh.DefaultFemale()))
	if len(sim.bones) != 4 {
		t.Fatalf("%d jiggle bones, want 4", len(sim.bones))
	}
	// Walking steadily: once the start's swing dies away, the tissue
	// rides along.
	breast := s.Bone("breast.L")
	for i := range 420 {
		a := mh.Affine{R: mat33.Identity(), T: vec3.T{0, 0, 1.4 * float64(i) / 60}}
		g := moved(s, joints, a)
		sim.Step(g, 1.0/60)
		if i >= 360 {
			if sw := swing(s, joints, g, a, breast); sw > 1e-3 {
				t.Fatalf("frame %d: breast swung %.4f rad under steady motion", i, sw)
			}
		}
	}
}

func TestStopSwings(t *testing.T) {
	m, joints := load(t)
	s := m.Skeleton
	sp := Breast(0.5, 0.5)
	b := s.Bone("breast.L")
	sim := New(s, joints, []Bone{{Index: b, Spring: sp}})
	// Run forward at 3 m/s, then stop dead.
	var x float64
	var swings []float64
	for i := range 360 {
		if i < 60 {
			x += 3.0 / 60
		}
		a := mh.Affine{R: mat33.Identity(), T: vec3.T{0, 0, x}}
		g := moved(s, joints, a)
		sim.Step(g, 1.0/60)
		if i >= 60 {
			// Forward (+z) of the animated tail is positive.
			tail := s.Bones[b].TailJoint
			swings = append(swings, vec3.SubVV(g[b].Apply(joints[tail]), a.Apply(joints[tail]))[2])
		}
	}
	peak, crossings := 0.0, 0
	for i, z := range swings {
		peak = max(peak, z)
		if i > 0 && (swings[i-1] < 0) != (z < 0) {
			crossings++
		}
	}
	// Seconds per swing, from the zero crossings over the first second.
	first := 0
	for i := 1; i < 60; i++ {
		if (swings[i-1] < 0) != (swings[i] < 0) {
			first++
		}
	}
	freq := float64(first) / 2
	last := math.Abs(swings[len(swings)-1])
	t.Logf("peak %.3f m forward, about %.1f Hz (spring %.1f Hz), %.4f m left after 5 s", peak, freq, sp.Frequency, last)
	if peak < 0.01 {
		t.Errorf("stopping swung the breast only %.3f m", peak)
	}
	if math.Abs(freq-sp.Frequency) > 0.6 {
		t.Errorf("swung at about %.1f Hz, spring is %.1f Hz", freq, sp.Frequency)
	}
	if last > 1e-3 {
		t.Errorf("still swinging %.4f m after 5 s", last)
	}
}

func TestLyingSags(t *testing.T) {
	m, joints := load(t)
	s := m.Skeleton
	bones := Bones(s, mh.DefaultFemale())
	sim := New(s, joints, bones)
	// Lie on the back: turn the body -90 degrees about x, face up.
	a := mh.RotateAbout(mh.AxisAngle(vec3.T{1, 0, 0}, -math.Pi/2), vec3.T{})
	var g []mh.Affine
	for range 300 {
		g = moved(s, joints, a)
		sim.Step(g, 1.0/60)
	}
	for _, b := range bones {
		sw := swing(s, joints, g, a, b.Index)
		t.Logf("%s sags %.1f degrees (at most %.1f)", s.Bones[b.Index].Name, sw*180/math.Pi, b.MaxSwing*180/math.Pi)
		if sw < 2*math.Pi/180 || sw > b.MaxSwing+1e-9 {
			t.Errorf("%s sags %.1f degrees", s.Bones[b.Index].Name, sw*180/math.Pi)
		}
	}
	// The breasts sag toward the body's sides: apart.
	tl, tr := s.Bones[s.Bone("breast.L")].TailJoint, s.Bones[s.Bone("breast.R")].TailJoint
	apart := vec3.SubVV(g[s.Bone("breast.L")].Apply(joints[tl]), g[s.Bone("breast.R")].Apply(joints[tr]))[0]
	rest := vec3.SubVV(joints[tl], joints[tr])[0]
	if apart <= rest {
		t.Errorf("lying down, the nipples are %.3f m apart, %.3f standing", apart, rest)
	}
}
