package main

// The Animate mode's plausibility (docs/animation.md, step 2): the
// body's mechanism (lib/biomech), each frame's dynamics on the motion as
// it plays, the effort strip under the timeline, the loads, and the
// overlays in the 3D view.

import (
	"fmt"
	"math"
	"slices"
	"sync"

	"github.com/ahmedtd/gogames/lib/anim"
	"github.com/ahmedtd/gogames/lib/biomech"
	fr "github.com/ahmedtd/gogames/lib/figurerender"
	"github.com/ahmedtd/gogames/lib/imui"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// plausState is the plausibility's state.
type plausState struct {
	model *biomech.Model
	// restGen and lift are what the model was made for; err why it
	// couldn't be.
	restGen int
	lift    float64
	err     string
	// results are each frame's dynamics, for the animation generation
	// gen and the model of; asked is the generation and model last asked
	// for.
	results  []biomech.Result
	gen      int
	of       *biomech.Model
	askedGen int
	asked    *biomech.Model
	worker   plausWorker
	// inline computes on the caller's goroutine (tests).
	inline bool
	// The overlays.
	showEffort, showForces, showBalance bool
}

// plausReq is a request to work out an animation's dynamics.
type plausReq struct {
	gen   int
	model *biomech.Model
	clip  *anim.Clip
	doc   *anim.Animation
}

// plausWorker works out requests on a goroutine of its own, the latest
// first: one asked for while another runs replaces any waiting.
type plausWorker struct {
	mu      sync.Mutex
	busy    bool
	waiting *plausReq
	done    *plausDone
}

type plausDone struct {
	gen     int
	model   *biomech.Model
	results []biomech.Result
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
		r, w.waiting = w.waiting, nil
		if r == nil {
			w.busy = false
		}
		w.mu.Unlock()
	}
}

func (w *plausWorker) take() *plausDone {
	w.mu.Lock()
	defer w.mu.Unlock()
	d := w.done
	w.done = nil
	return d
}

// frameDynamics is every frame's dynamics: each frame's bone transforms
// with its neighbours' (held at the ends, or across the seam of a loop).
func frameDynamics(r *plausReq) []biomech.Result {
	doc, m := r.doc, r.model
	n := doc.Frames
	gs := make([][]mh.Affine, n+2)
	for f := -1; f <= n; f++ {
		pose, root := r.clip.Sample(float64(f))
		gs[f+1] = m.Solve(pose, mh.V3(root.Pos))
	}
	out := make([]biomech.Result, n)
	dt := 1 / doc.Rate
	for f := range n {
		var loads []biomech.Load
		for _, l := range doc.LoadsAt(f) {
			loads = append(loads, biomech.Load{Mass: l.Mass, Hands: handsOf(l.Hands)})
		}
		out[f] = m.Dynamics(gs[f], gs[f+1], gs[f+2], dt, loads)
	}
	return out
}

func handsOf(h string) biomech.Hands {
	switch h {
	case anim.HandsLeft:
		return biomech.LeftHand
	case anim.HandsRight:
		return biomech.RightHand
	}
	return biomech.BothHands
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
	if d := p.worker.take(); d != nil {
		p.results, p.gen, p.of = d.results, d.gen, d.model
	}
	if p.model == nil || (p.gen == a.gen && p.of == p.model) || (p.askedGen == a.gen && p.asked == p.model) {
		return
	}
	clip := anim.Bind(a.doc, v.model.Skeleton, v.limits)
	req := &plausReq{gen: a.gen, model: p.model, clip: clip, doc: a.doc.Clone()}
	p.askedGen, p.asked = a.gen, p.model
	if p.inline {
		p.results, p.gen, p.of = frameDynamics(req), req.gen, req.model
		return
	}
	p.worker.request(req)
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
	ui.SetItemTooltip("The floor's push on the planted feet, a metre to the body's weight")
	ui.Checkbox("Balance", &p.showBalance)
	ui.SetItemTooltip("The centre of mass, over the area the planted feet stand on: green within it, red outside")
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
		s += fmt.Sprintf("; needs a push of %.0f N and %.0f N·m from nowhere (%.0f%%)", r.Residual.Len(), r.ResidualMoment.Len(), 100*r.Unsupported)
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
	for _, m := range []*fr.Mesh{v.forceMesh, v.balanceMesh[0], v.balanceMesh[1]} {
		m.Overlay, m.Visible = true, false
	}
	return nil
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
			b = octahedron(b, v.renderPos(c.Point), v.renderPos(c.Point.Add(c.Force.Scale(1/weight))))
		}
		if err := v.uploadOverlay(v.forceMesh, b); err != nil {
			return err
		}
	}
	if p.showBalance {
		var b []byte
		lift := mh.V3{0, 0.003, 0}
		for i, q := range r.Support {
			b = octahedron(b, v.renderPos(q.Add(lift)), v.renderPos(r.Support[(i+1)%len(r.Support)].Add(lift)))
		}
		// The centre of mass, and a post from the floor under it.
		floor := mh.V3{r.COM[0], p.of.Ground, r.COM[2]}
		b = octahedron(b, v.renderPos(floor), v.renderPos(r.COM))
		for _, d := range []mh.V3{{0.04, 0, 0}, {0, 0, 0.04}} {
			b = octahedron(b, v.renderPos(floor.Sub(d).Add(lift)), v.renderPos(floor.Add(d).Add(lift)))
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
func insideHull(h []mh.V3, p mh.V3) bool {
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
	return p.err != "" || (p.model != nil && p.gen == v.anim.gen && p.of == p.model)
}
