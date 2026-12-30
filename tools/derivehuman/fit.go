package main

import (
	"fmt"
	"log"
	"math"
	"slices"
	"sync"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// camDist is the assumed camera distance (m). With the focal length free
// per frame it only sets the strength of perspective, which these photos
// barely constrain.
const camDist = 4.0

// setFit is one photo set's cameras and pose.
type setFit struct {
	Name   string
	Frames []*Frame
	Cams   []Camera
	// Ht and Pitch are shared by the set's cameras.
	Ht, Pitch float64
	Pose      Pose
	// ArmD is a per-frame adjustment of each arm's raise (people's arms
	// drift as they turn).
	ArmD   [][2]float64
	Active []bool
	// poseInit is the pose the set was initialized at, used as its prior.
	poseInit Pose
}

func (s *setFit) framePose(i int) Pose {
	p := s.Pose
	p.ArmL += s.ArmD[i][0]
	p.ArmR += s.ArmD[i][1]
	return p
}

func (s *setFit) camera(i int) Camera {
	c := s.Cams[i]
	c.Ht, c.Pitch, c.Dist = s.Ht, s.Pitch, camDist
	return c
}

// fitter fits one subject: a shape shared by all its sets.
type fitter struct {
	m       *mh.Model
	ps      []shapeParam
	s       []float64
	offsets []vec3.T // free-form skin offsets (rest space), nil until refined
	sets    []*setFit
	region  []float64
	workers int

	body *body // at s and offsets
}

func (ft *fitter) rebuild() error {
	v, err := ft.m.Morph(shapeWeights(ft.ps, ft.s))
	if err != nil {
		return err
	}
	ft.body = newBodyFromVerts(ft.m, v, ft.offsets)
	return nil
}

// frameRef names one frame of one set.
type frameRef struct{ set, frame int }

func (ft *fitter) activeFrames() []frameRef {
	var out []frameRef
	for si, s := range ft.sets {
		for fi := range s.Frames {
			if s.Active[fi] {
				out = append(out, frameRef{si, fi})
			}
		}
	}
	return out
}

// parallel runs fn over n items on the fitter's workers.
func (ft *fitter) parallel(n int, fn func(i int)) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, ft.workers)
	for i := 0; i < n; i++ {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			fn(i)
		}()
	}
	wg.Wait()
}

func (ft *fitter) evalAll(refs []frameRef, opt evalOpts) []frameEval {
	out := make([]frameEval, len(refs))
	ft.parallel(len(refs), func(i int) {
		r := refs[i]
		s := ft.sets[r.set]
		out[i] = evalFrame(ft.body, s.Frames[r.frame], s.camera(r.frame), s.framePose(r.frame), ft.region, opt)
	})
	return out
}

// --- Parameter vector ---------------------------------------------------

const (
	setHt = iota
	setPitch
	setArmL
	setArmR
	setFlexL
	setFlexR
	setElbowL
	setElbowR
	setLegL
	setLegR
	setN
)

const (
	frYaw = iota
	frLogF
	frCX
	frCY
	frRoll
	frArmL
	frArmR
	frN
)

// layout maps parameters to vector indices; -1 means held fixed.
type layout struct {
	shape []int
	set   [][setN]int
	frame [][][frN]int
	n     int
}

type freeSet struct {
	shape, pose, camera, armD bool
}

func (ft *fitter) layout(free freeSet) layout {
	var l layout
	next := func(ok bool) int {
		if !ok {
			return -1
		}
		l.n++
		return l.n - 1
	}
	l.shape = make([]int, len(ft.ps))
	for k := range ft.ps {
		l.shape[k] = next(free.shape)
	}
	l.set = make([][setN]int, len(ft.sets))
	l.frame = make([][][frN]int, len(ft.sets))
	for si, s := range ft.sets {
		for j := 0; j < setN; j++ {
			l.set[si][j] = next((j <= setPitch && free.camera) || (j > setPitch && free.pose))
		}
		l.frame[si] = make([][frN]int, len(s.Frames))
		for fi := range s.Frames {
			for j := 0; j < frN; j++ {
				ok := s.Active[fi] && ((j < frArmL && free.camera) || (j >= frArmL && free.armD))
				l.frame[si][fi][j] = next(ok)
			}
		}
	}
	return l
}

