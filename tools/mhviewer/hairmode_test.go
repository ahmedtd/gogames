package main

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/ahmedtd/gogames/lib/clothing"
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
	v.editGrown(&st, "")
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

// hairDrag drags a button (right: the right one) from a to b in steps.
func hairDrag(v *viewer, a, b [2]float64, right bool) {
	for i := 0; i <= 6; i++ {
		f := float64(i) / 6
		p := [2]float64{a[0] + f*(b[0]-a[0]), a[1] + f*(b[1]-a[1])}
		v.hairPointer(p, true, !right, right, i == 0 && !right, i == 0 && right)
	}
	v.hairPointer(b, true, false, false, false, false)
}

// TestHairPaint: the Hair (Simulated) mode's tools paint, erase,
// mirror and place the crown as edits of the style, which undo and redo;
// regions are added and removed, hidden ones not grown; the masks are
// shaded where painted; Save as names the style for its file.
func TestHairPaint(t *testing.T) {
	surf := femaleSurface(t)
	v := &viewer{}
	v.wear = newWardrobe([]*clothing.Surface{surf})
	g := &v.hair.grown
	e := &g.ed
	g.dir = t.TempDir()
	v.newGrown()
	e.radius = 0.01
	if len(g.st.Regions) != 1 || len(e.hidden) != 1 || g.path != "" {
		t.Fatalf("new: %+v, hidden %v", g.st, e.hidden)
	}

	a, b := [2]float64{0.75, 0.55}, [2]float64{0.78, 0.55}
	gen := g.gen
	hairDrag(v, a, b, false)
	strokes := g.st.Regions[0].Strokes
	if len(strokes) != 1 || len(e.undo) != 1 || g.gen == gen || e.dragging {
		t.Fatalf("painted: %d strokes, %d undo steps, generation %d (was %d)", len(strokes), len(e.undo), g.gen, gen)
	}
	if s := strokes[0]; s.Erase || s.Radius != 0.01 || len(s.Points) < 3 || s.Points[0] != a {
		t.Errorf("stroke %+v", s)
	}
	// Shaded where painted.
	ovN := float64(hairOverlaySize)
	ov := hairOverlay(g.st, e.hidden, 0)
	x, y := int(0.765*ovN), int((1-0.55)*ovN)
	if ov.RGBAAt(x, y).A == 0 || ov.RGBAAt(x, int(0.1*ovN)).A != 0 {
		t.Errorf("overlay: %v at the stroke, %v away", ov.RGBAAt(x, y), ov.RGBAAt(x, int(0.1*ovN)))
	}

	// Mirrored, a stroke each side; a right-drag erases.
	e.mirror = true
	c, d := [2]float64{0.80, 0.60}, [2]float64{0.82, 0.62}
	_, mirrors := surf.MirrorUV(c)
	hairDrag(v, c, d, false)
	want := 2
	if mirrors {
		want = 3
	}
	if n := len(g.st.Regions[0].Strokes); n != want {
		t.Errorf("mirrored: %d strokes, want %d", n, want)
	}
	e.mirror = false
	hairDrag(v, a, b, true)
	rs := g.st.Regions[0].Strokes
	if !rs[len(rs)-1].Erase {
		t.Errorf("right-drag: %+v", rs[len(rs)-1])
	}
	if ov := hairOverlay(g.st, e.hidden, 0); ov.RGBAAt(x, y).A != 0 {
		t.Errorf("erased, yet shaded %v", ov.RGBAAt(x, y))
	}

	// The crown, on the skin only.
	e.tool = hairCrown
	crown := [2]float64{0.74, 0.5}
	v.hairPointer(crown, true, true, false, true, false)
	if g.st.Crown != crown {
		t.Errorf("crown %v, want %v", g.st.Crown, crown)
	}
	before := g.st
	v.hairPointer([2]float64{0.01, 0.99}, true, true, false, true, false)
	if g.st != before || g.err == nil {
		t.Errorf("a crown off the skin: changed %v, error %v", g.st != before, g.err)
	}

	// Undo and redo.
	n := len(e.undo)
	v.undoGrown(false)
	if g.st.Crown == crown || len(e.redo) != 1 || len(e.undo) != n-1 {
		t.Errorf("undo: crown %v, %d redo, %d undo", g.st.Crown, len(e.redo), len(e.undo))
	}
	v.undoGrown(true)
	if g.st.Crown != crown || len(e.redo) != 0 {
		t.Errorf("redo: crown %v, %d redo", g.st.Crown, len(e.redo))
	}

	// A slider's drag is one edit.
	n = len(e.undo)
	for _, l := range []float64{0.3, 0.31, 0.32} {
		v.editRegions("length 0", func(rs []hairstyle.Region) []hairstyle.Region { rs[0].Length = l; return rs })
	}
	if len(e.undo) != n+1 {
		t.Errorf("slider: %d undo steps, want %d", len(e.undo), n+1)
	}

	// Regions: added, painted, hidden, removed.
	v.addRegion()
	if len(g.st.Regions) != 2 || e.region != 1 || g.st.Regions[1].Name != "region 2" || g.st.Regions[1].Length != 0.32 || g.st.Regions[1].Scalp != 0.9 || g.st.Regions[1].Volume != 0.5 {
		t.Fatalf("added: %+v, painting %d", g.st.Regions, e.region)
	}
	e.tool = hairPaint
	hairDrag(v, [2]float64{0.76, 0.4}, [2]float64{0.78, 0.4}, false)
	if len(g.st.Regions[1].Strokes) != 1 {
		t.Errorf("region 2: %d strokes", len(g.st.Regions[1].Strokes))
	}
	e.hidden[0] = true
	if w := g.worn(); len(w.Regions) != 1 || w.Regions[0].Name != "region 2" || len(g.st.Regions) != 2 {
		t.Errorf("worn with region 1 hidden: %+v", w.Regions)
	}

	// Ties: placed by the tool (a new one gathers the painted region),
	// given another region, a slider's drag one edit; worn and removed
	// regions renumbered in them.
	e.tool = hairTie
	at := [2]float64{0.72, 0.2}
	v.hairPointer(at, true, true, false, true, false)
	if len(g.st.Ties) != 1 || e.tie != 0 || g.st.Ties[0].At != at || !slices.Equal(g.st.Ties[0].Regions, []int{1}) {
		t.Fatalf("tie placed: %+v, chosen %d", g.st.Ties, e.tie)
	}
	at2 := [2]float64{0.70, 0.22}
	v.hairPointer(at2, true, true, false, true, false)
	if len(g.st.Ties) != 1 || g.st.Ties[0].At != at2 {
		t.Errorf("tie moved: %+v", g.st.Ties)
	}
	v.setTied(0, 0, true)
	if !slices.Equal(g.st.Ties[0].Regions, []int{0, 1}) {
		t.Errorf("tied region 1 too: %v", g.st.Ties[0].Regions)
	}
	n = len(e.undo)
	for _, l := range []float64{0.02, 0.03} {
		v.editTie(0, "tie length 0", func(t *hairstyle.Tie) { t.Length = l })
	}
	if len(e.undo) != n+1 || g.st.Ties[0].Length != 0.03 {
		t.Errorf("tie slider: %d undo steps, want %d; length %v", len(e.undo), n+1, g.st.Ties[0].Length)
	}
	if err := g.st.Validate(); err != nil {
		t.Errorf("tied: %v", err)
	}
	if w := g.worn(); len(w.Ties) != 1 || !slices.Equal(w.Ties[0].Regions, []int{0}) || w.Validate() != nil {
		t.Errorf("worn with region 1 hidden: ties %+v", w.Ties)
	}
	v.removeRegion(0)
	if len(g.st.Regions) != 1 || e.region != 0 || len(e.hidden) != 1 || e.hidden[0] {
		t.Errorf("removed: %+v, painting %d, hidden %v", g.st.Regions, e.region, e.hidden)
	}
	if len(g.st.Ties) != 1 || !slices.Equal(g.st.Ties[0].Regions, []int{0}) || g.st.Validate() != nil {
		t.Errorf("removed region 1: ties %+v", g.st.Ties)
	}

	// Save as.
	if err := v.saveGrownAs("mine"); err != nil {
		t.Fatal(err)
	}
	back, err := hairstyle.Load(filepath.Join(g.dir, "mine.json"))
	if err != nil || back.Name != "mine" || len(back.Regions) != 1 || g.edited || !slices.Contains(g.names, "mine") {
		t.Fatalf("saved as: %v, %+v, edited %v, names %q", err, back, g.edited, g.names)
	}
	if err := v.saveGrownAs("../up"); err == nil {
		t.Error("save as a path: no error")
	}
}
