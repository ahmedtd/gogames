package kenneyprototypekit

import (
	"testing"

	"github.com/ahmedtd/gogames/lib/datadir"
)

func TestLoadAll(t *testing.T) {
	dataDir, err := datadir.Find()
	if err != nil {
		t.Fatal(err)
	}
	names, err := Names(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) == 0 {
		t.Fatalf("no models found")
	}
	for _, name := range names {
		r, err := Load(dataDir, name)
		if err != nil {
			t.Errorf("Load(%q): %v", name, err)
			continue
		}
		if len(r.Tris) == 0 {
			t.Errorf("Load(%q): no triangles", name)
		}
	}
}
