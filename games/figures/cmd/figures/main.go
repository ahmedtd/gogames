// Command figures draws a few dressed MakeHuman figures on a floor with
// lib/figure and lib/figurerender, outside the viewer: the start of a
// game engine's figures (docs/figures.md). Each figure moves between
// preset poses and turns about, so its skirt swings.
//
//	go run ./games/figures/cmd/figures [-render auto|ray|raster]
//
// Drag with the left button to orbit, the wheel zooms, and WASD move the
// camera's target over the floor. R toggles ray tracing, where the GPU
// has ray queries. -capture renders a frame offscreen to a PNG, after
// -time seconds of motion, and exits.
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
	"sync"
	"time"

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
	flag.StringVar(&o.render, "render", "auto", "auto (ray traced where the GPU has ray queries), ray, or raster")
	flag.StringVar(&o.capture, "capture", "", "render one frame offscreen to this PNG and exit")
	flag.Float64Var(&o.time, "time", 3, "with -capture: seconds of motion before the frame")
	flag.IntVar(&o.width, "width", 1280, "window or capture width")
	flag.IntVar(&o.height, "height", 800, "window or capture height")
	flag.Parse()
	if err := run(o); err != nil {
		log.Fatal(err)
	}
}

type options struct {
	data, garments, render, capture string
	time                            float64
	width, height                   int
}

// cast are the figures: bodies, outfits, where they stand and the poses
// they move between.
var cast = []struct {
	name     string
	body     mh.Values
	garments []string
	x, z     float64
	heading  float64 // radians about +y; 0 faces +z, the camera
	poses    []string
}{
	{
		name:     "dirndl",
		body:     mh.Values{"macrodetails/Gender": 0},
		garments: []string{"dirndltop", "pleatedskirt"},
		x:        -1.1, z: 0, heading: 0.35,
		poses: []string{"relaxed", "walk", "relaxed", "wave"},
	},
	{
		name: "bodice",
		body: mh.Values{"macrodetails/Gender": 0, "macrodetails/Age": 0.75, "macrodetails-universal/Weight": 0.65,
			"macrodetails/African": 0.8, "macrodetails/Caucasian": 0.1, "macrodetails/Asian": 0.1},
		garments: []string{"lacedbodice", "skirt"},
		x:        0, z: -0.5, heading: 0,
		poses: []string{"relaxed", "guard", "relaxed", "walk"},
	},
	{
		name: "tubetop",
		body: mh.Values{"macrodetails/Gender": 0, "macrodetails/Age": 0.42, "macrodetails-height/Height": 0.35,
			"macrodetails/African": 0.1, "macrodetails/Caucasian": 0.1, "macrodetails/Asian": 0.8},
		garments: []string{"bodypaint", "tubetop", "skirt"},
		x:        1.1, z: 0, heading: -0.35,
		poses: []string{"wave", "relaxed", "walk", "relaxed"},
	},
}

// Pose timing: each pose is held, then blended into the next.
const (
	holdSecs  = 1.4
	blendSecs = 0.9
)

func run(o options) error {
	if o.garments == "" {
		dir, err := garmentsDir()
		if err != nil {
			return err
		}
		o.garments = dir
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

// garmentsDir finds data/garments from the working directory up.
func garmentsDir() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		p := filepath.Join(dir, "data", "garments")
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			return p, nil
		}
		up := filepath.Dir(dir)
		if up == dir {
			return "", fmt.Errorf("no data/garments above the working directory (pass -garments)")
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
}

// actor is a figure and what it does.
type actor struct {
	f       *figure.Figure
	poses   []figure.PoseSpec
	x, z    float64
	heading float64
	phase   float64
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
		ac := &actor{f: f, x: c.x, z: c.z, heading: c.heading, phase: float64(i) * 1.3}
		for _, n := range c.poses {
			p, ok := figure.PoseByName(n)
			if !ok {
				return fmt.Errorf("%s: no pose %q", c.name, n)
			}
			ac.poses = append(ac.poses, p)
		}
		g.actors = append(g.actors, ac)
		log.Printf("%s made in %v", c.name, time.Since(start).Round(time.Millisecond))
	}
	return nil
}

// pose is the actor's pose at time t: held, then blended into the next.
func (ac *actor) pose(t float64) figure.PoseSpec {
	t += ac.phase
	n := len(ac.poses)
	k := int(math.Floor(t / (holdSecs + blendSecs)))
	in := t - float64(k)*(holdSecs+blendSecs)
	a, b := ac.poses[((k%n)+n)%n], ac.poses[((k+1)%n+n)%n]
	if in < holdSecs {
		return a
	}
	f := (in - holdSecs) / blendSecs
	return figure.Blend(a, b, f*f*(3-2*f))
}

// place is where the actor stands at time t: it turns to and fro.
func (ac *actor) place(t float64) mh.Affine {
	h := ac.heading + 0.5*math.Sin(0.7*(t+ac.phase))
	return mh.Affine{R: mh.AxisAngle(mh.V3{0, 1, 0}, h), T: mh.V3{ac.x, 0, ac.z}}
}

// step advances the figures by dt, each on its own goroutine, and
// uploads them.
func (g *game) step(dt float64) error {
	g.t += dt
	start := time.Now()
	errs := make([]error, len(g.actors))
	var wg sync.WaitGroup
	for i, ac := range g.actors {
		wg.Go(func() {
			xf, err := ac.f.Pose(ac.pose(g.t))
			if err != nil {
				errs[i] = err
				return
			}
			ac.f.Step(dt, xf, ac.place(g.t))
		})
	}
	wg.Wait()
	for i, ac := range g.actors {
		if errs[i] != nil {
			return errs[i]
		}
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
	const dt = 1.0 / 60
	for range int(math.Round(g.o.time / dt)) {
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
