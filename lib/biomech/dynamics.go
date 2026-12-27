package biomech

import (
	"math"
	"slices"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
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
	Point mh.V3
	Force mh.V3
}

// Result is the dynamics of one frame.
type Result struct {
	// Torque is each joint's torque (N·m, world): what the parent part
	// does to the child about the joint. Effort is it over the joint's
	// strength (Model.Effort).
	Torque []mh.V3
	Effort []float64
	// Worst is the joint with the most effort, and WorstEffort its.
	Worst       int
	WorstEffort float64
	// Contacts are the sole points on the floor, with its force.
	Contacts []Contact
	// Support is the area the planted feet stand on: the hull of their
	// points, on the floor. COM is the body's centre of mass, with any
	// load.
	Support []mh.V3
	COM     mh.V3
	// Residual is the force and moment (about COM) the motion needs that
	// neither the floor nor the muscles can give: a push from nowhere.
	// Unsupported is it as an effort: 1 is a tenth of the body's weight
	// or the weight 5 cm off balance.
	Residual, ResidualMoment mh.V3
	Unsupported              float64
}

// Worse is the frame's worst effort, joint or support.
func (r *Result) Worse() float64 { return max(r.WorstEffort, r.Unsupported) }

// partState is a part's motion at a frame.
type partState struct {
	c, a, w, alpha mh.V3 // centre, its acceleration; angular velocity, acceleration
	r              mh.M3
}

