// Command figures draws a few dressed MakeHuman figures on a floor with
// lib/figure and lib/figurerender, outside the viewer: the start of a
// game engine's figures (docs/figures.md). Each figure plays animations
// from data/animations in turn, faded one into the next
// (docs/animation.md): a bake of one where it fits the figure's body,
// else the keys' interpolation while the animation is solved for the
// body in the background, faded into when it is done. K knocks the
// figures out: each goes over to its powered ragdoll (lib/figure's
// Powered) with the legs limp, falling while the arms still play the
// animation; K again stands them back up on it.
//
//	go run ./games/figures/cmd/figures [-render auto|ray|raster] [-nosolve] [-limp T]
//
// Drag with the left button to orbit, the wheel zooms, and WASD move the
// camera's target over the floor. R toggles ray tracing, where the GPU
// has ray queries. -capture renders a frame offscreen to a PNG, after
// the solves and -time seconds of motion (the legs limp from -limp
// seconds on, if given), and exits.
package main

import (
	"encoding/binary"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/ahmedtd/gogames/lib/anim"
	"github.com/ahmedtd/gogames/lib/biomech"
	"github.com/ahmedtd/gogames/lib/figure"
	fr "github.com/ahmedtd/gogames/lib/figurerender"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/gogpu/gogpu"
	"github.com/gogpu/gogpu/gpu/types"
	"github.com/gogpu/gogpu/input"
	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

func main() {
	var o options
	flag.StringVar(&o.data, "data", "", "MakeHuman data directory (default: the repo's third_party/makehuman/data)")
	flag.StringVar(&o.garments, "garments", "", "the garments directory (default: the repo's data/garments)")
	flag.StringVar(&o.anims, "anims", "", "the animations directory (default: the repo's data/animations)")
	flag.BoolVar(&o.noSolve, "nosolve", false, "play the keys' interpolation where no bake fits, without solving")
	flag.StringVar(&o.render, "render", "auto", "auto (ray traced where the GPU has ray queries), ray, or raster")
	flag.StringVar(&o.capture, "capture", "", "render one frame offscreen to this PNG and exit")
	flag.Float64Var(&o.time, "time", 3, "with -capture: seconds of motion before the frame")
	flag.Float64Var(&o.limp, "limp", -1, "with -capture: knock the figures out (legs limp) after this many seconds")
	flag.IntVar(&o.width, "width", 1280, "window or capture width")
	flag.IntVar(&o.height, "height", 800, "window or capture height")
	flag.Parse()
	if err := run(o); err != nil {
		log.Fatal(err)
	}
}

type options struct {
	data, garments, anims, render, capture string
	noSolve                                bool
	time, limp                             float64
	width, height                          int
}

// cast are the figures: bodies, outfits, where they stand and the
// animations they play in turn.
var cast = []struct {
	name     string
	body     mh.Values
	garments []string
	x, z     float64
	heading  float64 // radians about +y; 0 faces +z, the camera
	plays    []string
}{
	{
		name:     "dirndl",
		body:     mh.Values{"macrodetails/Gender": 0},
		garments: []string{"dirndltop", "pleatedskirt"},
		x:        -1.1, z: 0, heading: 0.35,
		plays: []string{"wave", "jump"},
	},
	{
		name: "bodice",
		body: mh.Values{"macrodetails/Gender": 0, "macrodetails/Age": 0.75, "macrodetails-universal/Weight": 0.65,
			"macrodetails/African": 0.8, "macrodetails/Caucasian": 0.1, "macrodetails/Asian": 0.1},
		garments: []string{"lacedbodice", "skirt"},
		x:        0, z: -0.5, heading: 0,
		plays: []string{"jump", "wave"},
	},
	{
		name: "tubetop",
		body: mh.Values{"macrodetails/Gender": 0, "macrodetails/Age": 0.42, "macrodetails-height/Height": 0.35,
			"macrodetails/African": 0.1, "macrodetails/Caucasian": 0.1, "macrodetails/Asian": 0.8},
		garments: []string{"bodypaint", "tubetop", "skirt"},
		x:        1.1, z: 0, heading: -0.35,
		plays: []string{"wave", "jump", "jump"},
	},
}

// fadeSecs is how long one animation takes to fade into the next, or
// the interpolation into its solve.
const fadeSecs = 0.4

func run(o options) error {
	for _, d := range []struct {
		dir  *string
		name string
	}{{&o.garments, "garments"}, {&o.anims, "animations"}} {
		if *d.dir == "" {
			dir, err := dataDir(d.name)
			if err != nil {
				return err
			}
			*d.dir = dir
		}
	}
	switch o.render {
	case "auto", "ray", "raster":
	default:
		return fmt.Errorf("-render %q: want auto, ray or raster", o.render)
	}
	start := time.Now()
	a, err := figure.LoadAssets(o.data, figure.AssetOptions{})
	if err != nil {
		return err
	}
	log.Printf("assets loaded in %v", time.Since(start).Round(time.Millisecond))
	g := &game{o: o, a: a, cam: camera{yaw: 0, pitch: 0.12, dist: 5.2, target: [3]float64{0, 0.95, 0}, fovY: 0.62}}
	if o.capture != "" {
		return g.runHeadless()
	}
	var features gputypes.Features
	if o.render != "raster" {
		ok, err := fr.RayQueryAvailable()
		if err != nil {
			log.Printf("ray queries: %v", err)
		}
		if ok {
			features = gputypes.Features(gputypes.FeatureRayQuery)
		} else if o.render == "ray" {
			return fmt.Errorf("-render ray: this GPU has no ray queries")
		}
	}
	app := gogpu.NewApp(gogpu.DefaultConfig().
		WithTitle("Figures").
		WithSize(o.width, o.height).
		WithContinuousRender(true).
		WithGraphicsAPI(types.GraphicsAPIVulkan).
		WithRequiredFeatures(features))
	app.OnDraw(func(dc *gogpu.Context) {
		if err := g.frame(app, dc); err != nil {
			log.Fatalf("frame: %v", err)
		}
	})
	return app.Run()
}

// dataDir finds data/name from the working directory up.
func dataDir(name string) (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		p := filepath.Join(dir, "data", name)
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			return p, nil
		}
		up := filepath.Dir(dir)
		if up == dir {
			return "", fmt.Errorf("no data/%s above the working directory (pass its flag)", name)
		}
		dir = up
	}
}

