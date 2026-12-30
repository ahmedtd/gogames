package makehuman

import (
	"math"

	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// AxisAngle returns the rotation by angle radians about unit axis a.
func AxisAngle(a vec3.T, angle float64) mat33.T {
	a = vec3.Normalize(a)
	c, s := math.Cos(angle), math.Sin(angle)
	t := 1 - c
	x, y, z := a[0], a[1], a[2]
	return mat33.T{
		t*x*x + c, t*x*y - s*z, t*x*z + s*y,
		t*x*y + s*z, t*y*y + c, t*y*z - s*x,
		t*x*z - s*y, t*y*z + s*x, t*z*z + c,
	}
}

// RotationBetween returns the smallest rotation taking unit vector a to b.
func RotationBetween(a, b vec3.T) mat33.T {
	a, b = vec3.Normalize(a), vec3.Normalize(b)
	ax := vec3.CProd(a, b)
	s := ax.Norm()
	c := vec3.IProd(a, b)
	if s < 1e-12 {
		if c > 0 {
			return mat33.Identity()
		}
		// Opposite: rotate pi about any perpendicular axis.
		p := vec3.T{1, 0, 0}
		if math.Abs(a[0]) > 0.9 {
			p = vec3.T{0, 1, 0}
		}
		return AxisAngle(vec3.CProd(a, p), math.Pi)
	}
	return AxisAngle(ax, math.Atan2(s, c))
}

// Affine is a rotation followed by a translation: p -> R p + T.
type Affine struct {
	R mat33.T
	T vec3.T
}

func IdentityAffine() Affine { return Affine{R: mat33.Identity()} }

func (a Affine) Apply(p vec3.T) vec3.T { return vec3.AddVV(mat33.MulMV(a.R, p), a.T) }

// Then returns the transform that applies a, then b.
func (a Affine) Then(b Affine) Affine {
	return Affine{R: mat33.MulMM(b.R, a.R), T: vec3.AddVV(mat33.MulMV(b.R, a.T), b.T)}
}

// RotateAbout returns the rotation r about pivot.
func RotateAbout(r mat33.T, pivot vec3.T) Affine {
	return Affine{R: r, T: vec3.SubVV(pivot, mat33.MulMV(r, pivot))}
}
