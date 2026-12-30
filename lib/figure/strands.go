package figure

import (
	"fmt"
	"image"
	"math"
	"sync"

	"github.com/ahmedtd/gogames/lib/clothing"
	fr "github.com/ahmedtd/gogames/lib/figurerender"
	"github.com/ahmedtd/gogames/lib/hairstyle"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/ahmedtd/vmath/vec3"
)

// A grown hairstyle (docs/hairstyles.md): its guides are moved each step
// (skinned with the scalp, for now), and its cards are placed on them on
// the GPU (JobStrand), an emit job a colour writing its mesh.

// StyleBody is the body a style grows on: the skin (proxy, or nil for the
// base mesh) at rest, restSkin its vertices, with the head's middle from
// the rest joints.
func StyleBody(m *mh.Model, proxy *mh.Proxy, restSkin, joints []vec3.T) *hairstyle.Body {
	b := &hairstyle.Body{Verts: restSkin}
	if proxy != nil {
		b.Faces, b.FaceUVs, b.UVs = proxy.Faces, proxy.FaceUVs, proxy.UVs
	} else {
		b.Faces = make([][]int32, len(m.BodyQuads))
		b.FaceUVs = make([][]int32, len(m.BodyQuads))
		for i := range m.BodyQuads {
			b.Faces[i], b.FaceUVs[i] = m.BodyQuads[i][:], m.BodyQuadUVs[i][:]
		}
		b.UVs = m.Base.UVs
	}
	head := m.Skeleton.Bones[m.Skeleton.Bone("head")]
	b.Head = vec3.MulVS(vec3.AddVV(joints[head.HeadJoint], joints[head.TailJoint]), 0.5)
	return b
}

// Strands is a grown style ready to draw on a body: each guide's bone
// influences (its root's), and the head's.
type Strands struct {
	G *hairstyle.Grown
	// Inf are each guide's influences; HeadBone moves the head's middle.
	Inf      [][]mh.Influence
	HeadBone int
	// Pts and Normals are the guides' points and out directions of the
	// last Move (or Simulated).
	Pts, Normals []vec3.T
	// TieInf are each tie's influences (its gathered point's), TiePts
	// their rings' middles as last moved.
	TieInf [][]mh.Influence
	TiePts []vec3.T
	// Sim simulates the guides, if Simulate made it.
	Sim  *hairstyle.Sim
	head vec3.T // the head's middle as last moved
	// fitR are the colliders' radii fitted to the hair at rest
	// (FitColliders).
	fitR []float64
}

// fitLeast is the least of its radius a collider keeps, fitted to the
// hair.
const fitLeast = 0.3

// FitColliders fits the colliders, as they are with the body at rest, to
// the guides as grown: a capsule the hair lies inside (the ragdoll's
// chest stands out past the back) is made thin enough, for this hair,
// that it lies on it, to at least fitLeast of its radius; else the
// hair would hang off the body by as much. Collide applies it.
func (s *Strands) FitColliders(rest hairstyle.Colliders) {
	s.fitR = make([]float64, len(rest.Capsules))
	for i, c := range rest.Capsules {
		r := c.R
		ab := vec3.SubVV(c.B, c.A)
		l2 := vec3.IProd(ab, ab)
		for _, p := range s.G.Rest {
			t := 0.0
			if l2 > 0 {
				t = min(max(vec3.IProd(vec3.SubVV(p, c.A), ab)/l2, 0), 1)
			}
			r = min(r, vec3.SubVV(p, vec3.AddVV(c.A, vec3.MulVS(ab, t))).Norm()-fitClear)
		}
		s.fitR[i] = max(r, fitLeast*c.R)
	}
}

// fitClear is how far inside a fitted collider the hair at rest is: its
// points' radius and a little.
const fitClear = 0.003

// Collide is col with its capsules fitted to the hair (FitColliders),
// for the simulation's Step.
func (s *Strands) Collide(col hairstyle.Colliders) hairstyle.Colliders {
	if len(s.fitR) == len(col.Capsules) {
		for i := range col.Capsules {
			col.Capsules[i].R = min(col.Capsules[i].R, s.fitR[i])
		}
	}
	return col
}

