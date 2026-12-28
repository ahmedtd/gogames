package main

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/ahmedtd/gogames/lib/hairstyle"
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

// TestGrownChoice: the Hair (Simulated) mode lists the checked-in grown
// styles, loads one by name in place of a MakeHuman style, makes a new
// style for each edit (the workers read the old), and saves it.
func TestGrownChoice(t *testing.T) {
	v := &viewer{}
	g := &v.hair.grown
	if err := g.listGrown("../../" + defaultHairstyleDir); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(g.names, "long") || !slices.Contains(g.names, "short") {
		t.Fatalf("styles %q", g.names)
	}
	v.hair.sel[0] = "long01"
	if err := v.loadGrown("../../" + defaultHairstyleDir + "/long.json"); err != nil {
		t.Fatal(err)
	}
	if g.st == nil || g.st.Name != "long" || v.hair.sel[0] != "" || g.gen != 1 {
		t.Fatalf("loaded %v, MakeHuman style %q, generation %d", g.st, v.hair.sel[0], g.gen)
	}
	old := g.st
	st := *old
	st.Regions = slices.Clone(st.Regions)
	st.Regions[0].Length = 0.2
	v.editGrown(&st)
	if old.Regions[0].Length != 0.4 || !g.edited || g.gen != 2 {
		t.Fatalf("edit: old length %v, edited %v, generation %d", old.Regions[0].Length, g.edited, g.gen)
	}
	g.path = filepath.Join(t.TempDir(), "long.json")
	if err := v.saveGrown(); err != nil {
		t.Fatal(err)
	}
	back, err := hairstyle.Load(g.path)
	if err != nil || back.Regions[0].Length != 0.2 || g.edited {
		t.Fatalf("saved: %v, length %v, edited %v", err, back.Regions[0].Length, g.edited)
	}
	for _, name := range []string{"simhair", "Hair (Simulated)"} {
		if m, ok := modeByName(name); !ok || m != modeGrown {
			t.Errorf("mode %q: %v %v", name, m, ok)
		}
	}
}
