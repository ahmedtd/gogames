// Package kenneyprototypekit loads models from the Kenney Prototype Kit, in
// kenneyprototypekit/ in the data directory (datadir).
package kenneyprototypekit

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"

	"github.com/ahmedtd/gogames/lib/gltfloader"
	"github.com/ahmedtd/gogames/lib/graphics/renderable3"
)

// Dir is the kit's directory within the data directory dataDir.
func Dir(dataDir string) string { return filepath.Join(dataDir, "kenneyprototypekit") }

// Names returns the names of all models in the kit, suitable for passing to
// Load.  (For example, "crate" or "wall-doorway".)
func Names(dataDir string) ([]string, error) {
	entries, err := os.ReadDir(Dir(dataDir))
	if err != nil {
		return nil, fmt.Errorf("while reading GLB directory: %w", err)
	}
	var names []string
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), ".glb"); ok && !e.IsDir() {
			names = append(names, name)
		}
	}
	return names, nil
}

// Load loads the named model mesh and its diffuse texture from the data
// directory dataDir.  The name is the GLB filename without the extension;
// see Names.
//
// The GLB is Y-up, and is rotated to be Z-up.
func Load(dataDir, name string) (*renderable3.T, error) {
	glbBytes, err := os.ReadFile(filepath.Join(Dir(dataDir), name+".glb"))
	if err != nil {
		return nil, fmt.Errorf("while reading GLB for %q: %w", name, err)
	}

	mesh, err := gltfloader.ParseGLB(glbBytes, true)
	if err != nil {
		return nil, fmt.Errorf("while parsing GLB for %q: %w", name, err)
	}

	textureFile, err := os.Open(filepath.Join(Dir(dataDir), "Textures", "colormap.png"))
	if err != nil {
		return nil, fmt.Errorf("while opening diffuse PNG: %w", err)
	}
	defer textureFile.Close()
	diffuseImage, err := png.Decode(textureFile)
	if err != nil {
		return nil, fmt.Errorf("while parsing diffuse PNG: %w", err)
	}

	renderable := &renderable3.T{
		Vertices:      mesh.Vertices,
		TextureCoords: mesh.TextureCoords,
		Normals:       mesh.Normals,
	}
	renderable.Tris = make([]renderable3.Tri, len(mesh.Tris))
	for i := range mesh.Tris {
		// glTF shares one index across all of a vertex's attributes.
		renderable.Tris[i].VertexIndices = mesh.Tris[i]
		renderable.Tris[i].TextureIndices = mesh.Tris[i]
		renderable.Tris[i].NormalIndices = mesh.Tris[i]
	}

	renderable.Diffuse = &renderable3.UncompressedImage{
		Width:  diffuseImage.Bounds().Max.X,
		Height: diffuseImage.Bounds().Max.Y,
	}
	renderable.Diffuse.Samples = make([]float32, renderable.Diffuse.Height*renderable.Diffuse.Width*4)
	for y := 0; y < renderable.Diffuse.Height; y++ {
		for x := 0; x < renderable.Diffuse.Width; x++ {
			r, g, b, a := diffuseImage.At(x, y).RGBA()
			renderable.Diffuse.Samples[y*renderable.Diffuse.Width*4+x*4+0] = float32(r) / 65535
			renderable.Diffuse.Samples[y*renderable.Diffuse.Width*4+x*4+1] = float32(g) / 65535
			renderable.Diffuse.Samples[y*renderable.Diffuse.Width*4+x*4+2] = float32(b) / 65535
			renderable.Diffuse.Samples[y*renderable.Diffuse.Width*4+x*4+3] = float32(a) / 65535
		}
	}

	return renderable, nil
}