// Dynamics is the frame g1's dynamics: the joint torques and the
// floor's forces that move the body as the bone transforms g0, g1 and g2
// at times dt apart say, with loads in its hands. Pass one pose three
// times for a body standing still.
func (m *Model) Dynamics(g0, g1, g2 []mh.Affine, dt float64, loads []Load) Result {
	n := len(m.Parts)
	st := make([]partState, n)
	for i, p := range m.Parts {
		a0, a1, a2 := g0[p.Root], g1[p.Root], g2[p.Root]
		c0, c1, c2 := a0.Apply(p.Center), a1.Apply(p.Center), a2.Apply(p.Center)
		wPrev := rotVec(a1.R.Mul(a0.R.Transpose())).Scale(1 / dt)
		wNext := rotVec(a2.R.Mul(a1.R.Transpose())).Scale(1 / dt)
		st[i] = partState{
			c:     c1,
			a:     c2.Sub(c1.Scale(2)).Add(c0).Scale(1 / (dt * dt)),
			w:     wPrev.Add(wNext).Scale(0.5),
			alpha: wNext.Sub(wPrev).Scale(1 / dt),
			r:     a1.R,
		}
	}
	res := Result{Torque: make([]mh.V3, len(m.Joints)), Effort: make([]float64, len(m.Joints)), Worst: -1}

	// Each part's inertial force and moment (about its centre).
	F := make([]mh.V3, n)
	T := make([]mh.V3, n)
	var com mh.V3
	mass := 0.0
	for i, p := range m.Parts {
		s := &st[i]
		F[i] = s.a.Sub(Gravity).Scale(p.Mass)
		iw := s.r.Mul(p.Inertia).Mul(s.r.Transpose())
		T[i] = iw.MulV(s.alpha).Add(s.w.Cross(iw.MulV(s.w)))
		com = com.Add(s.c.Scale(p.Mass))
		mass += p.Mass
	}

	// The loads: each hand's share pushes on it as the load is moved.
	type force struct {
		part int
		at   mh.V3
		f    mh.V3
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
			acc := q2.Sub(q1.Scale(2)).Add(q0).Scale(1 / (dt * dt))
			ext = append(ext, force{h, q1, acc.Sub(Gravity).Scale(-share)})
			com = com.Add(q1.Scale(share))
			mass += share
		}
	}
	com = com.Scale(1 / mass)
	res.COM = com

	// What the floor must give: the parts' inertial wrench, less the
	// loads', about the centre of mass.
	var wf, wm mh.V3
	for i := range m.Parts {
		wf = wf.Add(F[i])
		wm = wm.Add(T[i]).Add(st[i].c.Sub(com).Cross(F[i]))
	}
	for _, e := range ext {
		wf = wf.Sub(e.f)
		wm = wm.Sub(e.at.Sub(com).Cross(e.f))
	}

	// The planted sole points, and the floor's forces on them: within
	// the friction cone (a pyramid of four edges), as near the need as
	// they can be.
	var pts []Contact
	for _, f := range []int{m.FootL, m.FootR} {
		root := m.Parts[f].Root
		for _, sp := range m.Soles[f] {
			p0, p1, p2 := g0[root].Apply(sp), g1[root].Apply(sp), g2[root].Apply(sp)
			v := p2.Sub(p0).Scale(1 / (2 * dt))
			if p1[1]-m.Ground <= ContactHeight && math.Hypot(v[0], v[2]) <= ContactSpeed {
				pts = append(pts, Contact{Part: f, Point: mh.V3{p1[0], m.Ground, p1[2]}})
			}
		}
	}
	edges := [4]mh.V3{}
	for k := range edges {
		t := [4]mh.V3{{1, 0, 0}, {-1, 0, 0}, {0, 0, 1}, {0, 0, -1}}[k]
		edges[k] = mh.V3{0, 1, 0}.Add(t.Scale(Friction)).Normalize()
	}
	cols := make([][6]float64, 0, 4*len(pts))
	for _, c := range pts {
		lever := c.Point.Sub(com)
		for _, d := range edges {
			mo := lever.Cross(d).Scale(1 / momentScale)
			cols = append(cols, [6]float64{d[0], d[1], d[2], mo[0], mo[1], mo[2]})
		}
	}
	want := [6]float64{wf[0], wf[1], wf[2], wm[0] / momentScale, wm[1] / momentScale, wm[2] / momentScale}
	lambda := nnls(cols, want, 1e-6*mass*mass)
	var gf, gm mh.V3
	for i, c := range pts {
		var f mh.V3
		for k, d := range edges {
			f = f.Add(d.Scale(lambda[4*i+k]))
		}
		pts[i].Force = f
		gf = gf.Add(f)
		gm = gm.Add(c.Point.Sub(com).Cross(f))
		if f.Len() > 1e-6 {
			res.Contacts = append(res.Contacts, pts[i])
		}
		ext = append(ext, force{c.Part, c.Point, f})
	}
	if len(pts) > 0 {
		res.Support = hull(pts)
	}
	res.Residual, res.ResidualMoment = wf.Sub(gf), wm.Sub(gm)
	w := mass * -Gravity[1]
	uf := res.Residual.Len() / (unsupportedForce * w)
	um := res.ResidualMoment.Len() / (unsupportedBalance * w)
	res.Unsupported = math.Hypot(uf, um)

	// From the hands and feet in: each part's joint carries the part's
	// inertia, less what pushes on it, and its children's joints. The
	// pelvis takes the residual, so the joints carry only what the floor
	// and loads give.
	jf := make([]mh.V3, n) // force from the parent on the part
	jm := make([]mh.V3, n) // moment from the parent about the pivot
	for i := n - 1; i >= 0; i-- {
		p := &m.Parts[i]
		pivot := g1[p.Root].Apply(p.Pivot)
		f := F[i]
		mo := T[i].Add(st[i].c.Sub(pivot).Cross(F[i]))
		for _, e := range ext {
			if e.part == i {
				f = f.Sub(e.f)
				mo = mo.Sub(e.at.Sub(pivot).Cross(e.f))
			}
		}
		for _, k := range m.kids[i] {
			kp := g1[m.Parts[k].Root].Apply(m.Parts[k].Pivot)
			f = f.Add(jf[k])
			mo = mo.Add(jm[k]).Add(kp.Sub(pivot).Cross(jf[k]))
		}
		jf[i], jm[i] = f, mo
		if p.Joint >= 0 {
			res.Torque[p.Joint] = mo
			e := m.Effort(p.Joint, mo, g1)
			res.Effort[p.Joint] = e
			if e > res.WorstEffort {
				res.Worst, res.WorstEffort = p.Joint, e
			}
		}
	}
	return res
}

