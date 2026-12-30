package main

// The Animate mode's plausibility and solve (docs/animation.md, steps 2
// and 3): the body's mechanism (lib/biomech), each frame's dynamics on
// the motion as it plays, the solve for the in-betweens that take the
// least effort, the effort strip under the timeline, the loads and limp
// spans, and the overlays in the 3D view.

import (
	"fmt"
	"math"
	"runtime"
	"slices"
	"sync"

	"github.com/ahmedtd/gogames/lib/anim"
	"github.com/ahmedtd/gogames/lib/biomech"
	fr "github.com/ahmedtd/gogames/lib/figurerender"
	"github.com/ahmedtd/gogames/lib/imui"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// plausState is the plausibility's state.
type plausState struct {
	model *biomech.Model
	// restGen and lift are what the model was made for; err why it
	// couldn't be.
	restGen int
	lift    float64
	err     string
	// results are each frame's dynamics as shown, for the animation
	// generation gen and the model of: the solve's, or the
	// interpolation's until a solve of the generation comes. asked is
	// the generation, model and solving last asked for.
	results    []biomech.Result
	gen        int
	of         *biomech.Model
	askedGen   int
	asked      *biomech.Model
	askedSolve bool
	worker     plausWorker
	// sol is the latest solve, of animation generation solGen and
	// document solDoc for the model solOf; solFinal says it is done (not
	// a step on the way).
	sol      *biomech.Solution
	solGen   int
	solDoc   int
	solOf    *biomech.Model
	solFinal bool
	// noSolve shows the interpolation, unsolved.
	noSolve bool
	// planted are each limb's planted frames (anim.Limbs' order), the
	// animation's contacts or proposed from the keys, for generation
	// plantedGen and the model plantedOf.
	planted    [4][]bool
	plantedGen int
	plantedOf  *biomech.Model
	// inline computes on the caller's goroutine (tests).
	inline bool
	// The overlays.
	showEffort, showForces, showBalance, hideGhost bool
}

// solveWorkers is how many goroutines a solve uses: a third of the CPUs,
// so the viewer stays responsive.
var solveWorkers = max(1, runtime.NumCPU()/3)

// plausReq is a request to work out an animation's dynamics, and to
// solve it (from prev, an earlier solve of it).
type plausReq struct {
	gen   int
	docID int
	model *biomech.Model
	doc   *anim.Animation
	solve bool
	prev  *biomech.Solution
}

// plausWorker works out requests on a goroutine of its own, the latest
// first: one asked for while another runs replaces any waiting.
type plausWorker struct {
	mu      sync.Mutex
	busy    bool
	waiting *plausReq
	done    *plausDone
	solved  *solvedDone
}

// plausDone is an interpolation's dynamics.
type plausDone struct {
	gen     int
	model   *biomech.Model
	results []biomech.Result
}

// solvedDone is a solve, or a step of one.
type solvedDone struct {
	gen, docID int
	model      *biomech.Model
	sol        *biomech.Solution
	final      bool
}

func (w *plausWorker) request(r *plausReq) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.busy {
		w.waiting = r
		return
	}
	w.busy = true
	go w.run(r)
}

func (w *plausWorker) run(r *plausReq) {
	for r != nil {
		res := frameDynamics(r)
		w.mu.Lock()
		w.done = &plausDone{r.gen, r.model, res}
		w.mu.Unlock()
		if r.solve {
			r.runSolve(func() bool {
				w.mu.Lock()
				defer w.mu.Unlock()
				return w.waiting != nil
			}, func(d *solvedDone) {
				w.mu.Lock()
				w.solved = d
				w.mu.Unlock()
			})
		}
		w.mu.Lock()
		r, w.waiting = w.waiting, nil
		if r == nil {
			w.busy = false
		}
		w.mu.Unlock()
	}
}

// runSolve solves the request's animation, telling done of each step and
// of the end, unless stopped.
func (r *plausReq) runSolve(stop func() bool, done func(*solvedDone)) {
	sol := r.model.SolveAnimation(r.doc, biomech.SolveOptions{
		Workers: solveWorkers, Prev: r.prev, Stop: stop,
		Progress: func(s *biomech.Solution) { done(&solvedDone{r.gen, r.docID, r.model, s, false}) },
	})
	if !stop() {
		done(&solvedDone{r.gen, r.docID, r.model, sol, true})
	}
}

