package main

import (
	"math"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// Pose is the small set of joint angles the photos need, relative to the
// template's rest A-pose (radians).
type Pose struct {
	// ArmL, ArmR raise each upper arm sideways (abduction); negative lowers.
	ArmL float64 `json:"arm_l"`
	ArmR float64 `json:"arm_r"`
	// FlexL, FlexR swing each upper arm forward.
	FlexL float64 `json:"flex_l"`
	FlexR float64 `json:"flex_r"`
	// ElbowL, ElbowR bend each forearm forward.
	ElbowL float64 `json:"elbow_l"`
	ElbowR float64 `json:"elbow_r"`
	// LegL, LegR spread each leg sideways.
	LegL float64 `json:"leg_l"`
	LegR float64 `json:"leg_r"`
}

// body is a morphed template ready to pose and render.
type body struct {
	m *mh.Model
	// rest is every base vertex (skin, helpers and joint cubes), grounded so
	// the soles touch y = 0, with any free-form offsets applied to the skin.
	rest   []vec3.T
	joints []vec3.T
	tris   [][3]int32
	nBody  int
	height float64

	bones struct {
		armL, armR, foreL, foreR, legL, legR int
	}
}

// newBody morphs the template by the weighted targets.
func newBody(m *mh.Model, targets map[string]float64) (*body, error) {
	v, err := m.Morph(targets)
	if err != nil {
		return nil, err
	}
	return newBodyFromVerts(m, v, nil), nil
}

// newBodyFromVerts builds a body from morphed vertices plus optional
// per-skin-vertex offsets. Joints are located before the offsets, so the
// offsets move the skin and not the skeleton.
func newBodyFromVerts(m *mh.Model, verts []vec3.T, offsets []vec3.T) *body {
	b := &body{m: m, nBody: m.BodyVerts, tris: m.Triangles()}
	b.rest = append([]vec3.T(nil), verts...)
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, p := range b.rest[:b.nBody] {
		lo, hi = min(lo, p[1]), max(hi, p[1])
	}
	for i := range b.rest {
		b.rest[i][1] -= lo
	}
	b.joints = m.Skeleton.JointPositions(b.rest)
	for i, d := range offsets {
		b.rest[i] = vec3.AddVV(b.rest[i], d)
	}
	b.height = hi - lo
	s := m.Skeleton
	b.bones.armL, b.bones.armR = s.Bone("upperarm01.L"), s.Bone("upperarm01.R")
	b.bones.foreL, b.bones.foreR = s.Bone("lowerarm01.L"), s.Bone("lowerarm01.R")
	b.bones.legL, b.bones.legR = s.Bone("upperleg01.L"), s.Bone("upperleg01.R")
	return b
}

func (b *body) skeletonPose(p Pose) mh.Pose {
	z, x := vec3.T{0, 0, 1}, vec3.T{1, 0, 0}
	pose := mh.Pose{}
	// The left arm is at +X: raising it turns +X toward +Y, a positive
	// rotation about +Z. Mirror for the right.
	pose[b.bones.armL] = mat33.MulMM(mh.AxisAngle(x, -p.FlexL), mh.AxisAngle(z, p.ArmL))
	pose[b.bones.armR] = mat33.MulMM(mh.AxisAngle(x, -p.FlexR), mh.AxisAngle(z, -p.ArmR))
	if p.ElbowL != 0 {
		pose[b.bones.foreL] = mh.AxisAngle(x, -p.ElbowL)
	}
	if p.ElbowR != 0 {
		pose[b.bones.foreR] = mh.AxisAngle(x, -p.ElbowR)
	}
	pose[b.bones.legL] = mh.AxisAngle(z, p.LegL)
	pose[b.bones.legR] = mh.AxisAngle(z, -p.LegR)
	return pose
}

// pose returns the posed skin vertices.
func (b *body) pose(p Pose) []vec3.T {
	out := make([]vec3.T, b.nBody)
	b.poseInto(p, out, nil)
	return out
}

// poseInto writes posed skin vertices to out and, if lin is not nil, each
// vertex's blended rotation.
func (b *body) poseInto(p Pose, out []vec3.T, lin []mat33.T) {
	g := b.m.Skeleton.Solve(b.joints, b.skeletonPose(p))
	b.m.Skeleton.Skin(b.rest, b.nBody, g, out, lin)
}

// armAngle reports the rest pose's left arm angle below horizontal,
// shoulder to wrist (for logging).
func (b *body) armAngle() float64 {
	s := b.m.Skeleton
	sh := b.joints[s.Bones[b.bones.armL].HeadJoint]
	wr := b.joints[s.Bones[s.Bone("wrist.L")].HeadJoint]
	d := vec3.SubVV(wr, sh)
	return math.Atan2(-d[1], d[0])
}
