// Command mhviewer shows the MakeHuman body and lets you drag every
// modifier slider to see what it does.
//
//	go run ./tools/mhviewer [--data-dir data]
//
// Controls: left-drag in the view orbits, right-drag moves the camera up
// and down, the wheel zooms. In the panel, drag a slider to set it,
// right-click to reset it, and use the wheel to scroll. Keys: R resets
// every slider, F and M load the female and male presets, 1 / 3 / 7 show
// the front, side and back, Space toggles turntable rotation, E toggles
// the eyes, K cycles the skin (the base skin, or a replacement skin from
// data/third_party/makehuman/data/proxymeshes), B shows the bones, P cycles
// the preset poses and O returns to the rest pose. With the bones shown,
// drag a bone to pose it (see bones.go). G drops the body as a ragdoll
// from its pose; drag a part to pull it (see ragdoll.go). The breasts and
// buttocks swing after the body's motion; J turns that off and on, and H
// hops in place to set them going (see jiggle.go). -garment wears
// garments (lib/clothing .garment files, such as data/garments); W takes
// them off and puts them on (see garments.go). The panel's modes
// (docs/viewer-ui.md) are BodyParams, Pose, View, Garment, Animate and
// Hair; C toggles the Garment mode, which loads garments and edits them
// on the body's UV map (see garmentmode.go, editor.go and construct.go).
// The Hair mode authors a hairstyle of ours and picks the eyebrows and
// eyelashes and their colour (grownhair.go, hairmode.go); -hairstyle,
// -eyebrows, -eyelashes and -haircolor choose them at the start.
//
// The default skin is the anatomically complete female replacement skin,
// when it is present.
//
// The skin is coloured by lib/skin's spectral model from the layer maps in
// data/third_party/makehuman/data/skinlayers: gender, age and ethnicity come
// from the macro sliders, and the Skin tab adjusts pigments from there.
package main