type game struct {
	o      options
	a      *figure.Assets
	r      *fr.Renderer
	actors []*actor
	floor  *fr.Mesh
	cam    camera
	t      float64

	last          time.Time
	lastX, lastY  float32
	dragging      bool
	stepTime, avg time.Duration
	frames        int
	// solving is the solves waiting or running in the background, which
	// take turns at solveMu (a solve uses a third of the CPUs).
	solving sync.WaitGroup
	solveMu sync.Mutex
}

// actor is a figure and what it does.
type actor struct {
	f       *figure.Figure
	plays   []*play
	next    int // the play to start when this one ends
	p       figure.Player
	x, z    float64
	heading float64
	// pw is the actor's powered ragdoll while it is knocked out, driven
	// towards the playing pose; g is the pose last shown.
	pw *figure.Powered
	g  []mh.Affine
}

// knock knocks the actor out, its legs limp in its powered ragdoll, or
// stands it back up on its animation if it is out.
func (ac *actor) knock() error {
	if ac.pw != nil {
		ac.pw = nil
		ac.f.Teleport()
		return nil
	}
	if ac.g == nil {
		return nil
	}
	pw, err := ac.f.Power(ac.g)
	if err != nil {
		return err
	}
	for _, g := range []string{"leg.L", "leg.R"} {
		if err := pw.SetStrength(g, 0); err != nil {
			return err
		}
	}
	ac.pw = pw
	return nil
}

// knock knocks every figure out, or stands them all back up.
func (g *game) knock() {
	for _, ac := range g.actors {
		if err := ac.knock(); err != nil {
			log.Printf("knocking out: %v", err)
		}
	}
}

