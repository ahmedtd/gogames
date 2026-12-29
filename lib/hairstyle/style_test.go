package hairstyle

import (
	"slices"
	"testing"
)

// TestKeep drops a region from a style with two ties: the ties' regions
// are renumbered, and the dropped one leaves its tie.
func TestKeep(t *testing.T) {
	s := &Style{Regions: []Region{{Name: "a"}, {Name: "b"}, {Name: "c"}},
		Ties: []Tie{{Regions: []int{0, 2}}, {Regions: []int{1}}}}
	k := s.Keep(func(ri int) bool { return ri != 1 })
	if len(k.Regions) != 2 || k.Regions[0].Name != "a" || k.Regions[1].Name != "c" {
		t.Fatalf("regions %v, want a and c", k.Regions)
	}
	if len(k.Ties) != 2 || !slices.Equal(k.Ties[0].Regions, []int{0, 1}) || len(k.Ties[1].Regions) != 0 {
		t.Fatalf("ties %v, want [0 1] and none", k.Ties)
	}
	if !slices.Equal(s.Ties[0].Regions, []int{0, 2}) || len(s.Regions) != 3 {
		t.Fatalf("the style kept from changed: %v", s)
	}
}
