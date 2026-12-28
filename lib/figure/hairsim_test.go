package figure

import (
	"math"
	"testing"

	"github.com/ahmedtd/gogames/lib/cloth"
	"github.com/ahmedtd/gogames/lib/clothing"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/gogames/lib/ragdoll"
	"github.com/ahmedtd/vmath/vec3"
)

// hairBody is the default body at rest, its joints and skeleton.
func hairBody(t *testing.T) ([]mh.V3, []mh.V3, *mh.Skeleton) {
	a := testAssets(t)
	rest, err := a.Model.Morph(a.Mods.Targets(mh.Values{}))
	if err != nil {
		t.Fatal(err)
	}
	sk := a.Model.Skeleton
	return rest, sk.JointPositions(rest), sk
}

// TestHairRig: long01 gets a grid, short styles and the afro none; at
// rest, placed on its rest grid, the hair is where it was fitted.
func TestHairRig(t *testing.T) {
	a := testAssets(t)
	rest, joints, sk := hairBody(t)
	for _, name := range []string{"afro01", "short02", "bob01"} {
		h, err := a.Hair(mh.Hair, name)
		if err != nil {
			t.Fatal(err)
		}
		if NewHairRig(h, rest, joints, sk) != nil {
			t.Errorf("%s: rigged", name)
		}
	}
	h, err := a.Hair(mh.Hair, "long01")
	if err != nil {
		t.Fatal(err)
	}
	r := NewHairRig(h, rest, joints, sk)
	if r == nil {
		t.Fatal("long01: not rigged")
	}
	t.Logf("long01: %d by %d grid, %d of %d vertices bound", r.Rows, r.Cols, len(r.binds), len(r.pos))
	if r.Rows < 6 || r.Cols < 4 {
		t.Errorf("grid %d by %d, want at least 6 by 4", r.Rows, r.Cols)
	}
	xf := identityPose(len(sk.Bones))
	c := r.NewCloth()
	got := r.Place(xf, c.X, nil)
	worst := 0.0
	for i, p := range got {
		worst = max(worst, p.Sub(r.pos[i]).Len())
	}
	if worst > 1e-6 {
		t.Errorf("placed at rest, worst %.2g m from the fit", worst)
	}
	// The grid's normals face away from the head's axis.
	c.Normal = cloth.GridNormals(c.X, r.Rows, r.Cols, false, c.Normal)
	for k, n := range c.Normal {
		out := vec3.T{c.X[k][0], 0, c.X[k][2] - 0.04}
		if vec3.IProd(n, out) <= 0 {
			t.Errorf("grid point %d's normal %v faces in", k, n)
			break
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
	rest, joints, sk := hairBody(t)
	h, err := a.Hair(mh.Hair, "long01")
	if err != nil {
		t.Fatal(err)
	}
	r := NewHairRig(h, rest, joints, sk)
	rd, err := ragdoll.New(sk, rest[:a.Model.BodyVerts], joints, sk.Limits(joints), ragdoll.Options{})
	if err != nil {
		t.Fatal(err)
	}
	head := sk.Bones[sk.Bone("head")]
	top := joints[head.TailJoint]
	nape := joints[sk.Bones[sk.Bone(hairNape)].HeadJoint]
	run := func(xf []mh.Affine) ([]mh.V3, *cloth.Cloth, float64) {
		c := r.NewCloth()
		r.Targets(c, xf)
		for k := range c.X {
			c.X[k], c.V[k] = c.Target[k], vec3.T{}
		}
		var hold clothing.DrapeHold
		root := sk.Bone("root")
		caps := rd.Capsules(xf)
		var far float64
		for range 180 {
			hold.Step(1.0/60, xf[root], joints[sk.Bones[root].HeadJoint])
			r.Hold(c, hold.Looseness())
			c.Step(1.0/60, cloth.Colliders{Capsules: caps})
			for k := range c.X {
				far = max(far, vec3.SubVV(c.X[k], c.Target[k]).Norm())
			}
		}
		return r.Place(xf, c.X, nil), c, far
	}

	_, _, far := run(identityPose(len(sk.Bones)))
	t.Logf("upright: at most %.3f m from the targets", far)
	if far > hairHold+0.01 {
		t.Errorf("upright: %.3f m from the targets, want under %.2f", far, hairHold+0.01)
	}

	// Upside down about the hips.
	hip := joints[sk.Bones[sk.Bone("upperleg01.L")].HeadJoint]
	flip := mh.RotateAbout(mh.AxisAngle(mh.V3{0, 0, 1}, math.Pi), hip)
	xf := identityPose(len(sk.Bones))
	for i := range xf {
		xf[i] = flip
	}
	got, c, _ := run(xf)
	topY, napeY := flip.Apply(top)[1], flip.Apply(nape)[1]
	lowest := math.Inf(1)
	for _, p := range got {
		lowest = min(lowest, p[1])
	}
	tips := math.Inf(-1)
	for j := range r.Cols {
		tips = max(tips, c.X[(r.Rows-1)*r.Cols+j][1])
	}
	t.Logf("upside down: nape %.3f, crown %.3f, highest tip %.3f, lowest vertex %.3f", napeY, topY, tips, lowest)
	if tips > topY {
		t.Errorf("upside down: a tip at %.3f, above the crown at %.3f", tips, topY)
	}
	if lowest > topY-0.1 {
		t.Errorf("upside down: the lowest vertex at %.3f, not 10 cm past the crown at %.3f", lowest, topY)
	}
}

// BenchmarkHairStep is a frame of long01's simulation: targets, a step
// of the cloth, the vertices placed and packed.
func BenchmarkHairStep(b *testing.B) {
	a := testAssets(b)
	rest, err := a.Model.Morph(a.Mods.Targets(mh.Values{}))
	if err != nil {
		b.Fatal(err)
	}
	sk := a.Model.Skeleton
	joints := sk.JointPositions(rest)
	h, err := a.Hair(mh.Hair, "long01")
	if err != nil {
		b.Fatal(err)
	}
	r := NewHairRig(h, rest, joints, sk)
	rd, err := ragdoll.New(sk, rest[:a.Model.BodyVerts], joints, sk.Limits(joints), ragdoll.Options{})
	if err != nil {
		b.Fatal(err)
	}
	xf := identityPose(len(sk.Bones))
	col := cloth.Colliders{Capsules: rd.Capsules(xf)}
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
