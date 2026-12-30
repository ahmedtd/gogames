package main

import (
	"log"
	"math"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// meshTopo is the skin's vertex adjacency and left-right mirror map.
type meshTopo struct {
	nbrs   [][]int32
	mirror []int32
}

func newMeshTopo(m *mh.Model) *meshTopo {
	n := m.BodyVerts
	t := &meshTopo{nbrs: make([][]int32, n), mirror: make([]int32, n)}
	add := func(a, b int32) {
		for _, x := range t.nbrs[a] {
			if x == b {
				return
			}
		}
		t.nbrs[a] = append(t.nbrs[a], b)
		t.nbrs[b] = append(t.nbrs[b], a)
	}
	for _, q := range m.BodyQuads {
		for i := 0; i < 4; i++ {
			add(q[i], q[(i+1)%4])
		}
	}
	// Mirror: nearest vertex to (-x, y, z), by a hash grid.
	const cell = 0.01
	key := func(p vec3.T) [3]int {
		return [3]int{int(math.Floor(p[0] / cell)), int(math.Floor(p[1] / cell)), int(math.Floor(p[2] / cell))}
	}
	grid := map[[3]int][]int32{}
	verts := m.Base.Verts
	for i := 0; i < n; i++ {
		k := key(verts[i])
		grid[k] = append(grid[k], int32(i))
	}
	for i := 0; i < n; i++ {
		p := verts[i]
		p[0] = -p[0]
		k := key(p)
		best, bd := int32(i), math.Inf(1)
		for dx := -1; dx <= 1; dx++ {
			for dy := -1; dy <= 1; dy++ {
				for dz := -1; dz <= 1; dz++ {
					for _, j := range grid[[3]int{k[0] + dx, k[1] + dy, k[2] + dz}] {
						if d := vec3.SubVV(verts[j], p).Norm(); d < bd {
							best, bd = j, d
						}
					}
				}
			}
		}
		t.mirror[i] = best
	}
	return t
}

// laplacian applies the combinatorial graph Laplacian (degree minus
// adjacency) to x.
func (t *meshTopo) laplacian(x, out []float64) {
	for i, nb := range t.nbrs {
		s := float64(len(nb)) * x[i]
		for _, j := range nb {
			s -= x[j]
		}
		out[i] = s
	}
}

// refineOpts tunes the free-form stage.
type refineOpts struct {
	iters  int
	smooth float64 // bending stiffness, relative to the data
}

// refine adds smooth, symmetric free-form offsets along the rest normals to
// the skin, fitting the silhouettes beyond what the MakeHuman controls can
// express. The head and hands are held to the template: the photos can't
// see them through hair, and finger poses vary.
func (ft *fitter) refine(opt refineOpts) error {
	m := ft.m
	n := m.BodyVerts
	topo := newMeshTopo(m)
	if ft.offsets == nil {
		ft.offsets = make([]vec3.T, n)
	}
	// Pin strength: 1 for the head, most of the way for hands.
	pin := make([]float64, n)
	for v := range pin {
		pin[v] = 1 - ft.region[v]
	}
	for it := 0; it < opt.iters; it++ {
		restN := vertexNormals(ft.body.rest[:n], ft.body.tris)
		refs := ft.activeFrames()
		evs := ft.evalAll(refs, evalOpts{reverse: true})
		d := make([]float64, n)
		b := make([]float64, n)
		var cost float64
		for i := range evs {
			fe := &evs[i]
			cost += fe.cost()
			for _, sm := range fe.samples {
				w := sm.w * irls(sm.r)
				vi := int(sm.v)
				u := mat33.MulMV(fe.lin[vi], restN[vi])
				jx, jy := fe.view.jacobian(fe.pos[vi])
				a := fe.scale * (sm.nx*vec3.IProd(jx, u) + sm.ny*vec3.IProd(jy, u))
				d[vi] += w * a * a
				b[vi] += w * a * sm.r
			}
		}
		// Share the data between mirror vertices, so the solution is
		// symmetric.
		ds, bs := make([]float64, n), make([]float64, n)
		for v := 0; v < n; v++ {
			mv := topo.mirror[v]
			ds[v] = (d[v] + d[mv]) / 2
			bs[v] = (b[v] + b[mv]) / 2
		}
		var dScale float64
		var cnt int
		for _, x := range ds {
			if x > 0 {
				dScale += x
				cnt++
			}
		}
		if cnt == 0 {
			return nil
		}
		dScale /= float64(cnt)
		lam := opt.smooth * dScale
		mu := 1e-3 * dScale
		// A light pull of the total offset toward zero keeps sparsely seen
		// regions near the template.
		keep := 0.05 * dScale
		big := 100 * dScale

		// Current offsets along the current normals (they were laid along
		// earlier normals, which differ little).
		o := make([]float64, n)
		for v := range o {
			o[v] = vec3.IProd(ft.offsets[v], restN[v])
		}
		tmp, tmp2 := make([]float64, n), make([]float64, n)
		apply := func(x, out []float64) {
			topo.laplacian(x, tmp)
			topo.laplacian(tmp, tmp2)
			for v := range out {
				out[v] = ds[v]*x[v] + lam*tmp2[v] + (mu+keep+big*pin[v])*x[v]
			}
		}
		rhs := make([]float64, n)
		topo.laplacian(o, tmp)
		topo.laplacian(tmp, tmp2)
		for v := range rhs {
			rhs[v] = -bs[v] - lam*tmp2[v] - (keep+big*pin[v])*o[v]
		}
		h := conjugateGradient(apply, rhs, 400)
		var maxH float64
		for v := range h {
			h[v] = max(-0.01, min(0.01, h[v]))
			maxH = max(maxH, math.Abs(h[v]))
			ft.offsets[v] = vec3.AddVV(ft.offsets[v], vec3.MulVS(restN[v], h[v]))
		}
		if err := ft.rebuild(); err != nil {
			return err
		}
		if err := ft.lm(freeSet{camera: true, pose: true, armD: true}, 3, true, "cameras+pose"); err != nil {
			return err
		}
		log.Printf("  refine %d: cost %.2f, largest step %.1f mm", it, cost, maxH*1000)
	}
	return nil
}

// conjugateGradient solves A x = b for symmetric positive definite A.
func conjugateGradient(apply func(x, out []float64), b []float64, iters int) []float64 {
	n := len(b)
	x := make([]float64, n)
	r := append([]float64(nil), b...)
	p := append([]float64(nil), b...)
	ap := make([]float64, n)
	rr := dotf(r, r)
	b2 := rr
	for it := 0; it < iters && rr > 1e-12*b2; it++ {
		apply(p, ap)
		alpha := rr / dotf(p, ap)
		for i := range x {
			x[i] += alpha * p[i]
			r[i] -= alpha * ap[i]
		}
		rn := dotf(r, r)
		beta := rn / rr
		rr = rn
		for i := range p {
			p[i] = r[i] + beta*p[i]
		}
	}
	return x
}

func dotf(a, b []float64) float64 {
	var s float64
	for i := range a {
		s += a[i] * b[i]
	}
	return s
}
