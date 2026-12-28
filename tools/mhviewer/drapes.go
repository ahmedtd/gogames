package main

// Worn drapes (lib/clothing's DrapeRig, docs/drapes.md): each worn
// garment's skirts and other drapes on the shown skin. Each is hung at
// rest on the body's shape off the main goroutine (DrapeRig.Rest), then
// every frame placed on the posed garment: a skin-bound drape where its
// skinning puts it, a simulated one stepped by lib/cloth towards that,
// against the body's ragdoll capsules, spheres round the soft tissue and
// the floor. A simulated drape is held near its skinned shape as loosely
// as the body's state says (clothing.DrapeHold): held standing, loosened
// by a hop, free as a ragdoll; the View tab's looseness is gameplay's
// say. -hold ankles or -hold wrists, with -ragdoll, hangs the body by its
// ankles or by its wrists.

import (
	"fmt"
	"github.com/ahmedtd/gogames/lib/figure"
	fr "github.com/ahmedtd/gogames/lib/figurerender"
	"log"
	"math"

	"github.com/ahmedtd/gogames/lib/cloth"
	"github.com/ahmedtd/gogames/lib/clothing"
	"github.com/ahmedtd/gogames/lib/hairstyle"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/gogames/lib/physics"
	"github.com/ahmedtd/gogames/lib/ragdoll"
	"github.com/ahmedtd/vmath/vec3"
)

// drapeKey is what worn drapes are built for: the wardrobe's version,
// the skin shown, the body shape, and whether garments are worn.
type drapeKey struct {
	version, skin, restGen int
	worn                   bool
}

// drapeSim is one worn drape.
type drapeSim struct {
	garment int // index in the wardrobe
	g       *clothing.Garment
	d       *clothing.Dressing
	rig     *clothing.DrapeRig
	rest    *clothing.DrapeRest
	skin    []mh.V3 // the skin at rest, for fitting the garment
	rel     *clothing.Relaxation
	// c is the simulated cloth, or nil for a skin-bound drape.
	c *cloth.Cloth
	// x are the particles as drawn; tg their targets this frame.
	x, tg       []mh.V3
	fine, fineN []mh.V3
	// meshes draw the fine mesh, one for each of its materials; parts
	// the panel's stitches, trims and decorations on it.
	meshes []*fr.Mesh
	parts  []drapePart
}

// drapePart is one of a drape's parts (DrapeRig.Parts) and its mesh.
type drapePart struct {
	dress *clothing.DressPart
	topo  *figure.Topology
	mesh  *fr.Mesh
}

// drapeBuild is a build of the worn drapes, from the goroutine that
// hangs them at rest.
type drapeBuild struct {
	key  drapeKey
	sims []*drapeSim
}

type drapeState struct {
	key      drapeKey
	built    bool
	building bool
	results  chan drapeBuild
	sims     []*drapeSim
	// rd is a ragdoll of the body, for the animated body's capsules, and
	// soft spheres round the breasts and buttocks, which its capsules
	// leave out; gen is the body shape they are for.
	rd   *ragdoll.Ragdoll
	soft []figure.SoftSphere
	gen  int
	// ragdoll is whether the last step was with a ragdoll; jump puts the
	// drapes on their targets next frame.
	ragdoll, jump bool
	acc           float64
	// hold says how loosely the drapes are held; loose is the View
	// tab's say in it, standing.
	hold  clothing.DrapeHold
	loose float64
	// hair is the Hair mode's hairstyle, if it is long, simulated with
	// the drapes.
	hair *hairDrape
	// grown is the Hair (Simulated) mode's style, simulated with the
	// drapes; head the spheres inside the head and neck it collides
	// with, for body shape headGen; fitted the strands its colliders
	// were fitted to (Strands.FitColliders); grownXF the bones its
	// targets and colliders followed last.
	grown   *figure.Strands
	head    []figure.SoftSphere
	headGen int
	fitted  *figure.Strands
	grownXF []mh.Affine
}

// hairDrape is a long hairstyle on its grid (figure.HairRig).
type hairDrape struct {
	rig   *figure.HairRig
	c     *cloth.Cloth
	verts []mh.V3
}

