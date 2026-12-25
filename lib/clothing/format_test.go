package clothing

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// samplePanel is a drape panel in both materials, with a slit up from
// the middle of its hem: lace on half the hem and both sides of the slit,
// the other half stitched, and a rivet.
func samplePanel() *Piece {
	return &Piece{
		Name:     "panel",
		UV:       [][2]float64{{0, -1}, {0.5, -1}, {1, -1}, {1, 0}, {0, 0}, {0.5, -0.5}},
		Tris:     [][3]int32{{0, 1, 5}, {1, 2, 5}, {2, 3, 5}, {3, 4, 5}, {4, 0, 5}},
		TriMat:   []uint16{0, 1, 1, 0, 0},
		Relax:    make([]bool, 5),
		Stitched: [][2]int32{{0, 1}},
		Lines:    [][2]int32{{1, 5}},
		Cut:      [][2]int32{{1, 5}},
		Trimmed:  []TrimmedEdge{{Edge: [2]int32{1, 2}}, {Edge: [2]int32{1, 5}, Trim: 1}, {Edge: [2]int32{5, 1}, Trim: 1}},
		Decor:    []Decoration{{Kind: "rivet", UV: [2]float64{0.75, -0.5}, Size: 0.006}},
	}
}

// samplePattern is a two-piece, two-material garment with every field set.
func samplePattern() *Pattern {
	return &Pattern{
		Name:      "bodice and skirt",
		Skin:      FemaleSkin,
		Materials: []Material{DefaultMaterial(Leather), {Kind: Canvas, Color: [3]float64{0.1, 0.3, 0.05}}},
		Trims:     []Trim{DefaultTrim(Lace), {Kind: Lace, Color: [3]float64{0.2, 0.2, 0.6}, Width: 0.04}},
		Gathers:   []Gather{DefaultGather},
		Drapes: []Drape{
			DefaultDrape,
			{Material: 1, Length: 0.3, Flare: 0.9, Gather: 1, Spacing: 0.03, Hold: 0, Panel: samplePanel()},
		},
		Pieces: []Piece{
			{
				Name:     "bodice",
				UV:       [][2]float64{{0.3, 0.5}, {0.4, 0.5}, {0.4, 0.6}, {0.3, 0.6}},
				Tris:     [][3]int32{{0, 1, 2}, {0, 2, 3}},
				TriMat:   []uint16{0, 1},
				Relax:    []bool{false, true},
				Stitched: [][2]int32{{0, 2}, {0, 1}},
				Bare:     [][2]int32{{0, 1}, {2, 0}},
				Lines:    [][2]int32{{0, 2}},
				Trimmed:  []TrimmedEdge{{Edge: [2]int32{1, 2}, Trim: 1}, {Edge: [2]int32{3, 0}}},
				// A drape on two border edges, one trimmed too, and one
				// on the line.
				Draped: []DrapedEdge{{Edge: [2]int32{2, 3}}, {Edge: [2]int32{3, 0}}, {Edge: [2]int32{0, 2}, Drape: 1}},
				Decor:  []Decoration{{Kind: "rivet", UV: [2]float64{0.35, 0.55}, Size: 0.006}},
			},
			{
				Name:   "skirt",
				UV:     [][2]float64{{0.3, 0.4}, {0.4, 0.4}, {0.35, 0.45}},
				Tris:   [][3]int32{{0, 1, 2}},
				TriMat: []uint16{1},
				Relax:  []bool{false},
			},
		},
		Paint: []PaintStroke{{
			Color:  [4]float64{0.8, 0.1, 0.1, 1},
			Gloss:  0.4,
			Radius: 0.002,
			Points: [][2]float64{{0.2, 0.2}, {0.21, 0.22}},
		}},
	}
}

func encode(t *testing.T, p *Pattern) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := WriteGarment(&b, p); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// normalize makes empty and nil slices compare equal.
func normalize(p *Pattern) {
	for i := range p.Pieces {
		pc := &p.Pieces[i]
		if len(pc.Stitched) == 0 {
			pc.Stitched = nil
		}
		if len(pc.Decor) == 0 {
			pc.Decor = nil
		}
	}
}

func TestGarmentRoundTrip(t *testing.T) {
	want := samplePattern()
	path := filepath.Join(t.TempDir(), "g"+GarmentExt)
	if err := SaveGarment(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := LoadGarment(path)
	if err != nil {
		t.Fatal(err)
	}
	normalize(want)
	normalize(got)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("round trip:\n got %+v\nwant %+v", got, want)
	}

	empty := &Pattern{Name: "empty"}
	got, err = ReadGarment(bytes.NewReader(encode(t, empty)))
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "empty" || len(got.Pieces) != 0 || len(got.Paint) != 0 {
		t.Errorf("empty garment read back as %+v", got)
	}
}

