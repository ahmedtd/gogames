package figure

import (
	"fmt"
	"image"
	"maps"
	"math"
	"slices"
	"sync"

	"github.com/ahmedtd/gogames/lib/biomech"
	"github.com/ahmedtd/gogames/lib/cloth"
	"github.com/ahmedtd/gogames/lib/clothing"
	fr "github.com/ahmedtd/gogames/lib/figurerender"
	"github.com/ahmedtd/gogames/lib/hairstyle"
	"github.com/ahmedtd/gogames/lib/jiggle"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/gogames/lib/physics"
	"github.com/ahmedtd/gogames/lib/ragdoll"
	"github.com/ahmedtd/vmath/vec3"
)

const (
	// GarmentLift is how far, per place in equip order, a garment sits
	// out from the skin, so it draws over the skin and over earlier
	// garments.
	GarmentLift = 0.0008
	// DrapeStep is the simulated drapes' fixed time step, in seconds.
	DrapeStep = 1.0 / 60
	// maxDrapeSteps is the most drape steps one Step takes: a longer
	// frame slows the cloth rather than spending longer catching up.
	maxDrapeSteps = 4
)

// Spec says what a figure is.
type Spec struct {
	// Body holds the modifier values, and the skin tone's (SkinSliders).
	Body mh.Values
	// Garments are .garment files, innermost first.
	Garments []string
	// Skin names the skin mesh (Assets.Skin); "" is the assets' default.
	Skin string
	// Hair, Eyebrows and Eyelashes name the hairstyle, eyebrows and
	// eyelashes (Assets.Hair); "" is none. HairColor is their linear
	// colour (HairColor); zero is BrownHair.
	Hair, Eyebrows, Eyelashes string
	HairColor                 [3]float64
	// Style is a grown hairstyle (docs/hairstyles.md), in place of Hair;
	// nil is none.
	Style *hairstyle.Style
}

// Figure is one person, drawn by a renderer: its body shape, skin, eyes
// and outfit. Positions are the world's: Step folds the figure's place
// into the bone transforms.
type Figure struct {
	a    *Assets
	r    *fr.Renderer
	name string
	body mh.Values

	// mech is the body's mechanism, made on first need (motion.go).
	mechOnce sync.Once
	mech     *biomech.Model
	mechErr  error

	// rest is the morphed body at rest (every vertex, helpers and
	// proxies' references included), restSkin the skin mesh's vertices
	// fitted to it, ground the rest body's lowest height and height its
	// stature.
	rest, restSkin []mh.V3
	ground, height float64
	joints         []mh.V3
	limits         mh.Limits

	skin, eyes  *fr.Mesh
	skinS, eyeS *skinned // baked at rest
	// hair are the hairstyle, eyebrows and eyelashes, skinned but for
	// a long style's, which is simulated (hairSim).
	hair    []*fr.Mesh
	hairSim *hairSim
	// style is the grown hairstyle (Spec.Style), or nil.
	style *styled
	// bones are the skeleton's transforms on the GPU, which skin the
	// baked meshes; boneXF the last step's, for Upload.
	bones    *fr.Bones
	boneXF   []fr.BoneTransform
	garments []*garment
	drapes   []*drape

	tissue *jiggle.Sim
	// rd is a ragdoll of the body, for its capsules, and soft the spheres
	// round its soft tissue; drapes collide with both.
	rd   *ragdoll.Ragdoll
	soft []SoftSphere
	// head are the spheres inside the head and neck a grown style
	// collides with (HeadSpheres).
	head []SoftSphere
	hold clothing.DrapeHold
	acc  float64
	jump bool

	// stepped is set once Step has posed the figure, for Upload.
	stepped bool
	xf      []mh.Affine
}

// garment is one worn garment, conformed to the skin and dressed.
type garment struct {
	g     *clothing.Garment
	d     *clothing.Dressing
	rel   *clothing.Relaxation
	parts []*part
	// base is the garment's own vertices, fitted, relaxed, lifted and
	// displaced at rest, for its drapes to hang from; nil without drapes.
	base *skinned
}

// part is one mesh of a garment or drape: a material, or the thread or
// decorations (see clothing.Dress). A garment's parts are baked at rest
// (s); a drape's are placed on the cloth each step.
type part struct {
	dress *clothing.DressPart
	topo  *Topology
	s     *skinned
	mesh  *fr.Mesh
	v     []byte
}

