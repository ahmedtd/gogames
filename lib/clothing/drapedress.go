package clothing

// A drape panel's stitches, trims and decorations (docs/skirts.md). They
// are made as a piece's are (Dress), on a garment of the rig's fine mesh
// laid out flat: its surface the panel in metres, as the cloth is before
// it hangs, so lengths along it are the cloth's own. The parts' points
// are weights of the fine mesh's vertices, so they ride on the cloth
// wherever the simulation takes it.

import (
	"math"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// panelSlitGap is how far apart, in the panel dresser's UV, a slit's
// sides are: wider than the tolerances points are found in.
const panelSlitGap = 5e-4

// dressPanel makes the stitches, trims and decorations of r's panel. It
// returns how many decorations it skipped: off the panel, or of an
// unknown kind.
func (b *dresser) dressPanel(r *DrapeRig) ([]DressPart, int) {
	pc := r.Settings.Panel
	if pc == nil || len(pc.Stitched) == 0 && len(pc.Trimmed) == 0 && len(pc.Decor) == 0 {
		return nil, 0
	}
	m := &r.Fine
	n := len(m.Grid)
	// The dresser's UVs are the grid unrolled at the top's width, at
	// about body UV's scale, which its steps and tolerances are for: a
	// rectangle, where the fan of a much flared tube would overlap
	// itself. Its rest shape is the fan.
	uvs := make([][2]float64, n)
	flat := make([]mh.V3, n)
	cw, rh := r.Width/float64(r.span()), r.down(1)
	for v, g := range m.Grid {
		uvs[v] = [2]float64{g[1] * cw * uvPerMeter, -g[0] * rh * uvPerMeter}
		flat[v] = mh.V3{m.UVs[v][0], m.UVs[v][1], 0}
		// A slit's sides, a hair apart in the grid, are drawn apart here,
		// so a point on one side isn't found on the other.
		if d := g[1] - math.Round(g[1]); d != 0 && math.Abs(math.Abs(d)-drapeSlitSide) < 1e-9 {
			uvs[v][0] += math.Copysign(panelSlitGap/2, d)
		}
	}
	s := &Surface{Name: "drape panel", Rest: flat, Tris: m.Faces, TriUVs: m.Faces, UVs: uvs, grid: newUVGrid(uvs, m.Faces)}
	fg := &Garment{
		Name:      b.g.Name,
		Surface:   s,
		Materials: b.g.Materials,
		Embed:     make([]Embedding, n),
		Tris:      m.Faces,
		TriUVs:    m.Faces,
		UVs:       uvs,
		TriMat:    m.Mats,
		TriSurf:   make([]int32, len(m.Faces)),
		Trims:     b.g.Trims,
	}
	for v := range fg.Embed {
		fg.Embed[v] = Embedding{Verts: [3]int32{int32(v), int32(v), int32(v)}, W: [3]float64{1, 0, 0}}
	}
	for i := range fg.TriSurf {
		fg.TriSurf[i] = int32(i)
	}
	skipped := panelDetails(fg, pc, m.Faces)
	d, pb := fg.newDresser()
	if pb == nil {
		return nil, skipped
	}
	// The drape is drawn as a sheet: its thread and decorations lie on
	// it, not on a thick material's top.
	for i := range pb.specs {
		pb.specs[i].Thickness = 0
	}
	pb.sheet = true
	pb.details(d, func(int32) *DressPart { return nil })
	return d.Parts, skipped + d.Skipped
}

// panelDetails sets fg's stitches, trimmed edges and decorations from
// the panel pc, whose triangles are fg's (faces, a slit's sides on
// their own vertices). It returns how many decorations are off the
// panel.
func panelDetails(fg *Garment, pc *Piece, faces [][3]int32) int {
	// side maps an edge of pc, from a to b, to fg's edge with the same
	// cloth on its left: the face's that runs a then b.
	side := map[[2]int32][2]int32{}
	for fi, t := range pc.Tris {
		f := faces[fi]
		for k := range 3 {
			side[[2]int32{t[k], t[(k+1)%3]}] = [2]int32{f[k], f[(k+1)%3]}
		}
	}
	seg := func(e [2]int32) [2][2]float64 { return [2][2]float64{fg.UVs[e[0]], fg.UVs[e[1]]} }
	rev := func(e [2]int32) [2]int32 { return [2]int32{e[1], e[0]} }
	bare := map[[2]int32]bool{}
	for _, e := range pc.Bare {
		bare[e] = true
	}
	for _, e := range pc.Stitched {
		l, lok := side[e]
		r, rok := side[rev(e)]
		if lok && rok && l == rev(r) {
			fg.Stitches = append(fg.Stitches, Stitch{UV: seg(l), Thread: [2]bool{!bare[e], !bare[rev(e)]}})
			continue
		}
		// On the panel's border, or along a slit, whose sides are apart:
		// each side its own line.
		if lok {
			fg.Stitches = append(fg.Stitches, Stitch{UV: seg(l), Thread: [2]bool{!bare[e], false}})
		}
		if rok {
			fg.Stitches = append(fg.Stitches, Stitch{UV: seg(r), Thread: [2]bool{!bare[rev(e)], false}})
		}
	}
	for _, te := range pc.Trimmed {
		// A border edge's cloth is on one side; a cut edge's trim is on
		// the side its direction says.
		e, ok := side[te.Edge]
		if !ok {
			if e, ok = side[rev(te.Edge)]; !ok {
				continue
			}
		}
		fg.Trimmed = append(fg.Trimmed, TrimSeg{UV: seg(e), Trim: te.Trim})
	}
	grid := newUVGrid(pc.UV, pc.Tris)
	skipped := 0
	for _, dec := range pc.Decor {
		ti, w, ok := grid.locate(pc.UV, pc.Tris, dec.UV)
		if !ok {
			skipped++
			continue
		}
		var uv [2]float64
		for k, v := range faces[ti] {
			uv[0] += w[k] * fg.UVs[v][0]
			uv[1] += w[k] * fg.UVs[v][1]
		}
		dec.UV = uv
		fg.Decor = append(fg.Decor, dec)
	}
	return skipped
}
