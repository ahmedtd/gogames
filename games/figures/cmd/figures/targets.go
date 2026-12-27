package main

import (
	"encoding/binary"
	"math"

	fr "github.com/ahmedtd/gogames/lib/figurerender"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// target is a point a figure's rig goes to or looks at, drawn as a ball
// with handles along the axes, to drag about: the ball over the floor,
// a handle along its axis. A floor target (a move target) stays on the
// floor, and has no up handle.
type target struct {
	p      mh.V3 // on the floor, for a floor target
	floor  bool
	radius float64
	ball   *fr.Mesh
	axes   [3]*fr.Mesh // x, y, z; no y on the floor
	moved  bool        // since it was last uploaded
}

const (
	handleLen = 0.34  // from the ball's centre to the tip
	handleW   = 0.012 // the shaft's half width
	tipR      = 0.03  // the tip's
	// pickSlack is how near (m) the pointer's ray must pass a handle.
	pickSlack = 0.035
)

var axisDir = [3]mh.V3{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}}
var axisTint = [3][4]float32{{0.9, 0.2, 0.15, 1}, {0.25, 0.8, 0.2, 1}, {0.2, 0.4, 0.95, 1}}

// centre is the ball's centre: a floor target's sits on the floor.
func (t *target) centre() mh.V3 {
	if t.floor {
		return t.p.Add(mh.V3{0, t.radius, 0})
	}
	return t.p
}

// set moves the target to p, kept on the floor and within it.
func (t *target) set(p mh.V3) {
	h := floorSize/2.0 - 0.2
	p[0], p[2] = min(max(p[0], -h), h), min(max(p[2], -h), h)
	if t.floor {
		p[1] = 0
	} else {
		p[1] = min(max(p[1], 0.05), 3)
	}
	t.p, t.moved = p, true
}

// overlayMaterial is a target's. The handles are drawn through the
// figures, so they can always be grabbed; the ball is in the scene.
func overlayMaterial(tint [4]float32) fr.Material {
	return fr.Material{Tint: tint, Wrap: 0.6, Spec: 0.2, Shininess: 20}
}

// newTarget makes target meshes at p, the ball tinted tint.
func newTarget(r *fr.Renderer, label string, p mh.V3, floor bool, radius float64, tint [4]float32) (*target, error) {
	t := &target{floor: floor, radius: radius}
	var err error
	bv, bi := ballGeometry(radius)
	if t.ball, err = r.AddMesh(label+" ball", len(bv), bi, overlayMaterial(tint)); err != nil {
		return nil, err
	}
	for a := range 3 {
		if floor && a == 1 {
			continue
		}
		hv, hi := handleGeometry(axisDir[a], radius)
		if t.axes[a], err = r.AddMesh(label+" handle", len(hv), hi, overlayMaterial(axisTint[a])); err != nil {
			return nil, err
		}
		t.axes[a].Overlay = true
	}
	t.set(p)
	return t, nil
}

// upload puts the meshes where the target is, if it moved.
func (t *target) upload(r *fr.Renderer) error {
	if !t.moved {
		return nil
	}
	c := t.centre()
	bv, _ := ballGeometry(t.radius)
	if err := r.UploadVertices(t.ball, pack(bv, c)); err != nil {
		return err
	}
	for a, m := range t.axes {
		if m == nil {
			continue
		}
		hv, _ := handleGeometry(axisDir[a], t.radius)
		if err := r.UploadVertices(m, pack(hv, c)); err != nil {
			return err
		}
	}
	t.moved = false
	return nil
}

// vert is a mesh vertex: a position and a normal.
type vert struct{ p, n mh.V3 }

// pack is vertices moved by off, as the renderer takes them.
func pack(vs []vert, off mh.V3) []byte {
	out := make([]byte, 0, len(vs)*fr.VertexStride)
	for _, v := range vs {
		p := v.p.Add(off)
		for _, f := range []float64{p[0], p[1], p[2], v.n[0], v.n[1], v.n[2], 0, 0} {
			out = binary.LittleEndian.AppendUint32(out, math.Float32bits(float32(f)))
		}
	}
	return out
}

// ballGeometry is a ball of radius rad about the origin.
func ballGeometry(rad float64) ([]vert, []uint32) {
	const rings, segs = 10, 16
	var vs []vert
	var is []uint32
	for i := 0; i <= rings; i++ {
		th := math.Pi * float64(i) / rings
		for j := 0; j <= segs; j++ {
			ph := 2 * math.Pi * float64(j) / segs
			n := mh.V3{math.Sin(th) * math.Cos(ph), math.Cos(th), math.Sin(th) * math.Sin(ph)}
			vs = append(vs, vert{n.Scale(rad), n})
		}
	}
	for i := range rings {
		for j := range segs {
			a := uint32(i*(segs+1) + j)
			b := a + segs + 1
			is = append(is, a, a+1, b, a+1, b+1, b)
		}
	}
	return vs, is
}