func newPart(r *fr.Renderer, label string, dp *clothing.DressPart) (*part, error) {
	faces := make([][]int32, len(dp.Faces))
	faceUVs := make([][]int32, len(dp.Faces))
	for k := range dp.Faces {
		faces[k], faceUVs[k] = dp.Faces[k][:], dp.FaceUVs[k][:]
	}
	p := &part{dress: dp, topo: UVTopology(faces, faceUVs, dp.UVs)}
	var err error
	if p.mesh, err = r.AddMesh(label, len(p.topo.Src), p.topo.Indices, GarmentMaterial(dp)); err != nil {
		return nil, err
	}
	p.mesh.Visible = false
	return p, nil
}

// hairSim is a long hairstyle simulated on its grid (HairRig); gpu makes
// its mesh from the particles.
type hairSim struct {
	rig  *HairRig
	c    *cloth.Cloth
	mesh *fr.Mesh
	gpu  *gpuHair
}

// drape is one of a garment's skirts or other drapes.
type drape struct {
	g    *garment
	rig  *clothing.DrapeRig
	rest *clothing.DrapeRest
	// c is the simulated cloth, or nil for a skin-bound drape.
	c *cloth.Cloth
	// x are the particles as drawn; tg their targets.
	x, tg []mh.V3
	// meshes draw the fine mesh, one for each of its materials; parts
	// the panel's stitches, trims and decorations on it. gpu makes them
	// from x.
	meshes []*fr.Mesh
	parts  []*part
	gpu    *gpuDrape
}

