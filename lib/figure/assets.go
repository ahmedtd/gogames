// Package figure draws dressed, posed MakeHuman figures with
// lib/figurerender: a body shape, its skin, eyes and outfit, skinned to
// the bone transforms each frame, with the outfit's drapes simulated.
// docs/figures.md describes it.
package figure

import (
	"fmt"
	"image"
	"image/draw"
	_ "image/png" // the eye texture
	"log"
	"os"
	"slices"
	"sync"

	"github.com/ahmedtd/gogames/lib/clothing"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	sk "github.com/ahmedtd/gogames/lib/skin"
)

// AssetOptions choose what LoadAssets loads.
type AssetOptions struct {
	// Skin is the figures' skin mesh where their Spec names none:
	// "base", or a replacement skin's name in data/proxymeshes; "" is
	// clothing.DefaultSkin where present, else base. Garments are
	// authored on clothing.DefaultSkin, but fit any skin on the base
	// mesh's UV layout.
	Skin string
	// Eyes is the eye mesh: high-poly, low-poly, or none; "" is
	// high-poly.
	Eyes string
}

// Assets are what every figure shares: the MakeHuman model, its
// modifiers, the skin meshes and their clothing surfaces, the eyes, and
// the skin's layer maps. They are read-only once loaded, but for the
// skin meshes and garment patterns, which load on first use.
type Assets struct {
	Model *mh.Model
	Mods  *mh.Modifiers
	// SkinName names the default skin mesh (AssetOptions.Skin).
	SkinName string
	// Eyes and EyeTexture are nil without eyes.
	Eyes       *mh.Proxy
	EyeTexture *image.RGBA
	// Layers are nil without the skin's layer maps: the skin is then a
	// flat colour.
	Layers *sk.Layers

	dataDir string
	eyeTopo *Topology

	mu       sync.Mutex
	skins    map[string]*Skin
	hair     map[string]*Hair
	patterns map[string]*clothing.Pattern
}

// Skin is a skin mesh and its clothing surface.
type Skin struct {
	Name string
	// Proxy is the replacement skin, or nil for the base mesh.
	Proxy   *mh.Proxy
	Surface *clothing.Surface
	topo    *Topology
}

// LoadAssets loads the assets from a MakeHuman data directory ("": the
// repository's, mh.FindDataDir).
func LoadAssets(dataDir string, o AssetOptions) (*Assets, error) {
	if dataDir == "" {
		d, err := mh.FindDataDir()
		if err != nil {
			return nil, err
		}
		dataDir = d
	}
	model, err := mh.Load(dataDir)
	if err != nil {
		return nil, fmt.Errorf("loading MakeHuman data from %s: %w (are the Git LFS files fetched?)", dataDir, err)
	}
	a := &Assets{Model: model, dataDir: dataDir, skins: map[string]*Skin{}, hair: map[string]*Hair{}, patterns: map[string]*clothing.Pattern{}}
	if a.Mods, err = mh.LoadModifiers(dataDir); err != nil {
		return nil, err
	}
	a.SkinName = o.Skin
	if a.SkinName == "" {
		names, err := mh.ProxyMeshes(dataDir)
		if err != nil {
			return nil, err
		}
		a.SkinName = "base"
		if slices.Contains(names, clothing.DefaultSkin) {
			a.SkinName = clothing.DefaultSkin
		}
	}
	if _, err := a.Skin(a.SkinName); err != nil {
		return nil, err
	}
	switch o.Eyes {
	case "none":
	case "":
		o.Eyes = "high-poly"
		fallthrough
	default:
		if a.Eyes, err = mh.LoadProxy(mh.EyesPath(dataDir, o.Eyes)); err != nil {
			return nil, fmt.Errorf("eyes: %w", err)
		}
		if a.EyeTexture, err = LoadImage(a.Eyes.Material.DiffuseTexture); err != nil {
			return nil, fmt.Errorf("eye texture: %w", err)
		}
		a.eyeTopo = ProxyTopology(a.Eyes)
	}
	if a.Layers, err = sk.LoadLayers(sk.LayersDir(dataDir)); err != nil {
		log.Printf("no skin layer maps, using a flat skin colour: %v", err)
		a.Layers = nil
	}
	return a, nil
}

// TextureSize is the size of the skin's textures, for
// figurerender.Options.TextureSize.
func (a *Assets) TextureSize() int {
	if a.Layers == nil {
		return solidSize
	}
	return a.Layers.N
}

// solidSize is a flat skin's texture size.
const solidSize = 1024

// Skin is the skin mesh named name ("": the default, SkinName): "base",
// or a replacement skin in data/proxymeshes. It loads once.
func (a *Assets) Skin(name string) (*Skin, error) {
	if name == "" {
		name = a.SkinName
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if s, ok := a.skins[name]; ok {
		return s, nil
	}
	s := &Skin{Name: name}
	var err error
	if name == "base" {
		s.topo = BodyTopology(a.Model)
		s.Surface, err = clothing.BodySurface(a.Model)
	} else {
		if s.Proxy, err = mh.LoadProxy(mh.ProxyMeshPath(a.dataDir, name)); err != nil {
			return nil, fmt.Errorf("skin %s: %w", name, err)
		}
		s.topo = ProxyTopology(s.Proxy)
		s.Surface, err = clothing.ProxySurface(a.Model, s.Proxy)
	}
	if err != nil {
		return nil, fmt.Errorf("skin %s: %w", name, err)
	}
	a.skins[name] = s
	return s, nil
}

// Pattern is the garment file at path, loaded once.
func (a *Assets) Pattern(path string) (*clothing.Pattern, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if p, ok := a.patterns[path]; ok {
		return p, nil
	}
	p, err := clothing.LoadGarment(path)
	if err != nil {
		return nil, err
	}
	a.patterns[path] = p
	return p, nil
}

// LoadImage reads an image file as RGBA.
func LoadImage(path string) (*image.RGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, err
	}
	rgba := image.NewRGBA(image.Rect(0, 0, img.Bounds().Dx(), img.Bounds().Dy()))
	draw.Draw(rgba, rgba.Bounds(), img, img.Bounds().Min, draw.Src)
	return rgba, nil
}
