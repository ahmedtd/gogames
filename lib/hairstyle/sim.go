package hairstyle

import (
	"math"
	"slices"

	"github.com/ahmedtd/vmath/vec3"
)

// Sim simulates a grown style's guides (docs/hairstyles.md, the solver):
// each rooted by its first two points, which follow their targets; the
// rest falling under gravity, kept to their segments' lengths by
// follow-the-leader (Müller et al. 2012, with its velocity correction),
// pulled towards their rest lie in their parent segment's frame (local
// shape, strongest at the root), held near their targets as far as the
// caller says, and pushed out of the colliders. Fields may be changed
// between steps.
type Sim struct {
	G *Grown
	// X are the guides' points (as Grown.Rest), V their velocities.
	X, V []vec3.T
	// Target is where each point is skinned to this frame (Strands'
	// Move); steps move the targets smoothly from the last step's to
	// these. MaxDist is how far each point may be from its target
	// (math.Inf(1): free), Drive the rate per second it is pulled there.
	Target  []vec3.T
	MaxDist []float64
	Drive   []float64

	// Along is each point's distance down its guide from the root, at
	// rest (m).
	Along []float64

	Gravity vec3.T
	// Damping is the fraction of velocity lost a second; Friction the
	// fraction of the velocity along a collider lost at each touch.
	Damping, Friction float64
	// Substeps is how many substeps a Step takes.
	Substeps int
	// Shape is the fraction of the way to its rest lie a point is pulled
	// a substep, at the root, falling off as exp(-along/ShapeLength).
	Shape, ShapeLength float64
	// Radius is a point's collision radius.
	Radius float64

	// Ties are the ties' rings (Grown.Ties), in order.
	Ties []SimTie

	lastTarget []vec3.T
	lastCol    Colliders
	p, corr    []vec3.T
	contact    []bool
	prep       []prepCapsule
	// near lists, for each run of simRun points of a guide, the
	// capsules that may reach it this step: near[nearAt[k]:nearAt[k+1]]
	// for run k (the point's index / simRun, guide by guide).
	near   []int32
	nearAt []int32
	runOf  []int32
	// shapeK and driveK are each point's shape and drive fractions a
	// substep, for this step.
	shapeK, driveK []float64
	// The hair's room (volume.go): each point's, whether the pass moves
	// it, the grid, and this step's push, a share each substep.
	vol    []float64
	move   []bool
	grid   volGrid
	push   []vec3.T
	pushed bool
	planes []Plane
	// The capsules near each bucket of volBucket nodes a side of the
	// grid: items[at[b]:at[b+1]], for solidAt.
	bucketDims [3]int
	bucketAt   []int32
	bucketItem []int32
}

// volBucket is how many of the volume grid's nodes a side of a bucket of
// capsules spans.
const volBucket = 2

// simRun is how many points of a guide share a list of the capsules
// near them, and simMargin how much further than they reach (m) a
// capsule is listed, past the motion the step may bring.
const (
	simRun    = 4
	simMargin = 0.02
)

// prepCapsule is a capsule ready to collide with: its axis, and a sphere
// round it (and a point's radius) to pass by quickly.
type prepCapsule struct {
	a, ab  vec3.T
	l2, r  float64
	mid    vec3.T
	reach2 float64
}

// SimTie is a tie's ring: its middle Pos, pulled to the middle of its
// guides' tied points, and held to Target (set each frame, as the
// points') by MaxDist and Drive.
type SimTie struct {
	Pos, Target    vec3.T
	MaxDist, Drive float64
	last           vec3.T
	driveK         float64
}

// Colliders are what the hair collides with in a step: capsules (a
// sphere's ends are the same point) and planes, kept in the same order
// from step to step so they move smoothly.
type Colliders struct {
	Capsules []Capsule
	Planes   []Plane
}

// Capsule is the points within R of segment AB.
type Capsule struct {
	A, B vec3.T
	R    float64
}

// Plane is the half-space below N·p = D (N a unit normal).
type Plane struct {
	N vec3.T
	D float64
}

// The solver's settings, as NewSim gives them.
const (
	simSubsteps = 2
	simDamping  = 1.5
	simFriction = 0.3
	simShape    = 0.5
	simShapeLen = 0.04
	simRadius   = 0.002
	// simFTLDamp is follow-the-leader's velocity correction (sdamping).
	simFTLDamp = 0.9
	// simShapeMin is the least shape pull worth making: past it, a point
	// hangs as it will.
	simShapeMin = 0.01
)