// The hold on simulated strands: at rest, a point may be strandHold of
// its distance down its guide from its target, and is driven back at
// strandDrive; looser, as clothing.LooseHold scales a skirt's.
const (
	strandHold  = 0.1
	strandDrive = 8
	// tieSlack is a tie's hold at rest, tied at the head: strandHold
	// of its length more, tied lower.
	tieSlack = 0.005
)

// NewStrands takes grown g on a skin whose vertices have influences inf.
func NewStrands(g *hairstyle.Grown, sk *mh.Skeleton, inf [][]mh.Influence, root int) *Strands {
	s := &Strands{G: g, HeadBone: sk.Bone("head")}
	for _, gd := range g.Guides {
		a := gd.Root
		s.Inf = append(s.Inf, blend([][]mh.Influence{inf[a.V[0]], inf[a.V[1]], inf[a.V[2]]}, a.W[:], root))
	}
	for _, t := range g.Ties {
		a := t.Anchor
		s.TieInf = append(s.TieInf, blend([][]mh.Influence{inf[a.V[0]], inf[a.V[1]], inf[a.V[2]]}, a.W[:], root))
	}
	return s
}

// Move skins the guides with bone transforms xf, and sets their out
// directions.
func (s *Strands) Move(xf []mh.Affine) {
	g := s.G
	if len(s.Pts) != len(g.Rest) {
		s.Pts = make([]vec3.T, len(g.Rest))
	}
	for gi, gd := range g.Guides {
		// A guide's points share its influences: one blend of the bones.
		t := s.guideXF(gi, xf)
		for j := range gd.N {
			i := gd.First + j
			s.Pts[i] = t.Apply(g.Rest[i])
		}
	}
	s.head = xf[s.HeadBone].Apply(g.Head)
	s.Normals = hairstyle.Normals(g.Guides, s.Pts, s.head, s.Normals)
	s.TiePts = s.TiePts[:0]
	for ti, t := range g.Ties {
		s.TiePts = append(s.TiePts, blendXF(s.TieInf[ti], xf).Apply(t.Rest))
	}
}

// Simulate takes the last Move's points as the simulation's targets,
// held as loosely as loose says (clothing.DrapeHold.Looseness); the
// first call, or jump, starts it there at rest. Step it, then
// Simulated.
func (s *Strands) Simulate(loose float64, jump bool) {
	if s.Sim == nil {
		s.Sim = hairstyle.NewSim(s.G, s.Pts)
		s.Sim.ResetTies(s.TiePts)
		jump = false
	}
	sim := s.Sim
	if jump {
		sim.Reset(s.Pts)
		sim.ResetTies(s.TiePts)
	}
	copy(sim.Target, s.Pts)
	for ti, t := range s.G.Ties {
		st := &sim.Ties[ti]
		st.Target = s.TiePts[ti]
		// Held by the taut hair between it and the roots: as tightly as
		// hair near them, looser the lower it is tied.
		var down float64
		for _, gi := range t.Guides {
			gd := &s.G.Guides[gi]
			down += float64(gd.TieAt) / float64(gd.N-1)
		}
		if n := float64(len(t.Guides)); n > 0 {
			down /= n
		}
		st.MaxDist, st.Drive = clothing.LooseHold(tieSlack+strandHold*t.Length, strandDrive, down, loose)
	}
	for _, gd := range s.G.Guides {
		l := gd.Seg * float64(gd.N-1)
		for j := 2; j < gd.N; j++ {
			i := gd.First + j
			sim.MaxDist[i], sim.Drive[i] = clothing.LooseHold(strandHold*sim.Along[i], strandDrive, sim.Along[i]/l, loose)
		}
	}
}

// guideXF is guide gi's blend of the bone transforms xf.
func (s *Strands) guideXF(gi int, xf []mh.Affine) mh.Affine { return blendXF(s.Inf[gi], xf) }

// blendXF is the blend of the bone transforms xf by influences inf.
func blendXF(inf []mh.Influence, xf []mh.Affine) mh.Affine {
	var t mh.Affine
	for _, in := range inf {
		b, w := &xf[in.Bone], in.Weight
		for j := range t.R {
			t.R[j] += b.R[j] * w
		}
		t.T = vec3.AddVV(t.T, vec3.MulVS(b.T, w))
	}
	return t
}

