package main

// The ragdoll: G drops the body from its current pose as a ragdoll onto
// a floor; drag a part with the left button to pull it about. With the
// bones shown, the ragdoll's capsules are drawn instead.

import (
	"encoding/binary"
	fr "github.com/ahmedtd/gogames/lib/figurerender"
	"image"
	"image/color"
	"math"

	"github.com/gogpu/gogpu/input"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/gogames/lib/physics"
	"github.com/ahmedtd/gogames/lib/ragdoll"
	"github.com/ahmedtd/gogames/lib/vmath/vec3"
)

const ragdollStep = 1.0 / 60

type ragdollState struct {
	rd    *ragdoll.Ragdoll
	world *physics.World
	acc   float64
	// xf are the bone transforms of the latest step.
	xf []mh.Affine
	// grab pulls a part toward the pointer; grabPlane is where the drag
	// plane passes (render coordinates).
	grab      *physics.Joint
	grabPlane v3
	paused    bool
	// holds pin the body for -hold; held is how long they have.
	holds []*physics.Joint
	held  float64
}

// startRagdoll drops the body as a ragdoll from its current pose, with a
// shove backwards so a standing body falls.
func (v *viewer) startRagdoll() error {
	if v.rest == nil || v.joints == nil {
		return nil
	}
	s := v.model.Skeleton
	rd, err := ragdoll.New(s, v.rest, v.joints, v.limits, ragdoll.Options{})
	if err != nil {
		return err
	}
	w := physics.NewWorld()
	w.Planes = []physics.Plane{{Normal: vec3.T{0, 1, 0}, Offset: v.ground}}
	g := v.solve(v.pose)
	if v.hold == "ankles" {
		g = v.flipped(g)
	}
	rd.Spawn(w, g)
	if v.hold != "ankles" {
		rd.Part("chest").Body.Vel = vec3.T{0, 0, -1.2}
	}
	v.rag = &ragdollState{rd: rd, world: w, xf: rd.Transforms()}
	v.holdBody()
	if v.hold == "ankles" {
		v.drapes.ragdoll, v.drapes.jump = true, true // turned over: a jump
	}
	v.jig.hop = -1
	v.grab, v.selected = nil, -1
	v.floorMesh.Visible = true
	v.requestMorph()
	return nil
}

func (v *viewer) stopRagdoll() {
	v.rag = nil
	if v.jig.sim != nil {
		v.jig.sim.Reset() // standing up is a jump, not a motion
	}
	v.floorMesh.Visible = false
	v.requestMorph()
}

// stepRagdoll advances the simulation by dt in fixed steps.
func (v *viewer) stepRagdoll(dt float64) {
	r := v.rag
	if r == nil || r.paused {
		return
	}
	r.acc = min(r.acc+dt, 4*ragdollStep)
	stepped := false
	for r.acc >= ragdollStep {
		v.moveHolds(ragdollStep)
		r.world.Step(ragdollStep)
		r.acc -= ragdollStep
		stepped = true
	}
	if stepped {
		r.xf = r.rd.Transforms()
		v.requestMorph()
	}
}

// simulateRagdoll runs the ragdoll for secs seconds at once and pauses it:
// for captures.
func (v *viewer) simulateRagdoll(secs float64) {
	r := v.rag
	for range int(math.Round(secs / ragdollStep)) {
		v.moveHolds(ragdollStep)
		r.world.Step(ragdollStep)
		r.xf = r.rd.Transforms()
		v.stepJiggle(ragdollStep)
		if len(v.drapes.sims) > 0 {
			v.drapes.ragdoll = true
			v.placeDrapes(ragdollStep)
			v.stepDrapesOnce()
		}
	}
	r.paused = true
	v.requestMorph()
}

// boneTransforms are the bone transforms to skin with: the latest with
// the soft tissue's swing, else the ragdoll's, or nil for the pose alone.
func (v *viewer) boneTransforms() []mh.Affine {
	if v.jig.xf != nil {
		return v.jig.xf
	}
	if v.rag != nil {
		return v.rag.xf
	}
	if v.place != (mh.V3{}) {
		return v.solve(v.pose)
	}
	return nil
}

