package main

import (
	"fmt"
	"log"
	"path/filepath"
	"time"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/vec3"
)

func runFit(c *common) error {
	m, err := loadModel(c)
	if err != nil {
		return err
	}
	subjects, err := listSubjects(c.photos, c.subjects)
	if err != nil {
		return err
	}
	if len(subjects) == 0 {
		return fmt.Errorf("no photo sets under %s match %q", c.photos, c.subjects)
	}
	for _, s := range subjects {
		if err := fitSubject(c, m, s); err != nil {
			return fmt.Errorf("%s: %w", s.Name, err)
		}
	}
	return nil
}

func fitSubject(c *common, m *mh.Model, subj Subject) error {
	start := time.Now()
	dir := filepath.Join(c.out, subj.Name)
	ft := &fitter{m: m, ps: femaleShapeSpace(), region: regionWeights(m), workers: c.workers}
	ft.s = neutralShape(ft.ps)
	if err := ft.rebuild(); err != nil {
		return err
	}
	for _, name := range subj.Sets {
		frames, err := loadFrames(filepath.Join(c.photos, name), filepath.Join(c.out, "cache", name), c.res, nil)
		if err != nil {
			return err
		}
		s := &setFit{Name: name, Frames: frames, Ht: 1.0,
			Cams: make([]Camera, len(frames)), ArmD: make([][2]float64, len(frames)), Active: make([]bool, len(frames))}
		for i := range s.Active {
			s.Active[i] = true
		}
		ft.sets = append(ft.sets, s)
	}
	log.Printf("%s: %d sets", subj.Name, len(ft.sets))

	// Stage 1: yaw per frame and the set's arm pose, on the neutral body.
	for si, s := range ft.sets {
		ft.searchYaw(s)
		if err := ft.resolveSymmetry(si); err != nil {
			return err
		}
	}
	ft.report("yaw search")
	if err := ft.writeOverlays(dir, "0-init"); err != nil {
		return err
	}

	// Stage 2: cameras and pose, then everything including the MakeHuman
	// shape controls, annealing the robust loss from coarse to fine. The
	// yaws are searched again once the body fits roughly: the front/back
	// ambiguity is easier to settle with a better body.
	all := freeSet{camera: true, pose: true, armD: true, shape: true}
	robustC = 40
	if err := ft.lm(freeSet{camera: true}, 10, false, "cameras"); err != nil {
		return err
	}
	if err := ft.lm(freeSet{camera: true, pose: true}, 10, false, "cameras+pose"); err != nil {
		return err
	}
	if err := ft.lm(all, 15, true, "all"); err != nil {
		return err
	}
	ft.report("coarse")
	for _, s := range ft.sets {
		ft.searchYawAgain(s)
	}
	for _, c := range []float64{40, 20, 10} {
		robustC = c
		if err := ft.lm(all, 15, true, fmt.Sprintf("all c=%.0f", c)); err != nil {
			return err
		}
	}
	ft.dropOutliers()
	if err := ft.lm(all, 15, true, "all"); err != nil {
		return err
	}
	ft.report("shape controls")
	log.Printf("  shape:%s", ft.shapeString())
	if err := ft.writeOverlays(dir, "1-shape"); err != nil {
		return err
	}
	if err := writeOBJ(filepath.Join(dir, "rest-controls.obj"), m, ft.body.rest, "derivehuman fit of "+subj.Name+", MakeHuman controls only"); err != nil {
		return err
	}
	controlsOnly := ft.body

	// Stage 3: free-form offsets for what the controls can't express.
	robustC = 10
	if err := ft.refine(refineOpts{iters: c.refine, smooth: c.smooth}); err != nil {
		return err
	}
	ft.report("free-form")
	if err := ft.writeOverlays(dir, "2-refined"); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(dir, "fit.json"), ft.result(subj.Name)); err != nil {
		return err
	}
	if err := writeOBJ(filepath.Join(dir, "rest.obj"), m, ft.body.rest, "derivehuman fit of "+subj.Name); err != nil {
		return err
	}
	img := turnaround(ft.body, [][]vec3.T{controlsOnly.rest, ft.body.rest}, 500)
	if err := writePNG(filepath.Join(dir, "turnaround.png"), img); err != nil {
		return err
	}
	log.Printf("%s done in %v", subj.Name, time.Since(start).Round(time.Second))
	return nil
}