// Simulated takes the simulation's points as the guides', for Place.
func (s *Strands) Simulated() {
	copy(s.Pts, s.Sim.X)
	s.Normals = hairstyle.Normals(s.G.Guides, s.Pts, s.head, s.Normals)
}

// Shift moves the guides, simulated on a body posed by from, onto one
// posed by to: each point by how far its rest point moves from the one
// to the other, skinned with its guide. For drawing on a body posed a
// frame or two behind the simulation's.
func (s *Strands) Shift(from, to []mh.Affine) {
	g := s.G
	for gi, gd := range g.Guides {
		a, b := s.guideXF(gi, from), s.guideXF(gi, to)
		for j := range gd.N {
			i := gd.First + j
			s.Pts[i] = vec3.AddVV(s.Pts[i], vec3.SubVV(b.Apply(g.Rest[i]), a.Apply(g.Rest[i])))
		}
	}
	s.head = to[s.HeadBone].Apply(g.Head)
	s.Normals = hairstyle.Normals(g.Guides, s.Pts, s.head, s.Normals)
}

// Place is the cards' vertices on the last Move's guides.
func (s *Strands) Place(out []vec3.T) []vec3.T {
	return s.G.Place(s.Pts, s.Normals, out)
}

// Topology draws group i of the cards over their vertices.
func (s *Strands) Topology(i int) *Topology {
	grp := &s.G.Groups[i]
	return &Topology{Polys: grp.Polys, Src: grp.Src, UVs: grp.UVs, Indices: grp.Indices}
}

// Material is group i's material.
func (s *Strands) Material(i int) fr.Material {
	m := s.G.Groups[i].Melanin
	mat := HairMaterial(HairColor(m[0], m[1]), 1)
	mat.Texture = StrandTexture()
	return mat
}

// StrandTexture is the cards' texture (hairstyle.Texture), made once.
var StrandTexture = sync.OnceValue(func() *image.RGBA { return hairstyle.Texture(strandTextureSize) })

const strandTextureSize = 512

// gpuStrands is a style's deformer and where its frame's words go: the
// guides' points, then their out directions.
type gpuStrands struct {
	d   *fr.Deformer
	at  int
	buf []uint32
}

// newGPUStrands makes s's deformer, emitting group i into meshes[i].
func newGPUStrands(r *fr.Renderer, s *Strands, meshes []*fr.Mesh) (*gpuStrands, error) {
	g := s.G
	f := func(x float32) uint32 { return math.Float32bits(x) }
	n := len(g.Verts)
	rec := make([]uint32, 0, fr.StrandWords*n)
	for _, v := range g.Verts {
		for _, gi := range v.G {
			rec = append(rec, uint32(g.Guides[gi].First))
		}
		rec = append(rec, f(v.W[0]), f(v.W[1]), f(v.W[2]), uint32(v.Seg), f(v.T), f(v.Across), f(v.Out))
	}
	var b words
	recAt := b.u32s(rec...)
	np := len(g.Rest)
	gs := &gpuStrands{at: int(b.space(6 * np))}
	ptsAt := uint32(gs.at)
	out := b.space(3 * n)
	jobs := []fr.Job{{Kind: fr.JobStrand, Count: n, Args: [12]uint32{recAt, ptsAt, ptsAt + uint32(3*np), out}}}
	for i := range g.Groups {
		topo := s.Topology(i)
		ps, pi, pps, ppv := b.polyList(n, topo.Polys, nil)
		src := make([]uint32, len(topo.Src))
		uvs := make([]float64, 0, 2*len(topo.Src))
		for k, v := range topo.Src {
			src[k] = uint32(v)
			uvs = append(uvs, float64(topo.UVs[k][0]), float64(topo.UVs[k][1]))
		}
		srcAt, uvAt := b.u32s(src...), b.f32s(uvs...)
		jobs = append(jobs, fr.Job{Kind: fr.JobEmit, Count: len(topo.Src), Out: meshes[i], Args: [12]uint32{out, ps, pi, pps, ppv, srcAt, uvAt, 1, 0, fr.None}})
	}
	var err error
	if gs.d, err = r.AddDeformer(len(b.w), b.w, jobs); err != nil {
		return nil, err
	}
	return gs, nil
}