// The file is plain safetensors: the header parses as one, and the
// tensors tile the data in order, each aligned to its element size.
func TestGarmentIsSafetensors(t *testing.T) {
	b := encode(t, samplePattern())
	n := binary.LittleEndian.Uint64(b)
	if n%8 != 0 {
		t.Errorf("header length %d is not 8-aligned", n)
	}
	var h map[string]json.RawMessage
	if err := json.Unmarshal(b[8:8+n], &h); err != nil {
		t.Fatal(err)
	}
	var meta map[string]string
	if err := json.Unmarshal(h["__metadata__"], &meta); err != nil {
		t.Fatalf("metadata must be a string map: %v", err)
	}
	if meta["format"] != GarmentFormat {
		t.Errorf("format %q", meta["format"])
	}
	data := uint64(len(b)) - 8 - n
	var covered uint64
	for name, raw := range h {
		if name == "__metadata__" {
			continue
		}
		var ti tensorInfo
		if err := json.Unmarshal(raw, &ti); err != nil {
			t.Fatal(err)
		}
		if ti.DataOffsets[0]%uint64(dtypeSize[ti.DType]) != 0 {
			t.Errorf("%s (%s) starts at unaligned offset %d", name, ti.DType, ti.DataOffsets[0])
		}
		covered += ti.DataOffsets[1] - ti.DataOffsets[0]
	}
	if covered != data {
		t.Errorf("tensors cover %d of %d data bytes", covered, data)
	}
}

