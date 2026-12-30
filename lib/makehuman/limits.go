package makehuman

import (
	"math"
	"strings"

	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// Joint limits for the default skeleton.
//
// MakeHuman's rig has no limits, so these are our own, roughly anatomical
// and measured from the rest pose (MakeHuman's A-pose: arms about 40
// degrees below horizontal, legs straight). A limit constrains a bone's
// rotation relative to its parent (its Pose entry).
//
// A swing-twist (ball) joint splits the rotation into twist about the
// bone's rest direction and a swing that tips the bone. The swing is
// measured about two axes perpendicular to the bone: A, from the table's
// axis hint, and B = bone direction x A. Each has its own range, and the
// allowed region is a quarter-ellipse in each quadrant. A hinge allows
// only rotation about A.
//
// The table is written for the left side and the midline. A right-side
// bone is limited in the mirror image (x -> -x) of its rest pose, so one
// entry serves both sides and positive angles mean the same movement.

// LimitKind is the kind of joint a limit describes.
type LimitKind int

const (
	NoLimit LimitKind = iota
	Ball
	Hinge
)

// limitSpec is one table entry, in degrees.
type limitSpec struct {
	kind LimitKind
	// axis is the A axis hint in rest-pose world axes (left side); zero
	// means the finger curl axis, found from the finger's rest bend.
	axis     vec3.T
	a, b, tw [2]float64
}

var (
	ax   = vec3.T{1, 0, 0}
	axN  = vec3.T{-1, 0, 0}
	az   = vec3.T{0, 0, 1}
	elbo = vec3.T{-1, -1, 0} // elbow and wrist flexion, left arm
	curl = vec3.T{}          // finger curl
)

func ball(axis vec3.T, a0, a1, b0, b1, t0, t1 float64) limitSpec {
	return limitSpec{kind: Ball, axis: axis, a: [2]float64{a0, a1}, b: [2]float64{b0, b1}, tw: [2]float64{t0, t1}}
}

func hinge(axis vec3.T, a0, a1 float64) limitSpec {
	return limitSpec{kind: Hinge, axis: axis, a: [2]float64{a0, a1}}
}

// twistOnly is a twist helper bone: it may only roll.
func twistOnly(t0, t1 float64) limitSpec { return ball(az, 0, 0, 0, 0, t0, t1) }

// limitTable is keyed by bone name without its .L/.R suffix. The comment
// on each entry says what positive A and B mean.
var limitTable = map[string]limitSpec{
	// A + bends forward, B + bends to the left, twist turns left.
	"spine05": ball(ax, -15, 25, -12, 12, -12, 12),
	"spine04": ball(ax, -15, 25, -12, 12, -12, 12),
	"spine03": ball(ax, -15, 25, -12, 12, -12, 12),
	"spine02": ball(ax, -15, 25, -12, 12, -12, 12),
	"spine01": ball(ax, -15, 25, -12, 12, -12, 12),
	"neck01":  ball(ax, -20, 25, -15, 15, -25, 25),
	"neck02":  ball(ax, -20, 25, -15, 15, -25, 25),
	"neck03":  ball(ax, -20, 25, -15, 15, -25, 25),
	"head":    ball(ax, -30, 30, -20, 20, -35, 35),
	// A + opens the mouth.
	"jaw": hinge(ax, -2, 30),

	// A + raises the shoulder, B + brings it forward.
	"clavicle":   ball(az, -10, 35, -20, 25, -15, 15),
	"shoulder01": ball(az, -10, 10, -10, 10, -10, 10),
	// A + raises the arm sideways, B + raises it forward.
	"upperarm01": ball(az, -55, 120, -50, 150, -80, 80),
	"upperarm02": twistOnly(-30, 30),
	// A + bends the elbow. The rest elbow is already bent about 38
	// degrees, so the range is a straight arm to full flexion from there.
	"lowerarm01":  hinge(elbo, -35, 110),
	"lowerarm02":  twistOnly(-80, 80),
	"wrist":       ball(elbo, -70, 70, -30, 30, -10, 10),
	"metacarpal1": ball(az, -10, 10, -10, 10, -5, 5),
	"metacarpal2": ball(az, -10, 10, -10, 10, -5, 5),
	"metacarpal3": ball(az, -10, 10, -10, 10, -5, 5),
	"metacarpal4": ball(az, -10, 10, -10, 10, -5, 5),
	// Fingers: A + curls, B spreads.
	"finger1-1": ball(az, -40, 40, -40, 40, -30, 30),
	"finger1-2": hinge(curl, -15, 80),
	"finger1-3": hinge(curl, -15, 80),
	"finger2-1": ball(curl, -25, 90, -20, 20, -5, 5),
	"finger2-2": hinge(curl, -5, 110),
	"finger2-3": hinge(curl, -5, 90),
	"finger3-1": ball(curl, -25, 90, -20, 20, -5, 5),
	"finger3-2": hinge(curl, -5, 110),
	"finger3-3": hinge(curl, -5, 90),
	"finger4-1": ball(curl, -25, 90, -20, 20, -5, 5),
	"finger4-2": hinge(curl, -5, 110),
	"finger4-3": hinge(curl, -5, 90),
	"finger5-1": ball(curl, -25, 90, -20, 20, -5, 5),
	"finger5-2": hinge(curl, -5, 110),
	"finger5-3": hinge(curl, -5, 90),

	"pelvis": ball(ax, -5, 5, -5, 5, -5, 5),
	// A + swings the leg forward, B + swings it across the body.
	"upperleg01": ball(axN, -25, 120, -50, 30, -40, 40),
	"upperleg02": twistOnly(-20, 20),
	// A + bends the knee.
	"lowerleg01": hinge(ax, -3, 150),
	"lowerleg02": twistOnly(-15, 15),
	// A + points the toes, B + turns them outward.
	"foot": ball(ax, -30, 50, -20, 20, -25, 25),
}

// Limit is a joint limit resolved for one body: its axes are in the
// (mirrored, for a right-side bone) rest-pose world frame.
type Limit struct {
	Kind LimitKind
	// Mirror is set for right-side bones: the rotation is mirrored
	// before limiting and back after.
	Mirror bool
	// Dir is the bone's rest direction; A and B the swing axes (A the
	// hinge axis).
	Dir, A, B vec3.T
	// Ranges in radians: swing about A, swing about B, twist.
	RangeA, RangeB, Twist [2]float64
}

// Limits holds a Limit per bone (Kind NoLimit for free bones).
type Limits []Limit

func mirrorV(v vec3.T) vec3.T { return vec3.T{-v[0], v[1], v[2]} }

// mirrorM conjugates a rotation by the x -> -x reflection.
func mirrorM(r mat33.T) mat33.T {
	return mat33.T{r[0], -r[1], -r[2], -r[3], r[4], r[5], -r[6], r[7], r[8]}
}

// Limits resolves the joint limit table for a body with the given rest
// joint positions.
func (s *Skeleton) Limits(joints []vec3.T) Limits {
	out := make(Limits, len(s.Bones))
	for i, b := range s.Bones {
		base, side, _ := strings.Cut(b.Name, ".")
		spec, ok := limitTable[base]
		if !ok {
			continue
		}
		mirror := side == "R"
		pos := func(j int) vec3.T {
			if mirror {
				return mirrorV(joints[j])
			}
			return joints[j]
		}
		dirOf := func(bone int) vec3.T {
			bb := s.Bones[bone]
			return vec3.Normalize(vec3.SubVV(pos(bb.TailJoint), pos(bb.HeadJoint)))
		}
		d := dirOf(i)
		hint := spec.axis
		if hint == (vec3.T{}) {
			hint = s.curlAxis(i, dirOf)
		}
		a := vec3.Normalize(vec3.SubVV(hint, vec3.MulVS(d, vec3.IProd(hint, d))))
		rad := func(r [2]float64) [2]float64 { return [2]float64{r[0] * math.Pi / 180, r[1] * math.Pi / 180} }
		out[i] = Limit{
			Kind: spec.kind, Mirror: mirror,
			Dir: d, A: a, B: vec3.CProd(d, a),
			RangeA: rad(spec.a), RangeB: rad(spec.b), Twist: rad(spec.tw),
		}
	}
	return out
}

// curlAxis is the axis a finger bone curls about: the axis of the rest
// bend along its finger, which bends towards the palm.
func (s *Skeleton) curlAxis(bone int, dirOf func(int) vec3.T) vec3.T {
	name := s.Bones[bone].Name // e.g. finger3-2.L
	dash := strings.LastIndex(name, "-")
	if dash < 0 {
		return vec3.T{1, 0, 0}
	}
	prefix, suffix := name[:dash+1], name[dash+2:] // "finger3-", ".L"
	var k vec3.T
	for seg := 1; seg < 3; seg++ {
		p, c := s.Bone(prefix+string(rune('0'+seg))+suffix), s.Bone(prefix+string(rune('1'+seg))+suffix)
		if p >= 0 && c >= 0 {
			k = vec3.AddVV(k, vec3.CProd(dirOf(p), dirOf(c)))
		}
	}
	if k.Norm() < 1e-3 {
		return vec3.T{1, 0, 0}
	}
	return vec3.Normalize(k)
}

// quat is a unit quaternion w + (x, y, z).
type quat struct{ w, x, y, z float64 }

func (q quat) v() vec3.T { return vec3.T{q.x, q.y, q.z} }

func quatAxisAngle(axis vec3.T, angle float64) quat {
	s := math.Sin(angle / 2)
	return quat{math.Cos(angle / 2), axis[0] * s, axis[1] * s, axis[2] * s}
}

func (q quat) mul(r quat) quat {
	return quat{
		q.w*r.w - q.x*r.x - q.y*r.y - q.z*r.z,
		q.w*r.x + q.x*r.w + q.y*r.z - q.z*r.y,
		q.w*r.y - q.x*r.z + q.y*r.w + q.z*r.x,
		q.w*r.z + q.x*r.y - q.y*r.x + q.z*r.w,
	}
}

func (q quat) conj() quat { return quat{q.w, -q.x, -q.y, -q.z} }

func quatFromM3(m mat33.T) quat {
	var q quat
	switch tr := m[0] + m[4] + m[8]; {
	case tr > 0:
		s := math.Sqrt(tr+1) * 2
		q = quat{s / 4, (m[7] - m[5]) / s, (m[2] - m[6]) / s, (m[3] - m[1]) / s}
	case m[0] > m[4] && m[0] > m[8]:
		s := math.Sqrt(1+m[0]-m[4]-m[8]) * 2
		q = quat{(m[7] - m[5]) / s, s / 4, (m[1] + m[3]) / s, (m[2] + m[6]) / s}
	case m[4] > m[8]:
		s := math.Sqrt(1+m[4]-m[0]-m[8]) * 2
		q = quat{(m[2] - m[6]) / s, (m[1] + m[3]) / s, s / 4, (m[5] + m[7]) / s}
	default:
		s := math.Sqrt(1+m[8]-m[0]-m[4]) * 2
		q = quat{(m[3] - m[1]) / s, (m[2] + m[6]) / s, (m[5] + m[7]) / s, s / 4}
	}
	if q.w < 0 {
		q = quat{-q.w, -q.x, -q.y, -q.z}
	}
	return q
}

// angleAbout returns the signed rotation angle of q's component about
// unit axis k (the twist of a swing-twist split).
func angleAbout(q quat, k vec3.T) float64 {
	return 2 * math.Atan2(vec3.IProd(q.v(), k), q.w)
}

// rotationVector returns axis * angle for q.
func rotationVector(q quat) vec3.T {
	s := q.v().Norm()
	if s < 1e-12 {
		return vec3.T{}
	}
	return vec3.MulVS(q.v(), 2*math.Atan2(s, q.w)/s)
}

func clampRange(x float64, r [2]float64) float64 { return min(max(x, r[0]), r[1]) }

// Angles returns a bone's rotation in its joint frame: swing about A and
// B and twist, in radians. A hinge reports only A.
func (l Limit) Angles(r mat33.T) (a, b, twist float64) {
	if l.Mirror {
		r = mirrorM(r)
	}
	q := quatFromM3(r)
	if l.Kind == Hinge {
		return angleAbout(q, l.A), 0, 0
	}
	twist = angleAbout(q, l.Dir)
	swing := q.mul(quatAxisAngle(l.Dir, twist).conj())
	sv := rotationVector(swing)
	return vec3.IProd(sv, l.A), vec3.IProd(sv, l.B), twist
}

// Rotation builds the bone rotation with the given joint-frame angles.
func (l Limit) Rotation(a, b, twist float64) mat33.T {
	var q quat
	if l.Kind == Hinge {
		q = quatAxisAngle(l.A, a)
	} else {
		sv := vec3.AddVV(vec3.MulVS(l.A, a), vec3.MulVS(l.B, b))
		q = quatAxisAngle(l.Dir, twist)
		if n := sv.Norm(); n > 1e-12 {
			q = quatAxisAngle(vec3.MulVS(sv, 1/n), n).mul(q)
		}
	}
	r := quatToM3(q)
	if l.Mirror {
		r = mirrorM(r)
	}
	return r
}

func quatToM3(q quat) mat33.T {
	w, x, y, z := q.w, q.x, q.y, q.z
	return mat33.T{
		1 - 2*(y*y+z*z), 2 * (x*y - w*z), 2 * (x*z + w*y),
		2 * (x*y + w*z), 1 - 2*(x*x+z*z), 2 * (y*z - w*x),
		2 * (x*z - w*y), 2 * (y*z + w*x), 1 - 2*(x*x+y*y),
	}
}

// Clamp returns r limited to l.
func (l Limit) Clamp(r mat33.T) mat33.T {
	if l.Kind == NoLimit {
		return r
	}
	a, b, t := l.Angles(r)
	if l.Kind == Hinge {
		return l.Rotation(clampRange(a, l.RangeA), 0, 0)
	}
	t = clampRange(t, l.Twist)
	// The swing region is a quarter-ellipse per quadrant; the quarters
	// meet smoothly on the axes, so the region is convex and the nearest
	// allowed swing to one outside lies in the same quadrant.
	ra, rb := l.RangeA[1], l.RangeB[1]
	if a < 0 {
		ra = -l.RangeA[0]
	}
	if b < 0 {
		rb = -l.RangeB[0]
	}
	a, b = nearestOnEllipse(a, b, max(ra, 0), max(rb, 0))
	return l.Rotation(a, b, t)
}

// nearestOnEllipse returns (x, y) if it is inside the ellipse with
// semi-axes ea and eb, else the nearest point of the ellipse. The nearest
// point, not a radial scaling: a physics solver projecting onto a limit
// along anything but the shortest way gains energy.
func nearestOnEllipse(x, y, ea, eb float64) (float64, float64) {
	const tiny = 1e-9
	switch {
	case ea < tiny && eb < tiny:
		return 0, 0
	case ea < tiny:
		return 0, clampRange(y, [2]float64{-eb, eb})
	case eb < tiny:
		return clampRange(x, [2]float64{-ea, ea}), 0
	}
	if (x/ea)*(x/ea)+(y/eb)*(y/eb) <= 1 {
		return x, y
	}
	// The nearest point is (ea^2 x/(s+ea^2), eb^2 y/(s+eb^2)) for the
	// s > 0 that puts it on the ellipse (Eberly, "Distance from a point to
	// an ellipse"); f falls from positive at 0 to below -1/2 at hi.
	f := func(s float64) float64 {
		u, v := ea*x/(s+ea*ea), eb*y/(s+eb*eb)
		return u*u + v*v - 1
	}
	lo, hi := 0.0, 2*max(ea*math.Abs(x), eb*math.Abs(y))
	for range 64 {
		mid := (lo + hi) / 2
		if f(mid) > 0 {
			lo = mid
		} else {
			hi = mid
		}
	}
	s := (lo + hi) / 2
	return ea * ea * x / (s + ea*ea), eb * eb * y / (s + eb*eb)
}

// Clamp limits bone b's entry in pose.
func (lim Limits) Clamp(pose Pose, b int) {
	if lim == nil || lim[b].Kind == NoLimit {
		return
	}
	r, ok := pose[b]
	if !ok {
		return
	}
	pose[b] = lim[b].Clamp(r)
}

// ClampAll limits every bone in pose.
func (lim Limits) ClampAll(pose Pose) {
	for b := range pose {
		lim.Clamp(pose, b)
	}
}

// SetAngles sets bone b's pose from joint-frame angles in degrees (see
// the limit table for what each means), clamped to the limit.
func (lim Limits) SetAngles(pose Pose, b int, aDeg, bDeg, twistDeg float64) {
	l := lim[b]
	if l.Kind == NoLimit {
		return
	}
	r := math.Pi / 180
	pose[b] = l.Clamp(l.Rotation(aDeg*r, bDeg*r, twistDeg*r))
}
