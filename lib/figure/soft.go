package figure

import (
	"math"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/gogames/lib/physics"
	"github.com/ahmedtd/gogames/lib/ragdoll"
	"github.com/ahmedtd/vmath/vec3"
)

const (
	// softWeight is the least weight a soft-tissue bone has on the skin
	// its sphere is fitted to.
	softWeight = 0.3
	// gluteScale shrinks the buttocks' spheres: fitted whole, they stand
	// out past the skin round the buttocks' sides and push a skirt out
	// there.
	gluteScale = 0.85
)

// SoftSphere is a sphere round the skin a soft-tissue bone moves, at
// rest: drapes collide with it, as the ragdoll's capsules leave the
// breasts and buttocks out.
type SoftSphere struct {
	Bone   int
	Center vec3.T
	Radius float64
}

// SoftSpheres fits a sphere to each breast and buttock of the rest body
// (its base mesh's vertices), by least squares to the skin the bone
// moves (its weight at least softWeight): that skin is a cap of the
// tissue's round.
func SoftSpheres(model *mh.Model, rest []mh.V3) []SoftSphere {
	s := model.Skeleton
	var out []SoftSphere
	for _, t := range []struct {
		name  string
		scale float64
	}{{"breast.L", 1}, {"breast.R", 1}, {"glute.L", gluteScale}, {"glute.R", gluteScale}} {
		b := s.Bone(t.name)
		if b < 0 {
			continue
		}
		var pts []vec3.T
		for vi, ws := range s.Weights[:min(len(s.Weights), model.BodyVerts)] {
			for _, w := range ws {
				if int(w.Bone) == b && w.Weight >= softWeight {
					pts = append(pts, vec3.T(rest[vi]))
				}
			}
		}
		if c, r, ok := FitSphere(pts); ok && r < 0.2 {
			out = append(out, SoftSphere{Bone: b, Center: c, Radius: r * t.scale})
		}
	}
	return out
}

// FitSphere is the least-squares sphere through pts: |p|^2 = 2 c.p + k,
// with r^2 = k + |c|^2.
func FitSphere(pts []vec3.T) (vec3.T, float64, bool) {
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

// BodyColliders are what drapes and hair collide with on a body posed by
// xf: its ragdoll's capsules, then spheres (capsules of no length) round
// its soft tissue, which the capsules leave out.
func BodyColliders(rd *ragdoll.Ragdoll, soft []SoftSphere, xf []mh.Affine) []physics.Capsule {
	caps := rd.Capsules(xf)
	for _, sp := range soft {
		p := vec3.T(xf[sp.Bone].Apply(mh.V3(sp.Center)))
		caps = append(caps, physics.Capsule{P0: p, P1: p, Radius: sp.Radius})
	}
	return caps
}