// New makes a figure from s and adds its meshes to r. It morphs the
// body, bakes and paints its skin, conforms and dresses the garments and
// hangs their drapes at rest: it takes a while. name labels the meshes.
func New(r *fr.Renderer, a *Assets, name string, s Spec) (_ *Figure, err error) {
	f := &Figure{a: a, r: r, name: name, body: maps.Clone(s.Body), jump: true}
	defer func() {
		if err != nil {
			f.Remove()
		}
	}()
	for id := range s.Body {
		if _, ok := a.Mods.Get(id); !ok && id != biomech.StrengthSlider.ID && !slices.ContainsFunc(SkinSliders, func(m mh.Modifier) bool { return m.ID == id }) {
			return nil, fmt.Errorf("%s: no modifier %q", name, id)
		}
	}
	m := a.Model
	f.rest, err = m.Morph(a.Mods.Targets(s.Body))
	if err != nil {
		return nil, err
	}
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, p := range f.rest[:m.BodyVerts] {
		lo, hi = min(lo, p[1]), max(hi, p[1])
	}
	f.ground, f.height = lo, hi-lo
	sk := m.Skeleton
	f.joints = sk.JointPositions(f.rest)
	f.limits = sk.Limits(f.joints)
	if f.bones, err = r.AddBones(len(sk.Bones)); err != nil {
		return nil, err
	}
	skin, err := a.Skin(s.Skin)
	if err != nil {
		return nil, err
	}
	f.restSkin = f.rest[:m.BodyVerts]
	if skin.Proxy != nil {
		f.restSkin = skin.Proxy.Fit(f.rest)
		f.skinS = newSkinned(skin.topo, f.restSkin, nil, f.proxyInfluences(skin.Proxy))
	} else {
		inf := make([][]mh.Influence, m.BodyVerts)
		for k := range inf {
			inf[k] = blend(sk.Weights[k:k+1], []float64{1}, f.root())
		}
		f.skinS = newSkinned(skin.topo, f.restSkin, nil, inf)
	}
	if a.Eyes != nil {
		f.eyeS = newSkinned(a.eyeTopo, a.Eyes.Fit(f.rest), nil, f.proxyInfluences(a.Eyes))
	}

	var patterns []*clothing.Pattern
	covered := make([]bool, len(skin.Surface.Tris))
	for i, path := range s.Garments {
		p, err := a.Pattern(path)
		if err != nil {
			return nil, err
		}
		patterns = append(patterns, p)
		cg, err := clothing.Conform(p, skin.Surface)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		g := &garment{g: cg, d: cg.Dress()}
		if cg.Relaxes() {
			g.rel = cg.Relax(f.restSkin)
		}
		for ti, c := range cg.Covered {
			covered[ti] = covered[ti] || c
		}
		// At rest: fitted, relaxed, lifted over the garments under it,
		// and puffed out by its gathers.
		verts := cg.FitRelaxed(f.restSkin, g.rel)
		cg.Lift(verts, GarmentLift*float64(i+1))
		g.d.Displace(verts)
		normals := g.d.Normals(verts)
		inf := make([][]mh.Influence, len(verts))
		for k := range verts {
			inf[k] = blend(cg.Influences[k:k+1], []float64{1}, f.root())
		}
		if len(g.d.Drapes) > 0 {
			g.base = newSkinned(nil, verts, normals, inf)
		}
		for k := range g.d.Parts {
			label := fmt.Sprintf("%s: garment %d %s", name, i, g.d.Parts[k].Kind)
			pt, err := newPart(r, label, &g.d.Parts[k])
			if err != nil {
				return nil, err
			}
			pt.bake(verts, normals, inf, f.root())
			if err := f.attach(pt.mesh, pt.s); err != nil {
				return nil, err
			}
			g.parts = append(g.parts, pt)
		}
		f.garments = append(f.garments, g)
		if err := f.addDrapes(g, i); err != nil {
			return nil, err
		}
	}

	var base *image.RGBA
	if a.Layers != nil {
		base = Bake(a.Layers, ToneOf(a.Mods, s.Body))
	} else {
		base = SolidSkin(solidSize, SkinMaterial.Tint)
	}
	if s.Style != nil {
		base = TintScalp(base, s.Style)
	}
	painted := Paint(base, patterns)
	mat := SkinMaterial
	mat.Tint, mat.Texture = [4]float32{1, 1, 1, 1}, painted.Albedo
	if painted.Any {
		mat.Surface = painted.SurfaceMips[0]
	}
	idx := skin.topo.Indices
	if len(covered)*3 != len(idx) {
		return nil, fmt.Errorf("skin %s: %d triangles drawn, %d in its surface", skin.Name, len(idx)/3, len(covered))
	}
	var kept []uint32
	for ti, c := range covered {
		if !c {
			kept = append(kept, idx[3*ti:3*ti+3]...)
		}
	}
	if f.skin, err = r.AddMesh(name+": skin", len(skin.topo.Src), kept, mat); err != nil {
		return nil, err
	}
	f.skin.Visible = false
	if err := f.attach(f.skin, f.skinS); err != nil {
		return nil, err
	}
	if a.Eyes != nil {
		mat := EyeMaterial
		mat.Texture = a.EyeTexture
		if f.eyes, err = r.AddMesh(name+": eyes", len(a.eyeTopo.Src), a.eyeTopo.Indices, mat); err != nil {
			return nil, err
		}
		f.eyes.Visible = false
		if err := f.attach(f.eyes, f.eyeS); err != nil {
			return nil, err
		}
	}

	// The drapes and long hair collide with the body.
	if len(f.drapes) > 0 || s.Hair != "" || s.Style != nil {
		if f.rd, err = ragdoll.New(sk, f.rest[:m.BodyVerts], f.joints, f.limits, ragdoll.Options{}); err != nil {
			return nil, err
		}
		f.soft = SoftSpheres(m, f.rest)
	}
	if s.Style != nil {
		f.head = HeadSpheres(m, f.rest)
	}
	if err := f.addHair(s); err != nil {
		return nil, err
	}
	f.tissue = jiggle.New(sk, f.joints, jiggle.Bones(sk, a.Mods.Macro(s.Body)))
	return f, nil
}

// addHair adds s's hairstyle, eyebrows and eyelashes, skinned with the
// body.
func (f *Figure) addHair(s Spec) error {
	if s.Style != nil {
		if s.Hair != "" {
			return fmt.Errorf("both a hairstyle (%s) and a grown style (%s)", s.Hair, s.Style.Name)
		}
		skin, err := f.a.Skin(s.Skin)
		if err != nil {
			return err
		}
		if err := f.addStyle(s.Style, skin.Proxy); err != nil {
			return err
		}
	}
	color := s.HairColor
	if color == ([3]float64{}) {
		color = BrownHair
	}
	for _, h := range []struct{ kind, name string }{{mh.Hair, s.Hair}, {mh.Eyebrows, s.Eyebrows}, {mh.Eyelashes, s.Eyelashes}} {
		if h.name == "" {
			continue
		}
		ha, err := f.a.Hair(h.kind, h.name)
		if err != nil {
			return err
		}
		mesh, err := f.r.AddMesh(f.name+": "+h.kind, len(ha.Topology.Src), ha.Topology.Indices, ha.Material(color))
		if err != nil {
			return err
		}
		mesh.Visible = false
		f.hair = append(f.hair, mesh)
		if h.kind != mh.Hair {
			// Eyebrows and eyelashes aren't simulated.
		} else if rig := NewHairRig(ha, f.rest, f.joints, f.a.Model.Skeleton, f.colliders(f.restPose()).Capsules); rig != nil {
			hs := &hairSim{rig: rig, c: rig.NewCloth(), mesh: mesh}
			var err error
			if hs.gpu, err = newGPUHair(f.r, rig, ha.Topology, mesh, len(f.a.Model.Skeleton.Bones)); err != nil {
				return err
			}
			f.hairSim = hs
			continue
		}
		if err := f.attach(mesh, newSkinned(ha.Topology, ha.Proxy.Fit(f.rest), nil, f.proxyInfluences(ha.Proxy))); err != nil {
			return err
		}
	}
	return nil
}

