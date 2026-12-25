// Package ragdoll turns a MakeHuman body into physics bodies: a capsule
// for each of 16 parts (pelvis, abdomen, chest, head, and each side's
// upper arm, forearm, hand, thigh, shin and foot), fitted to the skin
// the part's bones move, joined at the bone heads with the rig's joint
// limits. It places the parts from a pose, and turns the simulated parts
// back into bone transforms for skinning.
package ragdoll

import (
	"fmt"
	"math"
	"slices"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/gogames/lib/physics"
	"github.com/ahmedtd/gogames/lib/vmath/mat33"
	"github.com/ahmedtd/gogames/lib/vmath/quat"
	"github.com/ahmedtd/gogames/lib/vmath/vec3"
)

// partSpec is one ragdoll part: the bone it starts at (it takes that
// bone's descendants up to the next part), and the part it hangs from.
type partSpec struct {
	name, root, parent string
	sided              bool
	// limb parts run their capsule from the root bone's head through
	// their skin's center; the others along their skin's principal axis.
	limb bool
	// mass is the part's share of the body's mass, in percent (de Leva,
	// "Adjustments to Zatsiorsky-Seluyanov's segment inertia parameters",
	// 1996: the male figures; the trunk's upper, middle and lower parts
	// are the chest, abdomen and pelvis).
	mass float64
	// ranges, in degrees, replace the root bone's limit ranges (swing A,
	// swing B, twist): a part that takes several bones of a chain, such
	// as the spine, bends as much as all of them.
	ranges *[3][2]float64
}

var partSpecs = []partSpec{
	{name: "pelvis", mass: 11.17, root: "root"},
	// The spine: + A bends forward.
	{name: "abdomen", mass: 16.33, root: "spine04", parent: "pelvis", ranges: &[3][2]float64{{-30, 45}, {-25, 25}, {-25, 25}}},
	{name: "chest", mass: 15.96, root: "spine02", parent: "abdomen", ranges: &[3][2]float64{{-25, 35}, {-20, 20}, {-30, 30}}},
	{name: "head", mass: 6.94, root: "neck01", parent: "chest", ranges: &[3][2]float64{{-55, 60}, {-40, 40}, {-70, 70}}},
	{name: "upperarm", limb: true, mass: 2.71, root: "upperarm01", parent: "chest", sided: true},
	{name: "forearm", limb: true, mass: 1.62, root: "lowerarm01", parent: "upperarm", sided: true},
	// The hand twists with the forearm's roll (lowerarm02) too.
	{name: "hand", limb: true, mass: 0.61, root: "wrist", parent: "forearm", sided: true, ranges: &[3][2]float64{{-70, 70}, {-30, 30}, {-80, 80}}},
	{name: "thigh", limb: true, mass: 14.16, root: "upperleg01", parent: "pelvis", sided: true},
	{name: "shin", limb: true, mass: 4.33, root: "lowerleg01", parent: "thigh", sided: true},
	{name: "foot", mass: 1.37, root: "foot", parent: "shin", sided: true},
}

// Part is one simulated part.
type Part struct {
	Name   string
	Root   int // the part's first bone
	Parent int // index into Ragdoll.Parts, -1 for the pelvis
	Body   *physics.Body
	Joint  *physics.Joint // nil for the pelvis
	// Limit is the joint limit the part's joint uses.
	Limit mh.Limit
	// center is the body's rest position.
	center vec3.T
}

// Options tune a ragdoll.
type Options struct {
	// Mass is the body's mass (kg), shared among the parts by the usual
	// proportions; 0 means 65.
	Mass float64
	// RadiusQuantile picks each capsule's radius from the distances of
	// its skin from the capsule axis; 0 means 0.6.
	RadiusQuantile float64
	// JointDamping (1/s) damps the joints' relative turning; 0 means 2.
	JointDamping float64
}

// Ragdoll is a body's parts. Make one per body shape; Spawn places it
// in a world.
type Ragdoll struct {
	Parts []Part
	skel  *mh.Skeleton
	// partOf maps each bone to its part.
	partOf []int
	// rel holds each bone's transform relative to its part's root bone,
	// from the pose the ragdoll was spawned in.
	rel []mh.Affine
}