// pack lays out a frame's words from s's last Move.
func (g *gpuStrands) pack(s *Strands) {
	g.buf = g.buf[:0]
	for _, vs := range [][]vec3.T{s.Pts, s.Normals} {
		for _, p := range vs {
			g.buf = append(g.buf, math.Float32bits(float32(p[0])), math.Float32bits(float32(p[1])), math.Float32bits(float32(p[2])))
		}
	}
}

// write sends the last pack's words.
func (g *gpuStrands) write(r *fr.Renderer) error { return r.Write(g.d, g.at, g.buf) }

// styled is a figure's grown hairstyle: its strands, meshes and deformer.
type styled struct {
	s      *Strands
	meshes []*fr.Mesh
	gpu    *gpuStrands
}

// addStyle grows style st on the figure and adds its meshes.
func (f *Figure) addStyle(st *hairstyle.Style, proxy *mh.Proxy) error {
	m := f.a.Model
	g, err := hairstyle.Grow(st, StyleBody(m, proxy, f.restSkin, f.joints))
	if err != nil {
		return fmt.Errorf("hairstyle %s: %w", st.Name, err)
	}
	s := NewStrands(g, m.Skeleton, f.skinS.inf, f.root())
	s.FitColliders(HairColliders(f.rd, f.soft, f.head, f.restPose(), nil))
	h := &styled{s: s}
	for i := range g.Groups {
		topo := s.Topology(i)
		mesh, err := f.r.AddMesh(fmt.Sprintf("%s: hairstyle %s, colour %d", f.name, st.Name, i), len(topo.Src), topo.Indices, s.Material(i))
		if err != nil {
			return err
		}
		mesh.Visible = false
		h.meshes = append(h.meshes, mesh)
	}
	if h.gpu, err = newGPUStrands(f.r, s, h.meshes); err != nil {
		return err
	}
	f.style = h
	return nil
}

// TintScalp is skin texture base with the style's regions painted on it
// in their hair's colour, darker (scalpShade), each over as much of the
// skin as its Scalp says: the scalp seen between the cards is the
// hair's.
func TintScalp(base *image.RGBA, st *hairstyle.Style) *image.RGBA {
	n := base.Bounds().Dx()
	out := image.NewRGBA(image.Rect(0, 0, n, n))
	copy(out.Pix, base.Pix)
	cov := st.Painted(n)
	for ri, c := range cov {
		r := &st.Regions[ri]
		if r.Scalp == 0 {
			continue
		}
		col := HairColor(r.Melanin[0], r.Melanin[1])
		for i, a := range c {
			if a == 0 {
				continue
			}
			w := float64(a) * r.Scalp
			for k := range 3 {
				lin := fr.SRGBToLinear(float64(out.Pix[4*i+k]) / 255)
				lin += (scalpShade*col[k] - lin) * w
				out.Pix[4*i+k] = uint8(math.Round(min(max(fr.LinearToSRGB(lin), 0), 1) * 255))
			}
		}
	}
	return out
}

// The scalp under a style is its hair's colour by scalpShade.
const scalpShade = 0.7

// SkinInfluences are the skin's vertices' bone influences: proxy's, or
// the base mesh's body for nil.
func SkinInfluences(m *mh.Model, proxy *mh.Proxy) [][]mh.Influence {
	sk := m.Skeleton
	root := max(sk.Bone("root"), 0)
	if proxy != nil {
		return proxyInfluences(sk, proxy, root)
	}
	inf := make([][]mh.Influence, m.BodyVerts)
	for k := range inf {
		inf[k] = blend(sk.Weights[k:k+1], []float64{1}, root)
	}
	return inf
}

// GrowStrands grows style st on a body: the skin (proxy, or nil for the
// base mesh) with vertices restSkin at rest, and the rest joints.
func GrowStrands(m *mh.Model, proxy *mh.Proxy, restSkin, joints []vec3.T, st *hairstyle.Style) (*Strands, error) {
	g, err := hairstyle.Grow(st, StyleBody(m, proxy, restSkin, joints))
	if err != nil {
		return nil, fmt.Errorf("hairstyle %s: %w", st.Name, err)
	}
	return NewStrands(g, m.Skeleton, SkinInfluences(m, proxy), max(m.Skeleton.Bone("root"), 0)), nil
}
