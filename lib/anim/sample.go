package anim

import (
	"math"
	"slices"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// Clip is an animation bound to a skeleton and its limits: a curve for
// each joint any key sets, and one for the root. Bind it again after an
// edit; it is cheap.
type Clip struct {
	s      *mh.Skeleton
	lim    mh.Limits
	root   int
	place  curve
	joints map[int]*curve
}

// curve is one joint's (or the root's) keyed values, in frame order.
type curve struct {
	t      []float64
	y      [][]float64
	motion []Motion
	m      [][]float64 // the tangents, per frame
	// period is the animation's length when it loops (its last frame
	// runs on into its first), else 0; shift is how far the values go on
	// in a period (the place's, by the travel), nil for none.
	period float64
	shift  []float64
}

// Bind makes the animation's curves for the skeleton. The animation
// should pass Check.
func Bind(a *Animation, s *mh.Skeleton, lim mh.Limits) *Clip {
	c := &Clip{s: s, lim: lim, joints: map[int]*curve{}}
	for b, bone := range s.Bones {
		if bone.Parent < 0 {
			c.root = b
			break
		}
	}
	period := 0.0
	if a.Loops {
		period = float64(a.Frames)
	}
	c.place.period = period
	if a.Loops && a.Travel != ([3]float64{}) {
		c.place.shift = []float64{a.Travel[0], a.Travel[1], a.Travel[2], 0, 0, 0}
	}
	groups := GroupBones(s, lim)
	for _, k := range a.Keys {
		t := float64(k.Frame)
		for _, g := range k.Groups {
			if g == GroupRoot {
				r := k.Root
				c.place.add(t, k.Motion, []float64{r.Pos[0], r.Pos[1], r.Pos[2], r.Heading, r.Pitch, r.Roll})
				continue
			}
			for _, b := range groups[g] {
				j := k.Joints[s.Bones[b].Name]
				cv := c.joints[b]
				if cv == nil {
					cv = &curve{period: period}
					c.joints[b] = cv
				}
				cv.add(t, k.Motion, []float64{j.A, j.B, j.Twist})
			}
		}
	}
	c.place.tangents()
	for _, cv := range c.joints {
		cv.tangents()
	}
	return c
}

func (c *curve) add(t float64, m Motion, y []float64) {
	c.t = append(c.t, t)
	c.y = append(c.y, y)
	c.motion = append(c.motion, m)
}

// neighbour is key i's neighbour on side dir (-1 before, +1 after): its
// time and value, across the seam of a loop; ok is false at the end of
// a curve that doesn't loop.
func (c *curve) neighbour(i, dir int) (t float64, y []float64, ok bool) {
	n := len(c.t)
	j := i + dir
	switch {
	case j >= 0 && j < n:
		return c.t[j], c.y[j], true
	case c.period == 0:
		return 0, nil, false
	case j < 0:
		return c.t[n-1] - c.period, c.shifted(n-1, -1), true
	default:
		return c.t[0] + c.period, c.shifted(0, 1), true
	}
}

// shifted is key i's value rounds periods on (the next round's, or the
// last's for -1).
func (c *curve) shifted(i int, rounds float64) []float64 {
	if c.shift == nil {
		return c.y[i]
	}
	y := slices.Clone(c.y[i])
	for d := range y {
		y[d] += rounds * c.shift[d]
	}
	return y
}

// tangents are each key's velocities, by its motion:
//   - Stop: none; the joints the key sets come to rest there.
//   - Pass: Catmull-Rom's, from its neighbours; a joint turning back at
//     the key carries on a little past it first. At the end of a curve
//     that doesn't loop, the slope from its one neighbour.
//   - Auto: Catmull-Rom's, clamped so the curve doesn't overshoot its
//     keys: flat where a joint turns back at the key (the pose keyed is
//     the extreme of the move), and within Fritsch-Carlson's bound
//     elsewhere. Flat at the end of a curve that doesn't loop: the
//     motion eases in and out.
func (c *curve) tangents() {
	n := len(c.t)
	c.m = make([][]float64, n)
	for i := range n {
		c.m[i] = make([]float64, len(c.y[i]))
		if c.motion[i] == MotionStop {
			continue
		}
		t0, y0, ok0 := c.neighbour(i, -1)
		t1, y1, ok1 := c.neighbour(i, 1)
		if !ok0 && !ok1 {
			continue
		}
		pass := c.motion[i] == MotionPass
		for d := range c.y[i] {
			switch {
			case !ok0 || !ok1:
				if pass {
					if ok0 {
						c.m[i][d] = (c.y[i][d] - y0[d]) / (c.t[i] - t0)
					} else {
						c.m[i][d] = (y1[d] - c.y[i][d]) / (t1 - c.t[i])
					}
				}
			case pass:
				c.m[i][d] = (y1[d] - y0[d]) / (t1 - t0)
			default:
				s0 := (c.y[i][d] - y0[d]) / (c.t[i] - t0)
				s1 := (y1[d] - c.y[i][d]) / (t1 - c.t[i])
				if s0*s1 <= 0 {
					continue
				}
				m := (y1[d] - y0[d]) / (t1 - t0)
				lim := 3 * min(math.Abs(s0), math.Abs(s1))
				c.m[i][d] = math.Copysign(min(math.Abs(m), lim), m)
			}
		}
	}
}

// at is the curve's value at t into out. A curve that doesn't loop is
// held before its first key and after its last; one that loops runs
// from its last key across the seam into its first, and on (or back)
// by its shift a round, for t outside the first round.
func (c *curve) at(t float64, out []float64) {
	n := len(c.t)
	rounds := 0.0
	if c.period > 0 {
		rounds = math.Floor(t / c.period)
		t -= rounds * c.period
	}
	defer func() {
		for d := range c.shift {
			out[d] += rounds * c.shift[d]
		}
	}()
	if n == 1 && c.shift == nil {
		copy(out, c.y[0])
		return
	}
	ya, yb := []float64(nil), []float64(nil)
	var ta, tb float64
	var a, b int
	switch {
	case c.period > 0 && t < c.t[0]:
		a, b, ta, tb = n-1, 0, c.t[n-1]-c.period, c.t[0] // across the seam
		ya = c.shifted(a, -1)
	case c.period > 0 && t > c.t[n-1]:
		a, b, ta, tb = n-1, 0, c.t[n-1], c.t[0]+c.period
		yb = c.shifted(b, 1)
	case t <= c.t[0]:
		copy(out, c.y[0])
		return
	case t >= c.t[n-1]:
		copy(out, c.y[n-1])
		return
	default:
		i, _ := slices.BinarySearch(c.t, t)
		a, b = i-1, i // c.t[i-1] < t <= c.t[i]
		ta, tb = c.t[a], c.t[b]
	}
	if ya == nil {
		ya = c.y[a]
	}
	if yb == nil {
		yb = c.y[b]
	}
	h := tb - ta
	u := (t - ta) / h
	u2, u3 := u*u, u*u*u
	h00, h10, h01, h11 := 2*u3-3*u2+1, u3-2*u2+u, -2*u3+3*u2, u3-u2
	for d := range out {
		out[d] = h00*ya[d] + h10*h*c.m[a][d] + h01*yb[d] + h11*h*c.m[b][d]
	}
}

// Sample is the pose at frame (fractional between frames) and the
// body's place. The root's orientation is in the pose, on the root bone;
// the place's offset is the caller's to apply (after the bones, as
// Root.Offset). A joint no key sets is at rest, and every joint is held
// within its limits.
func (c *Clip) Sample(frame float64) (mh.Pose, Root) {
	pose := mh.Pose{}
	var r Root
	if len(c.place.t) > 0 {
		v := make([]float64, 6)
		c.place.at(frame, v)
		r = Root{Pos: [3]float64{v[0], v[1], v[2]}, Heading: v[3], Pitch: v[4], Roll: v[5]}
		if r.Heading != 0 || r.Pitch != 0 || r.Roll != 0 {
			pose[c.root] = r.Rotation()
		}
	}
	var v [3]float64
	for b, cv := range c.joints {
		cv.at(frame, v[:])
		if v != [3]float64{} {
			c.lim.SetAngles(pose, b, v[0], v[1], v[2])
		}
	}
	return pose, r
}

// Keyed reports whether any key sets bone b (or, for the root, the
// place).
func (c *Clip) Keyed(b int) bool {
	if b == c.root {
		return len(c.place.t) > 0
	}
	return c.joints[b] != nil
}

const deg = math.Pi / 180

// Rotation is the root's orientation as a rotation.
func (r Root) Rotation() mat33.T {
	h := mh.AxisAngle(vec3.T{0, 1, 0}, r.Heading*deg)
	p := mh.AxisAngle(vec3.T{1, 0, 0}, r.Pitch*deg)
	q := mh.AxisAngle(vec3.T{0, 0, 1}, -r.Roll*deg)
	return mat33.MulMM(mat33.MulMM(h, p), q)
}

// Offset is the root's offset as a transform, to apply after the bone
// transforms.
func (r Root) Offset() mh.Affine {
	return mh.Affine{R: mat33.Identity(), T: vec3.T(r.Pos)}
}

// SetRotation sets the root's heading, pitch and roll from a rotation.
// A rotation pitched straight up or down has its heading and roll
// together; the heading takes it.
func (r *Root) SetRotation(m mat33.T) {
	// m = Ry(h) Rx(p) Rz(-roll): its middle row is
	// (cos p sin q, cos p cos q, -sin p) with q = -roll, and its third
	// column's x and z are sin h cos p and cos h cos p.
	sp := -m[5]
	r.Pitch = math.Asin(max(-1, min(1, sp))) / deg
	if math.Abs(sp) > 1-1e-9 {
		// Gimbal: heading and roll turn about one axis.
		r.Roll = 0
		r.Heading = math.Atan2(-m[6], m[0]) / deg
		return
	}
	r.Roll = -math.Atan2(m[3], m[4]) / deg
	r.Heading = math.Atan2(m[2], m[8]) / deg
}

// KeyFrom is a key at frame for groups, read from pose and the body's
// place (its offset; its orientation is the pose's root bone): joint
// angles to a hundredth of a degree, a joint at rest left out.
func KeyFrom(s *mh.Skeleton, lim mh.Limits, frame int, groups []string, pose mh.Pose, pos vec3.T) Key {
	k := Key{Frame: frame, Groups: slices.Clone(groups)}
	sort := func() {
		slices.SortFunc(k.Groups, func(a, b string) int { return slices.Index(Groups, a) - slices.Index(Groups, b) })
	}
	sort()
	gb := GroupBones(s, lim)
	for _, g := range k.Groups {
		if g == GroupRoot {
			k.Root.Pos = [3]float64{round(pos[0], 1e4), round(pos[1], 1e4), round(pos[2], 1e4)}
			for b := range s.Bones {
				if s.Bones[b].Parent < 0 {
					if m, ok := pose[b]; ok {
						k.Root.SetRotation(m)
					}
				}
			}
			k.Root.Heading = round(k.Root.Heading, 100)
			k.Root.Pitch = round(k.Root.Pitch, 100)
			k.Root.Roll = round(k.Root.Roll, 100)
			continue
		}
		for _, b := range gb[g] {
			m, ok := pose[b]
			if !ok {
				continue
			}
			a, bb, tw := lim[b].Angles(m)
			j := Angles{round(a/deg, 100), round(bb/deg, 100), round(tw/deg, 100)}
			if j == (Angles{}) {
				continue
			}
			if k.Joints == nil {
				k.Joints = map[string]Angles{}
			}
			k.Joints[s.Bones[b].Name] = j
		}
	}
	return k
}

// round is x to the nearest 1/per, with no negative zero.
func round(x, per float64) float64 {
	return math.Round(x*per)/per + 0
}
