// Package hairstyle grows hair on a body from a painted style
// (docs/hairstyles.md): regions of the scalp, painted in the skin's UV
// layout, each with a length and a colour. A few hundred guide strands
// are rooted in the regions and settled on the body at rest; thousands of
// render strands, interpolated from the guides, are drawn as cards.
//
// Growing is a pure function of the style and the body at rest. Drawing a
// frame takes the guides' points, however they were moved (skinned with
// the head, or simulated), and places the cards on them (Grown.Place, or
// figurerender's JobStrand on the GPU).
package hairstyle

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
)

// Version is the style file's format version.
const Version = 1

// Style is a hairstyle: painted regions of hair, and the crown they grow
// away from.
type Style struct {
	Version int    `json:"version"`
	Name    string `json:"name"`
	// Crown is the UV point the hair grows away from, along the scalp: a
	// whorl at the back of the crown for hair that falls naturally, the
	// front hairline for hair combed back.
	Crown   [2]float64 `json:"crown"`
	Regions []Region   `json:"regions"`
}

// Region is an area of hair: where it was painted, and its hair.
type Region struct {
	Name string `json:"name"`
	// Length is the strands' length, in meters.
	Length float64 `json:"length"`
	// Melanin is the colour: eumelanin and pheomelanin
	// (figure.HairColor).
	Melanin [2]float64 `json:"melanin"`
	// Strokes paint the region, in the skin's UV layout; Erase strokes
	// take paint away again. They are drawn in order: all of Strokes,
	// then all of Erase.
	Strokes []Stroke `json:"strokes"`
	Erase   []Stroke `json:"erase,omitempty"`
}

// Stroke is a painted polyline in UV, Radius wide either side.
type Stroke struct {
	Radius float64      `json:"radius"`
	Points [][2]float64 `json:"points"`
}

// Validate checks the style is one this package can grow.
func (s *Style) Validate() error {
	var errs []error
	if s.Version != Version {
		errs = append(errs, fmt.Errorf("version %d, want %d", s.Version, Version))
	}
	uv := func(p [2]float64) bool {
		return finite(p[0]) && finite(p[1]) && p[0] >= 0 && p[0] <= 1 && p[1] >= 0 && p[1] <= 1
	}
	if !uv(s.Crown) {
		errs = append(errs, fmt.Errorf("crown %v outside the UV square", s.Crown))
	}
	for ri, r := range s.Regions {
		if !finite(r.Length) || r.Length < MinLength || r.Length > MaxLength {
			errs = append(errs, fmt.Errorf("region %d (%s): length %v, want %v to %v m", ri, r.Name, r.Length, MinLength, MaxLength))
		}
		for _, m := range r.Melanin {
			if !finite(m) || m < 0 || m > 20 {
				errs = append(errs, fmt.Errorf("region %d (%s): melanin %v", ri, r.Name, r.Melanin))
				break
			}
		}
		for _, st := range append(append([]Stroke(nil), r.Strokes...), r.Erase...) {
			if !finite(st.Radius) || st.Radius <= 0 || st.Radius > 0.5 {
				errs = append(errs, fmt.Errorf("region %d (%s): stroke radius %v", ri, r.Name, st.Radius))
			}
			for _, p := range st.Points {
				if !uv(p) {
					errs = append(errs, fmt.Errorf("region %d (%s): stroke point %v outside the UV square", ri, r.Name, p))
					break
				}
			}
		}
	}
	return errors.Join(errs...)
}

// MinLength and MaxLength bound a region's strands' length (m).
const (
	MinLength = 0.01
	MaxLength = 1.2
)

func finite(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) }

// Parse reads a style file's contents and validates it.
func Parse(data []byte) (*Style, error) {
	var s Style
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	if err := s.Validate(); err != nil {
		return nil, err
	}
	return &s, nil
}

// Load reads and validates the style file at path.
func Load(path string) (*Style, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	s, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

// Marshal is the style's file contents.
func (s *Style) Marshal() ([]byte, error) {
	return json.MarshalIndent(s, "", "  ")
}
