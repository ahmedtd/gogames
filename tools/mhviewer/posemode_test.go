package main

import (
	"math"
	"testing"

	"github.com/ahmedtd/gogames/lib/imui"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// poseViewer is a viewer of the female body in the Pose mode, without a
// renderer.
func poseViewer(t *testing.T) *viewer {
	t.Helper()
	femaleSurface(t)
	m := edModel
	ui, err := newUI("../../data")
	if err != nil {
		t.Fatal(err)
	}
	joints := m.Skeleton.JointPositions(m.Base.Verts)
	v := &viewer{
		model: m, panel: newPanel(&mh.Modifiers{}, nil), ui: ui, vals: mh.Values{}, baseline: mh.Values{},
		shown: shownBones(m.Skeleton), limits: m.Skeleton.Limits(joints), pose: mh.Pose{},
		selected: -1, useLimits: true, showBones: true, jig: jiggleState{hop: -1},
	}
	v.panel.modeUI[modePose] = v.poseMode
	v.panel.mode = modePose
	return v
}

// TestSkeletonTree: the Pose mode's skeleton tree shows the way to a bone
// selected in the view, selects a bone clicked in it, and its angle
// sliders and reset pose it.
func TestSkeletonTree(t *testing.T) {
	v := poseViewer(t)
	s := v.model.Skeleton
	panelFrame(v, imui.Input{})
	if _, ok := v.ui.FindItem("root"); !ok {
		t.Fatal("no root bone in the tree")
	}
	if _, ok := v.ui.FindItem("lowerarm01.L"); ok {
		t.Fatal("the arm is shown before it is opened")
	}
	// Selected in the view, the way to it opens.
	v.selected = s.Bone("lowerarm01.L")
	panelFrame(v, imui.Input{})
	panelFrame(v, imui.Input{})
	if _, ok := v.ui.FindItem("lowerarm01.L"); !ok {
		t.Fatal("the selected bone isn't shown")
	}
	// A click selects another.
	clickItem(t, v, "upperarm01.L")
	ua := s.Bone("upperarm01.L")
	if v.selected != ua {
		t.Fatalf("selected %d after clicking upperarm01.L (%d)", v.selected, ua)
	}
	// Its main swing dragged to the right end is its range's end.
	it, ok := v.ui.FindItem("Swing A")
	if !ok {
		t.Fatal("no angle sliders for the selected bone")
	}
	y := (it.Rect.Y0 + it.Rect.Y1) / 2
	in := imui.Input{MouseX: it.Rect.X0 + geom(v.ui).label + 2*v.ui.Px(v.ui.Style.SliderGap), MouseY: y}
	in.Down[imui.MouseLeft] = true
	panelFrame(v, in)
	in.MouseX += 1000
	panelFrame(v, in)
	in.Down[imui.MouseLeft] = false
	panelFrame(v, in)
	r, ok := v.pose[ua]
	if !ok {
		t.Fatal("the slider didn't pose the bone")
	}
	l := v.limits[ua]
	if a, _, _ := l.Angles(r); math.Abs(a-l.RangeA[1]) > 1e-3 {
		t.Errorf("swing %.3f, want its range's end %.3f", a, l.RangeA[1])
	}
	clickItem(t, v, "Reset bone")
	if _, ok := v.pose[ua]; ok {
		t.Error("Reset bone left it posed")
	}
}