func TestGarmentRejects(t *testing.T) {
	good := encode(t, samplePattern())
	for _, tc := range []struct {
		name string
		edit func(p *Pattern)
		want string
	}{
		{"triangle index", func(p *Pattern) { p.Pieces[0].Tris[1][2] = 9 }, "out of range"},
		{"material index", func(p *Pattern) { p.Pieces[0].TriMat[0] = 5 }, "material 5"},
		{"stitch not an edge", func(p *Pattern) { p.Pieces[0].Stitched[0] = [2]int32{1, 3} }, "not a triangle edge"},
		{"relax length", func(p *Pattern) { p.Pieces[1].Relax = nil }, "relax flags"},
		{"decoration size", func(p *Pattern) { p.Pieces[0].Decor[0].Size = 0 }, "decoration"},
		{"drape not an edge", func(p *Pattern) { p.Pieces[0].Draped[0].Edge = [2]int32{1, 3} }, "not a border or line edge"},
		{"drape on an inner edge", func(p *Pattern) { p.Pieces[0].Lines = nil }, "not a border or line edge"},
		{"drape index", func(p *Pattern) { p.Pieces[0].Draped[0].Drape = 2 }, "drape 2 out of range"},
		{"draped twice", func(p *Pattern) { p.Pieces[0].Draped[1].Edge = [2]int32{3, 2} }, "draped twice"},
		{"drape branches", func(p *Pattern) {
			p.Pieces[0].Draped[2].Drape = 0
			p.Pieces[0].Draped = append(p.Pieces[0].Draped, DrapedEdge{Edge: [2]int32{0, 1}})
		}, "branches at vertex 0"},
		{"drape material", func(p *Pattern) { p.Drapes[1].Material = 2 }, "drape 1: material"},
		{"drape length", func(p *Pattern) { p.Drapes[0].Length = 0 }, "drape 0: length"},
		{"drape flare", func(p *Pattern) { p.Drapes[0].Flare = 5 }, "drape 0: flare"},
		{"drape gather", func(p *Pattern) { p.Drapes[1].Gather = 2 }, "drape 1: gather"},
		{"drape spacing", func(p *Pattern) { p.Drapes[0].Spacing = 0.001 }, "drape 0: spacing"},
		{"drape hold", func(p *Pattern) { p.Drapes[0].Hold = -1 }, "drape 0: hold"},
		{"panel outside", func(p *Pattern) { p.Drapes[1].Panel.UV[3] = [2]float64{1.2, 0} }, "outside the panel"},
		{"cut not a line", func(p *Pattern) {
			pn := p.Drapes[1].Panel
			pn.Cut[0], pn.Trimmed = [2]int32{0, 5}, pn.Trimmed[:1]
		}, "not a line edge"},
		{"slit inside", func(p *Pattern) {
			pn := p.Drapes[1].Panel
			pn.UV = append(pn.UV, [2]float64{0.5, -0.25})
			pn.Tris[3] = [3]int32{3, 4, 6}
			pn.Tris = append(pn.Tris, [3]int32{3, 6, 5}, [3]int32{4, 5, 6})
			pn.TriMat, pn.Relax = append(pn.TriMat, 0, 0), append(pn.Relax, false, false)
			pn.Lines, pn.Cut, pn.Trimmed = [][2]int32{{5, 6}}, [][2]int32{{5, 6}}, pn.Trimmed[:1]
		}, "a slit must run from the outline"},
		{"cut in a piece", func(p *Pattern) { p.Pieces[0].Cut = p.Pieces[0].Lines[:1] }, "only in drape panels"},
		{"panel trim inside", func(p *Pattern) { p.Drapes[1].Panel.Trimmed[0].Edge = [2]int32{0, 5} }, "not a border edge"},
		{"slit side trimmed twice", func(p *Pattern) { p.Drapes[1].Panel.Trimmed[2].Edge = [2]int32{1, 5} }, "trimmed twice"},
		{"panel gather", func(p *Pattern) {
			p.Drapes[1].Panel.Gathered = []GatheredEdge{{Edge: [2]int32{0, 1}}}
		}, "gathers and drapes aren't on panels"},
	} {
		p := samplePattern()
		tc.edit(p)
		if err := WriteGarment(new(bytes.Buffer), p); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: WriteGarment error %v, want %q", tc.name, err, tc.want)
		}
	}

	// Damage the encoded file.
	header := func(b []byte) (map[string]json.RawMessage, int) {
		n := int(binary.LittleEndian.Uint64(b))
		var h map[string]json.RawMessage
		if err := json.Unmarshal(b[8:8+n], &h); err != nil {
			t.Fatal(err)
		}
		return h, n
	}
	rewrite := func(h map[string]json.RawMessage, data []byte) []byte {
		hj, _ := json.Marshal(h)
		out := binary.LittleEndian.AppendUint64(nil, uint64(len(hj)))
		return append(append(out, hj...), data...)
	}
	for _, tc := range []struct {
		name string
		make func() []byte
		want string
	}{
		{"truncated", func() []byte { return good[:len(good)-3] }, ""},
		{"trailing", func() []byte { return append(bytes.Clone(good), 0) }, "trailing"},
		{"huge header", func() []byte {
			b := bytes.Clone(good)
			binary.LittleEndian.PutUint64(b, 1<<40)
			return b
		}, "too large"},
		{"not a garment", func() []byte {
			h, n := header(good)
			h["__metadata__"] = json.RawMessage(`{"format":"other"}`)
			return rewrite(h, good[8+n:])
		}, "not a garment"},
		{"missing tensor", func() []byte {
			h, n := header(good)
			delete(h, "piece.1.tris")
			return rewrite(h, good[8+n:])
		}, ""},
		{"shape mismatch", func() []byte {
			h, n := header(good)
			var ti tensorInfo
			json.Unmarshal(h["piece.0.uv"], &ti)
			ti.Shape = []int64{3, 2}
			h["piece.0.uv"], _ = json.Marshal(ti)
			return rewrite(h, good[8+n:])
		}, "needs"},
		{"bad index in data", func() []byte {
			h, n := header(good)
			var ti tensorInfo
			json.Unmarshal(h["piece.1.tris"], &ti)
			b := bytes.Clone(good)
			binary.LittleEndian.PutUint32(b[8+n+int(ti.DataOffsets[0]):], 77)
			return b
		}, "out of range"},
	} {
		_, err := ReadGarment(bytes.NewReader(tc.make()))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: ReadGarment error %v, want one containing %q", tc.name, err, tc.want)
		}
	}
}

// FuzzReadGarment checks that no input makes the reader panic, and that
// whatever it accepts survives a write and read.
func FuzzReadGarment(f *testing.F) {
	var b bytes.Buffer
	if err := WriteGarment(&b, samplePattern()); err != nil {
		f.Fatal(err)
	}
	f.Add(b.Bytes())
	f.Add(b.Bytes()[:40])
	f.Fuzz(func(t *testing.T, data []byte) {
		p, err := ReadGarment(bytes.NewReader(data))
		if err != nil {
			return
		}
		var out bytes.Buffer
		if err := WriteGarment(&out, p); err != nil {
			t.Fatalf("accepted a garment that will not write: %v", err)
		}
		if _, err := ReadGarment(&out); err != nil {
			t.Fatalf("rewritten garment does not read: %v", err)
		}
	})
}
