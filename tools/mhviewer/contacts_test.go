package main

import (
	"slices"
	"testing"

	"github.com/ahmedtd/gogames/lib/anim"
	"github.com/ahmedtd/gogames/lib/imui"
)

// contactsViewer is the Animate mode with the body's model, its
// contacts proposed (and no solve).
func contactsViewer(t *testing.T) *viewer {
	t.Helper()
	v := poseViewer(t)
	m := v.model
	v.joints = m.Skeleton.JointPositions(m.Base.Verts)
	v.rest = m.Base.Verts[:m.BodyVerts]
	v.plaus.inline, v.plaus.noSolve = true, true
	v.panel.modeUI[modeAnimate] = v.animateMode
	v.panel.mode = modeAnimate
	v.anim.dir = t.TempDir()
	animFrame(v, imui.Input{})
	animFrame(v, imui.Input{})
	animFrame(v, imui.Input{})
	return v
}

// dragRow drags on limb row li of the timeline from frame f0 to f1
// with button b (a click where they are equal).
func dragRow(v *viewer, li, f0, f1 int, b int) {
	x0, _ := keyX(v, f0)
	x1, _ := keyX(v, f1)
	in := imui.Input{MouseX: x0, MouseY: v.anim.tlRowY[li]}
	in.Down[b] = true
	animFrame(v, in)
	in.MouseX = x1
	animFrame(v, in)
	in.Down[b] = false
	animFrame(v, in)
}

// TestAnimateContacts: the contacts are proposed until edited on the
// timeline: an end dragged, a span drawn in a gap, slid, and deleted,
// each an undo step; Propose from the keys forgets them.
func TestAnimateContacts(t *testing.T) {
	v := contactsViewer(t)
	a, p := &v.anim, &v.plaus
	last := a.doc.Frames - 1
	if a.doc.Contacts != nil {
		t.Fatal("a new animation has contacts set")
	}
	for li := range anim.Limbs {
		n := 0
		for _, x := range p.planted[li] {
			if x {
				n++
			}
		}
		if want := map[bool]int{true: a.doc.Frames, false: 0}[li < 2]; n != want {
			t.Fatalf("%s planted %d frames, want %d", anim.Limbs[li], n, want)
		}
	}
	spans := func() []anim.Contact {
		if a.doc.Contacts == nil {
			return nil
		}
		return a.doc.Contacts.Spans
	}
	expect := func(what string, want ...anim.Contact) {
		t.Helper()
		if !slices.Equal(spans(), want) {
			t.Fatalf("after %s: %+v, want %+v", what, spans(), want)
		}
		for li, l := range anim.Limbs {
			for f := range a.doc.Frames {
				in := slices.ContainsFunc(want, func(c anim.Contact) bool { return c.Limb == l && f >= c.From && f <= c.To })
				if p.planted[li][f] != in {
					t.Fatalf("after %s: %s planted at %d is %v", what, l, f, p.planted[li][f])
				}
			}
		}
	}
	feet := []anim.Contact{{Limb: anim.FootL, From: 0, To: 40}, {Limb: anim.FootR, From: 0, To: last}}

	// The left foot's span's end, dragged in.
	dragRow(v, 0, last, 40, imui.MouseLeft)
	expect("dragging the left foot's end", feet...)
	// A span drawn in the left hand's row, then slid along.
	dragRow(v, 2, 10, 20, imui.MouseLeft)
	expect("drawing a hand's span", append(slices.Clone(feet), anim.Contact{Limb: anim.HandL, From: 10, To: 20})...)
	dragRow(v, 2, 15, 25, imui.MouseLeft)
	slid := append(slices.Clone(feet), anim.Contact{Limb: anim.HandL, From: 20, To: 30})
	expect("sliding it", slid...)
	// Right-clicked away, and undone.
	dragRow(v, 2, 25, 25, imui.MouseRight)
	expect("deleting it", feet...)
	v.animUndoEdit(false)
	animFrame(v, imui.Input{})
	expect("undoing the delete", slid...)
	v.animUndoEdit(false)
	animFrame(v, imui.Input{})
	expect("undoing the slide", append(slices.Clone(feet), anim.Contact{Limb: anim.HandL, From: 10, To: 20})...)

	// Proposed again.
	clickAnim(t, v, "Propose from the keys")
	animFrame(v, imui.Input{})
	if a.doc.Contacts != nil || !p.planted[0][last] {
		t.Fatalf("contacts %+v, the left foot planted at the end %v, after proposing", a.doc.Contacts, p.planted[0][last])
	}
}
