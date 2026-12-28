package main

import (
	"testing"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// TestHairChoice: the Hair mode lists the vendored styles, and -hair and
// -haircolor pick them and the colour, refusing unknown ones.
func TestHairChoice(t *testing.T) {
	dir, err := mh.FindDataDir()
	if err != nil {
		t.Skip(err)
	}
	h, err := newHairState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.names[0]) != 10 || len(h.names[1]) != 12 || len(h.names[2]) != 4 {
		t.Fatalf("%d hairstyles, %d eyebrows, %d eyelashes", len(h.names[0]), len(h.names[1]), len(h.names[2]))
	}
	if err := h.parseHair("long01,,eyelashes02", "red"); err != nil {
		t.Fatal(err)
	}
	if h.sel != [3]string{"long01", "", "eyelashes02"} || !h.dirty {
		t.Errorf("chose %q (dirty %v)", h.sel, h.dirty)
	}
	if h.eu != 0.05 || h.pheo != 3.2 {
		t.Errorf("red is eumelanin %g, pheomelanin %g", h.eu, h.pheo)
	}
	if err := h.parseHair("", "1.5,0.5"); err != nil || h.eu != 1.5 || h.pheo != 0.5 {
		t.Errorf("1.5,0.5: %v, %g %g", err, h.eu, h.pheo)
	}
	for _, bad := range [][2]string{{"nosuchstyle", ""}, {"a,b,c,d", ""}, {"", "green"}} {
		if err := h.parseHair(bad[0], bad[1]); err == nil {
			t.Errorf("-hair %q -haircolor %q: no error", bad[0], bad[1])
		}
	}
	if m, ok := modeByName("hair"); !ok || m != modeHair {
		t.Errorf("mode hair: %v %v", m, ok)
	}
}
