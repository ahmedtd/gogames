package biomech

import (
	"maps"
	"slices"

	"github.com/ahmedtd/gogames/lib/anim"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/gogames/lib/vmath/mat33"
	"github.com/ahmedtd/gogames/lib/vmath/quat"
)

// Bake is the solution s of animation a, as a bake for the body of the
// modifier values body (the model's).
func (m *Model) Bake(a *anim.Animation, s *Solution, body map[string]float64) *anim.Bake {
	b := &anim.Bake{Version: anim.BakeVersion, Name: a.Name, Of: a.Fingerprint(), Rate: a.Rate, Loops: a.Loops, Travel: a.Travel, Body: maps.Clone(body)}
	if b.Body == nil {
		b.Body = map[string]float64{}
	}
	poses := make([]mh.Pose, s.Frames)
	places := make([]mh.V3, s.Frames)
	turned := map[int]bool{}
	id := mh.Identity3()
	for f := range s.Frames {
		poses[f], places[f] = s.Pose(float64(f))
		for bone, r := range poses[f] {
			if r != id {
				turned[bone] = true
			}
		}
	}
	bones := slices.Sorted(maps.Keys(turned))
	for _, bone := range bones {
		b.Bones = append(b.Bones, m.skel.Bones[bone].Name)
	}
	for f := range s.Frames {
		fr := anim.BakedFrame{Place: places[f], Turns: make([][4]float64, len(bones))}
		for i, bone := range bones {
			r, ok := poses[f][bone]
			if !ok {
				r = id
			}
			fr.Turns[i] = quat.FromMat33(mat33.T(r))
		}
		b.Frames = append(b.Frames, fr)
	}
	return b
}
