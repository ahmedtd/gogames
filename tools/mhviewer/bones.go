package main

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"strings"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/gogpu/gogpu/input"
)

// Posing. With the bones shown (B), left-drag a bone to pose it: hands and
// feet are moved by IK (the arm or leg follows, and the hand or foot keeps
// its angle); any other bone turns about its head in the view plane, or
// about its own axis with Shift held. Right-click a bone to reset it.

// hiddenBones are prefixes of bones not drawn or pickable: the face rig,
// toes and other helpers that would only clutter the view.
var hiddenBones = []string{"breast", "eye", "levator", "oculi", "orbicularis", "oris", "risorius", "special", "temporalis", "tongue", "toe"}

func shownBones(s *mh.Skeleton) []int {
	var out []int
	for i, b := range s.Bones {
		if !slices.ContainsFunc(hiddenBones, func(p string) bool { return strings.HasPrefix(b.Name, p) }) {
			out = append(out, i)
		}
	}
	return out
}

// poseSpec is a named pose: per-bone world-axis rotations, applied in
// order (later ones on top, so a parent's entry should come first).
type poseSpec struct {
	name  string
	bones []boneTurn
}

type boneTurn struct {
	bone string
	axis mh.V3
	deg  float64
}

var (
	xAxis = mh.V3{1, 0, 0}
	yAxis = mh.V3{0, 1, 0}
	zAxis = mh.V3{0, 0, 1}
)

// The body faces +Z with its left side at +X. Raising the left arm is a
// positive turn about +Z; swinging a leg forward a negative turn about +X.
var poses = []poseSpec{
	{name: "rest"},
	{name: "T-pose", bones: []boneTurn{
		{"upperarm01.L", zAxis, 40}, {"upperarm01.R", zAxis, -40},
	}},
	{name: "relaxed", bones: []boneTurn{
		{"upperarm01.L", zAxis, -40}, {"upperarm01.R", zAxis, 40},
		{"lowerarm01.L", xAxis, -12}, {"lowerarm01.R", xAxis, -12},
	}},
	{name: "walk", bones: []boneTurn{
		{"upperleg01.L", xAxis, -24}, {"lowerleg01.L", xAxis, 6},
		{"upperleg01.R", xAxis, 14}, {"lowerleg01.R", xAxis, 28},
		{"upperarm01.L", zAxis, -42}, {"upperarm01.R", zAxis, 42},
		{"upperarm01.L", xAxis, 18}, {"upperarm01.R", xAxis, -20},
		{"lowerarm01.L", xAxis, -10}, {"lowerarm01.R", xAxis, -30},
	}},
	{name: "sit", bones: []boneTurn{
		{"upperleg01.L", xAxis, -88}, {"upperleg01.R", xAxis, -88},
		{"lowerleg01.L", xAxis, 88}, {"lowerleg01.R", xAxis, 88},
		{"upperarm01.L", zAxis, -40}, {"upperarm01.R", zAxis, 40},
		{"lowerarm01.L", xAxis, -45}, {"lowerarm01.R", xAxis, -45},
	}},
	{name: "wave", bones: []boneTurn{
		{"upperarm01.L", zAxis, -40},
		{"upperarm01.R", zAxis, -60}, {"lowerarm01.R", zAxis, -70},
		{"head", zAxis, -8}, {"head", yAxis, -10},
	}},
}

// buildPose turns a pose spec into a Pose.
func buildPose(s *mh.Skeleton, joints []mh.V3, p poseSpec) (mh.Pose, error) {
	pose := mh.Pose{}
	for _, t := range p.bones {
		b := s.Bone(t.bone)
		if b < 0 {
			return nil, fmt.Errorf("pose %s: no bone %q", p.name, t.bone)
		}
		s.Rotate(joints, pose, b, t.axis, t.deg*math.Pi/180)
	}
	return pose, nil
}

// boneGrab is a drag in progress on a bone.
type boneGrab struct {
	bone int
	limb *mh.Limb // IK on this limb, or nil for a rotation
	// IK: the drag plane through the end joint, facing the camera, and
	// the end joint's offset from where the mouse hit it.
	plane, offset v3
	// Rotation: the bone head on screen and the last pointer angle.
	pivotX, pivotY, angle float64
	lastX                 float64
}

