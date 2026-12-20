package makehuman

import "math"

// V3 is a 3-vector in float64.
type V3 [3]float64

func (a V3) Add(b V3) V3        { return V3{a[0] + b[0], a[1] + b[1], a[2] + b[2]} }
func (a V3) Sub(b V3) V3        { return V3{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }
func (a V3) Scale(s float64) V3 { return V3{a[0] * s, a[1] * s, a[2] * s} }
func (a V3) Dot(b V3) float64   { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func (a V3) Len() float64       { return math.Sqrt(a.Dot(a)) }
func (a V3) Cross(b V3) V3 {
	return V3{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}
func (a V3) Normalize() V3 {
	if l := a.Len(); l > 0 {
		return a.Scale(1 / l)
	}
	return a
}

// M3 is a row-major 3x3 matrix.
type M3 [9]float64

func Identity3() M3 { return M3{1, 0, 0, 0, 1, 0, 0, 0, 1} }

func (m M3) MulV(v V3) V3 {
	return V3{
		m[0]*v[0] + m[1]*v[1] + m[2]*v[2],
		m[3]*v[0] + m[4]*v[1] + m[5]*v[2],
		m[6]*v[0] + m[7]*v[1] + m[8]*v[2],
	}
}

func (m M3) Mul(n M3) M3 {
	var r M3
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			r[i*3+j] = m[i*3]*n[j] + m[i*3+1]*n[3+j] + m[i*3+2]*n[6+j]
		}
	}
	return r
}

func (m M3) Transpose() M3 {
	return M3{m[0], m[3], m[6], m[1], m[4], m[7], m[2], m[5], m[8]}
}

// AxisAngle returns the rotation by angle radians about unit axis a.
func AxisAngle(a V3, angle float64) M3 {
	a = a.Normalize()
	c, s := math.Cos(angle), math.Sin(angle)
	t := 1 - c
	x, y, z := a[0], a[1], a[2]
	return M3{
		t*x*x + c, t*x*y - s*z, t*x*z + s*y,
		t*x*y + s*z, t*y*y + c, t*y*z - s*x,
		t*x*z - s*y, t*y*z + s*x, t*z*z + c,
	}
}

// RotationBetween returns the smallest rotation taking unit vector a to b.
func RotationBetween(a, b V3) M3 {
	a, b = a.Normalize(), b.Normalize()
	ax := a.Cross(b)
	s := ax.Len()
	c := a.Dot(b)
	if s < 1e-12 {
		if c > 0 {
			return Identity3()
		}
		// Opposite: rotate pi about any perpendicular axis.
		p := V3{1, 0, 0}
		if math.Abs(a[0]) > 0.9 {
			p = V3{0, 1, 0}
		}
		return AxisAngle(a.Cross(p), math.Pi)
	}
	return AxisAngle(ax, math.Atan2(s, c))
}

// Affine is a rotation followed by a translation: p -> R p + T.
type Affine struct {
	R M3
	T V3
}

func IdentityAffine() Affine { return Affine{R: Identity3()} }

func (a Affine) Apply(p V3) V3 { return a.R.MulV(p).Add(a.T) }

// Then returns the transform that applies a, then b.
func (a Affine) Then(b Affine) Affine {
	return Affine{R: b.R.Mul(a.R), T: b.R.MulV(a.T).Add(b.T)}
}

// RotateAbout returns the rotation r about pivot.
func RotateAbout(r M3, pivot V3) Affine {
	return Affine{R: r, T: pivot.Sub(r.MulV(pivot))}
}
