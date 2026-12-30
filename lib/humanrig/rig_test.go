package humanrig

import (
	"math"
	"path/filepath"
	"sync"
	"testing"

	"github.com/ahmedtd/gogames/lib/anim"
	"github.com/ahmedtd/gogames/lib/figure"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/vec3"
)

var (
	once    sync.Once
	body    Body
	motions Motions
	loadErr error
)

// testRig is a rig of the base body playing the stock bakes, standing at
// the origin facing heading.
func testRig(t *testing.T, heading float64) *Rig {
	t.Helper()
	once.Do(func() {
		var d string
		var m *mh.Model
		if d, loadErr = mh.FindDataDir(); loadErr != nil {
			return
		}
		if m, loadErr = mh.Load(d); loadErr != nil {
			return
		}
		body = Body{Skeleton: m.Skeleton, Joints: m.Skeleton.JointPositions(m.Base.Verts), Ground: math.Inf(1)}
		for _, v := range m.Base.Verts[:m.BodyVerts] {
			body.Ground = min(body.Ground, v[1])
		}
		for _, n := range MotionNames {
			var b *anim.Bake
			if b, loadErr = anim.LoadBake(filepath.Join("..", "..", "data", "animations", n+".bake")); loadErr != nil {
				return
			}
			var mo *figure.Motion
			if mo, loadErr = figure.MotionOf(m.Skeleton, b); loadErr != nil {
				return
			}
			var a *anim.Animation
			if a, loadErr = anim.Load(filepath.Join("..", "..", "data", "animations", n+anim.Ext), m.Skeleton, m.Skeleton.Limits(body.Joints)); loadErr != nil {
				return
			}
			mo.SetContacts(a.Contacts)
			if loadErr = motions.Set(n, mo); loadErr != nil {
				return
			}
		}
	})
	if loadErr != nil {
		t.Skip(loadErr)
	}
	r, err := New(body, motions, vec3.T{}, heading)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

const dt = 1.0 / 60

func run(r *Rig, secs float64) {
	for range int(math.Round(secs / dt)) {
		r.Step(dt)
	}
}

func degOf(a float64) float64 { return a / deg }

// TestGaitByFocus: going ahead with the focus ahead walks, with it behind
// backs up facing it, and with it to the side strafes facing it.
func TestGaitByFocus(t *testing.T) {
	for _, c := range []struct {
		name    string
		focus   vec3.T
		gait    Gait
		heading float64 // degrees, where it ends up facing
	}{
		{"ahead", vec3.T{0, 1.5, 8}, Walk, 0},
		{"behind", vec3.T{0, 1.5, -6}, WalkBack, 180},
		{"left", vec3.T{6, 1.5, 2}, StrafeRight, 90},
		{"right", vec3.T{-6, 1.5, 2}, StrafeLeft, -90},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := testRig(t, 0)
			r.MoveTo(vec3.T{0, 0, 5})
			r.Focus(c.focus)
			run(r, 3)
			b := r.Blend()
			if b.Gait != c.gait {
				t.Errorf("going by %v, want %v", b.Gait, c.gait)
			}
			if b.Gaits[c.gait] < 0.8 {
				t.Errorf("%v's weight %.2f, want it most of the blend %+v", c.gait, b.Gaits[c.gait], b)
			}
			if e := degOf(wrap(r.Heading() - c.heading*deg)); math.Abs(e) > 12 {
				t.Errorf("heading %.0f°, want %.0f°", degOf(r.Heading()), c.heading)
			}
			if v := r.Velocity(); v[2] < 0.5 {
				t.Errorf("velocity %.2f, want going +z", v)
			}
			if a := r.Attention(); degOf(a.Off) > 3 {
				t.Errorf("the eyes %.1f° off the focus (%+v)", degOf(a.Off), a)
			}
		})
	}
}