// addDrapes hangs garment g's drapes at rest and adds their meshes.
func (f *Figure) addDrapes(g *garment, gi int) error {
	if len(g.d.Drapes) == 0 {
		return nil
	}
	rests := g.d.RestDrapes(f.restSkin, g.rel)
	for ri := range g.d.Drapes {
		d := &drape{g: g, rig: &g.d.Drapes[ri], rest: rests[ri]}
		r := d.rig
		if r.Settings.Simulated {
			d.c = r.NewCloth(d.rest.X)
		}
		mats := map[uint16]bool{}
		for _, m := range r.Fine.Mats {
			mats[m] = true
		}
		for _, m := range slices.Sorted(maps.Keys(mats)) {
			label := fmt.Sprintf("%s: drape %d of garment %d, material %d", f.name, ri, gi, m)
			mesh, err := f.r.AddMesh(label, 2*len(r.Fine.Grid), DrapeIndices(r, m), DrapeMaterial(g.g, m))
			if err != nil {
				return err
			}
			mesh.Visible = false
			d.meshes = append(d.meshes, mesh)
		}
		for pi := range r.Parts {
			label := fmt.Sprintf("%s: drape %d of garment %d, %s", f.name, ri, gi, r.Parts[pi].Kind)
			pt, err := newPart(f.r, label, &r.Parts[pi])
			if err != nil {
				return err
			}
			d.parts = append(d.parts, pt)
		}
		var err error
		if d.gpu, err = newGPUDrape(f.r, d); err != nil {
			return err
		}
		f.drapes = append(f.drapes, d)
	}
	return nil
}

// attach makes mesh m, baked as s, follow the figure's bones.
func (f *Figure) attach(m *fr.Mesh, s *skinned) error {
	return f.r.SetSkin(m, f.bones, s.restVertices(), s.gpuInfluences())
}

// restPose is the bone transforms of the rest pose, in the model's frame.
func (f *Figure) restPose() []mh.Affine {
	xf := make([]mh.Affine, len(f.a.Model.Skeleton.Bones))
	for i := range xf {
		xf[i] = mh.Affine{R: mh.Identity3()}
	}
	return xf
}

// root is the root bone, for vertices no bone moves.
func (f *Figure) root() int { return max(f.a.Model.Skeleton.Bone("root"), 0) }

// proxyInfluences are a proxy's vertices' bone influences: the blend of
// its reference vertices' (as mh.Proxy.FitPosed skins them).
func (f *Figure) proxyInfluences(p *mh.Proxy) [][]mh.Influence {
	return proxyInfluences(f.a.Model.Skeleton, p, f.root())
}

// bake places the part on the garment's rest vertices verts (with
// normals and influences inf): each point gets its rest place and the
// blend of the influences of the vertices it is placed on.
func (p *part) bake(verts, normals []mh.V3, inf [][]mh.Influence, root int) {
	pos := p.dress.Place(verts, normals)
	pinf := make([][]mh.Influence, len(pos))
	for i, q := range p.dress.Points {
		var lists [][]mh.Influence
		var ws []float64
		for k, v := range q.V {
			if q.W[k] != 0 {
				lists, ws = append(lists, inf[v]), append(ws, q.W[k])
			}
		}
		for k, v := range q.V2 {
			if q.W2[k] != 0 {
				lists, ws = append(lists, inf[v]), append(ws, q.W2[k])
			}
		}
		pinf[i] = blend(lists, ws, root)
	}
	p.s = newSkinned(p.topo, pos, nil, pinf)
}

// Skeleton is the figure's skeleton (every figure's is the model's).
func (f *Figure) Skeleton() *mh.Skeleton { return f.a.Model.Skeleton }