func (w *plausWorker) take() (*plausDone, *solvedDone) {
	w.mu.Lock()
	defer w.mu.Unlock()
	d, s := w.done, w.solved
	w.done, w.solved = nil, nil
	return d, s
}

// frameDynamics is every frame's dynamics on the interpolation, with the
// contacts a solve proposes from the keys: a solve stopped before its
// first step.
func frameDynamics(r *plausReq) []biomech.Result {
	return r.model.SolveAnimation(r.doc, biomech.SolveOptions{Stop: func() bool { return true }}).Results
}

// bodyMacro is the body's macro values (the default woman's in tests,
// without modifiers).
func (v *viewer) bodyMacro() mh.Macro {
	if v.mods == nil {
		return mh.DefaultFemale()
	}
	return v.mods.Macro(v.vals)
}

// bodyLift is the body's clean and press, by its Strength.
func (v *viewer) bodyLift() float64 {
	if v.mods == nil {
		return biomech.DefaultLift(mh.DefaultFemale()) * math.Pow(4, v.vals.Value(&biomech.StrengthSlider))
	}
	return biomech.Lift(v.mods, v.vals)
}

// stepPlaus keeps the model and the frames' dynamics up to date with
// the body and the animation.
func (v *viewer) stepPlaus() {
	p, a := &v.plaus, &v.anim
	if !v.animating() || v.rest == nil || v.joints == nil || v.limits == nil {
		return
	}
	lift := v.bodyLift()
	if p.model == nil && p.err == "" || p.restGen != v.restGen || p.lift != lift {
		p.restGen, p.lift = v.restGen, lift
		m, err := biomech.New(v.model.Skeleton, v.model.Base, v.rest, v.joints, v.limits, biomech.Options{Macro: v.bodyMacro(), Lift: lift})
		p.model, p.err = m, ""
		if err != nil {
			p.err = err.Error()
		}
	}
	d, sd := p.worker.take()
	p.took(d, sd)
	if p.plantedGen != a.gen || p.plantedOf != p.model || p.planted[0] == nil {
		switch {
		case a.doc.Contacts != nil:
			p.planted = a.doc.Contacts.Planted(a.doc.Frames)
		case p.model != nil:
			p.planted = biomech.ProposeContacts(p.model, a.doc, anim.Bind(a.doc, v.model.Skeleton, v.limits))
		}
		p.plantedGen, p.plantedOf = a.gen, p.model
	}
	solve := !p.noSolve
	if p.model == nil || (p.askedGen == a.gen && p.asked == p.model && p.askedSolve == solve) {
		return
	}
	req := &plausReq{gen: a.gen, docID: a.docID, model: p.model, doc: a.doc.Clone(), solve: solve}
	if p.sol != nil && p.solOf == p.model && p.solDoc == a.docID {
		req.prev = p.sol
	}
	p.askedGen, p.asked, p.askedSolve = a.gen, p.model, solve
	if p.inline {
		p.took(&plausDone{req.gen, req.model, frameDynamics(req)}, nil)
		if solve {
			req.runSolve(func() bool { return false }, func(d *solvedDone) { p.took(nil, d) })
		}
		return
	}
	p.worker.request(req)
}

// took takes what the worker worked out: the results shown are the
// solve's, once there is one of the generation.
func (p *plausState) took(d *plausDone, sd *solvedDone) {
	if sd != nil {
		p.sol, p.solGen, p.solDoc, p.solOf, p.solFinal = sd.sol, sd.gen, sd.docID, sd.model, sd.final
		if !p.noSolve && (sd.gen >= p.gen || p.of != sd.model) {
			p.results, p.gen, p.of = sd.sol.Results, sd.gen, sd.model
		}
	}
	if d != nil && (p.noSolve || p.sol == nil || p.solGen != d.gen || p.solOf != d.model) {
		p.results, p.gen, p.of = d.results, d.gen, d.model
	}
}

// solved is the solve to show, if any: of this animation for this body,
// its generation the animation's or (until a solve of that comes) an
// earlier one's.
func (v *viewer) solved() *biomech.Solution {
	p := &v.plaus
	if p.noSolve || p.sol == nil || p.solOf != p.model || p.model == nil || p.solDoc != v.anim.docID {
		return nil
	}
	return p.sol
}

