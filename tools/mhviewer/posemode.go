package main

// The Pose mode's skeleton tree: the shown bones, as the skeleton nests
// them. A chain of bones each with one child (an arm, a finger) is drawn
// as rows at one level, so the tree only steps in where the skeleton
// branches. A click selects a bone, as a click on it in the view does,
// and the selected bone's joint angles are sliders above the tree.

import (
	"fmt"
	"math"

	"github.com/ahmedtd/gogames/lib/imui"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
)

// skeletonState is the tree's state: each shown bone's shown children,
// and the selection the tree last showed (to open the way to a new one).
type skeletonState struct {
	kids  map[int][]int
	roots []int
	shown int
}

// boneKids nests the shown bones: each under its nearest shown ancestor.
func (v *viewer) boneKids() *skeletonState {
	st := &v.skel
	if st.kids != nil {
		return st
	}
	s := v.model.Skeleton
	shown := map[int]bool{}
	for _, b := range v.shown {
		shown[b] = true
	}
	st.kids = map[int][]int{}
	for _, b := range v.shown {
		p := s.Bones[b].Parent
		for p >= 0 && !shown[p] {
			p = s.Bones[p].Parent
		}
		if p < 0 {
			st.roots = append(st.roots, b)
		} else {
			st.kids[p] = append(st.kids[p], b)
		}
	}
	st.shown = -1
	return st
}

// skeletonTree draws the selected bone's angles, then the skeleton tree.
func (v *viewer) skeletonTree(ui *imui.Context) {
	st := v.boneKids()
	// A bone selected elsewhere (in the view): open the way to it.
	reveal := map[int]bool{}
	if v.selected != st.shown && v.selected >= 0 {
		for p := v.model.Skeleton.Bones[v.selected].Parent; p >= 0; p = v.model.Skeleton.Bones[p].Parent {
			reveal[p] = true
		}
	}
	st.shown = v.selected
	v.boneAngles(ui)
	ui.Spacing()
	open := true
	var set *bool
	if len(reveal) > 0 {
		set = &open
	}
	if ui.TreeNode("Skeleton", imui.TreeOpts{DefaultOpen: true, SetOpen: set}).Open {
		for _, r := range st.roots {
			v.boneChain(ui, st, r, reveal, true)
		}
		ui.TreePop()
	}
}

// boneChain draws bone b and the bones that follow it one to one, at one
// level; the last, where the skeleton branches, opens to the branches.
// top opens it the first time it is shown.
func (v *viewer) boneChain(ui *imui.Context, st *skeletonState, b int, reveal map[int]bool, top bool) {
	s := v.model.Skeleton
	for {
		kids := st.kids[b]
		o := imui.TreeOpts{Select: true, Selected: b == v.selected, Leaf: len(kids) < 2, DefaultOpen: top}
		if reveal[b] {
			open := true
			o.SetOpen = &open
		}
		res := ui.TreeNode(s.Bones[b].Name, o)
		if res.Clicked {
			v.selectBone(b)
		}
		if len(kids) == 1 {
			b = kids[0]
			continue
		}
		if res.Open {
			for _, k := range kids {
				v.boneChain(ui, st, k, reveal, false)
			}
			ui.TreePop()
		}
		return
	}
}

// selectBone selects bone b for posing, showing the bones.
func (v *viewer) selectBone(b int) {
	if !v.showBones {
		v.setShowBones(true)
	}
	v.selected = b
}

// boneAngles are the selected bone's joint angles as sliders, in its
// joint frame (lib/makehuman/limits.go), within its limits when they are
// on, and a reset.
func (v *viewer) boneAngles(ui *imui.Context) {
	b := v.selected
	if b < 0 || v.limits == nil || b >= len(v.limits) {
		ui.TextWrappedColored(ui.Style.Colors.TextDim, "Select a bone, here or in the view, to pose it")
		return
	}
	s := v.model.Skeleton
	ui.SeparatorText(s.Bones[b].Name)
	l := v.limits[b]
	if l.Kind == mh.NoLimit {
		ui.TextWrappedColored(ui.Style.Colors.TextDim, "No joint frame: drag it in the view to turn it")
	} else {
		r, ok := v.pose[b]
		if !ok {
			r = mat33.Identity()
		}
		a, bb, tw := l.Angles(r)
		deg := func(x float64) float64 { return x * 180 / math.Pi }
		rng := func(r [2]float64) (float64, float64) {
			if !v.useLimits {
				return -180, 180
			}
			return deg(r[0]), deg(r[1])
		}
		changed := false
		angle := func(label string, x *float64, r [2]float64, tip string) {
			if v.useLimits && r[0] == r[1] {
				return // no range
			}
			lo, hi := rng(r)
			d := deg(*x)
			if ui.Slider(label+"##"+s.Bones[b].Name, &d, lo, hi, imui.SliderOpts{
				Default: 0, Snap: 0.01, Reset: 0,
				Format: func(x float64) string { return fmt.Sprintf("%.0f°", x) },
				Bright: math.Abs(d) > 0.5,
			}) {
				*x = d * math.Pi / 180
				changed = true
			}
			ui.SetItemTooltip(tip)
		}
		angle("Swing A", &a, l.RangeA, "The joint's main bend (a knee's, an elbow's, a leg's forward swing)")
		if l.Kind != mh.Hinge {
			angle("Swing B", &bb, l.RangeB, "The joint's other swing (a leg across the body)")
			angle("Twist", &tw, l.Twist, "A roll about the bone")
		}
		if changed {
			pose := maps2(v.pose)
			pose[b] = l.Rotation(a, bb, tw)
			if v.useLimits {
				pose[b] = l.Clamp(pose[b])
			}
			v.setPose(pose)
		}
	}
	if ui.Button("Reset bone") {
		v.resetBone(b)
	}
	ui.SetItemTooltip("Right-click it in the view does too; right-click a handle to reset its limb")
}
