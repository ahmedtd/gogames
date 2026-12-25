package cloth

import (
	"math"

	"github.com/ahmedtd/gogames/lib/vmath/vec3"
)

// GridSpec is how a grid of cloth behaves.
type GridSpec struct {
	// Mass is the cloth's total mass, in kilograms, shared equally by
	// its free particles.
	Mass float64
	// Radius is the particles' collision radius, in meters.
	Radius float64
	// Stretch, Shear and Bend are the compliances of the constraints
	// along the grid's lines, across its cells' diagonals, and over two
	// cells (which resist folding), when stretched.
	Stretch, Shear, Bend float64
	// Squeeze is every constraint's compliance when squeezed: cloth
	// buckles easily.
	Squeeze float64
	// Slack is how much longer than the rest distance down the cloth a
	// tether lets a particle go from its anchor, as a fraction.
	Slack float64
}

// DefaultGrid is a light cotton skirt's: 0.3 kg, particles 3 cm in
// radius, rigid along its lines, a little give across them, soft to fold
// and to squeeze.
var DefaultGrid = GridSpec{Mass: 0.3, Radius: 0.03, Stretch: 0, Shear: 1e-3, Bend: 0.5, Squeeze: 0.2, Slack: 0.02}

// Grid makes cloth from rows of points: row i, column j is particle
// i*cols+j. The first row is pinned to its targets, which start at the
// points (a waistband); every other particle is free, tethered to the
// first row's particle in its column. Closed joins each row's last column
// to its first (a skirt's tube). Targets start at the points, with normals
// from the grid, every hold off.
func Grid(rows [][]vec3.T, closed bool, spec GridSpec) *Cloth {
	nr := len(rows)
	if nr == 0 {
		return &Cloth{}
	}
	nc := len(rows[0])
	n := nr * nc
	c := &Cloth{
		X:          make([]vec3.T, n),
		V:          make([]vec3.T, n),
		W:          make([]float64, n),
		Radius:     spec.Radius,
		Target:     make([]vec3.T, n),
		Normal:     make([]vec3.T, n),
		MaxDist:    make([]float64, n),
		Drive:      make([]float64, n),
		Backstop:   make([]float64, n),
		Gravity:    vec3.T{0, -9.81, 0},
		Damping:    2,
		Friction:   0.5,
		Substeps:   10,
		HoldReturn: 0.5,
	}
	at := func(i, j int) int32 { return int32(i*nc + j) }
	free := (nr - 1) * nc
	w := 0.0
	if free > 0 && spec.Mass > 0 {
		w = float64(free) / spec.Mass
	}
	for i, row := range rows {
		for j, p := range row {
			k := at(i, j)
			c.X[k], c.Target[k] = p, p
			c.MaxDist[k], c.Backstop[k] = math.Inf(1), math.Inf(1)
			if i > 0 {
				c.W[k] = w
			}
		}
	}
	add := func(a, b int32, compliance float64) {
		c.Constraints = append(c.Constraints, Constraint{A: a, B: b, Rest: vec3.SubVV(c.X[b], c.X[a]).Norm(), Compliance: compliance, Squeeze: max(compliance, spec.Squeeze)})
	}
	// Columns wrap on a closed grid.
	col := func(j int) (int, bool) {
		if j < nc {
			return j, true
		}
		if closed {
			return j % nc, true
		}
		return 0, false
	}
	span := nc
	if !closed {
		span = nc - 1
	}
	if closed && nc < 3 {
		span = nc - 1
	}
	// Along the lines.
	for i := range nr {
		for j := range span {
			jj, _ := col(j + 1)
			add(at(i, j), at(i, jj), spec.Stretch)
		}
	}
	for i := range nr - 1 {
		for j := range nc {
			add(at(i, j), at(i+1, j), spec.Stretch)
		}
	}
	// Across the cells.
	for i := range nr - 1 {
		for j := range span {
			jj, _ := col(j + 1)
			add(at(i, j), at(i+1, jj), spec.Shear)
			add(at(i, jj), at(i+1, j), spec.Shear)
		}
	}
	// Over two cells.
	for i := range nr {
		for j := range nc {
			if jj, ok := col(j + 2); ok && (closed && nc > 4 || j+2 < nc) {
				add(at(i, j), at(i, jj), spec.Bend)
			}
		}
	}
	for i := range nr - 2 {
		for j := range nc {
			add(at(i, j), at(i+2, j), spec.Bend)
		}
	}
	// Tethers: down each column from the first row.
	for j := range nc {
		down := 0.0
		for i := 1; i < nr; i++ {
			down += vec3.SubVV(c.X[at(i, j)], c.X[at(i-1, j)]).Norm()
			c.Tethers = append(c.Tethers, Tether{P: at(i, j), Anchor: at(0, j), Len: down * (1 + spec.Slack)})
		}
	}
	c.Normal = GridNormals(c.X, nr, nc, closed, c.Normal)
	return c
}

// GridNormals are the unit normals of a grid of nr rows and nc columns of
// points, into out (made if nil): the cross product of the directions
// across the rows and down the columns, so a tube whose rows go round
// anticlockwise seen from above and whose columns go down has outward
// normals.
func GridNormals(x []vec3.T, nr, nc int, closed bool, out []vec3.T) []vec3.T {
	if out == nil {
		out = make([]vec3.T, len(x))
	}
	for i := range nr {
		for j := range nc {
			jl, jr := j-1, j+1
			if closed {
				jl, jr = (j+nc-1)%nc, (j+1)%nc
			} else {
				jl, jr = max(jl, 0), min(jr, nc-1)
			}
			iu, id := max(i-1, 0), min(i+1, nr-1)
			across := vec3.SubVV(x[i*nc+jr], x[i*nc+jl])
			down := vec3.SubVV(x[id*nc+j], x[iu*nc+j])
			nn := vec3.CProd(down, across)
			if l := nn.Norm(); l > 1e-12 {
				out[i*nc+j] = vec3.DivVS(nn, l)
			}
		}
	}
	return out
}
