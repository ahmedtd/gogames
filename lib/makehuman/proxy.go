package makehuman

import (
	"bufio"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ahmedtd/vmath/vec3"
)

// Proxy is a separate mesh fitted to the base mesh, such as the eyes: a
// MakeHuman .mhclo file and the OBJ it names.
//
// Each proxy vertex follows up to three base vertices, usually helper
// geometry that the targets move along with the skin. Its position is the
// weighted sum of those vertices plus an offset, and the offset is scaled
// per axis by how far two reference base vertices have moved apart
// relative to the base mesh.
type Proxy struct {
	Name     string
	Material Material
	// Tags are the file's tags, lowercased: "female" or "male" says
	// which default body the mesh was authored on.
	Tags []string

	// The mesh, as authored on the unmorphed base mesh. Verts are in
	// meters; Fit replaces them for a morphed body.
	Verts   []vec3.T
	UVs     [][2]float64
	Faces   [][]int32 // vertex indices, counter-clockwise
	FaceUVs [][]int32 // matching UV indices

	// Fitting data, one entry per vertex.
	Ref    [][3]int32
	Weight [][3]float64
	Offset []vec3.T // in meters, for the unmorphed base

	// scale holds the reference vertex pairs for each axis; ok is false
	// for an axis without one, which then stays unscaled.
	scale [3]struct {
		a, b int32
		ref  float64 // their distance along the axis in the base mesh, meters
		ok   bool
	}
}

// Material is the part of a MakeHuman .mhmat that the viewer uses.
type Material struct {
	Name string
	// DiffuseTexture is an absolute path, or empty.
	DiffuseTexture string
}

// EyesPath returns the .mhclo path of a vendored eye mesh: "high-poly" or
// "low-poly".
func EyesPath(dataDir, variant string) string {
	return filepath.Join(dataDir, "eyes", variant, variant+".mhclo")
}

// Kinds of vendored proxies besides skins and eyes, by their directory in
// the data: eyebrows and eyelashes.
const (
	Eyebrows  = "eyebrows"
	Eyelashes = "eyelashes"
)

// Proxies lists the vendored proxies of a kind (Eyebrows or Eyelashes),
// by name. ProxyPath gives a name's .mhclo file.
func Proxies(dataDir, kind string) ([]string, error) {
	des, err := os.ReadDir(filepath.Join(dataDir, kind))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var names []string
	for _, de := range des {
		if de.IsDir() {
			if _, err := os.Stat(ProxyPath(dataDir, kind, de.Name())); err == nil {
				names = append(names, de.Name())
			}
		}
	}
	return names, nil
}

// ProxyPath returns the .mhclo file of a vendored proxy of a kind.
func ProxyPath(dataDir, kind, name string) string {
	return filepath.Join(dataDir, kind, name, name+".mhclo")
}