// Joints are the rest pose's joint positions, in the model's frame.
func (f *Figure) Joints() []mh.V3 { return f.joints }

// Limits are the joints' limits, for posing.
func (f *Figure) Limits() mh.Limits { return f.limits }

// Ground is the height of the rest feet's soles in the model's frame:
// what Step puts on the floor.
func (f *Figure) Ground() float64 { return f.ground }

// Height is the figure's stature, in meters.
func (f *Figure) Height() float64 { return f.height }

// Solve is the bone transforms of pose, for Step.
func (f *Figure) Solve(pose mh.Pose) []mh.Affine {
	return f.Skeleton().Solve(f.joints, pose)
}

// Pose is the bone transforms of a preset pose, for Step.
func (f *Figure) Pose(p PoseSpec) ([]mh.Affine, error) {
	pose, err := BuildPose(f.Skeleton(), f.limits, p)
	if err != nil {
		return nil, err
	}
	return f.Solve(pose), nil
}

// Teleport says the next Step's place is a jump, not a move: the soft
// tissue and the drapes start there at rest.
func (f *Figure) Teleport() { f.jump = true }

// Step poses the figure for a frame dt seconds after the last: g are the
// bone transforms (Solve, Pose, or a ragdoll's) in the model's frame,
// and place puts the figure's own frame, its feet on y = 0 and facing +z,
// in the world. The soft tissue swings after the motion, and the drapes
// are stepped against the body and the floor (the world's y = 0). Step
// touches only the figure: figures can step on their own goroutines. Its
// vertices reach the renderer at Upload.
func (f *Figure) Step(dt float64, g []mh.Affine, place mh.Affine) {
	// Into the world: down onto the ground, then to the place.
	toWorld := mh.Affine{R: mh.Identity3(), T: mh.V3{0, -f.ground, 0}}.Then(place)
	xf := make([]mh.Affine, len(g))
	for i := range g {
		xf[i] = g[i].Then(toWorld)
	}
	if f.jump {
		f.tissue.Reset()
		f.hold.Reset()
	}
	f.tissue.Step(xf, min(dt, 0.05))
	f.xf = xf

	// The baked meshes are skinned on the GPU, by these.
	f.boneXF = slices.Grow(f.boneXF[:0], len(xf))
	for _, t := range xf {
		f.boneXF = append(f.boneXF, fr.BoneTransform{
			float32(t.R[0]), float32(t.R[1]), float32(t.R[2]), float32(t.T[0]),
			float32(t.R[3]), float32(t.R[4]), float32(t.R[5]), float32(t.T[1]),
			float32(t.R[6]), float32(t.R[7]), float32(t.R[8]), float32(t.T[2]),
		})
	}
	if h := f.style; h != nil {
		h.s.Move(xf) // the simulation's targets
	}
	f.stepDrapes(dt, xf)
	if h := f.style; h != nil {
		h.gpu.pack(h.s)
	}
	f.jump = false
	f.stepped = true
}

// stepDrapes sets the drapes' and the hair's targets from the posed
// garments and body (a grown style's from its last Move), steps the
// simulated ones, and packs their meshes.
func (f *Figure) stepDrapes(dt float64, xf []mh.Affine) {
	hs, st := f.hairSim, f.style
	if len(f.drapes) == 0 && hs == nil && st == nil {
		return
	}
	sk := f.a.Model.Skeleton
	root := sk.Bone("root")
	f.hold.Step(dt, xf[root], f.joints[sk.Bones[root].HeadJoint])
	for _, g := range f.garments {
		if g.base != nil {
			g.base.pose(xf)
		}
	}
	for _, d := range f.drapes {
		top, _ := d.rig.Top(d.g.base.posed, d.g.base.posedN)
		d.tg = d.rig.Targets(d.rest, xf, top, d.tg)
		if d.c == nil {
			d.x = d.tg
			continue
		}
		c := d.c
		for k, p := range d.tg {
			c.Target[k] = vec3.T(p)
		}
		d.rig.Normals(c.Target, c.Normal)
		d.rig.Hold(c, f.hold.Looseness())
		if f.jump {
			for k := range c.X {
				c.X[k], c.V[k] = c.Target[k], vec3.T{}
			}
		}
	}
	if hs != nil {
		c := hs.c
		hs.rig.Targets(c, xf)
		hs.rig.Hold(c, f.hold.Looseness())
		if f.jump {
			for k := range c.X {
				c.X[k], c.V[k] = c.Target[k], vec3.T{}
			}
		}
	}
	if st != nil {
		st.s.Simulate(f.hold.Looseness(), f.jump)
	}
	f.acc = min(f.acc+dt, maxDrapeSteps*DrapeStep)
	if f.jump {
		f.acc = max(f.acc, DrapeStep)
	}
	var col cloth.Colliders
	for f.acc >= DrapeStep {
		if col.Capsules == nil {
			col = f.colliders(xf)
		}
		for _, d := range f.drapes {
			if d.c != nil {
				d.c.Step(DrapeStep, col)
			}
		}
		if hs != nil {
			hs.c.Step(DrapeStep, col)
		}
		if st != nil {
			st.s.Sim.Step(DrapeStep, st.s.Collide(HairColliders(f.rd, f.soft, f.head, xf, col.Planes)))
		}
		f.acc -= DrapeStep
	}
	if st != nil {
		st.s.Simulated()
	}
	if hs != nil {
		hs.gpu.pack(hs.rig, xf, f.boneXF, hs.c.X)
	}
	for _, d := range f.drapes {
		if d.c != nil {
			if len(d.x) != len(d.c.X) {
				d.x = make([]mh.V3, len(d.c.X))
			}
			for k, p := range d.c.X {
				d.x[k] = mh.V3(p)
			}
		}
	}
}

