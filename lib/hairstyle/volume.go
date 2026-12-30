package hairstyle

import (
	"math"

	"github.com/ahmedtd/vmath/vec3"
)

// Hair's volume (docs/hairstyles.md, volume): each guide stands for the
// strands of its share of the scalp, and they take room. A guide's
// points spread their room into a grid, trilinearly; where a node holds
// more than it can (counting what of it is inside the body as full),
// points are pushed down the overflow's gradient: out of crowded hair,
// and, against the head, outwards off it. Only overflow pushes, so hair
// is never drawn together. The push is a correction of position, as a
// collider's is, not a force: it moves a point at most volMaxMove of a
// cell a step, gives it no speed, and takes away its speed against the
// push (else gravity's, gathering, wins over a bounded push, and hair on
// top of the head lies flat). It only takes energy out, so it settles
// and does not ring.
const (
	// MaxFill is a guide's cross-section over its share of the scalp's
	// area at Volume 1. Strands 70 µm across, 170 to a cm² of scalp, are
	// 0.6% of it; lying loosely, crossing and lifting at the roots, they
	// take some ten times that. The grid, a cell across, needs more
	// still before the hair on the head fills half a cell and pushes:
	// this is set by eye, on the sphere head and the body.
	MaxFill = 0.3
	// volCell is the grid's spacing (m): about the guides'.
	volCell = 0.015
	// volPush is how far down the overflow's gradient a point is pushed,
	// in cells per unit of overflow across a cell; volMaxMove the most it
	// moves a step, in cells.
	volPush    = 0.5
	volMaxMove = 0.2
	// volMaxDim is the most nodes along the grid's side: hair further
	// out is left as it is.
	volMaxDim = 160
)

// volGrid is the hair's fill, node by node: hair's room over a cell's,
// and its overflow, counting what of the node is inside the body as full
// (a node with no hair has none, so only those with hair ask the body).
type volGrid struct {
	origin vec3.T
	dims   [3]int
	hair   []float64
	over   []float64
	// grad is the overflow's gradient at each node holding hair (per
	// cell); any says some node overflows.
	grad []vec3.T
	any  bool
	// off are a cell's corners' offsets from its low corner's index.
	off [8]int
	// solidAt is the signed distance from p to the body's surface
	// (negative inside, +Inf for far).
	solidAt func(p vec3.T) float64
	// framed, if set, is told when a build has placed the grid, before
	// it asks solidAt.
	framed func()
}

