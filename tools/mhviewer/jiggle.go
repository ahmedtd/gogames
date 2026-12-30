package main

// Soft tissue: the breasts and buttocks swing after the body's motion
// (see lib/jiggle), on top of the pose or the ragdoll. J turns it off and
// on. H makes the body hop in place, to set it swinging.

import (
	"math"

	"github.com/ahmedtd/gogames/lib/jiggle"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/mat33"
	"github.com/ahmedtd/vmath/vec3"
)

// Hopping: the body bounces hopHeight (m) clear of the floor hopRate
// times a second.
const (
	hopHeight = 0.06
	hopRate   = 2.2
)

type jiggleState struct {
	off bool
	sim *jiggle.Sim
	// joints and macro are what sim was made for.
	joints []vec3.T
	macro  mh.Macro
	// xf are the latest bone transforms with the tissue's swing, or nil;
	// followed the animated transforms they came from.
	xf, followed []mh.Affine
	// hop is the time (s) into the hop, or negative when not hopping.
	hop float64
	// held stops the tissue (for captures).
	held bool
	// still counts frames without motion, to stop re-skinning a body at
	// rest.
	still int
}

// animated returns the bone transforms before the tissue's swing: the
// ragdoll's, or the pose's lifted by the hop.
func (v *viewer) animated() []mh.Affine {
	if v.rag != nil {
		return v.rag.xf
	}
	g := v.solve(v.pose)
	if v.jig.hop >= 0 {
		// A bounce: |sin| rises and falls like a ball's flight, with a
		// sharp landing.
		y := hopHeight * math.Abs(math.Sin(math.Pi*hopRate*v.jig.hop))
		lift := mh.Affine{R: mat33.Identity(), T: vec3.T{0, y, 0}}
		for i := range g {
			g[i] = g[i].Then(lift)
		}
	}
	return g
}

// stepJiggle advances the tissue by dt and re-skins the body while
// anything moves.
func (v *viewer) stepJiggle(dt float64) {
	j := &v.jig
	if j.off || v.joints == nil {
		j.xf = nil
		return
	}
	if j.held {
		return
	}
	if j.hop >= 0 {
		j.hop += dt
	}
	macro := v.mods.Macro(v.vals)
	if j.sim == nil || !sameSlice(j.joints, v.joints) || macro != j.macro {
		s := v.model.Skeleton
		j.sim = jiggle.New(s, v.joints, jiggle.Bones(s, macro))
		j.joints, j.macro = v.joints, macro
	}
	if v.rag != nil && v.rag.paused {
		return
	}
	g := v.animated()
	if j.xf != nil && j.hop < 0 && sameTransforms(g, j.followed) && !j.sim.Moving() {
		// At rest: nothing to re-skin. A few frames' grace lets the
		// last swing reach the screen.
		if j.still++; j.still > 2 {
			return
		}
	} else {
		j.still = 0
	}
	j.followed = append(j.followed[:0], g...)
	j.sim.Step(g, min(dt, 0.05))
	j.xf = g
	v.requestMorph()
}

func sameSlice[T any](a, b []T) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}

func sameTransforms(a, b []mh.Affine) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// toggleHop starts or stops hopping in place.
func (v *viewer) toggleHop() {
	if v.jig.hop >= 0 {
		v.jig.hop = -1
	} else {
		v.jig.hop = 0
	}
	v.requestMorph()
}

// toggleJiggle turns the tissue's swing off or on.
func (v *viewer) toggleJiggle() {
	v.jig.off = !v.jig.off
	v.jig.sim, v.jig.xf = nil, nil
	v.requestMorph()
}

// simulateHop hops for secs seconds at once, then holds the frame: for
// captures.
func (v *viewer) simulateHop(secs float64) {
	v.jig.hop = 0
	for range int(math.Round(secs / ragdollStep)) {
		v.stepJiggle(ragdollStep)
		if v.drapes.active() {
			v.placeDrapes(ragdollStep)
			v.stepDrapesOnce()
		}
	}
	v.jig.held = true
}
