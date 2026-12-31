package main

// The Animate mode (docs/animation.md): keys on a timeline, the poses
// between them sampled from lib/anim's curves and solved by lib/biomech
// (plausible.go), and playback.
//
// Edits are always at the playhead. Posing the body there (the joint
// sliders, dragging bones, the place sliders) changes the key at the
// playhead, or makes one: a key keys the groups of the bones it was
// given, so an edit to a bone of another group adds that group to it,
// with the rest of the group as it was shown. The body shown is the
// solved one, which may miss a key a little: an edit to a key changes
// the bones it changed, the rest of the key staying as keyed (the ghost
// skeleton). The key's diamond on the timeline moves the playhead to
// it, drags to retime it, and a right click deletes it.

import (
	"errors"
	"fmt"
	"image/color"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ahmedtd/gogames/lib/anim"
	"github.com/ahmedtd/gogames/lib/biomech"
	"github.com/ahmedtd/gogames/lib/imui"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
	"github.com/gogpu/gogpu/input"
)

const (
	// animSubdir holds the stock animations, in the data directory.
	animSubdir    = "animations"
	newAnimFrames = 60
	maxAnimFrames = 1800
	animUndo      = 200
)

// animState is the Animate mode's state.
type animState struct {
	doc  *anim.Animation // nil until the mode is first opened
	path string          // its file; "" until saved
	clip *anim.Clip
	// docID counts the animations made or loaded: a solve of one isn't
	// shown for another.
	docID int
	// frame is the playhead; whole while not playing.
	frame   float64
	playing bool
	loop    bool
	speed   float64
	// shown is the doc and frame the shown pose was sampled for: the
	// pose is resampled when either changes. sampled is that pose and
	// place, to tell what an edit changed.
	gen, shownGen int
	shownFrame    float64
	shownSol      *biomech.Solution
	sampled       mh.Pose
	sampledPlace  vec3.T
	// undo holds the animation before each edit; editing is set while a
	// gesture's edits run together into one step.
	undo, redo []*anim.Animation
	editing    bool
	modified   bool
	// The timeline: the key being dragged (-1 none), and scrubbing; and
	// where it last drew its frames, keys and effort strip.
	drag                         int
	scrubbing                    bool
	cdrag                        *contactDrag
	tlX0, tlX1, tlKeyY, tlStripY float32
	tlRowY                       [4]float32 // the contact rows' middles
	// The file browser.
	browsing bool
	dir      string
	pathText string
	confirm  string // the action awaiting "discard changes?"
	msg      string
	// load is a file to open when the mode starts (-anim).
	load string
}

// contactDrag is a contact span being dragged on the timeline: an end
// of it, or all of it (move), or a new one drawn out.
type contactDrag struct {
	limb string
	// others are the other spans, as at the drag's start.
	others []anim.Contact
	// anchor is the end that stays put, or with move the frame grabbed;
	// from and to the span at the start.
	anchor   int
	move     bool
	from, to int
}

// animating reports whether the Animate mode drives the pose.
func (v *viewer) animating() bool { return v.panel.mode == modeAnimate && v.anim.doc != nil }

// openAnimate starts the mode: a new animation the first time, keyed at
// frame 0 with the pose shown.
func (v *viewer) openAnimate() {
	a := &v.anim
	if a.speed == 0 {
		a.speed, a.loop, a.drag = 1, true, -1
	}
	if a.dir == "" {
		a.dir = filepath.Join(v.root, animSubdir)
	}
	if a.doc == nil && a.load != "" {
		frame := a.frame
		v.loadAnimation(a.load)
		a.frame, a.load = frame, ""
	}
	if a.doc == nil {
		v.newAnimation()
	}
	a.shownGen = -1 // show the playhead's pose
}

// closeAnimate leaves the mode: the pose shown stays, at rest's place.
func (v *viewer) closeAnimate() {
	v.anim.playing = false
	if v.place != (vec3.T{}) {
		v.place = vec3.T{}
		v.requestMorph()
	}
}

// newAnimation replaces the animation with a new one, keyed at frame 0
// with the body's pose.
func (v *viewer) newAnimation() {
	a := &v.anim
	doc := anim.New("untitled", newAnimFrames)
	if v.limits != nil {
		doc.Insert(anim.KeyFrom(v.model.Skeleton, v.limits, 0, anim.Groups, v.pose, v.place))
	}
	a.doc, a.path, a.frame, a.playing = doc, "", 0, false
	a.undo, a.redo, a.modified, a.msg = nil, nil, false, ""
	a.gen++
	a.docID++
}

// loadAnimation opens an animation file.
func (v *viewer) loadAnimation(path string) {
	a := &v.anim
	doc, err := anim.Load(path, v.model.Skeleton, v.limits)
	if err != nil {
		a.msg = err.Error()
		return
	}
	a.doc, a.path, a.frame, a.playing = doc, path, 0, false
	a.undo, a.redo, a.modified, a.msg = nil, nil, false, "loaded "+path
	a.browsing = false
	a.gen++
	a.docID++
}

// saveAnimation writes the animation to path, making its folder.
func (v *viewer) saveAnimation(path string) {
	a := &v.anim
	if !strings.HasSuffix(path, anim.Ext) {
		path += anim.Ext
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		a.msg = "save failed: " + err.Error()
		return
	}
	if err := a.doc.Save(path); err != nil {
		a.msg = "save failed: " + err.Error()
		return
	}
	a.path, a.modified, a.msg = path, false, "saved "+path
}

