package biomech

import (
	"fmt"
	"math"
	"strings"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// Joint is the joint between a part and its parent, and its strength.
type Joint struct {
	// Part is the child part's index.
	Part int
	Name string
	// Hinge joints have muscles about their A axis only: a knee's or
	// elbow's other torques are held by ligament and bone.
	Hinge bool
	// Peak is the most torque (N·m) the joint's muscles give about each
	// axis (A, B, twist, as its limit measures them), [0] turning it the
	// negative way and [1] the positive.
	Peak [3][2]float64
	// Calibrated: the joint sets the body's Scale (Calibrate). The neck
	// and wrists don't: grip and neck strength don't limit a lift.
	Calibrated bool
}

// peakSpec is a joint's peak torques for an adult man, N·m, about A, B
// and twist, negative and positive (see each limit's comment in
// lib/makehuman/limits.go for what positive means). They are rough
// round figures, in the range dynamometry of young adults reports, not
// taken from one table; only their proportions matter, as Calibrate
// scales them, and a sourced table can replace them. female is a
// woman's by joint group, likewise rough.
type peakSpec struct {
	part   string
	peak   [3][2]float64
	female float64 // a woman's, as a fraction of a man's
	hinge  bool
	limit  bool // a lifting joint (Calibrated)
}

var peakSpecs = []peakSpec{
	// A + bends forward: extension is the negative way.
	{part: "abdomen", peak: [3][2]float64{{230, 150}, {150, 150}, {70, 70}}, female: 0.62, limit: true},
	{part: "chest", peak: [3][2]float64{{180, 120}, {120, 120}, {60, 60}}, female: 0.62, limit: true},
	{part: "head", peak: [3][2]float64{{50, 30}, {35, 35}, {25, 25}}, female: 0.6},
	// A + raises the arm sideways, B + forward.
	{part: "upperarm", peak: [3][2]float64{{90, 80}, {90, 85}, {50, 50}}, female: 0.55, limit: true},
	// A + bends the elbow.
	{part: "forearm", peak: [3][2]float64{{55, 75}}, female: 0.55, hinge: true, limit: true},
	{part: "hand", peak: [3][2]float64{{12, 18}, {15, 15}, {10, 10}}, female: 0.55},
	// A + swings the leg forward, B + across the body.
	{part: "thigh", peak: [3][2]float64{{250, 180}, {140, 130}, {70, 70}}, female: 0.68, limit: true},
	// A + bends the knee: extension is the negative way.
	{part: "shin", peak: [3][2]float64{{230, 120}}, female: 0.68, hinge: true, limit: true},
	// A + points the toes.
	{part: "foot", peak: [3][2]float64{{45, 180}, {35, 35}, {30, 30}}, female: 0.7, limit: true},
}

// makeJoints gives each part but the pelvis its joint and strength, for
// the macro's gender (before Calibrate scales them).
func (m *Model) makeJoints(macro mh.Macro) error {
	for i := range m.Parts {
		p := &m.Parts[i]
		if p.Parent < 0 {
			continue
		}
		base := strings.TrimSuffix(strings.TrimSuffix(p.Name, ".L"), ".R")
		var spec *peakSpec
		for k := range peakSpecs {
			if peakSpecs[k].part == base {
				spec = &peakSpecs[k]
			}
		}
		if spec == nil {
			return fmt.Errorf("biomech: no strength for part %s", p.Name)
		}
		f := 1 + (spec.female-1)*(1-macro.Gender)
		j := Joint{Part: i, Name: p.Name, Hinge: spec.hinge, Calibrated: spec.limit}
		for a := range 3 {
			for d := range 2 {
				j.Peak[a][d] = spec.peak[a][d] * f
			}
		}
		p.Joint = len(m.Joints)
		m.Joints = append(m.Joints, j)
	}
	return nil
}

// The clean and press of the default bodies, kg: a fit young woman, and
// a man about half as strong again.
const (
	FemaleLift = 36
	MaleLift   = 54
)

// DefaultLift is the clean and press of a body with the macro: by
// gender, at its peak from 20 to 35 years, weaker as a child and in old
// age, stronger with more muscle, and a little with more weight.
func DefaultLift(m mh.Macro) float64 {
	lift := FemaleLift + (MaleLift-FemaleLift)*m.Gender
	y := mh.AgeYears(m.Age)
	switch {
	case y < 20:
		lift *= max(0.12, (y-5)/15)
	case y > 35:
		lift *= max(0.3, 1-0.011*(y-35))
	}
	lift *= math.Pow(2, (m.Muscle-0.5)*1.2)
	lift *= 1 + (m.Weight-0.5)*0.3
	return lift
}

// StrengthSlider is the body's Strength, beside its modifiers in its
// Values: a factor of its DefaultLift, 2 to the power 2v, so -1 is a
// quarter and 1 four times.
var StrengthSlider = mh.Modifier{
	ID: "body/strength", Label: "Strength", Tab: "Main", Section: "strength",
	Kind: mh.KindBipolar, Min: -1, Max: 1,
}

// Lift is the clean and press of a body with values v: its default for
// its macro, by its Strength.
func Lift(mods *mh.Modifiers, v mh.Values) float64 {
	return DefaultLift(mods.Macro(v)) * math.Pow(4, v.Value(&StrengthSlider))
}

// Effort is a joint's torque tau (N·m, world) as a fraction of what its
// muscles can give, in the pose g: about each of its muscled axes the
// torque over that way's peak, combined as the length of the three.
func (m *Model) Effort(j int, tau vec3.T, g []mh.Affine) float64 {
	r := m.EffortAxes(j, tau, g, 1)
	return math.Sqrt(r[0]*r[0] + r[1]*r[1] + r[2]*r[2])
}

// minStrength is the least strength a joint's effort is worked out at:
// a limp joint's effort is then large but finite.
const minStrength = 0.05

// EffortAxes are a joint's torque tau over its peaks about each axis (A,
// B, twist; signed, 0 about an axis without muscles), for muscles at
// strength (a fraction of their full) in the pose g.
func (m *Model) EffortAxes(j int, tau vec3.T, g []mh.Affine, strength float64) [3]float64 {
	a := m.JointTorque(j, tau, g)
	jt := &m.Joints[j]
	var r [3]float64
	for k := range 3 {
		if jt.Hinge && k > 0 {
			break
		}
		d := 0
		if a[k] > 0 {
			d = 1
		}
		pk := jt.Peak[k][d] * m.Scale * max(strength, minStrength)
		if pk <= 0 {
			continue
		}
		r[k] = a[k] / pk
	}
	return r
}

// JointTorque is joint j's torque tau (world) about its axes: swing A,
// swing B and twist, as its limit measures them (mirrored on the right).
func (m *Model) JointTorque(j int, tau vec3.T, g []mh.Affine) [3]float64 {
	p := &m.Parts[m.Joints[j].Part]
	pb := m.skel.Bones[p.Root].Parent
	rp := g[pb].R
	// Into the parent bone's rest frame, where the limit's axes are.
	t := mat33.MulMV(mat33.Transpose(rp), tau)
	rel := mat33.MulMM(mat33.Transpose(rp), g[p.Root].R)
	l := p.Limit
	if l.Mirror {
		// A torque is an axial vector: mirrored in x, it turns the other
		// way about y and z.
		t = vec3.T{t[0], -t[1], -t[2]}
		mirror := mat33.T{-1, 0, 0, 0, 1, 0, 0, 0, 1}
		rel = mat33.MulMM(mat33.MulMM(mirror, rel), mirror)
	}
	if l.Kind == mh.Hinge {
		return [3]float64{vec3.IProd(t, l.A)}
	}
	return [3]float64{vec3.IProd(t, l.A), vec3.IProd(t, l.B), vec3.IProd(t, mat33.MulMV(rel, l.Dir))}
}
