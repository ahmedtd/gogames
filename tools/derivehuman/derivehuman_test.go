package main

import (
	"math"
	"slices"
	"testing"

	"github.com/ahmedtd/vmath/vec3"
)

func TestNaturalSort(t *testing.T) {
	got := []string{"1 (12).jpg", "1 (2).jpg", "1 (1).jpg", "set10", "set2"}
	slices.SortFunc(got, func(a, b string) int {
		if naturalLess(a, b) {
			return -1
		}
		if naturalLess(b, a) {
			return 1
		}
		return 0
	})
	want := []string{"1 (1).jpg", "1 (2).jpg", "1 (12).jpg", "set2", "set10"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestProjectionJacobian(t *testing.T) {
	cam := Camera{Yaw: 0.7, Roll: 0.03, Pitch: 0.1, Dist: 4, Ht: 1.1, F: 900, CX: 160, CY: 220}
	v := cam.view()
	p := vec3.T{0.12, 0.9, -0.05}
	jx, jy := v.jacobian(p)
	const h = 1e-6
	for k := 0; k < 3; k++ {
		q := p
		q[k] += h
		x1, y1, _ := v.project(q)
		x0, y0, _ := v.project(p)
		if dx := (x1 - x0) / h; math.Abs(dx-jx[k]) > 1e-3*max(1, math.Abs(dx)) {
			t.Errorf("dx/dp%d = %v, jacobian %v", k, dx, jx[k])
		}
		if dy := (y1 - y0) / h; math.Abs(dy-jy[k]) > 1e-3*max(1, math.Abs(dy)) {
			t.Errorf("dy/dp%d = %v, jacobian %v", k, dy, jy[k])
		}
	}
}

func TestSolveSPD(t *testing.T) {
	a := [][]float64{{4, 1, 0}, {1, 3, 1}, {0, 1, 2}}
	want := []float64{1, -2, 3}
	b := make([]float64, 3)
	for i := range a {
		for j := range a {
			b[i] += a[i][j] * want[j]
		}
	}
	got, ok := solveSPD(a, b)
	if !ok {
		t.Fatal("not SPD")
	}
	for i := range want {
		if math.Abs(got[i]-want[i]) > 1e-9 {
			t.Errorf("x[%d] = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestSequenceYawsMonotonic(t *testing.T) {
	// Costs with a clear minimum stepping +3 bins per frame.
	const K = 72
	costs := make([][]float64, 10)
	for i := range costs {
		costs[i] = make([]float64, K)
		for k := range costs[i] {
			costs[i][k] = 1
		}
		costs[i][(5+3*i)%K] = 0
	}
	yaws, _ := sequenceYaws(costs)
	for i, y := range yaws {
		want := wrapAngle(float64((5+3*i)%K) * 2 * math.Pi / K)
		if math.Abs(wrapAngle(y-want)) > 1e-9 {
			t.Errorf("frame %d: yaw %.1f, want %.1f", i, deg(y), deg(want))
		}
	}
}
