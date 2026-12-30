package main

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/vec3"
)

// StandardResult describes standard-female.obj.
type StandardResult struct {
	Subjects []string `json:"subjects"`
	Excluded []string `json:"excluded,omitempty"`
	// Height is the mesh's height (m): the mean of the fits', each of which
	// was scaled to it before averaging. The photos don't fix absolute
	// scale, so treat it as nominal.
	Height float64 `json:"height"`
	// Shape is the mean of each MakeHuman control over the subjects. The
	// mesh itself also carries the mean free-form offsets, so it is not
	// exactly the template at these values.
	Shape map[string]float64 `json:"shape"`
	// ShapeStdDev is the spread of each control across subjects.
	ShapeStdDev map[string]float64 `json:"shape_stddev"`
}

func runAverage(c *common) error {
	m, err := loadModel(c)
	if err != nil {
		return err
	}
	excluded := map[string]bool{}
	for _, s := range strings.Split(c.exclude, ",") {
		if s = strings.TrimSpace(s); s != "" {
			excluded[s] = true
		}
	}
	var want map[string]bool
	if c.subjects != "" {
		want = map[string]bool{}
		for _, s := range strings.Split(c.subjects, ",") {
			want[strings.TrimSpace(s)] = true
		}
	}
	ents, err := os.ReadDir(c.out)
	if err != nil {
		return err
	}
	var res StandardResult
	var meshes [][]vec3.T
	var fits []FitResult
	for _, e := range ents {
		name := e.Name()
		if !e.IsDir() || (want != nil && !want[name]) {
			continue
		}
		verts, err := readOBJVerts(filepath.Join(c.out, name, "rest.obj"))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if excluded[name] {
			res.Excluded = append(res.Excluded, name)
			continue
		}
		data, err := os.ReadFile(filepath.Join(c.out, name, "fit.json"))
		if err != nil {
			return err
		}
		var fr FitResult
		if err := json.Unmarshal(data, &fr); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if len(verts) != m.BodyVerts {
			return fmt.Errorf("%s: %d vertices, want %d", name, len(verts), m.BodyVerts)
		}
		res.Subjects = append(res.Subjects, name)
		meshes = append(meshes, verts)
		fits = append(fits, fr)
	}
	if len(meshes) == 0 {
		return fmt.Errorf("no fits under %s", c.out)
	}
	heights := make([]float64, len(meshes))
	for i, v := range meshes {
		lo, hi := math.Inf(1), math.Inf(-1)
		for _, p := range v {
			lo, hi = min(lo, p[1]), max(hi, p[1])
		}
		heights[i] = hi - lo
		res.Height += heights[i] / float64(len(meshes))
	}
	avg := make([]vec3.T, m.BodyVerts)
	for i, v := range meshes {
		s := res.Height / heights[i]
		for j, p := range v {
			avg[j] = vec3.AddVV(avg[j], vec3.MulVS(p, s/float64(len(meshes))))
		}
		log.Printf("  %-8s height %.3f", res.Subjects[i], heights[i])
	}
	// Make it exactly left-right symmetric.
	topo := newMeshTopo(m)
	sym := make([]vec3.T, len(avg))
	for j := range avg {
		q := avg[topo.mirror[j]]
		q[0] = -q[0]
		sym[j] = vec3.MulVS(vec3.AddVV(avg[j], q), 0.5)
	}
	avg = sym

	res.Shape, res.ShapeStdDev = map[string]float64{}, map[string]float64{}
	for _, p := range femaleShapeSpace() {
		var sum, sum2 float64
		for _, f := range fits {
			v := f.Shape[p.Name]
			sum += v
			sum2 += v * v
		}
		n := float64(len(fits))
		mean := sum / n
		res.Shape[p.Name] = mean
		res.ShapeStdDev[p.Name] = math.Sqrt(max(0, sum2/n-mean*mean))
	}
	sorted := append([]string(nil), res.Subjects...)
	slices.SortFunc(sorted, func(a, b string) int {
		if naturalLess(a, b) {
			return -1
		}
		return 1
	})
	res.Subjects = sorted

	comment := fmt.Sprintf("Standard female mesh derived by tools/derivehuman from %d subjects: %s", len(res.Subjects), strings.Join(res.Subjects, ", "))
	if err := writeOBJ(filepath.Join(c.out, "standard-female.obj"), m, avg, comment); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(c.out, "standard-female.json"), res); err != nil {
		return err
	}
	// Preview: the MakeHuman default female, then the standard mesh.
	def, err := newBody(m, mh.DefaultFemale().Targets())
	if err != nil {
		return err
	}
	full := append([]vec3.T(nil), m.Base.Verts...)
	copy(full, avg)
	std := newBodyFromVerts(m, full, nil)
	scaled := make([]vec3.T, len(def.rest))
	for i, p := range def.rest {
		scaled[i] = vec3.MulVS(p, res.Height/def.height)
	}
	if err := writePNG(filepath.Join(c.out, "standard-female.png"), turnaround(std, [][]vec3.T{scaled, std.rest}, 500)); err != nil {
		return err
	}
	log.Printf("standard female from %d subjects, height %.3f m", len(res.Subjects), res.Height)
	return nil
}
