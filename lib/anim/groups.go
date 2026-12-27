package anim

import (
	"strings"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// The bone groups a key may key.
const (
	GroupRoot = "root" // the body's place: the root bone, moved and turned
)

// Groups are the bone groups, in the order the panel shows them.
var Groups = []string{GroupRoot, "torso", "head", "arm.L", "arm.R", "hand.L", "hand.R", "leg.L", "leg.R"}

// groupOfBase is each jointed bone's group by its name without .L/.R; a
// sided group gets the bone's side.
var groupOfBase = map[string]string{
	"spine05": "torso", "spine04": "torso", "spine03": "torso", "spine02": "torso", "spine01": "torso",
	"neck01": "head", "neck02": "head", "neck03": "head", "head": "head", "jaw": "head",
	"clavicle": "arm", "shoulder01": "arm", "upperarm01": "arm", "upperarm02": "arm",
	"lowerarm01": "arm", "lowerarm02": "arm", "wrist": "arm",
	"pelvis": "leg", "upperleg01": "leg", "upperleg02": "leg", "lowerleg01": "leg", "lowerleg02": "leg", "foot": "leg",
}

// GroupOf is bone b's group, or "" for a bone a key can't set (one
// without a joint frame: the face's, the toes', the soft tissue's).
func GroupOf(s *mh.Skeleton, lim mh.Limits, b int) string {
	if s.Bones[b].Parent < 0 {
		return GroupRoot
	}
	if b >= len(lim) || lim[b].Kind == mh.NoLimit {
		return ""
	}
	name := s.Bones[b].Name
	base, side := name, ""
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		base, side = name[:i], name[i:]
	}
	if strings.HasPrefix(base, "finger") || strings.HasPrefix(base, "metacarpal") {
		return "hand" + side
	}
	if g, ok := groupOfBase[base]; ok {
		return g + side
	}
	return ""
}

// GroupBones are each group's bones.
func GroupBones(s *mh.Skeleton, lim mh.Limits) map[string][]int {
	out := map[string][]int{}
	for b := range s.Bones {
		if g := GroupOf(s, lim, b); g != "" {
			out[g] = append(out[g], b)
		}
	}
	return out
}