func setPoseField(p *Pose, j int) *float64 {
	switch j {
	case setArmL:
		return &p.ArmL
	case setArmR:
		return &p.ArmR
	case setFlexL:
		return &p.FlexL
	case setFlexR:
		return &p.FlexR
	case setElbowL:
		return &p.ElbowL
	case setElbowR:
		return &p.ElbowR
	case setLegL:
		return &p.LegL
	case setLegR:
		return &p.LegR
	}
	return nil
}

func (ft *fitter) setField(si, j int) *float64 {
	s := ft.sets[si]
	switch j {
	case setHt:
		return &s.Ht
	case setPitch:
		return &s.Pitch
	}
	return setPoseField(&s.Pose, j)
}

func (ft *fitter) frameField(si, fi, j int) *float64 {
	s := ft.sets[si]
	c := &s.Cams[fi]
	switch j {
	case frYaw:
		return &c.Yaw
	case frCX:
		return &c.CX
	case frCY:
		return &c.CY
	case frRoll:
		return &c.Roll
	case frArmL:
		return &s.ArmD[fi][0]
	case frArmR:
		return &s.ArmD[fi][1]
	}
	return nil
}

func (ft *fitter) pack(l layout) []float64 {
	x := make([]float64, l.n)
	for k, i := range l.shape {
		if i >= 0 {
			x[i] = ft.s[k]
		}
	}
	for si := range ft.sets {
		for j, i := range l.set[si] {
			if i >= 0 {
				x[i] = *ft.setField(si, j)
			}
		}
		for fi := range l.frame[si] {
			for j, i := range l.frame[si][fi] {
				if i < 0 {
					continue
				}
				if j == frLogF {
					x[i] = math.Log(ft.sets[si].Cams[fi].F)
				} else {
					x[i] = *ft.frameField(si, fi, j)
				}
			}
		}
	}
	return x
}

func (ft *fitter) unpack(l layout, x []float64) error {
	shapeChanged := false
	for k, i := range l.shape {
		if i >= 0 && ft.s[k] != x[i] {
			ft.s[k] = x[i]
			shapeChanged = true
		}
	}
	clampShape(ft.ps, ft.s)
	for si := range ft.sets {
		for j, i := range l.set[si] {
			if i >= 0 {
				*ft.setField(si, j) = x[i]
			}
		}
		for fi := range l.frame[si] {
			for j, i := range l.frame[si][fi] {
				if i < 0 {
					continue
				}
				if j == frLogF {
					ft.sets[si].Cams[fi].F = math.Exp(x[i])
				} else {
					*ft.frameField(si, fi, j) = x[i]
				}
			}
		}
	}
	if shapeChanged || ft.body == nil {
		return ft.rebuild()
	}
	return nil
}

// prior is a Gaussian prior on one vector entry.
type prior struct {
	i            int
	mean, weight float64 // cost = weight * (x - mean)^2
}

func (ft *fitter) priors(l layout) []prior {
	var out []prior
	add := func(i int, mean, sigma, scale float64) {
		if i >= 0 {
			out = append(out, prior{i, mean, scale / (sigma * sigma)})
		}
	}
	nAll := float64(len(ft.activeFrames()))
	for k, p := range ft.ps {
		add(l.shape[k], p.Neutral, p.Sigma, 0.5*nAll)
	}
	for si, s := range ft.sets {
		var n float64
		for _, a := range s.Active {
			if a {
				n++
			}
		}
		add(l.set[si][setHt], 1.0, 1.0, n)
		add(l.set[si][setPitch], 0, 0.15, n)
		add(l.set[si][setArmL], s.poseInit.ArmL, 0.6, n)
		add(l.set[si][setArmR], s.poseInit.ArmR, 0.6, n)
		for _, j := range []int{setFlexL, setFlexR, setElbowL, setElbowR} {
			add(l.set[si][j], 0, 0.25, n)
		}
		add(l.set[si][setLegL], 0, 0.15, n)
		add(l.set[si][setLegR], 0, 0.15, n)
		for fi := range s.Frames {
			add(l.frame[si][fi][frRoll], 0, 0.03, 1)
			add(l.frame[si][fi][frArmL], 0, 0.08, 1)
			add(l.frame[si][fi][frArmR], 0, 0.08, 1)
		}
	}
	return out
}