// stepAnim advances playback and shows the playhead's pose when it or
// the animation changed.
func (v *viewer) stepAnim(dt float64, mouseDown bool) {
	a := &v.anim
	if v.panel.mode != modeAnimate || v.limits == nil || v.joints == nil {
		return
	}
	if a.doc == nil {
		v.openAnimate() // started in the mode
	}
	if !mouseDown {
		a.editing = false
	}
	last := float64(a.doc.Frames - 1)
	if a.playing {
		a.frame += dt * a.doc.Rate * a.speed
		if a.frame > last {
			if a.loop && last > 0 {
				a.frame = math.Mod(a.frame, last+1)
			} else {
				a.frame, a.playing = last, false
			}
		}
	}
	if !a.playing {
		a.frame = min(max(math.Round(a.frame), 0), last)
	}
	// A new solve is shown when it comes, but not in the middle of an
	// edit.
	sol := v.solved()
	if a.shownGen == a.gen && a.shownFrame == a.frame && (a.shownSol == sol || a.editing) {
		return
	}
	if a.shownGen != a.gen || a.clip == nil {
		a.clip = anim.Bind(a.doc, v.model.Skeleton, v.limits)
	}
	var pose mh.Pose
	var place vec3.T
	if sol != nil {
		pose, place = sol.PoseOn(a.clip, a.frame)
	} else {
		var root anim.Root
		pose, root = a.clip.Sample(a.frame)
		place = vec3.T(root.Pos)
	}
	a.shownGen, a.shownFrame, a.shownSol = a.gen, a.frame, sol
	a.sampled, a.sampledPlace = pose, place
	v.pose, v.place = maps2(pose), place
	v.requestMorph()
}

// keyPose is the pose and place to key at frame for the groups a key
// there keys: theirs as keyed, the rest as shown.
func (v *viewer) keyPose(frame int, groups []string) (mh.Pose, vec3.T) {
	pose, place := maps2(v.pose), v.place
	if len(groups) == 0 {
		return pose, place
	}
	s := v.model.Skeleton
	kp, root := anim.Bind(v.anim.doc, s, v.limits).Sample(float64(frame))
	for b := range s.Bones {
		if g := anim.GroupOf(s, v.limits, b); g != "" && slices.Contains(groups, g) {
			if r, ok := kp[b]; ok {
				pose[b] = r
			} else {
				delete(pose, b)
			}
		}
	}
	if slices.Contains(groups, anim.GroupRoot) {
		place = vec3.T(root.Pos)
	}
	return pose, place
}

// animEdited follows an edit of the pose (or place) shown at the
// playhead into the animation: the key there takes the groups of the
// bones that changed, or a key is made there for them.
func (v *viewer) animEdited() {
	a := &v.anim
	if a.playing {
		a.playing = false
	}
	s := v.model.Skeleton
	var changed []string
	var bones []int
	add := func(b int) {
		if g := anim.GroupOf(s, v.limits, b); g != "" && !slices.Contains(changed, g) {
			changed = append(changed, g)
		}
	}
	for b := range s.Bones {
		m, ok := v.pose[b]
		n, ok2 := a.sampled[b]
		if !ok {
			m = mat33.Identity()
		}
		if !ok2 {
			n = mat33.Identity()
		}
		if m != n {
			add(b)
			bones = append(bones, b)
		}
	}
	placed := v.place != a.sampledPlace
	if placed {
		add(rootBone(s))
	}
	if len(changed) == 0 {
		return
	}
	frame := int(math.Round(a.frame))
	groups := changed
	var old *anim.Key
	if i := a.doc.KeyAt(frame); i >= 0 {
		k := a.doc.Keys[i]
		old = &k
		groups = slices.Clone(k.Groups)
		for _, g := range changed {
			if !slices.Contains(groups, g) {
				groups = append(groups, g)
			}
		}
	}
	// The key's groups as keyed, but for the bones changed; the rest as
	// shown.
	var keyed []string
	if old != nil {
		keyed = old.Groups
	}
	pose, place := v.keyPose(frame, keyed)
	for _, b := range bones {
		if r, ok := v.pose[b]; ok {
			pose[b] = r
		} else {
			delete(pose, b)
		}
	}
	if placed {
		place = v.place
	}
	v.animEdit(func(doc *anim.Animation) {
		k := anim.KeyFrom(s, v.limits, frame, groups, pose, place)
		if old != nil {
			k.Motion, k.Stiffness, k.Exact = old.Motion, old.Stiffness, old.Exact
		}
		doc.Insert(k)
	})
	// What is shown is what was keyed: no resample.
	a.shownGen, a.sampled, a.sampledPlace = a.gen, maps2(v.pose), v.place
	a.clip = anim.Bind(a.doc, s, v.limits)
}

// animEdit applies an edit to the animation, as an undo step (one with
// the edits before it in the same gesture).
func (v *viewer) animEdit(edit func(*anim.Animation)) {
	a := &v.anim
	if !a.editing {
		a.undo = append(a.undo, a.doc.Clone())
		if len(a.undo) > animUndo {
			a.undo = a.undo[1:]
		}
		a.redo = nil
		a.editing = true
	}
	edit(a.doc)
	a.modified = true
	a.gen++
}

// animUndoEdit undoes the last edit (redo: redoes the last undone).
func (v *viewer) animUndoEdit(redo bool) {
	a := &v.anim
	from, to := &a.undo, &a.redo
	if redo {
		from, to = to, from
	}
	if len(*from) == 0 {
		a.msg = "nothing to " + map[bool]string{false: "undo", true: "redo"}[redo]
		return
	}
	*to = append(*to, a.doc)
	a.doc = (*from)[len(*from)-1]
	*from = (*from)[:len(*from)-1]
	a.modified, a.editing, a.msg = true, false, ""
	a.gen++
}