// ProxyMeshes lists the vendored replacement skins (data/proxymeshes),
// by name. ProxyMeshPath gives a name's .proxy file.
func ProxyMeshes(dataDir string) ([]string, error) {
	des, err := os.ReadDir(filepath.Join(dataDir, "proxymeshes"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var names []string
	for _, de := range des {
		if de.IsDir() {
			if _, err := os.Stat(ProxyMeshPath(dataDir, de.Name())); err == nil {
				names = append(names, de.Name())
			}
		}
	}
	return names, nil
}

// ProxyMeshPath returns the .proxy file of a vendored replacement skin.
// A replacement skin is drawn instead of the base mesh's body group.
func ProxyMeshPath(dataDir, name string) string {
	return filepath.Join(dataDir, "proxymeshes", name, name+".proxy")
}

// LoadProxy reads a .mhclo (or replacement-skin .proxy, the same format)
// file and the OBJ and material it names.
func LoadProxy(path string) (*Proxy, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	dir := filepath.Dir(path)
	p := &Proxy{}
	var objFile, matFile string
	inVerts := false
	sc := bufio.NewScanner(f)
	line := 0
	for sc.Scan() {
		line++
		fs := strings.Fields(sc.Text())
		if len(fs) == 0 || strings.HasPrefix(fs[0], "#") {
			continue
		}
		bad := func(err error) error { return fmt.Errorf("%s:%d: %w", path, line, err) }
		if inVerts {
			if _, err := strconv.Atoi(fs[0]); err == nil {
				if err := p.addVert(fs); err != nil {
					return nil, bad(err)
				}
				continue
			}
			// A header line between "verts" and the data (some hair
			// files put their material there) doesn't end it.
			inVerts = len(p.Ref) == 0
		}
		switch fs[0] {
		case "name":
			p.Name = strings.Join(fs[1:], " ")
		case "tag":
			p.Tags = append(p.Tags, strings.ToLower(strings.Join(fs[1:], " ")))
		case "obj_file":
			objFile = strings.Join(fs[1:], " ")
		case "material":
			matFile = strings.Join(fs[1:], " ")
		case "x_scale", "y_scale", "z_scale":
			if len(fs) != 4 {
				return nil, bad(fmt.Errorf("want %s a b distance", fs[0]))
			}
			a, err1 := strconv.Atoi(fs[1])
			b, err2 := strconv.Atoi(fs[2])
			d, err3 := strconv.ParseFloat(fs[3], 64)
			if err1 != nil || err2 != nil || err3 != nil || d <= 0 {
				return nil, bad(fmt.Errorf("bad %s", fs[0]))
			}
			s := &p.scale[fs[0][0]-'x']
			s.a, s.b, s.ref, s.ok = int32(a), int32(b), d*assetScale, true
		case "verts":
			inVerts = true
		case "delete_verts", "weights", "texverts", "texfaces":
			// Not needed for the eyes; refuse rather than misfit.
			return nil, bad(fmt.Errorf("unsupported section %q", fs[0]))
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if objFile == "" {
		return nil, fmt.Errorf("%s: no obj_file", path)
	}
	if err := p.loadOBJ(filepath.Join(dir, objFile)); err != nil {
		return nil, err
	}
	if len(p.Verts) != len(p.Ref) {
		return nil, fmt.Errorf("%s: %d fitted vertices for %d OBJ vertices", path, len(p.Ref), len(p.Verts))
	}
	if matFile != "" {
		if p.Material, err = loadMaterial(filepath.Join(dir, matFile)); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// addVert parses one fitting line: either a single base vertex index, or
// three indices, three weights and an offset.
func (p *Proxy) addVert(fs []string) error {
	switch len(fs) {
	case 1:
		i, _ := strconv.Atoi(fs[0])
		p.Ref = append(p.Ref, [3]int32{int32(i), int32(i), int32(i)})
		p.Weight = append(p.Weight, [3]float64{1, 0, 0})
		p.Offset = append(p.Offset, vec3.T{})
	case 9:
		var r [3]int32
		var w [3]float64
		var o vec3.T
		for k := range 3 {
			i, err := strconv.Atoi(fs[k])
			if err != nil {
				return err
			}
			r[k] = int32(i)
			if w[k], err = strconv.ParseFloat(fs[3+k], 64); err != nil {
				return err
			}
			if o[k], err = strconv.ParseFloat(fs[6+k], 64); err != nil {
				return err
			}
		}
		p.Ref = append(p.Ref, r)
		p.Weight = append(p.Weight, w)
		p.Offset = append(p.Offset, vec3.MulVS(o, assetScale))
	default:
		return fmt.Errorf("fitting line has %d fields, want 1 or 9", len(fs))
	}
	return nil
}

// Fit returns the proxy's vertices for base vertices verts (a morph of
// the whole base mesh, helpers included).
func (p *Proxy) Fit(verts []vec3.T) []vec3.T {
	var s vec3.T
	for k := range 3 {
		s[k] = 1
		if sc := p.scale[k]; sc.ok {
			s[k] = math.Abs(verts[sc.a][k]-verts[sc.b][k]) / sc.ref
		}
	}
	out := make([]vec3.T, len(p.Ref))
	for i, r := range p.Ref {
		w := p.Weight[i]
		v := vec3.AddVV(vec3.AddVV(vec3.MulVS(verts[r[0]], w[0]), vec3.MulVS(verts[r[1]], w[1])), vec3.MulVS(verts[r[2]], w[2]))
		o := p.Offset[i]
		out[i] = vec3.AddVV(v, vec3.T{o[0] * s[0], o[1] * s[1], o[2] * s[2]})
	}
	return out
}

// FitPosed fits the proxy to the rest-pose vertices, then poses it with
// the bone transforms g. Each proxy vertex is skinned with the blend of
// its reference vertices' bone weights, so the fitting offsets turn with
// the bones instead of being measured on a posed mesh.
func (p *Proxy) FitPosed(rest []vec3.T, s *Skeleton, g []Affine) []vec3.T {
	out := p.Fit(rest)
	for i, r := range p.Ref {
		var t Affine
		var sum float64
		for k, v := range r {
			wk := p.Weight[i][k]
			if wk == 0 {
				continue
			}
			for _, in := range s.Weights[v] {
				b, x := g[in.Bone], wk*in.Weight
				for j := range t.R {
					t.R[j] += b.R[j] * x
				}
				t.T = vec3.AddVV(t.T, vec3.MulVS(b.T, x))
				sum += x
			}
		}
		if sum > 1e-9 {
			for j := range t.R {
				t.R[j] /= sum
			}
			t.T = vec3.MulVS(t.T, 1/sum)
			out[i] = t.Apply(out[i])
		}
	}
	return out
}

// Triangles fans the faces into triangles, returning vertex and UV
// indices.
func (p *Proxy) Triangles() (tris, uvTris [][3]int32) {
	for fi, f := range p.Faces {
		fu := p.FaceUVs[fi]
		for k := 1; k+1 < len(f); k++ {
			tris = append(tris, [3]int32{f[0], f[k], f[k+1]})
			uvTris = append(uvTris, [3]int32{fu[0], fu[k], fu[k+1]})
		}
	}
	return tris, uvTris
}

// loadOBJ reads a proxy OBJ: vertices, UVs and polygon faces with UVs.
func (p *Proxy) loadOBJ(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	line := 0
	for sc.Scan() {
		line++
		fs := strings.Fields(sc.Text())
		if len(fs) == 0 {
			continue
		}
		bad := func(err error) error { return fmt.Errorf("%s:%d: %w", path, line, err) }
		switch fs[0] {
		case "v":
			v, err := parseV3(fs[1:])
			if err != nil {
				return bad(err)
			}
			p.Verts = append(p.Verts, vec3.MulVS(v, assetScale))
		case "vt":
			if len(fs) < 3 {
				return bad(fmt.Errorf("short vt"))
			}
			u, err1 := strconv.ParseFloat(fs[1], 64)
			v, err2 := strconv.ParseFloat(fs[2], 64)
			if err1 != nil || err2 != nil {
				return bad(fmt.Errorf("bad vt"))
			}
			p.UVs = append(p.UVs, [2]float64{u, v})
		case "f":
			if len(fs) < 4 {
				return bad(fmt.Errorf("face with %d vertices", len(fs)-1))
			}
			var face, uvs []int32
			for _, c := range fs[1:] {
				parts := strings.Split(c, "/")
				vi, err := strconv.Atoi(parts[0])
				if err != nil || vi < 1 {
					return bad(fmt.Errorf("bad face vertex %q", c))
				}
				ti := vi
				if len(parts) > 1 && parts[1] != "" {
					if ti, err = strconv.Atoi(parts[1]); err != nil || ti < 1 {
						return bad(fmt.Errorf("bad face UV %q", c))
					}
				}
				face = append(face, int32(vi-1))
				uvs = append(uvs, int32(ti-1))
			}
			p.Faces = append(p.Faces, face)
			p.FaceUVs = append(p.FaceUVs, uvs)
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	for fi, f := range p.Faces {
		for k, vi := range f {
			if int(vi) >= len(p.Verts) || int(p.FaceUVs[fi][k]) >= max(len(p.UVs), 1) {
				return fmt.Errorf("%s: face %d indexes past the end", path, fi)
			}
		}
	}
	return nil
}

func loadMaterial(path string) (Material, error) {
	f, err := os.Open(path)
	if err != nil {
		return Material{}, err
	}
	defer f.Close()
	var m Material
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) < 2 || strings.HasPrefix(fs[0], "#") {
			continue
		}
		switch fs[0] {
		case "name":
			m.Name = strings.Join(fs[1:], " ")
		case "diffuseTexture":
			m.DiffuseTexture = filepath.Join(filepath.Dir(path), strings.Join(fs[1:], " "))
		}
	}
	return m, sc.Err()
}
