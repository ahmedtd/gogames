package figure

import (
	"testing"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/gogames/lib/physics"
	"github.com/ahmedtd/gogames/lib/ragdoll"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// hairBody is the default body at rest, its joints and skeleton, and its
// ragdoll and colliders at rest.
func hairBody(t testing.TB) ([]vec3.T, []vec3.T, *mh.Skeleton, *ragdoll.Ragdoll, []physics.Capsule) {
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

// identityPose is n bones' transforms at rest.
func identityPose(n int) []mh.Affine {
	xf := make([]mh.Affine, n)
	for i := range xf {
		xf[i] = mh.Affine{R: mat33.Identity()}
	}
	return xf
}
