package quat

import (
	"math"
	"testing"

	"github.com/ahmedtd/gogames/lib/vmath/mat33"
	"github.com/ahmedtd/gogames/lib/vmath/vec3"
)

func near(a, b vec3.T) bool { return vec3.SubVV(a, b).Norm() < 1e-9 }

func TestRotate(t *testing.T) {
	q := AxisAngle(vec3.T{0, 0, 1}, math.Pi/2)
	if got := Rotate(q, vec3.T{1, 0, 0}); !near(got, vec3.T{0, 1, 0}) {
		t.Errorf("rotate x by 90 about z = %v", got)
	}
	if got := mat33.MulMV(Mat33(q), vec3.T{1, 0, 0}); !near(got, vec3.T{0, 1, 0}) {
		t.Errorf("matrix rotate = %v", got)
	}
	if got := InvRotate(q, vec3.T{0, 1, 0}); !near(got, vec3.T{1, 0, 0}) {
		t.Errorf("inverse rotate = %v", got)
	}
}

func TestRoundTrips(t *testing.T) {
	for _, q := range []T{
		Identity(),
		AxisAngle(vec3.Normalize(vec3.T{1, 2, 3}), 0.7),
		AxisAngle(vec3.Normalize(vec3.T{-1, 0.5, 0.2}), 2.9),
		AxisAngle(vec3.T{1, 0, 0}, math.Pi),
		AxisAngle(vec3.T{0, 1, 0}, -3),
	} {
		p := FromMat33(Mat33(q))
		if math.Abs(math.Abs(Dot(p, q))-1) > 1e-9 {
			t.Errorf("FromMat33(Mat33(%v)) = %v", q, p)
		}
		r := FromRotationVector(RotationVector(q))
		if math.Abs(math.Abs(Dot(r, q))-1) > 1e-9 {
			t.Errorf("exp(log(%v)) = %v", q, r)
		}
	}
}

func TestMulOrder(t *testing.T) {
	a := AxisAngle(vec3.T{0, 0, 1}, math.Pi/2)
	b := AxisAngle(vec3.T{1, 0, 0}, math.Pi/2)
	v := vec3.T{0, 1, 0}
	if got, want := Rotate(Mul(a, b), v), Rotate(a, Rotate(b, v)); !near(got, want) {
		t.Errorf("Mul(a, b) = %v, want b then a = %v", got, want)
	}
}

func TestIntegrate(t *testing.T) {
	w := vec3.T{0.3, -1.2, 0.5}
	q := Identity()
	const n = 10000
	for range n {
		q = Integrate(q, vec3.MulVS(w, 1.0/n))
	}
	if got := RotationVector(q); vec3.SubVV(got, w).Norm() > 1e-4 {
		t.Errorf("integrated %v, want %v", got, w)
	}
}

func TestBetween(t *testing.T) {
	for _, c := range [][2]vec3.T{
		{{1, 0, 0}, {0, 1, 0}},
		{{0, 0, 1}, vec3.Normalize(vec3.T{1, 1, 1})},
		{{0, 1, 0}, {0, -1, 0}},
	} {
		if got := Rotate(Between(c[0], c[1]), c[0]); !near(got, c[1]) {
			t.Errorf("Between(%v, %v) takes a to %v", c[0], c[1], got)
		}
	}
}
