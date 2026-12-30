package makehuman

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ahmedtd/vmath/vec3"
)

// assetScale converts MakeHuman asset units (decimeters) to meters.
const assetScale = 0.1

// BodyGroup is the base mesh group holding the skin.
const BodyGroup = "body"

// Base is the hm08 base mesh: every vertex (skin, helper geometry and the
// small cubes that locate skeleton joints) and its quads, by group.
type Base struct {
	Verts []vec3.T
	UVs   [][2]float64
	// Quads hold vertex indices; QuadUVs the matching UV indices.
	Quads   [][4]int32
	QuadUVs [][4]int32
	// QuadGroup is the group index of each quad, into Groups.
	QuadGroup []int16
	Groups    []string
}

// LoadBase reads 3dobjs/base.obj from a MakeHuman data directory.
func LoadBase(dataDir string) (*Base, error) {
	path := filepath.Join(dataDir, "3dobjs", "base.obj")
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b := &Base{}
	group := int16(-1)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	line := 0
	for sc.Scan() {
		line++
		fs := strings.Fields(sc.Text())
		if len(fs) == 0 || strings.HasPrefix(fs[0], "#") {
			continue
		}
		switch fs[0] {
		case "v":
			v, err := parseV3(fs[1:])
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, line, err)
			}
			b.Verts = append(b.Verts, vec3.MulVS(v, assetScale))
		case "vt":
			if len(fs) < 3 {
				return nil, fmt.Errorf("%s:%d: short vt", path, line)
			}
			u, err1 := strconv.ParseFloat(fs[1], 64)
			v, err2 := strconv.ParseFloat(fs[2], 64)
			if err1 != nil || err2 != nil {
				return nil, fmt.Errorf("%s:%d: bad vt", path, line)
			}
			b.UVs = append(b.UVs, [2]float64{u, v})
		case "g":
			name := strings.Join(fs[1:], " ")
			group = -1
			for i, g := range b.Groups {
				if g == name {
					group = int16(i)
				}
			}
			if group < 0 {
				b.Groups = append(b.Groups, name)
				group = int16(len(b.Groups) - 1)
			}
		case "f":
			if len(fs) != 5 {
				return nil, fmt.Errorf("%s:%d: face with %d corners; hm08 is all quads", path, line, len(fs)-1)
			}
			var q, qt [4]int32
			for i := 0; i < 4; i++ {
				parts := strings.Split(fs[1+i], "/")
				vi, err := strconv.Atoi(parts[0])
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, line, err)
				}
				q[i] = int32(vi - 1)
				qt[i] = -1
				if len(parts) > 1 && parts[1] != "" {
					ti, err := strconv.Atoi(parts[1])
					if err != nil {
						return nil, fmt.Errorf("%s:%d: %w", path, line, err)
					}
					qt[i] = int32(ti - 1)
				}
			}
			b.Quads = append(b.Quads, q)
			b.QuadUVs = append(b.QuadUVs, qt)
			b.QuadGroup = append(b.QuadGroup, group)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return b, nil
}

func parseV3(fs []string) (vec3.T, error) {
	var v vec3.T
	if len(fs) < 3 {
		return v, fmt.Errorf("short vector")
	}
	for i := 0; i < 3; i++ {
		x, err := strconv.ParseFloat(fs[i], 64)
		if err != nil {
			return v, err
		}
		v[i] = x
	}
	return v, nil
}

// GroupQuads returns the quads of the named group, and their UV indices.
func (b *Base) GroupQuads(name string) (quads, uvs [][4]int32) {
	gi := int16(-1)
	for i, g := range b.Groups {
		if g == name {
			gi = int16(i)
		}
	}
	for i, q := range b.Quads {
		if b.QuadGroup[i] == gi {
			quads = append(quads, q)
			uvs = append(uvs, b.QuadUVs[i])
		}
	}
	return quads, uvs
}

// BodyVertexCount is the number of leading vertices used by the body group
// (hm08 stores the skin vertices first).
func (b *Base) BodyVertexCount() int {
	n := int32(0)
	quads, _ := b.GroupQuads(BodyGroup)
	for _, q := range quads {
		for _, v := range q {
			n = max(n, v+1)
		}
	}
	return int(n)
}
