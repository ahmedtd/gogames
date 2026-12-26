package main

import (
	"encoding/binary"
	"fmt"
	fr "github.com/ahmedtd/gogames/lib/figurerender"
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
// Joint limits (L toggles them) keep every joint in its anatomical range.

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

// poseSpec is a named pose: joint angles in degrees, in the joint frames
// of the limit table (lib/makehuman/limits.go says what each means).
type poseSpec struct {
	name   string
	joints []jointAngles
}

type jointAngles struct {
	bone        string
	a, b, twist float64
}

// both is the same angles on the left and right bone.
func both(bone string, a, b, twist float64) []jointAngles {
	return []jointAngles{{bone + ".L", a, b, twist}, {bone + ".R", a, b, twist}}
}

func joinAngles(groups ...[]jointAngles) []jointAngles { return slices.Concat(groups...) }

var poses = []poseSpec{
	{name: "rest"},
	{name: "T-pose", joints: both("upperarm01", 40, 0, 0)},
	{name: "relaxed", joints: joinAngles(both("upperarm01", -45, 0, 0), both("lowerarm01", -25, 0, 0))},
	{name: "walk", joints: joinAngles(
		[]jointAngles{
			{"upperleg01.L", 24, 0, 0}, {"lowerleg01.L", 8, 0, 0}, {"foot.L", -8, 0, 0},
			{"upperleg01.R", -14, 0, 0}, {"lowerleg01.R", 30, 0, 0}, {"foot.R", 10, 0, 0},
			{"upperarm01.L", -45, -18, 0}, {"upperarm01.R", -45, 20, 0},
			{"lowerarm01.L", -20, 0, 0}, {"lowerarm01.R", 0, 0, 0},
		},
	)},
	{name: "sit", joints: joinAngles(
		both("upperleg01", 88, 0, 0), both("lowerleg01", 90, 0, 0),
		both("upperarm01", -45, 15, 0), both("lowerarm01", 40, 0, 0),
	)},
	{name: "wave", joints: []jointAngles{
		{"upperarm01.L", -45, 0, 0}, {"lowerarm01.L", -25, 0, 0},
		{"upperarm01.R", 100, 10, 0}, {"lowerarm01.R", 60, 0, 0}, {"wrist.R", 0, -15, 0},
		{"head", 0, -8, -10},
	}},
	{name: "guard", joints: joinAngles(
		both("upperleg01", 20, -8, 0), both("lowerleg01", 35, 0, 0), both("foot", -12, 0, 0),
		both("upperarm01", -20, 55, 0), both("lowerarm01", 95, 0, 0), both("wrist", 0, 15, 0),
		[]jointAngles{{"spine03", 8, 0, 0}, {"neck01", -6, 0, 0}, {"spine04", 0, 0, 12}},
	)},
}

// buildPose turns a pose spec into a Pose.
func buildPose(s *mh.Skeleton, lim mh.Limits, p poseSpec) (mh.Pose, error) {
	pose := mh.Pose{}
	for _, j := range p.joints {
		b := s.Bone(j.bone)
		if b < 0 {
			return nil, fmt.Errorf("pose %s: no bone %q", p.name, j.bone)
		}
		if lim[b].Kind == mh.NoLimit {
			return nil, fmt.Errorf("pose %s: bone %q has no joint frame", p.name, j.bone)
		}
		lim.SetAngles(pose, b, j.a, j.b, j.twist)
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
func (v *viewer) pickBone(x, y float64, vp fr.Viewport) int {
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
func (v *viewer) startGrab(b int, x, y float64, vp fr.Viewport) {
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
func (v *viewer) dragPoint(x, y float64, vp fr.Viewport, p v3) (v3, bool) {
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
func (v *viewer) moveGrab(x, y float64, vp fr.Viewport, twist bool) {
	g, s := v.grab, v.model.Skeleton
	pose := maps2(v.pose)
	switch {
	case g.limb != nil:
		hit, ok := v.dragPoint(x, y, vp, g.plane)
		if !ok {
			return
		}
		s.SolveLimb(v.joints, pose, v.activeLimits(), *g.limb, v.restPos(hit.add(g.offset)), true)
	case twist:
		heads, tails := s.BoneEnds(v.joints, s.Solve(v.joints, pose))
		axis := tails[g.bone].Sub(heads[g.bone])
		s.Rotate(v.joints, pose, g.bone, axis, (x-g.lastX)*0.01/v.devScale)
		v.activeLimits().Clamp(pose, g.bone)
	default:
		a := math.Atan2(-(y - g.pivotY), x-g.pivotX)
		d := math.Remainder(a-g.angle, 2*math.Pi)
		g.angle = a
		_, _, _, back := v.cam.frame()
		s.Rotate(v.joints, pose, g.bone, mh.V3(back), d)
		v.activeLimits().Clamp(pose, g.bone)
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
func (v *viewer) handlePoseInput(ms *input.MouseState, kb *input.KeyboardState, x, y float64, vp fr.Viewport) bool {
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
	v.capsuleMesh.Visible = v.showBones && v.rag != nil
	if v.capsuleMesh.Visible {
		c := v.ragdollCapsules()
		v.capsuleMesh.SetIndexCount(len(c) / fr.VertexStride)
		if err := v.gpu.UploadVertices(v.capsuleMesh, c); err != nil {
			return err
		}
	}
	v.boneMesh.Visible = v.showBones && v.joints != nil && v.rag == nil
	v.selMesh.Visible = v.boneMesh.Visible && v.selected >= 0
	if !v.boneMesh.Visible {
		return nil
	}
	s := v.model.Skeleton
	g := v.jig.xf // the swinging tissue's bones
	if g == nil {
		g = s.Solve(v.joints, v.pose)
	}
	heads, tails := s.BoneEnds(v.joints, g)
	var all, sel []byte
	for _, b := range v.shown {
		h, t := v.renderPos(heads[b]), v.renderPos(tails[b])
		if b == v.selected {
			sel = octahedron(sel, h, t)
		} else {
			all = octahedron(all, h, t)
		}
	}
	v.boneMesh.SetIndexCount(len(all) / fr.VertexStride)
	v.selMesh.SetIndexCount(len(sel) / fr.VertexStride)
	if len(all) > 0 {
		if err := v.gpu.UploadVertices(v.boneMesh, all); err != nil {
			return err
		}
	}
	if len(sel) > 0 {
		return v.gpu.UploadVertices(v.selMesh, sel)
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
		return append(out, make([]byte, octahedronVerts*fr.VertexStride)...)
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

// activeLimits returns the joint limits, or nil with limits off.
func (v *viewer) activeLimits() mh.Limits {
	if !v.useLimits {
		return nil
	}
	return v.limits
}