// NewSim is g's guides at their targets pts, at rest, unheld.
func NewSim(g *Grown, pts []vec3.T) *Sim {
	n := len(g.Rest)
	s := &Sim{
		G: g, X: make([]vec3.T, n), V: make([]vec3.T, n),
		Target: make([]vec3.T, n), MaxDist: make([]float64, n), Drive: make([]float64, n),
		Along:   make([]float64, n),
		Gravity: vec3.T{0, -gravity, 0}, Damping: simDamping, Friction: simFriction,
		Substeps: simSubsteps, Shape: simShape, ShapeLength: simShapeLen, Radius: simRadius,
		p: make([]vec3.T, n), corr: make([]vec3.T, n), contact: make([]bool, n),
	}
	for _, gd := range g.Guides {
		for j := 1; j < gd.N; j++ {
			s.Along[gd.First+j] = s.Along[gd.First+j-1] + gd.Seg
		}
	}
	for i := range s.MaxDist {
		s.MaxDist[i] = math.Inf(1)
	}
	s.vol, s.move = g.volumes()
	s.push = make([]vec3.T, n)
	s.grid.solidAt, s.grid.framed = s.solidAt, s.bucket
	s.Reset(pts)
	return s
}

// bucket lists, for each bucket of the grid's nodes, the capsules within
// a cell of it.
func (s *Sim) bucket() {
	g := &s.grid
	nb := 1
	for k := range 3 {
		s.bucketDims[k] = (g.dims[k] + volBucket - 1) / volBucket
		nb *= s.bucketDims[k]
	}
	s.bucketAt = append(s.bucketAt[:0], make([]int32, nb+1)...)
	size := volBucket * volCell
	ranges := func(c *prepCapsule) (lo, hi [3]int, ok bool) {
		b := vec3.AddVV(c.a, c.ab)
		reach := c.r - s.Radius + volCell
		for k := range 3 {
			lo[k] = max(int(math.Floor((min(c.a[k], b[k])-reach-g.origin[k])/size)), 0)
			hi[k] = min(int(math.Floor((max(c.a[k], b[k])+reach-g.origin[k])/size)), s.bucketDims[k]-1)
			if lo[k] > hi[k] {
				return lo, hi, false
			}
		}
		return lo, hi, true
	}
	each := func(f func(b int32, ci int32)) {
		for ci := range s.prep {
			lo, hi, ok := ranges(&s.prep[ci])
			if !ok {
				continue
			}
			for z := lo[2]; z <= hi[2]; z++ {
				for y := lo[1]; y <= hi[1]; y++ {
					for x := lo[0]; x <= hi[0]; x++ {
						f(int32((z*s.bucketDims[1]+y)*s.bucketDims[0]+x), int32(ci))
					}
				}
			}
		}
	}
	each(func(b, _ int32) { s.bucketAt[b+1]++ })
	for b := range nb {
		s.bucketAt[b+1] += s.bucketAt[b]
	}
	s.bucketItem = append(s.bucketItem[:0], make([]int32, s.bucketAt[nb])...)
	fill := slices.Clone(s.bucketAt[:nb])
	each(func(b, ci int32) { s.bucketItem[fill[b]] = ci; fill[b]++ })
}

// solidAt is the signed distance from p, a node of the grid, to the
// nearest collider of this substep's (negative inside), or +Inf past a
// cell of them all.
func (s *Sim) solidAt(p vec3.T) float64 {
	d := math.Inf(1)
	g := &s.grid
	var b [3]int
	for k := range 3 {
		b[k] = min(max(int((p[k]-g.origin[k])/(volBucket*volCell)), 0), s.bucketDims[k]-1)
	}
	bi := (b[2]*s.bucketDims[1]+b[1])*s.bucketDims[0] + b[0]
	for _, ci := range s.bucketItem[s.bucketAt[bi]:s.bucketAt[bi+1]] {
		c := &s.prep[ci]
		t := 0.0
		if c.l2 > 0 {
			t = min(max(vec3.IProd(vec3.SubVV(p, c.a), c.ab)/c.l2, 0), 1)
		}
		d = min(d, vec3.SubVV(p, vec3.AddVV(c.a, vec3.MulVS(c.ab, t))).Norm()-(c.r-s.Radius))
	}
	for _, pl := range s.planes {
		d = min(d, vec3.IProd(pl.N, p)-pl.D)
	}
	return d
}

