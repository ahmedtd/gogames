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
// ankles or drags it by its wrists.

import (
	"encoding/binary"
	"fmt"
	fr "github.com/ahmedtd/gogames/lib/figurerender"
	"log"
	"math"

	"github.com/ahmedtd/gogames/lib/cloth"
	"github.com/ahmedtd/gogames/lib/clothing"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/gogames/lib/physics"
	"github.com/ahmedtd/gogames/lib/ragdoll"
	"github.com/ahmedtd/gogames/lib/vmath/vec3"
)

const (
	// drapeSoftWeight is the least weight a soft-tissue bone has on the
	// skin its sphere is fitted to.
	drapeSoftWeight = 0.3
	// drapeGluteScale shrinks the buttocks' spheres: fitted whole, they
	// stand out past the skin round the buttocks' sides and push a skirt
	// out there.
	drapeGluteScale = 0.85
	// drapeInner is how far inside its outer face a drape's inner face
	// is drawn, in meters: drapes are seen from inside when they hang.
	drapeInner = 0.0006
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
	topo  *topology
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
	soft []softSphere
	gen  int
	// ragdoll is whether the last step was with a ragdoll; jump puts the
	// drapes on their targets next frame.
	ragdoll, jump bool
	acc           float64
	// hold says how loosely the drapes are held; loose is the View
	// tab's say in it, standing.
	hold  clothing.DrapeHold
	loose float64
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
	if len(s.sims) > 0 && s.gen != v.restGen {
		sk := v.model.Skeleton
		rd, err := ragdoll.New(sk, v.rest, v.joints, v.limits, ragdoll.Options{})
		if err != nil {
			return err
		}
		s.rd, s.soft, s.gen = rd, v.softSpheres(), v.restGen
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
			spec, _ := sim.g.Materials[m].Spec()
			mat := garmentMaterial(&clothing.DressPart{Kind: spec.Name, Color: spec.Color})
			// The panel's UVs aren't body UV: no gathers' folds, no grain
			// laid out for body UV.
			if mat.Grain == fr.GrainGather {
				mat.Grain = fr.GrainPebbles
			}
			mat.GrainStrength = 0
			label := fmt.Sprintf("drape %d of garment %d, material %d", i, sim.garment, m)
			mesh, err := v.gpu.AddMesh(label, 2*len(r.Fine.Grid), drapeIndices(r, m), mat)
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
			topo := uvTopology(faces, faceUVs, dp.UVs)
			label := fmt.Sprintf("drape %d of garment %d, %s", i, sim.garment, dp.Kind)
			mesh, err := v.gpu.AddMesh(label, len(topo.src), topo.indices, garmentMaterial(dp))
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
	return v.model.Skeleton.Solve(v.joints, v.pose)
}

// placeDrapes sets each drape's targets from the body's pose: its top on
// the garment as posed, the rest skinned from its rest shape; and its
// holds, as loose as the body's state over the last dt seconds says.
func (v *viewer) placeDrapes(dt float64) {
	s := &v.drapes
	if len(s.sims) == 0 {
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
	if len(s.sims) == 0 {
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
}

// drapeColliders are the body's capsules, posed as it is (animated or
// simulated), spheres round its soft tissue, and the floor.
func (v *viewer) drapeColliders() cloth.Colliders {
	s := &v.drapes
	g := v.drapePose()
	caps := s.rd.Capsules(g)
	for _, sp := range s.soft {
		p := vec3.T(g[sp.bone].Apply(mh.V3(sp.center)))
		caps = append(caps, physics.Capsule{P0: p, P1: p, Radius: sp.radius})
	}
	return cloth.Colliders{
		Capsules: caps,
		Planes:   []physics.Plane{{Normal: vec3.T{0, 1, 0}, Offset: v.ground}},
	}
}

// updateDrapes uploads the drapes' meshes, shown with the garments.
func (v *viewer) updateDrapes() error {
	for _, sim := range v.drapes.sims {
		if sim.x == nil {
			continue
		}
		sim.fine = sim.rig.FineVerts(sim.x, sim.rest, sim.fine)
		sim.fineN = sim.rig.FineNormals(sim.fine, sim.fineN)
		vb := v.drapeVertices(sim)
		for _, m := range sim.meshes {
			if err := v.gpu.UploadVertices(m, vb); err != nil {
				return err
			}
			m.Visible = v.wear.worn
		}
		for _, p := range sim.parts {
			pts := p.dress.Place(sim.fine, sim.fineN)
			if err := v.gpu.UploadVertices(p.mesh, p.topo.pack(pts, v.ground)); err != nil {
				return err
			}
			p.mesh.Visible = v.wear.worn
		}
	}
	return nil
}

// drapeVertices packs a drape's fine mesh in render coordinates: its
// outer face, then its inner face a little inside, facing in. UVs are
// its panel's, at body UV's scale.
func (v *viewer) drapeVertices(sim *drapeSim) []byte {
	n := len(sim.fine)
	out := make([]byte, 0, 2*n*fr.VertexStride)
	uvs := sim.rig.Fine.UVs
	for side := range 2 {
		for i, p := range sim.fine {
			nn := sim.fineN[i]
			if side == 1 {
				p, nn = p.Sub(nn.Scale(drapeInner)), nn.Scale(-1)
			}
			q := v.renderPos(p)
			for _, x := range []float64{q[0], q[1], q[2], nn[0], nn[1], nn[2], uvs[i][0] * uvPerMeter, -uvs[i][1] * uvPerMeter} {
				out = binary.LittleEndian.AppendUint32(out, math.Float32bits(float32(x)))
			}
		}
	}
	return out
}

// drapeIndices are a drape's triangles in material m: its outer faces,
// then its inner faces wound the other way.
func drapeIndices(r *clothing.DrapeRig, m uint16) []uint32 {
	n := uint32(len(r.Fine.Grid))
	var idx []uint32
	for fi, f := range r.Fine.Faces {
		if r.Fine.Mats[fi] == m {
			idx = append(idx, uint32(f[0]), uint32(f[1]), uint32(f[2]))
		}
	}
	for fi, f := range r.Fine.Faces {
		if r.Fine.Mats[fi] == m {
			idx = append(idx, n+uint32(f[0]), n+uint32(f[2]), n+uint32(f[1]))
		}
	}
	return idx
}

// softSphere is a sphere round the skin a soft-tissue bone moves, at
// rest.
type softSphere struct {
	bone   int
	center vec3.T
	radius float64
}

// softSpheres fits a sphere to each breast and buttock, by least squares
// to the skin the bone moves (its weight at least drapeSoftWeight): that
// skin is a cap of the tissue's round.
func (v *viewer) softSpheres() []softSphere {
	s := v.model.Skeleton
	var out []softSphere
	for _, t := range []struct {
		name  string
		scale float64
	}{{"breast.L", 1}, {"breast.R", 1}, {"glute.L", drapeGluteScale}, {"glute.R", drapeGluteScale}} {
		b := s.Bone(t.name)
		if b < 0 {
			continue
		}
		var pts []vec3.T
		for vi, ws := range s.Weights[:min(len(s.Weights), v.model.BodyVerts)] {
			for _, w := range ws {
				if int(w.Bone) == b && w.Weight >= drapeSoftWeight {
					pts = append(pts, vec3.T(v.rest[vi]))
				}
			}
		}
		if c, r, ok := fitSphere(pts); ok && r < 0.2 {
			out = append(out, softSphere{bone: b, center: c, radius: r * t.scale})
		}
	}
	return out
}

// fitSphere is the least-squares sphere through pts: |p|^2 = 2 c.p + k,
// with r^2 = k + |c|^2.
func fitSphere(pts []vec3.T) (vec3.T, float64, bool) {
	if len(pts) < 4 {
		return vec3.T{}, 0, false
	}
	// Normal equations for x = (cx, cy, cz, k), rows (2p, 1), right side |p|^2.
	var a [4][5]float64
	for _, p := range pts {
		row := [4]float64{2 * p[0], 2 * p[1], 2 * p[2], 1}
		rhs := p.NormSquared()
		for i := range 4 {
			for j := range 4 {
				a[i][j] += row[i] * row[j]
			}
			a[i][4] += row[i] * rhs
		}
	}
	for col := range 4 {
		piv := col
		for r := col + 1; r < 4; r++ {
			if math.Abs(a[r][col]) > math.Abs(a[piv][col]) {
				piv = r
			}
		}
		a[col], a[piv] = a[piv], a[col]
		if math.Abs(a[col][col]) < 1e-15 {
			return vec3.T{}, 0, false
		}
		for r := range 4 {
			if r != col {
				f := a[r][col] / a[col][col]
				for j := col; j < 5; j++ {
					a[r][j] -= f * a[col][j]
				}
			}
		}
	}
	c := vec3.T{a[0][4] / a[0][0], a[1][4] / a[1][1], a[2][4] / a[2][2]}
	r2 := a[3][4]/a[3][3] + c.NormSquared()
	if r2 <= 0 {
		return vec3.T{}, 0, false
	}
	return c, math.Sqrt(r2), true
}

// holdBody pins the ragdoll as the -hold option says: by the ankles,
// hanging upside down, or by the wrists, dragged along the floor.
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

// moveHolds drags the wrists' holds: down to near the floor over the
// first second, then away at a walk.
func (v *viewer) moveHolds(dt float64) {
	r := v.rag
	if v.hold != "wrists" {
		return
	}
	r.held += dt
	for _, j := range r.holds {
		a := j.ParentAnchor
		a[1] = max(v.ground+0.5, a[1]-0.4*dt)
		if r.held > 1 {
			a[2] -= 1.2 * dt
		}
		j.ParentAnchor = a
	}
}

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