// handleRagdollInput grabs and drags parts. It reports whether it used
// the pointer.
func (v *viewer) handleRagdollInput(ms *input.MouseState, x, y float64, vp fr.Viewport) bool {
	r := v.rag
	if r.grab != nil {
		if !ms.Pressed(input.MouseButtonLeft) {
			r.world.RemoveJoint(r.grab)
			r.grab = nil
			return true
		}
		if hit, ok := v.dragPoint(x, y, vp, r.grabPlane); ok {
			r.grab.ParentAnchor = vec3.T(v.restPos(hit))
		}
		return true
	}
	if !ms.JustPressed(input.MouseButtonLeft) {
		return false
	}
	eye, dir := v.cam.ray(x, y, vp)
	hit, ok := r.world.RayCast(vec3.T(v.restPos(eye)), vec3.T(dir), 100)
	if !ok {
		return false
	}
	// A spring to the pointer: stiff enough to lift the body by a hand.
	r.grab = &physics.Joint{
		ParentAnchor: hit.Point,
		Child:        hit.Body,
		ChildAnchor:  hit.Body.LocalPoint(hit.Point),
		Compliance:   2e-4,
	}
	r.world.AddJoint(r.grab)
	r.grabPlane = v.renderPos(mh.V3(hit.Point))
	r.paused = false
	return true
}

// Capsule meshes: a lat-long sphere split at the equator, the halves
// centered on the capsule's ends.
const (
	capsuleSegs  = 12
	capsuleRings = 4 // per hemisphere
	// capsuleVerts is the GPU vertex count of one capsule.
	capsuleVerts = 6 * capsuleSegs * (2*capsuleRings + 1)
)

func capsuleMesh(out []byte, p0, p1 v3, radius float64) []byte {
	d := p1.sub(p0)
	dir := v3{0, 1, 0}
	if l := math.Sqrt(d.dot(d)); l > 1e-9 {
		dir = d.scale(1 / l)
	}
	ref := v3{0, 0, 1}
	if math.Abs(dir[2]) > 0.9 {
		ref = v3{1, 0, 0}
	}
	u := dir.cross(ref).norm()
	w := dir.cross(u)
	// rings[k] is a latitude: its center and its height angle.
	type ring struct {
		c   v3
		lat float64
	}
	var rings []ring
	for k := 0; k <= capsuleRings; k++ {
		rings = append(rings, ring{p0, -math.Pi/2 + math.Pi/2*float64(k)/capsuleRings})
	}
	for k := 0; k <= capsuleRings; k++ {
		rings = append(rings, ring{p1, math.Pi / 2 * float64(k) / capsuleRings})
	}
	vert := func(r ring, i int) (p, n v3) {
		a := 2 * math.Pi * float64(i) / capsuleSegs
		cl := math.Cos(r.lat)
		n = u.scale(cl * math.Cos(a)).add(w.scale(cl * math.Sin(a))).add(dir.scale(math.Sin(r.lat)))
		return r.c.add(n.scale(radius)), n
	}
	put := func(p, n v3) {
		for _, x := range []float64{p[0], p[1], p[2], n[0], n[1], n[2], 0, 0} {
			out = binary.LittleEndian.AppendUint32(out, math.Float32bits(float32(x)))
		}
	}
	for k := 0; k+1 < len(rings); k++ {
		for i := range capsuleSegs {
			a, an := vert(rings[k], i)
			b, bn := vert(rings[k], i+1)
			c, cn := vert(rings[k+1], i+1)
			e, en := vert(rings[k+1], i)
			put(a, an)
			put(c, cn)
			put(b, bn)
			put(a, an)
			put(e, en)
			put(c, cn)
		}
	}
	return out
}

// ragdollCapsules packs the ragdoll's capsules in render coordinates.
func (v *viewer) ragdollCapsules() []byte {
	var out []byte
	for _, p := range v.rag.rd.Parts {
		c := p.Body.WorldCapsule()
		out = capsuleMesh(out, v.renderPos(mh.V3(c.P0)), v.renderPos(mh.V3(c.P1)), c.Radius)
	}
	return out
}

// floorSize is the floor's width, in meters, and floorChecks its checks
// per side.
const (
	floorSize   = 8.0
	floorChecks = 16
)

// floorTexture is a faint checkerboard.
func floorTexture() *image.RGBA {
	const n = 512
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	for y := range n {
		for x := range n {
			c := color.RGBA{86, 90, 96, 255}
			if (x*floorChecks/n+y*floorChecks/n)%2 == 0 {
				c = color.RGBA{112, 116, 122, 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

// floorVertices is the floor quad at height 0, centered under the body.
func floorVertices() ([]byte, []uint32) {
	var out []byte
	put := func(x, z, s, t float64) {
		for _, f := range []float64{x, 0, z, 0, 1, 0, s, t} {
			out = binary.LittleEndian.AppendUint32(out, math.Float32bits(float32(f)))
		}
	}
	h := floorSize / 2
	put(-h, -h, 0, 0)
	put(h, -h, 1, 0)
	put(h, h, 1, 1)
	put(-h, h, 0, 1)
	return out, []uint32{0, 2, 1, 0, 3, 2}
}
