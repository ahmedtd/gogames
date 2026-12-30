package biomech

import (
	"math"
	"slices"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

const (
	// ContactHeight: a sole point this close to the floor (m), or under
	// it, is on it...
	ContactHeight = 0.02
	// ContactSpeed: ...unless it moves faster than this (m/s): a foot
	// swinging past isn't planted.
	ContactSpeed = 0.5
	// Friction is the floor's coefficient: bare feet or soles on a floor.
	Friction = 0.8
	// Unsupported help is scaled so that 1 is a push from nowhere of a
	// tenth of the body's weight, or the weight off balance by this
	// (m)...
	unsupportedForce   = 0.1
	unsupportedBalance = 0.05
	// ...and the floor's share is found with a moment this many metres
	// of lever counted like a force.
	momentScale = 0.2
)

// Hands are the hands holding a load.
type Hands int

const (
	BothHands Hands = iota
	LeftHand
	RightHand
)

// Load is a mass held in the hands (shared equally by both).
type Load struct {
	Mass  float64
	Hands Hands
}

// Contact is a sole point on the floor and the floor's force on it.
type Contact struct {
	Part  int
	Point vec3.T
	Force vec3.T
}

// Result is the dynamics of one frame.
type Result struct {
	// Torque is each joint's torque (N·m, world): what the parent part
	// does to the child about the joint. Effort is it over the joint's
	// strength (Model.Effort).
	Torque []vec3.T
	Effort []float64
	// Worst is the joint with the most effort, and WorstEffort its.
	Worst       int
	WorstEffort float64
	// Contacts are the sole and palm points on the floor, with its force.
	Contacts []Contact
	// Support is the area the planted feet stand on: the hull of their
	// points, on the floor. COM is the body's centre of mass, with any
	// load.
	Support []vec3.T
	COM     vec3.T
	// Residual is the force and moment (about COM) the motion needs that
	// neither the floor nor the muscles can give: a push from nowhere.
	// Unsupported is it as an effort: 1 is a tenth of the body's weight
	// or the weight 5 cm off balance.
	Residual, ResidualMoment vec3.T
	Unsupported              float64

	// axes are each joint's effort about its axes (EffortAxes).
	axes [][3]float64
}

// Worse is the frame's worst effort, joint or support.
func (r *Result) Worse() float64 { return max(r.WorstEffort, r.Unsupported) }

// pyramid is the friction cone's four edges.
var pyramid = func() (e [4]vec3.T) {
	for k := range e {
		t := [4]vec3.T{{1, 0, 0}, {-1, 0, 0}, {0, 0, 1}, {0, 0, -1}}[k]
		e[k] = vec3.Normalize(vec3.AddVV(vec3.T{0, 1, 0}, vec3.MulVS(t, Friction)))
	}
	return e
}()

// partState is a part's motion at a frame.
type partState struct {
	c, a, w, alpha vec3.T // centre, its acceleration; angular velocity, acceleration
	r              mat33.T
}

// Dynamics is the frame g1's dynamics: the joint torques and the
// floor's forces that move the body as the bone transforms g0, g1 and g2
// at times dt apart say, with loads in its hands. Pass one pose three
// times for a body standing still. The feet (and hands) are planted where
// their sole (or palm) points are on the floor (ContactHeight) and not
// sliding (ContactSpeed).
func (m *Model) Dynamics(g0, g1, g2 []mh.Affine, dt float64, loads []Load) Result {
	return m.dynamics(g0, g1, g2, dt, loads, nil)
}

// Frame is how a frame's dynamics are worked out in a solve.
type Frame struct {
	// Planted says which of the limbs (Model.Limbs: the feet, left and
	// right, then the hands) may be pushed on by the floor: each sole or
	// palm point fully within ContactHeight of it, and less as it rises
	// to twice that, however fast it moves.
	Planted [4]bool
	// Strength is each joint's strength, a fraction of its full; nil is
	// full strength everywhere.
	Strength []float64
	// warm is the floor's force columns in use last time, by sole point
	// and pyramid edge, to start the next from.
	warm []bool
}

// contactSlots is the floor's force columns: four pyramid edges at each
// limb's four sole or palm points.
const contactSlots = 4 * 4 * 4

// dynamics is Dynamics for a solve's frame (fr nil: detect the contacts).
func (m *Model) dynamics(g0, g1, g2 []mh.Affine, dt float64, loads []Load, fr *Frame) Result {
	n := len(m.Parts)
	var stBuf [16]partState
	st := stBuf[:0]
	if n > len(stBuf) {
		st = make([]partState, 0, n)
	}
	st = st[:n]
	for i, p := range m.Parts {
		a0, a1, a2 := g0[p.Root], g1[p.Root], g2[p.Root]
		c0, c1, c2 := a0.Apply(p.Center), a1.Apply(p.Center), a2.Apply(p.Center)
		wPrev := vec3.MulVS(rotVec(mat33.MulMM(a1.R, mat33.Transpose(a0.R))), 1/dt)
		wNext := vec3.MulVS(rotVec(mat33.MulMM(a2.R, mat33.Transpose(a1.R))), 1/dt)
		st[i] = partState{
			c:     c1,
			a:     vec3.MulVS(vec3.AddVV(vec3.SubVV(c2, vec3.MulVS(c1, 2)), c0), 1/(dt*dt)),
			w:     vec3.MulVS(vec3.AddVV(wPrev, wNext), 0.5),
			alpha: vec3.MulVS(vec3.SubVV(wNext, wPrev), 1/dt),
			r:     a1.R,
		}
	}
	res := Result{Torque: make([]vec3.T, len(m.Joints)), Effort: make([]float64, len(m.Joints)), Worst: -1, axes: make([][3]float64, len(m.Joints))}

	// Each part's inertial force and moment (about its centre).
	var fBuf, tBuf [16]vec3.T
	F, T := fBuf[:n:n], tBuf[:n:n]
	if n > 16 {
		F, T = make([]vec3.T, n), make([]vec3.T, n)
	}
	var com vec3.T
	mass := 0.0
	for i, p := range m.Parts {
		s := &st[i]
		F[i] = vec3.MulVS(vec3.SubVV(s.a, Gravity), p.Mass)
		iw := mat33.MulMM(mat33.MulMM(s.r, p.Inertia), mat33.Transpose(s.r))
		T[i] = vec3.AddVV(mat33.MulMV(iw, s.alpha), vec3.CProd(s.w, mat33.MulMV(iw, s.w)))
		com = vec3.AddVV(com, vec3.MulVS(s.c, p.Mass))
		mass += p.Mass
	}

	// The loads: each hand's share pushes on it as the load is moved.
	type force struct {
		part int
		at   vec3.T
		f    vec3.T
	}
	var ext []force
	for _, l := range loads {
		hands := []int{m.HandL, m.HandR}
		switch l.Hands {
		case LeftHand:
			hands = hands[:1]
		case RightHand:
			hands = hands[1:]
		}
		share := l.Mass / float64(len(hands))
		for _, h := range hands {
			q0, q1, q2 := g0[m.Parts[h].Root].Apply(m.Grips[h]), g1[m.Parts[h].Root].Apply(m.Grips[h]), g2[m.Parts[h].Root].Apply(m.Grips[h])
			acc := vec3.MulVS(vec3.AddVV(vec3.SubVV(q2, vec3.MulVS(q1, 2)), q0), 1/(dt*dt))
			ext = append(ext, force{h, q1, vec3.MulVS(vec3.SubVV(acc, Gravity), -share)})
			com = vec3.AddVV(com, vec3.MulVS(q1, share))
			mass += share
		}
	}
	com = vec3.MulVS(com, 1/mass)
	res.COM = com

	// What the floor must give: the parts' inertial wrench, less the
	// loads', about the centre of mass.
	var wf, wm vec3.T
	for i := range m.Parts {
		wf = vec3.AddVV(wf, F[i])
		wm = vec3.AddVV(vec3.AddVV(wm, T[i]), vec3.CProd(vec3.SubVV(st[i].c, com), F[i]))
	}
	for _, e := range ext {
		wf = vec3.SubVV(wf, e.f)
		wm = vec3.SubVV(wm, vec3.CProd(vec3.SubVV(e.at, com), e.f))
	}

	// The planted sole points, and the floor's forces on them: within
	// the friction cone (a pyramid of four edges), as near the need as
	// they can be. A point's columns are scaled by how much it is on the
	// floor (1 on it): a point leaving the floor gives less and less.
	var pts []Contact
	var weight []float64
	var slots []int
	for fi, f := range m.Limbs() {
		root := m.Parts[f].Root
		for si, sp := range m.Soles[f] {
			p1 := g1[root].Apply(sp)
			h := p1[1] - m.Ground
			w := 0.0
			if fr == nil {
				p0, p2 := g0[root].Apply(sp), g2[root].Apply(sp)
				v := vec3.MulVS(vec3.SubVV(p2, p0), 1/(2*dt))
				if h <= ContactHeight && math.Hypot(v[0], v[2]) <= ContactSpeed {
					w = 1
				}
			} else if fr.Planted[fi] {
				w = min(1, max(0, 2-h/ContactHeight))
			}
			if w > 0 {
				pts = append(pts, Contact{Part: f, Point: vec3.T{p1[0], m.Ground, p1[2]}})
				weight = append(weight, w)
				slots = append(slots, (fi*4+si)*4)
			}
		}
	}
	edges := pyramid
	cols := make([][6]float64, 0, 4*len(pts))
	for i, c := range pts {
		lever := vec3.SubVV(c.Point, com)
		for _, d := range edges {
			d = vec3.MulVS(d, weight[i])
			mo := vec3.MulVS(vec3.CProd(lever, d), 1/momentScale)
			cols = append(cols, [6]float64{d[0], d[1], d[2], mo[0], mo[1], mo[2]})
		}
	}
	want := [6]float64{wf[0], wf[1], wf[2], wm[0] / momentScale, wm[1] / momentScale, wm[2] / momentScale}
	var start []bool
	if fr != nil && fr.warm != nil {
		start = make([]bool, len(cols))
		for i, s := range slots {
			for k := range 4 {
				start[4*i+k] = fr.warm[s+k]
			}
		}
	}
	lambda := nnls(cols, want, 1e-6*mass*mass, start)
	if fr != nil {
		if fr.warm == nil {
			fr.warm = make([]bool, contactSlots)
		}
		clear(fr.warm)
		for i, s := range slots {
			for k := range 4 {
				fr.warm[s+k] = lambda[4*i+k] > 0
			}
		}
	}
	var gf, gm vec3.T
	for i, c := range pts {
		var f vec3.T
		for k, d := range edges {
			f = vec3.AddVV(f, vec3.MulVS(d, weight[i]*lambda[4*i+k]))
		}
		pts[i].Force = f
		gf = vec3.AddVV(gf, f)
		gm = vec3.AddVV(gm, vec3.CProd(vec3.SubVV(c.Point, com), f))
		if f.Norm() > 1e-6 {
			res.Contacts = append(res.Contacts, pts[i])
		}
		ext = append(ext, force{c.Part, c.Point, f})
	}
	if len(pts) > 0 {
		res.Support = hull(pts)
	}
	res.Residual, res.ResidualMoment = vec3.SubVV(wf, gf), vec3.SubVV(wm, gm)
	w := mass * -Gravity[1]
	uf := res.Residual.Norm() / (unsupportedForce * w)
	um := res.ResidualMoment.Norm() / (unsupportedBalance * w)
	res.Unsupported = math.Hypot(uf, um)

	// From the hands and feet in: each part's joint carries the part's
	// inertia, less what pushes on it, and its children's joints. The
	// pelvis takes the residual, so the joints carry only what the floor
	// and loads give.
	var jfBuf, jmBuf [16]vec3.T
	jf, jm := jfBuf[:n:n], jmBuf[:n:n] // the parent's force on the part, and moment about the pivot
	if n > 16 {
		jf, jm = make([]vec3.T, n), make([]vec3.T, n)
	}
	for i := n - 1; i >= 0; i-- {
		p := &m.Parts[i]
		pivot := g1[p.Root].Apply(p.Pivot)
		f := F[i]
		mo := vec3.AddVV(T[i], vec3.CProd(vec3.SubVV(st[i].c, pivot), F[i]))
		for _, e := range ext {
			if e.part == i {
				f = vec3.SubVV(f, e.f)
				mo = vec3.SubVV(mo, vec3.CProd(vec3.SubVV(e.at, pivot), e.f))
			}
		}
		for _, k := range m.kids[i] {
			kp := g1[m.Parts[k].Root].Apply(m.Parts[k].Pivot)
			f = vec3.AddVV(f, jf[k])
			mo = vec3.AddVV(vec3.AddVV(mo, jm[k]), vec3.CProd(vec3.SubVV(kp, pivot), jf[k]))
		}
		jf[i], jm[i] = f, mo
		if p.Joint >= 0 {
			res.Torque[p.Joint] = mo
			strength := 1.0
			if fr != nil && fr.Strength != nil {
				strength = fr.Strength[p.Joint]
			}
			r := m.EffortAxes(p.Joint, mo, g1, strength)
			res.axes[p.Joint] = r
			e := math.Sqrt(r[0]*r[0] + r[1]*r[1] + r[2]*r[2])
			res.Effort[p.Joint] = e
			if e > res.WorstEffort {
				res.Worst, res.WorstEffort = p.Joint, e
			}
		}
	}
	return res
}

// rotVec is a rotation's rotation vector: its axis times its angle.
func rotVec(r mat33.T) vec3.T {
	// The quaternion (Shepperd's method), then its angle.
	tr := r[0] + r[4] + r[8]
	var w, x, y, z float64
	switch {
	case tr > 0:
		s := math.Sqrt(tr+1) * 2
		w, x, y, z = s/4, (r[7]-r[5])/s, (r[2]-r[6])/s, (r[3]-r[1])/s
	case r[0] > r[4] && r[0] > r[8]:
		s := math.Sqrt(1+r[0]-r[4]-r[8]) * 2
		w, x, y, z = (r[7]-r[5])/s, s/4, (r[1]+r[3])/s, (r[2]+r[6])/s
	case r[4] > r[8]:
		s := math.Sqrt(1+r[4]-r[0]-r[8]) * 2
		w, x, y, z = (r[2]-r[6])/s, (r[1]+r[3])/s, s/4, (r[5]+r[7])/s
	default:
		s := math.Sqrt(1+r[8]-r[0]-r[4]) * 2
		w, x, y, z = (r[3]-r[1])/s, (r[2]+r[6])/s, (r[5]+r[7])/s, s/4
	}
	if w < 0 {
		w, x, y, z = -w, -x, -y, -z
	}
	sn := math.Sqrt(x*x + y*y + z*z)
	if sn < 1e-12 {
		return vec3.T{2 * x, 2 * y, 2 * z}
	}
	return vec3.MulVS(vec3.T{x, y, z}, 2*math.Atan2(sn, w)/sn)
}

// nnls is the λ ≥ 0 that brings Σ λ_j cols[j] nearest to want, with eps
// times |λ|² added (so a need several points can meet is shared among
// them): Lawson and Hanson's active-set method. With A the columns, each
// passive set's least squares (AᵀA + εI) z = Aᵀ want is solved as
// z = Aᵀ (A Aᵀ + εI)⁻¹ want, a 6×6 system however many columns there are.
//
// start, if not nil, is a guess at the columns in use: they are solved
// for first, dropping any that come out negative, and the method goes on
// from there. A guess near the answer saves most of the work.
func nnls(cols [][6]float64, want [6]float64, eps float64, start []bool) []float64 {
	n := len(cols)
	lambda := make([]float64, n)
	if n == 0 {
		return lambda
	}
	passive := make([]bool, n)
	z := make([]float64, n)
	if start != nil {
		copy(passive, start)
		for range n {
			solvePassive(cols, want, eps, passive, z)
			ok := true
			for j := range n {
				if passive[j] && z[j] <= 0 {
					passive[j], ok = false, false
				}
			}
			if ok {
				copy(lambda, z)
				break
			}
		}
	}
	// grad is the cost's descent along column j: a_j · (want - Aλ) - ελ_j.
	var resid [6]float64
	residual := func() {
		resid = want
		for j, l := range lambda {
			if l != 0 {
				for k := range 6 {
					resid[k] -= l * cols[j][k]
				}
			}
		}
	}
	scale := 0.0
	for k := range 6 {
		scale = max(scale, math.Abs(want[k]))
	}
	tol := 1e-9 * (1 + scale)
	for iter := 0; iter < 3*n; iter++ {
		residual()
		best, bestG := -1, tol
		for j := range n {
			if passive[j] {
				continue
			}
			g := -eps * lambda[j]
			for k := range 6 {
				g += cols[j][k] * resid[k]
			}
			if g > bestG {
				best, bestG = j, g
			}
		}
		if best < 0 {
			break
		}
		passive[best] = true
		for inner := 0; inner < 3*n; inner++ {
			solvePassive(cols, want, eps, passive, z)
			ok := true
			for j := range n {
				if passive[j] && z[j] <= 0 {
					ok = false
				}
			}
			if ok {
				copy(lambda, z)
				break
			}
			alpha := 1.0
			for j := range n {
				if passive[j] && z[j] <= 0 {
					alpha = min(alpha, lambda[j]/(lambda[j]-z[j]))
				}
			}
			for j := range n {
				if passive[j] {
					lambda[j] += alpha * (z[j] - lambda[j])
					if lambda[j] <= 1e-12*(1+scale) {
						lambda[j], passive[j] = 0, false
					}
				}
			}
		}
	}
	return lambda
}

// solvePassive is the regularized least squares on the passive columns
// (z zero elsewhere): z = A_Pᵀ y with (A_P A_Pᵀ + εI) y = want.
func solvePassive(cols [][6]float64, want [6]float64, eps float64, passive []bool, z []float64) {
	var a [6][7]float64
	for r := range 6 {
		a[r][r] = eps
		a[r][6] = want[r]
	}
	for j, c := range cols {
		if !passive[j] {
			continue
		}
		for r := range 6 {
			if c[r] == 0 {
				continue
			}
			for q := range 6 {
				a[r][q] += c[r] * c[q]
			}
		}
	}
	// Gaussian elimination: the matrix is positive definite.
	for col := range 6 {
		d := a[col][col]
		for r := col + 1; r < 6; r++ {
			f := a[r][col] / d
			if f == 0 {
				continue
			}
			for q := col; q < 7; q++ {
				a[r][q] -= f * a[col][q]
			}
		}
	}
	var y [6]float64
	for r := 5; r >= 0; r-- {
		v := a[r][6]
		for q := r + 1; q < 6; q++ {
			v -= a[r][q] * y[q]
		}
		y[r] = v / a[r][r]
	}
	for j, c := range cols {
		z[j] = 0
		if passive[j] {
			for k := range 6 {
				z[j] += c[k] * y[k]
			}
		}
	}
}

// hull is the convex hull of the contacts' points on the floor, in
// order round it.
func hull(cs []Contact) []vec3.T {
	pts := make([]vec3.T, len(cs))
	for i, c := range cs {
		pts[i] = c.Point
	}
	if len(pts) < 3 {
		return pts
	}
	slices.SortFunc(pts, func(a, b vec3.T) int {
		switch {
		case a[0] != b[0]:
			return cmpF(a[0], b[0])
		default:
			return cmpF(a[2], b[2])
		}
	})
	cross := func(o, a, b vec3.T) float64 {
		return (a[0]-o[0])*(b[2]-o[2]) - (a[2]-o[2])*(b[0]-o[0])
	}
	var h []vec3.T
	for pass := range 2 {
		start := len(h)
		for i := range pts {
			p := pts[i]
			if pass == 1 {
				p = pts[len(pts)-1-i]
			}
			for len(h) >= start+2 && cross(h[len(h)-2], h[len(h)-1], p) <= 0 {
				h = h[:len(h)-1]
			}
			h = append(h, p)
		}
		h = h[:len(h)-1]
	}
	return h
}

func cmpF(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
