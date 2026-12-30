package figure

import (
	"fmt"
	"math"
	"slices"

	"github.com/ahmedtd/gogames/lib/anim"
	"github.com/ahmedtd/gogames/lib/biomech"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/gogames/lib/physics"
	"github.com/ahmedtd/gogames/lib/ragdoll"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/quat"
	"github.com/ahmedtd/vmath/vec3"
)

// Powered is a body as a powered ragdoll (docs/animation.md, "Partly
// ragdolled, in a game"): its parts simulated, each joint driven towards
// a pose with at most the torque its muscles have that way (lib/biomech).
// A strong body follows the pose, and is pushed by what hits it; a weak
// limb sags under its weight, and a limp one hangs. Nothing balances it:
// the pelvis isn't driven, so a body stands only while its posture keeps
// it over its feet.
type Powered struct {
	// World is the ragdoll's own, with the floor at the body's ground;
	// push its bodies (Part) to hit it.
	World *physics.World
	rd    *ragdoll.Ragdoll
	m     *biomech.Model
	skel  *mh.Skeleton
	lim   mh.Limits
	// strength is each mechanism joint's, a fraction of its full; group
	// its bone group's.
	strength []float64
	group    []string
	// joint is each part's mechanism joint (-1 for the pelvis); from the
	// drives' targets at the last Step's end, by part.
	joint []int
	from  []quat.T
	// g is the ragdoll's bone transforms, for the muscles' axes.
	g []mh.Affine
}

// poweredSplits is how many times Step moves the drives' targets on
// within a step, so they turn towards the new pose rather than jump to it;
// each split takes poweredSubsteps of the world's. A rigid statue on two
// feet rocks on solver jitter; at 40 substeps a step it topples after
// about 3 s, at 120 it stands (0.2° of tilt after 10 s), at about 8 ms a
// step.
const (
	poweredSplits   = 4
	poweredSubsteps = 30
)

// NewPowered makes the powered ragdoll of the body m models (verts,
// joints and lim its rest skin, joint positions and limits, as m was
// made from), standing in pose g (bone transforms, Skeleton.Solve's) on a
// floor at height ground, in a world of its own.
func NewPowered(m *biomech.Model, verts, joints []vec3.T, lim mh.Limits, ground float64, g []mh.Affine) (*Powered, error) {
	s := m.Skeleton()
	rd, err := ragdoll.New(s, verts, joints, lim, ragdoll.Options{Mass: m.Mass})
	if err != nil {
		return nil, err
	}
	if len(rd.Parts) != len(m.Parts) {
		return nil, fmt.Errorf("powered: %d ragdoll parts, %d in the mechanism", len(rd.Parts), len(m.Parts))
	}
	p := &Powered{rd: rd, m: m, skel: s, lim: lim, joint: make([]int, len(rd.Parts))}
	p.strength = make([]float64, len(m.Joints))
	p.group = make([]string, len(m.Joints))
	for j, jt := range m.Joints {
		p.strength[j] = 1
		p.group[j] = anim.GroupOf(s, lim, m.Parts[jt.Part].Root)
	}
	for i, part := range rd.Parts {
		if part.Name != m.Parts[i].Name {
			return nil, fmt.Errorf("powered: part %d is %s in the ragdoll, %s in the mechanism", i, part.Name, m.Parts[i].Name)
		}
		p.joint[i] = m.Parts[i].Joint
		if part.Joint != nil {
			part.Joint.Drive = true
			part.Joint.DriveLimit = &muscles{p: p, joint: p.joint[i]}
		}
	}
	p.flatFeet()
	w := physics.NewWorld()
	w.Planes = []physics.Plane{{Normal: vec3.T{0, 1, 0}, Offset: ground}}
	w.Friction = biomech.Friction
	w.Substeps = poweredSubsteps
	p.World = w
	rd.Spawn(w, g)
	p.g = rd.Transforms()
	p.from = p.targets(g)
	p.setTargets(p.from)
	return p, nil
}

// soleRadius is a powered foot's capsule's radius (m).
const soleRadius = 0.02

