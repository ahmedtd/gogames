package biomech

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ahmedtd/gogames/lib/anim"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// TestStockBakes: each stock animation's bake is of it as it is, for the
// viewer's default woman. Set BIOMECH_BAKE to write them (a solve each).
func TestStockBakes(t *testing.T) {
	woman := mh.Values{"macrodetails/Gender": 0}
	m := presetModel(t, woman, 0)
	paths, err := filepath.Glob("../../data/animations/*" + anim.Ext)
	if err != nil || len(paths) == 0 {
		t.Fatalf("no stock animations: %v", err)
	}
	for _, p := range paths {
		a, err := anim.Load(p, m.skel, m.lim)
		if err != nil {
			t.Fatal(err)
		}
		if os.Getenv("BIOMECH_BAKE") != "" {
			s := m.SolveAnimation(a, SolveOptions{})
			if err := m.Bake(a, s, woman).Save(anim.BakePath(p)); err != nil {
				t.Fatal(err)
			}
			t.Logf("%s: %d steps, worst %.2f", a.Name, s.Iterations, s.WorstEffort)
		}
		b, err := anim.LoadBake(anim.BakePath(p))
		if err != nil {
			t.Errorf("%s has no bake: %v", p, err)
			continue
		}
		if b.Of != a.Fingerprint() || len(b.Frames) != a.Frames {
			t.Errorf("%s's bake is stale: of %s, %d frames; the animation is %s, %d frames", p, b.Of, len(b.Frames), a.Fingerprint(), a.Frames)
		}
	}
}