// rotVec is a rotation's rotation vector: its axis times its angle.
func rotVec(r mh.M3) mh.V3 {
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
		return mh.V3{2 * x, 2 * y, 2 * z}
	}
	return mh.V3{x, y, z}.Scale(2 * math.Atan2(sn, w) / sn)
}

// nnls is the λ ≥ 0 that brings Σ λ_j cols[j] nearest to want, with eps
// times |λ|² added (so a need several points can meet is shared among
// them): Lawson and Hanson's active-set method, on the normal equations.
func nnls(cols [][6]float64, want [6]float64, eps float64) []float64 {
	n := len(cols)
	lambda := make([]float64, n)
	if n == 0 {
		return lambda
	}
	h := make([]float64, n*n)
	c := make([]float64, n)
	for i := range n {
		for j := range n {
			var d float64
			for k := range 6 {
				d += cols[i][k] * cols[j][k]
			}
			h[i*n+j] = d
		}
		h[i*n+i] += eps
		for k := range 6 {
			c[i] += cols[i][k] * want[k]
		}
	}
	passive := make([]bool, n)
	z := make([]float64, n)
	grad := func(j int) float64 {
		g := c[j]
		for k := range n {
			g -= h[j*n+k] * lambda[k]
		}
		return g
	}
	const tol = 1e-9
	for iter := 0; iter < 3*n; iter++ {
		best, bestG := -1, tol*(1+math.Abs(c[0]))
		for j := range n {
			if !passive[j] {
				if g := grad(j); g > bestG {
					best, bestG = j, g
				}
			}
		}
		if best < 0 {
			break
		}
		passive[best] = true
		for inner := 0; inner < 3*n; inner++ {
			solvePassive(h, c, passive, z)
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
					if lambda[j] <= tol {
						lambda[j], passive[j] = 0, false
					}
				}
			}
		}
	}
	return lambda
}

// solvePassive solves h z = c on the passive set (z zero elsewhere), by
// Gaussian elimination: h there is positive definite.
func solvePassive(h, c []float64, passive []bool, z []float64) {
	n := len(c)
	var idx []int
	for j := range n {
		z[j] = 0
		if passive[j] {
			idx = append(idx, j)
		}
	}
	k := len(idx)
	a := make([]float64, k*(k+1))
	for r, i := range idx {
		for q, j := range idx {
			a[r*(k+1)+q] = h[i*n+j]
		}
		a[r*(k+1)+k] = c[i]
	}
	for col := range k {
		piv := col
		for r := col + 1; r < k; r++ {
			if math.Abs(a[r*(k+1)+col]) > math.Abs(a[piv*(k+1)+col]) {
				piv = r
			}
		}
		if piv != col {
			for q := range k + 1 {
				a[col*(k+1)+q], a[piv*(k+1)+q] = a[piv*(k+1)+q], a[col*(k+1)+q]
			}
		}
		d := a[col*(k+1)+col]
		for r := col + 1; r < k; r++ {
			f := a[r*(k+1)+col] / d
			for q := col; q <= k; q++ {
				a[r*(k+1)+q] -= f * a[col*(k+1)+q]
			}
		}
	}
	for r := k - 1; r >= 0; r-- {
		v := a[r*(k+1)+k]
		for q := r + 1; q < k; q++ {
			v -= a[r*(k+1)+q] * z[idx[q]]
		}
		z[idx[r]] = v / a[r*(k+1)+r]
	}
}

// hull is the convex hull of the contacts' points on the floor, in
// order round it.
func hull(cs []Contact) []mh.V3 {
	pts := make([]mh.V3, len(cs))
	for i, c := range cs {
		pts[i] = c.Point
	}
	if len(pts) < 3 {
		return pts
	}
	slices.SortFunc(pts, func(a, b mh.V3) int {
		switch {
		case a[0] != b[0]:
			return cmpF(a[0], b[0])
		default:
			return cmpF(a[2], b[2])
		}
	})
	cross := func(o, a, b mh.V3) float64 {
		return (a[0]-o[0])*(b[2]-o[2]) - (a[2]-o[2])*(b[0]-o[0])
	}
	var h []mh.V3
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
