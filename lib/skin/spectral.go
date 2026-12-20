// Package skin computes skin colour from physical pigment concentrations.
//
// The model is a two-layer skin: an epidermis holding melanin over a
// semi-infinite dermis holding blood. Absorption and scattering spectra
// follow Donner and Jensen, "A Spectral BSSRDF for Shading Human Skin"
// (EGSR 2006); hemoglobin extinction is Scott Prahl's tabulation
// (https://omlc.org/spectra/hemoglobin/). The layers are combined with
// Kubelka-Munk theory, which is cruder than Donner and Jensen's multipole
// diffusion but keeps the colour ordering right and is cheap enough to
// tabulate at run time. Spectra are integrated against Wyman, Sloan and
// Shirley's analytic fit of the CIE 1931 colour matching functions under a
// 6504 K blackbody (close to D65), and white-balanced so that a perfect
// reflector maps to linear sRGB (1, 1, 1).
//
// Melanosome absorption follows Jacques; bloodless tissue absorption is
// Saidi's power law, and a Gaussian carotenoid band supplies the yellow of
// fair skin. Fair skin (melanin 0.03, blood 0.02) lands near measured
// CIELAB values.
//
// The result is a diffuse albedo; specular reflection from the skin
// surface is the renderer's business.
//
// On top of the model: LUT tabulates it over log-spaced concentrations,
// Inverter maps photographed colours back to concentrations, and Layers
// bakes body textures from regional pigment maps (see tools/skinlayers)
// for a chosen gender, age, ethnicity and pigment offsets.
package skin

import "math"

// Params are skin pigment concentrations, as volume fractions.
type Params struct {
	// Melanin is the epidermal melanosome volume fraction: about 0.01
	// for very fair skin, 0.1 for medium and 0.3 or more for very dark.
	Melanin float64
	// Eumelanin is the fraction of melanin that is (brown-black)
	// eumelanin rather than (red-yellow) pheomelanin.
	Eumelanin float64
	// Hemoglobin is the dermal blood volume fraction: 0.005 (pale) to
	// 0.05 (flushed); 0.02 is typical.
	Hemoglobin float64
	// Oxygenation is the fraction of hemoglobin that is oxygenated.
	Oxygenation float64
}

// Typical values.
const (
	DefaultEumelanin   = 0.7
	DefaultOxygenation = 0.75
	// EpidermisMM is the epidermis thickness, in millimeters.
	EpidermisMM = 0.1
)

// Carotenoid (beta-carotene and bilirubin) absorption peaks, mm^-1. The
// band is modelled as a Gaussian at 470 nm; it supplies the yellow that
// fair skin shows but melanin alone does not. Calibrated so that fair skin
// (melanin 0.03, hemoglobin 0.02) lands near the measured CIELAB
// (68, 9, 17).
const (
	caroteneEpi  = 1.5
	caroteneDerm = 0.1
)

// Spectral sampling: 380 to 780 nm every 10 nm.
const (
	lambda0 = 380
	dLambda = 10
	nLambda = 41
)

// Molar extinction of hemoglobin, cm^-1/(mol/l), from Prahl's table.
var (
	hbO2 = [nLambda]float64{109564, 167748, 266232, 466840, 480360, 246072, 102580, 62816, 44480, 33209.2, 26629.2, 23684.4, 20932.8, 20035.2, 24202.4, 39956.8, 53236, 43016, 32613.2, 44496, 50104, 14400.8, 3200, 1506, 942, 610, 442, 368, 319.6, 294, 277.6, 276, 290, 314, 348, 390, 446, 518, 586, 650, 710}
	hb   = [nLambda]float64{145232, 167780, 223296, 303956, 407560, 528600, 413280, 103292, 23388.8, 16156.4, 14550, 16684, 20862, 25773.6, 31589.6, 39036.4, 46592, 53412, 53788, 45072, 37020, 28324.4, 14677.2, 9443.6, 6509.6, 5148.8, 4345.2, 3750.12, 3226.56, 2795.12, 2407.92, 2051.96, 1794.28, 1540.48, 1325.88, 1102.2, 1115.88, 1405.24, 1548.52, 1311.88, 1075.44}
)

// spectra holds everything that does not depend on Params, per sample.
type spectra struct {
	eumelanin, pheomelanin, baseline [nLambda]float64 // absorption, mm^-1
	carotene                         [nLambda]float64 // relative absorption
	oxy, deoxy                       [nLambda]float64 // whole blood absorption, mm^-1
	scatterEpi, scatterDerm          [nLambda]float64 // reduced scattering, mm^-1
	toRGB                            [nLambda][3]float64
}