// flatFeet lays each foot's capsule along its sole, from the heel to the
// tips of the toes, just above the floor at rest: the ragdoll's own,
// along the foot's skin, slopes up to the ankle, and a body stood on it
// rocks back onto its heels and falls.
func (p *Powered) flatFeet() {
	for _, f := range []int{p.m.FootL, p.m.FootR} {
		b := p.rd.Parts[f].Body
		sole := p.m.Soles[f]
		up := vec3.T{0, soleRadius, 0}
		center := b.Pos // at rest, before Spawn
		b.Capsule = &physics.Capsule{P0: vec3.SubVV(vec3.AddVV(sole[0], up), center), P1: vec3.SubVV(vec3.AddVV(sole[1], up), center), Radius: soleRadius}
	}
}

// Power is the figure's powered ragdoll, standing in pose g (Solve's) on
// the floor.
func (f *Figure) Power(g []mh.Affine) (*Powered, error) {
	m, err := f.Mechanism()
	if err != nil {
		return nil, err
	}
	return NewPowered(m, f.rest[:f.a.Model.BodyVerts], f.joints, f.limits, f.ground, g)
}

// muscles caps a joint's drive at its muscles' torque about an axis.
type muscles struct {
	p     *Powered
	joint int
}

func (u *muscles) MaxTorque(axis vec3.T) float64 {
	r := u.p.m.EffortAxes(u.joint, axis, u.p.g, u.p.strength[u.joint])
	e := math.Sqrt(r[0]*r[0] + r[1]*r[1] + r[2]*r[2])
	if e < 1e-12 {
		return math.Inf(1) // held by ligament and bone, not muscle
	}
	return 1 / e
}

// targets are the drives' targets for pose g, by part: each part's turn
// from its parent's.
func (p *Powered) targets(g []mh.Affine) []quat.T {
	out := make([]quat.T, len(p.rd.Parts))
	for i, part := range p.rd.Parts {
		if part.Parent < 0 {
			continue
		}
		parent := p.rd.Parts[part.Parent].Root
		out[i] = fromM3(mat33.MulMM(mat33.Transpose(g[parent].R), g[part.Root].R))
	}
	return out
}

func (p *Powered) setTargets(t []quat.T) {
	for i, part := range p.rd.Parts {
		if part.Joint != nil {
			part.Joint.DriveTarget = t[i]
		}
	}
}

// SetStrength sets a bone group's muscles (one of anim.LimpGroups) to a
// fraction of their full strength: 0 is limp, its joints' drives off.
func (p *Powered) SetStrength(group string, s float64) error {
	if !slices.Contains(anim.LimpGroups, group) {
		return fmt.Errorf("powered: no group %q with muscles", group)
	}
	for j, g := range p.group {
		if g == group {
			p.strength[j] = s
		}
	}
	for i, part := range p.rd.Parts {
		if part.Joint != nil {
			part.Joint.Drive = p.strength[p.joint[i]] > 0
		}
	}
	return nil
}

// Strength is a bone group's strength, as SetStrength set it.
func (p *Powered) Strength(group string) float64 {
	for j, g := range p.group {
		if g == group {
			return p.strength[j]
		}
	}
	return 1
}

// Step simulates dt seconds, the drives turning towards pose g (bone
// transforms, Skeleton.Solve's: a motion's pose; its offset and the
// pelvis's turn aren't driven) from the last Step's.
func (p *Powered) Step(dt float64, g []mh.Affine) {
	to := p.targets(g)
	t := make([]quat.T, len(to))
	for k := 1; k <= poweredSplits; k++ {
		u := float64(k) / poweredSplits
		for i := range to {
			t[i] = nlerp(p.from[i], to[i], u)
		}
		p.setTargets(t)
		p.g = p.rd.Transforms()
		p.World.Step(dt / poweredSplits)
	}
	p.from = to
	p.g = p.rd.Transforms()
}

// Transforms are the simulated body's bone transforms, for Figure.Step.
func (p *Powered) Transforms() []mh.Affine { return p.g }

// Part is the ragdoll's part named name (such as "chest" or "hand.L"),
// to push or pull; nil if there is none.
func (p *Powered) Part(name string) *ragdoll.Part { return p.rd.Part(name) }