// New fits a ragdoll to a body: verts are its rest-pose skin (at least
// the base mesh's body vertices), joints its rest joint positions and
// lim the joint limits for them.
func New(s *mh.Skeleton, verts []mh.V3, joints []mh.V3, lim mh.Limits, o Options) (*Ragdoll, error) {
	if o.Mass == 0 {
		o.Mass = 65
	}
	if o.RadiusQuantile == 0 {
		o.RadiusQuantile = 0.6
	}
	if o.JointDamping == 0 {
		o.JointDamping = 2
	}
	r := &Ragdoll{skel: s, partOf: make([]int, len(s.Bones))}

	// The parts, and which part each bone is in.
	byName := map[string]int{}
	var fraction []float64
	var limb []bool
	rootOf := map[int]int{} // bone -> part it starts
	for _, ps := range partSpecs {
		sides := []string{""}
		if ps.sided {
			sides = []string{".L", ".R"}
		}
		for _, side := range sides {
			b := s.Bone(ps.root + side)
			if b < 0 {
				return nil, fmt.Errorf("ragdoll: no bone %s%s", ps.root, side)
			}
			parent := -1
			if ps.parent != "" {
				var ok bool
				if parent, ok = byName[ps.parent+side]; !ok {
					parent = byName[ps.parent] // a midline parent
				}
			}
			l := lim[b]
			if ps.ranges != nil {
				rad := func(d [2]float64) [2]float64 { return [2]float64{d[0] * math.Pi / 180, d[1] * math.Pi / 180} }
				l.RangeA, l.RangeB, l.Twist = rad(ps.ranges[0]), rad(ps.ranges[1]), rad(ps.ranges[2])
			}
			byName[ps.name+side] = len(r.Parts)
			rootOf[b] = len(r.Parts)
			r.Parts = append(r.Parts, Part{Name: ps.name + side, Root: b, Parent: parent, Limit: l})
			fraction = append(fraction, ps.mass/100)
			limb = append(limb, ps.limb)
		}
	}
	for i, b := range s.Bones {
		if p, ok := rootOf[i]; ok {
			r.partOf[i] = p
		} else if b.Parent >= 0 {
			r.partOf[i] = r.partOf[b.Parent]
		}
	}

	// Each part's skin: the vertices its bones move most.
	skin := make([][]vec3.T, len(r.Parts))
	for v, infl := range s.Weights {
		if v >= len(verts) || len(infl) == 0 {
			continue
		}
		best := slices.MaxFunc(infl, func(a, b mh.Influence) int {
			switch {
			case a.Weight < b.Weight:
				return -1
			case a.Weight > b.Weight:
				return 1
			}
			return 0
		})
		p := r.partOf[best.Bone]
		skin[p] = append(skin[p], vec3.T(verts[v]))
	}

	for i := range r.Parts {
		if len(skin[i]) < 10 {
			return nil, fmt.Errorf("ragdoll: part %s has only %d vertices", r.Parts[i].Name, len(skin[i]))
		}
		// The capsule's shape sets the inertia; the mass comes from the
		// part's share.
		var from *vec3.T
		if limb[i] {
			h := vec3.T(joints[s.Bones[r.Parts[i].Root].HeadJoint])
			from = &h
		}
		c := fitCapsule(skin[i], from, o.RadiusQuantile)
		body := physics.NewCapsuleBody(c, 1000)
		m := c.Mass(1000)
		mass := o.Mass * fraction[i]
		body.SetMass(mass, mat33.MulMS(m.Inertia, mass/m.Mass))
		body.AngularDamping = 0.5
		// Flesh doesn't roll like a capsule: without this a hand lying on
		// the floor rocks about its axis.
		body.RollingResistance = 0.3
		r.Parts[i].Body = body
		r.Parts[i].center = body.Pos
	}

	for i := range r.Parts {
		p := &r.Parts[i]
		if p.Parent < 0 {
			continue
		}
		pivot := vec3.T(joints[s.Bones[p.Root].HeadJoint])
		parent := r.Parts[p.Parent].Body
		p.Joint = &physics.Joint{
			Parent:       parent,
			Child:        p.Body,
			ParentAnchor: vec3.SubVV(pivot, parent.Pos),
			ChildAnchor:  vec3.SubVV(pivot, p.Body.Pos),
			Damping:      o.JointDamping,
		}
		if p.Limit.Kind != mh.NoLimit {
			p.Joint.Limit = rigLimit{p.Limit}
		}
	}
	return r, nil
}

// fitCapsule fits a capsule to points: along the line from *from
// through their center (or their principal axis, if from is nil), as
// wide as the given quantile of their distances from it, and as long as
// nearly all of them.
func fitCapsule(pts []vec3.T, from *vec3.T, radiusQuantile float64) physics.Capsule {
	var mean vec3.T
	for _, p := range pts {
		mean = vec3.AddVV(mean, p)
	}
	mean = vec3.DivVS(mean, float64(len(pts)))
	var cov mat33.T
	for _, p := range pts {
		d := vec3.SubVV(p, mean)
		for i := range 3 {
			for j := range 3 {
				cov[i*3+j] += d[i] * d[j]
			}
		}
	}
	var axis vec3.T
	if from != nil {
		axis = vec3.Normalize(vec3.SubVV(mean, *from))
	} else {
		// The principal axis, by power iteration.
		axis = vec3.T{0.3, 1, 0.2}
		for range 100 {
			axis = vec3.Normalize(mat33.MulMV(cov, axis))
		}
	}
	ts := make([]float64, len(pts))
	ds := make([]float64, len(pts))
	for i, p := range pts {
		d := vec3.SubVV(p, mean)
		ts[i] = vec3.IProd(d, axis)
		ds[i] = vec3.MulAdd(d, -ts[i], axis).Norm()
	}
	slices.Sort(ts)
	slices.Sort(ds)
	q := func(xs []float64, f float64) float64 { return xs[min(int(f*float64(len(xs))), len(xs)-1)] }
	radius := q(ds, radiusQuantile)
	lo, hi := q(ts, 0.02)+radius, q(ts, 0.98)-radius
	if lo > hi {
		lo, hi = (lo+hi)/2, (lo+hi)/2
	}
	return physics.Capsule{P0: vec3.MulAdd(mean, lo, axis), P1: vec3.MulAdd(mean, hi, axis), Radius: radius}
}

