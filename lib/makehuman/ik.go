package makehuman

import "math"

// BoneEnds returns each bone's posed head and tail, given the rest joint
// positions and the bone transforms from Solve.
func (s *Skeleton) BoneEnds(joints []V3, g []Affine) (heads, tails []V3) {
	heads, tails = make([]V3, len(s.Bones)), make([]V3, len(s.Bones))
	for i, b := range s.Bones {
		heads[i] = g[i].Apply(joints[b.HeadJoint])
		tails[i] = g[i].Apply(joints[b.TailJoint])
	}
	return
}

// setWorldRotation sets bone b's entry in pose so that its world rotation
// becomes r, given transforms g that are current for b's ancestors.
func (s *Skeleton) setWorldRotation(pose Pose, g []Affine, b int, r M3) {
	if p := s.Bones[b].Parent; p >= 0 {
		r = g[p].R.Transpose().Mul(r)
	}
	pose[b] = r
}

// Rotate turns bone b (and so everything below it) by angle radians about
// a world axis through its head, on top of its current pose.
func (s *Skeleton) Rotate(joints []V3, pose Pose, b int, axis V3, angle float64) {
	g := s.Solve(joints, pose)
	s.setWorldRotation(pose, g, b, AxisAngle(axis.Normalize(), angle).Mul(g[b].R))
}

// Limb is a two-segment chain for IK: Upper rotates about its head (the
// shoulder or hip), Lower about its head (the elbow or knee), and End's
// head (the wrist or ankle) is what reaches for the target. Bones between
// them (twist bones) keep their own pose.
type Limb struct {
	Upper, Lower, End int
	// Hint is the world direction the middle joint bends towards when
	// the limb is straight and the current bend gives no plane.
	Hint V3
}

// Limbs returns the arms and legs of the default skeleton, by name
// ("arm.L", "leg.R" and so on).
func (s *Skeleton) Limbs() map[string]Limb {
	out := map[string]Limb{}
	for _, side := range []string{"L", "R"} {
		out["arm."+side] = Limb{
			Upper: s.Bone("upperarm01." + side), Lower: s.Bone("lowerarm01." + side), End: s.Bone("wrist." + side),
			Hint: V3{0, -0.3, -1}, // elbows back
		}
		out["leg."+side] = Limb{
			Upper: s.Bone("upperleg01." + side), Lower: s.Bone("lowerleg01." + side), End: s.Bone("foot." + side),
			Hint: V3{0, 0, 1}, // knees forward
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
func (s *Skeleton) SolveLimb(joints []V3, pose Pose, lim Limits, l Limb, target V3, keepEnd bool) {
	if lim != nil && lim[l.Lower].Kind == Hinge {
		s.solveHingedLimb(joints, pose, lim, l, target, keepEnd)
		return
	}
	head := func(g []Affine, b int) V3 { return g[b].Apply(joints[s.Bones[b].HeadJoint]) }
	g := s.Solve(joints, pose)
	endR := g[l.End].R
	a0, b0, c0 := head(g, l.Upper), head(g, l.Lower), head(g, l.End)
	la, lb := b0.Sub(a0).Len(), c0.Sub(b0).Len()
	reach := target.Sub(a0)
	d := reach.Len()
	if d < 1e-9 || la < 1e-9 || lb < 1e-9 {
		return
	}
	u := reach.Scale(1 / d)
	d = min(max(d, math.Abs(la-lb)+1e-6), la+lb-1e-6)

	// The bend direction: the current middle joint's offset from the
	// shoulder-target line, or the hint when the limb is straight.
	perp := func(v V3) V3 { return v.Sub(u.Scale(v.Dot(u))) }
	v := perp(b0.Sub(a0))
	if v.Len() < 0.02*la {
		v = v.Add(perp(l.Hint).Scale(0.05 * la))
	}
	if v.Len() < 1e-9 {
		v = perp(V3{1, 0, 0})
	}
	v = v.Normalize()
	cosA := (la*la + d*d - lb*lb) / (2 * la * d)
	sinA := math.Sqrt(max(0, 1-cosA*cosA))
	b1 := a0.Add(u.Scale(la * cosA).Add(v.Scale(la * sinA)))

	s.setWorldRotation(pose, g, l.Upper, RotationBetween(b0.Sub(a0), b1.Sub(a0)).Mul(g[l.Upper].R))
	g = s.Solve(joints, pose)
	b2, c2 := head(g, l.Lower), head(g, l.End)
	s.setWorldRotation(pose, g, l.Lower, RotationBetween(c2.Sub(b2), a0.Add(u.Scale(d)).Sub(b2)).Mul(g[l.Lower].R))
	if keepEnd {
		g = s.Solve(joints, pose)
		s.setWorldRotation(pose, g, l.End, endR)
	}
}

// solveHingedLimb is SolveLimb for a limb whose middle joint is a hinge.
func (s *Skeleton) solveHingedLimb(joints []V3, pose Pose, lim Limits, l Limb, target V3, keepEnd bool) {
	head := func(g []Affine, b int) V3 { return g[b].Apply(joints[s.Bones[b].HeadJoint]) }
	g := s.Solve(joints, pose)
	endR := g[l.End].R
	a0 := head(g, l.Upper)
	// The hinge axis in world space: the middle bone turns about it in
	// its parent's frame.
	hingeAxis := func(g []Affine) V3 {
		h := lim[l.Lower].A
		if lim[l.Lower].Mirror {
			h = mirrorV(h).Scale(-1) // a mirrored axis is an axial vector
		}
		return g[s.Bones[l.Lower].Parent].R.MulV(h)
	}
	axis0 := hingeAxis(g)
	want := target.Sub(a0).Len()

	// Bend: the shoulder-to-end distance grows as the hinge straightens,
	// so bisect the hinge angle for the wanted reach.
	h := lim[l.Lower]
	reachAt := func(angle float64) float64 {
		pose[l.Lower] = h.Rotation(angle, 0, 0)
		g := s.Solve(joints, pose)
		return head(g, l.End).Sub(head(g, l.Upper)).Len()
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
	s.setWorldRotation(pose, g, l.Upper, RotationBetween(c.Sub(a0), target.Sub(a0)).Mul(g[l.Upper].R))

	// Swivel about the shoulder-target line so the hinge axis keeps its
	// direction: the elbow or knee stays on the side it was bending to.
	g = s.Solve(joints, pose)
	u := target.Sub(a0).Normalize()
	perp := func(v V3) V3 { return v.Sub(u.Scale(v.Dot(u))) }
	want2, have := perp(axis0), perp(hingeAxis(g))
	if want2.Len() > 1e-6 && have.Len() > 1e-6 {
		ang := math.Atan2(have.Cross(want2).Dot(u), have.Dot(want2))
		s.setWorldRotation(pose, g, l.Upper, AxisAngle(u, ang).Mul(g[l.Upper].R))
	}
	lim.Clamp(pose, l.Upper)
	if keepEnd {
		g = s.Solve(joints, pose)
		s.setWorldRotation(pose, g, l.End, endR)
		lim.Clamp(pose, l.End)
	}
}
