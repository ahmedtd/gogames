package figure

import (
	"fmt"
	"slices"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// PoseSpec is a named pose: joint angles in degrees, in the joint frames
// of the limit table (lib/makehuman/limits.go says what each means).
type PoseSpec struct {
	Name   string
	Joints []JointAngles
}

// JointAngles are one bone's angles in its joint frame, in degrees.
type JointAngles struct {
	Bone        string
	A, B, Twist float64
}

// both is the same angles on the left and right bone.
func both(bone string, a, b, twist float64) []JointAngles {
	return []JointAngles{{bone + ".L", a, b, twist}, {bone + ".R", a, b, twist}}
}

// Poses are the preset poses. The first is the rest pose.
var Poses = []PoseSpec{
	{Name: "rest"},
	{Name: "T-pose", Joints: both("upperarm01", 40, 0, 0)},
	{Name: "relaxed", Joints: slices.Concat(both("upperarm01", -45, 0, 0), both("lowerarm01", -25, 0, 0))},
	{Name: "walk", Joints: []JointAngles{
		{"upperleg01.L", 24, 0, 0}, {"lowerleg01.L", 8, 0, 0}, {"foot.L", -8, 0, 0},
		{"upperleg01.R", -14, 0, 0}, {"lowerleg01.R", 30, 0, 0}, {"foot.R", 10, 0, 0},
		{"upperarm01.L", -45, -18, 0}, {"upperarm01.R", -45, 20, 0},
		{"lowerarm01.L", -20, 0, 0}, {"lowerarm01.R", 0, 0, 0},
	}},
	{Name: "sit", Joints: slices.Concat(
		both("upperleg01", 88, 0, 0), both("lowerleg01", 90, 0, 0),
		both("upperarm01", -45, 15, 0), both("lowerarm01", 40, 0, 0),
	)},
	{Name: "wave", Joints: []JointAngles{
		{"upperarm01.L", -45, 0, 0}, {"lowerarm01.L", -25, 0, 0},
		{"upperarm01.R", 100, 10, 0}, {"lowerarm01.R", 60, 0, 0}, {"wrist.R", 0, -15, 0},
		{"head", 0, -8, -10},
	}},
	{Name: "guard", Joints: slices.Concat(
		both("upperleg01", 20, -8, 0), both("lowerleg01", 35, 0, 0), both("foot", -12, 0, 0),
		both("upperarm01", -20, 55, 0), both("lowerarm01", 95, 0, 0), both("wrist", 0, 15, 0),
		[]JointAngles{{"spine03", 8, 0, 0}, {"neck01", -6, 0, 0}, {"spine04", 0, 0, 12}},
	)},
}

// PoseByName is the preset pose called name.
func PoseByName(name string) (PoseSpec, bool) {
	i := slices.IndexFunc(Poses, func(p PoseSpec) bool { return p.Name == name })
	if i < 0 {
		return PoseSpec{}, false
	}
	return Poses[i], true
}

// BuildPose turns a pose spec into a Pose.
func BuildPose(s *mh.Skeleton, lim mh.Limits, p PoseSpec) (mh.Pose, error) {
	pose := mh.Pose{}
	for _, j := range p.Joints {
		b := s.Bone(j.Bone)
		if b < 0 {
			return nil, fmt.Errorf("pose %s: no bone %q", p.Name, j.Bone)
		}
		if lim[b].Kind == mh.NoLimit {
			return nil, fmt.Errorf("pose %s: bone %q has no joint frame", p.Name, j.Bone)
		}
		lim.SetAngles(pose, b, j.A, j.B, j.Twist)
	}
	return pose, nil
}

// Blend is the pose f of the way from a to b, angle by angle: a bone
// only one of them sets is at rest in the other.
func Blend(a, b PoseSpec, f float64) PoseSpec {
	out := PoseSpec{Name: fmt.Sprintf("%s-%s", a.Name, b.Name)}
	at := map[string]int{}
	add := func(j JointAngles, w float64) {
		i, ok := at[j.Bone]
		if !ok {
			i = len(out.Joints)
			at[j.Bone] = i
			out.Joints = append(out.Joints, JointAngles{Bone: j.Bone})
		}
		o := &out.Joints[i]
		o.A += w * j.A
		o.B += w * j.B
		o.Twist += w * j.Twist
	}
	for _, j := range a.Joints {
		add(j, 1-f)
	}
	for _, j := range b.Joints {
		add(j, f)
	}
	return out
}
