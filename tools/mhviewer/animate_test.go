package main

import (
	"math"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ahmedtd/gogames/lib/anim"
	"github.com/ahmedtd/gogames/lib/imui"
)

// animViewer is a viewer of the female body in the Animate mode, without
// a renderer.
func animViewer(t *testing.T) *viewer {
	t.Helper()
	v := poseViewer(t)
	v.joints = v.model.Skeleton.JointPositions(v.model.Base.Verts)
	v.panel.modeUI[modeAnimate] = v.animateMode
	v.panel.mode = modeAnimate
	v.anim.dir = t.TempDir()
	animFrame(v, imui.Input{})
	animFrame(v, imui.Input{})
	return v
}

// timelineRect is where animFrame draws the timeline.
var timelineRect = imui.Rect{X0: 0, Y0: 720, X1: 600, Y1: 800}

// animFrame draws a frame of the panel and the timeline, then steps the
// mode as the viewer does.
func animFrame(v *viewer, in imui.Input) {
	v.ui.NewFrame(in, 1000, 800)
	v.panel.draw(v.ui, imui.Rect{X0: 600, Y0: 0, X1: 1000, Y1: 800}, []string{"status"}, nil, v.vals, v.baseline)
	if v.anim.doc != nil {
		v.timeline(v.ui, timelineRect)
	}
	v.ui.EndFrame()
	v.stepAnim(1.0/60, in.Down[imui.MouseLeft] || in.Down[imui.MouseRight])
	v.stepPlaus()
}

// clickAnim presses and releases the left button on the item showing
// label.
func clickAnim(t *testing.T, v *viewer, label string) {
	t.Helper()
	it, ok := v.ui.FindItem(label)
	if !ok {
		t.Fatalf("no %q", label)
	}
	in := imui.Input{MouseX: (it.Rect.X0 + it.Rect.X1) / 2, MouseY: (it.Rect.Y0 + it.Rect.Y1) / 2}
	in.Down[imui.MouseLeft] = true
	animFrame(v, in)
	in.Down[imui.MouseLeft] = false
	animFrame(v, in)
}

// dragSlider drags the slider showing label by dx pixels.
func dragSlider(t *testing.T, v *viewer, label string, dx float32) {
	t.Helper()
	it, ok := v.ui.FindItem(label)
	if !ok {
		t.Fatalf("no %q slider", label)
	}
	in := imui.Input{MouseX: (it.Rect.X0 + it.Rect.X1) / 2, MouseY: (it.Rect.Y0 + it.Rect.Y1) / 2}
	in.Down[imui.MouseLeft] = true
	animFrame(v, in)
	for range 4 {
		in.MouseX += dx / 4
		animFrame(v, in)
	}
	in.Down[imui.MouseLeft] = false
	animFrame(v, in)
}

// keyX is the timeline's x for frame f, and the keys' y, as it last
// drew them.
func keyX(v *viewer, f int) (x, y float32) {
	a := &v.anim
	return a.tlX0 + float32(f)/float32(a.doc.Frames-1)*(a.tlX1-a.tlX0), a.tlKeyY
}

