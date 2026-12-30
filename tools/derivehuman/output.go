package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/vec3"
)

// FitResult is a subject's fit, as written to fit.json.
type FitResult struct {
	Subject string `json:"subject"`
	// Shape is each MakeHuman control's fitted value (see shape.go for
	// ranges and neutral values).
	Shape map[string]float64 `json:"shape"`
	// Height is the fitted rest mesh's height in template units (m); the
	// photos don't fix absolute scale.
	Height float64     `json:"height"`
	Sets   []SetResult `json:"sets"`
}

type SetResult struct {
	Name   string        `json:"name"`
	Height float64       `json:"camera_height"`
	Pitch  float64       `json:"camera_pitch"`
	Pose   Pose          `json:"pose"`
	Frames []FrameResult `json:"frames"`
}

type FrameResult struct {
	Name   string     `json:"name"`
	Active bool       `json:"active"`
	IoU    float64    `json:"iou"`
	Camera Camera     `json:"camera"`
	ArmD   [2]float64 `json:"arm_adjust"`
}

func (ft *fitter) result(subject string) FitResult {
	res := FitResult{Subject: subject, Shape: map[string]float64{}, Height: ft.body.height}
	for k, p := range ft.ps {
		res.Shape[p.Name] = ft.s[k]
	}
	for _, s := range ft.sets {
		sr := SetResult{Name: s.Name, Height: s.Ht, Pitch: s.Pitch, Pose: s.Pose}
		for fi, f := range s.Frames {
			fe := evalFrame(ft.body, f, s.camera(fi), s.framePose(fi), ft.region, evalOpts{})
			sr.Frames = append(sr.Frames, FrameResult{
				Name: f.Name, Active: s.Active[fi], IoU: fe.iou, Camera: s.camera(fi), ArmD: s.ArmD[fi],
			})
		}
		res.Sets = append(res.Sets, sr)
	}
	return res
}

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// writeOverlays writes, per set, the photos with the model's silhouette
// outlined (green for frames in the fit, red for dropped ones).
func (ft *fitter) writeOverlays(dir, stage string) error {
	for _, s := range ft.sets {
		models := make([][]uint8, len(s.Frames))
		ft.parallel(len(s.Frames), func(fi int) {
			fe := evalFrame(ft.body, s.Frames[fi], s.camera(fi), s.framePose(fi), ft.region, evalOpts{keepMask: true})
			models[fi] = fe.mask
		})
		sheet := maskSheet(s.Frames, models, 8)
		// Mark dropped frames with a red bar.
		cw, ch := sheet.Rect.Dx()/min(8, len(s.Frames)), 0
		for _, f := range s.Frames {
			ch = max(ch, f.H)
		}
		for fi, a := range s.Active {
			if a {
				continue
			}
			ox, oy := (fi%8)*cw, (fi/8)*ch
			for y := oy; y < oy+6; y++ {
				for x := ox; x < ox+cw; x++ {
					sheet.SetNRGBA(x, y, color.NRGBA{255, 0, 0, 255})
				}
			}
		}
		if err := writePNG(filepath.Join(dir, fmt.Sprintf("overlay-%s-%s.png", stage, s.Name)), sheet); err != nil {
			return err
		}
	}
	return nil
}

// writeOBJ writes the skin of verts as an OBJ with the template's UVs and
// quads, in meters, +Y up, facing +Z.
func writeOBJ(path string, m *mh.Model, verts []vec3.T, comment string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	w := bufio.NewWriter(f)
	fmt.Fprintf(w, "# %s\n", strings.ReplaceAll(comment, "\n", "\n# "))
	fmt.Fprintf(w, "# Topology and UVs: MakeHuman hm08 base mesh (CC0). Units: meters, +Y up, facing +Z.\n")
	for _, v := range verts[:m.BodyVerts] {
		fmt.Fprintf(w, "v %.6f %.6f %.6f\n", v[0], v[1], v[2])
	}
	for _, uv := range m.Base.UVs {
		fmt.Fprintf(w, "vt %.6f %.6f\n", uv[0], uv[1])
	}
	fmt.Fprintf(w, "g body\n")
	gi := -1
	for i, g := range m.Base.Groups {
		if g == mh.BodyGroup {
			gi = i
		}
	}
	for qi, q := range m.Base.Quads {
		if int(m.Base.QuadGroup[qi]) != gi {
			continue
		}
		t := m.Base.QuadUVs[qi]
		fmt.Fprintf(w, "f %d/%d %d/%d %d/%d %d/%d\n", q[0]+1, t[0]+1, q[1]+1, t[1]+1, q[2]+1, t[2]+1, q[3]+1, t[3]+1)
	}
	if err := w.Flush(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// readOBJVerts reads the vertex positions of an OBJ written by writeOBJ.
func readOBJVerts(path string) ([]vec3.T, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []vec3.T
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) != 4 || fs[0] != "v" {
			continue
		}
		var v vec3.T
		for i := 0; i < 3; i++ {
			if v[i], err = strconv.ParseFloat(fs[i+1], 64); err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}
		}
		out = append(out, v)
	}
	return out, sc.Err()
}