// active reports whether there is anything to simulate: drapes, or hair.
func (s *drapeState) active() bool { return len(s.sims) > 0 || s.hair != nil || s.grown != nil }

// takeGrownSim simulates the grown style's strands (nil: none); new ones
// start on their targets.
func (v *viewer) takeGrownSim(st *figure.Strands) {
	s := &v.drapes
	if st != s.grown {
		s.grown = st
		if st != nil {
			st.Sim = nil // started at the next placeDrapes
		}
	}
}

// takeHairRig simulates the hairstyle on rig (nil: none), if it isn't
// already: a new rig starts on its targets.
func (v *viewer) takeHairRig(rig *figure.HairRig) {
	s := &v.drapes
	switch {
	case rig == nil:
		s.hair = nil
	case s.hair == nil || s.hair.rig != rig:
		s.hair = &hairDrape{rig: rig, c: rig.NewCloth()}
		s.jump = true
		log.Printf("hair: %d by %d grid", rig.Rows, rig.Cols)
	}
}

// drapeBody fits the ragdoll and soft spheres the drapes and hair
// collide with to the body's shape, if anything is simulated.
func (v *viewer) drapeBody() error {
	s := &v.drapes
	if !s.active() || s.gen == v.restGen && s.rd != nil || v.rest == nil {
		return nil
	}
	rd, err := ragdoll.New(v.model.Skeleton, v.rest, v.joints, v.limits, ragdoll.Options{})
	if err != nil {
		return err
	}
	s.rd, s.soft, s.gen = rd, figure.SoftSpheres(v.model, v.rest), v.restGen
	return nil
}

// grownColliders are what the grown style collides with, on the body
// posed by xf: fitted to the strands, which are fitted first if they are
// new or the body changed.
func (v *viewer) grownColliders(xf []mh.Affine) hairstyle.Colliders {
	s := &v.drapes
	if s.headGen != s.gen || s.head == nil {
		s.head, s.headGen, s.fitted = figure.HeadSpheres(v.model, v.rest), s.gen, nil
	}
	planes := []physics.Plane{{Normal: vec3.T{0, 1, 0}, Offset: v.ground}}
	if s.fitted != s.grown {
		rest := make([]mh.Affine, len(xf))
		for i := range rest {
			rest[i] = mh.Affine{R: mh.Identity3()}
		}
		s.grown.FitColliders(figure.HairColliders(s.rd, s.soft, s.head, rest, nil))
		s.fitted = s.grown
	}
	return s.grown.Collide(figure.HairColliders(s.rd, s.soft, s.head, xf, planes))
}

// drapeKeyNow is what the worn drapes should be built for.
func (v *viewer) drapeKeyNow() drapeKey {
	return drapeKey{version: v.wear.version, skin: v.skin, restGen: v.restGen, worn: v.wear.worn}
}

// drapesReady reports whether the worn drapes are built for the current
// garments and body.
func (v *viewer) drapesReady() bool {
	s := &v.drapes
	return v.restSkins == nil || s.built && s.key == v.drapeKeyNow()
}

// syncDrapes builds the worn drapes for the current garments, skin and
// body shape, off the main goroutine, and takes a finished build.
func (v *viewer) syncDrapes() error {
	s := &v.drapes
	if s.results == nil {
		s.results = make(chan drapeBuild, 1)
	}
	select {
	case b := <-s.results:
		s.building = false
		if b.key == v.drapeKeyNow() {
			if err := v.takeDrapes(b); err != nil {
				return err
			}
		}
	default:
	}
	key := v.drapeKeyNow()
	if s.building || (s.built && s.key == key) || v.restSkins == nil || key.skin >= len(v.restSkins) {
		return nil
	}
	w := v.wear
	var sims []*drapeSim
	if key.worn {
		for i, g := range w.bySkin[key.skin] {
			if w.hidden[i] {
				continue
			}
			d := w.dressing(key.skin, i)
			for ri := range d.Drapes {
				sims = append(sims, &drapeSim{garment: i, g: g, d: d, rig: &d.Drapes[ri], skin: v.restSkins[key.skin]})
			}
		}
	}
	if len(sims) == 0 {
		return v.takeDrapes(drapeBuild{key: key})
	}
	s.building = true
	go func() {
		for _, sim := range sims {
			sim.rel = w.relaxation(sim.g, sim.skin, key.restGen)
		}
		// One garment's drapes share its fit.
		rests := map[*clothing.Dressing][]*clothing.DrapeRest{}
		for _, sim := range sims {
			if rests[sim.d] == nil {
				rests[sim.d] = sim.d.RestDrapes(sim.skin, sim.rel)
			}
			for ri := range sim.d.Drapes {
				if &sim.d.Drapes[ri] == sim.rig {
					sim.rest = rests[sim.d][ri]
				}
			}
		}
		s.results <- drapeBuild{key: key, sims: sims}
	}()
	return nil
}

