package main

import (
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/vec3"
)

// shapeParam is one named body-shape control.
//
// Macro controls are in [0, 1] with 0.5 neutral, as in MakeHuman. Modifier
// controls are in [-1, 1] with 0 neutral: negative weights the decr target,
// positive the incr target.
type shapeParam struct {
	Name       string
	Lo, Hi     float64
	Neutral    float64
	Sigma      float64 // prior standard deviation
	Decr, Incr string  // modifier targets, relative to targets/
}

// The leading macro controls, in order.
const (
	pMuscle = iota
	pWeight
	pBreastSize
	pBreastFirmness
	pProportions
	numMacro
)

func macroParam(name string) shapeParam {
	return shapeParam{Name: name, Lo: 0, Hi: 1, Neutral: 0.5, Sigma: 0.35}
}

func modParam(name, decr, incr string, sigma float64) shapeParam {
	return shapeParam{Name: name, Lo: -1, Hi: 1, Neutral: 0, Sigma: sigma, Decr: decr, Incr: incr}
}

// measure is a measure-<name>-decr/incr modifier pair.
func measure(name string) shapeParam {
	return modParam("measure/"+name, "measure/measure-"+name+"-decr.target", "measure/measure-"+name+"-incr.target", 0.5)
}

func pair(group, name, decr, incr string) shapeParam {
	return modParam(group+"/"+name, group+"/"+name+"-"+decr+".target", group+"/"+name+"-"+incr+".target", 0.5)
}

// femaleShapeSpace lists the controls fitted for a young adult woman. Height
// is left out: these photos don't fix absolute scale.
func femaleShapeSpace() []shapeParam {
	ps := []shapeParam{
		macroParam("macro/muscle"),
		macroParam("macro/weight"),
		macroParam("macro/breast-size"),
		macroParam("macro/breast-firmness"),
		macroParam("macro/proportions"),
	}
	for _, n := range []string{
		"shoulder-dist", "bust-circ", "underbust-circ", "waist-circ", "hips-circ",
		"frontchest-dist", "napetowaist-dist", "waisttohip-dist",
		"neck-circ", "neck-height",
		"upperarm-circ", "upperarm-length", "lowerarm-length",
		"thigh-circ", "knee-circ", "calf-circ", "ankle-circ",
		"upperleg-height", "lowerleg-height",
	} {
		ps = append(ps, measure(n))
	}
	ps = append(ps,
		pair("buttocks", "buttocks-volume", "decr", "incr"),
		pair("hip", "hip-scale-depth", "decr", "incr"),
		pair("hip", "hip-scale-horiz", "decr", "incr"),
		pair("hip", "hip-waist", "down", "up"),
		pair("torso", "torso-scale-depth", "decr", "incr"),
		pair("torso", "torso-scale-horiz", "decr", "incr"),
		pair("torso", "torso-vshape", "decr", "incr"),
		pair("stomach", "stomach-pregnant", "decr", "incr"),
		pair("breast", "breast-dist", "decr", "incr"),
		pair("breast", "breast-point", "decr", "incr"),
		pair("breast", "breast-trans", "down", "up"),
		pair("breast", "breast-volume-vert", "down", "up"),
	)
	return ps
}

// weights returns the target weights for control values s.
func shapeWeights(ps []shapeParam, s []float64) map[string]float64 {
	mac := mh.DefaultFemale()
	mac.Muscle = s[pMuscle]
	mac.Weight = s[pWeight]
	mac.BreastSize = s[pBreastSize]
	mac.BreastFirmness = s[pBreastFirmness]
	mac.Proportions = s[pProportions]
	w := mac.Targets()
	for k := numMacro; k < len(ps); k++ {
		switch v := s[k]; {
		case v < 0:
			w[ps[k].Decr] += -v
		case v > 0:
			w[ps[k].Incr] += v
		}
	}
	return w
}

func neutralShape(ps []shapeParam) []float64 {
	s := make([]float64, len(ps))
	for k, p := range ps {
		s[k] = p.Neutral
	}
	return s
}

func clampShape(ps []shapeParam, s []float64) {
	for k, p := range ps {
		s[k] = min(max(s[k], p.Lo), p.Hi)
	}
}

// shapeDerivatives returns, per control, the derivative of every vertex
// position with respect to it, by central differences of the (piecewise
// linear) target weights.
func shapeDerivatives(m *mh.Model, ps []shapeParam, s []float64) ([][]vec3.T, error) {
	const h = 0.02
	n := m.BodyVerts
	out := make([][]vec3.T, len(ps))
	for k, p := range ps {
		lo, hi := max(s[k]-h, p.Lo), min(s[k]+h, p.Hi)
		sl, sh := append([]float64(nil), s...), append([]float64(nil), s...)
		sl[k], sh[k] = lo, hi
		wl, wh := shapeWeights(ps, sl), shapeWeights(ps, sh)
		d := make([]vec3.T, n)
		inv := 1 / (hi - lo)
		for name := range union(wl, wh) {
			dw := (wh[name] - wl[name]) * inv
			if dw == 0 {
				continue
			}
			t, err := m.Target(name)
			if err != nil {
				return nil, err
			}
			for j, i := range t.Index {
				if int(i) < n {
					d[i] = vec3.AddVV(d[i], vec3.MulVS(t.Delta[j], dw))
				}
			}
		}
		out[k] = d
	}
	return out, nil
}

func union(a, b map[string]float64) map[string]bool {
	u := map[string]bool{}
	for k := range a {
		u[k] = true
	}
	for k := range b {
		u[k] = true
	}
	return u
}