// solveCurrent reports whether the solve shown is of the animation as it
// is.
func (v *viewer) solveCurrent() bool {
	return v.solved() != nil && v.plaus.solGen == v.anim.gen
}

// plausAt is the dynamics of the frame at the playhead, or nil.
func (v *viewer) plausAt() *biomech.Result {
	p := &v.plaus
	f := int(math.Floor(v.anim.frame))
	if f < 0 || f >= len(p.results) {
		return nil
	}
	return &p.results[f]
}

// effortColor is an effort's colour: green at rest, through yellow, to
// red at the body's all, and a deeper red past it.
func effortColor(e float64) [3]float32 {
	switch {
	case e >= 1:
		return [3]float32{0.75, 0.05, 0.12}
	case e >= 0.5:
		t := float32((e - 0.5) / 0.5)
		return [3]float32{0.95, 0.85 * (1 - t), 0.15}
	default:
		t := float32(e / 0.5)
		return [3]float32{0.2 + 0.75*t, 0.75 + 0.1*t, 0.25 - 0.1*t}
	}
}

// plausPanel is the panel's Plausibility section: the body, the worst
// frame, the playhead's frame, and the overlays.
func (v *viewer) plausPanel(ui *imui.Context) {
	p, a := &v.plaus, &v.anim
	ui.SeparatorText("Plausibility")
	if p.err != "" {
		ui.TextWrappedColored(ui.Style.Colors.TextDim, p.err)
		return
	}
	if p.model == nil {
		ui.TextDisabled("Waiting for the body")
		return
	}
	m := p.model
	ui.TextDisabled(fmt.Sprintf("Body %.1f kg; cleans and presses %.0f kg", m.Mass, m.Lift))
	ui.SetItemTooltip("The mass is the skin's volume's; the lift is the Strength slider's, in BodyParams > Main")
	if len(p.results) == 0 {
		return
	}
	worst, wf := 0.0, 0
	for f := range p.results {
		if e := p.results[f].Worse(); e > worst {
			worst, wf = e, f
		}
	}
	stale := ""
	if p.gen != a.gen || p.of != m {
		stale = " (working)"
	}
	if ui.Button(fmt.Sprintf("Worst: %.0f%% at frame %d%s", 100*worst, wf, stale)) {
		a.playing, a.frame = false, float64(wf)
	}
	ui.SetItemTooltip("Go to the frame that takes the most effort. Over 100% is more than the body can do: key it differently there, or slow it down")
	if r := v.plausAt(); r != nil {
		ui.TextWrappedColored(ui.Style.Colors.TextDim, describeFrame(m, r))
	}
	ui.Checkbox("Effort on bones", &p.showEffort)
	ui.SetItemTooltip("Tint each bone by its joint's effort: green easy, red the body's all")
	ui.Checkbox("Floor forces", &p.showForces)
	ui.SetItemTooltip("The floor's push on the planted feet and hands, a metre to the body's weight")
	ui.Checkbox("Balance", &p.showBalance)
	ui.SetItemTooltip("The centre of mass, over the area the planted feet and hands stand on: green within it, red outside")
	ghost := !p.hideGhost
	if ui.Checkbox("Key's pose", &ghost) {
		p.hideGhost = !ghost
	}
	ui.SetItemTooltip("On a key the solve misses, the key's pose as a pale skeleton beside the body's")
}

