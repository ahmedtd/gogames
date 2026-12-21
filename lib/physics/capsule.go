package physics

// The capsule mass, segment distance and capsule-capsule manifold are
// ported from Box3D (github.com/erincatto/box3d: src/capsule.c,
// src/math_functions.c, src/convex_manifold.c).
//
// Copyright (c) 2026 Erin Catto
// SPDX-License-Identifier: MIT

import (
	"math"

	"github.com/ahmedtd/gogames/lib/vmath/mat33"
	"github.com/ahmedtd/gogames/lib/vmath/quat"
	"github.com/ahmedtd/gogames/lib/vmath/vec3"
)

// Capsule is the set of points within Radius of the segment P0-P1. A
// capsule with P0 == P1 is a sphere.
type Capsule struct {
	P0, P1 vec3.T
	Radius float64
}

// MassData is a shape's mass and its inertia about its center of mass.
type MassData struct {
	Mass    float64
	Center  vec3.T
	Inertia mat33.T
}

// Mass is the capsule's mass properties at the given density.
func (c Capsule) Mass(density float64) MassData {
	r := c.Radius
	h := vec3.SubVV(c.P1, c.P0).Norm()
	cylMass := math.Pi * r * r * h * density
	sphMass := 4.0 / 3.0 * math.Pi * r * r * r * density

	// About the center, with the axis along y: the cylinder, the two
	// hemispheres as one sphere, and the hemispheres' offset (Steiner).
	axial := cylMass*r*r/2 + 0.4*sphMass*r*r
	trans := cylMass*(3*r*r+h*h)/12 + 0.4*sphMass*r*r + 0.125*sphMass*(3*r+2*h)*h
	inertia := mat33.Diagonal(vec3.T{trans, axial, trans})
	if h > 1e-9 {
		rot := quat.Mat33(quat.Between(vec3.T{0, 1, 0}, vec3.DivVS(vec3.SubVV(c.P1, c.P0), h)))
		inertia = mat33.Conjugate(rot, inertia)
	}
	return MassData{
		Mass:    cylMass + sphMass,
		Center:  vec3.Lerp(c.P0, c.P1, 0.5),
		Inertia: inertia,
	}
}

// Distance is the gap between capsules c and d, negative when they
// overlap.
func (c Capsule) Distance(d Capsule) float64 {
	pc, pd := segmentDistance(c.P0, c.P1, d.P0, d.P1)
	return vec3.SubVV(pd, pc).Norm() - c.Radius - d.Radius
}

// WorldCapsule is the body's capsule placed in world coordinates.
func (b *Body) WorldCapsule() Capsule { return b.Capsule.transform(b.Pos, b.Rot) }

// transform places the capsule with a body's pose.
func (c Capsule) transform(pos vec3.T, rot quat.T) Capsule {
	return Capsule{
		P0:     vec3.AddVV(pos, quat.Rotate(rot, c.P0)),
		P1:     vec3.AddVV(pos, quat.Rotate(rot, c.P1)),
		Radius: c.Radius,
	}
}

// bounds is the capsule's axis-aligned bounding box.
func (c Capsule) bounds() (lo, hi vec3.T) {
	for i := range 3 {
		lo[i] = min(c.P0[i], c.P1[i]) - c.Radius
		hi[i] = max(c.P0[i], c.P1[i]) + c.Radius
	}
	return lo, hi
}