// TestAnimateKeys: the mode starts keyed at frame 0; posing an arm at
// another frame keys only the arm there, the frames between are in
// between, and undo and redo take the key away and back.
func TestAnimateKeys(t *testing.T) {
	v := animViewer(t)
	a := &v.anim
	s := v.model.Skeleton
	if a.doc == nil || len(a.doc.Keys) != 1 || len(a.doc.Keys[0].Groups) != len(anim.Groups) {
		t.Fatalf("started with %+v, want one whole-body key", a.doc)
	}
	ua := s.Bone("upperarm01.L")
	v.selectBone(ua)
	a.frame = 30
	animFrame(v, imui.Input{})
	animFrame(v, imui.Input{})
	clickAnim(t, v, "No key here") // not a button: nothing happens
	dragSlider(t, v, "Swing A", 300)
	if len(a.doc.Keys) != 2 {
		t.Fatalf("%d keys after posing at frame 30, want 2", len(a.doc.Keys))
	}
	k := a.doc.Keys[1]
	if k.Frame != 30 || !slices.Equal(k.Groups, []string{"arm.L"}) {
		t.Fatalf("key %d %v, want frame 30 keying arm.L", k.Frame, k.Groups)
	}
	if len(a.undo) != 1 {
		t.Errorf("%d undo steps for one drag, want 1", len(a.undo))
	}
	want := k.Joints["upperarm01.L"].A
	if want < 30 {
		t.Fatalf("arm keyed at %.1f°: the drag didn't raise it", want)
	}
	// Half way, the arm is half way.
	a.frame = 15
	animFrame(v, imui.Input{})
	got, _, _ := v.limits[ua].Angles(v.pose[ua])
	if math.Abs(got*180/math.Pi-want/2) > 0.5 {
		t.Errorf("arm at %.2f° at frame 15, want %.2f°", got*180/math.Pi, want/2)
	}
	// A second bone of the same group, posed at frame 30, joins its key.
	a.frame = 30
	animFrame(v, imui.Input{})
	v.selectBone(s.Bone("lowerarm01.L"))
	animFrame(v, imui.Input{})
	dragSlider(t, v, "Swing A", 200)
	if len(a.doc.Keys) != 2 || a.doc.Keys[1].Joints["lowerarm01.L"].A == 0 || a.doc.Keys[1].Joints["upperarm01.L"].A != want {
		t.Fatalf("after posing the elbow: %+v", a.doc.Keys)
	}
	// And a bone of another group adds its group.
	v.selectBone(s.Bone("head"))
	animFrame(v, imui.Input{})
	dragSlider(t, v, "Twist", 100)
	if g := a.doc.Keys[1].Groups; !slices.Equal(g, []string{"head", "arm.L"}) {
		t.Fatalf("groups %v after turning the head", g)
	}
	v.animUndoEdit(false)
	v.animUndoEdit(false)
	animFrame(v, imui.Input{})
	if len(a.doc.Keys) != 2 || a.doc.Keys[1].Joints["lowerarm01.L"].A != 0 {
		t.Fatalf("after two undos: %+v", a.doc.Keys)
	}
	v.animUndoEdit(false)
	animFrame(v, imui.Input{})
	if len(a.doc.Keys) != 1 {
		t.Fatalf("after undoing the arm: %d keys", len(a.doc.Keys))
	}
	if _, ok := v.pose[ua]; ok {
		t.Error("the arm is still posed with its key undone")
	}
	v.animUndoEdit(true)
	animFrame(v, imui.Input{})
	if len(a.doc.Keys) != 2 {
		t.Fatalf("after a redo: %d keys", len(a.doc.Keys))
	}
}

// TestAnimateTimeline: a click on the timeline moves the playhead, a
// key's diamond drags to retime it, and a right click deletes it.
func TestAnimateTimeline(t *testing.T) {
	v := animViewer(t)
	a := &v.anim
	a.frame = 20
	animFrame(v, imui.Input{})
	clickAnim(t, v, "Key here")
	if a.doc.KeyAt(20) < 0 {
		t.Fatal("Key here made no key at frame 20")
	}
	// Scrub to frame 45.
	x, y := keyX(v, 45)
	in := imui.Input{MouseX: x, MouseY: y - 10}
	in.Down[imui.MouseLeft] = true
	animFrame(v, in)
	in.Down[imui.MouseLeft] = false
	animFrame(v, in)
	if a.frame != 45 {
		t.Fatalf("playhead at %g after a click at frame 45", a.frame)
	}
	// Drag the key at 20 to 35.
	x, y = keyX(v, 20)
	in = imui.Input{MouseX: x, MouseY: y}
	in.Down[imui.MouseLeft] = true
	animFrame(v, in)
	if a.frame != 20 {
		t.Fatalf("playhead at %g after pressing the key at 20", a.frame)
	}
	x, _ = keyX(v, 35)
	in.MouseX = x
	animFrame(v, in)
	in.Down[imui.MouseLeft] = false
	animFrame(v, in)
	if a.doc.KeyAt(35) < 0 || a.doc.KeyAt(20) >= 0 || a.frame != 35 {
		t.Fatalf("keys %v, playhead %g after dragging the key from 20 to 35", frames(a.doc), a.frame)
	}
	// Right-click deletes it.
	x, y = keyX(v, 35)
	in = imui.Input{MouseX: x, MouseY: y}
	in.Down[imui.MouseRight] = true
	animFrame(v, in)
	in.Down[imui.MouseRight] = false
	animFrame(v, in)
	if a.doc.KeyAt(35) >= 0 {
		t.Fatalf("keys %v after right-clicking the key at 35", frames(a.doc))
	}
}

