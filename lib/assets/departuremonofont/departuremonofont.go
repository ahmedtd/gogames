// Package departuremonofont loads the Departure Mono font, from
// departuremonofont/ in the data directory (datadir).
package departuremonofont

import (
	"fmt"
	"os"
	"path/filepath"
)

// Path is the font file's path within the data directory dataDir.
func Path(dataDir string) string {
	return filepath.Join(dataDir, "departuremonofont", "DepartureMono-Regular.otf")
}

// LoadOTF reads the font's OpenType bytes.
func LoadOTF(dataDir string) ([]byte, error) {
	b, err := os.ReadFile(Path(dataDir))
	if err != nil {
		return nil, fmt.Errorf("while reading Departure Mono font: %w", err)
	}
	return b, nil
}