// solvePanel is the panel's Solve section: solving or not, how it went,
// and its settings.
func (v *viewer) solvePanel(ui *imui.Context) {
	p, a := &v.plaus, &v.anim
	ui.SeparatorText("Solve")
	on := !p.noSolve
	if ui.Checkbox("Solve the in-betweens", &on) {
		p.noSolve = !on
	}
	ui.SetItemTooltip("Move the body between the keys as it would to take the least effort: balanced over its feet, the feet not sliding, within its strength. Off, the keys' interpolation")
	if txt := v.solveState(); txt != "" {
		ui.TextDisabled(txt)
	}
	if v.solved() != nil && v.solveCurrent() && p.solFinal {
		if ui.Button("Bake") {
			v.bakeAnimation()
		}
		ui.SetItemTooltip("Write the solved motion, for this body, beside the animation's file (as .bake), for a game to play without solving")
	}
	if !ui.TreeNode("Settings##solve", imui.TreeOpts{}).Open {
		return
	}
	defer ui.TreePop()
	st := a.doc.Settings
	setting := func(label string, x float64, set func(*anim.Settings, float64), tip string) {
		l := math.Log2(anim.Or(x))
		if ui.Slider(label+"##solve", &l, -3, 3, imui.SliderOpts{
			Default: 0, Snap: 0.03, Reset: 0,
			Format: func(x float64) string { return fmt.Sprintf("%.2g×", math.Exp2(x)) },
			Bright: math.Abs(l) > 0.01,
		}) {
			val := 0.0
			if math.Abs(l) >= 0.01 {
				val = math.Round(math.Exp2(l)*1000) / 1000
			}
			v.animEdit(func(d *anim.Animation) { set(&d.Settings, val) })
		}
		ui.SetItemTooltip(tip)
	}
	setting("Follow", st.Follow, func(s *anim.Settings, x float64) { s.Follow = x },
		"How closely the solve keeps to the keys' interpolation between them: the posture keyed, given up where the body can't keep it")
	setting("Support", st.Support, func(s *anim.Settings, x float64) { s.Support = x },
		"How hard the solve works for the floor alone to hold the body up, with no push from nowhere")
	setting("Smoothness", st.Smoothness, func(s *anim.Settings, x float64) { s.Smoothness = x },
		"How much the solve avoids changing the motion's accelerations")
}

// bakeAnimation writes the solve, for the body, beside the animation's
// file: a bake is of the file as saved.
func (v *viewer) bakeAnimation() {
	a, p := &v.anim, &v.plaus
	if a.path == "" || a.modified {
		a.msg = "Save the animation first: a bake is of its file as saved"
		return
	}
	path := anim.BakePath(a.path)
	if err := p.model.Bake(a.doc, v.solved(), v.vals).Save(path); err != nil {
		a.msg = err.Error()
		return
	}
	a.msg = "baked to " + path
}

// solveState says how the solve is going.
func (v *viewer) solveState() string {
	p, a := &v.plaus, &v.anim
	sol := v.solved()
	switch {
	case p.noSolve:
		return "Showing the keys' interpolation"
	case p.err != "" || p.model == nil:
		return ""
	case sol == nil || !v.solveCurrent():
		return "Solving..."
	case !p.solFinal:
		return fmt.Sprintf("Solving: step %d, worst %.0f%%", sol.Iterations, 100*sol.WorstEffort)
	}
	worst, at := 0.0, -1
	for i, ms := range sol.Misses {
		if d := max(ms.Degrees, ms.Centimetres); d > worst {
			worst, at = d, i
		}
	}
	txt := fmt.Sprintf("Solved in %d steps", sol.Iterations)
	if at >= 0 && worst >= ghostMiss {
		txt += fmt.Sprintf("; the key at frame %d is missed most", a.doc.Keys[at].Frame)
	}
	return txt
}

// missText says how far the solve missed a key.
func missText(m *biomech.Model, ms biomech.Miss) string {
	if ms.Degrees < 0.05 && ms.Centimetres < 0.05 {
		return "The solve hits this key"
	}
	s := fmt.Sprintf("The solve misses this key by %.1f°", ms.Degrees)
	if ms.Joint >= 0 && m != nil {
		s += " at " + m.Joints[ms.Joint].Name
	}
	if ms.Centimetres >= 0.05 {
		s += fmt.Sprintf(", %.1f cm", ms.Centimetres)
	}
	return s
}

// missLevel is a key's miss on effortColor's scale: 1 (red) at 10° or
// 10 cm.
func missLevel(ms biomech.Miss) float64 { return max(ms.Degrees, ms.Centimetres) / 10 }