// takeDrapes swaps in a finished build: new meshes, and the drapes put
// on their targets.
func (v *viewer) takeDrapes(b drapeBuild) error {
	s := &v.drapes
	for _, sim := range s.sims {
		for _, m := range sim.meshes {
			v.gpu.RemoveMesh(m)
		}
		for _, p := range sim.parts {
			v.gpu.RemoveMesh(p.mesh)
		}
	}
	s.sims, s.key, s.built = b.sims, b.key, true
	if err := v.drapeBody(); err != nil {
		return err
	}
	for i, sim := range s.sims {
		r := sim.rig
		if r.Settings.Simulated {
			sim.c = r.NewCloth(sim.rest.X)
		}
		mats := map[uint16]bool{}
		for _, m := range r.Fine.Mats {
			mats[m] = true
		}
		for m := range uint16(len(sim.g.Materials)) {
			if !mats[m] {
				continue
			}
			mat := figure.DrapeMaterial(sim.g, m)
			label := fmt.Sprintf("drape %d of garment %d, material %d", i, sim.garment, m)
			mesh, err := v.gpu.AddMesh(label, 2*len(r.Fine.Grid), figure.DrapeIndices(r, m), mat)
			if err != nil {
				return err
			}
			mesh.Visible = false
			sim.meshes = append(sim.meshes, mesh)
		}
		for pi := range r.Parts {
			dp := &r.Parts[pi]
			faces := make([][]int32, len(dp.Faces))
			faceUVs := make([][]int32, len(dp.Faces))
			for k := range dp.Faces {
				faces[k], faceUVs[k] = dp.Faces[k][:], dp.FaceUVs[k][:]
			}
			topo := figure.UVTopology(faces, faceUVs, dp.UVs)
			label := fmt.Sprintf("drape %d of garment %d, %s", i, sim.garment, dp.Kind)
			mesh, err := v.gpu.AddMesh(label, len(topo.Src), topo.Indices, figure.GarmentMaterial(dp))
			if err != nil {
				return err
			}
			mesh.Visible = false
			sim.parts = append(sim.parts, drapePart{dress: dp, topo: topo, mesh: mesh})
		}
		log.Printf("drape on %s: %d by %d grid, %d fine vertices", sim.g.Name, r.Rows, r.Cols, len(r.Fine.Grid))
	}
	s.jump = true
	return nil
}

// drapePose is the bone transforms the drapes follow.
func (v *viewer) drapePose() []mh.Affine {
	if g := v.boneTransforms(); g != nil {
		return g
	}
	return v.solve(v.pose)
}