// handleGeometry is a handle along axis from the ball's surface (radius
// rad about the origin): a square shaft, and a diamond at its tip.
func handleGeometry(axis mh.V3, rad float64) ([]vert, []uint32) {
	u := mh.V3{axis[1], axis[2], axis[0]} // two others, square to it
	w := axis.Cross(u)
	var vs []vert
	var is []uint32
	quad := func(a, b, c, d, n mh.V3) {
		k := uint32(len(vs))
		vs = append(vs, vert{a, n}, vert{b, n}, vert{c, n}, vert{d, n})
		is = append(is, k, k+1, k+2, k, k+2, k+3)
	}
	tri := func(a, b, c mh.V3) {
		n := b.Sub(a).Cross(c.Sub(a)).Normalize()
		k := uint32(len(vs))
		vs = append(vs, vert{a, n}, vert{b, n}, vert{c, n})
		is = append(is, k, k+1, k+2)
	}
	base, tip := axis.Scale(rad*0.9), axis.Scale(handleLen-2*tipR)
	sides := [4]mh.V3{u, w, u.Scale(-1), w.Scale(-1)}
	corner := func(k int) mh.V3 { return sides[k%4].Add(sides[(k+1)%4]).Scale(handleW) }
	for k := range 4 {
		a0, a1 := corner(k), corner(k+1)
		quad(base.Add(a0), tip.Add(a0), tip.Add(a1), base.Add(a1), sides[(k+1)%4])
	}
	c := axis.Scale(handleLen - tipR)
	top, bot := c.Add(axis.Scale(tipR*1.6)), c.Sub(axis.Scale(tipR))
	for k := range 4 {
		s0, s1 := c.Add(sides[k].Scale(tipR)), c.Add(sides[(k+1)%4].Scale(tipR))
		tri(s0, s1, top)
		tri(s1, s0, bot)
	}
	return vs, is
}

// grab is what a drag holds: a target's ball, or one of its handles,
// and where along it (or on its plane) it was taken.
type grab struct {
	t    *target
	axis int // -1 for the ball
	from mh.V3
	at   float64 // along the axis
	off  mh.V3   // the ball's centre from the ray's hit on its plane
}

// ray is the pointer's ray at (x, y) in a w × h view, from the eye.
func (c *camera) ray(x, y, w, h float64) (mh.V3, mh.V3) {
	v := c.view()
	t := math.Tan(v.FovY / 2)
	nx, ny := (2*x/w-1)*t*w/h, (1-2*y/h)*t
	d := add(add(scale(v.Right, nx), scale(v.Up, ny)), scale(v.Back, -1))
	return mh.V3(v.Eye), mh.V3(norm(d))
}

// closest is, for line a + s u and ray o + t d (u and d unit), s and t
// at their nearest, and how near.
func closest(a, u, o, d mh.V3) (s, t, dist float64) {
	w := a.Sub(o)
	b := u.Dot(d)
	den := 1 - b*b
	if den < 1e-9 {
		return 0, d.Dot(w), w.Sub(d.Scale(d.Dot(w))).Len()
	}
	s = (b*d.Dot(w) - u.Dot(w)) / den
	t = (d.Dot(w) - b*u.Dot(w)) / den
	return s, t, a.Add(u.Scale(s)).Sub(o.Add(d.Scale(t))).Len()
}

// pick is what the ray from o along d first meets among ts: a ball or a
// handle, or nothing.
func pick(ts []*target, o, d mh.V3) (grab, bool) {
	best, found := math.Inf(1), false
	var g grab
	for _, t := range ts {
		c := t.centre()
		// The ball.
		oc := o.Sub(c)
		b := oc.Dot(d)
		if disc := b*b - (oc.Dot(oc) - t.radius*t.radius); disc >= 0 {
			if hit := -b - math.Sqrt(disc); hit > 0 && hit < best {
				best, found = hit, true
				g = grab{t: t, axis: -1, from: t.p, off: c.Sub(o.Add(d.Scale(hit)))}
				g.off[1] = 0
			}
		}
		// The handles.
		for a, m := range t.axes {
			if m == nil {
				continue
			}
			s, hit, dist := closest(c, axisDir[a], o, d)
			if s > t.radius && s < handleLen && dist < pickSlack && hit > 0 && hit < best {
				best, found = hit, true
				g = grab{t: t, axis: a, from: t.p, at: s}
			}
		}
	}
	return g, found
}

// drag moves the grabbed target for the ray from o along d.
func (g *grab) drag(o, d mh.V3) {
	t := g.t
	if g.axis >= 0 {
		u := axisDir[g.axis]
		from := g.from
		if t.floor {
			from = from.Add(mh.V3{0, t.radius, 0})
		}
		s, _, _ := closest(from, u, o, d)
		t.set(g.from.Add(u.Scale(s - g.at)))
		return
	}
	// Over the horizontal plane through the ball's centre.
	y := t.centre()[1]
	if math.Abs(d[1]) < 1e-6 {
		return
	}
	hit := (y - o[1]) / d[1]
	if hit <= 0 {
		return
	}
	p := o.Add(d.Scale(hit)).Add(g.off)
	if t.floor {
		p[1] = 0
	}
	t.set(mh.V3{p[0], t.p[1], p[2]})
}