func priorCost(ps []prior, x []float64) float64 {
	var c float64
	for _, p := range ps {
		d := x[p.i] - p.mean
		c += p.weight * d * d
	}
	return c
}

// totalCost evaluates the data and prior cost at the current state.
func (ft *fitter) totalCost(l layout, ps []prior, x []float64, reverse bool) float64 {
	evs := ft.evalAll(ft.activeFrames(), evalOpts{reverse: reverse})
	var c float64
	for i := range evs {
		c += evs[i].cost()
	}
	return c + priorCost(ps, x)
}

// --- Normal equations ---------------------------------------------------

// frameJacobian accumulates one frame's Gauss-Newton normal equations into
// h and g (under mu).
func (ft *fitter) frameJacobian(l layout, ref frameRef, fe *frameEval, dShape [][]vec3.T, h [][]float64, g []float64, mu *sync.Mutex) {
	s := ft.sets[ref.set]
	b := ft.body
	K := len(ft.ps)
	// Local columns: shape, set, frame.
	cols := make([]int, 0, K+setN+frN)
	cols = append(cols, l.shape...)
	cols = append(cols, l.set[ref.set][:]...)
	cols = append(cols, l.frame[ref.set][ref.frame][:]...)
	L := len(cols)
	setOff, frOff := K, K+setN

	cam := s.camera(ref.frame)
	pose := s.framePose(ref.frame)
	v := &fe.view

	// Perturbed cameras for numeric derivatives.
	const hc = 1e-4
	camCols := []struct {
		col int
		mod func(c *Camera)
	}{
		{frOff + frYaw, func(c *Camera) { c.Yaw += hc }},
		{frOff + frRoll, func(c *Camera) { c.Roll += hc }},
		{setOff + setHt, func(c *Camera) { c.Ht += hc }},
		{setOff + setPitch, func(c *Camera) { c.Pitch += hc }},
	}
	camViews := make([]view, len(camCols))
	for k, cc := range camCols {
		c := cam
		cc.mod(&c)
		camViews[k] = c.view()
	}
	// Perturbed poses.
	const hp = 1e-4
	poseCols := []int{setArmL, setArmR, setFlexL, setFlexR, setElbowL, setElbowR, setLegL, setLegR}
	poseG := make([][]mh.Affine, len(poseCols))
	for k, j := range poseCols {
		need := cols[setOff+j] >= 0 ||
			(j == setArmL && cols[frOff+frArmL] >= 0) || (j == setArmR && cols[frOff+frArmR] >= 0)
		if !need {
			continue
		}
		p := pose
		*setPoseField(&p, j) += hp
		poseG[k] = b.m.Skeleton.Solve(b.joints, b.skeletonPose(p))
	}

	lh := make([]float64, L*L)
	lg := make([]float64, L)
	row := make([]float64, L)
	for _, sm := range fe.samples {
		w := sm.w * irls(sm.r)
		if w == 0 {
			continue
		}
		for k := range row {
			row[k] = 0
		}
		vi := int(sm.v)
		p := fe.pos[vi]
		qx, qy, _ := v.project(p)
		dot := func(dx, dy float64) float64 { return fe.scale * (sm.nx*dx + sm.ny*dy) }
		jx, jy := v.jacobian(p)
		if dShape != nil {
			for k := 0; k < K; k++ {
				u := mat33.MulMV(fe.lin[vi], dShape[k][vi])
				row[k] = dot(vec3.IProd(jx, u), vec3.IProd(jy, u))
			}
		}
		for k, cc := range camCols {
			if cols[cc.col] < 0 {
				continue
			}
			x2, y2, _ := camViews[k].project(p)
			row[cc.col] = dot((x2-qx)/hc, (y2-qy)/hc)
		}
		row[frOff+frLogF] = dot(qx-v.cx, qy-v.cy)
		row[frOff+frCX] = dot(1, 0)
		row[frOff+frCY] = dot(0, 1)
		for k, j := range poseCols {
			if poseG[k] == nil {
				continue
			}
			p2 := b.m.Skeleton.SkinVertex(vi, b.rest[vi], poseG[k])
			x2, y2, _ := v.project(p2)
			row[setOff+j] = dot((x2-qx)/hp, (y2-qy)/hp)
		}
		// The per-frame arm adjustments move the arm like the set's.
		row[frOff+frArmL] = row[setOff+setArmL]
		row[frOff+frArmR] = row[setOff+setArmR]
		for a := 0; a < L; a++ {
			if row[a] == 0 || cols[a] < 0 {
				continue
			}
			lg[a] += w * row[a] * sm.r
			for c := a; c < L; c++ {
				if cols[c] >= 0 {
					lh[a*L+c] += w * row[a] * row[c]
				}
			}
		}
	}
	mu.Lock()
	defer mu.Unlock()
	for a := 0; a < L; a++ {
		ia := cols[a]
		if ia < 0 {
			continue
		}
		g[ia] += lg[a]
		for c := a; c < L; c++ {
			ic := cols[c]
			if ic < 0 || lh[a*L+c] == 0 {
				continue
			}
			h[ia][ic] += lh[a*L+c]
			if ia != ic {
				h[ic][ia] += lh[a*L+c]
			}
		}
	}
}