// rigLimit applies a rig joint limit to a physics joint. The parts'
// frames are the rest pose's world axes, so a joint's relative rotation
// is the child bone's rotation relative to its parent, as the rig's
// limits take it.
type rigLimit struct{ l mh.Limit }

func (r rigLimit) Clamp(q quat.T) quat.T {
	c := quat.FromMat33(mat33.T(r.l.Clamp(mh.M3(quat.Mat33(q)))))
	if quat.Dot(c, q) < 0 {
		c = quat.T{-c[0], -c[1], -c[2], -c[3]}
	}
	return c
}

// Spawn places the ragdoll in w in the pose g (bone transforms from
// Skeleton.Solve), at rest. Parts that overlap at rest or in g don't
// collide with each other.
func (r *Ragdoll) Spawn(w *physics.World, g []mh.Affine) {
	// Overlaps at rest, before the parts move.
	rest := make([]physics.Capsule, len(r.Parts))
	for i, p := range r.Parts {
		rest[i] = physics.Capsule{
			P0:     vec3.AddVV(p.center, p.Body.Capsule.P0),
			P1:     vec3.AddVV(p.center, p.Body.Capsule.P1),
			Radius: p.Body.Capsule.Radius,
		}
	}
	r.rel = make([]mh.Affine, len(r.skel.Bones))
	for i := range r.Parts {
		p := &r.Parts[i]
		root := g[p.Root]
		p.Body.Rot = quat.FromMat33(mat33.T(root.R))
		p.Body.Pos = vec3.T(root.Apply(mh.V3(p.center)))
		p.Body.Vel, p.Body.AngVel = vec3.T{}, vec3.T{}
		w.AddBody(p.Body)
	}
	for b := range r.skel.Bones {
		root := g[r.Parts[r.partOf[b]].Root]
		r.rel[b] = g[b].Then(invert(root))
	}
	for i, p := range r.Parts {
		for j := i + 1; j < len(r.Parts); j++ {
			q := r.Parts[j]
			if rest[i].Distance(rest[j]) < 0 || p.Body.WorldCapsule().Distance(q.Body.WorldCapsule()) < 0 {
				w.DisableCollision(p.Body, q.Body)
			}
		}
	}
	for _, p := range r.Parts {
		if p.Joint != nil {
			w.AddJoint(p.Joint)
		}
	}
}

func invert(a mh.Affine) mh.Affine {
	rt := a.R.Transpose()
	return mh.Affine{R: rt, T: rt.MulV(a.T).Scale(-1)}
}

// Transforms are the bone transforms of the simulated pose, for
// Skeleton.Skin: each bone follows its part, keeping the pose it had
// relative to the part's root bone when spawned.
func (r *Ragdoll) Transforms() []mh.Affine {
	parts := make([]mh.Affine, len(r.Parts))
	for i, p := range r.Parts {
		rot := mh.M3(quat.Mat33(p.Body.Rot))
		parts[i] = mh.Affine{R: rot, T: mh.V3(p.Body.Pos).Sub(rot.MulV(mh.V3(p.center)))}
	}
	g := make([]mh.Affine, len(r.skel.Bones))
	for b := range g {
		g[b] = r.rel[b].Then(parts[r.partOf[b]])
	}
	return g
}

// PartOf is the index of the part bone b moves with.
func (r *Ragdoll) PartOf(b int) int { return r.partOf[b] }

// Part returns the part named name (such as "chest" or "hand.L"), or nil.
func (r *Ragdoll) Part(name string) *Part {
	for i := range r.Parts {
		if r.Parts[i].Name == name {
			return &r.Parts[i]
		}
	}
	return nil
}

// Capsules are the parts' capsules in the pose g (bone transforms from
// Skeleton.Solve), without simulating: each part rides its root bone, as
// Spawn places it. Animated bodies collide cloth with these.
func (r *Ragdoll) Capsules(g []mh.Affine) []physics.Capsule {
	out := make([]physics.Capsule, len(r.Parts))
	for i, p := range r.Parts {
		root := g[p.Root]
		c := p.Body.Capsule
		out[i] = physics.Capsule{
			P0:     vec3.T(root.Apply(mh.V3(vec3.AddVV(p.center, c.P0)))),
			P1:     vec3.T(root.Apply(mh.V3(vec3.AddVV(p.center, c.P1)))),
			Radius: c.Radius,
		}
	}
	return out
}
