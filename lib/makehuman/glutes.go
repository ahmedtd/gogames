package makehuman

import (
	"fmt"
	"math"

	"github.com/ahmedtd/vmath/vec3"
)

// The default rig has breast bones but none for the buttocks, so Load
// adds a glute bone per side for soft-tissue motion (see lib/jiggle):
//
//   - glute.L / glute.R hang from pelvis.L / pelvis.R. Each runs from the
//     hip joint (the thigh's head) back to the buttock's apex, the
//     rearmost skin vertex near the hip's height.
//   - Each takes part of its pelvis bone's skin weight, fading smoothly
//     from the apex over an ellipsoid sized from the bone's length. It
//     takes weight only from the pelvis bone, so while the glute bones
//     follow their parents the skin deforms exactly as before, in any
//     pose.

// Glute bone shape, in multiples of the hip-to-apex distance: the
// ellipsoid's semi-axes across, up and front-to-back, and the apex search
// band's half height. gluteTake is the share of the pelvis bone's weight
// the glute bone takes at the apex.
const (
	gluteAcross, gluteUp, gluteDepth = 0.7, 0.85, 0.8
	gluteBand                        = 0.5
	gluteTake                        = 1.0
)

// addGlutes adds glute.L and glute.R. verts are the base mesh's vertices
// and body the number of skin vertices among them.
func (s *Skeleton) addGlutes(verts []vec3.T, body int) error {
	joints := s.JointPositions(verts)
	for _, side := range []string{"L", "R"} {
		pelvis, thigh := s.Bone("pelvis."+side), s.Bone("upperleg01."+side)
		if pelvis < 0 || thigh < 0 {
			return fmt.Errorf("skeleton: no pelvis.%s or upperleg01.%s for the glutes", side, side)
		}
		hipJoint := s.Bones[thigh].HeadJoint
		hip := joints[hipJoint]
		sign := math.Copysign(1, hip[0]) // which side of x = 0 the side is on

		// The apex: the rearmost (least z) skin vertex on this side within
		// a band around the hip's height. The band is sized from the hip's
		// distance to the back of the body, found first without it.
		depth := 0.0
		for _, p := range verts[:body] {
			if p[0]*sign > 0 && math.Abs(p[1]-hip[1]) < 0.1 {
				depth = max(depth, hip[2]-p[2])
			}
		}
		apex := -1
		for i, p := range verts[:body] {
			if p[0]*sign > 0 && math.Abs(p[1]-hip[1]) < gluteBand*depth &&
				(apex < 0 || p[2] < verts[apex][2]) {
				apex = i
			}
		}
		if apex < 0 {
			return fmt.Errorf("skeleton: no buttock apex on side %s", side)
		}
		a := verts[apex]
		l := vec3.SubVV(a, hip).Norm()

		bone := len(s.Bones)
		name := "glute." + side
		s.byName[name] = bone
		s.Joints = append(s.Joints, Joint{Name: name + "____tail", Verts: []int32{int32(apex)}})
		s.Bones = append(s.Bones, Bone{Name: name, Parent: pelvis, HeadJoint: hipJoint, TailJoint: len(s.Joints) - 1})

		radii := vec3.T{gluteAcross * l, gluteUp * l, gluteDepth * l}
		for v, p := range verts[:body] {
			if p[0]*sign <= 0 || p[2] >= hip[2] {
				continue
			}
			var r2 float64
			for k := range 3 {
				d := (p[k] - a[k]) / radii[k]
				r2 += d * d
			}
			if r2 >= 1 {
				continue
			}
			take := gluteTake * (1 - r2) * (1 - r2)
			ws := s.Weights[v]
			for k := range ws {
				if int(ws[k].Bone) == pelvis {
					moved := ws[k].Weight * take
					if moved <= 0 {
						break
					}
					ws[k].Weight -= moved
					// The new bone has the highest index, so the list
					// stays sorted by bone.
					s.Weights[v] = append(ws, Influence{Bone: int32(bone), Weight: moved})
					break
				}
			}
		}
	}
	return nil
}
