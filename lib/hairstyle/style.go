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

	"github.com/ahmedtd/vmath/vec3"
)

// Version is the style file's format version.
const Version = 5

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
	// Ties gather regions' hair: a ponytail.
	Ties []Tie `json:"ties,omitempty"`
}

// Tie gathers its regions' hair, combed along the scalp towards the UV
// point At, into a ring Radius (m) round, Length (m) further on: each
// strand passes through it as far down itself as it is along the scalp
// to At, and Length more. A tie of no length is a ponytail tied at the
// head; a longer one gathers the hair there and ties it lower down. A
// region is gathered by one tie at most.
type Tie struct {
	Regions []int      `json:"regions"`
	At      [2]float64 `json:"at"`
	Length  float64    `json:"length"`
	Radius  float64    `json:"radius"`
}

// A tie's bounds: its length and radius (m).
const (
	MaxTieLength               = 0.6
	MinTieRadius, MaxTieRadius = 0.003, 0.08
)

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
	// Volume is how much room the region's hair takes, 0 to 1 (version
	// 5): 0 lies flat and through other hair; 1 is big hair, its strands
	// taking MaxFill of their scalp's area across (docs/hairstyles.md,
	// volume).
	Volume float64 `json:"volume"`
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
func (c Cut) Plane(head vec3.T) (o, n vec3.T) {
	t, r := c.Tilt*math.Pi/180, c.Turn*math.Pi/180
	return vec3.AddVV(head, vec3.T{0, c.Height, 0}), vec3.T{math.Sin(t) * math.Sin(r), math.Cos(t), math.Sin(t) * math.Cos(r)}
}

// Above is how far p is above the cut (below it, negative).
func (c Cut) Above(head, p vec3.T) float64 {
	o, n := c.Plane(head)
	return vec3.IProd(vec3.SubVV(p, o), n)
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
		if !finite(r.Volume) || r.Volume < 0 || r.Volume > 1 {
			errs = append(errs, fmt.Errorf("region %d (%s): volume %v, want 0 to 1", ri, r.Name, r.Volume))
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
	tied := map[int]int{}
	for ti, t := range s.Ties {
		if !uv(t.At) {
			errs = append(errs, fmt.Errorf("tie %d: at %v outside the UV square", ti, t.At))
		}
		if !finite(t.Length) || t.Length < 0 || t.Length > MaxTieLength {
			errs = append(errs, fmt.Errorf("tie %d: length %v, want 0 to %v m", ti, t.Length, MaxTieLength))
		}
		if !finite(t.Radius) || t.Radius < MinTieRadius || t.Radius > MaxTieRadius {
			errs = append(errs, fmt.Errorf("tie %d: radius %v, want %v to %v m", ti, t.Radius, MinTieRadius, MaxTieRadius))
		}
		for _, ri := range t.Regions {
			switch other, dup := tied[ri]; {
			case ri < 0 || ri >= len(s.Regions):
				errs = append(errs, fmt.Errorf("tie %d: no region %d", ti, ri))
			case dup:
				errs = append(errs, fmt.Errorf("tie %d: region %d is tie %d's", ti, ri, other))
			default:
				tied[ri] = ti
			}
		}
	}
	return errors.Join(errs...)
}

// TieOf is the tie gathering region ri, or -1.
func (s *Style) TieOf(ri int) int {
	for ti, t := range s.Ties {
		for _, r := range t.Regions {
			if r == ri {
				return ti
			}
		}
	}
	return -1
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

// Keep is s with only the regions keep says, its ties' regions numbered
// as they are then (a tie keeps none of the others). s is not changed.
func (s *Style) Keep(keep func(ri int) bool) *Style {
	out := *s
	out.Regions = nil
	to := make([]int, len(s.Regions))
	for ri, r := range s.Regions {
		to[ri] = -1
		if keep(ri) {
			to[ri] = len(out.Regions)
			out.Regions = append(out.Regions, r)
		}
	}
	out.Ties = nil
	for _, t := range s.Ties {
		rs := t.Regions
		t.Regions = nil
		for _, ri := range rs {
			if ri >= 0 && ri < len(to) && to[ri] >= 0 {
				t.Regions = append(t.Regions, to[ri])
			}
		}
		out.Ties = append(out.Ties, t)
	}
	return &out
}
