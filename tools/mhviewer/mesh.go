package main

import (
	"github.com/ahmedtd/gogames/lib/figure"
	"github.com/ahmedtd/gogames/lib/hairstyle"
	"github.com/ahmedtd/gogames/lib/ragdoll"
	"io/fs"
	"log"
	"maps"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// morphResult is one morphed body, ready to upload.
type morphResult struct {
	// skins holds the packed vertices of every skin choice: the base
	// skin, then each replacement skin. eyes is nil without eyes.
	skins [][]byte
	eyes  []byte
	// hair holds the packed hairstyle, eyebrows and eyelashes (nil for
	// none) of hair set hairGen.
	hair    [3][]byte
	hairGen int
	// hairRig simulates the hairstyle, if it is long, on this body
	// (figure.HairRig); it is the same rig while the choice and the
	// body's shape are.
	hairRig *figure.HairRig
	// strands is the grown style of choice strandsGen on this body (nil
	// for none, or strandsErr), the same while the choice and the body's
	// shape are.
	strands    *figure.Strands
	strandsGen int
	strandsErr error
	// garments holds, per skin, the packed garment parts (see
	// wardrobe.pack), of wardrobe version garmentsVersion.
	garments        [][][]byte
	garmentsVersion int
	// posed holds every skin's vertices as drawn, less ground, for
	// picking on the body.
	posed  [][]mh.V3
	height float64
	// centerZ is the middle of the body's front-to-back extent in
	// centerBins slices of its height, bottom to top: the camera pivots
	// there.
	centerZ []float64
	// joints are the rest-pose joint positions, and ground the height
	// subtracted from every vertex: the bones are drawn from these.
	joints []mh.V3
	ground float64
	// rest is the rest-pose body (the base mesh's body vertices), for
	// fitting the ragdoll.
	rest []mh.V3
	// restSkins holds every skin's vertices in the rest pose (not less
	// ground), for cutting guides; restGen counts body shapes.
	restSkins [][]mh.V3
	restGen   int
	targets   int
	err       error
	// seq is the request's number (morpher.request's).
	seq int
	// xf are the bone transforms the body was skinned with (nil: the
	// rest pose).
	xf []mh.Affine
}

// morphRequest is a body to make: modifier values and a pose, or bone
// transforms (from the ragdoll) that replace the pose.
type morphRequest struct {
	vals mh.Values
	pose mh.Pose
	g    []mh.Affine
	seq  int
}

// morpher morphs the body on a worker goroutine so slider drags never
// stall the frame. Only the latest request matters: a new request replaces
// one not yet started.
type morpher struct {
	model *mh.Model
	mods  *mh.Modifiers
	eyes  *mh.Proxy   // or nil
	skins []*mh.Proxy // replacement skins
	wear  *wardrobe   // or nil
	req   chan morphRequest

	mu     sync.Mutex
	latest *morphResult
	hair   hairSet  // the Hair mode's choice, fitted with each body
	grown  grownSet // the Hair (Simulated) mode's, grown on each body

	// preload progress, for the info line.
	loaded, total atomic.Int64
}

func newMorpher(model *mh.Model, mods *mh.Modifiers, eyes *mh.Proxy, skins []*mh.Proxy, wear *wardrobe) *morpher {
	m := &morpher{model: model, mods: mods, eyes: eyes, skins: skins, wear: wear, req: make(chan morphRequest, 1)}
	go m.run()
	return m
}

// request asks for a body; its result carries seq, so the caller can
// tell it from an older request's.
func (m *morpher) request(v mh.Values, pose mh.Pose, g []mh.Affine, seq int) {
	r := morphRequest{vals: make(mh.Values, len(v)), pose: make(mh.Pose, len(pose)), g: slices.Clone(g), seq: seq}
	for k, x := range v {
		r.vals[k] = x
	}
	for k, x := range pose {
		r.pose[k] = x
	}
	for {
		select {
		case m.req <- r:
			return
		default:
			select {
			case <-m.req:
			default:
			}
		}
	}
}

// hairSet is the hair the morpher fits: a hairstyle, eyebrows and
// eyelashes (nil for none), and the choice's generation.
type hairSet struct {
	gen     int
	proxies [3]*mh.Proxy
	topos   [3]*figure.Topology
	// style is the hairstyle, for its rig.
	style *figure.Hair
}

// grownSet is the grown style the morpher grows (docs/hairstyles.md):
// st (nil for none, never changed once set) on skin skin (an index of the
// morph's skins: 0 the base mesh), and the choice's generation.
type grownSet struct {
	st        *hairstyle.Style
	gen, skin int
}

// setGrown changes the grown style, from the next morph.
func (m *morpher) setGrown(g grownSet) {
	m.mu.Lock()
	m.grown = g
	m.mu.Unlock()
}

// setHair changes the hair fitted, from the next morph.
func (m *morpher) setHair(s hairSet) {
	m.mu.Lock()
	m.hair = s
	m.mu.Unlock()
}

// take returns a result finished since the last call, or nil.
func (m *morpher) take() *morphResult {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.latest
	m.latest = nil
	return r
}

func (m *morpher) run() {
	body := figure.BodyTopology(m.model)
	var eyes *figure.Topology
	if m.eyes != nil {
		eyes = figure.ProxyTopology(m.eyes)
	}
	var skinTopos []*figure.Topology
	for _, p := range m.skins {
		skinTopos = append(skinTopos, figure.ProxyTopology(p))
	}
	// The morphed rest body is kept: a pose change only re-skins it.
	var (
		lastW        map[string]float64
		rest, joints []mh.V3
		lo, hi       float64
		centerZ      []float64
		targets      int
		skel         = m.model.Skeleton
		posed        = make([]mh.V3, 0)
		restGen      int // counts body shapes, for the garments' relaxation
		restSkins    [][]mh.V3
		// rig is the hairstyle's rig for the choice and body shape
		// rigKey says.
		rig    *figure.HairRig
		rigKey [2]int
		// strands are the grown style for the choice and body shape
		// strandsKey says.
		strands    *figure.Strands
		strandsErr error
		strandsKey [2]int
	)
	for req := range m.req {
		r := &morphResult{seq: req.seq}
		w := m.mods.Targets(req.vals)
		if rest == nil || !maps.Equal(w, lastW) {
			verts, err := m.model.Morph(w)
			if err != nil {
				r.err = err
				m.mu.Lock()
				m.latest = r
				m.mu.Unlock()
				continue
			}
			rest, lastW = verts, w
			restGen++
			lo, hi = math.Inf(1), math.Inf(-1)
			for _, p := range rest[:m.model.BodyVerts] {
				lo, hi = min(lo, p[1]), max(hi, p[1])
			}
			centerZ = depthCenters(rest[:m.model.BodyVerts], lo, hi)
			joints = skel.JointPositions(rest)
			restSkins = [][]mh.V3{rest[:m.model.BodyVerts]}
			for _, p := range m.skins {
				restSkins = append(restSkins, p.Fit(rest))
			}
			targets = 0
			for _, x := range w {
				if x != 0 {
					targets++
				}
			}
		}
		r.targets, r.height, r.centerZ, r.joints, r.ground = targets, hi-lo, centerZ, joints, lo
		r.rest = rest[:m.model.BodyVerts]
		r.restSkins, r.restGen = restSkins, restGen
		verts := rest
		fit := func(p *mh.Proxy) []mh.V3 { return p.Fit(rest) }
		var xf []mh.Affine // nil: the rest pose
		if req.g != nil || len(req.pose) > 0 {
			g := req.g
			if g == nil {
				g = skel.Solve(joints, req.pose)
			}
			xf = g
			r.xf = g
			posed = slices.Grow(posed[:0], m.model.BodyVerts)[:m.model.BodyVerts]
			skel.Skin(rest, m.model.BodyVerts, g, posed, nil)
			verts = posed
			fit = func(p *mh.Proxy) []mh.V3 { return p.FitPosed(rest, skel, g) }
		}
		// Every skin stands on the rest body's ground, so switching skins
		// or lifting a foot doesn't make the body jump.
		drawn := func(vs []mh.V3) []mh.V3 {
			out := make([]mh.V3, len(vs))
			for i, p := range vs {
				out[i] = mh.V3{p[0], p[1] - lo, p[2]}
			}
			return out
		}
		r.skins = append(r.skins, body.Pack(verts[:m.model.BodyVerts], lo))
		r.posed = append(r.posed, drawn(verts[:m.model.BodyVerts]))
		for i, p := range m.skins {
			vs := fit(p)
			r.skins = append(r.skins, skinTopos[i].Pack(vs, lo))
			r.posed = append(r.posed, drawn(vs))
		}
		if eyes != nil {
			r.eyes = eyes.Pack(fit(m.eyes), lo)
		}
		m.mu.Lock()
		hair, grown := m.hair, m.grown
		m.mu.Unlock()
		r.hairGen = hair.gen
		for i, p := range hair.proxies {
			if p != nil {
				r.hair[i] = hair.topos[i].Pack(fit(p), lo)
			}
		}
		if k := [2]int{hair.gen, restGen}; k != rigKey {
			rig, rigKey = nil, k
			if hair.style != nil {
				rig = m.hairRig(hair.style, rest, joints)
			}
		}
		r.hairRig = rig
		if k := [2]int{grown.gen, restGen}; k != strandsKey {
			strands, strandsErr, strandsKey = nil, nil, k
			if grown.st != nil && grown.skin < len(restSkins) {
				var proxy *mh.Proxy
				if grown.skin > 0 {
					proxy = m.skins[grown.skin-1]
				}
				strands, strandsErr = figure.GrowStrands(m.model, proxy, restSkins[grown.skin], joints, grown.st)
			}
		}
		r.strands, r.strandsGen, r.strandsErr = strands, grown.gen, strandsErr
		if m.wear != nil {
			ver, packed := m.wear.pack(0, rest[:m.model.BodyVerts], restGen, xf, lo)
			r.garments, r.garmentsVersion = append(r.garments, packed), ver
			for i := range m.skins {
				v, packed := m.wear.pack(i+1, restSkins[i+1], restGen, xf, lo)
				if v != ver {
					ver = -1 // changed while packing: stale
				}
				r.garments = append(r.garments, packed)
			}
			r.garmentsVersion = ver
		}
		m.mu.Lock()
		m.latest = r
		m.mu.Unlock()
	}
}

const centerBins = 64

func depthCenters(skin []mh.V3, lo, hi float64) []float64 {
	zlo, zhi := make([]float64, centerBins), make([]float64, centerBins)
	for i := range zlo {
		zlo[i], zhi[i] = math.Inf(1), math.Inf(-1)
	}
	for _, p := range skin {
		b := min(int((p[1]-lo)/(hi-lo)*centerBins), centerBins-1)
		zlo[b], zhi[b] = min(zlo[b], p[2]), max(zhi[b], p[2])
	}
	out := make([]float64, centerBins)
	for i := range out {
		if zlo[i] <= zhi[i] {
			out[i] = (zlo[i] + zhi[i]) / 2
		} else if i > 0 {
			out[i] = out[i-1]
		}
	}
	return out
}

// preload parses every target in the background so the first drag of a
// slider doesn't wait on disk.
func (m *morpher) preload() {
	root := filepath.Join(m.model.DataDir, "targets")
	var rels []string
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".target") {
			rel, _ := filepath.Rel(root, p)
			rels = append(rels, filepath.ToSlash(rel))
		}
		return nil
	})
	m.total.Store(int64(len(rels)))
	for _, rel := range rels {
		m.model.Target(rel) // errors resurface when the target is used
		m.loaded.Add(1)
	}
}

// hairRig rigs a hairstyle on a body (nil: not long), against the body's
// colliders at rest.
func (m *morpher) hairRig(h *figure.Hair, rest, joints []mh.V3) *figure.HairRig {
	sk := m.model.Skeleton
	body := rest[:m.model.BodyVerts]
	rd, err := ragdoll.New(sk, body, joints, sk.Limits(joints), ragdoll.Options{})
	if err != nil {
		log.Printf("hair: %v", err)
		return nil
	}
	xf := make([]mh.Affine, len(sk.Bones))
	for i := range xf {
		xf[i] = mh.Affine{R: mh.Identity3()}
	}
	return figure.NewHairRig(h, rest, joints, sk, figure.BodyColliders(rd, figure.SoftSpheres(m.model, rest), xf))
}