// limpPanel is the panel's Limp section: spans where a bone group's
// strength is turned down, and adding one.
func (v *viewer) limpPanel(ui *imui.Context) {
	a := &v.anim
	doc := a.doc
	ui.SeparatorText("Limp")
	last := float64(doc.Frames - 1)
	del := -1
	for i, l := range doc.Limp {
		ui.PushIDInt(i)
		g := slices.Index(anim.LimpGroups, l.Group)
		if ui.Combo("Group##limp", &g, anim.LimpGroups) {
			grp := anim.LimpGroups[g]
			v.animEdit(func(d *anim.Animation) { d.Limp[i].Group = grp })
			a.editing = false
		}
		st := l.Strength
		if ui.Slider("Strength##limp", &st, 0, 1, imui.SliderOpts{
			Default: 0, Snap: 0.02, Reset: 0,
			Format: func(x float64) string { return fmt.Sprintf("%.0f%%", 100*x) },
		}) {
			v.animEdit(func(d *anim.Animation) { d.Limp[i].Strength = math.Round(st*100) / 100 })
		}
		ui.SetItemTooltip("The group's muscles' strength: 0 is limp, swinging as its parent and gravity move it; keys on it are ignored here")
		from, to := float64(l.From), float64(l.To)
		frameFmt := func(x float64) string { return fmt.Sprintf("%.0f", x) }
		if ui.Slider("From##limp", &from, 0, last, imui.SliderOpts{Snap: 1, Format: frameFmt}) {
			f := int(from)
			v.animEdit(func(d *anim.Animation) { d.Limp[i].From, d.Limp[i].To = f, max(f, d.Limp[i].To) })
		}
		if ui.Slider("To##limp", &to, 0, last, imui.SliderOpts{Snap: 1, Reset: last, Format: frameFmt}) {
			f := int(to)
			v.animEdit(func(d *anim.Animation) { d.Limp[i].To, d.Limp[i].From = f, min(f, d.Limp[i].From) })
		}
		if ui.Button("Delete span##limp") {
			del = i
		}
		ui.PopID()
		ui.Spacing()
	}
	if del >= 0 {
		v.animEdit(func(d *anim.Animation) { d.Limp = slices.Delete(d.Limp, del, del+1) })
		a.editing = false
	}
	if ui.Button("Add limp span") {
		from := int(math.Round(a.frame))
		v.animEdit(func(d *anim.Animation) {
			d.Limp = append(d.Limp, anim.Limp{Group: "arm.R", Strength: 0, From: from, To: d.Frames - 1})
		})
		a.editing = false
	}
	ui.SetItemTooltip("A limb gone limp (broken, or the body knocked out), from the playhead to the end")
}

// describeFrame says what a frame takes.
func describeFrame(m *biomech.Model, r *biomech.Result) string {
	s := "Here: "
	if r.Worst >= 0 {
		s += fmt.Sprintf("%s %.0f%%", m.Joints[r.Worst].Name, 100*r.WorstEffort)
	} else {
		s += "no effort"
	}
	if len(r.Support) == 0 {
		s += "; in the air"
	}
	if r.Unsupported > 0.2 {
		s += fmt.Sprintf("; needs a push of %.0f N and %.0f N·m from nowhere (%.0f%%)", r.Residual.Norm(), r.ResidualMoment.Norm(), 100*r.Unsupported)
	}
	return s
}

// loadsPanel is the panel's Loads section: each load's mass, hands and
// span, and adding one.
func (v *viewer) loadsPanel(ui *imui.Context) {
	a := &v.anim
	doc := a.doc
	ui.SeparatorText("Loads")
	last := float64(doc.Frames - 1)
	del := -1
	for i, l := range doc.Loads {
		ui.PushIDInt(i)
		mass := l.Mass
		if ui.Slider("Mass", &mass, 0.5, 200, imui.SliderOpts{
			Default: 10, Snap: 0.5, Reset: 10,
			Format: func(x float64) string { return fmt.Sprintf("%.1f kg", x) },
		}) {
			v.animEdit(func(d *anim.Animation) { d.Loads[i].Mass = mass })
		}
		ui.SetItemTooltip("The mass held: a bar, a bucket, a sword")
		hands := slices.Index(anim.HandsNames, l.Hands)
		if ui.Combo("Hands", &hands, []string{"Both", "Left", "Right"}) {
			h := anim.HandsNames[hands]
			v.animEdit(func(d *anim.Animation) { d.Loads[i].Hands = h })
			a.editing = false
		}
		from, to := float64(l.From), float64(l.To)
		frameFmt := func(x float64) string { return fmt.Sprintf("%.0f", x) }
		if ui.Slider("From", &from, 0, last, imui.SliderOpts{Snap: 1, Format: frameFmt}) {
			f := int(from)
			v.animEdit(func(d *anim.Animation) { d.Loads[i].From, d.Loads[i].To = f, max(f, d.Loads[i].To) })
		}
		if ui.Slider("To", &to, 0, last, imui.SliderOpts{Snap: 1, Reset: last, Format: frameFmt}) {
			f := int(to)
			v.animEdit(func(d *anim.Animation) { d.Loads[i].To, d.Loads[i].From = f, min(f, d.Loads[i].From) })
		}
		if ui.Button("Delete load") {
			del = i
		}
		ui.PopID()
		ui.Spacing()
	}
	if del >= 0 {
		v.animEdit(func(d *anim.Animation) { d.Loads = slices.Delete(d.Loads, del, del+1) })
		a.editing = false
	}
	if ui.Button("Add load") {
		from := int(math.Round(a.frame))
		v.animEdit(func(d *anim.Animation) {
			d.Loads = append(d.Loads, anim.Held{Mass: 10, Hands: anim.HandsBoth, From: from, To: d.Frames - 1})
		})
		a.editing = false
	}
	ui.SetItemTooltip("Something held, from the playhead to the end")
}