// lm runs Levenberg-Marquardt on the free parameters.
func (ft *fitter) lm(free freeSet, iters int, reverse bool, label string) error {
	l := ft.layout(free)
	if l.n == 0 {
		return nil
	}
	x := ft.pack(l)
	ps := ft.priors(l)
	lambda := 1e-3
	refs := ft.activeFrames()
	cost := ft.totalCost(l, ps, x, reverse)
	start := cost
	for it := 0; it < iters; it++ {
		var dShape [][]vec3.T
		if free.shape {
			var err error
			if dShape, err = shapeDerivatives(ft.m, ft.ps, ft.s); err != nil {
				return err
			}
		}
		h := make([][]float64, l.n)
		for i := range h {
			h[i] = make([]float64, l.n)
		}
		g := make([]float64, l.n)
		evs := ft.evalAll(refs, evalOpts{reverse: reverse})
		var mu sync.Mutex
		ft.parallel(len(refs), func(i int) {
			ft.frameJacobian(l, refs[i], &evs[i], dShape, h, g, &mu)
		})
		for _, p := range ps {
			h[p.i][p.i] += p.weight
			g[p.i] += p.weight * (x[p.i] - p.mean)
		}
		improved := false
		for try := 0; try < 6; try++ {
			a := make([][]float64, l.n)
			for i := range a {
				a[i] = append([]float64(nil), h[i]...)
				a[i][i] += lambda*h[i][i] + 1e-9
			}
			rhs := make([]float64, l.n)
			for i := range rhs {
				rhs[i] = -g[i]
			}
			delta, ok := solveSPD(a, rhs)
			if !ok {
				lambda *= 10
				continue
			}
			xn := make([]float64, l.n)
			for i := range xn {
				xn[i] = x[i] + delta[i]
			}
			if err := ft.unpack(l, xn); err != nil {
				return err
			}
			xn = ft.pack(l) // after clamping
			cn := ft.totalCost(l, ps, xn, reverse)
			if cn < cost {
				x, cost = xn, cn
				lambda = max(lambda/3, 1e-7)
				improved = true
				break
			}
			lambda *= 4
		}
		if !improved {
			if err := ft.unpack(l, x); err != nil {
				return err
			}
			break
		}
	}
	if err := ft.unpack(l, x); err != nil {
		return err
	}
	log.Printf("  %s: cost %.2f -> %.2f", label, start, cost)
	return nil
}

// solveSPD solves a x = b by Cholesky decomposition.
func solveSPD(a [][]float64, b []float64) ([]float64, bool) {
	n := len(b)
	l := make([][]float64, n)
	for i := range l {
		l[i] = make([]float64, i+1)
	}
	for i := 0; i < n; i++ {
		for j := 0; j <= i; j++ {
			s := a[i][j]
			for k := 0; k < j; k++ {
				s -= l[i][k] * l[j][k]
			}
			if i == j {
				if s <= 0 {
					return nil, false
				}
				l[i][i] = math.Sqrt(s)
			} else {
				l[i][j] = s / l[j][j]
			}
		}
	}
	y := make([]float64, n)
	for i := 0; i < n; i++ {
		s := b[i]
		for k := 0; k < i; k++ {
			s -= l[i][k] * y[k]
		}
		y[i] = s / l[i][i]
	}
	x := make([]float64, n)
	for i := n - 1; i >= 0; i-- {
		s := y[i]
		for k := i + 1; k < n; k++ {
			s -= l[k][i] * x[k]
		}
		x[i] = s / l[i][i]
	}
	return x, true
}