var tables = func() *spectra {
	s := &spectra{}
	const bloodGPerL, hbGPerMol = 150.0, 64500.0
	var white [3]float64
	for i := range nLambda {
		l := float64(lambda0 + i*dLambda)
		// Jacques' melanosome absorption, cm^-1.
		s.eumelanin[i] = 6.6e11 * math.Pow(l, -3.33) / 10
		s.pheomelanin[i] = 2.9e14 * math.Pow(l, -4.75) / 10
		// Saidi's bloodless-dermis absorption, cm^-1.
		s.baseline[i] = 7.84e8 * math.Pow(l, -3.255) / 10
		s.carotene[i] = math.Exp(-0.5 * math.Pow((l-470)/30, 2))
		// cm^-1 to mm^-1.
		s.oxy[i] = math.Ln10 * hbO2[i] * bloodGPerL / hbGPerMol / 10
		s.deoxy[i] = math.Ln10 * hb[i] * bloodGPerL / hbGPerMol / 10
		s.scatterEpi[i] = 14.74*math.Pow(l, -0.22) + 2.2e11*math.Pow(l, -4)
		s.scatterDerm[i] = s.scatterEpi[i] / 2

		x, y, z := cie1931(l)
		e := planck(l, 6504)
		rgb := xyzToLinearSRGB(x*e, y*e, z*e)
		s.toRGB[i] = rgb
		for c := range 3 {
			white[c] += rgb[c]
		}
	}
	for i := range nLambda {
		for c := range 3 {
			s.toRGB[i][c] /= white[c]
		}
	}
	return s
}()

// Albedo returns the diffuse albedo of skin in linear sRGB.
func Albedo(p Params) [3]float64 {
	var rgb [3]float64
	for i := range nLambda {
		r := reflectance(p, i)
		for c := range 3 {
			rgb[c] += r * tables.toRGB[i][c]
		}
	}
	// Very dark skin can fall a hair outside the sRGB gamut.
	for c := range 3 {
		rgb[c] = min(max(rgb[c], 0), 1)
	}
	return rgb
}

// reflectance is the diffuse reflectance at spectral sample i.
func reflectance(p Params, i int) float64 {
	t := tables
	mel := p.Eumelanin*t.eumelanin[i] + (1-p.Eumelanin)*t.pheomelanin[i]
	aEpi := p.Melanin*mel + (1-p.Melanin)*t.baseline[i] + caroteneEpi*t.carotene[i]
	blood := p.Oxygenation*t.oxy[i] + (1-p.Oxygenation)*t.deoxy[i]
	aDerm := p.Hemoglobin*blood + (1-p.Hemoglobin)*t.baseline[i] + caroteneDerm*t.carotene[i]

	// Kubelka-Munk coefficients from the transport coefficients.
	km := func(absorb, scatter float64) (k, s float64) {
		return 2 * absorb, max(0.75*scatter-0.25*absorb, 1e-6)
	}
	kd, sd := km(aDerm, t.scatterDerm[i])
	ke, se := km(aEpi, t.scatterEpi[i])

	// Semi-infinite dermis.
	q := kd / sd
	rDerm := 1 + q - math.Sqrt(q*q+2*q)
	// Epidermis of finite thickness over it.
	a := 1 + ke/se
	b := math.Sqrt(a*a - 1)
	coth := 1 / math.Tanh(b*se*EpidermisMM)
	return (1 - rDerm*(a-b*coth)) / (a - rDerm + b*coth)
}

// cie1931 is the multi-lobe Gaussian fit of the CIE 1931 2-degree colour
// matching functions by Wyman, Sloan and Shirley (JCGT 2013).
func cie1931(l float64) (x, y, z float64) {
	g := func(mu, s1, s2 float64) float64 {
		s := s1
		if l >= mu {
			s = s2
		}
		t := (l - mu) / s
		return math.Exp(-0.5 * t * t)
	}
	x = 1.056*g(599.8, 37.9, 31.0) + 0.362*g(442.0, 16.0, 26.7) - 0.065*g(501.1, 20.4, 26.2)
	y = 0.821*g(568.8, 46.9, 40.5) + 0.286*g(530.9, 16.3, 31.1)
	z = 1.217*g(437.0, 11.8, 36.0) + 0.681*g(459.0, 26.0, 13.8)
	return
}

// planck is the relative spectral radiance of a blackbody (nm, K).
func planck(lnm, temp float64) float64 {
	const c2 = 1.4388e7 // nm K
	l := lnm / 560      // keep the numbers near 1
	return 1 / (l * l * l * l * l * (math.Exp(c2/(lnm*temp)) - 1))
}

func xyzToLinearSRGB(x, y, z float64) [3]float64 {
	return [3]float64{
		3.2406*x - 1.5372*y - 0.4986*z,
		-0.9689*x + 1.8758*y + 0.0415*z,
		0.0557*x - 0.2040*y + 1.0570*z,
	}
}
