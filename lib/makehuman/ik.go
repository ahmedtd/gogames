package makehuman

import (
	"math"

	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// BoneEnds returns each bone's posed head and tail, given the rest joint
// positions and the bone transforms from Solve.
func (s *Skeleton) BoneEnds(joints []vec3.T, g []Affine) (heads, tails []vec3.T) {
	heads, tails = make([]vec3.T, len(s.Bones)), make([]vec3.T, len(s.Bones))
	for i, b := range s.Bones {
		heads[i] = g[i].Apply(joints[b.HeadJoint])
		tails[i] = g[i].Apply(joints[b.TailJoint])
	}
	return
}

// setWorldRotation sets bone b's entry in pose so that its world rotation
// becomes r, given transforms g that are current for b's ancestors.
func (s *Skeleton) setWorldRotation(pose Pose, g []Affine, b int, r mat33.T) {
	if p := s.Bones[b].Parent; p >= 0 {
		r = mat33.MulMM(mat33.Transpose(g[p].R), r)
	}
	pose[b] = r
}

// Rotate turns bone b (and so everything below it) by angle radians about
// a world axis through its head, on top of its current pose.
func (s *Skeleton) Rotate(joints []vec3.T, pose Pose, b int, axis vec3.T, angle float64) {
	g := s.Solve(joints, pose)
	s.setWorldRotation(pose, g, b, mat33.MulMM(AxisAngle(vec3.Normalize(axis), angle), g[b].R))
}

// Limb is a two-segment chain for IK: Upper rotates about its head (the
// shoulder or hip), Lower about its head (the elbow or knee), and End's
// head (the wrist or ankle) is what reaches for the target. Bones between
// them (twist bones) keep their own pose.
type Limb struct {
	Upper, Lower, End int
	// Hint is the world direction the middle joint bends towards when
	// the limb is straight and the current bend gives no plane.
	Hint vec3.T
}

// Limbs returns the arms and legs of the default skeleton, by name
// ("arm.L", "leg.R" and so on).
func (s *Skeleton) Limbs() map[string]Limb {
	out := map[string]Limb{}
	for _, side := range []string{"L", "R"} {
		out["arm."+side] = Limb{
			Upper: s.Bone("upperarm01." + side), Lower: s.Bone("lowerarm01." + side), End: s.Bone("wrist." + side),
			Hint: vec3.T{0, -0.3, -1}, // elbows back
		}
		out["leg."+side] = Limb{
			Upper: s.Bone("upperleg01." + side), Lower: s.Bone("lowerleg01." + side), End: s.Bone("foot." + side),
			Hint: vec3.T{0, 0, 1}, // knees forward
		}
	}
	return out
}

// SolveLimb poses a limb so that its end joint reaches target (or as near
// as the limb's length allows), keeping the current bend plane. With
// keepEnd, the end bone keeps its world orientation: a planted foot stays
// flat, a hand keeps its angle.
//
// With limits (lim not nil), the middle joint bends only about its hinge
// and within range, and the upper and end bones are clamped to theirs, so
// the end may stop short of the target.
func (s *Skeleton) SolveLimb(joints []vec3.T, pose Pose, lim Limits, l Limb, target vec3.T, keepEnd bool) {
	if lim != nil && lim[l.Lower].Kind == Hinge {
		s.solveHingedLimb(joints, pose, lim, l, target, keepEnd)
		return
	}
	head := func(g []Affine, b int) vec3.T { return g[b].Apply(joints[s.Bones[b].HeadJoint]) }
	g := s.Solve(joints, pose)
	endR := g[l.End].R
	a0, b0, c0 := head(g, l.Upper), head(g, l.Lower), head(g, l.End)
	la, lb := vec3.SubVV(b0, a0).Norm(), vec3.SubVV(c0, b0).Norm()
	reach := vec3.SubVV(target, a0)
	d := reach.Norm()
	if d < 1e-9 || la < 1e-9 || lb < 1e-9 {
		return
	}
	u := vec3.MulVS(reach, 1/d)
	d = min(max(d, math.Abs(la-lb)+1e-6), la+lb-1e-6)

	// The bend direction: the current middle joint's offset from the
	// shoulder-target line, or the hint when the limb is straight.
	perp := func(v vec3.T) vec3.T { return vec3.SubVV(v, vec3.MulVS(u, vec3.IProd(v, u))) }
	v := perp(vec3.SubVV(b0, a0))
	if v.Norm() < 0.02*la {
		v = vec3.AddVV(v, vec3.MulVS(perp(l.Hint), 0.05*la))
	}
	if v.Norm() < 1e-9 {
		v = perp(vec3.T{1, 0, 0})
	}
	v = vec3.Normalize(v)
	cosA := (la*la + d*d - lb*lb) / (2 * la * d)
	sinA := math.Sqrt(max(0, 1-cosA*cosA))
	b1 := vec3.AddVV(a0, vec3.AddVV(vec3.MulVS(u, la*cosA), vec3.MulVS(v, la*sinA)))

	s.setWorldRotation(pose, g, l.Upper, mat33.MulMM(RotationBetween(vec3.SubVV(b0, a0), vec3.SubVV(b1, a0)), g[l.Upper].R))
	g = s.Solve(joints, pose)
	b2, c2 := head(g, l.Lower), head(g, l.End)
	s.setWorldRotation(pose, g, l.Lower, mat33.MulMM(RotationBetween(vec3.SubVV(c2, b2), vec3.SubVV(vec3.AddVV(a0, vec3.MulVS(u, d)), b2)), g[l.Lower].R))
	if keepEnd {
		g = s.Solve(joints, pose)
		s.setWorldRotation(pose, g, l.End, endR)
	}
}

// solveHingedLimb is SolveLimb for a limb whose middle joint is a hinge.
func (s *Skeleton) solveHingedLimb(joints []vec3.T, pose Pose, lim Limits, l Limb, target vec3.T, keepEnd bool) {
	head := func(g []Affine, b int) vec3.T { return g[b].Apply(joints[s.Bones[b].HeadJoint]) }
	g := s.Solve(joints, pose)
	endR := g[l.End].R
	a0 := head(g, l.Upper)
	// The hinge axis in world space: the middle bone turns about it in
	// its parent's frame.
	hingeAxis := func(g []Affine) vec3.T {
		h := lim[l.Lower].A
		if lim[l.Lower].Mirror {
			h = vec3.MulVS(mirrorV(h), -1) // a mirrored axis is an axial vector
		}
		return mat33.MulMV(g[s.Bones[l.Lower].Parent].R, h)
	}
	axis0 := hingeAxis(g)
	want := vec3.SubVV(target, a0).Norm()

	// Bend: the shoulder-to-end distance grows as the hinge straightens,
	// so bisect the hinge angle for the wanted reach.
	h := lim[l.Lower]
	reachAt := func(angle float64) float64 {
		pose[l.Lower] = h.Rotation(angle, 0, 0)
		g := s.Solve(joints, pose)
		return vec3.SubVV(head(g, l.End), head(g, l.Upper)).Norm()
	}
	lo, hi := h.RangeA[0], h.RangeA[1] // most open, most bent
	if reachAt(lo) < reachAt(hi) {
		lo, hi = hi, lo
	}
	switch {
	case want >= reachAt(lo):
		hi = lo
	case want <= reachAt(hi):
		lo = hi
	default:
		for range 40 {
			mid := (lo + hi) / 2
			if reachAt(mid) > want {
				lo = mid
			} else {
				hi = mid
			}
		}
	}
	pose[l.Lower] = h.Rotation((lo+hi)/2, 0, 0)

	// Aim the limb at the target.
	g = s.Solve(joints, pose)
	c := head(g, l.End)
	s.setWorldRotation(pose, g, l.Upper, mat33.MulMM(RotationBetween(vec3.SubVV(c, a0), vec3.SubVV(target, a0)), g[l.Upper].R))

	// Swivel about the shoulder-target line so the hinge axis keeps its
	// direction: the elbow or knee stays on the side it was bending to.
	g = s.Solve(joints, pose)
	u := vec3.Normalize(vec3.SubVV(target, a0))
	perp := func(v vec3.T) vec3.T { return vec3.SubVV(v, vec3.MulVS(u, vec3.IProd(v, u))) }
	want2, have := perp(axis0), perp(hingeAxis(g))
	if want2.Norm() > 1e-6 && have.Norm() > 1e-6 {
		ang := math.Atan2(vec3.IProd(vec3.CProd(have, want2), u), vec3.IProd(have, want2))
		s.setWorldRotation(pose, g, l.Upper, mat33.MulMM(AxisAngle(u, ang), g[l.Upper].R))
	}
	lim.Clamp(pose, l.Upper)
	if keepEnd {
		g = s.Solve(joints, pose)
		s.setWorldRotation(pose, g, l.End, endR)
		lim.Clamp(pose, l.End)
	}
}