// effortBands are the effort tints of the bones: a quarter each, and
// past the body's all.
const effortBands = 5

func effortBand(e float64) int { return min(int(e/0.25), effortBands-1) }

// overlayMaterial is an overlay's material of colour c.
func overlayMaterial(c [3]float32) fr.Material {
	return fr.Material{Tint: [4]float32{c[0], c[1], c[2], 1}, Wrap: 0.6, Spec: 0.2, Shininess: 20}
}

// Overlay capacities, in octahedrons.
const (
	maxForceArrows = 16
	maxBalanceBits = 24
)

// initPlausMeshes makes the overlays' meshes; idx counts up, as long as
// the bones'.
func (v *viewer) initPlausMeshes(r *fr.Renderer, idx []uint32) error {
	var err error
	for k := range v.effortMeshes {
		c := effortColor((float64(k) + 0.5) * 0.25)
		if v.effortMeshes[k], err = r.AddMesh(fmt.Sprintf("bones at effort %d", k), len(idx), idx, overlayMaterial(c)); err != nil {
			return err
		}
		v.effortMeshes[k].Overlay, v.effortMeshes[k].Visible = true, false
	}
	n := maxForceArrows * octahedronVerts
	if v.forceMesh, err = r.AddMesh("floor forces", n, countUp(n), overlayMaterial([3]float32{0.95, 0.8, 0.35})); err != nil {
		return err
	}
	n = maxBalanceBits * octahedronVerts
	for k, c := range [2][3]float32{{0.25, 0.85, 0.35}, {0.9, 0.15, 0.15}} {
		if v.balanceMesh[k], err = r.AddMesh("balance", n, countUp(n), overlayMaterial(c)); err != nil {
			return err
		}
	}
	if v.ghostMesh, err = r.AddMesh("key's pose", len(idx), idx, overlayMaterial([3]float32{0.75, 0.85, 1})); err != nil {
		return err
	}
	for _, m := range []*fr.Mesh{v.forceMesh, v.balanceMesh[0], v.balanceMesh[1], v.ghostMesh} {
		m.Overlay, m.Visible = true, false
	}
	return nil
}

// ghostMiss is the least miss (degrees or centimetres) the ghost shows.
const ghostMiss = 0.5

// ghostBones are the bones of the key's pose at the playhead, where the
// solve shown misses it, as octahedrons; nil for none.
func (v *viewer) ghostBones() []byte {
	a, p := &v.anim, &v.plaus
	if !v.animating() || a.playing || p.hideGhost || !v.solveCurrent() {
		return nil
	}
	frame := int(math.Round(a.frame))
	i := a.doc.KeyAt(frame)
	sol := v.solved()
	if i < 0 || i >= len(sol.Misses) || max(sol.Misses[i].Degrees, sol.Misses[i].Centimetres) < ghostMiss {
		return nil
	}
	k := a.doc.Keys[i]
	s := v.model.Skeleton
	pose, root := anim.Bind(a.doc, s, v.limits).Sample(float64(frame))
	g := s.Solve(v.joints, pose)
	off := mh.Affine{R: mat33.Identity(), T: vec3.T(root.Pos)}
	for b := range g {
		g[b] = g[b].Then(off)
	}
	heads, tails := s.BoneEnds(v.joints, g)
	var out []byte
	for _, b := range v.shown {
		if grp := anim.GroupOf(s, v.limits, b); grp != "" && slices.Contains(k.Groups, grp) {
			out = octahedron(out, v.renderPos(heads[b]), v.renderPos(tails[b]))
		}
	}
	return out
}