// rootBone is the skeleton's root.
func rootBone(s *mh.Skeleton) int {
	for b, bone := range s.Bones {
		if bone.Parent < 0 {
			return b
		}
	}
	return 0
}

// animKeys handles the Animate mode's keys. It reports whether it used
// the key pressed.
func (v *viewer) animKeys(kb *input.KeyboardState) bool {
	a := &v.anim
	ctrl := kb.Modifier(input.ModControl)
	switch {
	case ctrl && kb.JustPressed(input.KeyZ) && kb.Modifier(input.ModShift), ctrl && kb.JustPressed(input.KeyY):
		v.animUndoEdit(true)
	case ctrl && kb.JustPressed(input.KeyZ):
		v.animUndoEdit(false)
	case ctrl && kb.JustPressed(input.KeyS):
		v.saveAnimation(v.animSavePath())
	case kb.JustPressed(input.KeyLeft):
		a.playing = false
		a.frame = max(math.Round(a.frame)-1, 0)
	case kb.JustPressed(input.KeyRight):
		a.playing = false
		a.frame = min(math.Round(a.frame)+1, float64(a.doc.Frames-1))
	case kb.JustPressed(input.KeyEnter):
		a.playing = !a.playing
	default:
		return false
	}
	return true
}

// animSavePath is where Save writes: the file, or one named for the
// animation in the browser's folder.
func (v *viewer) animSavePath() string {
	a := &v.anim
	if a.path != "" {
		return a.path
	}
	name := strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == ' ' {
			return '-'
		}
		return r
	}, a.doc.Name)
	return filepath.Join(a.dir, name+anim.Ext)
}

// animateMode is the Animate mode's panel.
func (v *viewer) animateMode(ui *imui.Context) {
	a := &v.anim
	if a.doc == nil {
		ui.TextDisabled("Waiting for the body")
		return
	}
	doc := a.doc
	v.animFile(ui)

	ui.SeparatorText("Timeline")
	frames := float64(doc.Frames)
	if ui.Slider("Length", &frames, 2, maxAnimFrames, imui.SliderOpts{
		Default: newAnimFrames, Snap: 1, Reset: newAnimFrames,
		Format: func(x float64) string { return fmt.Sprintf("%.0f", x) },
	}) {
		n := int(frames)
		if last := len(doc.Keys); last > 0 {
			n = max(n, doc.Keys[last-1].Frame+1) // keys stay
		}
		if n != doc.Frames {
			v.animEdit(func(d *anim.Animation) { d.SetFrames(n) })
		}
	}
	ui.SetItemTooltip(fmt.Sprintf("In frames, at %g a second; not shorter than the last key", doc.Rate))
	label := "Play"
	if a.playing {
		label = "Pause"
	}
	if ui.Button(label + "##anim") {
		a.playing = !a.playing
		if a.playing && !a.loop && a.frame >= float64(doc.Frames-1) {
			a.frame = 0
		}
	}
	ui.SetItemTooltip("Enter; Left and Right step a frame")
	ui.SameLine()
	ui.Checkbox("Repeat", &a.loop)
	ui.SetItemTooltip("Play again from the start at the end")
	ui.SameLine()
	loops := doc.Loops
	if ui.Checkbox("Loops", &loops) {
		v.animEdit(func(d *anim.Animation) {
			d.Loops = loops
			if !loops {
				d.Travel = [3]float64{}
			}
		})
		a.editing = false
	}
	ui.SetItemTooltip("A cycle (a walk, an idle): the last frame runs on into the first, smoothly")
	if doc.Loops {
		travel := doc.Travel[2] * 100
		if ui.Slider("Travel", &travel, -200, 200, imui.SliderOpts{
			Default: 0, Snap: 1, Reset: 0,
			Format: func(x float64) string { return fmt.Sprintf("%.0f cm", x) },
			Bright: travel != 0,
		}) {
			v.animEdit(func(d *anim.Animation) { d.Travel[2] = math.Round(travel) / 100 })
		}
		ui.SetItemTooltip("How far forward the cycle goes in a round (a walk's two strides): each round starts where the last ended")
	}
	ui.Slider("Speed", &a.speed, 0.1, 2, imui.SliderOpts{
		Default: 1, Snap: 0.05, Reset: 1,
		Format: func(x float64) string { return fmt.Sprintf("%.2f×", x) },
		Bright: a.speed != 1,
	})
	ui.TextDisabled(fmt.Sprintf("Frame %.0f of %d, %.2fs; %d keys", math.Floor(a.frame), doc.Frames, a.frame/doc.Rate, len(doc.Keys)))
	if ui.Button("< Key") {
		v.seekKey(-1)
	}
	ui.SameLine()
	if ui.Button("Key >") {
		v.seekKey(1)
	}
	ui.SameLine()
	if ui.Button("Undo##anim") {
		v.animUndoEdit(false)
	}
	ui.SetItemTooltip("Ctrl+Z")
	ui.SameLine()
	if ui.Button("Redo##anim") {
		v.animUndoEdit(true)
	}
	ui.SetItemTooltip("Ctrl+Shift+Z or Ctrl+Y")

	v.animKey(ui)
	v.animPlace(ui)
	v.contactsPanel(ui)
	v.loadsPanel(ui)
	v.limpPanel(ui)
	v.solvePanel(ui)
	v.plausPanel(ui)

	ui.SeparatorText("Pose")
	limits := v.useLimits
	if ui.Checkbox("Joint limits", &limits) {
		v.setLimits(limits)
	}
	ui.SetItemTooltip("L: keep the joints in their range of motion")
	bones := v.showBones
	if ui.Checkbox("Show bones", &bones) {
		v.setShowBones(bones)
	}
	ui.SetItemTooltip("B: drag a bone in the view to turn it, or a wrist's or ankle's handle to move its hand or foot (Shift keeps its angle)")
	v.skeletonTree(ui)
}

