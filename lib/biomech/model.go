// Package biomech is the body as a mechanism: its parts' masses and
// inertias, its joints' strength, and the torques a motion takes from
// them (inverse dynamics, with the floor pushing on the feet).
//
// The parts are lib/ragdoll's 16 (pelvis, abdomen, chest, head, and
// each side's upper arm, forearm, hand, thigh, shin and foot), each
// riding its first bone. The body's mass comes from its skin's volume;
// the parts share it by de Leva's fractions, with their capsules'
// inertias. A joint's strength is its peak torque each way about each of
// its axes, from published adult proportions for the body's gender and
// scaled so that the body can just clean and press the bar its Strength
// says (see Calibrate).
//
// docs/animation.md has the plan this is part of.
package biomech

import (
	"fmt"
	"math"
	"strings"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/gogames/lib/ragdoll"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// Density is the body's, in kg/m³: a little more than water's.
const Density = 1010

// Gravity is in m/s², world y up.
var Gravity = vec3.T{0, -9.81, 0}

// Part is one rigid part of the body.
type Part struct {
	Name string
	// Root is the part's first bone: it moves as that bone does.
	Root int
	// Parent is the index of the part it hangs from, -1 for the pelvis.
	Parent int
	Mass   float64
	// Center is the centre of mass at rest; Inertia the inertia tensor
	// about it, in rest axes.
	Center  vec3.T
	Inertia mat33.T
	// Pivot is the joint with the parent at rest (the root bone's head).
	Pivot vec3.T
	// Limit is the root bone's joint limit: its axes are the joint's.
	Limit mh.Limit
	// Joint indexes Model.Joints, -1 for the pelvis.
	Joint int
}

// Model is a body's mechanism. Make one per body shape and strength.
type Model struct {
	Parts  []Part
	Joints []Joint
	// Mass is the body's (kg), from its volume.
	Mass float64
	// Lift is the heaviest bar the body cleans and presses (kg), and
	// Scale what the strength table was multiplied by for it.
	Lift, Scale float64
	// Ground is the floor's height, the rest body's lowest point.
	Ground float64
	// Soles are the points of each foot's sole and each hand's palm
	// that meet the floor, at rest, by part (Limbs); Grips the middle of
	// each hand's palm, by hand part.
	Soles map[int][]vec3.T
	Grips map[int]vec3.T
	// FootL, FootR, HandL and HandR index Parts.
	FootL, FootR, HandL, HandR int

	skel   *mh.Skeleton
	partOf []int
	// palmN is each hand's palm's outward normal at rest, by hand part.
	palmN  map[int]vec3.T
	joints []vec3.T
	lim    mh.Limits
	kids   [][]int
}

// Options are the body's settings.
type Options struct {
	// Macro is the body's macro values: its gender scales its joints'
	// strength against each other, and with its age, muscle and weight
	// sets the default Lift.
	Macro mh.Macro
	// Lift is the heaviest clean and press (kg); 0 means the macro's
	// default (DefaultLift).
	Lift float64
}

// New makes the model of a body: verts are its rest-pose skin (at least
// the base mesh's body vertices), base the base mesh (for its body's
// faces, to weigh it), joints its rest joint positions and lim the joint
// limits for them. It calibrates the strength (Calibrate).
func New(s *mh.Skeleton, base *mh.Base, verts, joints []vec3.T, lim mh.Limits, o Options) (*Model, error) {
	vol := Volume(base, verts)
	if vol <= 0.005 {
		return nil, fmt.Errorf("biomech: the body's volume is %.4f m³", vol)
	}
	m := &Model{Mass: vol * Density, skel: s, joints: joints, lim: lim, Soles: map[int][]vec3.T{}, Grips: map[int]vec3.T{}, palmN: map[int]vec3.T{}}
	rd, err := ragdoll.New(s, verts, joints, lim, ragdoll.Options{Mass: m.Mass})
	if err != nil {
		return nil, err
	}
	m.Ground = math.Inf(1)
	for _, v := range verts {
		m.Ground = min(m.Ground, v[1])
	}
	m.kids = make([][]int, len(rd.Parts))
	m.partOf = make([]int, len(s.Bones))
	for b := range s.Bones {
		m.partOf[b] = rd.PartOf(b)
	}
	for i, p := range rd.Parts {
		inv := mat33.Inverse(p.Body.InvInertia)
		part := Part{
			Name: p.Name, Root: p.Root, Parent: p.Parent,
			Mass: 1 / p.Body.InvMass, Center: p.Body.Pos, Inertia: inv,
			Pivot: joints[s.Bones[p.Root].HeadJoint],
			Limit: lim[p.Root], Joint: -1,
		}
		if p.Parent >= 0 {
			m.kids[p.Parent] = append(m.kids[p.Parent], i)
		}
		m.Parts = append(m.Parts, part)
	}
	for _, n := range []struct {
		name string
		at   *int
	}{{"foot.L", &m.FootL}, {"foot.R", &m.FootR}, {"hand.L", &m.HandL}, {"hand.R", &m.HandR}} {
		p := rd.Part(n.name)
		if p == nil {
			return nil, fmt.Errorf("biomech: no part %s", n.name)
		}
		*n.at = slicesIndex(m.Parts, n.name)
	}
	if err := m.findSoles(rd, verts); err != nil {
		return nil, err
	}
	if err := m.findGrips(); err != nil {
		return nil, err
	}
	if err := m.findPalms(verts); err != nil {
		return nil, err
	}
	if err := m.makeJoints(o.Macro); err != nil {
		return nil, err
	}
	m.Lift = o.Lift
	if m.Lift <= 0 {
		m.Lift = DefaultLift(o.Macro)
	}
	if err := m.Calibrate(); err != nil {
		return nil, err
	}
	return m, nil
}

func slicesIndex(ps []Part, name string) int {
	for i, p := range ps {
		if p.Name == name {
			return i
		}
	}
	return -1
}

// Volume is the volume enclosed by the base mesh's body faces on verts
// (the divergence theorem; the mesh's few small openings, at the eyes and
// mouth, barely count).
func Volume(base *mh.Base, verts []vec3.T) float64 {
	body := -1
	for i, g := range base.Groups {
		if g == "body" {
			body = i
		}
	}
	var v float64
	for i, q := range base.Quads {
		if int(base.QuadGroup[i]) != body {
			continue
		}
		p0, p1, p2, p3 := verts[q[0]], verts[q[1]], verts[q[2]], verts[q[3]]
		v += vec3.IProd(p0, vec3.CProd(p1, p2)) + vec3.IProd(p0, vec3.CProd(p2, p3))
	}
	return v / 6
}

// findSoles picks four points of each foot's sole at rest: the heel,
// the tip of the toes, and either side of the ball of the foot. They are
// the bottom of the skin the foot's bones move.
func (m *Model) findSoles(rd *ragdoll.Ragdoll, verts []vec3.T) error {
	s := m.skel
	for _, f := range []int{m.FootL, m.FootR} {
		var bottom []vec3.T
		lo := math.Inf(1)
		var pts []vec3.T
		for v, infl := range s.Weights {
			if v >= len(verts) || len(infl) == 0 {
				continue
			}
			best := infl[0]
			for _, w := range infl {
				if w.Weight > best.Weight {
					best = w
				}
			}
			if rd.PartOf(int(best.Bone)) == f {
				pts = append(pts, verts[v])
				lo = min(lo, verts[v][1])
			}
		}
		for _, p := range pts {
			if p[1] < lo+0.012 {
				bottom = append(bottom, p)
			}
		}
		if len(bottom) < 8 {
			return fmt.Errorf("biomech: %d points under %s", len(bottom), m.Parts[f].Name)
		}
		heel, toe := bottom[0], bottom[0]
		for _, p := range bottom {
			if p[2] < heel[2] {
				heel = p
			}
			if p[2] > toe[2] {
				toe = p
			}
		}
		// The ball: across the sole three quarters of the way forward.
		ball := heel[2] + 0.72*(toe[2]-heel[2])
		in, out := vec3.T{}, vec3.T{}
		first := true
		for _, p := range bottom {
			if math.Abs(p[2]-ball) > 0.02 {
				continue
			}
			if first || p[0] < in[0] {
				in = p
			}
			if first || p[0] > out[0] {
				out = p
			}
			first = false
		}
		if first {
			return fmt.Errorf("biomech: no ball of the foot under %s", m.Parts[f].Name)
		}
		m.Soles[f] = []vec3.T{heel, toe, in, out}
	}
	return nil
}

// findGrips puts each hand's grip half way from the wrist to the middle
// finger's knuckle.
func (m *Model) findGrips() error {
	s := m.skel
	for _, h := range []struct {
		part int
		side string
	}{{m.HandL, ".L"}, {m.HandR, ".R"}} {
		w, k := s.Bone("wrist"+h.side), s.Bone("finger3-1"+h.side)
		if w < 0 || k < 0 {
			return fmt.Errorf("biomech: no wrist or knuckle on side %s", h.side)
		}
		m.Grips[h.part] = vec3.MulVS(vec3.AddVV(m.joints[s.Bones[w].HeadJoint], m.joints[s.Bones[k].HeadJoint]), 0.5)
	}
	return nil
}

// findPalms picks four points of each hand's palm at rest, as Soles:
// the skin furthest out on the palm's side near the wrist, the thumb's
// root and the index and little fingers' knuckles. The palm's side is
// the one the thumb and the fingers' curl are on. Only the skin of the
// wrist and the palm's bones counts: the fingers bend apart from the
// hand.
func (m *Model) findPalms(verts []vec3.T) error {
	s := m.skel
	for _, h := range []struct {
		part int
		side string
	}{{m.HandL, ".L"}, {m.HandR, ".R"}} {
		at := func(name string, tail bool) (vec3.T, bool) {
			b := s.Bone(name + h.side)
			if b < 0 {
				return vec3.T{}, false
			}
			if tail {
				return m.joints[s.Bones[b].TailJoint], true
			}
			return m.joints[s.Bones[b].HeadJoint], true
		}
		w, ok1 := at("wrist", false)
		idx, ok2 := at("finger2-1", false)
		lit, ok3 := at("finger5-1", false)
		thumb, ok4 := at("finger1-1", false)
		tip, ok5 := at("finger3-3", true)
		if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 {
			return fmt.Errorf("biomech: missing a hand bone on side %s", h.side)
		}
		n := vec3.Normalize(vec3.CProd(vec3.SubVV(idx, w), vec3.SubVV(lit, w)))
		mid := vec3.MulVS(vec3.AddVV(idx, lit), 0.5)
		along := vec3.Normalize(vec3.SubVV(mid, w))
		curl := vec3.SubVV(vec3.SubVV(tip, w), vec3.MulVS(along, vec3.IProd(vec3.SubVV(tip, w), along)))
		if vec3.IProd(vec3.SubVV(thumb, mid), n)+vec3.IProd(curl, n) < 0 {
			n = vec3.MulVS(n, -1)
		}
		var skin []vec3.T
		for v, infl := range s.Weights {
			if v >= len(verts) || len(infl) == 0 {
				continue
			}
			best := infl[0]
			for _, wt := range infl {
				if wt.Weight > best.Weight {
					best = wt
				}
			}
			name := s.Bones[best.Bone].Name
			if m.partOf[best.Bone] == h.part && (strings.HasPrefix(name, "wrist") || strings.HasPrefix(name, "metacarpal")) {
				skin = append(skin, verts[v])
			}
		}
		var pts []vec3.T
		for _, a := range []vec3.T{w, thumb, idx, lit} {
			best, bestD := vec3.T{}, math.Inf(-1)
			for _, q := range skin {
				if vec3.SubVV(q, a).Norm() > 0.03 {
					continue
				}
				if d := vec3.IProd(vec3.SubVV(q, a), n); d > bestD {
					best, bestD = q, d
				}
			}
			if math.IsInf(bestD, -1) {
				return fmt.Errorf("biomech: no palm skin near a joint of hand %s", h.side)
			}
			pts = append(pts, best)
		}
		m.Soles[h.part], m.palmN[h.part] = pts, n
	}
	return nil
}

// Limbs are the parts that may be planted on the floor, in
// anim.Limbs' order: the feet, left and right, then the hands.
func (m *Model) Limbs() [4]int { return [4]int{m.FootL, m.FootR, m.HandL, m.HandR} }

// PartOf is the index of the part bone b moves with.
func (m *Model) PartOf(b int) int { return m.partOf[b] }

// Skeleton is the skeleton the model was made for.
func (m *Model) Skeleton() *mh.Skeleton { return m.skel }

// CenterOfMass is the body's centre of mass in the pose g (bone
// transforms from Skeleton.Solve).
func (m *Model) CenterOfMass(g []mh.Affine) vec3.T {
	var c vec3.T
	for _, p := range m.Parts {
		c = vec3.AddVV(c, vec3.MulVS(g[p.Root].Apply(p.Center), p.Mass))
	}
	return vec3.MulVS(c, 1/m.Mass)
}
