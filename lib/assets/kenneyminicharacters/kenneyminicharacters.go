// Package kenneyminicharacters locates the Kenney Mini Characters kit, in
// kenneyminicharacters/ in the data directory (datadir).
package kenneyminicharacters

import "path/filepath"

// Dir is the kit's directory within the data directory dataDir.
func Dir(dataDir string) string { return filepath.Join(dataDir, "kenneyminicharacters") }

// CharacterFemaleAPath is the path of the character-female-a model (GLB).
func CharacterFemaleAPath(dataDir string) string {
	return filepath.Join(Dir(dataDir), "character-female-a.glb")
}

// TexturePath is the path of the kit's shared colour map (PNG).
func TexturePath(dataDir string) string {
	return filepath.Join(Dir(dataDir), "Textures", "colormap.png")
}
