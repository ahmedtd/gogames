package main

import (
	"encoding/binary"
	"maps"
	"math"
	"slices"
	"strings"

	fr "github.com/ahmedtd/gogames/lib/figurerender"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
	"github.com/gogpu/gogpu/input"
)

// Posing. With the bones shown (B), left-drag a bone to pose it: it turns
// about its head in the view plane, or about its own axis with Shift held.
// The wrists and ankles have handles: dragging one moves its hand or foot
// by IK (the arm or leg follows), the hand or foot keeping its pose on the
// forearm or shin, or with Shift held its angle in the world (a planted
// foot stays flat). Right-click a bone to reset it, a handle to reset its
// limb. Joint limits (L toggles them) keep every joint in its anatomical
// range.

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

// boneGrab is a drag in progress on a bone.
type boneGrab struct {
	bone int
	limb *mh.Limb // IK on this limb (a handle's drag), or nil for a rotation
	// IK: the drag plane through the end joint, facing the camera, and
	// the end joint's offset from where the mouse hit it.
	plane, offset v3
	// Rotation: the bone head on screen and the last pointer angle.
	pivotX, pivotY, angle float64
	lastX                 float64
}

// renderPos maps a rest-frame point to where it is drawn (on the ground).
func (v *viewer) renderPos(p vec3.T) v3 { return v3{p[0], p[1] - v.ground, p[2]} }

func (v *viewer) restPos(p v3) vec3.T { return vec3.T{p[0], p[1] + v.ground, p[2]} }

// setPose replaces the pose and re-skins the body.
func (v *viewer) setPose(p mh.Pose) {
	v.pose = p
	if v.animating() {
		v.animEdited()
	}
	v.requestMorph()
}

// solve is the bone transforms for pose, at the body's place.
func (v *viewer) solve(pose mh.Pose) []mh.Affine {
	g := v.model.Skeleton.Solve(v.joints, pose)
	if v.place != (vec3.T{}) {
		shift := mh.Affine{R: mat33.Identity(), T: v.place}
		for i := range g {
			g[i] = g[i].Then(shift)
		}
	}
	return g
}