// play is an animation an actor plays, as a motion for its body.
type play struct {
	a *anim.Animation
	// motion is what plays: a bake, the solve, or until the solve is done
	// the interpolation; solved is the solve once it is, to swap in.
	motion *figure.Motion
	mu     sync.Mutex
	solved *figure.Motion
}

// setup makes the renderer, the floor and the figures.
func (g *game) setup(device *wgpu.Device, queue *wgpu.Queue, format gputypes.TextureFormat) error {
	r, err := fr.New(device, queue, format, fr.Options{TextureSize: g.a.TextureSize()})
	if err != nil {
		return err
	}
	g.r = r
	if g.o.render != "raster" && r.CanRayTrace() {
		if err := r.SetRayTraced(true); err != nil {
			return err
		}
	} else if g.o.render == "ray" {
		return fmt.Errorf("-render ray: this GPU has no ray queries")
	}
	fv, fi := floorVertices()
	if g.floor, err = r.AddMesh("floor", 4, fi, fr.Material{Tint: [4]float32{1, 1, 1, 1}, Wrap: 0.1, Texture: floorTexture()}); err != nil {
		return err
	}
	if err := r.UploadVertices(g.floor, fv); err != nil {
		return err
	}
	for i, c := range cast {
		start := time.Now()
		var paths []string
		for _, n := range c.garments {
			paths = append(paths, filepath.Join(g.o.garments, n+".garment"))
		}
		f, err := figure.New(r, g.a, c.name, figure.Spec{Body: c.body, Garments: paths})
		if err != nil {
			return fmt.Errorf("%s: %w", c.name, err)
		}
		ac := &actor{f: f, x: c.x, z: c.z, heading: c.heading}
		loaded := map[string]*play{}
		for _, n := range c.plays {
			pl := loaded[n]
			if pl == nil {
				if pl, err = g.load(f, filepath.Join(g.o.anims, n+anim.Ext)); err != nil {
					return fmt.Errorf("%s: %w", c.name, err)
				}
				loaded[n] = pl
			}
			ac.plays = append(ac.plays, pl)
		}
		// Each starts at another place in its list.
		ac.next = i % len(ac.plays)
		g.actors = append(g.actors, ac)
		log.Printf("%s made in %v", c.name, time.Since(start).Round(time.Millisecond))
	}
	return nil
}

// load is the animation at path as figure f plays it: its bake if that
// fits f's body, else its interpolation, with a solve started for it.
func (g *game) load(f *figure.Figure, path string) (*play, error) {
	a, err := anim.Load(path, f.Skeleton(), f.Limits())
	if err != nil {
		return nil, err
	}
	pl := &play{a: a}
	if b, err := anim.LoadBake(anim.BakePath(path)); err == nil && f.Fits(b, a) {
		pl.motion, err = figure.MotionOf(f.Skeleton(), b)
		return pl, err
	}
	if pl.motion, err = f.Interpolated(a); err != nil {
		return nil, err
	}
	if g.o.noSolve {
		return pl, nil
	}
	g.solving.Go(func() {
		g.solveMu.Lock()
		defer g.solveMu.Unlock()
		start := time.Now()
		b, err := f.SolveMotion(a, biomech.SolveOptions{Workers: max(1, runtime.NumCPU()/3)})
		var m *figure.Motion
		if err == nil {
			m, err = figure.MotionOf(f.Skeleton(), b)
		}
		if err != nil {
			log.Printf("solving %s: %v", a.Name, err)
			return
		}
		pl.mu.Lock()
		pl.solved = m
		pl.mu.Unlock()
		log.Printf("solved %s for a body in %v", a.Name, time.Since(start).Round(time.Millisecond))
	})
	return pl, nil
}