// TestArrives: it stops at the target, standing.
func TestArrives(t *testing.T) {
	r := testRig(t, 0)
	r.MoveTo(vec3.T{0.5, 0, 2})
	r.Focus(vec3.T{0, 1.5, 8})
	run(r, 6)
	if d := vec3.SubVV(r.Position(), vec3.T{0.5, 0, 2}).Norm(); d > 0.1 {
		t.Errorf("%.2f m from the target, at %.2f", d, r.Position())
	}
	if s := r.Velocity().Norm(); s > 0.02 || r.Moving() {
		t.Errorf("still going at %.2f m/s", s)
	}
	if b := r.Blend(); b.Idle < 0.98 {
		t.Errorf("idle at %.2f of the blend", b.Idle)
	}
}

// TestMomentum: told to turn back while walking, the velocity changes no
// faster than Accel, and the body arcs round rather than stopping dead.
func TestMomentum(t *testing.T) {
	r := testRig(t, 0)
	r.MoveTo(vec3.T{0, 0, 10})
	run(r, 3)
	r.MoveTo(vec3.T{-1, 0, -4})
	r.Unfocus()
	last := r.Velocity()
	most := 0.0
	minX, maxX := 0.0, 0.0
	for range 4 * 60 {
		r.Step(dt)
		v := r.Velocity()
		most = max(most, vec3.SubVV(v, last).Norm()/dt)
		last = v
		minX, maxX = min(minX, r.Position()[0]), max(maxX, r.Position()[0])
	}
	if most > r.Tuning.Accel+1e-9 {
		t.Errorf("accelerated at %.2f m/s², past %.2f", most, r.Tuning.Accel)
	}
	if maxX-minX < 0.2 {
		t.Errorf("went within %.2f m across: no arc", maxX-minX)
	}
	if v := r.Velocity(); v[2] > -0.5 || r.Blend().Gait != Walk {
		t.Errorf("velocity %.2f by %v, want walking back down -z", v, r.Blend().Gait)
	}
}

// TestTiers: a focus off to the side is reached by the eyes first, then
// the head, the torso joining past the head's easy reach; and standing,
// one too far round turns the body to face it.
func TestTiers(t *testing.T) {
	r := testRig(t, 0)
	r.Focus(vec3.T{3, 1.55, 1.7}) // about 60° to the left
	run(r, 0.1)
	a := r.Attention()
	if !(a.EyeYaw[0] > a.HeadYaw && a.EyeYaw[0] > 20*deg) {
		t.Errorf("after 0.1 s the eyes at %.0f°, the head %.0f°: want the eyes leading", degOf(a.EyeYaw[0]), degOf(a.HeadYaw))
	}
	run(r, 2)
	a = r.Attention()
	if degOf(a.Off) > 2 {
		t.Errorf("the eyes %.1f° off", degOf(a.Off))
	}
	if a.HeadYaw < 40*deg || a.Torso < 5*deg {
		t.Errorf("head %.0f°, torso %.0f°: want the head most of the way and the torso helping", degOf(a.HeadYaw), degOf(a.Torso))
	}
	if math.Abs(r.Heading()) > 1e-3 {
		t.Errorf("turned to %.0f° for a focus within reach", degOf(r.Heading()))
	}

	r.Focus(vec3.T{-3, 1.5, -3}) // behind, to the right
	run(r, 0.2)
	if math.Abs(r.Heading()) < 5*deg {
		t.Errorf("not turning for a focus behind")
	}
	run(r, 3)
	if e := degOf(wrap(r.Heading() - yawOf(vec3.T{-3, 0, -3}))); math.Abs(e) > 8 {
		t.Errorf("faces %.0f° off the focus", e)
	}
	if p := r.Position(); p.Norm() > 1e-9 {
		t.Errorf("moved to %.2f turning", p)
	}
	a = r.Attention()
	if degOf(a.Off) > 2 || math.Abs(a.Torso) > 2*deg {
		t.Errorf("facing it, eyes %.1f° off and the torso at %.0f°", degOf(a.Off), degOf(a.Torso))
	}
}
