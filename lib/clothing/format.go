package clothing

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strconv"
)

// A garment file is a safetensors file (https://github.com/huggingface/safetensors),
// so standard tools can read it:
//
//	8 bytes   N, little-endian uint64
//	N bytes   JSON header, padded with spaces
//	rest      tensor data, back to back
//
// The header maps tensor names to their dtype, shape and byte range in
// the data. Its "__metadata__" entry (string values only, per the format)
// holds "format": GarmentFormat, "version", and "garment": a JSON
// document with the parts that are not arrays (names, materials, trims,
// gathers, drapes, lacings, decorations, paint settings).
//
// Tensors, for piece i and paint stroke j:
//
//	piece.i.uv        F64  [n, 2]
//	piece.i.tris      I32  [m, 3]
//	piece.i.tri_mat   U16  [m]
//	piece.i.relax     BOOL [m]
//	piece.i.stitched  I32  [k, 2]
//	piece.i.bare      I32  [b, 2]  (optional: stitched edges with no
//	                               thread on their left side)
//	piece.i.lines     I32  [l, 2]  (optional: interior line edges)
//	piece.i.trimmed   I32  [t, 3]  (optional: trimmed border edges, and
//	                               each side of a trimmed cut edge, as
//	                               two vertices and an index into the
//	                               metadata's trims)
//	piece.i.gathered  I32  [g, 3]  (optional: gathered border edges, as
//	                               two vertices and an index into the
//	                               metadata's gathers)
//	piece.i.draped    I32  [d, 3]  (optional: edges drapes hang from,
//	                               border or line edges, as two
//	                               vertices and an index into the
//	                               metadata's drapes)
//	piece.i.cut       I32  [c, 2]  (optional: line edges cut through;
//	                               drape panels only)
//	drape.d.*                      (optional: drape d's panel, a piece
//	                               as above, in its panel space; its
//	                               decorations are the metadata's
//	                               panels[d])
//	paint.j.points    F64  [p, 2]
//
// Tensors are stored largest element first, so every tensor is aligned to
// its element size without padding, which the format does not allow.
const (
	GarmentFormat  = "gogames-garment"
	GarmentVersion = 9
	GarmentExt     = ".garment"
)

// maxHeader bounds the JSON header a reader will accept.
const maxHeader = 64 << 20

type tensorInfo struct {
	DType       string    `json:"dtype"`
	Shape       []int64   `json:"shape"`
	DataOffsets [2]uint64 `json:"data_offsets"`
}

type tensor struct {
	name  string
	dtype string
	shape []int64
	data  []byte
}

var dtypeSize = map[string]int{"F64": 8, "F32": 4, "I32": 4, "U16": 2, "U8": 1, "BOOL": 1}

// garmentMeta is the JSON document in the "garment" metadata entry.
type garmentMeta struct {
	Name      string      `json:"name"`
	Skin      string      `json:"skin,omitempty"`
	Materials []Material  `json:"materials"`
	Trims     []Trim      `json:"trims,omitempty"`
	Gathers   []Gather    `json:"gathers,omitempty"`
	Drapes    []Drape     `json:"drapes,omitempty"`
	Laces     []Lacing    `json:"laces,omitempty"`
	Pieces    []pieceMeta `json:"pieces"`
	// Panels are the drapes' panels', by drape, if any drape has one.
	Panels []pieceMeta  `json:"panels,omitempty"`
	Paint  []strokeMeta `json:"paint,omitempty"`
	Guides []Guide      `json:"guides,omitempty"`
}

type pieceMeta struct {
	Name  string       `json:"name"`
	Decor []Decoration `json:"decor,omitempty"`
}

type strokeMeta struct {
	Color  [4]float64 `json:"color"`
	Gloss  float64    `json:"gloss"`
	Radius float64    `json:"radius"`
}

// SaveGarment writes p to path.
func SaveGarment(path string, p *Pattern) error {
	var b bytes.Buffer
	if err := WriteGarment(&b, p); err != nil {
		return err
	}
	return os.WriteFile(path, b.Bytes(), 0o644)
}