// animFile is the file controls: the name, New, Load and Save.
func (v *viewer) animFile(ui *imui.Context) {
	a := &v.anim
	name := a.doc.Name
	if ui.InputText("Name##anim", &name) && name != a.doc.Name {
		v.animEdit(func(d *anim.Animation) { d.Name = name })
	}
	file := a.path
	if file == "" {
		file = "not saved"
	}
	if a.modified {
		file += ", modified"
	}
	ui.TextWrappedColored(ui.Style.Colors.TextDim, file)
	confirmed := func(action string) bool {
		if !a.modified || a.confirm == action {
			a.confirm = ""
			return true
		}
		a.confirm = action
		return false
	}
	newLabel := "New##anim"
	if a.confirm == "new" {
		newLabel = "Discard changes?##new"
	}
	if ui.Button(newLabel) && confirmed("new") {
		v.newAnimation()
	}
	ui.SetItemTooltip("A new animation, keyed at frame 0 with the pose shown")
	ui.SameLine()
	if ui.Button("Load...##anim") {
		a.browsing = !a.browsing
	}
	ui.SameLine()
	if ui.Button("Save##anim") {
		v.saveAnimation(v.animSavePath())
	}
	ui.SetItemTooltip("Ctrl+S, to " + v.animSavePath())
	if a.browsing {
		v.animBrowser(ui, confirmed)
	}
	if a.msg != "" {
		ui.TextWrappedColored(ui.Style.Colors.TextDim, a.msg)
	}
}

// animBrowser lists a folder's animations to load, and takes a path to
// save or load.
func (v *viewer) animBrowser(ui *imui.Context, confirmed func(string) bool) {
	a := &v.anim
	ents, err := os.ReadDir(a.dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		ui.TextWrappedColored(ui.Style.Colors.TextDim, err.Error())
	}
	ui.TextWrappedColored(ui.Style.Colors.TextDim, "In "+a.dir+":")
	if ui.TreeNode("..##animbrowse", imui.TreeOpts{Leaf: true, Select: true}).Clicked {
		a.dir = filepath.Dir(a.dir)
	}
	for _, d := range ents {
		name := d.Name()
		if d.IsDir() {
			name += "/"
		} else if !strings.HasSuffix(name, anim.Ext) {
			continue
		}
		path := filepath.Join(a.dir, d.Name())
		label := name + "##animbrowse"
		if a.confirm == "load "+path {
			label = name + ": discard changes?##animbrowse"
		}
		if ui.TreeNode(label, imui.TreeOpts{Leaf: true, Select: true, Dim: d.IsDir(), Selected: path == a.path}).Clicked {
			if d.IsDir() {
				a.dir = path
			} else if confirmed("load " + path) {
				v.loadAnimation(path)
			}
		}
	}
	ui.InputText("Path##animbrowse", &a.pathText)
	ui.SetItemTooltip("A file to load, or to save to")
	if ui.Button("Load path") && a.pathText != "" && confirmed("load "+a.pathText) {
		v.loadAnimation(a.pathText)
	}
	ui.SameLine()
	if ui.Button("Save to path") && a.pathText != "" {
		v.saveAnimation(a.pathText)
	}
}

// seekKey moves the playhead to the next key in direction dir.
func (v *viewer) seekKey(dir int) {
	a := &v.anim
	a.playing = false
	f := int(math.Round(a.frame))
	keys := a.doc.Keys
	if dir < 0 {
		for i := len(keys) - 1; i >= 0; i-- {
			if keys[i].Frame < f {
				a.frame = float64(keys[i].Frame)
				return
			}
		}
		return
	}
	for _, k := range keys {
		if k.Frame > f {
			a.frame = float64(k.Frame)
			return
		}
	}
}