// step moves the actor's playback on dt seconds and poses it: a solve
// finished swaps in, and the next animation fades in when one ends.
func (ac *actor) step(dt float64) {
	for _, pl := range ac.plays { // a play listed twice swaps at the first
		pl.mu.Lock()
		m := pl.solved
		pl.solved = nil
		pl.mu.Unlock()
		if m == nil {
			continue
		}
		if ac.p.Motion() == pl.motion {
			ac.p.Swap(m, fadeSecs)
		}
		pl.motion = m
	}
	ac.p.Step(dt)
	if ac.p.Done() {
		ac.p.Play(ac.plays[ac.next].motion, fadeSecs)
		ac.next = (ac.next + 1) % len(ac.plays)
	}
	pose, place := ac.p.Pose()
	ac.g = ac.f.Posed(pose, place)
	if ac.pw != nil {
		ac.pw.Step(dt, ac.g)
		ac.g = ac.pw.Transforms()
	}
	ac.f.Step(dt, ac.g, mh.Affine{R: mh.AxisAngle(mh.V3{0, 1, 0}, ac.heading), T: mh.V3{ac.x, 0, ac.z}})
}

// step advances the figures by dt, each on its own goroutine, and
// uploads them.
func (g *game) step(dt float64) error {
	g.t += dt
	start := time.Now()
	var wg sync.WaitGroup
	for _, ac := range g.actors {
		wg.Go(func() { ac.step(dt) })
	}
	wg.Wait()
	for _, ac := range g.actors {
		if err := ac.f.Upload(); err != nil {
			return err
		}
	}
	g.stepTime += time.Since(start)
	g.frames++
	if g.frames == 120 {
		g.avg, g.stepTime, g.frames = g.stepTime/120, 0, 0
		log.Printf("figures step: %v a frame", g.avg.Round(10*time.Microsecond))
	}
	return nil
}

func (g *game) draw(enc *wgpu.CommandEncoder, target *wgpu.TextureView, w, h int) error {
	view := g.cam.view()
	return g.r.Draw(enc, target, w, h, fr.Viewport{W: float32(w), H: float32(h)}, &view)
}

func (g *game) frame(app *gogpu.App, dc *gogpu.Context) error {
	now := time.Now()
	dt := 0.0
	if !g.last.IsZero() {
		dt = min(now.Sub(g.last).Seconds(), 0.1)
	}
	g.last = now
	if g.r == nil {
		device := wgpu.DeviceFromHandle(app.GPUContextProvider().Device())
		queue := wgpu.QueueFromHandle(app.GPUContextProvider().Queue())
		if err := g.setup(device, queue, dc.Format()); err != nil {
			return err
		}
	}
	w, h := dc.FramebufferSize()
	if w <= 16 || h <= 16 {
		return nil
	}
	g.input(app.Input(), dt)
	if err := g.step(dt); err != nil {
		return err
	}
	g.r.Collect()
	enc := dc.CommandEncoder()
	if enc == nil {
		return fmt.Errorf("no frame encoder")
	}
	return g.draw(enc, dc.SurfaceView(), w, h)
}

// input orbits, zooms and moves the camera, and toggles ray tracing.
func (g *game) input(in *input.State, dt float64) {
	ms, kb := in.Mouse(), in.Keyboard()
	mx, my := ms.Position()
	dx, dy := mx-g.lastX, my-g.lastY
	g.lastX, g.lastY = mx, my
	if ms.JustPressed(input.MouseButtonLeft) {
		g.dragging = true
	}
	if !ms.Pressed(input.MouseButtonLeft) {
		g.dragging = false
	}
	c := &g.cam
	if g.dragging {
		c.yaw -= float64(dx) * 0.008
		c.pitch = min(max(c.pitch+float64(dy)*0.006, -0.2), 1.4)
	}
	if _, wheel := ms.Scroll(); wheel != 0 {
		c.dist = min(max(c.dist*math.Pow(0.9, float64(wheel)), 0.5), 20)
	}
	// WASD move the target over the floor, relative to the view.
	fwd := [2]float64{-math.Sin(c.yaw), -math.Cos(c.yaw)}
	right := [2]float64{-fwd[1], fwd[0]}
	speed := 0.6 * c.dist * dt
	move := func(k input.Key, d [2]float64, s float64) {
		if kb.Pressed(k) {
			c.target[0] += d[0] * s * speed
			c.target[2] += d[1] * s * speed
		}
	}
	move(input.KeyW, fwd, 1)
	move(input.KeyS, fwd, -1)
	move(input.KeyD, right, 1)
	move(input.KeyA, right, -1)
	if kb.JustPressed(input.KeyK) {
		g.knock()
	}
	if kb.JustPressed(input.KeyR) && g.r.CanRayTrace() {
		if err := g.r.SetRayTraced(!g.r.RayTraced()); err != nil {
			log.Print(err)
		}
	}
}