// --- Initialization -----------------------------------------------------

// initCamera places the body in frame f at the given yaw by matching the
// silhouette's height, bottom and mid-torso center.
func initCamera(b *body, pos []vec3.T, f *Frame, yaw, ht float64) Camera {
	c := Camera{Yaw: yaw, F: 1, Dist: camDist, Ht: ht}
	top := 0.0
	for _, p := range pos {
		top = max(top, p[1])
	}
	v := c.view()
	_, yTop, _ := v.project(vec3.T{0, top, 0})
	_, yBot, _ := v.project(vec3.T{0, 0, 0})
	c.F = float64(f.Bottom-f.Top) / (yBot - yTop)
	v = c.view()
	_, yBot, _ = v.project(vec3.T{0, 0, 0})
	c.CY = float64(f.Bottom) - yBot
	c.CX = f.MidX
	return c
}

// areaLoss is a coarse silhouette mismatch for the yaw search: model pixels
// outside the photo silhouette weighted by how far outside, plus photo
// pixels the model misses weighted by their distance to the model, ignoring
// hair and the head. It is normalized by the photo silhouette's size.
func areaLoss(b *body, pos []vec3.T, f *Frame, cam Camera) float64 {
	v := cam.view()
	ra := newRaster(f.W, f.H)
	ra.render(pos, b.tris, &v)
	mask := ra.mask()
	modelOut := edt(mask, f.W, f.H)
	_, cut, _ := v.project(b.joints[b.m.Skeleton.Bones[b.m.Skeleton.Bone("head")].HeadJoint])
	var sum float64
	for i := max(0, int(cut)) * f.W; i < len(mask); i++ {
		if f.Hair[i] {
			continue
		}
		switch m, p := mask[i], f.Mask[i]; {
		case m == 1 && p == 0:
			sum += float64(f.SDF[i])
		case m == 0 && p == 1:
			sum += float64(modelOut[i])
		}
	}
	return sum / (f.Area * float64(f.Bottom-f.Top) / 1e4)
}

// searchYaw initializes a set's cameras: a grid search over yaw per frame
// for each candidate arm pose, then the best monotonic sweep.
func (ft *fitter) searchYaw(s *setFit) {
	const K = 72
	b := ft.body
	type cand struct {
		name string
		pose Pose
	}
	cands := []cand{{"A-pose", Pose{}}, {"T-pose", Pose{ArmL: rad(40), ArmR: rad(40)}}}
	bestTotal := math.Inf(1)
	for _, c := range cands {
		pos := b.pose(c.pose)
		costs := make([][]float64, len(s.Frames))
		for i := range costs {
			costs[i] = make([]float64, K)
		}
		ft.parallel(len(s.Frames)*K, func(j int) {
			i, k := j/K, j%K
			yaw := float64(k) * 2 * math.Pi / K
			cam := initCamera(b, pos, s.Frames[i], yaw, s.Ht)
			costs[i][k] = areaLoss(b, pos, s.Frames[i], cam)
		})
		addHeadCueCosts(s.Frames, costs)
		yaws, total := sequenceYaws(costs)
		log.Printf("  %s: %s sweep cost %.2f", s.Name, c.name, total)
		if total < bestTotal {
			bestTotal = total
			s.Pose, s.poseInit = c.pose, c.pose
			for i, f := range s.Frames {
				s.Cams[i] = initCamera(b, pos, f, yaws[i], s.Ht)
			}
		}
	}
}

// headCueWeight scales the head-orientation term relative to each frame's
// best silhouette cost.
const headCueWeight = 0.3

// addHeadCueCosts rewards yaws whose face direction agrees with the photo's
// head cue. The silhouettes of a left-right symmetric body seen from yaw θ
// and from π−θ are the same, so without this a set can be fitted facing the
// wrong way. At yaw θ the face points toward the camera by cos θ and
// image-right by sin θ; the facing cue is the hair fraction relative to the
// set's middle, so it works whatever the hairstyle covers.
func addHeadCueCosts(frames []*Frame, costs [][]float64) {
	K := len(costs[0])
	lo, hi := 1.0, 0.0
	for _, f := range frames {
		lo, hi = min(lo, f.HairFrac), max(hi, f.HairFrac)
	}
	if hi-lo < 0.1 {
		return // no usable hair contrast
	}
	mid, half := (lo+hi)/2, (hi-lo)/2
	for i, f := range frames {
		cf := (mid - f.HairFrac) / half
		cx := max(-1, min(1, f.FaceDX))
		w := headCueWeight * slices.Min(costs[i])
		for k := 0; k < K; k++ {
			th := float64(k) * 2 * math.Pi / float64(K)
			// The model at yaw θ turns its face toward image-right by
			// sin θ (see Camera).
			costs[i][k] -= w * (cf*math.Cos(th) + cx*math.Sin(th))
		}
	}
}

