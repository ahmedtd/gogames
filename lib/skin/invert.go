package skin

import (
	"math"
	"sync"
)

// Inverter maps colours back through the model to pigment concentrations.
//
// A photographed texel is the skin albedo times some brightness k that the
// model does not explain: lighting, baked occlusion, the camera. Invert
// finds the LUT cell whose colour best matches the texel in log space up to
// that factor: chroma alone separates melanin from blood well enough.
type Inverter struct {
	lut *LUT
	log [][3]float64
	// Weight pulls log k towards zero, relative to one channel's squared
	// log error. It is zero by default: any pull trades shading for
	// pigment.
	Weight float64

	mu   sync.Mutex
	memo map[[3]uint8]Inversion
}

// Inversion is the result of inverting one colour.
type Inversion struct {
	// U and V are LUT coordinates (melanin, hemoglobin), in [0, 1].
	U, V float64
	// LogK is the natural log of the unexplained brightness factor.
	LogK float64
}

// NewInverter builds an inverter over l.
func NewInverter(l *LUT) *Inverter {
	inv := &Inverter{lut: l, log: make([][3]float64, len(l.RGB)), memo: map[[3]uint8]Inversion{}}
	for i, c := range l.RGB {
		for k := range 3 {
			inv.log[i][k] = math.Log(max(c[k], 1e-4))
		}
	}
	return inv
}

// InvertSRGB8 inverts an 8-bit sRGB colour. Results are memoized, and it
// is safe for concurrent use.
func (inv *Inverter) InvertSRGB8(c [3]uint8) Inversion {
	inv.mu.Lock()
	r, ok := inv.memo[c]
	inv.mu.Unlock()
	if ok {
		return r
	}
	var lin [3]float64
	for k := range 3 {
		lin[k] = DecodeSRGB(float64(c[k]) / 255)
	}
	r = inv.Invert(lin)
	inv.mu.Lock()
	inv.memo[c] = r
	inv.mu.Unlock()
	return r
}

// Invert inverts a linear sRGB colour.
func (inv *Inverter) Invert(c [3]float64) Inversion {
	var x [3]float64
	for k := range 3 {
		x[k] = math.Log(max(c[k], 1e-4))
	}
	n := inv.lut.N
	cost := func(i int) (c, t float64) {
		a := inv.log[i]
		d0, d1, d2 := x[0]-a[0], x[1]-a[1], x[2]-a[2]
		t = (d0 + d1 + d2) / (3 + inv.Weight)
		e0, e1, e2 := d0-t, d1-t, d2-t
		return e0*e0 + e1*e1 + e2*e2 + inv.Weight*t*t, t
	}
	best, bestCost, bestT := 0, math.Inf(1), 0.0
	for i := range inv.log {
		if c, t := cost(i); c < bestCost {
			best, bestCost, bestT = i, c, t
		}
	}
	// Refine below the cell size with a parabola through each axis's
	// neighbours.
	bu, bv := best%n, best/n
	refine := func(b, stride, lim int) float64 {
		if b == 0 || b == lim {
			return 0
		}
		cm, _ := cost(best - stride)
		cp, _ := cost(best + stride)
		den := cm - 2*bestCost + cp
		if den <= 0 {
			return 0
		}
		return min(max(0.5*(cm-cp)/den, -0.5), 0.5)
	}
	du, dv := refine(bu, 1, n-1), refine(bv, n, n-1)
	return Inversion{
		U:    (float64(bu) + du) / float64(n-1),
		V:    (float64(bv) + dv) / float64(n-1),
		LogK: bestT,
	}
}
