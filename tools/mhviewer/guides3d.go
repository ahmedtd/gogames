package main

// Guides in the 3D view: each guide's cut through the skin as a thin tube
// on the posed body, and its plane as a square frame with a short arrow
// along its normal, held to its bone. Selected guides are drawn pale.

import (
	"encoding/binary"
	"math"

	"github.com/ahmedtd/gogames/lib/clothing"
	fr "github.com/ahmedtd/gogames/lib/figurerender"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/vec3"
)

const (
	guideCap       = 1 << 17 // GPU vertices per guide mesh
	guideTube      = 0.0012  // radius of a cut's tube, meters
	guideLift      = 0.0012  // how far the tube's centre sits off the skin
	guideFrame     = 0.12    // half the side of a plane's frame
	guideFrameTube = 0.0015
	guideArrow     = 0.04 // length of the normal arrow
)

var (
	guideMaterial    = fr.Material{Tint: [4]float32{0.95, 0.3, 0.75, 1}, Wrap: 0.5, Spec: 0.3, Shininess: 30}
	guideSelMaterial = fr.Material{Tint: [4]float32{1.0, 0.75, 0.95, 1}, Wrap: 0.5, Spec: 0.3, Shininess: 30}
)

// syncGuideBody gives the editor the current body shape's rest skin and
// bones to cut guides against, when they change.
func (v *viewer) syncGuideBody() {
	e := v.con.ed
	if e == nil || v.joints == nil || v.skin >= len(v.restSkins) {
		return
	}
	key := [2]int{v.restGen, v.skin}
	if e.gbody != nil && key == v.guideBodyKey {
		return
	}
	v.guideBodyKey = key
	e.setGuideBody(clothing.BodyBones(v.model.Skeleton, v.joints), v.restSkins[v.skin])
}

// updateGuides rebuilds the 3D guide meshes when the guides or the posed
// body change.
func (v *viewer) updateGuides() error {
	if v.guideMesh == nil {
		return nil
	}
	e := v.con.ed
	show := v.con.on && e != nil && len(e.guides) > 0 && e.gbody != nil && v.skin < len(v.posed) && v.posed[v.skin] != nil
	v.guideMesh.Visible, v.guideSelMesh.Visible = show, show
	if !show {
		return nil
	}
	posed := v.posed[v.skin]
	key := guideKey{e.guideGen, &posed[0], v.skin, v.rag != nil}
	if key == v.guideKey {
		return nil
	}
	v.guideKey = key
	s := v.wear.surfaces[v.skin]
	skel := v.model.Skeleton
	var xf []mh.Affine
	if v.rag == nil {
		xf = v.solve(v.pose)
	}
	at := func(p clothing.SurfacePoint) v3 {
		t := s.Tris[p.Tri]
		a, b, c := v3(posed[t[0]]), v3(posed[t[1]]), v3(posed[t[2]])
		q := a.scale(p.Bary[0]).add(b.scale(p.Bary[1])).add(c.scale(p.Bary[2]))
		n := b.sub(a).cross(c.sub(a))
		if l := math.Sqrt(n.dot(n)); l > 0 {
			q = q.add(n.scale(guideLift / l))
		}
		return q
	}
	var all, sel []byte
	for gi, g := range e.guides {
		out := &all
		if containsInt(e.gsel, gi) {
			out = &sel
		}
		cs := e.curves()
		if gi < len(cs) {
			for _, cv := range cs[gi] {
				n := len(cv.Pts)
				segs := n - 1
				if cv.Closed {
					segs = n
				}
				for i := range segs {
					*out = tube(*out, at(cv.Pts[i]), at(cv.Pts[(i+1)%n]), guideTube)
				}
			}
		}
		// The plane's frame, held to its bone.
		c, n, ok := g.Plane(e.gbody.bones)
		b := skel.Bone(g.Bone)
		if !ok || b < 0 || xf == nil {
			continue
		}
		ref := vec3.T{0, 1, 0}
		if math.Abs(n[1]) > 0.9 {
			ref = vec3.T{1, 0, 0}
		}
		u := vec3.Normalize(vec3.CProd(n, ref))
		w := vec3.CProd(n, u)
		place := func(p vec3.T) v3 { return v.renderPos(xf[b].Apply(p)) }
		var corner [4]v3
		for k := range corner {
			su, sw := float64(k&1*2-1), float64(k>>1*2-1)
			if k == 3 || k == 2 {
				su = -su // round the square: (-,-) (+,-) (+,+) (-,+)
			}
			corner[k] = place(vec3.AddVV(vec3.AddVV(c, vec3.MulVS(u, su*guideFrame)), vec3.MulVS(w, sw*guideFrame)))
		}
		for k := range corner {
			*out = tube(*out, corner[k], corner[(k+1)%4], guideFrameTube)
		}
		*out = tube(*out, place(c), place(vec3.AddVV(c, vec3.MulVS(n, guideArrow))), guideFrameTube*1.5)
	}
	for _, m := range []struct {
		mesh *fr.Mesh
		b    []byte
	}{{v.guideMesh, all}, {v.guideSelMesh, sel}} {
		b := m.b[:min(len(m.b), guideCap*fr.VertexStride)]
		m.mesh.SetIndexCount(len(b) / fr.VertexStride)
		if len(b) > 0 {
			if err := v.gpu.UploadVertices(m.mesh, b); err != nil {
				return err
			}
		}
	}
	return nil
}

// guideKey is what the 3D guides were last built for.
type guideKey struct {
	gen     int
	posed   *vec3.T
	skin    int
	ragdoll bool
}

func containsInt(s []int, x int) bool {
	for _, y := range s {
		if y == x {
			return true
		}
	}
	return false
}

// tubeVerts is the GPU vertex count of one tube segment.
const tubeVerts = 18

// tube appends a flat-shaded triangular prism of radius r from a to b.
func tube(out []byte, a, b v3, r float64) []byte {
	d := b.sub(a)
	l := math.Sqrt(d.dot(d))
	if l < 1e-9 {
		return out
	}
	dir := d.scale(1 / l)
	ref := v3{0, 1, 0}
	if math.Abs(dir[1]) > 0.9 {
		ref = v3{1, 0, 0}
	}
	u := dir.cross(ref).norm()
	w := dir.cross(u)
	var ra, rb [3]v3
	for i := range 3 {
		ang := float64(i) * 2 * math.Pi / 3
		o := u.scale(r * math.Cos(ang)).add(w.scale(r * math.Sin(ang)))
		ra[i], rb[i] = a.add(o), b.add(o)
	}
	put := func(p, n v3) {
		for _, x := range []float64{p[0], p[1], p[2], n[0], n[1], n[2], 0, 0} {
			out = binary.LittleEndian.AppendUint32(out, math.Float32bits(float32(x)))
		}
	}
	for i := range 3 {
		j := (i + 1) % 3
		mid := u.scale(math.Cos(float64(i)*2*math.Pi/3 + math.Pi/3)).add(w.scale(math.Sin(float64(i)*2*math.Pi/3 + math.Pi/3)))
		for _, p := range []v3{ra[i], rb[i], rb[j], ra[i], rb[j], ra[j]} {
			put(p, mid)
		}
	}
	return out
}
