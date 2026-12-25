package main

// The skirt prototype: S puts a plain cone skirt round the hips, simulated
// by lib/cloth against the body's ragdoll capsules and the floor. Standing,
// it is held near a cone that rides the pelvis; as a ragdoll it is free.
// -hold ankles or -hold wrists, with -ragdoll, hangs the body by its ankles
// or drags it by its wrists.

import (
	"encoding/binary"
	"math"

	"github.com/ahmedtd/gogames/lib/cloth"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/gogames/lib/physics"
	"github.com/ahmedtd/gogames/lib/ragdoll"
	"github.com/ahmedtd/gogames/lib/vmath/vec3"
)

// The skirt's grid, and its shape at rest.
const (
	skirtCols = 24
	skirtRows = 9 // the waistband and 8 below
	// skirtWaist is the waistband's height above the hip joints;
	// skirtLength how far the skirt runs down from it, and skirtFlare how
	// much wider the hem is than the waist.
	skirtWaist  = 0.08
	skirtLength = 0.5
	skirtFlare  = 0.12
	// skirtHold is how far the hem may stray from the skirt's rest shape
	// while the body is animated, and skirtDrive how fast it is pulled
	// back (per second).
	skirtHold  = 0.1
	skirtDrive = 3
	// skirtSoftWeight is the least weight a soft-tissue bone has on the
	// skin its sphere is fitted to.
	skirtSoftWeight = 0.3
	// skirtGluteScale shrinks the buttocks' spheres: fitted whole, they
	// stand out past the skin round the buttocks' sides and push the
	// skirt out there.
	skirtGluteScale = 0.85
)

// skirtSpec is the skirt's cloth: the default light cotton. Its particles
// stay 3 cm: smaller, the cloth follows the body's capsules closely enough
// to show where they fall short of the skin.
var skirtSpec = func() cloth.GridSpec {
	s := cloth.DefaultGrid
	s.Radius = 0.03
	return s
}()

var skirtMaterial = material{tint: [4]float32{0.45, 0.02, 0.025, 1}, wrap: 0.3, spec: 0.05, shininess: 10}

type skirtState struct {
	c      *cloth.Cloth
	rd     *ragdoll.Ragdoll // for the animated body's capsules
	gen    int              // the rest skin it was built for
	pelvis int              // the bone it rides
	// soft are spheres round the breasts and buttocks, which the
	// ragdoll's capsules leave out: each rides its bone.
	soft []softSphere
	// rest and restN are the particles' rest shape and normals.
	rest, restN []vec3.T
	ragdoll     bool // simulated with a ragdoll last step
	acc         float64
}

// toggleSkirt puts the skirt on or takes it off (S).
func (v *viewer) toggleSkirt() {
	if v.skirtOn {
		v.skirt, v.skirtOn = nil, false
		v.skirtMesh.visible = false
		return
	}
	v.skirtOn = true
	v.buildSkirt()
}

// buildSkirt makes the skirt for the current body, if there is one.
func (v *viewer) buildSkirt() {
	if v.rest == nil || v.joints == nil {
		return
	}
	s := v.model.Skeleton
	rd, err := ragdoll.New(s, v.rest, v.joints, v.limits, ragdoll.Options{})
	if err != nil {
		return
	}
	hipL := v.joints[s.Bones[s.Bone("upperleg01.L")].HeadJoint]
	hipR := v.joints[s.Bones[s.Bone("upperleg01.R")].HeadJoint]
	center := hipL.Add(hipR).Scale(0.5)
	waist := center[1] + skirtWaist
	// The body's reach from the center at a height, in each column's
	// direction: the farthest skin within the column's angle, ignoring
	// what is past 0.3 m (the arms).
	reach := func(y float64, j int) float64 {
		a := 2 * math.Pi * float64(j) / skirtCols
		best := 0.0
		for _, p := range v.rest[:v.model.BodyVerts] {
			if math.Abs(p[1]-y) > 0.015 {
				continue
			}
			dx, dz := p[0]-center[0], -(p[2] - center[2])
			r := math.Hypot(dx, dz)
			if r > 0.3 {
				continue
			}
			da := math.Abs(math.Remainder(math.Atan2(dz, dx)-a, 2*math.Pi))
			if da < math.Pi/skirtCols {
				best = max(best, r)
			}
		}
		return best
	}
	spec := skirtSpec
	rows := make([][]vec3.T, skirtRows)
	top := make([]float64, skirtCols)
	for j := range skirtCols {
		top[j] = reach(waist, j) + 0.005
	}
	for i := range skirtRows {
		f := float64(i) / (skirtRows - 1)
		y := waist - skirtLength*f
		rows[i] = make([]vec3.T, skirtCols)
		for j := range skirtCols {
			r := top[j] + skirtFlare*f
			if i > 0 {
				r = max(r, reach(y, j)+spec.Radius+0.01)
			}
			a := 2 * math.Pi * float64(j) / skirtCols
			rows[i][j] = vec3.T{center[0] + r*math.Cos(a), y, center[2] - r*math.Sin(a)}
		}
	}
	c := cloth.Grid(rows, true, spec)
	k := &skirtState{c: c, rd: rd, gen: v.restGen, pelvis: rd.Part("pelvis").Root}
	k.soft = v.softSpheres()
	k.rest = append([]vec3.T(nil), c.X...)
	k.restN = append([]vec3.T(nil), c.Normal...)
	v.skirt = k
	k.ragdoll = v.rag != nil
	v.placeSkirt(true)
	// Settle it under gravity.
	for range 60 {
		v.stepSkirtOnce()
	}
	v.skirtMesh.visible = true
}