// renderPos maps a rest-frame point to where it is drawn (on the ground).
func (v *viewer) renderPos(p mh.V3) v3 { return v3{p[0], p[1] - v.ground, p[2]} }

func (v *viewer) restPos(p v3) mh.V3 { return mh.V3{p[0], p[1] + v.ground, p[2]} }

// setPose replaces the pose and re-skins the body.
func (v *viewer) setPose(p mh.Pose) {
	v.pose = p
	v.requestMorph()
}

// pickBone returns the shown bone nearest framebuffer point (x, y) on
// screen, within a few pixels, or -1.
func (v *viewer) pickBone(x, y float64, vp viewport) int {
	if !v.showBones || v.joints == nil {
		return -1
	}
	s := v.model.Skeleton
	heads, tails := s.BoneEnds(v.joints, s.Solve(v.joints, v.pose))
	best, bestD := -1, 10*v.devScale
	for _, b := range v.shown {
		hx, hy, ok1 := v.cam.project(v.renderPos(heads[b]), vp)
		tx, ty, ok2 := v.cam.project(v.renderPos(tails[b]), vp)
		if !ok1 || !ok2 {
			continue
		}
		if d := segmentDist(x, y, hx, hy, tx, ty); d < bestD {
			best, bestD = b, d
		}
	}
	return best
}

func segmentDist(px, py, ax, ay, bx, by float64) float64 {
	dx, dy := bx-ax, by-ay
	t := 0.0
	if l := dx*dx + dy*dy; l > 0 {
		t = min(max(((px-ax)*dx+(py-ay)*dy)/l, 0), 1)
	}
	return math.Hypot(px-(ax+t*dx), py-(ay+t*dy))
}

// startGrab begins dragging bone b from framebuffer point (x, y).
func (v *viewer) startGrab(b int, x, y float64, vp viewport) {
	s := v.model.Skeleton
	g := &boneGrab{bone: b, lastX: x}
	heads, _ := s.BoneEnds(v.joints, s.Solve(v.joints, v.pose))
	for _, l := range v.limbs {
		if l.End == b {
			g.limb = &l
			break
		}
	}
	if g.limb != nil {
		end := v.renderPos(heads[b])
		g.plane = end
		if hit, ok := v.dragPoint(x, y, vp, end); ok {
			g.offset = end.sub(hit)
		}
	} else {
		g.pivotX, g.pivotY, _ = v.cam.project(v.renderPos(heads[b]), vp)
		g.angle = math.Atan2(-(y - g.pivotY), x-g.pivotX)
	}
	v.grab = g
	v.selected = b
}

// dragPoint intersects the pointer ray with the plane through p facing the
// camera.
func (v *viewer) dragPoint(x, y float64, vp viewport, p v3) (v3, bool) {
	eye, dir := v.cam.ray(x, y, vp)
	_, _, _, back := v.cam.frame()
	den := dir.dot(back)
	if math.Abs(den) < 1e-9 {
		return v3{}, false
	}
	t := p.sub(eye).dot(back) / den
	return eye.add(dir.scale(t)), t > 0
}

// moveGrab continues a drag to framebuffer point (x, y).
func (v *viewer) moveGrab(x, y float64, vp viewport, twist bool) {
	g, s := v.grab, v.model.Skeleton
	pose := maps2(v.pose)
	switch {
	case g.limb != nil:
		hit, ok := v.dragPoint(x, y, vp, g.plane)
		if !ok {
			return
		}
		s.SolveLimb(v.joints, pose, *g.limb, v.restPos(hit.add(g.offset)), true)
	case twist:
		heads, tails := s.BoneEnds(v.joints, s.Solve(v.joints, pose))
		axis := tails[g.bone].Sub(heads[g.bone])
		s.Rotate(v.joints, pose, g.bone, axis, (x-g.lastX)*0.01/v.devScale)
	default:
		a := math.Atan2(-(y - g.pivotY), x-g.pivotX)
		d := math.Remainder(a-g.angle, 2*math.Pi)
		g.angle = a
		_, _, _, back := v.cam.frame()
		s.Rotate(v.joints, pose, g.bone, mh.V3(back), d)
	}
	g.lastX = x
	v.setPose(pose)
}