// volume finds this step's push for each point the volume pass moves,
// from where the points are: out of crowded hair, and off the body.
func (s *Sim) volume() {
	s.grid.build(s.X, s.vol)
	s.pushed = false
	for i, p := range s.X {
		s.push[i] = vec3.T{}
		if s.move[i] {
			s.push[i] = s.grid.push(p)
			s.pushed = s.pushed || s.push[i] != (vec3.T{})
		}
	}
}

// Reset puts the points at pts, still, and takes them as the targets.
func (s *Sim) Reset(pts []vec3.T) {
	copy(s.X, pts)
	copy(s.Target, pts)
	clear(s.V)
	s.lastTarget = append(s.lastTarget[:0], pts...)
	s.lastCol = Colliders{}
	if len(s.Ties) != len(s.G.Ties) {
		s.Ties = make([]SimTie, len(s.G.Ties))
		for i := range s.Ties {
			s.Ties[i].MaxDist = math.Inf(1)
		}
	}
}

// ResetTies puts the ties' rings at pos, still, and takes them as their
// targets.
func (s *Sim) ResetTies(pos []vec3.T) {
	for i, p := range pos {
		t := &s.Ties[i]
		t.Pos, t.Target, t.last = p, p, p
	}
}

// Step advances the hair by dt seconds against col.
func (s *Sim) Step(dt float64, col Colliders) {
	if dt <= 0 || len(s.X) == 0 {
		return
	}
	n := max(s.Substeps, 1)
	h := dt / float64(n)
	smooth := len(s.lastCol.Capsules) == len(col.Capsules)
	s.listNear(dt, col, smooth)
	if len(s.shapeK) != len(s.X) {
		s.shapeK, s.driveK = make([]float64, len(s.X)), make([]float64, len(s.X))
	}
	for i := range s.X {
		s.shapeK[i] = 0
		if k := s.Shape * math.Exp(-s.Along[i]/s.ShapeLength); k > simShapeMin {
			s.shapeK[i] = k
		}
		s.driveK[i] = 1 - math.Exp(-s.Drive[i]*h)
	}
	sub := Colliders{Capsules: make([]Capsule, len(col.Capsules)), Planes: col.Planes}
	tgt := make([]vec3.T, len(s.X))
	tgtTies := make([]vec3.T, len(s.Ties))
	for i := range s.Ties {
		s.Ties[i].driveK = 1 - math.Exp(-s.Ties[i].Drive*h)
	}
	for k := range n {
		f := float64(k+1) / float64(n)
		for i := range tgt {
			tgt[i] = lerp(s.lastTarget[i], s.Target[i], f)
		}
		for i, t := range s.Ties {
			tgtTies[i] = lerp(t.last, t.Target, f)
		}
		for i, c := range col.Capsules {
			if smooth {
				l := s.lastCol.Capsules[i]
				c = Capsule{A: lerp(l.A, c.A, f), B: lerp(l.B, c.B, f), R: c.R}
			}
			sub.Capsules[i] = c
		}
		s.substep(h, tgt, tgtTies, sub, k == 0, 1/float64(n))
	}
	copy(s.lastTarget, s.Target)
	for i := range s.Ties {
		s.Ties[i].last = s.Ties[i].Target
	}
	s.lastCol = Colliders{Capsules: append(s.lastCol.Capsules[:0], col.Capsules...)}
}

