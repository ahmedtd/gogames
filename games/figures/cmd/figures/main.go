// Command figures draws a few dressed MakeHuman figures on a floor with
// lib/figure and lib/figurerender, outside the viewer: the start of a
// game engine's figures (docs/figures.md), and the testbed for
// lib/humanrig (docs/humanrig.md). Each figure has a rig, which walks it
// to its move target (the ball on the floor) and keeps it looking at its
// focus (the ball in the air): it walks ahead, strafes or backs up by
// where the focus is, from the stock gaits in data/animations. Each
// motion plays as its bake where that fits the figure's body, else as
// the keys' interpolation while it is solved for the body in the
// background, faded into when it is done. K knocks the figures out: each
// goes over to its powered ragdoll (lib/figure's Powered) with the legs
// limp, falling while the arms still hold the pose; K again stands them
// back up.
//
//	go run ./games/figures/cmd/figures [-render auto|ray|raster] [-nosolve] [-run] [-limp T]
//
// Drag a ball over the floor with the left button, or a handle along its
// axis; dragging elsewhere orbits. The wheel zooms, and WASD move the
// camera's target over the floor. Space toggles running (-run starts
// them running); they breathe the harder for it (-exert starts them
// spent). F toggles holding the planted feet (letting them slide
// as the motions alone put them, to compare). R toggles ray tracing,
// where the GPU has ray queries. -capture renders a frame offscreen to a
// PNG, after the solves and -time seconds of motion (the legs limp from
// -limp seconds on, if given), and exits; -move and -focus place the
// targets for it.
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
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ahmedtd/gogames/lib/anim"
	"github.com/ahmedtd/gogames/lib/biomech"
	"github.com/ahmedtd/gogames/lib/figure"
	fr "github.com/ahmedtd/gogames/lib/figurerender"
	"github.com/ahmedtd/gogames/lib/hairstyle"
	"github.com/ahmedtd/gogames/lib/humanrig"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/vec3"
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
	flag.StringVar(&o.hairstyles, "hairstyles", "", "the hairstyles directory (default: the repo's data/hairstyles)")
	flag.BoolVar(&o.noSolve, "nosolve", false, "play the keys' interpolation where no bake fits, without solving")
	flag.StringVar(&o.render, "render", "auto", "auto (ray traced where the GPU has ray queries), ray, or raster")
	flag.StringVar(&o.capture, "capture", "", "render one frame offscreen to this PNG and exit")
	flag.Float64Var(&o.time, "time", 3, "with -capture: seconds of motion before the frame")
	flag.Float64Var(&o.limp, "limp", -1, "with -capture: knock the figures out (legs limp) after this many seconds")
	flag.BoolVar(&o.run, "run", false, "the figures run (Space toggles it)")
	flag.Float64Var(&o.exert, "exert", 0, "the figures start this exerted, 0 to 1 (as if they had been running)")
	flag.StringVar(&o.move, "move", "", "the figures' move targets, as x,z;x,z;... (an empty entry keeps the default)")
	flag.StringVar(&o.focus, "focus", "", "the figures' focuses, as x,y,z;x,y,z;... (an empty entry keeps the default)")
	flag.Float64Var(&o.camYaw, "yaw", 0, "the camera's yaw (radians; 0 looks along -z)")
	flag.Float64Var(&o.camPitch, "pitch", 0.12, "the camera's pitch (radians, down)")
	flag.Float64Var(&o.camDist, "dist", 5.2, "the camera's distance from its target")
	flag.StringVar(&o.camAt, "at", "0,0.95,0", "the camera's target, as x,y,z")
	flag.IntVar(&o.width, "width", 1280, "window or capture width")
	flag.IntVar(&o.height, "height", 800, "window or capture height")
	flag.Parse()
	if err := run(o); err != nil {
		log.Fatal(err)
	}
}

type options struct {
	data, garments, anims, hairstyles string
	render, capture                   string
	move, focus, camAt                string
	noSolve, run                      bool
	time, limp, exert                 float64
	camYaw, camPitch, camDist         float64
	width, height                     int
}