// animKey is the key at the playhead: its groups, or a button to key
// there.
func (v *viewer) animKey(ui *imui.Context) {
	a := &v.anim
	frame := int(math.Round(a.frame))
	i := -1
	if !a.playing {
		i = a.doc.KeyAt(frame)
	}
	if i < 0 {
		ui.SeparatorText("No key here")
		if a.playing {
			return
		}
		if ui.Button("Key here") {
			s := v.model.Skeleton
			v.animEdit(func(d *anim.Animation) {
				d.Insert(anim.KeyFrom(s, v.limits, frame, anim.Groups, v.pose, v.place))
			})
			a.shownGen = a.gen
		}
		ui.SetItemTooltip("Key the whole body as shown; posing it here keys just the groups posed")
		return
	}
	k := a.doc.Keys[i]
	ui.SeparatorText(fmt.Sprintf("Key at frame %d", k.Frame))
	ui.BeginFlow()
	for _, g := range anim.Groups {
		on := slices.Contains(k.Groups, g)
		if ui.Checkbox(g+"##keygroup", &on) {
			groups := slices.DeleteFunc(slices.Clone(k.Groups), func(x string) bool { return x == g })
			if on {
				groups = append(groups, g)
			}
			s := v.model.Skeleton
			pose, place := v.keyPose(frame, k.Groups)
			v.animEdit(func(d *anim.Animation) {
				// The groups kept as keyed; a group added takes the pose
				// shown.
				nk := anim.KeyFrom(s, v.limits, frame, groups, pose, place)
				nk.Motion, nk.Stiffness, nk.Exact = k.Motion, k.Stiffness, k.Exact
				d.Keys[i] = nk
			})
		}
	}
	ui.EndFlow()
	ui.SetItemTooltip("The bone groups this key sets; the others move on their own keys through it")
	names := make([]string, len(anim.Motions))
	for j, m := range anim.Motions {
		names[j] = m.Name()
	}
	sel := slices.Index(anim.Motions, k.Motion)
	if ui.Combo("Motion##key", &sel, names) && anim.Motions[sel] != k.Motion {
		m := anim.Motions[sel]
		v.animEdit(func(d *anim.Animation) { d.Keys[i].Motion = m })
		a.editing = false
	}
	ui.SetItemTooltip("How the body moves through the key. Auto: on through it, but a joint that turns back here stops at it. Pass: on through it, even turning back (a pose mid-swing). Stop: the joints this key sets come to rest; two Stop keys with one pose hold it")
	exact := k.Exact
	if ui.Checkbox("Exact##key", &exact) {
		v.animEdit(func(d *anim.Animation) { d.Keys[i].Exact = exact })
		a.editing = false
	}
	ui.SetItemTooltip("The solve hits this key exactly, however hard: otherwise it may miss it a little where hitting it takes more than the body can do")
	if !k.Exact {
		stiff := math.Log2(anim.Or(k.Stiffness))
		if ui.Slider("Stiffness##key", &stiff, -4, 4, imui.SliderOpts{
			Default: 0, Snap: 0.03, Reset: 0,
			Format: func(x float64) string { return fmt.Sprintf("%.2g×", math.Exp2(x)) },
			Bright: math.Abs(stiff) > 0.01,
		}) {
			st := 0.0
			if math.Abs(stiff) >= 0.01 {
				st = math.Round(math.Exp2(stiff)*1000) / 1000
			}
			v.animEdit(func(d *anim.Animation) { d.Keys[i].Stiffness = st })
		}
		ui.SetItemTooltip("How hard the solve holds to the key, against the effort it takes: a factor of the default")
	}
	if sol := v.solved(); sol != nil && i < len(sol.Misses) && v.solveCurrent() {
		ui.TextDisabled(missText(v.plaus.model, sol.Misses[i]))
	}
	if ui.Button("Delete key") {
		v.animEdit(func(d *anim.Animation) { d.Keys = slices.Delete(d.Keys, i, i+1) })
	}
	ui.SetItemTooltip("A right click on its diamond does too")
}

// animPlace is the body's place at the playhead, as sliders.
func (v *viewer) animPlace(ui *imui.Context) {
	if v.anim.playing {
		return
	}
	ui.SeparatorText("Place")
	s := v.model.Skeleton
	rb := rootBone(s)
	var r anim.Root
	r.Pos = v.place
	if m, ok := v.pose[rb]; ok {
		r.SetRotation(m)
	}
	changed := false
	metres := func(label string, x *float64, tip string) {
		if ui.Slider(label+"##place", x, -5, 5, imui.SliderOpts{
			Default: 0, Snap: 0.001, Reset: 0,
			Format: func(x float64) string { return fmt.Sprintf("%.3f m", math.Round(x*1000)/1000+0) },
			Bright: *x != 0,
		}) {
			changed = true
		}
		ui.SetItemTooltip(tip)
	}
	degrees := func(label string, x *float64, lo, hi float64, tip string) {
		if ui.Slider(label+"##place", x, lo, hi, imui.SliderOpts{
			Default: 0, Snap: 0.1, Reset: 0,
			Format: func(x float64) string { return fmt.Sprintf("%.1f°", math.Round(x*10)/10+0) },
			Bright: math.Abs(*x) > 0.05,
		}) {
			changed = true
		}
		ui.SetItemTooltip(tip)
	}
	metres("Left", &r.Pos[0], "The body's offset to its left, as it faces at rest")
	metres("Up", &r.Pos[1], "The body's offset up")
	metres("Forward", &r.Pos[2], "The body's offset forward, as it faces at rest")
	degrees("Heading", &r.Heading, -180, 180, "Turns the body to its left")
	degrees("Pitch", &r.Pitch, -90, 90, "Leans the body forward")
	degrees("Roll", &r.Roll, -180, 180, "Leans the body to its left")
	if changed {
		pose := maps2(v.pose)
		if r.Heading == 0 && r.Pitch == 0 && r.Roll == 0 {
			delete(pose, rb)
		} else {
			pose[rb] = r.Rotation()
		}
		v.place = r.Pos
		v.setPose(pose)
	}
}

// Timeline geometry, at scale 1.
const (
	timelineHeight = 110
	timelinePad    = 14 // either side of the frames
)

// timelineHeightPx is the timeline's height on screen, or 0 outside the
// Animate mode.
func (v *viewer) timelineHeightPx() int {
	if v.panel.mode != modeAnimate || v.anim.doc == nil {
		return 0
	}
	return int(v.ui.Px(timelineHeight))
}