// LoadGarment reads a garment file.
func LoadGarment(path string) (*Pattern, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	p, err := ReadGarment(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return p, nil
}

// WriteGarment writes p in the garment file format.
func WriteGarment(w io.Writer, p *Pattern) error {
	if err := p.Validate(); err != nil {
		return err
	}
	meta := garmentMeta{Name: p.Name, Skin: p.Skin, Materials: p.Materials, Trims: p.Trims, Gathers: p.Gathers, Drapes: p.Drapes, Laces: p.Laces, Guides: p.Guides}
	if meta.Materials == nil {
		meta.Materials = []Material{}
	}
	meta.Pieces = []pieceMeta{}
	var ts []tensor
	for i, pc := range p.Pieces {
		meta.Pieces = append(meta.Pieces, pieceMeta{Name: pc.Name, Decor: pc.Decor})
		ts = append(ts, pieceTensors("piece."+strconv.Itoa(i)+".", &pc)...)
	}
	for d, dr := range p.Drapes {
		if dr.Panel != nil {
			if meta.Panels == nil {
				meta.Panels = make([]pieceMeta, len(p.Drapes))
			}
			meta.Panels[d] = pieceMeta{Name: dr.Panel.Name, Decor: dr.Panel.Decor}
			ts = append(ts, pieceTensors("drape."+strconv.Itoa(d)+".", dr.Panel)...)
		}
	}
	for j, s := range p.Paint {
		meta.Paint = append(meta.Paint, strokeMeta{Color: s.Color, Gloss: s.Gloss, Radius: s.Radius})
		ts = append(ts, tensor{"paint." + strconv.Itoa(j) + ".points", "F64", []int64{int64(len(s.Points)), 2}, f64s(flat2(s.Points))})
	}
	gm, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	return writeSafetensors(w, map[string]string{
		"format":  GarmentFormat,
		"version": strconv.Itoa(GarmentVersion),
		"garment": string(gm),
	}, ts)
}

// ReadGarment reads a garment file. It checks the whole file, so damage
// gives an error.
func ReadGarment(r io.Reader) (*Pattern, error) {
	meta, ts, err := readSafetensors(r)
	if err != nil {
		return nil, err
	}
	if meta["format"] != GarmentFormat {
		return nil, fmt.Errorf("not a garment file (format %q)", meta["format"])
	}
	if v, err := strconv.Atoi(meta["version"]); err != nil || v != GarmentVersion {
		return nil, fmt.Errorf("unsupported garment version %q", meta["version"])
	}
	var gm garmentMeta
	if err := json.Unmarshal([]byte(meta["garment"]), &gm); err != nil {
		return nil, fmt.Errorf("garment metadata: %w", err)
	}
	p := &Pattern{Name: gm.Name, Skin: gm.Skin, Materials: gm.Materials, Trims: gm.Trims, Gathers: gm.Gathers, Drapes: gm.Drapes, Laces: gm.Laces, Guides: gm.Guides}
	used := map[string]bool{}
	get := func(name, dtype string, cols int64) (tensor, error) {
		t, ok := ts[name]
		if !ok {
			return t, fmt.Errorf("missing tensor %s", name)
		}
		used[name] = true
		if t.dtype != dtype {
			return t, fmt.Errorf("tensor %s: dtype %s, want %s", name, t.dtype, dtype)
		}
		if cols == 0 && len(t.shape) != 1 || cols > 0 && (len(t.shape) != 2 || t.shape[1] != cols) {
			return t, fmt.Errorf("tensor %s: bad shape %v", name, t.shape)
		}
		return t, nil
	}
	for i, pm := range gm.Pieces {
		pc, err := readPiece("piece."+strconv.Itoa(i)+".", ts, get)
		if err != nil {
			return nil, err
		}
		pc.Name, pc.Decor = pm.Name, pm.Decor
		p.Pieces = append(p.Pieces, *pc)
	}
	for d := range p.Drapes {
		pre := "drape." + strconv.Itoa(d) + "."
		if _, ok := ts[pre+"uv"]; !ok {
			continue
		}
		pc, err := readPiece(pre, ts, get)
		if err != nil {
			return nil, err
		}
		if d < len(gm.Panels) {
			pc.Name, pc.Decor = gm.Panels[d].Name, gm.Panels[d].Decor
		}
		p.Drapes[d].Panel = pc
	}
	for j, sm := range gm.Paint {
		pts, err := get("paint."+strconv.Itoa(j)+".points", "F64", 2)
		if err != nil {
			return nil, err
		}
		p.Paint = append(p.Paint, PaintStroke{Color: sm.Color, Gloss: sm.Gloss, Radius: sm.Radius, Points: unflat2(readF64s(pts.data))})
	}
	for name := range ts {
		if !used[name] {
			return nil, fmt.Errorf("unexpected tensor %s", name)
		}
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return p, nil
}

// pieceTensors are a piece's tensors, named from pre.
func pieceTensors(pre string, pc *Piece) []tensor {
	ts := []tensor{
		{pre + "uv", "F64", []int64{int64(len(pc.UV)), 2}, f64s(flat2(pc.UV))},
		{pre + "tris", "I32", []int64{int64(len(pc.Tris)), 3}, i32s(flat3(pc.Tris))},
		{pre + "tri_mat", "U16", []int64{int64(len(pc.TriMat))}, u16s(pc.TriMat)},
		{pre + "relax", "BOOL", []int64{int64(len(pc.Relax))}, bools(pc.Relax)},
		{pre + "stitched", "I32", []int64{int64(len(pc.Stitched)), 2}, i32s(flat2i(pc.Stitched))},
	}
	edges := func(name string, es [][2]int32) {
		if len(es) > 0 {
			ts = append(ts, tensor{pre + name, "I32", []int64{int64(len(es)), 2}, i32s(flat2i(es))})
		}
	}
	edges("bare", pc.Bare)
	edges("lines", pc.Lines)
	edges("cut", pc.Cut)
	// styled writes edges with a style (a trim, a gather, a drape).
	styled := func(name string, n int, at func(i int) ([2]int32, uint16)) {
		if n == 0 {
			return
		}
		flat := make([]int32, 0, 3*n)
		for i := range n {
			e, s := at(i)
			flat = append(flat, e[0], e[1], int32(s))
		}
		ts = append(ts, tensor{pre + name, "I32", []int64{int64(n), 3}, i32s(flat)})
	}
	styled("trimmed", len(pc.Trimmed), func(i int) ([2]int32, uint16) { return pc.Trimmed[i].Edge, pc.Trimmed[i].Trim })
	styled("gathered", len(pc.Gathered), func(i int) ([2]int32, uint16) { return pc.Gathered[i].Edge, pc.Gathered[i].Gather })
	styled("draped", len(pc.Draped), func(i int) ([2]int32, uint16) { return pc.Draped[i].Edge, pc.Draped[i].Drape })
	return ts
}

// readPiece reads the piece whose tensors are named from pre, through
// get (which marks them used).
func readPiece(pre string, ts map[string]tensor, get func(name, dtype string, cols int64) (tensor, error)) (*Piece, error) {
	pc := Piece{}
	uv, err := get(pre+"uv", "F64", 2)
	if err != nil {
		return nil, err
	}
	tris, err := get(pre+"tris", "I32", 3)
	if err != nil {
		return nil, err
	}
	mat, err := get(pre+"tri_mat", "U16", 0)
	if err != nil {
		return nil, err
	}
	relax, err := get(pre+"relax", "BOOL", 0)
	if err != nil {
		return nil, err
	}
	st, err := get(pre+"stitched", "I32", 2)
	if err != nil {
		return nil, err
	}
	pc.UV = unflat2(readF64s(uv.data))
	pc.Tris = unflat3(readI32s(tris.data))
	pc.TriMat = readU16s(mat.data)
	pc.Relax = make([]bool, len(relax.data))
	for k, b := range relax.data {
		if b > 1 {
			return nil, fmt.Errorf("tensor %s: bool byte %d", pre+"relax", b)
		}
		pc.Relax[k] = b == 1
	}
	pc.Stitched = unflat2i(readI32s(st.data))
	if _, ok := ts[pre+"bare"]; ok {
		bare, err := get(pre+"bare", "I32", 2)
		if err != nil {
			return nil, err
		}
		pc.Bare = unflat2i(readI32s(bare.data))
	}
	if _, ok := ts[pre+"lines"]; ok {
		lines, err := get(pre+"lines", "I32", 2)
		if err != nil {
			return nil, err
		}
		pc.Lines = unflat2i(readI32s(lines.data))
	}
	// styled reads edges with a style (a trim, a gather, a drape).
	styled := func(name string, add func(e [2]int32, s uint16)) error {
		if _, ok := ts[pre+name]; !ok {
			return nil
		}
		t, err := get(pre+name, "I32", 3)
		if err != nil {
			return err
		}
		flat := readI32s(t.data)
		for k := 0; k+2 < len(flat); k += 3 {
			if flat[k+2] < 0 || flat[k+2] > math.MaxUint16 {
				return fmt.Errorf("tensor %s: style %d", pre+name, flat[k+2])
			}
			add([2]int32{flat[k], flat[k+1]}, uint16(flat[k+2]))
		}
		return nil
	}
	if err := styled("trimmed", func(e [2]int32, s uint16) { pc.Trimmed = append(pc.Trimmed, TrimmedEdge{Edge: e, Trim: s}) }); err != nil {
		return nil, err
	}
	if err := styled("gathered", func(e [2]int32, s uint16) { pc.Gathered = append(pc.Gathered, GatheredEdge{Edge: e, Gather: s}) }); err != nil {
		return nil, err
	}
	if err := styled("draped", func(e [2]int32, s uint16) { pc.Draped = append(pc.Draped, DrapedEdge{Edge: e, Drape: s}) }); err != nil {
		return nil, err
	}
	if _, ok := ts[pre+"cut"]; ok {
		cut, err := get(pre+"cut", "I32", 2)
		if err != nil {
			return nil, err
		}
		pc.Cut = unflat2i(readI32s(cut.data))
	}
	return &pc, nil
}

func writeSafetensors(w io.Writer, meta map[string]string, ts []tensor) error {
	slices.SortStableFunc(ts, func(a, b tensor) int { return dtypeSize[b.dtype] - dtypeSize[a.dtype] })
	header := map[string]any{"__metadata__": meta}
	var off uint64
	for _, t := range ts {
		end := off + uint64(len(t.data))
		header[t.name] = tensorInfo{DType: t.dtype, Shape: t.shape, DataOffsets: [2]uint64{off, end}}
		off = end
	}
	hj, err := json.Marshal(header)
	if err != nil {
		return err
	}
	for len(hj)%8 != 0 {
		hj = append(hj, ' ')
	}
	var n [8]byte
	binary.LittleEndian.PutUint64(n[:], uint64(len(hj)))
	if _, err := w.Write(n[:]); err != nil {
		return err
	}
	if _, err := w.Write(hj); err != nil {
		return err
	}
	for _, t := range ts {
		if _, err := w.Write(t.data); err != nil {
			return err
		}
	}
	return nil
}

func readSafetensors(r io.Reader) (map[string]string, map[string]tensor, error) {
	var nb [8]byte
	if _, err := io.ReadFull(r, nb[:]); err != nil {
		return nil, nil, fmt.Errorf("reading header length: %w", err)
	}
	n := binary.LittleEndian.Uint64(nb[:])
	if n > maxHeader {
		return nil, nil, fmt.Errorf("header length %d too large", n)
	}
	hj := make([]byte, n)
	if _, err := io.ReadFull(r, hj); err != nil {
		return nil, nil, fmt.Errorf("reading header: %w", err)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, nil, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(hj, &raw); err != nil {
		return nil, nil, fmt.Errorf("header: %w", err)
	}
	meta := map[string]string{}
	ts := map[string]tensor{}
	type span struct {
		name   string
		lo, hi uint64
	}
	var spans []span
	for name, msg := range raw {
		if name == "__metadata__" {
			if err := json.Unmarshal(msg, &meta); err != nil {
				return nil, nil, fmt.Errorf("header metadata: %w", err)
			}
			continue
		}
		var ti tensorInfo
		dec := json.NewDecoder(bytes.NewReader(msg))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&ti); err != nil {
			return nil, nil, fmt.Errorf("tensor %s: %w", name, err)
		}
		size, ok := dtypeSize[ti.DType]
		if !ok {
			return nil, nil, fmt.Errorf("tensor %s: unknown dtype %q", name, ti.DType)
		}
		count := uint64(1)
		for _, d := range ti.Shape {
			if d < 0 {
				return nil, nil, fmt.Errorf("tensor %s: negative dimension", name)
			}
			if d != 0 && count > math.MaxUint64/uint64(d) {
				return nil, nil, fmt.Errorf("tensor %s: shape overflows", name)
			}
			count *= uint64(d)
		}
		lo, hi := ti.DataOffsets[0], ti.DataOffsets[1]
		if lo > hi || hi > uint64(len(data)) {
			return nil, nil, fmt.Errorf("tensor %s: data offsets %d-%d outside %d bytes", name, lo, hi, len(data))
		}
		if count > math.MaxUint64/uint64(size) || count*uint64(size) != hi-lo {
			return nil, nil, fmt.Errorf("tensor %s: shape %v needs %d bytes, has %d", name, ti.Shape, count*uint64(size), hi-lo)
		}
		ts[name] = tensor{name: name, dtype: ti.DType, shape: ti.Shape, data: data[lo:hi]}
		spans = append(spans, span{name, lo, hi})
	}
	// The format requires the tensors to tile the data exactly.
	slices.SortFunc(spans, func(a, b span) int {
		if a.lo != b.lo {
			return cmpU64(a.lo, b.lo)
		}
		return cmpU64(a.hi, b.hi)
	})
	var at uint64
	for _, s := range spans {
		if s.lo != at {
			return nil, nil, fmt.Errorf("tensor %s: starts at byte %d, want %d (gap or overlap)", s.name, s.lo, at)
		}
		at = s.hi
	}
	if at != uint64(len(data)) {
		return nil, nil, errors.New("trailing data after the last tensor")
	}
	return meta, ts, nil
}

func cmpU64(a, b uint64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func flat2(a [][2]float64) []float64 {
	out := make([]float64, 0, 2*len(a))
	for _, v := range a {
		out = append(out, v[0], v[1])
	}
	return out
}

func unflat2(a []float64) [][2]float64 {
	out := make([][2]float64, len(a)/2)
	for i := range out {
		out[i] = [2]float64{a[2*i], a[2*i+1]}
	}
	return out
}

func flat3(a [][3]int32) []int32 {
	out := make([]int32, 0, 3*len(a))
	for _, v := range a {
		out = append(out, v[0], v[1], v[2])
	}
	return out
}

func unflat3(a []int32) [][3]int32 {
	out := make([][3]int32, len(a)/3)
	for i := range out {
		out[i] = [3]int32{a[3*i], a[3*i+1], a[3*i+2]}
	}
	return out
}

func flat2i(a [][2]int32) []int32 {
	out := make([]int32, 0, 2*len(a))
	for _, v := range a {
		out = append(out, v[0], v[1])
	}
	return out
}

func unflat2i(a []int32) [][2]int32 {
	out := make([][2]int32, len(a)/2)
	for i := range out {
		out[i] = [2]int32{a[2*i], a[2*i+1]}
	}
	return out
}

func f64s(a []float64) []byte {
	b := make([]byte, 8*len(a))
	for i, x := range a {
		binary.LittleEndian.PutUint64(b[8*i:], math.Float64bits(x))
	}
	return b
}

func readF64s(b []byte) []float64 {
	out := make([]float64, len(b)/8)
	for i := range out {
		out[i] = math.Float64frombits(binary.LittleEndian.Uint64(b[8*i:]))
	}
	return out
}

func i32s(a []int32) []byte {
	b := make([]byte, 4*len(a))
	for i, x := range a {
		binary.LittleEndian.PutUint32(b[4*i:], uint32(x))
	}
	return b
}

func readI32s(b []byte) []int32 {
	out := make([]int32, len(b)/4)
	for i := range out {
		out[i] = int32(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return out
}

func u16s(a []uint16) []byte {
	b := make([]byte, 2*len(a))
	for i, x := range a {
		binary.LittleEndian.PutUint16(b[2*i:], x)
	}
	return b
}

func readU16s(b []byte) []uint16 {
	out := make([]uint16, len(b)/2)
	for i := range out {
		out[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return out
}

func bools(a []bool) []byte {
	b := make([]byte, len(a))
	for i, x := range a {
		if x {
			b[i] = 1
		}
	}
	return b
}