// cast are the figures: bodies, outfits, where they stand, and where
// their targets start: each sets out at once, one walking ahead, one
// strafing and one backing up to keep the focus in view. The bodies
// differ: a slight woman, a heavier one with larger breasts, and a man
// on MakeHuman's male skin (bare-chested in the skirt, the garments all
// being women's).
var cast = []struct {
	name     string
	body     mh.Values
	skin     string // the skin mesh; "" the female default
	garments []string
	// hair is the hairstyle (data/hairstyles), worn in the colour of
	// melanin (figure.HairColor), as are the eyebrows and eyelashes
	hair, brows, lashes string
	melanin             [2]float64
	x, z                float64
	heading             float64 // radians about +y; 0 faces +z, the camera
	move                [2]float64
	focus               vec3.T
	tint                [4]float32
}{
	{
		name:     "dirndl",
		body:     mh.Values{"macrodetails/Gender": 0},
		garments: []string{"dirndltop", "pleatedskirt"},
		hair:     "long", brows: "eyebrow001", lashes: "eyelashes01", melanin: [2]float64{0.3, 0.35}, // blonde
		x: -1.1, z: -0.5, heading: 0.35,
		move: [2]float64{-1.6, 2}, focus: vec3.T{-1.2, 1.4, 6},
		tint: [4]float32{0.95, 0.35, 0.3, 1},
	},
	{
		name: "bodice",
		body: mh.Values{"macrodetails/Gender": 0, "macrodetails/Age": 0.75, "macrodetails-universal/Weight": 0.8, "breast/BreastSize": 0.85,
			"macrodetails/African": 0.8, "macrodetails/Caucasian": 0.1, "macrodetails/Asian": 0.1},
		garments: []string{"lacedbodice", "skirt"},
		hair:     "crop", brows: "eyebrow006", lashes: "eyelashes02", melanin: [2]float64{8, 0}, // black
		x: 1, z: -1, heading: 0,
		move: [2]float64{-1, -1.2}, focus: vec3.T{0, 1.5, 4},
		tint: [4]float32{0.95, 0.75, 0.25, 1},
	},
	{
		name: "kilt",
		body: mh.Values{"macrodetails/Gender": 1, "macrodetails/Age": 0.42, "macrodetails-height/Height": 0.6,
			"macrodetails/African": 0.1, "macrodetails/Caucasian": 0.1, "macrodetails/Asian": 0.8},
		skin:     "male_generic",
		garments: []string{"skirt"},
		hair:     "short", brows: "eyebrow010", lashes: "eyelashes03", melanin: [2]float64{4, 0.2}, // dark brown
		x: 1.5, z: 1, heading: -0.35,
		move: [2]float64{1.8, -2}, focus: vec3.T{1.2, 1.3, 4},
		tint: [4]float32{0.3, 0.8, 0.85, 1},
	},
}

// Target balls' sizes (m).
const moveRadius, focusRadius = 0.09, 0.06