func maps2(p mh.Pose) mh.Pose {
	out := make(mh.Pose, len(p))
	for k, x := range p {
		out[k] = x
	}
	return out
}

// resetBone clears bone b's pose; for a hand or foot, the whole limb's.
func (v *viewer) resetBone(b int) {
	pose := maps2(v.pose)
	delete(pose, b)
	for _, l := range v.limbs {
		if l.End == b {
			delete(pose, l.Upper)
			delete(pose, l.Lower)
		}
	}
	v.setPose(pose)
}

// handlePoseInput handles bone picking and dragging. It reports whether
// it used the pointer.
func (v *viewer) handlePoseInput(ms *input.MouseState, kb *input.KeyboardState, x, y float64, vp viewport) bool {
	if v.grab != nil {
		if !ms.Pressed(input.MouseButtonLeft) {
			v.grab = nil
			return true
		}
		v.moveGrab(x, y, vp, kb.Modifier(input.ModShift))
		return true
	}
	switch {
	case ms.JustPressed(input.MouseButtonLeft):
		if b := v.pickBone(x, y, vp); b >= 0 {
			v.startGrab(b, x, y, vp)
			return true
		}
		v.selected = -1
	case ms.JustPressed(input.MouseButtonRight):
		if b := v.pickBone(x, y, vp); b >= 0 {
			v.resetBone(b)
			v.selected = b
			return true
		}
	}
	return false
}

// updateBones rebuilds the bone overlay for the current pose.
func (v *viewer) updateBones() error {
	if v.boneMesh == nil {
		return nil
	}
	v.boneMesh.visible = v.showBones && v.joints != nil
	v.selMesh.visible = v.boneMesh.visible && v.selected >= 0
	if !v.boneMesh.visible {
		return nil
	}
	s := v.model.Skeleton
	heads, tails := s.BoneEnds(v.joints, s.Solve(v.joints, v.pose))
	var all, sel []byte
	for _, b := range v.shown {
		h, t := v.renderPos(heads[b]), v.renderPos(tails[b])
		if b == v.selected {
			sel = octahedron(sel, h, t)
		} else {
			all = octahedron(all, h, t)
		}
	}
	v.boneMesh.nindex = uint32(len(all) / vertexStride)
	v.selMesh.nindex = uint32(len(sel) / vertexStride)
	if len(all) > 0 {
		if err := v.gpu.uploadVertices(v.boneMesh, all); err != nil {
			return err
		}
	}
	if len(sel) > 0 {
		return v.gpu.uploadVertices(v.selMesh, sel)
	}
	return nil
}

// octahedronVerts is the GPU vertex count of one bone.
const octahedronVerts = 24

// octahedron appends a flat-shaded bone shape from head h to tail t: a
// double pyramid, widest a fifth of the way along.
func octahedron(out []byte, h, t v3) []byte {
	d := t.sub(h)
	l := math.Sqrt(d.dot(d))
	if l < 1e-6 {
		return append(out, make([]byte, octahedronVerts*vertexStride)...)
	}
	dir := d.scale(1 / l)
	ref := v3{0, 0, 1}
	if math.Abs(dir[2]) > 0.9 {
		ref = v3{1, 0, 0}
	}
	u := dir.cross(ref).norm()
	w := dir.cross(u)
	r := min(0.1*l, 0.012)
	mid := h.add(d.scale(0.2))
	var ring [4]v3
	for i := range ring {
		a := float64(i) * math.Pi / 2
		ring[i] = mid.add(u.scale(r * math.Cos(a))).add(w.scale(r * math.Sin(a)))
	}
	put := func(p, n v3) {
		for _, x := range []float64{p[0], p[1], p[2], n[0], n[1], n[2], 0, 0} {
			out = binary.LittleEndian.AppendUint32(out, math.Float32bits(float32(x)))
		}
	}
	tri := func(a, b, c v3) {
		n := b.sub(a).cross(c.sub(a)).norm()
		put(a, n)
		put(b, n)
		put(c, n)
	}
	for i := range ring {
		a, b := ring[i], ring[(i+1)%4]
		tri(h, b, a)
		tri(t, a, b)
	}
	return out
}
