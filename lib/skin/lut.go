package skin

import "math"

// The LUT axes are logarithmic in pigment concentration, so scaling a
// concentration (a regional map: "this texel has 1.8x the melanin") is a
// constant offset in LUT coordinates.
const (
	MelaninMin, MelaninMax       = 0.003, 0.4
	HemoglobinMin, HemoglobinMax = 0.002, 0.15
)

// MelaninCoord and HemoglobinCoord map a concentration to a LUT
// coordinate in [0, 1] (clamped).
func MelaninCoord(c float64) float64 { return logCoord(c, MelaninMin, MelaninMax) }

func HemoglobinCoord(c float64) float64 { return logCoord(c, HemoglobinMin, HemoglobinMax) }

// MelaninAt and HemoglobinAt invert MelaninCoord and HemoglobinCoord.
func MelaninAt(u float64) float64 { return logAt(u, MelaninMin, MelaninMax) }

func HemoglobinAt(v float64) float64 { return logAt(v, HemoglobinMin, HemoglobinMax) }

// MelaninLogRange and HemoglobinLogRange are the natural-log spans of the
// axes: a concentration ratio r moves a coordinate by ln(r)/range.
var (
	MelaninLogRange    = math.Log(MelaninMax / MelaninMin)
	HemoglobinLogRange = math.Log(HemoglobinMax / HemoglobinMin)
)

func logCoord(c, lo, hi float64) float64 {
	return min(max(math.Log(c/lo)/math.Log(hi/lo), 0), 1)
}

func logAt(u, lo, hi float64) float64 { return lo * math.Pow(hi/lo, u) }

// LUT tabulates Albedo over melanin (u, columns) and hemoglobin (v, rows)
// for fixed eumelanin and oxygenation fractions.
type LUT struct {
	N                      int
	Eumelanin, Oxygenation float64
	RGB                    [][3]float64 // row-major, v*N + u, linear sRGB
}

// NewLUT tabulates an n x n LUT.
func NewLUT(n int, eumelanin, oxygenation float64) *LUT {
	l := &LUT{N: n, Eumelanin: eumelanin, Oxygenation: oxygenation, RGB: make([][3]float64, n*n)}
	for j := range n {
		for i := range n {
			l.RGB[j*n+i] = Albedo(Params{
				Melanin:     MelaninAt(float64(i) / float64(n-1)),
				Eumelanin:   eumelanin,
				Hemoglobin:  HemoglobinAt(float64(j) / float64(n-1)),
				Oxygenation: oxygenation,
			})
		}
	}
	return l
}

// SRGB8 returns the LUT as 8-bit sRGB-encoded RGBA, row-major: ready for
// an sRGB texture, whose sampling decodes back to linear.
func (l *LUT) SRGB8() []byte {
	out := make([]byte, 0, 4*len(l.RGB))
	for _, c := range l.RGB {
		for k := range 3 {
			out = append(out, uint8(math.Round(255*EncodeSRGB(min(max(c[k], 0), 1)))))
		}
		out = append(out, 255)
	}
	return out
}

// EncodeSRGB and DecodeSRGB convert between linear and sRGB-encoded
// values in [0, 1].
func EncodeSRGB(c float64) float64 {
	if c <= 0.0031308 {
		return 12.92 * c
	}
	return 1.055*math.Pow(c, 1/2.4) - 0.055
}

func DecodeSRGB(c float64) float64 {
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}
