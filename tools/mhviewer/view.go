package main

// The View tab, and the actions it shares with the keys.

import (
	"fmt"
	"log"
	"math"

	"github.com/ahmedtd/gogames/lib/imui"
)

// resetSliders returns every slider to the preset (R).
func (v *viewer) resetSliders() {
	v.vals = copyValues(v.baseline)
	v.requestMorph()
}

// usePreset loads the female or male preset (F, M).
func (v *viewer) usePreset(male bool) {
	v.baseline = femalePreset()
	if male {
		v.baseline = malePreset()
	}
	v.resetSliders()
}

func (v *viewer) male() bool { return v.baseline["macrodetails/Gender"] == 1 }

// viewFrom turns the camera to the front, side or back (1, 3, 7).
func (v *viewer) viewFrom(i int) {
	v.cam.yaw, v.cam.pitch = float64(i)*math.Pi/2, 0.08
}

// setShowBones shows or hides the bones (B). Bones are posed standing,
// so showing them stops a hop.
func (v *viewer) setShowBones(on bool) {
	v.showBones = on
	v.selected, v.grab = -1, nil
	if on && v.jig.hop >= 0 {
		v.toggleHop()
	}
}

// setLimits turns the joint limits on or off (L), clamping the pose
// into them.
func (v *viewer) setLimits(on bool) {
	v.useLimits = on
	if on && v.limits != nil {
		pose := maps2(v.pose)
		v.limits.ClampAll(pose)
		v.setPose(pose)
	}
}

// setWorn puts the garments on or takes them off (W).
func (v *viewer) setWorn(on bool) {
	v.wear.worn = on
	v.setSkin(v.skin)
}

// choosePose stands the body up, if it is a ragdoll, in preset pose i
// (P, O).
func (v *viewer) choosePose(i int) {
	if v.rag != nil {
		v.stopRagdoll()
	}
	v.applyPreset(i)
}

// toggleRagdoll drops the body as a ragdoll, or stands it up (G).
func (v *viewer) toggleRagdoll() {
	if v.rag != nil {
		v.stopRagdoll()
	} else if err := v.startRagdoll(); err != nil {
		log.Printf("ragdoll: %v", err)
	}
}

// viewTab is the View tab: the body's preset, skin and pose, and what is
// shown.
func (v *viewer) viewTab(ui *imui.Context) {
	ui.SeparatorText("Body")
	preset := 0
	if v.male() {
		preset = 1
	}
	if ui.Combo("Preset", &preset, []string{"female", "male"}) {
		v.usePreset(preset == 1)
	}
	ui.SetItemTooltip("F / M load the female or male preset; sliders reset to it")
	skins := make([]string, len(v.skins))
	for i, s := range v.skins {
		skins[i] = s.label
	}
	sk := v.skin
	if ui.Combo("Skin", &sk, skins) {
		v.setSkin(sk)
	}
	ui.SetItemTooltip("K cycles the skins")
	if ui.Button("Reset sliders") {
		v.resetSliders()
	}
	ui.SetItemTooltip("R: every slider back to the preset")

	ui.SeparatorText("Pose")
	names := make([]string, len(poses))
	for i, p := range poses {
		names[i] = p.name
	}
	pose := v.poseIdx
	if ui.Combo("Preset pose", &pose, names) {
		v.choosePose(pose)
	}
	ui.SetItemTooltip("P cycles the poses, O returns to rest")
	limits := v.useLimits
	if ui.Checkbox("Joint limits", &limits) {
		v.setLimits(limits)
	}
	ui.SetItemTooltip("L: keep the joints in their range of motion")
	bones := v.showBones
	if ui.Checkbox("Show bones", &bones) {
		v.setShowBones(bones)
	}
	ui.SetItemTooltip("B: drag a bone to pose it")
	jiggle := !v.jig.off
	if ui.Checkbox("Soft tissue swings", &jiggle) {
		v.toggleJiggle()
	}
	ui.SetItemTooltip("J: the breasts and buttocks swing after the body's motion")
	ui.BeginFlow()
	label := "Drop as ragdoll"
	if v.rag != nil {
		label = "Stand up"
	}
	if ui.Button(label + "##ragdoll") {
		v.toggleRagdoll()
	}
	ui.SetItemTooltip("G: drop the body from its pose; drag a part to pull it")
	if v.rag == nil {
		label = "Hop"
		if v.jig.hop >= 0 {
			label = "Stop hopping"
		}
		if ui.Button(label + "##hop") {
			v.toggleHop()
		}
		ui.SetItemTooltip("H: hop in place, to set the soft tissue going")
	}
	ui.EndFlow()
	if v.simulatedDrapes() {
		d := &v.drapes
		ui.Slider("Drape looseness", &d.loose, 0, 1, imui.SliderOpts{
			Default: 0, Snap: 0.01, Reset: 0,
			Format: func(x float64) string { return fmt.Sprintf("%.0f%%", 100*x) },
			Bright: d.loose != 0,
		})
		ui.SetItemTooltip("Gameplay's say in how loosely the skirts are held, standing: 0 held near their shapes, 100% free. A ragdoll is free.")
		ui.TextDisabled(fmt.Sprintf("held %.0f%% loose (turned %.0f%%, jolted %.0f%%)",
			100*d.hold.Looseness(), 100*d.hold.Turned(), 100*d.hold.Jolted()))
	}

	ui.SeparatorText("Show")
	ui.Checkbox("Turntable", &v.spin)
	ui.SetItemTooltip("Space: turn the body slowly")
	if v.eyeMesh != nil {
		ui.Checkbox("Eyes", &v.eyeMesh.visible)
		ui.SetItemTooltip("E")
	}
	if len(v.wear.patterns) > 0 {
		worn := v.wear.worn
		if ui.Checkbox("Garments", &worn) {
			v.setWorn(worn)
		}
		ui.SetItemTooltip("W puts the garments on and takes them off")
	}
	con := v.con.on
	if ui.Checkbox("Construction mode", &con) {
		v.toggleConstruct()
	}
	ui.SetItemTooltip("C: edit the garment on the body's UV map")
	ui.BeginFlow()
	for i, n := range []string{"Front", "Side", "Back"} {
		if ui.Button(n) {
			v.viewFrom(i)
		}
		ui.SetItemTooltip([]string{"1", "3", "7"}[i])
	}
	ui.EndFlow()
}
