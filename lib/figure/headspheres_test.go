package figure

import (
	"math"
	"testing"
	"time"

	"github.com/ahmedtd/gogames/lib/clothing"
	"github.com/ahmedtd/gogames/lib/hairstyle"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// TestHeadSpheres: the head's spheres lie inside the skin and fill the
// skull: nearly all the scalp (the head's skin above its middle) is
// within a centimetre of one's surface, where the ragdoll's capsule
// stands centimetres off it.
func TestHeadSpheres(t *testing.T) {
	a := testAssets(t)
	rest, joints, sk, rd, _ := hairBody(t)
	start := time.Now()
	sps := HeadSpheres(a.Model, rest)
	t.Logf("%d spheres in %v", len(sps), time.Since(start).Round(time.Millisecond))
	if len(sps) < 3 {
		t.Fatalf("%d spheres", len(sps))
	}
	head := sk.Bone("head")
	hb := sk.Bones[head]
	mid := vec3.MulVS(vec3.AddVV(joints[hb.HeadJoint], joints[hb.TailJoint]), 0.5)
	gap := func(p vec3.T) float64 {
		g := math.Inf(1)
		for _, s := range sps {
			g = min(g, vec3.SubVV(p, s.Center).Norm()-s.Radius)
		}
		return g
	}
	var scalp, near, inside int
	for v, ws := range sk.Weights[:a.Model.BodyVerts] {
		top := false
		for _, w := range ws {
			top = top || int(w.Bone) == head && w.Weight > 0.9
		}
		if !top || rest[v][1] < mid[1] {
			continue
		}
		scalp++
		g := gap(rest[v])
		if g < 0.01 {
			near++
		}
		if g < -0.002 {
			inside++
		}
	}
	// The ragdoll's head capsule, for comparison.
	var capGap float64
	for i, c := range rd.Capsules(identityPose(len(sk.Bones))) {
		if rd.Parts[i].Name == "head" {
			top := joints[hb.TailJoint]
			ab := vec3.SubVV(c.P1, c.P0)
			tt := min(max(vec3.IProd(vec3.SubVV(top, c.P0), ab)/vec3.IProd(ab, ab), 0), 1)
			capGap = vec3.SubVV(top, vec3.AddVV(c.P0, vec3.MulVS(ab, tt))).Norm() - c.Radius
		}
	}
	t.Logf("scalp: %d vertices, %d within 1 cm of a sphere, %d poking through; the head capsule's top %.3f m from the crown", scalp, near, inside, capGap)
	if float64(near) < 0.9*float64(scalp) {
		t.Errorf("%d of %d scalp vertices within 1 cm of a sphere", near, scalp)
	}
	if float64(inside) > 0.02*float64(scalp) {
		t.Errorf("%d of %d scalp vertices inside a sphere", inside, scalp)
	}
}

// TestStyleHang: the long grown style on the default body. Upright and
// calm, it stays near its grown lie; in a hop, with the head nodding, it
// stays out of the head; turned upside down, it falls past the head,
// and stays out of the head's spheres.
func TestStyleHang(t *testing.T) {
	a := testAssets(t)
	rest, joints, sk, rd, _ := hairBody(t)
	st, err := hairstyle.Load("../../data/hairstyles/long.json")
	if err != nil {
		t.Fatal(err)
	}
	s, err := GrowStrands(a.Model, nil, rest[:a.Model.BodyVerts], joints, st)
	if err != nil {
		t.Fatal(err)
	}
	soft, head := SoftSpheres(a.Model, rest), HeadSpheres(a.Model, rest)
	s.FitColliders(HairColliders(rd, soft, head, identityPose(len(sk.Bones)), nil))
	root := sk.Bone("root")
	top := joints[sk.Bones[sk.Bone("head")].TailJoint]
	hip := joints[sk.Bones[sk.Bone("upperleg01.L")].HeadJoint]
	flip := mh.RotateAbout(mh.AxisAngle(vec3.T{0, 0, 1}, math.Pi), hip)
	upside := identityPose(len(sk.Bones))
	for i := range upside {
		upside[i] = flip
	}
	still := func(xf []mh.Affine) func(int) []mh.Affine { return func(int) []mh.Affine { return xf } }
	run := func(pose func(frame int) []mh.Affine) (far, last, inside float64) {
		s.Sim = nil
		var hold clothing.DrapeHold
		var xf []mh.Affine
		for frame := range 240 {
			xf = pose(frame)
			hold.Step(DrapeStep, xf[root], joints[sk.Bones[root].HeadJoint])
			s.Move(xf)
			s.Simulate(hold.Looseness(), frame == 0)
			s.Sim.Step(DrapeStep, s.Collide(HairColliders(rd, soft, head, xf, nil)))
			s.Simulated()
			last = 0
			for i, p := range s.Sim.X {
				d := vec3.SubVV(p, s.Sim.Target[i]).Norm()
				far, last = max(far, d), max(last, d)
			}
			for _, sp := range head {
				c := xf[sp.Bone].Apply(sp.Center)
				for _, p := range s.Sim.X {
					inside = max(inside, sp.Radius-vec3.SubVV(p, c).Norm())
				}
			}
		}
		return far, last, inside
	}
	far, last, inside := run(still(identityPose(len(sk.Bones))))
	t.Logf("upright: at most %.3f m from the targets, %.3f at the end; %.4f m into the head", far, last, inside)
	if far > 0.04 || last > 0.02 {
		t.Errorf("upright: at most %.3f m from the targets, %.3f at the end", far, last)
	}
	if inside > 0.002 {
		t.Errorf("upright: %.4f m into the head", inside)
	}
	// A hop: up 15 cm and down at 2 Hz, the head nodding 20° about the
	// neck.
	neck := sk.Bone("neck01")
	nodAt := joints[sk.Bones[neck].HeadJoint]
	hop := func(frame int) []mh.Affine {
		tt := float64(frame) * DrapeStep
		up := mh.Affine{R: mat33.Identity(), T: vec3.T{0, 0.15 * math.Abs(math.Sin(2*math.Pi*tt)), 0}}
		nod := mh.RotateAbout(mh.AxisAngle(vec3.T{1, 0, 0}, 0.35*math.Sin(4*math.Pi*tt)), nodAt)
		xf := identityPose(len(sk.Bones))
		for b := range xf {
			xf[b] = up
			for p := b; p >= 0; p = sk.Bones[p].Parent {
				if p == neck {
					xf[b] = nod.Then(up)
					break
				}
			}
		}
		return xf
	}
	far, _, inside = run(hop)
	t.Logf("hop: at most %.3f m from the targets; %.4f m into the head", far, inside)
	if inside > 0.003 {
		t.Errorf("hop: %.4f m into the head", inside)
	}
	_, _, inside = run(still(upside))
	topY := flip.Apply(top)[1]
	var tips, lowest float64 = math.Inf(-1), math.Inf(1)
	short := 0
	for _, gd := range s.G.Guides {
		y := s.Sim.X[gd.First+gd.N-1][1]
		tips = max(tips, y)
		if y > topY-0.05 {
			short++
		}
	}
	for _, p := range s.Sim.X {
		lowest = min(lowest, p[1])
	}
	t.Logf("upside down: crown %.3f, highest tip %.3f (%d of %d not 5 cm past it), lowest point %.3f; %.4f m into the head", topY, tips, short, len(s.G.Guides), lowest, inside)
	// Every tip falls past the crown, and all but a few 5 cm past it:
	// with volume, a strand may fold over onto the hair hanging below
	// it, and lie there.
	if tips > topY {
		t.Errorf("upside down: a tip at %.3f, above the crown at %.3f", tips, topY)
	}
	if short > len(s.G.Guides)/50 {
		t.Errorf("upside down: %d of %d tips not 5 cm past the crown at %.3f", short, len(s.G.Guides), topY)
	}
	if lowest > topY-0.15 {
		t.Errorf("upside down: the lowest point at %.3f, not 15 cm past the crown at %.3f", lowest, topY)
	}
	if inside > 0.002 {
		t.Errorf("upside down: %.4f m into the head", inside)
	}
}