// substep advances the hair h seconds; the first of a step finds the
// step's volume push, and each moves the points share of it.
func (s *Sim) substep(h float64, tgt, tgtTies []vec3.T, col Colliders, first bool, share float64) {
	keep := math.Max(0, 1-s.Damping*h)
	s.prep = s.prep[:0]
	for _, c := range col.Capsules {
		ab := vec3.SubVV(c.B, c.A)
		r := c.R + s.Radius
		reach := ab.Norm()/2 + r
		s.prep = append(s.prep, prepCapsule{a: c.A, ab: ab, l2: vec3.IProd(ab, ab), r: r, mid: vec3.AddVV(c.A, vec3.MulVS(ab, 0.5)), reach2: reach * reach})
	}
	s.planes = col.Planes
	if first {
		s.volume()
	}
	g := s.G
	for _, gd := range g.Guides {
		f := gd.First
		// The roots follow their targets.
		for j := range min(2, gd.N) {
			i := f + j
			s.V[i] = vec3.MulVS(vec3.SubVV(tgt[i], s.X[i]), 1/h)
			s.p[i] = tgt[i]
			s.corr[i] = vec3.T{}
		}
		for j := 2; j < gd.N; j++ {
			i := f + j
			s.V[i] = vec3.AddVV(vec3.MulVS(s.V[i], keep), vec3.MulVS(s.Gravity, h))
			s.p[i] = vec3.AddVV(s.X[i], vec3.MulVS(s.V[i], h))
			if s.pushed {
				s.p[i] = vec3.AddVV(s.p[i], vec3.MulVS(s.push[i], share))
			}
		}
		for j := 2; j < gd.N; j++ {
			i := f + j
			p := s.p[i]
			// Local shape: the rest segment, turned as its parent turned
			// from rest.
			if k := s.shapeK[i]; k > 0 {
				a := vec3.SubVV(g.Rest[i-1], g.Rest[i-2])
				b := vec3.SubVV(s.p[i-1], s.p[i-2])
				if d, ok := turn(a, b, vec3.SubVV(g.Rest[i], g.Rest[i-1])); ok {
					p = vec3.AddVV(p, vec3.MulVS(vec3.SubVV(vec3.AddVV(s.p[i-1], d), p), k))
				}
			}
			// The hold.
			if k := s.driveK[i]; k > 0 {
				p = vec3.AddVV(p, vec3.MulVS(vec3.SubVV(tgt[i], p), k))
			}
			if m := s.MaxDist[i]; !math.IsInf(m, 1) {
				if d := vec3.SubVV(p, tgt[i]); vec3.IProd(d, d) > m*m {
					p = vec3.AddVV(tgt[i], vec3.MulVS(d, m/d.Norm()))
				}
			}
			// Follow the leader, then out of the colliders.
			q := vec3.AddVV(s.p[i-1], vec3.MulVS(unitOr(vec3.SubVV(p, s.p[i-1]), vec3.T{0, -1, 0}), gd.Seg))
			s.corr[i] = vec3.SubVV(q, p)
			s.p[i], s.contact[i] = s.collide(q, col, s.runOf[i])
		}
	}
	s.tie(tgtTies, col)
	for _, gd := range g.Guides {
		f := gd.First
		for j := 2; j < gd.N; j++ {
			i := f + j
			v := vec3.MulVS(vec3.SubVV(s.p[i], s.X[i]), 1/h)
			if s.pushed {
				// The push moves the point, at no speed, and stops it
				// moving against it.
				v = unpushed(vec3.SubVV(v, vec3.MulVS(s.push[i], share/h)), s.push[i])
			}
			if j+1 < gd.N {
				v = vec3.SubVV(v, vec3.MulVS(s.corr[i+1], simFTLDamp/h))
			}
			if s.contact[i] {
				v = vec3.MulVS(v, 1-s.Friction)
			}
			s.V[i] = v
		}
		for j := range gd.N {
			s.X[f+j] = s.p[f+j]
		}
	}
}

// tie moves each tie to the middle of its guides' tied points, held to
// its target tgt, and takes each guide through its ring, its points past
// the ring after it, out of the colliders.
func (s *Sim) tie(tgt []vec3.T, col Colliders) {
	g := s.G
	for ti := range s.Ties {
		t := &s.Ties[ti]
		gt := &g.Ties[ti]
		if len(gt.Guides) == 0 {
			continue
		}
		var mid vec3.T
		for _, gi := range gt.Guides {
			gd := &g.Guides[gi]
			mid = vec3.AddVV(mid, s.p[gd.First+gd.TieAt])
		}
		p := vec3.MulVS(mid, 1/float64(len(gt.Guides)))
		p = vec3.AddVV(p, vec3.MulVS(vec3.SubVV(tgt[ti], p), t.driveK))
		if m := t.MaxDist; !math.IsInf(m, 1) {
			if d := vec3.SubVV(p, tgt[ti]); vec3.IProd(d, d) > m*m {
				p = vec3.AddVV(tgt[ti], vec3.MulVS(d, m/d.Norm()))
			}
		}
		t.Pos = p
		for _, gi := range gt.Guides {
			gd := &g.Guides[gi]
			x := s.p[gd.First : gd.First+gd.N]
			Reach(x, gd.TieAt, gd.Seg, t.Pos, gt.Radius)
			for j := 2; j < gd.N; j++ {
				i := gd.First + j
				s.p[i], s.contact[i] = s.collide(s.p[i], col, s.runOf[i])
			}
		}
	}
}