import (
	"flag"
	"fmt"
	"image"
	"image/color"
	_ "image/png"
	"log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ahmedtd/gogames/lib/biomech"
	"github.com/ahmedtd/gogames/lib/clothing"
	"github.com/ahmedtd/gogames/lib/datadir"
	"github.com/ahmedtd/gogames/lib/figure"
	fr "github.com/ahmedtd/gogames/lib/figurerender"
	"github.com/ahmedtd/gogames/lib/imui"
	"github.com/ahmedtd/gogames/lib/imui/wgpuimui"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	sk "github.com/ahmedtd/gogames/lib/skin"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
	"github.com/gogpu/gogpu"
	"github.com/gogpu/gogpu/gpu/types"
	"github.com/gogpu/gogpu/input"
	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

func main() {
	dataDir := datadir.Flag(nil)
	width := flag.Int("width", 1400, "window width")
	height := flag.Int("height", 900, "window height")
	var o options
	flag.StringVar(&o.set, "set", "", "initial modifier values, as id=value,id=value (ids as in the slider JSON, e.g. macrodetails/Age)")
	flag.StringVar(&o.mode, "mode", "", "initial panel mode: bodyparams, pose, view, garment, animate or hair")
	flag.StringVar(&o.hairstyle, "hairstyle", "", "a hairstyle (docs/hairstyles.md): a name in <data-dir>/hairstyles, such as long, or a file")
	flag.StringVar(&o.eyebrows, "eyebrows", "", "eyebrows to wear: a name in MakeHuman's data/eyebrows")
	flag.StringVar(&o.eyelashes, "eyelashes", "", "eyelashes to wear: a name in MakeHuman's data/eyelashes")
	flag.StringVar(&o.hairColor, "haircolor", "", "the eyebrows' and eyelashes' colour: black, dark brown, brown, red, blonde or grey, or eumelanin,pheomelanin")
	flag.Float64Var(&o.yaw, "yaw", 0, "initial camera yaw in degrees (90 shows the body's left side)")
	flag.Float64Var(&o.pitch, "pitch", 0, "initial camera pitch in degrees, looking down (0: nearly level)")
	flag.BoolVar(&o.male, "male", false, "start from the male preset")
	flag.StringVar(&o.capture, "capture", "", "render one frame to this PNG and exit")
	flag.StringVar(&o.render, "render", "raster", "the 3D view: raster, or ray (traced, where the GPU has ray queries)")
	flag.Float64Var(&o.dist, "dist", 0, "initial camera distance in meters (0: whole body)")
	flag.Float64Var(&o.lookAt, "lookat", 0, "initial camera target height as a fraction of body height (0: middle)")
	flag.StringVar(&o.texture, "texture", "", "debug: a skin colour texture (PNG, MakeHuman UV layout) to draw the skin with")
	flag.StringVar(&o.skin, "skin", "", "skin mesh: base, or a replacement skin's name in data/proxymeshes (default: "+clothing.DefaultSkin+" if present, else base)")
	flag.StringVar(&o.garments, "garment", "", "garments to wear, as comma-separated .garment files, innermost first")
	flag.StringVar(&o.edit, "edit", "", "with -construct: the garment to edit, loaded if it is not worn already (created on first save); default a new untitled one")
	flag.BoolVar(&o.construct, "construct", false, "start in the Garment mode, editing a garment (-edit)")
	flag.StringVar(&o.uvFocus, "uvfocus", "", "construction mode: centre the UV view on u,v at a zoom (e.g. 0.38,0.64,3)")
	flag.BoolVar(&o.panel, "panel", false, "construction mode: open the edited garment's first drape's panel")
	flag.StringVar(&o.eyes, "eyes", "high-poly", "eye mesh: high-poly, low-poly or none")
	flag.Float64Var(&o.uiScale, "uiscale", 0, "panel scale (default: the window's device scale)")
	flag.StringVar(&o.pose, "pose", "rest", "initial preset pose")
	flag.BoolVar(&o.bones, "bones", false, "show the bones")
	flag.Float64Var(&o.ragdoll, "ragdoll", 0, "drop the body as a ragdoll and simulate this many seconds (for -capture)")
	flag.Float64Var(&o.hop, "hop", 0, "hop in place this many seconds, then hold still (for -capture)")
	flag.StringVar(&o.hold, "hold", "", "with -ragdoll: hang the body by its ankles (ankles) or by its wrists (wrists)")
	flag.BoolVar(&o.noJiggle, "nojiggle", false, "start with the soft tissue's swing off")
	flag.StringVar(&o.anim, "anim", "", "start in the Animate mode with this .anim file")
	flag.Float64Var(&o.frame, "frame", 0, "with -anim: the frame to show")
	flag.StringVar(&o.overlays, "overlays", "", "with -anim: overlays to show, of effort, forces and balance, comma-separated")
	flag.Parse()
	if err := run(*dataDir, *width, *height, o); err != nil {
		log.Fatal(err)
	}
}

// presets are baseline values: R and right-click reset to these.
func femalePreset() mh.Values { return mh.Values{"macrodetails/Gender": 0} }
func malePreset() mh.Values   { return mh.Values{"macrodetails/Gender": 1} }

type viewer struct {
	// root is the data directory (datadir), holding the animations,
	// garments and hairstyles and the MakeHuman assets.
	root     string
	model    *mh.Model
	mods     *mh.Modifiers
	morph    *morpher
	panel    *panel
	ui       *imui.Context
	uiR      *wgpuimui.Renderer
	uiList   *imui.DrawList // the frame's UI, from buildUI
	panelW   int            // the panel's width at the UI's scale
	vals     mh.Values
	baseline mh.Values

	// place is the body's offset from where it stands at rest, after
	// the bones (the Animate mode's root position).
	place vec3.T
	anim  animState
	plaus plausState

	eyes  *mh.Proxy
	wear  *wardrobe // worn garments
	con   construction
	posed [][]vec3.T // each skin as last drawn, for picking
	// shownXF are the bone transforms of the body drawn (nil: the rest
	// pose): the morph worker's, a frame or more behind the pose.
	shownXF []mh.Affine
	eyeTex  *image.RGBA
	skinTex *image.RGBA // debug -texture, the first bake, or plain skin
	baker   *baker      // nil without layer maps or with -texture
	// Body paint (paint.go): the painter, nil for a texture that is not
	// square; the skin it paints on, the latest bake; and what it was
	// last asked for.
	painter   *painter
	paintBase *image.RGBA
	paintKey  paintKey
	tone      figure.Tone // last requested
	baking    bool
	pigments  [2]float64 // melanin, hemoglobin of the shown bake
	gpu       *fr.Renderer
	skins     []skin
	skin      int      // index into skins
	eyeMesh   *fr.Mesh // or nil
	cam       orbitCamera
	spin      bool

	// hair is the Hair mode's hairstyle, eyebrows and eyelashes
	// (hairmode.go).
	hair hairState

	bodyHeight float64
	centerZ    []float64
	targets    int
	morphErr   error
	haveMesh   bool
	morphTime  time.Time
	morphDur   time.Duration
	pending    bool
	morphSeq   int // the last morph request's number

	lastX, lastY float32
	dragView     int // 0 none, 1 orbit, 2 pan
	lastFrame    time.Time

	yaw0      float64
	pitch0    float64
	dist0     float64
	lookAt0   float64
	captureTo string
	// rayTraced asks for the ray-traced 3D view (-render ray), until the
	// renderer starts; then the renderer has it.
	rayTraced bool
	uiScale   float64 // 0: follow the window

	devScale float64 // framebuffer pixels per window (pointer) unit
	dt       float64 // since the last frame
	typed    typedText

	// Posing.
	pose          mh.Pose
	poseIdx       int // last preset applied
	pendingPreset int // preset to apply once the joints are known, or -1
	joints        []vec3.T
	limits        mh.Limits // for joints
	useLimits     bool
	ground        float64
	showBones     bool
	// skel is the Pose mode's skeleton tree (posemode.go).
	skel skeletonState
	// gar is each loaded garment's editing state, browse the Load...
	// file browser, loads the garments being loaded (loading of them),
	// regions the pieces' regions cached (garmentmode.go).
	gar     []garmentEntry
	browse  fileBrowser
	loads   chan loadResult
	loading int
	regions map[*clothing.Piece]pieceRegions
	// lastMode is the mode before the Garment mode (for C);
	// bonesForPose is set when the Pose mode showed the bones.
	lastMode     viewMode
	bonesForPose bool
	shown        []int
	limbs        map[string]mh.Limb
	grab         *boneGrab
	selected     int // bone, or -1
	boneMesh     *fr.Mesh
	// The Animate mode's overlays: bones by effort band, the floor's
	// forces, and the balance (within the support, and not).
	effortMeshes [effortBands]*fr.Mesh
	forceMesh    *fr.Mesh
	balanceMesh  [2]*fr.Mesh
	ghostMesh    *fr.Mesh // the key's pose, beside the solved body's
	selMesh      *fr.Mesh
	handleMesh   *fr.Mesh // the hands' and feet's handles

	// The ragdoll (see ragdoll.go); rest is the rest body it is fitted to.
	rest []vec3.T
	rag  *ragdollState
	// jig swings the soft tissue (see jiggle.go).
	jig         jiggleState
	floorMesh   *fr.Mesh
	capsuleMesh *fr.Mesh
	// drapes are the worn garments' drapes (drapes.go); hold is -hold.
	drapes drapeState
	hold   string
	// The guides in 3D (guides3d.go), and what they were built for.
	guideMesh, guideSelMesh *fr.Mesh
	guideKey                guideKey
	// cutMesh draws the painted hair region's cuts (hairpaint.go).
	cutMesh *fr.Mesh
	// restSkins holds every skin in the rest pose of the body shape,
	// counted by restGen, for cutting guides; guideBodyKey is the shape
	// and skin the editor last got.
	restSkins    [][]vec3.T
	restGen      int
	guideBodyKey [2]int
	// ragdollAt, if set, drops the ragdoll and simulates it this many
	// seconds once the body is ready (for -ragdoll captures).
	ragdollAt float64
	// hopAt, if set, hops this many seconds once the body is ready, then
	// holds the frame (for -hop captures).
	hopAt float64
}

type options struct {
	set, mode, capture, eyes, skin, texture, pose   string
	render                                          string
	garments, edit, uvFocus                         string
	yaw, pitch, uiScale, dist, lookAt, ragdoll, hop float64
	male, bones, noJiggle, construct, panel         bool
	hold                                            string
	anim, overlays                                  string
	eyebrows, eyelashes, hairColor, hairstyle       string
	frame                                           float64
}

// run runs the viewer on the assets in the data directory root.
func run(root string, width, height int, o options) error {
	dataDir := mh.DataDir(root)
	model, err := mh.Load(dataDir)
	if err != nil {
		return fmt.Errorf("loading MakeHuman data from %s: %w (are the Git LFS files fetched?)", dataDir, err)
	}
	mods, err := mh.LoadModifiers(dataDir)
	if err != nil {
		return err
	}
	var eyes *mh.Proxy
	var eyeTex *image.RGBA
	if o.eyes != "none" {
		if eyes, err = mh.LoadProxy(mh.EyesPath(dataDir, o.eyes)); err != nil {
			return fmt.Errorf("eyes: %w", err)
		}
		if eyeTex, err = figure.LoadImage(eyes.Material.DiffuseTexture); err != nil {
			return fmt.Errorf("eye texture: %w", err)
		}
	}
	skins := []skin{{name: "base", label: "base mesh"}}
	names, err := mh.ProxyMeshes(dataDir)
	if err != nil {
		return err
	}
	var proxies []*mh.Proxy
	for _, n := range names {
		p, err := mh.LoadProxy(mh.ProxyMeshPath(dataDir, n))
		if err != nil {
			return fmt.Errorf("skin %s: %w", n, err)
		}
		proxies = append(proxies, p)
		skins = append(skins, skin{name: n, label: strings.ReplaceAll(n, "_", " "), proxy: p})
	}
	if o.skin == "" {
		o.skin = "base"
		if slices.Contains(names, clothing.DefaultSkin) {
			o.skin = clothing.DefaultSkin
		}
	}
	skinIdx := slices.IndexFunc(skins, func(s skin) bool { return s.name == o.skin })
	if skinIdx < 0 {
		var all []string
		for _, s := range skins {
			all = append(all, s.name)
		}
		return fmt.Errorf("no skin %q; skins are %q", o.skin, all)
	}
	surfs := make([]*clothing.Surface, len(skins))
	for i, s := range skins {
		if s.proxy == nil {
			surfs[i], err = clothing.BodySurface(model)
		} else {
			surfs[i], err = clothing.ProxySurface(model, s.proxy)
		}
		if err != nil {
			return fmt.Errorf("skin %s: %w", s.name, err)
		}
	}
	var paths []string
	if o.garments != "" {
		paths = strings.Split(o.garments, ",")
	}
	wear, err := loadWardrobe(paths, surfs)
	if err != nil {
		return err
	}
	var layers *sk.Layers
	var extra []mh.Modifier
	if o.texture == "" {
		if layers, err = sk.LoadLayers(sk.LayersDir(dataDir)); err != nil {
			log.Printf("no skin layer maps, using a flat skin colour: %v", err)
			layers = nil
		} else {
			extra = figure.SkinSliders
		}
	}
	v := &viewer{
		root:     root,
		model:    model,
		mods:     mods,
		eyes:     eyes,
		eyeTex:   eyeTex,
		skins:    skins,
		skin:     skinIdx,
		morph:    newMorpher(model, mods, eyes, proxies, wear),
		wear:     wear,
		panel:    newPanel(mods, slices.Concat(extra, []mh.Modifier{biomech.StrengthSlider}, clothingSliders)),
		baseline: femalePreset(),
		cam:      defaultCamera(1.65),

		pose:          mh.Pose{},
		jig:           jiggleState{hop: -1},
		pendingPreset: -1,
		showBones:     o.bones,
		shown:         shownBones(model.Skeleton),
		limbs:         model.Skeleton.Limbs(),
		selected:      -1,
		useLimits:     true,
	}
	if i := slices.IndexFunc(figure.Poses, func(p figure.PoseSpec) bool { return p.Name == o.pose }); i < 0 {
		var all []string
		for _, p := range figure.Poses {
			all = append(all, p.Name)
		}
		return fmt.Errorf("no pose %q; poses are %q", o.pose, all)
	} else if i > 0 {
		v.pendingPreset = i
	}
	if o.male {
		v.baseline = malePreset()
	}
	v.vals = copyValues(v.baseline)
	if v.ui, err = newUI(root); err != nil {
		return err
	}
	v.panel.bodyTop = v.bodyTop
	// The Strength slider shows the lift it makes, for the body's macro.
	extraFormat[biomech.StrengthSlider.ID] = func(x float64) string {
		vals := copyValues(v.vals)
		vals[biomech.StrengthSlider.ID] = x
		return fmt.Sprintf("%.0f kg", biomech.Lift(v.mods, vals))
	}
	v.panel.modeUI[modePose] = v.poseMode
	v.panel.modeUI[modeView] = v.viewMode
	v.panel.modeUI[modeGarment] = v.garmentMode
	v.panel.modeUI[modeAnimate] = v.animateMode
	v.panel.modeUI[modeHair] = v.hairMode
	if v.hair, err = newHairState(dataDir); err != nil {
		return err
	}
	if err := v.hair.parseHair(o.eyebrows, o.eyelashes, o.hairColor); err != nil {
		return err
	}
	if err := v.hair.grown.listGrown(filepath.Join(v.root, hairstyleSubdir)); err != nil {
		return err
	}
	if o.hairstyle != "" {
		if err := v.loadGrown(o.hairstyle); err != nil {
			return err
		}
	}
	v.panel.onMode = v.changeMode
	if err := parseSettings(v.panel, v.vals, o.set); err != nil {
		return err
	}
	if o.mode != "" {
		m, ok := modeByName(o.mode)
		if !ok {
			return fmt.Errorf("no mode %q; modes are %q", o.mode, modeNames)
		}
		v.panel.mode = m
		if (m == modePose || m == modeAnimate) && !o.bones {
			v.showBones = true
		}
	}
	v.yaw0 = o.yaw * math.Pi / 180
	v.pitch0 = o.pitch * math.Pi / 180
	v.dist0, v.lookAt0 = o.dist, o.lookAt
	v.captureTo = o.capture
	switch o.render {
	case "raster":
	case "ray":
		v.rayTraced = true
	default:
		return fmt.Errorf("-render %q: want raster or ray", o.render)
	}
	v.ragdollAt = o.ragdoll
	v.hopAt = o.hop
	switch o.hold {
	case "", "ankles", "wrists":
		v.hold = o.hold
	default:
		return fmt.Errorf("-hold %q: want ankles or wrists", o.hold)
	}
	v.jig.off = o.noJiggle
	if o.anim != "" {
		v.panel.mode = modeAnimate
		v.anim.load, v.anim.frame = o.anim, o.frame
		v.showBones = true
		for _, ov := range strings.Split(o.overlays, ",") {
			switch ov {
			case "":
			case "effort":
				v.plaus.showEffort = true
			case "forces":
				v.plaus.showForces = true
			case "balance":
				v.plaus.showBalance = true
			default:
				return fmt.Errorf("-overlays: no overlay %q; they are effort, forces and balance", ov)
			}
		}
	}
	if o.texture != "" {
		if v.skinTex, err = figure.LoadImage(o.texture); err != nil {
			return fmt.Errorf("texture: %w", err)
		}
	}
	v.uiScale = o.uiScale
	if layers != nil {
		// Bake the first skin now, so the first frame has it.
		v.tone = figure.ToneOf(mods, v.vals)
		v.skinTex = figure.Bake(layers, v.tone)
		v.pigments[0], v.pigments[1] = layers.Pigments(v.tone.Appearance)
		v.baker = newBaker(layers)
	}
	if v.skinTex == nil {
		v.skinTex = figure.SolidSkin(1024, figure.SkinMaterial.Tint)
	}
	if b := v.skinTex.Bounds(); b.Dx() == b.Dy() {
		v.painter = newPainter()
		v.paintBase = v.skinTex
	}
	if o.construct || o.uvFocus != "" || o.panel {
		v.panel.mode = modeGarment
		switch i := slices.Index(v.wear.paths, o.edit); {
		case i >= 0:
			v.editGarment(i)
		case o.edit != "":
			if err := v.addGarmentAt(o.edit); err != nil {
				return err
			}
		default:
			v.newGarment(filepath.Join(v.root, garmentSubdir))
		}
		if v.con.ed == nil {
			return fmt.Errorf("-edit %q: couldn't open it", o.edit)
		}
		if o.uvFocus != "" {
			var u, w, z float64
			if _, err := fmt.Sscanf(o.uvFocus, "%g,%g,%g", &u, &w, &z); err != nil {
				return fmt.Errorf("-uvfocus %q: want u,v,zoom", o.uvFocus)
			}
			v.con.view.focus = &[3]float64{u, w, z}
		}
		if o.panel {
			if err := v.con.ed.openFirstPanel(); err != nil {
				return fmt.Errorf("-panel: %w", err)
			}
			sz := v.con.ed.panel.size
			v.con.view.fitTo = &sz
		}
	}
	v.requestMorph()
	go v.morph.preload()

	if v.captureTo != "" {
		return v.runHeadless(height)
	}
	app := gogpu.NewApp(gogpu.DefaultConfig().
		WithTitle("MakeHuman modifiers").
		WithSize(width, height).
		WithContinuousRender(true).
		WithGraphicsAPI(types.GraphicsAPIVulkan).
		WithRequiredFeatures(gpuFeatures()))
	app.EventSource().OnTextInput(v.typed.add)
	app.OnDraw(func(dc *gogpu.Context) {
		if err := v.frame(app, dc); err != nil {
			log.Printf("frame: %v", err)
		}
	})
	return app.Run()
}

func (v *viewer) requestMorph() {
	if v.morph == nil {
		return // a viewer without a body (tests)
	}
	v.morphSeq++
	v.morph.request(v.vals, v.pose, v.boneTransforms(), v.morphSeq)
	v.morphTime = time.Now()
	v.pending = true
	if v.baker != nil {
		if t := figure.ToneOf(v.mods, v.vals); t != v.tone {
			v.tone = t
			v.baker.request(t)
			v.baking = true
		}
	}
}

// gpuFeatures are the GPU features to make the device with: ray queries,
// for the ray-traced view, where the adapter has them.
func gpuFeatures() gputypes.Features {
	ok, err := fr.RayQueryAvailable()
	if err != nil {
		log.Printf("ray queries: %v", err)
	}
	if !ok {
		return 0
	}
	return gputypes.Features(gputypes.FeatureRayQuery)
}

func (v *viewer) frame(app *gogpu.App, dc *gogpu.Context) error {
	now := time.Now()
	dt := 0.0
	if !v.lastFrame.IsZero() {
		dt = now.Sub(v.lastFrame).Seconds()
	}
	v.lastFrame = now

	if v.gpu == nil {
		device := wgpu.DeviceFromHandle(app.GPUContextProvider().Device())
		queue := wgpu.QueueFromHandle(app.GPUContextProvider().Queue())
		if err := v.initGPU(device, queue, dc.Format()); err != nil {
			return err
		}
	}

	fbW, fbH := dc.FramebufferSize()
	if fbH <= 16 || dc.Width() <= 0 {
		return nil
	}
	// Pointer positions are in window units; the framebuffer may be
	// larger on a high-DPI screen.
	v.devScale = float64(fbW) / float64(dc.Width())
	if ok, err := v.update(fbW, fbH, dt, app.Input()); !ok || err != nil {
		return err
	}
	enc := dc.CommandEncoder()
	if enc == nil {
		return fmt.Errorf("no frame encoder")
	}
	if err := v.drawFrame(enc, dc.SurfaceView(), fbW, fbH); err != nil {
		return err
	}
	dc.MarkPreserveContent()
	return nil
}

// drawFrame draws the 3D view (or clears, before there is a body) and
// the UI over it.
func (v *viewer) drawFrame(enc *wgpu.CommandEncoder, target *wgpu.TextureView, fbW, fbH int) error {
	if err := v.renderUV(enc); err != nil {
		return err
	}
	var clear *gputypes.Color
	if v.haveMesh {
		vp, _, _ := v.layout(fbW, fbH)
		view := v.cam.view()
		if err := v.gpu.Draw(enc, target, fbW, fbH, vp, &view); err != nil {
			return err
		}
	} else {
		clear = &gputypes.Color{R: 0.035, G: 0.04, B: 0.05, A: 1}
	}
	return v.uiR.Render(enc, target, fbW, fbH, v.uiList, v.ui.Font(), clear)
}

// buildUI lays out the frame's UI, with in's pointer (in may be nil):
// the UV view in construction mode, and the panel.
func (v *viewer) buildUI(fbW, fbH int, in *input.State) {
	ui := imui.Input{MouseX: -1, MouseY: -1, Dt: float32(v.dt), Text: v.typed.take()}
	if in != nil {
		ms := in.Mouse()
		x, y := ms.Position()
		s := float32(v.devScale)
		ui.MouseX, ui.MouseY = x*s, y*s
		ui.Down = [3]bool{ms.Pressed(input.MouseButtonLeft), ms.Pressed(input.MouseButtonRight), ms.Pressed(input.MouseButtonMiddle)}
		_, ui.Wheel = ms.Scroll()
		kb := in.Keyboard()
		for k, key := range uiKeys {
			ui.Keys[k] = kb.Pressed(key)
		}
		ui.Keys[imui.KeyEnter] = ui.Keys[imui.KeyEnter] || kb.Pressed(input.KeyNumpadEnter)
	}
	v.ui.NewFrame(ui, float32(fbW), float32(fbH))
	if _, uvX, uvW := v.layout(fbW, fbH); uvW > 0 {
		if _, _, id := v.uvShown(); id != 0 {
			r := imui.Rect{X0: float32(uvX), Y0: 0, X1: float32(uvX + uvW), Y1: float32(fbH)}
			v.ui.DrawList().Image(id, r, 0, 0, r.W(), r.H(), color.RGBA{255, 255, 255, 255})
		}
	}
	if th := v.timelineHeightPx(); th > 0 {
		v.timeline(v.ui, imui.Rect{X0: 0, Y0: float32(fbH - th), X1: float32(fbW - v.panelW), Y1: float32(fbH)})
	}
	pw := float32(v.panelW)
	before := copyValues(v.vals)
	status, keys := v.infoLines()
	if v.panel.draw(v.ui, imui.Rect{X0: float32(fbW) - pw, Y0: 0, X1: float32(fbW), Y1: float32(fbH)}, status, keys, v.vals, v.baseline) &&
		bodyChanged(before, v.vals) {
		v.requestMorph()
	}
	v.uiList = v.ui.EndFrame()
}

// update runs one frame's work short of drawing: input (in may be nil),
// results from the workers, simulation, and the -capture exit. It reports
// false when the framebuffer is too small to use.
func (v *viewer) update(fbW, fbH int, dt float64, in *input.State) (bool, error) {
	scale := v.uiScale
	if scale <= 0 {
		scale = v.devScale
	}
	if err := v.ui.SetScale(float32(scale)); err != nil {
		return false, err
	}
	v.panelW = v.panel.width(v.ui)
	if fbW <= v.panelW+16 {
		return false, nil
	}
	v.gpu.Collect()
	if err := v.compileGarment(); err != nil {
		return false, err
	}
	if err := v.takeLoads(); err != nil {
		return false, err
	}
	v.dt = dt
	if err := v.syncUV(fbW, fbH); err != nil {
		return false, err
	}
	// The UI goes first: it takes the pointer when it is over the panel.
	v.buildUI(fbW, fbH, in)
	if in != nil {
		v.handleInput(in, float32(v.devScale), fbW, fbH, dt)
	}
	v.syncSliders()
	v.syncGrown()
	if err := v.syncHair(); err != nil {
		return false, err
	}

	if r := v.morph.take(); r != nil {
		v.morphErr = r.err
		if r.err == nil {
			for i, b := range r.skins {
				if err := v.gpu.UploadVertices(v.skins[i].mesh, b); err != nil {
					return false, err
				}
			}
			if v.eyeMesh != nil {
				if err := v.gpu.UploadVertices(v.eyeMesh, r.eyes); err != nil {
					return false, err
				}
			}
			if err := v.uploadHair(r); err != nil {
				return false, err
			}
			if err := v.takeGrown(r); err != nil {
				return false, err
			}
			v.posed, v.shownXF = r.posed, r.xf
			for s, packed := range r.garments {
				current, first, err := v.wear.upload(v.gpu, s, r.garmentsVersion, packed)
				if err != nil {
					return false, err
				}
				if !current {
					// Packed before the garments changed: a newer
					// morph is on its way (compileGarment asked).
					break
				}
				if first && s == v.skin {
					v.setSkin(v.skin)
				}
			}
			if !v.haveMesh {
				v.cam = defaultCamera(r.height)
				v.cam.yaw = v.yaw0
				if v.pitch0 != 0 {
					v.cam.pitch = v.pitch0
				}
				if v.dist0 > 0 {
					v.cam.dist = v.dist0
				}
				if v.lookAt0 > 0 {
					v.cam.targetY = v.lookAt0 * r.height
				}
			}
			v.haveMesh = true
			v.bodyHeight, v.targets = r.height, r.targets
			v.centerZ = r.centerZ
			v.joints, v.ground, v.rest = r.joints, r.ground, r.rest
			v.restSkins, v.restGen = r.restSkins, r.restGen
			v.limits = v.model.Skeleton.Limits(r.joints)
			if err := v.drapeBody(); err != nil {
				return false, err
			}
		}
		// Pending until the latest request's body is in: one between
		// (a ragdoll simulated ahead asks for each of its steps) is drawn
		// meanwhile, but isn't the body the drapes and hair are on.
		v.pending = r.seq != v.morphSeq
		v.morphDur = time.Since(v.morphTime)
		if v.pendingPreset >= 0 && v.joints != nil {
			v.applyPreset(v.pendingPreset) // re-skins: pending again
		}
	}
	if v.baker != nil {
		if img, t := v.baker.take(); img != nil {
			v.paintBase = img // the painter uploads it
			v.pigments[0], v.pigments[1] = v.baker.layers.Pigments(t.Appearance)
			v.baking = t != v.tone
		}
	}
	if v.ragdollAt > 0 && v.joints != nil && v.pendingPreset < 0 && !v.pending && v.drapesReady() {
		if err := v.startRagdoll(); err != nil {
			return false, err
		}
		v.simulateRagdoll(v.ragdollAt)
		v.ragdollAt = 0
	}
	if v.hopAt > 0 && v.joints != nil && v.pendingPreset < 0 && !v.pending && v.drapesReady() {
		v.simulateHop(v.hopAt)
		v.hopAt = 0
	}
	v.requestPaint()
	if err := v.takePaint(); err != nil {
		return false, err
	}
	v.stepAnim(dt, in != nil && anyButton(in.Mouse()))
	v.stepPlaus()
	v.stepRagdoll(dt)
	v.stepJiggle(dt)
	if err := v.syncDrapes(); err != nil {
		return false, err
	}
	v.stepDrapes(dt)
	if err := v.updateDrapes(); err != nil {
		return false, err
	}
	if err := v.updateGrown(); err != nil {
		return false, err
	}
	v.updatePivot()
	v.syncGuideBody()
	if err := v.updateGuides(); err != nil {
		return false, err
	}
	if err := v.updateCuts(); err != nil {
		return false, err
	}
	if err := v.updateBones(); err != nil {
		return false, err
	}
	if v.captureTo != "" && v.haveMesh && !v.pending && v.drapesReady() && !v.baking && (v.painter == nil || !v.painter.pending()) && v.pendingPreset < 0 && v.ragdollAt == 0 && v.hopAt == 0 && v.loading == 0 && v.plausReady() &&
		(v.con.ed == nil || (!v.con.compiling && !v.con.ed.changed && v.con.slot >= 0)) {
		if err := v.saveCapture(fbW, fbH); err != nil {
			log.Fatal(err)
		}
		log.Printf("wrote %s", v.captureTo)
		os.Exit(0)
	}
	return true, nil
}

// infoLines are the panel's status lines and the mode's key help.
func (v *viewer) infoLines() (status, keys []string) {
	if v.panel.mode == modeGarment && v.con.ed != nil {
		// The tool's help is in the mode; the keys under Keys.
		e := v.con.ed
		st := []string{v.con.status}
		if e.msg != "" {
			st = append(st, e.msg)
		}
		return st, e.keyHelp(v.con.status)
	}
	st := fmt.Sprintf("%d targets active, morph %.0f ms", v.targets, v.morphDur.Seconds()*1000)
	if v.pending {
		st = "morphing..."
	}
	if v.morphErr != nil {
		st = "error: " + v.morphErr.Error()
	}
	if l, t := v.morph.loaded.Load(), v.morph.total.Load(); t > 0 && l < t {
		st += fmt.Sprintf(", loading %d/%d", l, t)
	}
	preset := "female"
	if v.baseline["macrodetails/Gender"] == 1 {
		preset = "male"
	}
	status = []string{
		fmt.Sprintf("Height %.1f cm  %s preset  UI x%.2g", 100*v.bodyHeight, preset, v.ui.Scale()),
		st,
		v.poseLine(),
	}
	keys = []string{
		"View:",
		"  L-drag orbit  R-drag up/down  wheel zoom",
		"  1/3/7 front, side and back  Space turntable  E eyes",
		"Body:",
		"  R reset sliders  F/M female or male preset  K next skin",
		"Pose:",
		"  B bones  P next pose  O rest pose  L joint limits",
		"  J soft tissue " + onOff(!v.jig.off) + "  H hop  G ragdoll",
		"  Drag a bone to turn it (Shift twists); a handle at a wrist or ankle",
		"  to move the hand or foot (Shift keeps its angle); R-click resets",
		"Garments:",
		"  W garments on and off  C the Garment mode",
		v.skinLine(),
	}
	if w := v.wear; len(w.patterns) > 0 {
		keys = append(keys, fmt.Sprintf("garments %s: %s (%d skin tris hidden)",
			onOff(w.worn), strings.Join(w.names(), ", "), w.coveredCount(v.skin)))
	}
	return status, keys
}

func (v *viewer) poseLine() string {
	if v.rag != nil {
		if i := slices.Index(holdModes, v.hold); i > 0 {
			return "ragdoll, held " + holdNames[i] + ": drag a part to pull it, G to stand up"
		}
		return "ragdoll: drag a part to pull it, G to stand up"
	}
	s := "pose: " + figure.Poses[v.poseIdx].Name
	if !v.useLimits {
		s += " (no limits)"
	}
	if v.selected >= 0 {
		s += ", bone " + v.model.Skeleton.Bones[v.selected].Name
		if l := v.limits; l != nil && l[v.selected].Kind != mh.NoLimit {
			r, ok := v.pose[v.selected]
			if !ok {
				r = mat33.Identity()
			}
			a, b, t := l[v.selected].Angles(r)
			if l[v.selected].Kind == mh.Hinge {
				s += fmt.Sprintf(" %.0f", a*180/math.Pi)
			} else {
				s += fmt.Sprintf(" %.0f %.0f %.0f", a*180/math.Pi, b*180/math.Pi, t*180/math.Pi)
			}
		}
	}
	return s
}

// applyPreset switches to preset pose i, or waits for the joints.
func (v *viewer) applyPreset(i int) {
	if v.joints == nil {
		v.pendingPreset = i
		return
	}
	v.pendingPreset = -1
	p, err := figure.BuildPose(v.model.Skeleton, v.limits, figure.Poses[i])
	if err != nil {
		log.Print(err)
		return
	}
	v.poseIdx = i
	if v.jig.sim != nil {
		v.jig.sim.Reset() // a jump, not a motion
	}
	v.setPose(p)
}

func (v *viewer) skinLine() string {
	s := "skin: " + v.skins[v.skin].label
	if v.baker != nil {
		s += fmt.Sprintf(", melanin %.3f blood %.3f", v.pigments[0], v.pigments[1])
	}
	return s
}

func (v *viewer) handleInput(in *input.State, scale float32, fbW, fbH int, dt float64) {
	ms, kb := in.Mouse(), in.Keyboard()
	if v.ui.WantKeyboard() {
		kb = &input.KeyboardState{} // a text field has the keys
	}
	mx, my := ms.Position()
	mx, my = mx*scale, my*scale
	dx, dy := mx-v.lastX, my-v.lastY
	v.lastX, v.lastY = mx, my
	_, wheel := ms.Scroll()
	// The UI has the pointer over the panel, and while it drags a slider
	// (wherever the pointer goes).
	inPanel := v.ui.WantMouse()
	vp, uvX, uvW := v.layout(fbW, fbH)
	painting := v.hairPaneOn()
	constructing := uvW > 0 && !painting
	edTook := false
	if uvW > 0 && !inPanel && v.dragView == 0 {
		if painting {
			edTook = v.handleHairInput(ms, kb, mx, my, wheel, vp, uvX, uvW)
		} else {
			edTook = v.handleConstructInput(ms, kb, mx, my, wheel, vp, uvX, uvW)
		}
	}
	inUV := uvW > 0 && int(mx) >= uvX && int(mx) < uvX+uvW

	posing := edTook
	if posing || inUV {
		// The editor has the pointer.
	} else if v.rag != nil {
		if (!inPanel && v.dragView == 0) || v.rag.grab != nil {
			posing = v.handleRagdollInput(ms, float64(mx), float64(my), vp)
		}
	} else if (v.showBones && !inPanel && v.dragView == 0) || v.grab != nil {
		posing = v.handlePoseInput(ms, kb, float64(mx), float64(my), vp)
	}
	if !inPanel && !inUV && !posing {
		if ms.JustPressed(input.MouseButtonLeft) {
			v.dragView = 1
		} else if ms.JustPressed(input.MouseButtonRight) || ms.JustPressed(input.MouseButtonMiddle) {
			v.dragView = 2
		}
		if wheel != 0 {
			v.cam.dist = min(max(v.cam.dist*math.Pow(0.9, float64(wheel)), 0.4), 12)
		}
	}
	switch {
	case v.dragView == 1 && ms.Pressed(input.MouseButtonLeft):
		v.cam.yaw -= float64(dx) * 0.008
		v.cam.pitch = min(max(v.cam.pitch+float64(dy)*0.006, -1.4), 1.4)
	case v.dragView == 2 && (ms.Pressed(input.MouseButtonRight) || ms.Pressed(input.MouseButtonMiddle)):
		v.cam.targetY = min(max(v.cam.targetY+float64(dy)*0.002*v.cam.dist, 0), 2.5)
	default:
		v.dragView = 0
	}
	if v.spin {
		v.cam.yaw += 0.6 * dt
	}

	if painting && v.hairKeys(kb) {
		return
	}
	if constructing && !slices.ContainsFunc(constructKeys, kb.JustPressed) {
		v.editorKeys(kb)
		return
	}
	if constructing && kb.Modifier(input.ModControl) {
		return
	}
	if v.animating() && v.animKeys(kb) {
		return
	}
	switch {
	case kb.JustPressed(input.KeyC):
		v.toggleGarmentMode()
	case kb.JustPressed(input.KeyR):
		v.resetSliders()
	case kb.JustPressed(input.KeyF):
		v.usePreset(false)
	case kb.JustPressed(input.KeyM):
		v.usePreset(true)
	case kb.JustPressed(input.Key1):
		v.viewFrom(0)
	case kb.JustPressed(input.Key3):
		v.viewFrom(1)
	case kb.JustPressed(input.Key7):
		v.viewFrom(2)
	case kb.JustPressed(input.KeySpace):
		v.spin = !v.spin
	case kb.JustPressed(input.KeyK):
		v.setSkin((v.skin + 1) % len(v.skins))
	case kb.JustPressed(input.KeyB):
		v.setShowBones(!v.showBones)
	case kb.JustPressed(input.KeyJ):
		v.toggleJiggle()
	case kb.JustPressed(input.KeyH):
		if v.rag == nil {
			v.toggleHop()
		}
	case kb.JustPressed(input.KeyP):
		v.choosePose((v.poseIdx + 1) % len(figure.Poses))
	case kb.JustPressed(input.KeyO):
		v.choosePose(0)
	case kb.JustPressed(input.KeyG):
		v.toggleRagdoll()
	case kb.JustPressed(input.KeyL):
		v.setLimits(!v.useLimits)
	case kb.JustPressed(input.KeyW):
		v.setWorn(!v.wear.worn)
	case kb.JustPressed(input.KeyE):
		if v.eyeMesh != nil {
			v.eyeMesh.Visible = !v.eyeMesh.Visible
		}
	}
}

// updatePivot moves the orbit pivot to the middle of the body's depth at
// the camera's target height, so close-ups of the face orbit the head
// rather than the spine.
func (v *viewer) updatePivot() {
	if v.rag != nil {
		// Follow the fallen body.
		p := v.rag.rd.Part("pelvis").Body.Pos
		v.cam.targetX, v.cam.targetZ = p[0], p[2]
		return
	}
	v.cam.targetX = 0
	if len(v.centerZ) == 0 || v.bodyHeight <= 0 {
		return
	}
	t := v.cam.targetY/v.bodyHeight*centerBins - 0.5
	i := int(math.Floor(t))
	f := t - float64(i)
	at := func(i int) float64 { return v.centerZ[min(max(i, 0), centerBins-1)] }
	v.cam.targetZ = at(i)*(1-f) + at(i+1)*f
}

// Materials. Tints are linear; the eye texture is sRGB.
var (
	// Bones are drawn through the body.
	boneMaterial         = fr.Material{Tint: [4]float32{0.45, 0.62, 0.85, 1}, Wrap: 0.6, Spec: 0.2, Shininess: 20}
	selectedBoneMaterial = fr.Material{Tint: [4]float32{1.0, 0.55, 0.15, 1}, Wrap: 0.6, Spec: 0.2, Shininess: 20}
	handleMaterial       = fr.Material{Tint: [4]float32{0.3, 0.9, 0.85, 1}, Wrap: 0.6, Spec: 0.2, Shininess: 20}
)

func (v *viewer) initGPU(device *wgpu.Device, queue *wgpu.Queue, format gputypes.TextureFormat) error {
	// The texture arrays' layers are the skin's size (a -texture of
	// another size is drawn at it); the eyes and the floor are scaled.
	r, err := fr.New(device, queue, format, fr.Options{TextureSize: max(v.skinTex.Bounds().Dx(), v.skinTex.Bounds().Dy())})
	if err != nil {
		return err
	}
	if err := r.SetRayTraced(v.rayTraced); err != nil {
		return fmt.Errorf("-render ray: %w", err)
	}
	if v.uiR, err = wgpuimui.New(device, queue, format); err != nil {
		return err
	}
	for i := range v.skins {
		s := &v.skins[i]
		t := figure.BodyTopology(v.model)
		if s.proxy != nil {
			t = figure.ProxyTopology(s.proxy)
		}
		mat := figure.SkinMaterial
		mat.Texture, mat.Tint = v.skinTex, [4]float32{1, 1, 1, 1}
		if v.painter != nil {
			mat.Surface = image.NewRGBA(v.skinTex.Bounds())
		}
		if s.mesh, err = r.AddMesh("skin "+s.name, len(t.Src), t.Indices, mat); err != nil {
			return err
		}
		s.topo = t
	}
	if err := v.wear.syncMeshes(r); err != nil {
		return err
	}
	if v.eyes != nil {
		t := figure.ProxyTopology(v.eyes)
		mat := figure.EyeMaterial
		mat.Texture = v.eyeTex
		if v.eyeMesh, err = r.AddMesh("eyes", len(t.Src), t.Indices, mat); err != nil {
			return err
		}
	}
	n := len(v.shown) * octahedronVerts
	idx := make([]uint32, n)
	for i := range idx {
		idx[i] = uint32(i)
	}
	if v.boneMesh, err = r.AddMesh("bones", n, idx, boneMaterial); err != nil {
		return err
	}
	if v.selMesh, err = r.AddMesh("selected bone", octahedronVerts, idx[:octahedronVerts], selectedBoneMaterial); err != nil {
		return err
	}
	if v.handleMesh, err = r.AddMesh("limb handles", octahedronVerts*len(v.limbs), idx[:octahedronVerts*len(v.limbs)], handleMaterial); err != nil {
		return err
	}
	v.boneMesh.Overlay, v.selMesh.Overlay, v.handleMesh.Overlay = true, true, true
	if err := v.initPlausMeshes(r, idx); err != nil {
		return err
	}
	cidx := make([]uint32, 16*capsuleVerts)
	for i := range cidx {
		cidx[i] = uint32(i)
	}
	if v.capsuleMesh, err = r.AddMesh("ragdoll", len(cidx), cidx, boneMaterial); err != nil {
		return err
	}
	v.capsuleMesh.Overlay, v.capsuleMesh.Visible = true, false
	gidx := make([]uint32, guideCap)
	for i := range gidx {
		gidx[i] = uint32(i)
	}
	if v.guideMesh, err = r.AddMesh("guides", guideCap, gidx, guideMaterial); err != nil {
		return err
	}
	if v.guideSelMesh, err = r.AddMesh("selected guides", guideCap, gidx, guideSelMaterial); err != nil {
		return err
	}
	v.guideMesh.Visible, v.guideSelMesh.Visible = false, false
	if v.cutMesh, err = r.AddMesh("hair cuts", cutCap, gidx[:cutCap], cutMaterial); err != nil {
		return err
	}
	v.cutMesh.Visible = false
	fv, fi := floorVertices()
	if v.floorMesh, err = r.AddMesh("floor", 4, fi, fr.Material{Tint: [4]float32{1, 1, 1, 1}, Wrap: 0.1, Texture: floorTexture()}); err != nil {
		return err
	}
	if err := r.UploadVertices(v.floorMesh, fv); err != nil {
		return err
	}
	v.floorMesh.Visible = false
	v.gpu = r
	if err := v.updateBones(); err != nil {
		return err
	}
	v.setSkin(v.skin)
	return nil
}

// skin is one choice of body surface: the base mesh's skin, or a
// replacement skin fitted to it.
type skin struct {
	name, label string
	proxy       *mh.Proxy // nil for the base skin
	mesh        *fr.Mesh
	topo        *figure.Topology
}

func (v *viewer) setSkin(i int) {
	if v.skin != i {
		v.regrow() // grown on the skin
	}
	v.skin = i
	for j := range v.skins {
		if m := v.skins[j].mesh; m != nil {
			m.Visible = j == i
		}
	}
	if err := v.wear.show(v.gpu, i, v.skins[i].mesh, v.skins[i].topo); err != nil {
		log.Printf("garments: %v", err)
	}
	if v.con.ed != nil && v.con.ed.surf != v.wear.surfaces[i] {
		v.constructSkin()
	}
}

// bodyChanged reports whether a value other than a clothing setting
// differs between a and b.
func bodyChanged(a, b mh.Values) bool {
	for k, x := range b {
		if y, ok := a[k]; (!ok || x != y) && !isClothingSlider(k) && k != biomech.StrengthSlider.ID {
			return true
		}
	}
	for k := range a {
		if _, ok := b[k]; !ok && !isClothingSlider(k) && k != biomech.StrengthSlider.ID {
			return true
		}
	}
	return false
}

func copyValues(v mh.Values) mh.Values {
	out := make(mh.Values, len(v))
	for k, x := range v {
		out[k] = x
	}
	return out
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}