func frames(a *anim.Animation) []int {
	var out []int
	for _, k := range a.Keys {
		out = append(out, k.Frame)
	}
	return out
}

// TestAnimatePlace: the place sliders key the root, the body's bones
// move with it, and playback carries it between keys.
func TestAnimatePlace(t *testing.T) {
	v := animViewer(t)
	a := &v.anim
	a.frame = 59
	animFrame(v, imui.Input{})
	animFrame(v, imui.Input{})
	dragSlider(t, v, "Forward", 1000)
	k := a.doc.Keys[a.doc.KeyAt(59)]
	if !slices.Equal(k.Groups, []string{anim.GroupRoot}) || k.Root.Pos[2] <= 0 {
		t.Fatalf("key %+v after moving the body forward", k)
	}
	fwd := k.Root.Pos[2]
	s := v.model.Skeleton
	head := s.Bone("head")
	heads, _ := s.BoneEnds(v.joints, v.solve(v.pose))
	rest, _ := s.BoneEnds(v.joints, s.Solve(v.joints, nil))
	if d := heads[head][2] - rest[head][2]; math.Abs(d-fwd) > 1e-6 {
		t.Errorf("head moved %.4f forward, want %.4f", d, fwd)
	}
	// Played from the start, half way it is half way.
	a.frame, a.playing, a.loop = 0, true, false
	animFrame(v, imui.Input{})
	for a.frame < 29.5 {
		animFrame(v, imui.Input{})
	}
	if math.Abs(v.place[2]-fwd*0.5) > fwd*0.1 {
		t.Errorf("at frame %.2f the body is %.4f forward, want about %.4f", a.frame, v.place[2], fwd/2)
	}
	for a.playing {
		animFrame(v, imui.Input{})
	}
	if a.frame != 59 || v.place[2] != fwd {
		t.Errorf("stopped at frame %g, %.4f forward", a.frame, v.place[2])
	}
	// Leaving the mode puts the body back.
	v.changeMode(modeAnimate, modePose)
	v.panel.mode = modePose
	if v.place != [3]float64{} {
		t.Errorf("place %v outside the Animate mode", v.place)
	}
}

// TestAnimateFiles: an animation saves and loads back.
func TestAnimateFiles(t *testing.T) {
	v := animViewer(t)
	a := &v.anim
	v.selectBone(v.model.Skeleton.Bone("upperleg01.R"))
	a.frame = 10
	animFrame(v, imui.Input{})
	animFrame(v, imui.Input{})
	dragSlider(t, v, "Swing A", 100)
	want, _ := a.doc.Marshal()
	path := filepath.Join(a.dir, "kick"+anim.Ext)
	v.saveAnimation(filepath.Join(a.dir, "kick"))
	if a.path != path || a.modified {
		t.Fatalf("saved to %q (modified %v), want %q", a.path, a.modified, path)
	}
	clickAnim(t, v, "New")
	if len(a.doc.Keys) != 1 || a.path != "" {
		t.Fatalf("New made %d keys at %q", len(a.doc.Keys), a.path)
	}
	clickAnim(t, v, "Load...")
	clickAnim(t, v, "kick"+anim.Ext)
	got, _ := a.doc.Marshal()
	if a.path != path || string(got) != string(want) {
		t.Fatalf("loaded %q:\n%s\nwant\n%s", a.path, got, want)
	}
	// A modified animation asks before New discards it.
	v.animEdit(func(d *anim.Animation) { d.Name = "changed" })
	animFrame(v, imui.Input{})
	clickAnim(t, v, "New")
	if a.doc.Name != "changed" {
		t.Fatal("New discarded changes without asking")
	}
	animFrame(v, imui.Input{})
	clickAnim(t, v, "Discard changes?")
	if a.doc.Name == "changed" {
		t.Fatal("New didn't discard on the second click")
	}
}

