package makehuman

import "fmt"

// Macro holds MakeHuman-style macro parameters, each in [0, 1].
//
// The blending below follows the macrodetails target naming: each target
// names one corner of a grid over (gender, age, muscle, weight[, height,
// proportions]) and is weighted by the product of piecewise-linear
// interpolation weights along each axis.
type Macro struct {
	Gender float64 // 0 female, 1 male
	// Age anchors: 0 baby (1 y), 0.1875 child (11 y), 0.5 young (25 y), 1 old (90 y).
	Age    float64
	Muscle float64 // 0 min, 0.5 average, 1 max
	Weight float64 // 0 min, 0.5 average, 1 max
	// Height and Proportions are neutral at 0.5.
	Height      float64
	Proportions float64
	// African, Asian and Caucasian are normalized to sum to 1.
	African, Asian, Caucasian float64
	// BreastSize (cup) and BreastFirmness are neutral at 0.5. They only
	// affect the female side.
	BreastSize, BreastFirmness float64
}

// DefaultFemale is a young adult woman with average everything.
func DefaultFemale() Macro {
	return Macro{
		Gender: 0, Age: 0.5, Muscle: 0.5, Weight: 0.5, Height: 0.5, Proportions: 0.5,
		African: 1.0 / 3, Asian: 1.0 / 3, Caucasian: 1.0 / 3,
		BreastSize: 0.5, BreastFirmness: 0.5,
	}
}

// DefaultMale is MakeHuman's default male: DefaultFemale with Gender 1.
func DefaultMale() Macro {
	m := DefaultFemale()
	m.Gender = 1
	return m
}

type corner struct {
	name string
	w    float64
}

// interp returns the nonzero piecewise-linear weights of value x over the
// named anchors at the given positions.
func interp(x float64, names []string, at []float64) []corner {
	x = min(max(x, at[0]), at[len(at)-1])
	for i := 0; i+1 < len(at); i++ {
		if x <= at[i+1] {
			t := (x - at[i]) / (at[i+1] - at[i])
			var out []corner
			if t < 1 {
				out = append(out, corner{names[i], 1 - t})
			}
			if t > 0 {
				out = append(out, corner{names[i+1], t})
			}
			return out
		}
	}
	return []corner{{names[len(names)-1], 1}}
}

// signedPair returns weights for a value neutral at 0.5 with a target at
// each end: below 0.5 the lo target, above it the hi target.
func signedPair(x float64, lo, hi string) []corner {
	switch {
	case x < 0.5:
		return []corner{{lo, (0.5 - x) * 2}}
	case x > 0.5:
		return []corner{{hi, (x - 0.5) * 2}}
	}
	return nil
}

func (m Macro) axes() (gender, age, muscle, weight []corner) {
	gender = interp(m.Gender, []string{"female", "male"}, []float64{0, 1})
	age = interp(m.Age, []string{"baby", "child", "young", "old"}, []float64{0, 0.1875, 0.5, 1})
	muscle = interp(m.Muscle, []string{"minmuscle", "averagemuscle", "maxmuscle"}, []float64{0, 0.5, 1})
	weight = interp(m.Weight, []string{"minweight", "averageweight", "maxweight"}, []float64{0, 0.5, 1})
	return
}

// Targets returns the target files (relative to the data directory's
// targets/ folder) and weights for these macro values.
func (m Macro) Targets() map[string]float64 {
	out := map[string]float64{}
	add := func(name string, w float64) {
		if w > 1e-9 {
			out[name] += w
		}
	}
	gs, as, ms, ws := m.axes()

	rsum := m.African + m.Asian + m.Caucasian
	if rsum <= 0 {
		rsum = 1
	}
	races := []corner{{"african", m.African / rsum}, {"asian", m.Asian / rsum}, {"caucasian", m.Caucasian / rsum}}

	for _, g := range gs {
		for _, a := range as {
			for _, r := range races {
				add(fmt.Sprintf("macrodetails/%s-%s-%s.target", r.name, g.name, a.name), r.w*g.w*a.w)
			}
			for _, mu := range ms {
				for _, we := range ws {
					base := g.w * a.w * mu.w * we.w
					stem := fmt.Sprintf("%s-%s-%s-%s", g.name, a.name, mu.name, we.name)
					add("macrodetails/universal-"+stem+".target", base)
					for _, h := range signedPair(m.Height, "minheight", "maxheight") {
						add(fmt.Sprintf("macrodetails/height/%s-%s.target", stem, h.name), base*h.w)
					}
					for _, p := range signedPair(m.Proportions, "uncommonproportions", "idealproportions") {
						add(fmt.Sprintf("macrodetails/proportions/%s-%s.target", stem, p.name), base*p.w)
					}
					if g.name == "female" {
						cups := interp(m.BreastSize, []string{"mincup", "averagecup", "maxcup"}, []float64{0, 0.5, 1})
						firm := interp(m.BreastFirmness, []string{"minfirmness", "averagefirmness", "maxfirmness"}, []float64{0, 0.5, 1})
						for _, c := range cups {
							for _, f := range firm {
								if c.name == "averagecup" && f.name == "averagefirmness" {
									continue // the neutral breast has no target
								}
								add(fmt.Sprintf("breast/%s-%s-%s.target", stem, c.name, f.name), base*c.w*f.w)
							}
						}
					}
				}
			}
		}
	}
	return out
}

// AgeYears maps the Age macro to years, between MakeHuman's anchors.
func AgeYears(a float64) float64 {
	switch {
	case a < 0.1875:
		return 1 + a/0.1875*10
	case a < 0.5:
		return 11 + (a-0.1875)/(0.5-0.1875)*14
	default:
		return 25 + (a-0.5)/0.5*65
	}
}
