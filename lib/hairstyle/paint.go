package hairstyle

// Painted is how much of each texel of an n by n texture in the skin's UV
// layout (row 0 at v = 1, as the skin's texture) each region paints: a
// coverage in [0, 1], from four samples a texel, with the last region
// painted over the others where they overlap. Painted[i] is region i's.
func (s *Style) Painted(n int) [][]float32 {
	out := make([][]float32, len(s.Regions))
	owner := make([]int16, maskSize*maskSize)
	for i := range owner {
		owner[i] = -1
	}
	for ri := range s.Regions {
		for i, on := range newMask(&s.Regions[ri]) {
			if on {
				owner[i] = int16(ri)
			}
		}
		out[ri] = make([]float32, n*n)
	}
	at := func(u, v float64) int16 {
		x := min(max(int(u*maskSize), 0), maskSize-1)
		y := min(max(int(v*maskSize), 0), maskSize-1)
		return owner[y*maskSize+x]
	}
	for ty := range n {
		for tx := range n {
			for _, o := range [4][2]float64{{0.25, 0.25}, {0.75, 0.25}, {0.25, 0.75}, {0.75, 0.75}} {
				u := (float64(tx) + o[0]) / float64(n)
				v := 1 - (float64(ty)+o[1])/float64(n)
				if r := at(u, v); r >= 0 {
					out[r][ty*n+tx] += 0.25
				}
			}
		}
	}
	return out
}