// skirtPose is the bone transforms the skirt follows.
func (v *viewer) skirtPose() []mh.Affine {
	if g := v.boneTransforms(); g != nil {
		return g
	}
	return v.model.Skeleton.Solve(v.joints, v.pose)
}

// placeSkirt sets the skirt's targets and holds from the body's pose; jump
// puts the particles on the targets, at rest.
func (v *viewer) placeSkirt(jump bool) {
	k := v.skirt
	c := k.c
	g := v.skirtPose()
	t := g[k.pelvis]
	free := v.rag != nil
	for i := range c.X {
		c.Target[i] = vec3.T(t.Apply(mh.V3(k.rest[i])))
		c.Normal[i] = vec3.T(t.R.MulV(mh.V3(k.restN[i])))
		f := float64(i/skirtCols) / (skirtRows - 1)
		if free {
			c.MaxDist[i], c.Drive[i] = math.Inf(1), 0
		} else {
			c.MaxDist[i], c.Drive[i] = skirtHold*f, skirtDrive
		}
		if jump {
			c.X[i], c.V[i] = c.Target[i], vec3.T{}
		}
	}
}

// skirtColliders are the body's capsules, posed as it is (animated or
// simulated), and the floor.
func (v *viewer) skirtColliders() cloth.Colliders {
	g := v.skirtPose()
	caps := v.skirt.rd.Capsules(g)
	for _, sp := range v.skirt.soft {
		p := vec3.T(g[sp.bone].Apply(mh.V3(sp.center)))
		caps = append(caps, physics.Capsule{P0: p, P1: p, Radius: sp.radius})
	}
	return cloth.Colliders{
		Capsules: caps,
		Planes:   []physics.Plane{{Normal: vec3.T{0, 1, 0}, Offset: v.ground}},
	}
}

// softSphere is a sphere round the skin a soft-tissue bone moves, at
// rest.
type softSphere struct {
	bone   int
	center vec3.T
	radius float64
}

// softSpheres fits a sphere to each breast and buttock, by least squares
// to the skin the bone moves (its weight at least skirtSoftWeight): that
// skin is a cap of the tissue's round.
func (v *viewer) softSpheres() []softSphere {
	s := v.model.Skeleton
	var out []softSphere
	for _, t := range []struct {
		name  string
		scale float64
	}{{"breast.L", 1}, {"breast.R", 1}, {"glute.L", skirtGluteScale}, {"glute.R", skirtGluteScale}} {
		b := s.Bone(t.name)
		if b < 0 {
			continue
		}
		var pts []vec3.T
		for vi, ws := range s.Weights[:min(len(s.Weights), v.model.BodyVerts)] {
			for _, w := range ws {
				if int(w.Bone) == b && w.Weight >= skirtSoftWeight {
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

// stepSkirt advances the skirt by dt in fixed steps of the ragdoll's.
func (v *viewer) stepSkirt(dt float64) {
	k := v.skirt
	if k == nil {
		if v.skirtOn && v.rest != nil {
			v.buildSkirt()
		}
		return
	}
	if k.gen != v.restGen {
		v.buildSkirt() // a new body
		return
	}
	if (v.rag != nil) != k.ragdoll {
		// Standing up is a jump; falling isn't.
		k.ragdoll = v.rag != nil
		v.placeSkirt(!k.ragdoll)
	}
	if v.rag != nil && v.rag.paused {
		return
	}
	k.acc = min(k.acc+dt, 4*ragdollStep)
	for k.acc >= ragdollStep {
		v.stepSkirtOnce()
		k.acc -= ragdollStep
	}
}

// stepSkirtOnce takes one fixed step.
func (v *viewer) stepSkirtOnce() {
	v.placeSkirt(false)
	v.skirt.c.Step(ragdollStep, v.skirtColliders())
}

// skirtVertices packs the skirt's surface, in render coordinates.
func (v *viewer) skirtVertices() []byte {
	c := v.skirt.c
	n := cloth.GridNormals(c.X, skirtRows, skirtCols, true, nil)
	out := make([]byte, 0, len(c.X)*vertexStride)
	for i, p := range c.X {
		q := v.renderPos(mh.V3(p))
		for _, x := range []float64{q[0], q[1], q[2], n[i][0], n[i][1], n[i][2], 0, 0} {
			out = binary.LittleEndian.AppendUint32(out, math.Float32bits(float32(x)))
		}
	}
	return out
}

// skirtIndices are the skirt grid's triangles, wound to face out.
func skirtIndices() []uint32 {
	var idx []uint32
	at := func(i, j int) uint32 { return uint32(i*skirtCols + j%skirtCols) }
	for i := range skirtRows - 1 {
		for j := range skirtCols {
			a, b, c, d := at(i, j), at(i+1, j), at(i, j+1), at(i+1, j+1)
			idx = append(idx, a, b, c, c, b, d)
		}
	}
	return idx
}

// updateSkirt uploads the skirt's surface.
func (v *viewer) updateSkirt() error {
	if v.skirt == nil || v.skirtMesh == nil {
		return nil
	}
	return v.gpu.uploadVertices(v.skirtMesh, v.skirtVertices())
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