// build spreads the points' room vol (m³) into a new grid round them.
func (g *volGrid) build(x []vec3.T, vol []float64) {
	lo, hi := vec3.T{math.Inf(1), math.Inf(1), math.Inf(1)}, vec3.T{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	for i, p := range x {
		if vol[i] > 0 {
			for k := range 3 {
				lo[k], hi[k] = min(lo[k], p[k]), max(hi[k], p[k])
			}
		}
	}
	n := 0
	if lo[0] <= hi[0] {
		n = 1
		for k := range 3 {
			g.origin[k] = math.Floor(lo[k]/volCell)*volCell - volCell
			g.dims[k] = min(int((hi[k]-g.origin[k])/volCell)+3, volMaxDim)
			n *= g.dims[k]
		}
	}
	if cap(g.hair) < n {
		g.hair, g.over, g.grad = make([]float64, n), make([]float64, n), make([]vec3.T, n)
	}
	g.hair, g.over, g.grad = g.hair[:n], g.over[:n], g.grad[:n]
	g.any = false
	for k := range 8 {
		g.off[k] = k&1 + (k>>1&1)*g.dims[0] + (k>>2&1)*g.dims[0]*g.dims[1]
	}
	if g.framed != nil {
		g.framed()
	}
	clear(g.hair)
	clear(g.grad)
	if n == 0 {
		return
	}
	per := 1 / (volCell * volCell * volCell)
	for i, p := range x {
		if vol[i] <= 0 {
			continue
		}
		at, w, ok := g.cell(p)
		if !ok {
			continue
		}
		v := vol[i] * per
		for k, o := range g.off {
			g.hair[at+o] += v * w[k]
		}
	}
	i := 0
	for z := range g.dims[2] {
		for y := range g.dims[1] {
			for x := range g.dims[0] {
				g.over[i] = 0
				if h := g.hair[i]; h > 0 {
					solid := 0.0
					if g.solidAt != nil {
						p := vec3.AddVV(g.origin, vec3.MulVS(vec3.T{float64(x), float64(y), float64(z)}, volCell))
						solid = min(max(0.5-g.solidAt(p)/volCell, 0), 1)
					}
					g.over[i] = max(h+solid-1, 0)
					g.any = g.any || g.over[i] > 0
				}
				i++
			}
		}
	}
	if !g.any {
		return
	}
	// The gradient, once a node with hair (not at the grid's edge, past
	// the hair): the points blend their cells' corners'.
	sy, sz := g.dims[0], g.dims[0]*g.dims[1]
	i = 0
	for z := range g.dims[2] {
		for y := range g.dims[1] {
			for x := range g.dims[0] {
				if g.hair[i] > 0 && x > 0 && y > 0 && z > 0 && x+1 < g.dims[0] && y+1 < g.dims[1] && z+1 < g.dims[2] {
					o := g.over
					g.grad[i] = vec3.MulVS(vec3.T{o[i+1] - o[i-1], o[i+sy] - o[i-sy], o[i+sz] - o[i-sz]}, 0.5)
				}
				i++
			}
		}
	}
}

// cell is p's cell, by its low corner's index, and its corners'
// trilinear weights (in off's order), if the cell is in the grid.
func (g *volGrid) cell(p vec3.T) (int, [8]float64, bool) {
	var c [3]int
	var f [3]float64
	for k := range 3 {
		u := (p[k] - g.origin[k]) / volCell
		if !(u >= 0) {
			return 0, [8]float64{}, false
		}
		c[k] = int(u)
		f[k] = u - float64(c[k])
		if c[k]+1 >= g.dims[k] {
			return 0, [8]float64{}, false
		}
	}
	x0, x1 := 1-f[0], f[0]
	y0, y1 := 1-f[1], f[1]
	z0, z1 := 1-f[2], f[2]
	return g.index(c[0], c[1], c[2]), [8]float64{
		x0 * y0 * z0, x1 * y0 * z0, x0 * y1 * z0, x1 * y1 * z0,
		x0 * y0 * z1, x1 * y0 * z1, x0 * y1 * z1, x1 * y1 * z1,
	}, true
}

func (g *volGrid) index(x, y, z int) int { return (z*g.dims[1]+y)*g.dims[0] + x }

// push is how far a point at p is pushed: down the overflow's gradient,
// at the nodes round it blended trilinearly.
func (g *volGrid) push(p vec3.T) vec3.T {
	if !g.any {
		return vec3.T{}
	}
	at, w, ok := g.cell(p)
	if !ok {
		return vec3.T{}
	}
	var grad vec3.T
	for k, o := range g.off {
		gk := &g.grad[at+o]
		grad[0] += gk[0] * w[k]
		grad[1] += gk[1] * w[k]
		grad[2] += gk[2] * w[k]
	}
	d := vec3.MulVS(grad, -volPush*volCell)
	if l, m := d.Norm(), volMaxMove*volCell; l > m {
		d = vec3.MulVS(d, m/l)
	}
	return d
}

// volumes are the room each of g's points takes (m³), and whether the
// volume pass moves it: not a root's, nor one within volTieNear points
// of its tie (the ring gathers the hair tighter than it lies).
func (g *Grown) volumes() ([]float64, []bool) {
	vol := make([]float64, len(g.Rest))
	move := make([]bool, len(g.Rest))
	for _, gd := range g.Guides {
		for j := range gd.N {
			i := gd.First + j
			vol[i] = gd.Area * gd.Seg
			move[i] = vol[i] > 0 && j >= 2 && (gd.Tie < 0 || abs(j-gd.TieAt) > volTieNear)
		}
	}
	return vol, move
}

// volTieNear is how many points either side of its tied point the volume
// pass leaves to the tie.
const volTieNear = 2

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// unpushed is velocity v less its part against push d: hair pushed out
// of crowded hair stops moving into it, as at a collider.
func unpushed(v, d vec3.T) vec3.T {
	l2 := vec3.IProd(d, d)
	if l2 == 0 {
		return v
	}
	if a := vec3.IProd(v, d); a < 0 {
		return vec3.SubVV(v, vec3.MulVS(d, a/l2))
	}
	return v
}