// timeline draws the timeline in r and handles the pointer over it.
func (v *viewer) timeline(ui *imui.Context, r imui.Rect) {
	a := &v.anim
	doc := a.doc
	ui.Begin("##timeline", r, 0)
	defer ui.End()
	cv := ui.Canvas("##timelinecanvas", 0, r.H()-2*ui.Px(ui.Style.WindowPadding))
	dl := ui.DrawList()
	cols := ui.Style.Colors
	pad := ui.Px(timelinePad)
	x0, x1 := cv.Rect.X0+pad, cv.Rect.X1-pad
	last := float64(max(doc.Frames-1, 1))
	xOf := func(f float64) float32 { return x0 + float32(f/last)*(x1-x0) }
	frameAt := func(x float32) float64 {
		return min(max(math.Round(float64((x-x0)/(x1-x0))*last), 0), float64(doc.Frames-1))
	}
	font := ui.Font()
	lh := ui.LineHeight()
	rulerY := cv.Rect.Y0 + lh + ui.Px(2)
	// Under the keys: the contacts, the loads' and limp spans'
	// tracks (if any), and the effort strip.
	stripY := cv.Rect.Y1 - ui.Px(9)
	trackH := ui.Px(12)
	trackY := stripY
	var loadsY, limpY float32
	if len(doc.Loads) > 0 {
		trackY -= trackH
		loadsY = trackY
	}
	if len(doc.Limp) > 0 {
		trackY -= trackH
		limpY = trackY
	}
	p := &v.plaus
	planted := p.planted
	rowH, rowGap := ui.Px(4), ui.Px(1)
	contactH := float32(len(anim.Limbs))*(rowH+rowGap) + rowGap
	contactY := trackY - contactH
	rowY := func(i int) float32 { return contactY + rowGap + float32(i)*(rowH+rowGap) }
	row := -1 // the contact row under the pointer
	if cv.Hover && cv.MouseY >= contactY && cv.MouseY < trackY {
		row = min(int((cv.MouseY-contactY)/(rowH+rowGap)), len(anim.Limbs)-1)
	}
	keyY := rulerY + (contactY-rulerY)/2
	for i := range a.tlRowY {
		a.tlRowY[i] = rowY(i) + rowH/2
	}
	a.tlX0, a.tlX1, a.tlKeyY, a.tlStripY = x0, x1, keyY, stripY

	// The ruler: a tick a frame where they fit, labelled in steps.
	dl.Line(x0, rulerY, x1, rulerY, ui.Px(1), cols.Separator)
	px := (x1 - x0) / float32(last)
	step := 1
	for _, s := range []int{1, 2, 5, 10, 15, 30, 60, 150, 300, 600} {
		step = s
		if float32(s)*px >= ui.TextWidth("0000")+ui.Px(6) {
			break
		}
	}
	for f := 0; f < doc.Frames; f++ {
		x := xOf(float64(f))
		switch {
		case f%step == 0:
			dl.Line(x, rulerY-ui.Px(5), x, rulerY, ui.Px(1), cols.TextDim)
			lbl := fmt.Sprint(f)
			if f > 0 && f%int(doc.Rate) == 0 {
				lbl = fmt.Sprintf("%gs", float64(f)/doc.Rate)
			}
			dl.Text(x-ui.TextWidth(lbl)/2, cv.Rect.Y0+float32(font.Ascent), lbl, cols.TextDim)
		case px >= ui.Px(4):
			dl.Line(x, rulerY-ui.Px(2), x, rulerY, ui.Px(1), cols.Separator)
		}
	}

	// The keys: diamonds, a whole-body key larger, coloured by how far
	// the solve misses them.
	frame := int(math.Round(a.frame))
	hit := -1
	ds := ui.Px(6)
	var misses []biomech.Miss
	if v.solveCurrent() && p.solFinal {
		misses = v.solved().Misses
	}
	for i, k := range doc.Keys {
		x := xOf(float64(k.Frame))
		d := ds
		if len(k.Groups) < len(anim.Groups) {
			d = ds * 0.75
		}
		col := cols.Knob
		if i < len(misses) {
			c := effortColor(missLevel(misses[i]))
			col = color.RGBA{uint8(c[0] * 255), uint8(c[1] * 255), uint8(c[2] * 255), 255}
		}
		if k.Frame == frame && !a.playing {
			col = cols.Check
		}
		// Auto a diamond, Pass a circle, Stop a square.
		switch k.Motion {
		case anim.MotionPass:
			dl.CircleFilled(x, keyY, d*0.85, col)
		case anim.MotionStop:
			e := d * 0.75
			dl.RectFilled(imui.Rect{X0: x - e, Y0: keyY - e, X1: x + e, Y1: keyY + e}, col)
		default:
			dl.Triangle(x, keyY-d, x+d, keyY, x-d, keyY, col)
			dl.Triangle(x-d, keyY, x+d, keyY, x, keyY+d, col)
		}
		if cv.Hover && math.Abs(float64(cv.MouseX-x)) <= float64(ds) && math.Abs(float64(cv.MouseY-keyY)) <= float64(ds)*1.5 {
			hit = i
		}
	}

	// The contacts: a row a limb (the feet, then the hands), each span
	// where it is planted; brighter where the artist set them than where
	// proposed from the keys.
	tip := ""
	alphaC := uint8(0x90)
	if doc.Contacts != nil {
		alphaC = 0xe8
	}
	for li := range anim.Limbs {
		y0 := rowY(li)
		dl.RectFilled(imui.Rect{X0: xOf(-0.5), Y0: y0, X1: xOf(last + 0.5), Y1: y0 + rowH}, color.RGBA{0x30, 0x34, 0x3a, 0xff})
		c := color.RGBA{0x5a, 0x78, 0x8c, alphaC}
		if li >= 2 {
			c = color.RGBA{0x5a, 0x8c, 0x6a, alphaC}
		}
		for _, sp := range plantedSpans(planted[li], doc.Frames) {
			dl.RectFilled(imui.Rect{X0: xOf(float64(sp[0]) - 0.5), Y0: y0, X1: xOf(float64(sp[1]) + 0.5), Y1: y0 + rowH}, c)
		}
	}
	if row >= 0 {
		how := "proposed from the keys (a foot or hand on the floor at two keys, and barely moved between them, stays planted)"
		if doc.Contacts != nil {
			how = "as set here"
		}
		tip = fmt.Sprintf("%s: where it is planted on the floor, %s. Drag a span's end to move it, the span to slide it, or a gap to add one; right-click a span to delete it. Where nothing is planted, the body flies", limbNames[row], how)
	}

	// The loads and limp spans, as bars over their spans.
	bar := func(y float32, from, to int, c color.RGBA, lbl string) {
		lr := imui.Rect{X0: xOf(float64(from) - 0.5), Y0: y + ui.Px(1), X1: xOf(float64(to) + 0.5), Y1: y + trackH - ui.Px(2)}
		dl.RectFilled(lr, c)
		if ui.TextWidth(lbl)+ui.Px(4) < lr.W() {
			dl.PushClip(lr)
			dl.Text(lr.X0+ui.Px(2), lr.Y1-ui.Px(1), lbl, cols.Text)
			dl.PopClip()
		}
	}
	for _, l := range doc.Loads {
		bar(loadsY, l.From, l.To, color.RGBA{0x7a, 0x6a, 0x48, 0xc0}, fmt.Sprintf("%g kg", l.Mass))
	}
	for _, l := range doc.Limp {
		bar(limpY, l.From, l.To, color.RGBA{0x6c, 0x58, 0x7a, 0xc0}, fmt.Sprintf("%s %.0f%%", l.Group, 100*l.Strength))
	}

	// The effort strip: each frame's worst effort, green to red; dim
	// while a newer is worked out.
	alpha := uint8(255)
	if p.gen != a.gen || p.of != p.model {
		alpha = 110
	}
	for f := range min(doc.Frames, len(p.results)) {
		c := effortColor(p.results[f].Worse())
		col := color.RGBA{uint8(c[0] * float32(alpha)), uint8(c[1] * float32(alpha)), uint8(c[2] * float32(alpha)), alpha}
		dl.RectFilled(imui.Rect{X0: xOf(float64(f) - 0.5), Y0: stripY, X1: xOf(float64(f) + 0.5), Y1: cv.Rect.Y1}, col)
	}
	if cv.Hover && cv.MouseY >= stripY && !cv.Held {
		if f := int(frameAt(cv.MouseX)); f < len(p.results) && p.model != nil {
			ui.SetItemTooltip(fmt.Sprintf("Frame %d. %s", f, describeFrame(p.model, &p.results[f])))
		}
	}

	// The playhead.
	hx := xOf(a.frame)
	dl.Line(hx, cv.Rect.Y0, hx, cv.Rect.Y1, ui.Px(1.5), cols.Fill)

	// The pointer.
	switch {
	case cv.Pressed[imui.MouseLeft] && hit < 0 && row >= 0:
		a.playing = false
		v.grabContact(anim.Limbs[row], int(frameAt(cv.MouseX)), func(f int) float32 { return xOf(float64(f)) }, cv.MouseX, ui.Px(4))
	case cv.Pressed[imui.MouseRight] && hit < 0 && row >= 0:
		v.deleteContact(anim.Limbs[row], int(frameAt(cv.MouseX)))
		a.editing = false
	case cv.Held && a.cdrag != nil:
		v.dragContact(int(frameAt(cv.MouseX)))
	case cv.Pressed[imui.MouseRight] && hit >= 0:
		v.animEdit(func(d *anim.Animation) { d.Keys = slices.Delete(d.Keys, hit, hit+1) })
		a.editing = false
		hit = -1
	case cv.Pressed[imui.MouseLeft]:
		a.playing = false
		if hit >= 0 {
			a.drag = hit
			a.frame = float64(doc.Keys[hit].Frame)
		} else {
			a.scrubbing = true
			a.frame = frameAt(cv.MouseX)
		}
	case cv.Held && a.drag >= 0 && a.drag < len(doc.Keys):
		if f := int(frameAt(cv.MouseX)); f != doc.Keys[a.drag].Frame {
			i := a.drag
			v.animEdit(func(d *anim.Animation) { d.Retime(i, f) })
			a.frame = float64(doc.Keys[i].Frame)
		}
	case cv.Held && a.scrubbing:
		a.frame = frameAt(cv.MouseX)
	case !cv.Held:
		a.drag, a.scrubbing, a.cdrag = -1, false, nil
	}
	if hit >= 0 && !cv.Held {
		k := doc.Keys[hit]
		txt := fmt.Sprintf("Key at frame %d (%s): %s. Drag to retime, right-click to delete", k.Frame, k.Motion.Name(), strings.Join(k.Groups, ", "))
		if hit < len(misses) {
			txt += ". " + missText(p.model, misses[hit])
		}
		ui.SetItemTooltip(txt)
	} else if tip != "" && !cv.Held {
		ui.SetItemTooltip(tip)
	}
}