func run(o options) error {
	for _, d := range []struct {
		dir  *string
		name string
	}{{&o.garments, "garments"}, {&o.anims, "animations"}, {&o.hairstyles, "hairstyles"}} {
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
	at, ok := entry(o.camAt, 0, 3)
	if !ok {
		return fmt.Errorf("-at %q: want x,y,z", o.camAt)
	}
	g := &game{o: o, a: a, lockFeet: true, cam: camera{yaw: o.camYaw, pitch: o.camPitch, dist: o.camDist, target: [3]float64(at), fovY: 0.62}}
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

// entry is the i'th of a list of points (x,y;x,y;... of n numbers each),
// if it is there and not empty.
func entry(list string, i, n int) ([]float64, bool) {
	es := strings.Split(list, ";")
	if list == "" || i >= len(es) || strings.TrimSpace(es[i]) == "" {
		return nil, false
	}
	fs := strings.Split(es[i], ",")
	if len(fs) != n {
		log.Fatalf("%q: want %d numbers", es[i], n)
	}
	out := make([]float64, n)
	for k, f := range fs {
		v, err := strconv.ParseFloat(strings.TrimSpace(f), 64)
		if err != nil {
			log.Fatalf("%q: %v", es[i], err)
		}
		out[k] = v
	}
	return out, true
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
	// lockFeet is whether the rigs hold the planted feet (F toggles it).
	lockFeet bool
	// running is whether the figures run (Space toggles it).
	running bool
	floor   *fr.Mesh
	cam     camera
	t       float64

	targets []*target

	last          time.Time
	lastX, lastY  float32
	dragging      bool
	held          *grab // the target dragged, if one is
	viewW, viewH  int   // the window, in the pointer's units
	stepTime, avg time.Duration
	frames        int
	// solving is the solves waiting or running in the background, which
	// take turns at solveMu (a solve uses a third of the CPUs).
	solving sync.WaitGroup
	solveMu sync.Mutex
}

// actor is a figure and its rig, and the motions they play.
type actor struct {
	f           *figure.Figure
	rig         *humanrig.Rig
	plays       []*play
	move, focus *target
	// pw is the actor's powered ragdoll while it is knocked out, driven
	// towards the pose the rig last gave (drive); g is the pose last shown.
	pw       *figure.Powered
	drive, g []mh.Affine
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

// setRunning has the figures run, as fast as they can, or walk.
func (g *game) setRunning(on bool) {
	g.running = on
	for _, ac := range g.actors {
		if on {
			ac.rig.SetPace(math.Inf(1))
		} else {
			ac.rig.SetPace(0)
		}
	}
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
	name string
	a    *anim.Animation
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
		style, err := hairstyle.Load(filepath.Join(g.o.hairstyles, c.hair+".json"))
		if err != nil {
			return fmt.Errorf("%s: %w", c.name, err)
		}
		for ri := range style.Regions {
			style.Regions[ri].Melanin = c.melanin
		}
		f, err := figure.New(r, g.a, c.name, figure.Spec{Body: c.body, Skin: c.skin, Garments: paths,
			Style: style, Eyebrows: c.brows, Eyelashes: c.lashes, HairColor: figure.HairColor(c.melanin[0], c.melanin[1])})
		if err != nil {
			return fmt.Errorf("%s: %w", c.name, err)
		}
		ac := &actor{f: f}
		var ms humanrig.Motions
		for _, n := range humanrig.MotionNames {
			pl, err := g.load(f, filepath.Join(g.o.anims, n+anim.Ext))
			if err != nil {
				return fmt.Errorf("%s: %w", c.name, err)
			}
			pl.name = n
			ac.plays = append(ac.plays, pl)
			if err := ms.Set(n, pl.motion); err != nil {
				return err
			}
		}
		body := humanrig.Body{Skeleton: f.Skeleton(), Joints: f.Joints(), Ground: f.Ground()}
		if ac.rig, err = humanrig.New(body, ms, vec3.T{c.x, 0, c.z}, c.heading); err != nil {
			return fmt.Errorf("%s: %w", c.name, err)
		}
		move, focus := vec3.T{c.move[0], 0, c.move[1]}, c.focus
		if p, ok := entry(g.o.move, i, 2); ok {
			move = vec3.T{p[0], 0, p[1]}
		}
		if p, ok := entry(g.o.focus, i, 3); ok {
			focus = vec3.T{p[0], p[1], p[2]}
		}
		if ac.move, err = newTarget(r, c.name+" move", move, true, moveRadius, c.tint); err != nil {
			return err
		}
		light := [4]float32{0.5 + 0.5*c.tint[0], 0.5 + 0.5*c.tint[1], 0.5 + 0.5*c.tint[2], 1}
		if ac.focus, err = newTarget(r, c.name+" focus", focus, false, focusRadius, light); err != nil {
			return err
		}
		g.targets = append(g.targets, ac.move, ac.focus)
		g.actors = append(g.actors, ac)
		log.Printf("%s made in %v", c.name, time.Since(start).Round(time.Millisecond))
	}
	g.setRunning(g.o.run)
	for _, ac := range g.actors {
		ac.rig.SetExertion(g.o.exert)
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
		if pl.motion, err = figure.MotionOf(f.Skeleton(), b); err == nil {
			pl.motion.SetContacts(a.Contacts)
		}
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
			if m, err = figure.MotionOf(f.Skeleton(), b); err == nil {
				m.SetContacts(a.Contacts)
			}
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

// step moves the actor on dt seconds: a solve finished swaps into its
// rig, which steers and poses it, unless it is knocked out, when its
// ragdoll falls driven towards the pose it had.
func (ac *actor) step(dt float64) {
	for _, pl := range ac.plays {
		pl.mu.Lock()
		m := pl.solved
		pl.solved = nil
		pl.mu.Unlock()
		if m == nil {
			continue
		}
		pl.motion = m
		if err := ac.rig.SetMotion(pl.name, m); err != nil {
			log.Print(err)
		}
	}
	if ac.pw == nil {
		ac.rig.MoveTo(ac.move.p)
		ac.rig.Focus(ac.focus.p)
		pose, off := ac.rig.Step(dt)
		ac.drive = ac.f.Posed(pose, off)
		ac.g = ac.drive
	} else {
		ac.pw.Step(dt, ac.drive)
		ac.g = ac.pw.Transforms()
	}
	ac.f.Step(dt, ac.g, ac.rig.Place())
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
	for _, t := range g.targets {
		if err := t.upload(g.r); err != nil {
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
	g.viewW, g.viewH = dc.Size()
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

// input drags the targets; orbits, zooms and moves the camera; knocks
// the figures out; and toggles ray tracing.
func (g *game) input(in *input.State, dt float64) {
	ms, kb := in.Mouse(), in.Keyboard()
	mx, my := ms.Position()
	dx, dy := mx-g.lastX, my-g.lastY
	g.lastX, g.lastY = mx, my
	c := &g.cam
	ray := func() (vec3.T, vec3.T) {
		return c.ray(float64(mx), float64(my), float64(max(g.viewW, 1)), float64(max(g.viewH, 1)))
	}
	if ms.JustPressed(input.MouseButtonLeft) {
		o, d := ray()
		if h, ok := pick(g.targets, o, d); ok {
			g.held = &h
		} else {
			g.dragging = true
		}
	}
	if !ms.Pressed(input.MouseButtonLeft) {
		g.dragging, g.held = false, nil
	}
	if g.held != nil {
		g.held.drag(ray())
	}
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
	if kb.JustPressed(input.KeySpace) {
		g.setRunning(!g.running)
		log.Printf("running: %v", g.running)
	}
	if kb.JustPressed(input.KeyF) {
		g.lockFeet = !g.lockFeet
		for _, ac := range g.actors {
			ac.rig.Tuning.LockFeet = g.lockFeet
		}
		log.Printf("feet held: %v", g.lockFeet)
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