// TestAnimateMotion: the Motion list sets the key's motion, posing the
// body there keeps it, and Loops is an edit to undo.
func TestAnimateMotion(t *testing.T) {
	v := animViewer(t)
	a := &v.anim
	clickAnim(t, v, "Motion")
	clickAnim(t, v, "Pass")
	if m := a.doc.Keys[0].Motion; m != anim.MotionPass {
		t.Fatalf("motion %q after picking Pass", m)
	}
	v.selectBone(v.model.Skeleton.Bone("head"))
	animFrame(v, imui.Input{})
	dragSlider(t, v, "Twist", 100)
	if m := a.doc.Keys[0].Motion; m != anim.MotionPass {
		t.Fatalf("motion %q after posing the head at the key", m)
	}
	clickAnim(t, v, "Loops")
	if !a.doc.Loops {
		t.Fatal("Loops didn't set the animation looping")
	}
	v.animUndoEdit(false)
	if a.doc.Loops {
		t.Fatal("undo left it looping")
	}
}

// TestAnimatePlausibility: the mode works out each frame's dynamics; a
// load added from the panel makes the frames it is held in harder; the
// worst frame's button goes to it; and the effort overlay tints bones.
func TestAnimatePlausibility(t *testing.T) {
	v := poseViewer(t)
	m := v.model
	v.joints = m.Skeleton.JointPositions(m.Base.Verts)
	v.rest = m.Base.Verts[:m.BodyVerts]
	v.plaus.inline = true
	v.panel.modeUI[modeAnimate] = v.animateMode
	v.panel.mode = modeAnimate
	v.anim.dir = t.TempDir()
	animFrame(v, imui.Input{})
	animFrame(v, imui.Input{})
	p, a := &v.plaus, &v.anim
	if p.err != "" || p.model == nil {
		t.Fatalf("no model: %s", p.err)
	}
	if len(p.results) != a.doc.Frames || p.gen != a.gen {
		t.Fatalf("%d results for generation %d, want %d for %d", len(p.results), p.gen, a.doc.Frames, a.gen)
	}
	worst := func() (float64, int) {
		w, at := 0.0, 0
		for f, r := range p.results {
			if e := r.Worse(); e > w {
				w, at = e, f
			}
		}
		return w, at
	}
	still, _ := worst()
	// Standing still in the rest pose: easy, if the arms' A-pose is held.
	if still > 0.5 {
		t.Errorf("standing still takes %.2f", still)
	}
	a.frame = 30
	animFrame(v, imui.Input{})
	clickAnim(t, v, "Add load")
	if len(a.doc.Loads) != 1 || a.doc.Loads[0].From != 30 {
		t.Fatalf("loads %+v after Add load at frame 30", a.doc.Loads)
	}
	animFrame(v, imui.Input{})
	dragSlider(t, v, "Mass", 2000) // the heaviest
	animFrame(v, imui.Input{})
	if a.doc.Loads[0].Mass < 100 {
		t.Fatalf("load of %.1f kg after dragging its mass up", a.doc.Loads[0].Mass)
	}
	heavy, at := worst()
	if heavy <= still+0.2 || at < 30 {
		t.Errorf("worst %.2f at frame %d holding %.0f kg from 30, standing %.2f", heavy, at, a.doc.Loads[0].Mass, still)
	}
	if r := p.results[10]; r.Worse() > still+1e-6 {
		t.Errorf("frame 10, before the load, takes %.2f", r.Worse())
	}
	a.frame = 0
	animFrame(v, imui.Input{})
	var btn string
	for _, it := range v.ui.Items() {
		if len(it.Label) > 6 && it.Label[:6] == "Worst:" {
			btn = it.Label
		}
	}
	if btn == "" {
		t.Fatal("no Worst button")
	}
	clickAnim(t, v, btn)
	if a.frame != float64(at) {
		t.Errorf("the Worst button went to frame %g, want %d", a.frame, at)
	}
	if v.boneEfforts() != nil {
		t.Error("bone efforts with the overlay off")
	}
	p.showEffort = true
	e := v.boneEfforts()
	if e == nil || e[m.Skeleton.Bone("lowerarm01.L")] <= 0 || e[m.Skeleton.Bone("root")] != -1 {
		t.Errorf("bone efforts with the overlay on: %v", e != nil)
	}
}
