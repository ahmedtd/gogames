// Package datadir locates the repository's data directory (data/), which
// holds every asset the programs load at runtime: sprites, meshes, fonts,
// animations, garments, and the vendored MakeHuman assets
// (data/third_party/makehuman, in Git LFS).
//
// Programs take the directory as --data-dir (Flag), which defaults to
// data, right for go run from the repository root. Tests, which run in
// their package's directory, find it with Find.
package datadir

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

// Default is the data directory relative to the repository root.
const Default = "data"

// Flag registers --data-dir on fs (flag.CommandLine if nil) and returns
// its value.
func Flag(fs *flag.FlagSet) *string {
	if fs == nil {
		fs = flag.CommandLine
	}
	return fs.String("data-dir", Default, "the asset data directory (the repository's data/)")
}

// Find locates the repository's data directory by walking up from the
// working directory to one holding go.mod and data/.
func Find() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		p := filepath.Join(dir, Default)
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
				return p, nil
			}
		}
		up := filepath.Dir(dir)
		if up == dir {
			return "", fmt.Errorf("no %s directory above the working directory", Default)
		}
		dir = up
	}
}
