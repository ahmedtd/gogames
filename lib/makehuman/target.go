package makehuman

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/ahmedtd/vmath/vec3"
)

// Target is a sparse morph target: per-vertex offsets in meters.
type Target struct {
	Index []int32
	Delta []vec3.T
}

// LoadTarget reads a MakeHuman .target file.
func LoadTarget(path string) (*Target, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	t := &Target{}
	sc := bufio.NewScanner(f)
	line := 0
	for sc.Scan() {
		line++
		s := strings.TrimSpace(sc.Text())
		if s == "" || s[0] == '#' {
			continue
		}
		fs := strings.Fields(s)
		if len(fs) < 4 {
			return nil, fmt.Errorf("%s:%d: short line", path, line)
		}
		i, err := strconv.Atoi(fs[0])
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, line, err)
		}
		d, err := parseV3(fs[1:4])
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, line, err)
		}
		t.Index = append(t.Index, int32(i))
		t.Delta = append(t.Delta, vec3.MulVS(d, assetScale))
	}
	return t, sc.Err()
}

// AddTo adds w times the target to verts.
func (t *Target) AddTo(verts []vec3.T, w float64) {
	if w == 0 {
		return
	}
	for k, i := range t.Index {
		if int(i) < len(verts) {
			verts[i] = vec3.AddVV(verts[i], vec3.MulVS(t.Delta[k], w))
		}
	}
}
