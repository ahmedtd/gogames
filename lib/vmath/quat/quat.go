// Package quat is float64 quaternions for 3D rotations, to go with vec3
// and mat33.
package quat

import (
	"math"

	"github.com/ahmedtd/gogames/lib/vmath/mat33"
	"github.com/ahmedtd/gogames/lib/vmath/vec3"
)

// T is a quaternion x i + y j + z k + w, stored {x, y, z, w}. Unit
// quaternions are rotations.
type T [4]float64

func Identity() T { return T{0, 0, 0, 1} }

// AxisAngle is the rotation by angle radians about the unit vector axis.
func AxisAngle(axis vec3.T, angle float64) T {
	s, c := math.Sincos(angle / 2)
	return T{axis[0] * s, axis[1] * s, axis[2] * s, c}
}

// Vec is the vector part of q.
func (q T) Vec() vec3.T { return vec3.T{q[0], q[1], q[2]} }

// Mul is the Hamilton product a b: the rotation b, then a.
func Mul(a, b T) T {
	return T{
		a[3]*b[0] + a[0]*b[3] + a[1]*b[2] - a[2]*b[1],
		a[3]*b[1] - a[0]*b[2] + a[1]*b[3] + a[2]*b[0],
		a[3]*b[2] + a[0]*b[1] - a[1]*b[0] + a[2]*b[3],
		a[3]*b[3] - a[0]*b[0] - a[1]*b[1] - a[2]*b[2],
	}
}

// Conjugate is the inverse of a unit quaternion.
func Conjugate(q T) T { return T{-q[0], -q[1], -q[2], q[3]} }

func Dot(a, b T) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] + a[3]*b[3] }

func (q T) Norm() float64 { return math.Sqrt(Dot(q, q)) }

// Normalize scales q to unit length; the zero quaternion becomes the
// identity.
func Normalize(q T) T {
	n := q.Norm()
	if n == 0 {
		return Identity()
	}
	return T{q[0] / n, q[1] / n, q[2] / n, q[3] / n}
}

// Rotate rotates v by the unit quaternion q.
func Rotate(q T, v vec3.T) vec3.T {
	// v + 2w (u x v) + 2 u x (u x v), with u the vector part.
	u := q.Vec()
	t := vec3.MulVS(vec3.CProd(u, v), 2)
	return vec3.AddVV(vec3.AddVV(v, vec3.MulVS(t, q[3])), vec3.CProd(u, t))
}

// InvRotate rotates v by the inverse of the unit quaternion q.
func InvRotate(q T, v vec3.T) vec3.T { return Rotate(Conjugate(q), v) }

// Mat33 is the rotation matrix of the unit quaternion q (row major, for
// column vectors).
func Mat33(q T) mat33.T {
	x, y, z, w := q[0], q[1], q[2], q[3]
	return mat33.T{
		1 - 2*(y*y+z*z), 2 * (x*y - w*z), 2 * (x*z + w*y),
		2 * (x*y + w*z), 1 - 2*(x*x+z*z), 2 * (y*z - w*x),
		2 * (x*z - w*y), 2 * (y*z + w*x), 1 - 2*(x*x+y*y),
	}
}

// FromMat33 is the unit quaternion of the rotation matrix m, with w >= 0.
func FromMat33(m mat33.T) T {
	var q T
	switch tr := m[0] + m[4] + m[8]; {
	case tr > 0:
		s := math.Sqrt(tr+1) * 2
		q = T{(m[7] - m[5]) / s, (m[2] - m[6]) / s, (m[3] - m[1]) / s, s / 4}
	case m[0] > m[4] && m[0] > m[8]:
		s := math.Sqrt(1+m[0]-m[4]-m[8]) * 2
		q = T{s / 4, (m[1] + m[3]) / s, (m[2] + m[6]) / s, (m[7] - m[5]) / s}
	case m[4] > m[8]:
		s := math.Sqrt(1+m[4]-m[0]-m[8]) * 2
		q = T{(m[1] + m[3]) / s, s / 4, (m[5] + m[7]) / s, (m[2] - m[6]) / s}
	default:
		s := math.Sqrt(1+m[8]-m[0]-m[4]) * 2
		q = T{(m[2] + m[6]) / s, (m[5] + m[7]) / s, s / 4, (m[3] - m[1]) / s}
	}
	if q[3] < 0 {
		q = T{-q[0], -q[1], -q[2], -q[3]}
	}
	return Normalize(q)
}

// RotationVector is the axis times the angle (in [0, pi]) of the unit
// quaternion q: the logarithm map.
func RotationVector(q T) vec3.T {
	if q[3] < 0 {
		q = T{-q[0], -q[1], -q[2], -q[3]}
	}
	u := q.Vec()
	s := u.Norm()
	if s < 1e-12 {
		return vec3.MulVS(u, 2) // small-angle limit
	}
	return vec3.MulVS(u, 2*math.Atan2(s, q[3])/s)
}

// FromRotationVector is the rotation by |v| radians about v: the
// exponential map.
func FromRotationVector(v vec3.T) T {
	a := v.Norm()
	if a < 1e-12 {
		return Normalize(T{v[0] / 2, v[1] / 2, v[2] / 2, 1})
	}
	return AxisAngle(vec3.DivVS(v, a), a)
}

// Integrate turns q by the world-frame angular displacement d (angular
// velocity times time) to first order, renormalized: q + 1/2 [d, 0] q.
func Integrate(q T, d vec3.T) T {
	dq := Mul(T{d[0], d[1], d[2], 0}, q)
	return Normalize(T{q[0] + dq[0]/2, q[1] + dq[1]/2, q[2] + dq[2]/2, q[3] + dq[3]/2})
}

// Between is the shortest rotation taking unit vector a to unit vector b.
func Between(a, b vec3.T) T {
	c := vec3.IProd(a, b)
	if c < -1+1e-12 {
		// Opposite: any perpendicular axis.
		axis := vec3.CProd(a, vec3.T{1, 0, 0})
		if axis.Norm() < 1e-6 {
			axis = vec3.CProd(a, vec3.T{0, 1, 0})
		}
		return AxisAngle(vec3.Normalize(axis), math.Pi)
	}
	x := vec3.CProd(a, b)
	return Normalize(T{x[0], x[1], x[2], 1 + c})
}