func countUp(n int) []uint32 {
	idx := make([]uint32, n)
	for i := range idx {
		idx[i] = uint32(i)
	}
	return idx
}

// boneEfforts is each bone's joint's effort at the playhead (-1 for the
// pelvis's bones, which have no joint), or nil when not shown.
func (v *viewer) boneEfforts() []float64 {
	p := &v.plaus
	r := v.plausAt()
	if !v.animating() || !p.showEffort || r == nil || p.of == nil {
		return nil
	}
	m := p.of
	out := make([]float64, len(v.model.Skeleton.Bones))
	for b := range out {
		out[b] = -1
		if j := m.Parts[m.PartOf(b)].Joint; j >= 0 && j < len(r.Effort) {
			out[b] = r.Effort[j]
		}
	}
	return out
}

// updatePlausOverlays draws the floor's forces and the balance at the
// playhead.
func (v *viewer) updatePlausOverlays() error {
	if v.forceMesh == nil {
		return nil
	}
	p := &v.plaus
	r := v.plausAt()
	on := v.animating() && r != nil && p.of != nil
	v.forceMesh.Visible = false
	v.balanceMesh[0].Visible, v.balanceMesh[1].Visible = false, false
	if err := v.uploadOverlay(v.ghostMesh, v.ghostBones()); err != nil {
		return err
	}
	if !on {
		return nil
	}
	weight := p.of.Mass * -biomech.Gravity[1]
	if p.showForces {
		var b []byte
		for i, c := range r.Contacts {
			if i == maxForceArrows {
				break
			}
			b = octahedron(b, v.renderPos(c.Point), v.renderPos(vec3.AddVV(c.Point, vec3.MulVS(c.Force, 1/weight))))
		}
		if err := v.uploadOverlay(v.forceMesh, b); err != nil {
			return err
		}
	}
	if p.showBalance {
		var b []byte
		lift := vec3.T{0, 0.003, 0}
		for i, q := range r.Support {
			b = octahedron(b, v.renderPos(vec3.AddVV(q, lift)), v.renderPos(vec3.AddVV(r.Support[(i+1)%len(r.Support)], lift)))
		}
		// The centre of mass, and a post from the floor under it.
		floor := vec3.T{r.COM[0], p.of.Ground, r.COM[2]}
		b = octahedron(b, v.renderPos(floor), v.renderPos(r.COM))
		for _, d := range []vec3.T{{0.04, 0, 0}, {0, 0, 0.04}} {
			b = octahedron(b, v.renderPos(vec3.AddVV(vec3.SubVV(floor, d), lift)), v.renderPos(vec3.AddVV(vec3.AddVV(floor, d), lift)))
		}
		k := 0
		if !insideHull(r.Support, floor) {
			k = 1
		}
		if err := v.uploadOverlay(v.balanceMesh[k], b); err != nil {
			return err
		}
	}
	return nil
}

// uploadOverlay shows the octahedrons b in m.
func (v *viewer) uploadOverlay(m *fr.Mesh, b []byte) error {
	m.Visible = len(b) > 0
	m.SetIndexCount(len(b) / fr.VertexStride)
	if !m.Visible {
		return nil
	}
	return v.gpu.UploadVertices(m, b)
}

// insideHull reports whether p, on the floor, is within the convex hull
// h (in order round it).
func insideHull(h []vec3.T, p vec3.T) bool {
	if len(h) < 3 {
		return false
	}
	sign := 0.0
	for i, a := range h {
		b := h[(i+1)%len(h)]
		c := (b[0]-a[0])*(p[2]-a[2]) - (b[2]-a[2])*(p[0]-a[0])
		if c*sign < 0 {
			return false
		}
		if c != 0 {
			sign = c
		}
	}
	return true
}

// plausReady reports whether the frames' dynamics are worked out for
// what is shown (or there are none to work out): for captures.
func (v *viewer) plausReady() bool {
	p := &v.plaus
	if !v.animating() {
		return true
	}
	if p.err != "" {
		return true
	}
	if p.model == nil || p.gen != v.anim.gen || p.of != p.model {
		return false
	}
	return p.noSolve || (v.solveCurrent() && p.solFinal)
}
