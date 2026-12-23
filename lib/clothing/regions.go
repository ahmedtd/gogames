package clothing

// A piece's regions are the areas its outline and interior lines enclose:
// triangles joined across every edge that is not on a line. Materials are
// chosen per region, never per triangle: the triangulation's edges line
// up with nothing on the body, so a material boundary is a line the
// artist draws.

// Regions returns each triangle's region, numbered from 0 in order of
// their first triangle, and how many there are. A line that does not
// close off an area (a dangling end) does not split its region.
func (pc *Piece) Regions() ([]int32, int) {
	lines := map[[2]int32]bool{}
	for _, e := range pc.Lines {
		lines[edgeKey(e[0], e[1])] = true
	}
	parent := make([]int32, len(pc.Tris))
	for i := range parent {
		parent[i] = int32(i)
	}
	var find func(i int32) int32
	find = func(i int32) int32 {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	byEdge := map[[2]int32]int32{}
	for ti, t := range pc.Tris {
		for k := range 3 {
			e := edgeKey(t[k], t[(k+1)%3])
			if lines[e] {
				continue
			}
			if o, ok := byEdge[e]; ok {
				a, b := find(o), find(int32(ti))
				parent[max(a, b)] = min(a, b)
			} else {
				byEdge[e] = int32(ti)
			}
		}
	}
	region := make([]int32, len(pc.Tris))
	ids := map[int32]int32{}
	for ti := range pc.Tris {
		r := find(int32(ti))
		id, ok := ids[r]
		if !ok {
			id = int32(len(ids))
			ids[r] = id
		}
		region[ti] = id
	}
	return region, len(ids)
}

// EvenMaterials gives each region the material covering most of its
// area, so every region is one material.
func (pc *Piece) EvenMaterials() {
	region, n := pc.Regions()
	area := make([]map[uint16]float64, n)
	for ti, t := range pc.Tris {
		r := region[ti]
		if area[r] == nil {
			area[r] = map[uint16]float64{}
		}
		a := cross2(pc.UV[t[0]], pc.UV[t[1]], pc.UV[t[2]])
		area[r][pc.TriMat[ti]] += max(a, 0) + 1e-12
	}
	best := make([]uint16, n)
	for r, as := range area {
		ba := -1.0
		for m, a := range as {
			if a > ba || a == ba && m < best[r] {
				best[r], ba = m, a
			}
		}
	}
	for ti := range pc.TriMat {
		pc.TriMat[ti] = best[region[ti]]
	}
}