// placeDrapes sets each drape's targets from the body's pose: its top on
// the garment as posed, the rest skinned from its rest shape; and its
// holds, as loose as the body's state over the last dt seconds says.
func (v *viewer) placeDrapes(dt float64) {
	s := &v.drapes
	if !s.active() {
		return
	}
	xf := v.drapePose()
	s.hold.Loose = s.loose
	if v.rag != nil {
		s.hold.Loose = 1
	}
	if s.jump {
		s.hold.Reset()
	}
	sk := v.model.Skeleton
	root := sk.Bone("root")
	s.hold.Step(dt, xf[root], v.joints[sk.Bones[root].HeadJoint])
	var verts, normals []mh.V3
	var last *clothing.Dressing
	for _, sim := range s.sims {
		if sim.d != last {
			verts = sim.g.FitPosedRelaxed(sim.skin, sim.rel, xf)
			sim.d.Displace(verts)
			normals = sim.d.Normals(verts)
			last = sim.d
		}
		top, _ := sim.rig.Top(verts, normals)
		sim.tg = sim.rig.Targets(sim.rest, xf, top, sim.tg)
		if sim.c == nil {
			sim.x = sim.tg
			continue
		}
		c := sim.c
		for k, p := range sim.tg {
			c.Target[k] = vec3.T(p)
		}
		sim.rig.Normals(c.Target, c.Normal)
		sim.rig.Hold(c, s.hold.Looseness())
		if s.jump {
			for k := range c.X {
				c.X[k], c.V[k] = c.Target[k], vec3.T{}
			}
		}
	}
	if h := s.hair; h != nil {
		c := h.c
		h.rig.Targets(c, xf)
		h.rig.Hold(c, s.hold.Looseness())
		if s.jump {
			for k := range c.X {
				c.X[k], c.V[k] = c.Target[k], vec3.T{}
			}
		}
	}
	if g := s.grown; g != nil {
		// On the latest pose, as the drapes; updateGrown shifts it onto
		// the body drawn.
		s.grownXF = xf
		g.Move(xf)
		g.Simulate(s.hold.Looseness(), s.jump)
	}
	s.jump = false
}

// simulatedDrapes reports whether any worn drape is simulated.
func (v *viewer) simulatedDrapes() bool {
	for _, sim := range v.drapes.sims {
		if sim.c != nil {
			return true
		}
	}
	return false
}

// stepDrapes advances the simulated drapes by dt in fixed steps of the
// ragdoll's.
func (v *viewer) stepDrapes(dt float64) {
	s := &v.drapes
	if !s.active() {
		return
	}
	if (v.rag != nil) != s.ragdoll {
		// Standing up is a jump; falling isn't.
		s.ragdoll = v.rag != nil
		s.jump = s.jump || !s.ragdoll
	}
	if (v.rag != nil && v.rag.paused || v.jig.held) && !s.jump {
		return // held for a capture
	}
	v.placeDrapes(dt)
	s.acc = min(s.acc+dt, 4*ragdollStep)
	for s.acc >= ragdollStep {
		v.stepDrapesOnce()
		s.acc -= ragdollStep
	}
}

// stepDrapesOnce takes one fixed step of the simulated drapes, towards
// the targets placeDrapes set.
func (v *viewer) stepDrapesOnce() {
	s := &v.drapes
	col := v.drapeColliders()
	for _, sim := range s.sims {
		if sim.c == nil {
			continue
		}
		sim.c.Step(ragdollStep, col)
		if len(sim.x) != len(sim.c.X) {
			sim.x = make([]mh.V3, len(sim.c.X))
		}
		for k, p := range sim.c.X {
			sim.x[k] = mh.V3(p)
		}
	}
	if h := s.hair; h != nil {
		h.c.Step(ragdollStep, col)
	}
	if g := s.grown; g != nil && g.Sim != nil && s.rd != nil {
		g.Sim.Step(ragdollStep, v.grownColliders(s.grownXF))
	}
}

// drapeColliders are the body's capsules, posed as it is (animated or
// simulated), spheres round its soft tissue, and the floor.
func (v *viewer) drapeColliders() cloth.Colliders {
	s := &v.drapes
	g := v.drapePose()
	return cloth.Colliders{
		Capsules: figure.BodyColliders(s.rd, s.soft, g),
		Planes:   []physics.Plane{{Normal: vec3.T{0, 1, 0}, Offset: v.ground}},
	}
}

