package clothing

import (
	"bytes"
	"math"
	"testing"

	"github.com/ahmedtd/vmath/vec3"
)

func testBones(t *testing.T) *Bones {
	t.Helper()
	m, _ := testSurfaces(t)
	return BodyBones(m.Skeleton, m.Skeleton.JointPositions(m.Base.Verts))
}

// boneGuide is a guide across bone name, halfway along it, through the
// skin in front of it (as the editor places them, on the skin).
func boneGuide(t *testing.T, b *Bones, name string) Guide {
	t.Helper()
	_, ss := testSurfaces(t)
	i := b.Index(name)
	if i < 0 {
		t.Fatalf("no bone %s", name)
	}
	p := b.at(i, 0.5)
	front, bd := p, math.Inf(1)
	for _, q := range ss["hm08"].Rest {
		if d := vec3.SubVV(q, p); d[2] > 0 && math.Hypot(d[0], d[1]) < 0.01 && d[2] < bd {
			front, bd = q, d[2]
		}
	}
	g, ok := b.Across(front)
	if !ok || g.Bone != name {
		t.Fatalf("across %s: %+v", name, g)
	}
	return g
}

// TestCutPlane: a plane across the neck or the wrist cuts the skin in one
// loop around it: every point on the plane, the curves' open ends meeting
// across UV seams, and a plausible length.
func TestCutPlane(t *testing.T) {
	b := testBones(t)
	forEachSurface(t, func(t *testing.T, s *Surface) {
		for _, c := range []struct {
			bone     string
			min, max float64 // circumference, meters
		}{{"neck01", 0.25, 0.45}, {"lowerarm02.L", 0.12, 0.25}, {"spine03", 0.55, 1.1}} {
			t.Run(c.bone, func(t *testing.T) {
				g := boneGuide(t, b, c.bone)
				ctr, n, _ := g.Plane(b)
				cs := s.CutPlane(s.Rest, ctr, n)
				if len(cs) == 0 {
					t.Fatal("no cut")
				}
				total := 0.0
				ends := map[[2]int32]int{}
				for _, cv := range cs {
					total += cv.Length
					if len(cv.Pts) != len(cv.UV) || len(cv.Pts) < 2 {
						t.Fatalf("curve of %d points, %d UVs", len(cv.Pts), len(cv.UV))
					}
					for i, p := range cv.Pts {
						q := s.PointAt(s.Rest, int(p.Tri), p.Bary)
						if d := math.Abs(vec3.IProd(vec3.SubVV(q, ctr), n)); d > 1e-9 {
							t.Fatalf("point %d is %g off the plane", i, d)
						}
						if uv := s.UVAt(int(p.Tri), p.Bary); dist2(uv, cv.UV[i]) > 1e-12 {
							t.Fatalf("point %d: UV %v, curve has %v", i, uv, cv.UV[i])
						}
					}
					if !cv.Closed {
						ends[cv.Ends[0]]++
						ends[cv.Ends[1]]++
					}
				}
				for e := range ends {
					pa, pb, ok := s.SeamPartner(e[0], e[1])
					if !ok {
						t.Errorf("curve end on edge %v, which has no seam partner", e)
						continue
					}
					if ends[edgeKey(pa, pb)] == 0 {
						t.Errorf("curve end on edge %v, but none on its partner %v", e, [2]int32{pa, pb})
					}
				}
				t.Logf("%d curves, %.1f cm", len(cs), total*100)
				if total < c.min || total > c.max {
					t.Errorf("cut %.1f cm round, want %.0f to %.0f", total*100, c.min*100, c.max*100)
				}
			})
		}
	})
}

// TestGuideFollowsBone: a guide's plane moves with its bone when the body
// changes shape, and its mirror image is held to the mirror bone.
func TestGuideFollowsBone(t *testing.T) {
	b := testBones(t)
	g := boneGuide(t, b, "wrist.L")
	c0, n0, _ := g.Plane(b)
	tall := &Bones{Names: b.Names}
	for i := range b.Names {
		tall.Heads = append(tall.Heads, vec3.MulVS(b.Heads[i], 1.1))
		tall.Tails = append(tall.Tails, vec3.MulVS(b.Tails[i], 1.1))
	}
	c1, n1, _ := g.Plane(tall)
	i := b.Index("wrist.L")
	want := vec3.AddVV(tall.at(i, g.T), vec3.T(g.Offset))
	if vec3.SubVV(c1, want).Norm() > 1e-12 || vec3.SubVV(c1, c0).Norm() < 0.05 || n1 != n0 {
		t.Errorf("taller body: centre %v, want %v", c1, want)
	}
	m, ok := g.Mirrored(b)
	if !ok || m.Bone != "wrist.R" {
		t.Fatalf("mirrored: %+v", m)
	}
	cm, nm, _ := m.Plane(b)
	if math.Abs(cm[0]+c0[0]) > 1e-9 || math.Abs(cm[1]-c0[1]) > 1e-9 || math.Abs(nm[0]+n0[0]) > 1e-9 {
		t.Errorf("mirror centre %v normal %v, of %v %v", cm, nm, c0, n0)
	}
	moved := g.Moved(b, vec3.AddVV(c0, vec3.MulVS(n0, 0.01)), n0)
	if c, _, _ := moved.Plane(b); vec3.SubVV(c, c0).Norm()-0.01 > 1e-12 {
		t.Errorf("moved 1 cm: %v from %v", c, c0)
	}
}

// TestGuidesSaved: guides round-trip through the garment file, and
// conform ignores them.
func TestGuidesSaved(t *testing.T) {
	_, ss := testSurfaces(t)
	b := testBones(t)
	p := samplePattern()
	p.Guides = []Guide{boneGuide(t, b, "neck01"), boneGuide(t, b, "spine03")}
	p.Guides[1].Parallel = 3
	got, err := ReadGarment(bytes.NewReader(encode(t, p)))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Guides) != 2 || got.Guides[0] != p.Guides[0] || got.Guides[1] != p.Guides[1] {
		t.Fatalf("guides %+v, want %+v", got.Guides, p.Guides)
	}
	bad := samplePattern()
	bad.Guides = []Guide{{Kind: GuidePlane, Bone: "neck01"}}
	if err := bad.Validate(); err == nil {
		t.Error("a guide with no normal is valid")
	}
	s := ss["female"]
	plain := samplePattern()
	g0, err := Conform(plain, s)
	if err != nil {
		t.Fatal(err)
	}
	g1, err := Conform(p, s)
	if err != nil {
		t.Fatal(err)
	}
	if len(g0.Tris) != len(g1.Tris) || len(g0.UVs) != len(g1.UVs) {
		t.Errorf("guides changed the conform: %d / %d triangles", len(g0.Tris), len(g1.Tris))
	}
}
