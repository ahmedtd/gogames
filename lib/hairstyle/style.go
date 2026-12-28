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

	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// Version is the style file's format version.
const Version = 3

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
	// Scalp is how far the skin under the region takes its hair's
	// colour, 0 to 1: about 0.9 for a head of hair, so the scalp seen
	// between the cards is the hair's; 0 for body hair, over skin that
	// shows as it is.
	Scalp float64 `json:"scalp"`
	// Strokes paint the region, in the skin's UV layout, in order: an
	// erase stroke takes away what the strokes before it painted.
	Strokes []Stroke `json:"strokes"`
	// Cuts trim the region's hair, as it lies at rest, where it first
	// passes below any of them.
	Cuts []Cut `json:"cuts,omitempty"`
}

// Cut is a plane the hair is cut at, as it lies on the body at rest:
// through the point Height (m) above the head's middle, level when Tilt
// is 0. Tilt (degrees) lowers it towards the front, or with Turn
// (degrees, about the vertical) towards the figure's left at 90, the
// back at 180, and so on.
type Cut struct {
	Height float64 `json:"height"`
	Tilt   float64 `json:"tilt"`
	Turn   float64 `json:"turn"`
}

// MaxTilt bounds a cut's tilt (degrees): steeper, it would not hang
// below the head.
const MaxTilt = 80

// Plane is the cut's point and normal (up, into the hair kept) about a
// head's middle at head; the body faces +z, its left is +x.
func (c Cut) Plane(head mh.V3) (o, n mh.V3) {
	t, r := c.Tilt*math.Pi/180, c.Turn*math.Pi/180
	return head.Add(mh.V3{0, c.Height, 0}), mh.V3{math.Sin(t) * math.Sin(r), math.Cos(t), math.Sin(t) * math.Cos(r)}
}

// Above is how far p is above the cut (below it, negative).
func (c Cut) Above(head, p mh.V3) float64 {
	o, n := c.Plane(head)
	return p.Sub(o).Dot(n)
}

// Stroke is a painted polyline in UV, Radius wide either side; or, with
// Erase, one that takes paint away.
type Stroke struct {
	Radius float64      `json:"radius"`
	Points [][2]float64 `json:"points"`
	Erase  bool         `json:"erase,omitempty"`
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
		if !finite(r.Scalp) || r.Scalp < 0 || r.Scalp > 1 {
			errs = append(errs, fmt.Errorf("region %d (%s): scalp %v, want 0 to 1", ri, r.Name, r.Scalp))
		}
		for _, c := range r.Cuts {
			if !finite(c.Height) || math.Abs(c.Height) > 1 || !finite(c.Tilt) || math.Abs(c.Tilt) > MaxTilt || !finite(c.Turn) {
				errs = append(errs, fmt.Errorf("region %d (%s): cut %+v", ri, r.Name, c))
			}
		}
		for _, st := range r.Strokes {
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
