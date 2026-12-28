package figure

import (
	"math"
	"testing"

	"github.com/ahmedtd/gogames/lib/cloth"
	"github.com/ahmedtd/gogames/lib/clothing"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/gogames/lib/physics"
	"github.com/ahmedtd/gogames/lib/ragdoll"
	"github.com/ahmedtd/vmath/vec3"
)

// hairBody is the default body at rest, its joints and skeleton, and its
// ragdoll and colliders at rest.
func hairBody(t testing.TB) ([]mh.V3, []mh.V3, *mh.Skeleton, *ragdoll.Ragdoll, []physics.Capsule) {
	a := testAssets(t)
	rest, err := a.Model.Morph(a.Mods.Targets(mh.Values{}))
	if err != nil {
		t.Fatal(err)
	}
	sk := a.Model.Skeleton
	joints := sk.JointPositions(rest)
	rd, err := ragdoll.New(sk, rest[:a.Model.BodyVerts], joints, sk.Limits(joints), ragdoll.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return rest, joints, sk, rd, BodyColliders(rd, SoftSpheres(a.Model, rest), identityPose(len(sk.Bones)))
}

// hairRigs are the styles rigged, and whether each is a chain.
var hairRigs = []struct {
	name  string
	chain bool
}{{"long01", false}, {"braid01", true}, {"ponytail01", true}}

// TestHairRig: long01 gets a grid, braid01 and ponytail01 chains, the
// short styles and the afro none; at rest, placed on its rest cloth, the
// hair is where it was fitted, and the cloth's normals face out.
func TestHairRig(t *testing.T) {
	a := testAssets(t)
	rest, joints, sk, _, body := hairBody(t)
	for _, name := range []string{"afro01", "short02", "bob01", "bob02"} {
		h, err := a.Hair(mh.Hair, name)
		if err != nil {
			t.Fatal(err)
		}
		if NewHairRig(h, rest, joints, sk, body) != nil {
			t.Errorf("%s: rigged", name)
		}
	}
	xf := identityPose(len(sk.Bones))
	headZ := joints[sk.Bones[sk.Bone("head")].HeadJoint][2]
	for _, s := range hairRigs {
		h, err := a.Hair(mh.Hair, s.name)
		if err != nil {
			t.Fatal(err)
		}
		r := NewHairRig(h, rest, joints, sk, body)
		if r == nil {
			t.Errorf("%s: not rigged", s.name)
			continue
		}
		t.Logf("%s: %d by %d, %d of %d vertices bound", s.name, r.Rows, r.Cols, len(r.binds), len(r.pos))
		if r.Chain() != s.chain {
			t.Errorf("%s: chain %v, want %v", s.name, r.Chain(), s.chain)
		}
		if r.Rows < 4 || !s.chain && r.Cols < 4 {
			t.Errorf("%s: %d by %d, want at least 4 rows (and 4 columns for a grid)", s.name, r.Rows, r.Cols)
		}
		c := r.NewCloth()
		got := r.Place(xf, c.X, nil)
		worst := 0.0
		for i, p := range got {
			worst = max(worst, p.Sub(r.pos[i]).Len())
		}
		if worst > 1e-6 {
			t.Errorf("%s: placed at rest, worst %.2g m from the fit", s.name, worst)
		}
		// Out is away from the head: behind it, as all this hair hangs.
		r.Targets(c, xf)
		for k, n := range c.Normal {
			out := vec3.T{c.X[k][0], 0, c.X[k][2] - headZ}
			if vec3.IProd(n, out) <= 0 {
				t.Errorf("%s: point %d's normal %v faces in", s.name, k, n)
				break
			}
		}
	}
}

func identityPose(n int) []mh.Affine {
	xf := make([]mh.Affine, n)
	for i := range xf {
		xf[i] = mh.Affine{R: mh.Identity3()}
	}
	return xf
}

// TestHairHang: the body turned upside down, the hair falls past the
// head; upright and calm, it stays near its skinned shape.
func TestHairHang(t *testing.T) {
	a := testAssets(t)
	rest, joints, sk, rd, body := hairBody(t)
	soft := SoftSpheres(a.Model, rest)
	head := sk.Bones[sk.Bone("head")]
	top := joints[head.TailJoint]
	root := sk.Bone("root")
	hip := joints[sk.Bones[sk.Bone("upperleg01.L")].HeadJoint]
	flip := mh.RotateAbout(mh.AxisAngle(mh.V3{0, 0, 1}, math.Pi), hip)
	upside := identityPose(len(sk.Bones))
	for i := range upside {
		upside[i] = flip
	}
	topY := flip.Apply(top)[1]
	for _, s := range hairRigs {
		h, err := a.Hair(mh.Hair, s.name)
		if err != nil {
			t.Fatal(err)
		}
		r := NewHairRig(h, rest, joints, sk, body)
		if r == nil {
			t.Fatalf("%s: not rigged", s.name)
		}
		run := func(xf []mh.Affine) ([]mh.V3, *cloth.Cloth, float64, float64) {
			c := r.NewCloth()
			r.Targets(c, xf)
			for k := range c.X {
				c.X[k], c.V[k] = c.Target[k], vec3.T{}
			}
			var hold clothing.DrapeHold
			caps := BodyColliders(rd, soft, xf)
			var far float64
			for range 180 {
				hold.Step(1.0/60, xf[root], joints[sk.Bones[root].HeadJoint])
				r.Hold(c, hold.Looseness())
				c.Step(1.0/60, cloth.Colliders{Capsules: caps})
				for k := range c.X {
					far = max(far, vec3.SubVV(c.X[k], c.Target[k]).Norm())
				}
			}
			last := 0.0
			for k := range c.X {
				last = max(last, vec3.SubVV(c.X[k], c.Target[k]).Norm())
			}
			return r.Place(xf, c.X, nil), c, far, last
		}

		// The hold lets a point wander hairHold freely, and a chain
		// swings a little past that as it starts.
		_, _, far, last := run(identityPose(len(sk.Bones)))
		if last > hairHold || far > hairHold+0.04 {
			t.Errorf("%s upright: at most %.3f m from the targets, %.3f at the end; want under %.2f and %.2f", s.name, far, last, hairHold+0.04, hairHold)
		}
		got, c, _, _ := run(upside)
		lowest := math.Inf(1)
		for _, p := range got {
			lowest = min(lowest, p[1])
		}
		tips := math.Inf(-1)
		for j := range r.Cols {
			tips = max(tips, c.X[(r.Rows-1)*r.Cols+j][1])
		}
		t.Logf("%s: upright at most %.3f m from the targets, %.3f at the end; upside down, crown %.3f, highest tip %.3f, lowest vertex %.3f", s.name, far, last, topY, tips, lowest)
		if tips > topY {
			t.Errorf("%s upside down: a tip at %.3f, above the crown at %.3f", s.name, tips, topY)
		}
		if lowest > topY-0.1 {
			t.Errorf("%s upside down: the lowest vertex at %.3f, not 10 cm past the crown at %.3f", s.name, lowest, topY)
		}
	}
}

// BenchmarkHairStep is a frame of long01's simulation: targets, a step
// of the cloth, the vertices placed and packed.
func BenchmarkHairStep(b *testing.B) {
	a := testAssets(b)
	rest, joints, sk, _, body := hairBody(b)
	h, err := a.Hair(mh.Hair, "long01")
	if err != nil {
		b.Fatal(err)
	}
	r := NewHairRig(h, rest, joints, sk, body)
	xf := identityPose(len(sk.Bones))
	col := cloth.Colliders{Capsules: body}
	c := r.NewCloth()
	var verts []mh.V3
	var vb []byte
	for b.Loop() {
		r.Targets(c, xf)
		c.Step(DrapeStep, col)
		verts = r.Place(xf, c.X, verts)
		vb = h.Topology.PackInto(vb, verts, 0)
	}
}