// segmentDistance finds the closest points of segments p1-q1 and p2-q2,
// as fractions along each.
func segmentDistance(p1, q1, p2, q2 vec3.T) (point1, point2 vec3.T) {
	const eps = 1e-12
	d1 := vec3.SubVV(q1, p1)
	d2 := vec3.SubVV(q2, p2)
	r := vec3.SubVV(p1, p2)
	a := vec3.IProd(d1, d1)
	b := vec3.IProd(d1, d2)
	c := vec3.IProd(d1, r)
	e := vec3.IProd(d2, d2)
	f := vec3.IProd(d2, r)

	clamp := func(x float64) float64 { return min(max(x, 0), 1) }
	var s1, s2 float64
	switch {
	case a < eps && e < eps:
	case a < eps:
		s2 = clamp(f / e)
	case e < eps:
		s1 = clamp(-c / a)
	default:
		if denom := a*e - b*b; denom > eps*a*e {
			s1 = clamp((b*f - c*e) / denom)
		}
		s2 = (b*s1 + f) / e
		if s2 < 0 {
			s1, s2 = clamp(-c/a), 0
		} else if s2 > 1 {
			s1, s2 = clamp((b-c)/a), 1
		}
	}
	return vec3.MulAdd(p1, s1, d1), vec3.MulAdd(p2, s2, d2)
}

// closestOnSegment is the point of segment a-b closest to q.
func closestOnSegment(a, b, q vec3.T) vec3.T {
	ab := vec3.SubVV(b, a)
	t := vec3.IProd(ab, vec3.SubVV(q, a))
	if t <= 0 {
		return a
	}
	if d := vec3.IProd(ab, ab); t < d {
		return vec3.MulAdd(a, t/d, ab)
	}
	return b
}

// manifoldPoint is one contact between shapes A and B: the midpoint of
// the two surfaces, and their separation along the manifold normal
// (negative when they overlap).
type manifoldPoint struct {
	point      vec3.T
	separation float64
}

// manifold is up to two contact points, with a normal from A to B.
type manifold struct {
	normal vec3.T
	points [2]manifoldPoint
	count  int
}

// collideCapsules finds contacts between capsules a and b (world
// coordinates) closer than margin.
func collideCapsules(a, b Capsule, margin float64) manifold {
	var m manifold
	radius := a.Radius + b.Radius
	maxDist := radius + margin
	pa, pb := segmentDistance(a.P0, a.P1, b.P0, b.P1)
	offset := vec3.SubVV(pb, pa)
	d2 := offset.NormSquared()
	const minDist = 1e-6
	if d2 > maxDist*maxDist || d2 < minDist*minDist {
		return m
	}

	segA, segB := vec3.SubVV(a.P1, a.P0), vec3.SubVV(b.P1, b.P0)
	lenA, lenB := segA.Norm(), segB.Norm()
	if lenA > 1e-4 && lenB > 1e-4 {
		edgeA, edgeB := vec3.DivVS(segA, lenA), vec3.DivVS(segB, lenB)
		// Nearly parallel: clip B's segment to A's extent and make two
		// points, so a capsule lying along another doesn't rock.
		const alphaTol = 0.05
		if vec3.CProd(edgeA, edgeB).NormSquared() < alphaTol*alphaTol {
			v0, v1, ok := clipSegment(b.P0, b.P1, vec3.Neg(edgeA), -vec3.IProd(edgeA, a.P0))
			if ok {
				v0, v1, ok = clipSegment(v0, v1, edgeA, vec3.IProd(edgeA, a.P1))
			}
			if ok {
				c0, c1 := closestOnSegment(a.P0, a.P1, v0), closestOnSegment(a.P0, a.P1, v1)
				dist0, dist1 := vec3.SubVV(v0, c0).Norm(), vec3.SubVV(v1, c1).Norm()
				if dist0 <= maxDist && dist1 <= maxDist && dist0 > minDist && dist1 > minDist {
					n0 := vec3.DivVS(vec3.SubVV(v0, c0), dist0)
					n1 := vec3.DivVS(vec3.SubVV(v1, c1), dist1)
					m.normal = vec3.Normalize(vec3.AddVV(n0, n1))
					mid := func(v, c, n vec3.T) vec3.T {
						return vec3.MulVS(vec3.AddVV(vec3.MulAdd(c, a.Radius, n), vec3.MulAdd(v, -b.Radius, n)), 0.5)
					}
					m.points[0] = manifoldPoint{mid(v0, c0, n0), dist0 - radius}
					m.points[1] = manifoldPoint{mid(v1, c1, n1), dist1 - radius}
					m.count = 2
					return m
				}
			}
		}
	}

	dist := math.Sqrt(d2)
	n := vec3.DivVS(offset, dist)
	m.normal = n
	m.points[0] = manifoldPoint{
		point:      vec3.MulVS(vec3.AddVV(vec3.MulAdd(pa, a.Radius, n), vec3.MulAdd(pb, -b.Radius, n)), 0.5),
		separation: dist - radius,
	}
	m.count = 1
	return m
}