// updateDrapes uploads the drapes' meshes, shown with the garments, and
// the simulated hair's.
func (v *viewer) updateDrapes() error {
	if h, m := v.drapes.hair, v.hair.mesh[0]; h != nil && m != nil {
		// Skinned with the body drawn, which the morph worker made from
		// an earlier pose: with the latest, the scalp would lead the head
		// in a hop and cut into it.
		xf := v.shownXF
		if xf == nil {
			xf = v.drapePose()
		}
		h.verts = h.rig.Place(xf, h.c.X, h.verts)
		if err := v.gpu.UploadVertices(m, v.hair.cur[0].Topology.Pack(h.verts, v.ground)); err != nil {
			return err
		}
		m.Visible = true
	}
	for _, sim := range v.drapes.sims {
		if sim.x == nil {
			continue
		}
		sim.fine = sim.rig.FineVerts(sim.x, sim.rest, sim.fine)
		sim.fineN = sim.rig.FineNormals(sim.fine, sim.fineN)
		vb := figure.DrapeVertices(nil, sim.rig, sim.fine, sim.fineN, v.ground)
		for _, m := range sim.meshes {
			if err := v.gpu.UploadVertices(m, vb); err != nil {
				return err
			}
			m.Visible = v.wear.worn
		}
		for _, p := range sim.parts {
			pts := p.dress.Place(sim.fine, sim.fineN)
			if err := v.gpu.UploadVertices(p.mesh, p.topo.Pack(pts, v.ground)); err != nil {
				return err
			}
			p.mesh.Visible = v.wear.worn
		}
	}
	return nil
}

// holdBody pins the ragdoll as the -hold option says: by the ankles,
// hanging upside down, or by the wrists, lifted till it hangs.
func (v *viewer) holdBody() {
	r := v.rag
	switch v.hold {
	case "ankles":
		for _, side := range []string{"L", "R"} {
			p := r.rd.Part("foot." + side)
			r.holds = append(r.holds, &physics.Joint{
				ParentAnchor: p.Body.WorldPoint(p.Joint.ChildAnchor),
				Child:        p.Body,
				ChildAnchor:  p.Joint.ChildAnchor,
			})
		}
	case "wrists":
		for _, side := range []string{"L", "R"} {
			p := r.rd.Part("hand." + side)
			r.holds = append(r.holds, &physics.Joint{
				ParentAnchor: p.Body.WorldPoint(p.Joint.ChildAnchor),
				Child:        p.Body,
				ChildAnchor:  p.Joint.ChildAnchor,
				Compliance:   2e-4,
			})
		}
	}
	for _, j := range r.holds {
		r.world.AddJoint(j)
	}
}

// moveHolds lifts the wrists' holds, at a brisk pull, to over the
// shoulders and high enough that the body hangs, arms up, with its feet
// wristClear off the floor.
func (v *viewer) moveHolds(dt float64) {
	r := v.rag
	if v.hold != "wrists" {
		return
	}
	r.held += dt
	s := v.model.Skeleton
	for i, side := range []string{"L", "R"} {
		shoulder := v.joints[s.Bones[s.Bone("upperarm01."+side)].HeadJoint]
		wrist := v.joints[s.Bones[s.Bone("wrist."+side)].HeadJoint]
		arm := wrist.Sub(shoulder).Len()
		to := vec3.T{wristApart * shoulder[0], shoulder[1] + arm + wristClear, shoulder[2]}
		j := r.holds[i]
		d := vec3.SubVV(to, j.ParentAnchor)
		if n := d.Norm(); n > wristLift*dt {
			d = vec3.MulVS(d, wristLift*dt/n)
		}
		j.ParentAnchor = vec3.AddVV(j.ParentAnchor, d)
	}
}

// The wrists' holds: lifted at wristLift (m/s) to over the shoulders,
// wristApart of their width apart, and wristClear (m) higher than the
// arms reach up at rest, so the feet hang clear of the floor.
const (
	wristLift  = 0.8
	wristApart = 0.8
	wristClear = 0.12
)

// flipped is a pose turned upside down about the hips and lifted so the
// head is clear of the floor, to hang by the ankles.
func (v *viewer) flipped(g []mh.Affine) []mh.Affine {
	s := v.model.Skeleton
	hip := v.joints[s.Bones[s.Bone("upperleg01.L")].HeadJoint]
	flip := mh.RotateAbout(mh.AxisAngle(mh.V3{0, 0, 1}, math.Pi), hip)
	// Turned about the hips, the top of the head goes to 2 hip - top:
	// lift it to 0.3 m off the floor.
	top := v.ground + v.bodyHeight
	lift := mh.Affine{R: mh.Identity3(), T: mh.V3{0, v.ground + 0.3 - (2*hip[1] - top), 0}}
	out := make([]mh.Affine, len(g))
	for b := range g {
		out[b] = g[b].Then(flip).Then(lift)
	}
	return out
}