// limbNames are anim.Limbs' names to show.
var limbNames = []string{"Left foot", "Right foot", "Left hand", "Right hand"}

// plantedSpans are the spans (first and last frames) of planted frames.
func plantedSpans(fp []bool, frames int) [][2]int {
	var out [][2]int
	for f := 0; f < len(fp) && f < frames; f++ {
		if !fp[f] {
			continue
		}
		e := f
		for e+1 < len(fp) && e+1 < frames && fp[e+1] {
			e++
		}
		out = append(out, [2]int{f, e})
		f = e
	}
	return out
}

// ownContacts makes the animation's contacts its own (as part of the
// gesture's edit): the proposed ones, if it had none.
func (v *viewer) ownContacts() {
	if v.anim.doc.Contacts == nil {
		v.animEdit(func(d *anim.Animation) { d.Contacts = anim.ContactsFrom(v.plaus.planted) })
	}
}

// grabContact starts a drag on limb's contact row at frame (the pointer
// at x; xOf where frames are drawn; near how close to an end grabs it):
// an end of the span there, the span, or a new span from frame.
func (v *viewer) grabContact(limb string, frame int, xOf func(int) float32, x, near float32) {
	a := &v.anim
	v.ownContacts()
	spans := a.doc.Contacts.Spans
	for i, sp := range spans {
		if sp.Limb != limb {
			continue
		}
		e0, e1 := xOf(sp.From), xOf(sp.To)
		d := &contactDrag{limb: limb, others: slices.Delete(slices.Clone(spans), i, i+1), from: sp.From, to: sp.To}
		switch {
		case math.Abs(float64(x-e1)) <= float64(near):
			d.anchor = sp.From
		case math.Abs(float64(x-e0)) <= float64(near):
			d.anchor = sp.To
		case x > e0 && x < e1:
			d.anchor, d.move = frame, true
		default:
			continue
		}
		a.cdrag = d
		return
	}
	a.cdrag = &contactDrag{limb: limb, others: slices.Clone(spans), anchor: frame, from: frame, to: frame}
	v.dragContact(frame)
}