// clipSegment keeps the part of segment v0-v1 behind the plane
// n . x = offset.
func clipSegment(v0, v1, n vec3.T, offset float64) (vec3.T, vec3.T, bool) {
	d0 := vec3.IProd(n, v0) - offset
	d1 := vec3.IProd(n, v1) - offset
	switch {
	case d0 <= 0 && d1 <= 0:
		return v0, v1, true
	case d0 > 0 && d1 > 0:
		return v0, v1, false
	}
	x := vec3.Lerp(v0, v1, d0/(d0-d1))
	if d0 > 0 {
		return x, v1, true
	}
	return v0, x, true
}

// Plane is the static half-space n . x <= Offset, solid below; Normal is
// a unit vector.
type Plane struct {
	Normal vec3.T
	Offset float64
}

// collidePlane finds contacts between the capsule (A) and the plane (B):
// one per end of the capsule within margin of it.
func collidePlane(c Capsule, p Plane, margin float64) manifold {
	m := manifold{normal: vec3.Neg(p.Normal)}
	for _, e := range [2]vec3.T{c.P0, c.P1} {
		h := vec3.IProd(p.Normal, e) - p.Offset
		if sep := h - c.Radius; sep < margin {
			// Midway between the capsule's lowest point and the plane.
			pt := vec3.MulAdd(e, -(h+c.Radius)/2, p.Normal)
			m.points[m.count] = manifoldPoint{pt, sep}
			m.count++
		}
		if c.P0 == c.P1 {
			break
		}
	}
	return m
}

// rayCapsule is the first t >= 0 at which origin + t dir (dir a unit
// vector) meets the capsule, or false.
func rayCapsule(c Capsule, origin, dir vec3.T) (float64, bool) {
	best, hit := math.Inf(1), false
	try := func(t float64) {
		if t >= 0 && t < best {
			best, hit = t, true
		}
	}
	sphere := func(center vec3.T) {
		oc := vec3.SubVV(origin, center)
		b := vec3.IProd(oc, dir)
		disc := b*b - (oc.NormSquared() - c.Radius*c.Radius)
		if disc >= 0 {
			try(-b - math.Sqrt(disc))
		}
	}
	sphere(c.P0)
	sphere(c.P1)
	axis := vec3.SubVV(c.P1, c.P0)
	if l2 := axis.NormSquared(); l2 > 1e-18 {
		// The side: points whose distance from the axis line is the radius
		// and whose projection lies within the segment.
		oc := vec3.SubVV(origin, c.P0)
		dPerp := vec3.SubVV(dir, vec3.MulVS(axis, vec3.IProd(dir, axis)/l2))
		oPerp := vec3.SubVV(oc, vec3.MulVS(axis, vec3.IProd(oc, axis)/l2))
		a := dPerp.NormSquared()
		b := vec3.IProd(dPerp, oPerp)
		cc := oPerp.NormSquared() - c.Radius*c.Radius
		if disc := b*b - a*cc; a > 1e-18 && disc >= 0 {
			t := (-b - math.Sqrt(disc)) / a
			if s := vec3.IProd(vec3.MulAdd(oc, t, dir), axis) / l2; s >= 0 && s <= 1 {
				try(t)
			}
		}
	}
	return best, hit
}
