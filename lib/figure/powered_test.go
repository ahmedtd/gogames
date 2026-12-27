package figure

import (
	"math"
	"testing"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/gogames/lib/vmath/quat"
)

// powered is the base body's powered ragdoll standing at rest, with its
// rest bone transforms.
func powered(t *testing.T) (*Powered, []mh.Affine) {
	t.Helper()
	bm, s, joints := mechanism(t)
	m := testAssets(t).Model
	verts := m.Base.Verts[:m.BodyVerts]
	ground := math.Inf(1)
	for _, v := range verts {
		ground = min(ground, v[1])
	}
	rest := s.Solve(joints, mh.Pose{})
	p, err := NewPowered(bm, verts, joints, s.Limits(joints), ground, rest)
	if err != nil {
		t.Fatal(err)
	}
	return p, rest
}

// worstTurn is the joints' worst miss of their targets (rad).
func (p *Powered) worstTurn() (float64, string) {
	worst, at := 0.0, ""
	for _, part := range p.rd.Parts {
		if j := part.Joint; j != nil && j.Drive {
			rel := p.World.RelativeRotation(j)
			if d := 2 * math.Acos(min(math.Abs(quat.Dot(rel, j.DriveTarget)), 1)); d > worst {
				worst, at = d, part.Name
			}
		}
	}
	return worst, at
}

func (p *Powered) pelvisHeight() float64 { return p.rd.Part("pelvis").Body.Pos[1] }

// TestPoweredStands: at full strength the body stands at rest, its
// joints holding their pose, for 10 s; with the legs limp it falls.
func TestPoweredStands(t *testing.T) {
	p, rest := powered(t)
	h0 := p.pelvisHeight()
	for range 600 { // 10 s: a body too jittery topples after about 3
		p.Step(1.0/60, rest)
	}
	if d := p.pelvisHeight() - h0; math.Abs(d) > 0.03 {
		t.Errorf("standing, the pelvis moved %.0f cm up", d*100)
	}
	if w, at := p.worstTurn(); w > 3*math.Pi/180 {
		t.Errorf("standing, %s is %.1f° off its pose", at, w*180/math.Pi)
	}

	p, rest = powered(t)
	for _, g := range []string{"leg.L", "leg.R"} {
		if err := p.SetStrength(g, 0); err != nil {
			t.Fatal(err)
		}
	}
	if p.Strength("leg.L") != 0 || p.Strength("arm.L") != 1 {
		t.Errorf("strengths %g and %g", p.Strength("leg.L"), p.Strength("arm.L"))
	}
	for range 180 {
		p.Step(1.0/60, rest)
	}
	if h := p.pelvisHeight(); h > h0-0.4*(h0-p.World.Planes[0].Offset) {
		t.Errorf("with the legs limp, the pelvis is still %.0f cm of %.0f up", 100*(h-p.World.Planes[0].Offset), 100*(h0-p.World.Planes[0].Offset))
	}
	if err := p.SetStrength("finger.L", 1); err == nil {
		t.Error("a group without muscles took a strength")
	}
}

// TestPoweredReaches: strong, the arm raises out to the side as the pose
// moves it there; at a twentieth of its strength it can't lift itself.
func TestPoweredReaches(t *testing.T) {
	_, s, joints := mechanism(t)
	lim := s.Limits(joints)
	raised := func(f float64) []mh.Affine {
		pose := mh.Pose{}
		b := s.Bone("upperarm01.L")
		pose[b] = lim[b].Rotation(0, 80*f*math.Pi/180, 0)
		return s.Solve(joints, pose)
	}
	for _, strength := range []float64{1, 0.05} {
		p, _ := powered(t)
		if err := p.SetStrength("arm.L", strength); err != nil {
			t.Fatal(err)
		}
		for i := range 120 {
			p.Step(1.0/60, raised(min(float64(i)/60, 1)))
		}
		var miss float64
		for _, part := range p.rd.Parts {
			if part.Name == "upperarm.L" {
				rel := p.World.RelativeRotation(part.Joint)
				miss = 2 * math.Acos(min(math.Abs(quat.Dot(rel, part.Joint.DriveTarget)), 1)) * 180 / math.Pi
			}
		}
		switch {
		case strength == 1 && miss > 3:
			t.Errorf("at full strength the upper arm is %.1f° off its pose", miss)
		case strength < 1 && miss < 30:
			t.Errorf("at %g strength the upper arm is only %.1f° off its pose", strength, miss)
		}
		t.Logf("strength %g: the upper arm %.1f° off", strength, miss)
	}
}