// pickBone returns the shown bone nearest framebuffer point (x, y) on
// screen, within a few pixels, or -1.
func (v *viewer) pickBone(x, y float64, vp fr.Viewport) int {
	if !v.showBones || v.joints == nil {
		return -1
	}
	s := v.model.Skeleton
	heads, tails := s.BoneEnds(v.joints, v.solve(v.pose))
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

// handleSize is a limb handle's half width (m).
const handleSize = 0.018

// handles are the limbs whose ends have handles, in a fixed order.
func (v *viewer) handles() []mh.Limb {
	out := make([]mh.Limb, 0, len(v.limbs))
	for _, n := range slices.Sorted(maps.Keys(v.limbs)) {
		out = append(out, v.limbs[n])
	}
	return out
}

// pickHandle returns the limb whose handle is under framebuffer point
// (x, y), the nearest if several, or nil. A handle takes the pointer
// before the bones do.
func (v *viewer) pickHandle(x, y float64, vp fr.Viewport) *mh.Limb {
	if !v.showBones || v.joints == nil {
		return nil
	}
	heads, _ := v.model.Skeleton.BoneEnds(v.joints, v.solve(v.pose))
	var best *mh.Limb
	bestD := math.Inf(1)
	for _, l := range v.handles() {
		c := v.renderPos(heads[l.End])
		cx, cy, ok := v.cam.project(c, vp)
		if !ok {
			continue
		}
		// The handle's radius on screen, but never too small to hit.
		_, _, up, _ := v.cam.frame()
		ex, ey, _ := v.cam.project(c.add(up.scale(handleSize)), vp)
		r := max(math.Hypot(ex-cx, ey-cy), 5*v.devScale)
		if d := math.Hypot(x-cx, y-cy); d <= r && d < bestD {
			best, bestD = &l, d
		}
	}
	return best
}

// startGrab begins dragging bone b from framebuffer point (x, y): its
// limb by IK if limb is given (a handle), else turning b.
func (v *viewer) startGrab(b int, limb *mh.Limb, x, y float64, vp fr.Viewport) {
	s := v.model.Skeleton
	g := &boneGrab{bone: b, limb: limb, lastX: x}
	heads, _ := s.BoneEnds(v.joints, v.solve(v.pose))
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

// moveGrab continues a drag to framebuffer point (x, y). With shift, a
// bone twists about its own axis, and a handle's hand or foot keeps its
// angle in the world.
func (v *viewer) moveGrab(x, y float64, vp fr.Viewport, shift bool) {
	g, s := v.grab, v.model.Skeleton
	pose := maps2(v.pose)
	switch {
	case g.limb != nil:
		hit, ok := v.dragPoint(x, y, vp, g.plane)
		if !ok {
			return
		}
		s.SolveLimb(v.joints, pose, v.activeLimits(), *g.limb, vec3.SubVV(v.restPos(hit.add(g.offset)), v.place), shift)
	case shift:
		heads, tails := s.BoneEnds(v.joints, v.solve(pose))
		axis := vec3.SubVV(tails[g.bone], heads[g.bone])
		s.Rotate(v.joints, pose, g.bone, axis, (x-g.lastX)*0.01/v.devScale)
		v.activeLimits().Clamp(pose, g.bone)
	default:
		a := math.Atan2(-(y - g.pivotY), x-g.pivotX)
		d := math.Remainder(a-g.angle, 2*math.Pi)
		g.angle = a
		_, _, _, back := v.cam.frame()
		s.Rotate(v.joints, pose, g.bone, vec3.T(back), d)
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

// resetBone clears bone b's pose.
func (v *viewer) resetBone(b int) {
	pose := maps2(v.pose)
	delete(pose, b)
	v.setPose(pose)
}

// resetLimb clears the pose of limb l's upper, lower and end bones.
func (v *viewer) resetLimb(l mh.Limb) {
	pose := maps2(v.pose)
	for _, b := range []int{l.Upper, l.Lower, l.End} {
		delete(pose, b)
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
		if l := v.pickHandle(x, y, vp); l != nil {
			v.startGrab(l.End, l, x, y, vp)
			return true
		}
		if b := v.pickBone(x, y, vp); b >= 0 {
			v.startGrab(b, nil, x, y, vp)
			return true
		}
		v.selected = -1
	case ms.JustPressed(input.MouseButtonRight):
		if l := v.pickHandle(x, y, vp); l != nil {
			v.resetLimb(*l)
			v.selected = l.End
			return true
		}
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
	if err := v.updatePlausOverlays(); err != nil {
		return err
	}
	v.boneMesh.Visible = v.showBones && v.joints != nil && v.rag == nil
	v.selMesh.Visible = v.boneMesh.Visible && v.selected >= 0
	v.handleMesh.Visible = false
	for _, m := range v.effortMeshes {
		m.Visible = false
	}
	if !v.boneMesh.Visible {
		return nil
	}
	s := v.model.Skeleton
	g := v.jig.xf // the swinging tissue's bones
	if g == nil {
		g = v.solve(v.pose)
	}
	heads, tails := s.BoneEnds(v.joints, g)
	var handles []byte
	for _, l := range v.handles() {
		handles = diamond(handles, v.renderPos(heads[l.End]), handleSize)
	}
	if err := v.uploadOverlay(v.handleMesh, handles); err != nil {
		return err
	}
	var all, sel []byte
	var tinted [effortBands][]byte
	effort := v.boneEfforts()
	for _, b := range v.shown {
		h, t := v.renderPos(heads[b]), v.renderPos(tails[b])
		switch {
		case b == v.selected:
			sel = octahedron(sel, h, t)
		case effort != nil && effort[b] >= 0:
			k := effortBand(effort[b])
			tinted[k] = octahedron(tinted[k], h, t)
		default:
			all = octahedron(all, h, t)
		}
	}
	for k, m := range v.effortMeshes {
		m.Visible = len(tinted[k]) > 0
		m.SetIndexCount(len(tinted[k]) / fr.VertexStride)
		if m.Visible {
			if err := v.gpu.UploadVertices(m, tinted[k]); err != nil {
				return err
			}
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

// diamond appends a regular octahedron of half width r about c, a limb
// handle: as many vertices as a bone's octahedron.
func diamond(out []byte, c v3, r float64) []byte {
	ax := [3]v3{{r, 0, 0}, {0, r, 0}, {0, 0, r}}
	put := func(p, n v3) {
		for _, x := range []float64{p[0], p[1], p[2], n[0], n[1], n[2], 0, 0} {
			out = binary.LittleEndian.AppendUint32(out, math.Float32bits(float32(x)))
		}
	}
	for i := range 8 {
		a, b, z := ax[0], ax[1], ax[2]
		if i&1 != 0 {
			a = a.scale(-1)
		}
		if i&2 != 0 {
			b = b.scale(-1)
		}
		if i&4 != 0 {
			z = z.scale(-1)
		}
		p, q, w := c.add(a), c.add(b), c.add(z)
		n := q.sub(p).cross(w.sub(p)).norm()
		if n.dot(a.add(b).add(z)) < 0 { // face outwards
			q, w, n = w, q, n.scale(-1)
		}
		put(p, n)
		put(q, n)
		put(w, n)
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
