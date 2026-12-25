package main

import (
	"bytes"
	"testing"

	"github.com/ahmedtd/gogames/lib/clothing"
)

// TestEditorDrapes: an edge's drape survives remeshing, and the pattern
// keeps only the drapes its edges use, with their materials and gathers
// remapped; saved and opened again, the edge still hangs it.
func TestEditorDrapes(t *testing.T) {
	e := testEditor(t)
	p := drawPiece(t, e, uvRect(0.36, 0.62, 0.40, 0.66)...)
	cotton := e.materialIndex(clothing.Material{Kind: clothing.Cotton, Color: [3]float64{0.5, 0.1, 0.1}})
	e.gathers = []clothing.Gather{clothing.DefaultGather, {Fullness: 2.5, Run: 0.1}}
	unused := clothing.DefaultDrape
	unused.Material = e.mat
	skirt := clothing.DefaultDrape
	skirt.Material, skirt.Gather, skirt.Length = cotton, 2, 0.6
	e.drapes = []clothing.Drape{unused, skirt}
	p.out = p.out.Clone()
	p.out.Drape[0] = 2 // the bottom edge hangs the skirt
	if err := e.remesh(p); err != nil {
		t.Fatal(err)
	}
	if len(p.pc.Draped) == 0 {
		t.Fatal("remeshed piece has no draped edges")
	}
	pat := e.pattern()
	if err := pat.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(pat.Drapes) != 1 {
		t.Fatalf("%d drapes, want 1", len(pat.Drapes))
	}
	d := pat.Drapes[0]
	if pat.Materials[d.Material] != e.materials[cotton] || d.Gather == 0 || pat.Gathers[d.Gather-1] != e.gathers[1] || d.Length != 0.6 {
		t.Errorf("drape %+v, materials %+v, gathers %+v", d, pat.Materials, pat.Gathers)
	}
	for _, de := range pat.Pieces[0].Draped {
		if de.Drape != 0 {
			t.Errorf("draped edge %v hangs drape %d", de.Edge, de.Drape)
		}
	}

	var b bytes.Buffer
	if err := clothing.WriteGarment(&b, pat); err != nil {
		t.Fatal(err)
	}
	read, err := clothing.ReadGarment(&b)
	if err != nil {
		t.Fatal(err)
	}
	f := testEditor(t)
	if err := f.load(read); err != nil {
		t.Fatal(err)
	}
	o := f.pieces[0].out
	n := 0
	for i := range o.Poly {
		if k := o.DrapeAt(i); k > 0 {
			n++
			if f.drapes[k-1] != read.Drapes[0] {
				t.Errorf("edge %d hangs %+v", i, f.drapes[k-1])
			}
		}
	}
	if n != 1 {
		t.Errorf("%d outline edges draped after opening, want 1", n)
	}
}
