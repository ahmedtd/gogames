package clothing

// Gameplay scaling of a drape's hold (docs/drapes.md, "Gameplay
// scaling"). A simulated drape is held near its skinned shape: its rest
// drape, posed. That suits a calm body, but the rest drape hangs under
// gravity as the body stands, so the hold must let go as the body turns
// from upright, as it is thrown about, and when gameplay says so (a
// ragdoll, a grab, a hang). DrapeHold follows the body and gives a
// looseness, 0 held to 1 free; DrapeRig.Hold sets a cloth's holds from it.

import (
	"math"

	"github.com/ahmedtd/gogames/lib/cloth"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

const (
	// holdUpright and holdTurned are the angles, in degrees, the body may
	// turn from upright before its drapes start to come loose, and by
	// which they are free.
	holdUpright = 25
	holdTurned  = 80
	// holdAccel and holdAccelFree are the body's accelerations, in m/s²,
	// at which its drapes start to come loose and are free: a walk is
	// under the first, a fall (free fall is 9.8) near the second.
	holdAccel     = 4
	holdAccelFree = 12
	// holdSpin and holdSpinFree are the same for its turning, in radians
	// a second: a turn on the spot flares a skirt out.
	holdSpin     = 2.5
	holdSpinFree = 7
	// holdSmooth is the time, in seconds, over which the body's velocity
	// and spin are smoothed: a frame's jitter isn't a jolt.
	holdSmooth = 0.05
	// holdLoosen and holdTighten are how fast, as time constants in
	// seconds, the looseness follows the body: at once when it comes
	// loose, and over a while as the body calms down, so the drapes
	// settle back on their shapes.
	holdLoosen  = 0.03
	holdTighten = 0.6
	// holdFree is the looseness at and over which a drape is free.
	// holdTopPower is the power of the looseness the drape's first free
	// row is held by (the hem's is the looseness).
	holdTopPower = 4
	holdFree     = 0.99
)

// DrapeHold follows a body to say how loosely its drapes are held. The
// zero value is ready to use; one serves all a body's drapes.
type DrapeHold struct {
	// Loose is gameplay's say, 0 to 1: 0 for a calm, animated body; 1
	// for one ragdolled, grabbed, hung or thrown. The looseness is at
	// least this.
	Loose float64

	loose float64
	// steps is how many steps since a start, up to 2: the first gives
	// the body's place, the second its velocity.
	steps      int
	r          mat33.T
	pos, vel   vec3.T
	acc, spin  float64
	turn, jolt float64
}

// Reset forgets the body's motion: call it when the body jumps rather
// than moves (a new pose, a respawn). The looseness is kept.
func (h *DrapeHold) Reset() { h.steps = 0 }

// Step follows the body over dt seconds to where body (the transform of
// the bone its drapes hang from, such as the pelvis, from the rest pose)
// puts center (a point on that bone at rest, such as between the hips).
func (h *DrapeHold) Step(dt float64, body mh.Affine, center vec3.T) {
	p := body.Apply(center)
	if h.steps == 0 || dt <= 0 {
		h.r, h.pos, h.vel, h.acc, h.spin = body.R, p, vec3.T{}, 0, 0
		h.steps = 1
		h.update(max(dt, 0))
		return
	}
	f := 1 - math.Exp(-dt/holdSmooth)
	vel := vec3.MulVS(vec3.SubVV(p, h.pos), 1/dt)
	if h.steps == 1 {
		// Its velocity, so far unknown, isn't a jolt.
		h.vel, h.steps = vel, 2
	}
	smoothed := vec3.AddVV(h.vel, vec3.MulVS(vec3.SubVV(vel, h.vel), f))
	h.acc = vec3.MulVS(vec3.SubVV(smoothed, h.vel), 1/dt).Norm()
	h.vel, h.pos = smoothed, p
	// The turn since last step: the angle of R R_lastᵀ.
	d := mat33.MulMM(body.R, mat33.Transpose(h.r))
	tr := d[0] + d[4] + d[8]
	spin := math.Acos(min(1, max(-1, (tr-1)/2))) / dt
	h.spin += (spin - h.spin) * f
	h.r = body.R
	h.update(dt)
}

// update sets the looseness from the body's state after a step of dt.
func (h *DrapeHold) update(dt float64) {
	// The body's up, turned from the rest pose's, against the world's.
	up := mat33.MulMV(h.r, vec3.T{0, 1, 0})[1]
	cu, ct := math.Cos(holdUpright*math.Pi/180), math.Cos(holdTurned*math.Pi/180)
	h.turn = 1 - smooth01((up-ct)/(cu-ct))
	h.jolt = max(smooth01((h.acc-holdAccel)/(holdAccelFree-holdAccel)),
		smooth01((h.spin-holdSpin)/(holdSpinFree-holdSpin)))
	want := min(1, max(h.Loose, h.turn, h.jolt, 0))
	tau := holdTighten
	if want > h.loose {
		tau = holdLoosen
	}
	if dt == 0 {
		h.loose = max(h.loose, want)
		return
	}
	h.loose += (want - h.loose) * (1 - math.Exp(-dt/tau))
	if h.loose >= holdFree {
		h.loose = 1
	}
}

// Looseness is how loosely the body's drapes are held, 0 to 1: give it
// to DrapeRig.Hold.
func (h *DrapeHold) Looseness() float64 { return h.loose }

// Turned and Jolted are the parts of the looseness from the body's turn
// from upright and from its acceleration or spin, 0 to 1, for display.
func (h *DrapeHold) Turned() float64 { return h.turn }
func (h *DrapeHold) Jolted() float64 { return h.jolt }

// Hold sets c's holds (the rig's cloth, from NewCloth) for a looseness
// (DrapeHold.Looseness): at 0, as the drape's settings say; looser, each
// row's max distance grows as 1/(1-l) and its drive fades as 1-l, for
// its own l: the looseness itself at the hem, its holdTopPower-th power
// at the first free row, so a jolt shakes the hem loose and leaves the
// top on the hips. At 1 it is free. Its fitted rows stay pinned. The
// cloth eases in as a hold narrows (cloth.Cloth.HoldReturn).
func (r *DrapeRig) Hold(c *cloth.Cloth, loose float64) {
	for k := range c.X {
		dist, drive, down := r.hold(k)
		c.MaxDist[k], c.Drive[k] = LooseHold(dist, drive, down, loose)
	}
}

// LooseHold is a particle's max distance and drive at a looseness
// (DrapeHold.Looseness), from the ones it has held (dist and drive) and
// how far down its drape it is, 0 at the first free row to 1 at the hem:
// as DrapeRig.Hold scales them, for other things that hang (hair).
func LooseHold(dist, drive, down, loose float64) (float64, float64) {
	loose = min(1, max(0, loose))
	if loose >= holdFree {
		return math.Inf(1), 0
	}
	l := math.Pow(loose, holdTopPower+(1-holdTopPower)*down)
	return dist / (1 - l), drive * (1 - l)
}

// hold is particle k's max distance and drive as the drape's settings
// say, none at the fitted rows and growing to the hold at the hem, and
// how far down it is from the fitted rows, 0 to 1.
func (r *DrapeRig) hold(k int) (dist, drive, down float64) {
	fit := r.Fitted()
	i := r.grid(k) / r.Cols
	if i < fit {
		return 0, 0, 0
	}
	down = float64(i-fit+1) / float64(r.Rows-fit)
	return r.Settings.Hold * down, drapeDrive, down
}