// sequenceYaws picks one yaw per frame minimizing cost, subject to the
// frames being a monotonic sweep with steps of at most 45 degrees.
func sequenceYaws(costs [][]float64) ([]float64, float64) {
	K := len(costs[0])
	maxStep := K / 8
	bestTotal := math.Inf(1)
	var best []int
	for _, dir := range []int{1, -1} {
		n := len(costs)
		acc := make([][]float64, n)
		from := make([][]int, n)
		acc[0] = append([]float64(nil), costs[0]...)
		from[0] = make([]int, K)
		for i := 1; i < n; i++ {
			acc[i] = make([]float64, K)
			from[i] = make([]int, K)
			for k := 0; k < K; k++ {
				acc[i][k] = math.Inf(1)
				for st := 0; st <= maxStep; st++ {
					prev := ((k-dir*st)%K + K) % K
					if v := acc[i-1][prev] + 0.002*float64(st); v < acc[i][k] {
						acc[i][k], from[i][k] = v, prev
					}
				}
				acc[i][k] += costs[i][k]
			}
		}
		end := 0
		for k := range acc[n-1] {
			if acc[n-1][k] < acc[n-1][end] {
				end = k
			}
		}
		if acc[n-1][end] < bestTotal {
			bestTotal = acc[n-1][end]
			path := make([]int, n)
			path[n-1] = end
			for i := n - 1; i > 0; i-- {
				path[i-1] = from[i][path[i]]
			}
			best = path
		}
	}
	out := make([]float64, len(best))
	for i, k := range best {
		out[i] = wrapAngle(float64(k) * 2 * math.Pi / float64(K))
	}
	return out, bestTotal
}

// dropOutliers deactivates frames that fit much worse than the rest of
// their set: stray shots from other sessions, or badly segmented frames.
func (ft *fitter) dropOutliers() {
	refs := ft.activeFrames()
	evs := ft.evalAll(refs, evalOpts{})
	bySet := map[int][]float64{}
	for i, r := range refs {
		bySet[r.set] = append(bySet[r.set], evs[i].iou)
	}
	for i, r := range refs {
		ious := append([]float64(nil), bySet[r.set]...)
		slices.Sort(ious)
		med := ious[len(ious)/2]
		if iou := evs[i].iou; iou < min(0.85, med-0.06) {
			s := ft.sets[r.set]
			s.Active[r.frame] = false
			log.Printf("  dropping %s/%s: IoU %.3f (set median %.3f)", s.Name, s.Frames[r.frame].Name, iou, med)
		}
	}
}

func (ft *fitter) report(label string) {
	refs := ft.activeFrames()
	evs := ft.evalAll(refs, evalOpts{})
	var ious []float64
	for i := range evs {
		ious = append(ious, evs[i].iou)
	}
	slices.Sort(ious)
	var mean float64
	for _, v := range ious {
		mean += v
	}
	mean /= float64(len(ious))
	log.Printf("%s: %d frames, IoU mean %.3f min %.3f median %.3f", label, len(ious), mean, ious[0], ious[len(ious)/2])
}

func (ft *fitter) shapeString() string {
	out := ""
	for k, p := range ft.ps {
		if d := ft.s[k] - p.Neutral; math.Abs(d) > 0.05 {
			out += fmt.Sprintf(" %s=%+.2f", p.Name, d)
		}
	}
	return out
}

