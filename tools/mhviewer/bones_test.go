package main

import (
	"math"
	"testing"

	fr "github.com/ahmedtd/gogames/lib/figurerender"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// handleViewer is poseViewer with a camera on the body and its limbs.
func handleViewer(t *testing.T) (*viewer, fr.Viewport) {
	t.Helper()
	v := poseViewer(t)
	s := v.model.Skeleton
	v.joints = s.JointPositions(v.model.Base.Verts)
	v.limbs, v.devScale = s.Limbs(), 1
	v.cam = defaultCamera(1.6)
	return v, fr.Viewport{W: 1200, H: 900}
}

// onScreen is where the head of bone b is drawn.
func onScreen(t *testing.T, v *viewer, vp fr.Viewport, b int) (float64, float64) {
	t.Helper()
	heads, _ := v.model.Skeleton.BoneEnds(v.joints, v.solve(v.pose))
	x, y, ok := v.cam.project(v.renderPos(heads[b]), vp)
	if !ok {
		t.Fatal("behind the camera")
	}
	return x, y
}

// TestLimbHandles: a wrist's handle, dragged, moves the hand by IK with
// the hand's pose on the forearm kept (with Shift, its angle in the
// world); the hand's bone itself turns; right-clicking the handle resets
// the arm.
func TestLimbHandles(t *testing.T) {
	v, vp := handleViewer(t)
	s := v.model.Skeleton
	l := v.limbs["arm.L"]
	hand := l.End
	// A bent wrist, to keep.
	bent := mh.AxisAngle(vec3.T{0, 0, 1}, 0.5)
	v.pose[hand] = bent
	x, y := onScreen(t, v, vp, hand)
	if got := v.pickHandle(x, y, vp); got == nil || got.End != hand {
		t.Fatalf("the wrist's handle isn't picked at the wrist: %v", got)
	}
	v.startGrab(hand, v.pickHandle(x, y, vp), x, y, vp)
	before := s.Solve(v.joints, v.pose)
	v.moveGrab(x+60, y-80, vp, false)
	after := s.Solve(v.joints, v.pose)
	if v.pose[hand] != bent {
		t.Errorf("the hand's pose on the forearm changed: %v, want %v", v.pose[hand], bent)
	}
	if turnBetween(before[hand].R, after[hand].R) < 0.05 {
		t.Error("the hand didn't turn with the forearm")
	}
	if _, ok := v.pose[l.Upper]; !ok {
		t.Error("the arm didn't move")
	}
	if nx, ny := onScreen(t, v, vp, hand); (nx-x-60)*(nx-x-60)+(ny-y+80)*(ny-y+80) > 4*4 {
		t.Errorf("the wrist is drawn at (%.0f, %.0f), want (%.0f, %.0f)", nx, ny, x+60, y-80)
	}
	// With Shift, the hand keeps its angle in the world.
	held := s.Solve(v.joints, v.pose)[hand].R
	v.moveGrab(x+20, y-120, vp, true)
	if d := turnBetween(held, s.Solve(v.joints, v.pose)[hand].R); d > 1e-3 {
		t.Errorf("with Shift the hand turned %.3f rad in the world", d)
	}
	v.grab = nil

	// The hand's bone, away from the handle, turns the hand alone.
	heads, tails := s.BoneEnds(v.joints, v.solve(v.pose))
	mid := v.renderPos(vec3.AddVV(heads[hand], vec3.MulVS(vec3.SubVV(tails[hand], heads[hand]), 0.9)))
	// Zoom in so the 3 cm bone reaches out of its handle.
	v.cam.dist = 0.6
	v.cam.targetX, v.cam.targetY, v.cam.targetZ = mid[0], mid[1], mid[2]
	mx, my, _ := v.cam.project(mid, vp)
	if v.pickHandle(mx, my, vp) != nil {
		t.Fatal("the hand's bone is under its handle")
	}
	if b := v.pickBone(mx, my, vp); b != hand {
		t.Fatalf("picked bone %d, not the hand %d", b, hand)
	}
	arm := maps2(v.pose)
	v.startGrab(hand, nil, mx, my, vp)
	v.moveGrab(mx+40, my+40, vp, false)
	v.grab = nil
	if v.pose[l.Upper] != arm[l.Upper] || v.pose[l.Lower] != arm[l.Lower] {
		t.Error("turning the hand moved the arm")
	}
	if v.pose[hand] == arm[hand] {
		t.Error("the hand didn't turn")
	}

	// Reset by its handle, the arm is at rest.
	v.resetLimb(l)
	for _, b := range []int{l.Upper, l.Lower, hand} {
		if _, ok := v.pose[b]; ok {
			t.Errorf("bone %s still posed", s.Bones[b].Name)
		}
	}
}

// turnBetween is the angle (rad) of the rotation from a to b.
func turnBetween(a, b mat33.T) float64 {
	r := mat33.MulMM(mat33.Transpose(a), b)
	return math.Acos(min(max((r[0]+r[4]+r[8]-1)/2, -1), 1))
}