// runHeadless steps -time seconds of motion at 60 frames a second, then
// renders a frame offscreen to -capture.
func (g *game) runHeadless() error {
	device, release, err := fr.HeadlessDevice()
	if err != nil {
		return err
	}
	defer release()
	if err := g.setup(device, device.Queue(), gputypes.TextureFormatBGRA8UnormSrgb); err != nil {
		return err
	}
	g.solving.Wait()
	const dt = 1.0 / 60
	limp := -1
	if g.o.limp >= 0 {
		limp = int(math.Round(g.o.limp / dt))
	}
	for i := range int(math.Round(g.o.time / dt)) {
		if i == limp {
			g.knock()
		}
		if err := g.step(dt); err != nil {
			return err
		}
	}
	img, err := g.r.Capture(g.o.width, g.o.height, func(enc *wgpu.CommandEncoder, view *wgpu.TextureView) error {
		return g.draw(enc, view, g.o.width, g.o.height)
	})
	if err != nil {
		return err
	}
	f, err := os.Create(g.o.capture)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// camera orbits a target point.
type camera struct {
	yaw, pitch, dist float64 // yaw 0 looks along -z
	target           [3]float64
	fovY             float64
}

// view is the camera and its lights: the key from upper camera-left,
// the fill from lower right, riding with the camera.
func (c *camera) view() fr.View {
	cp, sp := math.Cos(c.pitch), math.Sin(c.pitch)
	back := [3]float64{math.Sin(c.yaw) * cp, sp, math.Cos(c.yaw) * cp}
	eye := add(c.target, scale(back, c.dist))
	right := norm(cross([3]float64{0, 1, 0}, back))
	up := cross(back, right)
	key := add(add(scale(right, -0.55), scale(up, 0.75)), scale(back, 0.6))
	fill := add(add(scale(right, 0.8), scale(up, -0.1)), scale(back, 0.45))
	return fr.View{Eye: eye, Right: right, Up: up, Back: back, FovY: c.fovY, Key: key, Fill: fill}
}

func add(a, b [3]float64) [3]float64 { return [3]float64{a[0] + b[0], a[1] + b[1], a[2] + b[2]} }
func scale(a [3]float64, s float64) [3]float64 {
	return [3]float64{a[0] * s, a[1] * s, a[2] * s}
}
func cross(a, b [3]float64) [3]float64 {
	return [3]float64{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}
func norm(a [3]float64) [3]float64 {
	return scale(a, 1/math.Sqrt(a[0]*a[0]+a[1]*a[1]+a[2]*a[2]))
}

// The floor: floorSize meters a side, in checks a meter across.
const floorSize = 16

// floorTexture is a faint checkerboard, a check a meter.
func floorTexture() *image.RGBA {
	const n = 512
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	for y := range n {
		for x := range n {
			c := color.RGBA{86, 90, 96, 255}
			if (x*floorSize/n+y*floorSize/n)%2 == 0 {
				c = color.RGBA{112, 116, 122, 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

// floorVertices is the floor quad at height 0, centred on the origin.
func floorVertices() ([]byte, []uint32) {
	var out []byte
	put := func(x, z, s, t float64) {
		for _, f := range []float64{x, 0, z, 0, 1, 0, s, t} {
			out = binary.LittleEndian.AppendUint32(out, math.Float32bits(float32(f)))
		}
	}
	h := floorSize / 2.0
	put(-h, -h, 0, 0)
	put(h, -h, 1, 0)
	put(h, h, 1, 1)
	put(-h, h, 0, 1)
	return out, []uint32{0, 2, 1, 0, 3, 2}
}