// searchYawAgain re-runs the yaw search for a set with the current body
// and pose, keeping a frame's camera only where the search finds a yaw that
// fits clearly better than the current one after a quick camera fit.
func (ft *fitter) searchYawAgain(s *setFit) {
	const K = 72
	b := ft.body
	costs := make([][]float64, len(s.Frames))
	for i := range costs {
		costs[i] = make([]float64, K)
	}
	ft.parallel(len(s.Frames)*K, func(j int) {
		i, k := j/K, j%K
		pos := b.pose(s.framePose(i))
		cam := initCamera(b, pos, s.Frames[i], float64(k)*2*math.Pi/K, s.Ht)
		cam.Pitch = s.Pitch
		costs[i][k] = areaLoss(b, pos, s.Frames[i], cam)
	})
	addHeadCueCosts(s.Frames, costs)
	yaws, _ := sequenceYaws(costs)
	changed := 0
	for i, f := range s.Frames {
		cur := s.camera(i)
		pos := b.pose(s.framePose(i))
		if math.Abs(wrapAngle(yaws[i]-cur.Yaw)) < rad(30) {
			continue
		}
		if areaLoss(b, pos, f, cur) <= costs[i][int(math.Round(wrapAngle(yaws[i])/(2*math.Pi)*K)+K)%K] {
			continue
		}
		cam := initCamera(b, pos, f, yaws[i], s.Ht)
		s.Cams[i].Yaw, s.Cams[i].F, s.Cams[i].CX, s.Cams[i].CY, s.Cams[i].Roll = cam.Yaw, cam.F, cam.CX, cam.CY, 0
		changed++
		log.Printf("  %s/%s: yaw %.0f -> %.0f", s.Name, f.Name, deg(cur.Yaw), deg(yaws[i]))
	}
	if changed > 0 {
		log.Printf("  %s: %d yaws changed", s.Name, changed)
	}
}

func (s *setFit) clone() *setFit {
	c := *s
	c.Cams = append([]Camera(nil), s.Cams...)
	c.ArmD = append([][2]float64(nil), s.ArmD...)
	c.Active = append([]bool(nil), s.Active...)
	return &c
}

// dataCost is the robust silhouette cost of the active frames.
func (ft *fitter) dataCost() float64 {
	evs := ft.evalAll(ft.activeFrames(), evalOpts{reverse: true})
	var c float64
	for i := range evs {
		c += evs[i].cost()
	}
	return c
}

// resolveSymmetry settles a set's global yaw ambiguity. A left-right
// symmetric body's silhouette from yaw θ is the same as from π−θ, and the
// untuned template's profile barely differs from its mirror image, so the
// initial sweep can be off by either symmetry. Each of the four symmetric
// variants of the sweep (θ, −θ, π−θ, π+θ) gets a quick fit of cameras, pose
// and shape on this set alone, and the one fitting best is kept.
func (ft *fitter) resolveSymmetry(si int) error {
	base := ft.sets[si]
	variants := []struct {
		name string
		fn   func(float64) float64
	}{
		{"as found", func(y float64) float64 { return y }},
		{"mirrored", func(y float64) float64 { return -y }},
		{"front/back", func(y float64) float64 { return math.Pi - y }},
		{"turned", func(y float64) float64 { return math.Pi + y }},
	}
	bestCost := math.Inf(1)
	var best *setFit
	saved := robustC
	defer func() { robustC = saved }()
	for _, v := range variants {
		s := base.clone()
		pos := ft.body.pose(s.Pose)
		for i, f := range s.Frames {
			s.Cams[i] = initCamera(ft.body, pos, f, wrapAngle(v.fn(base.Cams[i].Yaw)), s.Ht)
		}
		sub := &fitter{m: ft.m, ps: ft.ps, s: neutralShape(ft.ps), sets: []*setFit{s}, region: ft.region, workers: ft.workers}
		if err := sub.rebuild(); err != nil {
			return err
		}
		robustC = 40
		if err := sub.lm(freeSet{camera: true}, 8, false, base.Name+" "+v.name+" cameras"); err != nil {
			return err
		}
		if err := sub.lm(freeSet{camera: true, pose: true, shape: true}, 10, true, base.Name+" "+v.name+" all"); err != nil {
			return err
		}
		robustC = 15
		if err := sub.lm(freeSet{camera: true, pose: true, shape: true}, 6, true, base.Name+" "+v.name+" all"); err != nil {
			return err
		}
		c := sub.dataCost()
		log.Printf("  %s %s: data cost %.2f", base.Name, v.name, c)
		if c < bestCost {
			bestCost, best = c, s
		}
	}
	ft.sets[si] = best
	return nil
}