// collide pushes p out of the colliders, by Radius, and reports whether
// it touched one.
func (s *Sim) collide(p vec3.T, col Colliders, run int32) (vec3.T, bool) {
	hit := false
	for _, ci := range s.near[s.nearAt[run]:s.nearAt[run+1]] {
		c := &s.prep[ci]
		if m := vec3.SubVV(p, c.mid); vec3.IProd(m, m) >= c.reach2 {
			continue
		}
		t := 0.0
		if c.l2 > 0 {
			t = min(max(vec3.IProd(vec3.SubVV(p, c.a), c.ab)/c.l2, 0), 1)
		}
		q := vec3.AddVV(c.a, vec3.MulVS(c.ab, t))
		d := vec3.SubVV(p, q)
		if d2 := vec3.IProd(d, d); d2 < c.r*c.r {
			p = vec3.AddVV(q, vec3.MulVS(unitOr(d, vec3.T{0, 1, 0}), c.r))
			hit = true
		}
	}
	for _, pl := range col.Planes {
		if d := vec3.IProd(p, pl.N) - pl.D - s.Radius; d < 0 {
			p = vec3.SubVV(p, vec3.MulVS(pl.N, d))
			hit = true
		}
	}
	return p, hit
}

// listNear lists, for each run of points, the capsules that may reach
// it in a step of dt: within their reach of the run's points as they
// are, past how far the run and the capsule may move.
func (s *Sim) listNear(dt float64, col Colliders, smooth bool) {
	g := s.G
	if s.runOf == nil {
		s.runOf = make([]int32, len(s.X))
		k := int32(0)
		for _, gd := range g.Guides {
			for j := range gd.N {
				if j > 0 && j%simRun == 0 {
					k++
				}
				s.runOf[gd.First+j] = k
			}
			k++
		}
		s.nearAt = make([]int32, k+1)
	}
	type bound struct {
		mid   vec3.T
		reach float64
	}
	caps := make([]bound, len(col.Capsules))
	for i, c := range col.Capsules {
		ab := vec3.SubVV(c.B, c.A)
		b := bound{mid: vec3.AddVV(c.A, vec3.MulVS(ab, 0.5)), reach: ab.Norm()/2 + c.R + s.Radius}
		if smooth {
			l := s.lastCol.Capsules[i]
			b.reach += max(vec3.SubVV(c.A, l.A).Norm(), vec3.SubVV(c.B, l.B).Norm())
		}
		caps[i] = b
	}
	s.near = s.near[:0]
	run := int32(-1)
	var lo, hi vec3.T
	var speed float64
	flush := func() {
		if run < 0 {
			return
		}
		mid := vec3.MulVS(vec3.AddVV(lo, hi), 0.5)
		r := vec3.SubVV(hi, lo).Norm()/2 + speed*dt + simMargin
		for ci, b := range caps {
			if d := vec3.SubVV(mid, b.mid); vec3.IProd(d, d) < (r+b.reach)*(r+b.reach) {
				s.near = append(s.near, int32(ci))
			}
		}
		s.nearAt[run+1] = int32(len(s.near))
	}
	for i, p := range s.X {
		if k := s.runOf[i]; k != run {
			flush()
			run, lo, hi, speed = k, p, p, 0
		}
		for a := range 3 {
			lo[a], hi[a] = min(lo[a], p[a]), max(hi[a], p[a])
		}
		speed = max(speed, s.V[i].Norm()+vec3.SubVV(s.Target[i], s.lastTarget[i]).Norm()/dt)
	}
	flush()
}

// turn is c turned by the least rotation taking a's direction to b's.
func turn(a, b, c vec3.T) (vec3.T, bool) {
	la, lb := a.Norm(), b.Norm()
	if la < 1e-12 || lb < 1e-12 {
		return c, false
	}
	a, b = vec3.MulVS(a, 1/la), vec3.MulVS(b, 1/lb)
	cos := vec3.IProd(a, b)
	if cos < -0.999 {
		return c, false
	}
	v := vec3.CProd(a, b)
	vc := vec3.CProd(v, c)
	return vec3.AddVV(vec3.AddVV(c, vc), vec3.MulVS(vec3.CProd(v, vc), 1/(1+cos))), true
}

func lerp(a, b vec3.T, f float64) vec3.T { return vec3.AddVV(a, vec3.MulVS(vec3.SubVV(b, a), f)) }