// colliders are the body's capsules, posed by xf, spheres round its soft
// tissue, and the floor.
func (f *Figure) colliders(xf []mh.Affine) cloth.Colliders {
	return cloth.Colliders{
		Capsules: BodyColliders(f.rd, f.soft, xf),
		Planes:   []physics.Plane{{Normal: vec3.T{0, 1, 0}, Offset: 0}},
	}
}

// BoneTransforms are the last Step's bone transforms in the world, with
// the soft tissue's swing: for attaching things to the figure.
func (f *Figure) BoneTransforms() []mh.Affine { return f.xf }

// Upload sends the last Step's bone transforms and drape particles to
// the renderer, which makes the meshes from them at the next Draw, and
// shows the meshes. Call it on the renderer's goroutine.
func (f *Figure) Upload() error {
	if !f.stepped {
		return nil
	}
	if err := f.r.SetBones(f.bones, f.boneXF); err != nil {
		return err
	}
	f.skin.Visible = true
	if f.eyes != nil {
		f.eyes.Visible = true
	}
	for _, m := range f.hair {
		m.Visible = true
	}
	if hs := f.hairSim; hs != nil {
		if err := hs.gpu.write(f.r); err != nil {
			return err
		}
	}
	if h := f.style; h != nil {
		if err := h.gpu.write(f.r); err != nil {
			return err
		}
		for _, m := range h.meshes {
			m.Visible = true
		}
	}
	for _, g := range f.garments {
		for _, p := range g.parts {
			p.mesh.Visible = true
		}
	}
	for _, d := range f.drapes {
		if err := d.gpu.write(f.r, d.rig, d.x); err != nil {
			return err
		}
		for _, m := range d.meshes {
			m.Visible = true
		}
		for _, p := range d.parts {
			p.mesh.Visible = true
		}
	}
	return nil
}

// Remove takes the figure's meshes out of the renderer.
func (f *Figure) Remove() {
	rm := func(m *fr.Mesh) {
		if m != nil {
			f.r.RemoveMesh(m)
		}
	}
	rm(f.skin)
	rm(f.eyes)
	for _, m := range f.hair {
		rm(m)
	}
	for _, g := range f.garments {
		for _, p := range g.parts {
			rm(p.mesh)
		}
	}
	if hs := f.hairSim; hs != nil && hs.gpu != nil {
		f.r.RemoveDeformer(hs.gpu.d)
	}
	if h := f.style; h != nil {
		for _, m := range h.meshes {
			rm(m)
		}
		if h.gpu != nil {
			f.r.RemoveDeformer(h.gpu.d)
		}
	}
	for _, d := range f.drapes {
		for _, m := range d.meshes {
			rm(m)
		}
		for _, p := range d.parts {
			rm(p.mesh)
		}
		if d.gpu != nil {
			f.r.RemoveDeformer(d.gpu.d)
		}
	}
	if f.bones != nil {
		f.r.RemoveBones(f.bones)
	}
	f.skin, f.eyes, f.hair, f.hairSim, f.style, f.garments, f.drapes, f.bones = nil, nil, nil, nil, nil, nil, nil, nil
}