// dragContact continues a contact drag to frame.
func (v *viewer) dragContact(frame int) {
	a := &v.anim
	d := a.cdrag
	sp := anim.Contact{Limb: d.limb, From: min(d.anchor, frame), To: max(d.anchor, frame)}
	if d.move {
		n := d.to - d.from
		sp.From = min(max(d.from+frame-d.anchor, 0), a.doc.Frames-1-n)
		sp.To = sp.From + n
	}
	c := &anim.Contacts{Spans: append(slices.Clone(d.others), sp)}
	c.Normalize()
	if a.doc.Contacts != nil && slices.Equal(c.Spans, a.doc.Contacts.Spans) {
		return
	}
	v.animEdit(func(an *anim.Animation) { an.Contacts = c })
}

// deleteContact deletes limb's contact span over frame, if any.
func (v *viewer) deleteContact(limb string, frame int) {
	if p := v.plaus.planted[slices.Index(anim.Limbs, limb)]; frame >= len(p) || !p[frame] {
		return
	}
	v.ownContacts()
	v.animEdit(func(d *anim.Animation) {
		d.Contacts.Spans = slices.DeleteFunc(d.Contacts.Spans, func(sp anim.Contact) bool {
			return sp.Limb == limb && frame >= sp.From && frame <= sp.To
		})
	})
}

// contactsPanel is the contacts' state, and the solve's flights.
func (v *viewer) contactsPanel(ui *imui.Context) {
	a := &v.anim
	ui.SeparatorText("Contacts")
	if a.doc.Contacts == nil {
		ui.TextDisabled("Proposed from the keys")
		ui.SetItemTooltip("A foot or hand on the floor at a key is planted there, and stays planted to the next key if it is on the floor there too and has barely moved. Edit them on the timeline, under the keys")
	} else {
		ui.TextDisabled(fmt.Sprintf("Set on the timeline: %d spans", len(a.doc.Contacts.Spans)))
		if ui.Button("Propose from the keys") {
			v.animEdit(func(d *anim.Animation) { d.Contacts = nil })
			a.editing = false
		}
		ui.SetItemTooltip("Forget the contacts set, and propose them from the keys again on every change")
	}
	sol := v.solved()
	if sol == nil || !v.solveCurrent() {
		return
	}
	frame := int(math.Round(a.frame))
	for _, fl := range sol.Flights {
		txt := fmt.Sprintf("In the air, frames %d to %d: %.2f s, the centre of mass rising %.0f cm", fl.From, fl.To, fl.Seconds(a.doc.Rate), fl.Rise*100)
		col := ui.Style.Colors.TextDim
		if frame >= fl.From && frame <= fl.To {
			col = ui.Style.Colors.Text
		}
		if fl.Unsupported > flightUnsupported {
			txt += fmt.Sprintf("; it takes a push from nowhere (%.1f): the keys ask for a flight too long or short for its height, or a turn the body can't make in the air", fl.Unsupported)
			c := effortColor(fl.Unsupported)
			col = color.RGBA{uint8(c[0] * 255), uint8(c[1] * 255), uint8(c[2] * 255), 255}
		}
		ui.TextWrappedColored(col, txt)
	}
}

// flightUnsupported is the push from nowhere in a flight that the panel
// calls out.
const flightUnsupported = 0.3

// anyButton reports whether a mouse button is held.
func anyButton(ms *input.MouseState) bool {
	return ms.Pressed(input.MouseButtonLeft) || ms.Pressed(input.MouseButtonRight) || ms.Pressed(input.MouseButtonMiddle)
}
