package figure

import (
	"fmt"
	"image"
	"math"
	"sync"

	fr "github.com/ahmedtd/gogames/lib/figurerender"
	"github.com/ahmedtd/gogames/lib/hairstyle"
	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// A grown hairstyle (docs/hairstyles.md): its guides are moved each step
// (skinned with the scalp, for now), and its cards are placed on them on
// the GPU (JobStrand), an emit job a colour writing its mesh.

// StyleBody is the body a style grows on: the skin (proxy, or nil for the
// base mesh) at rest, restSkin its vertices, with the head's middle from
// the rest joints.
func StyleBody(m *mh.Model, proxy *mh.Proxy, restSkin, joints []mh.V3) *hairstyle.Body {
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
	b.Head = joints[head.HeadJoint].Add(joints[head.TailJoint]).Scale(0.5)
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
	// last Move.
	Pts, Normals []mh.V3
}

// NewStrands takes grown g on a skin whose vertices have influences inf.
func NewStrands(g *hairstyle.Grown, sk *mh.Skeleton, inf [][]mh.Influence, root int) *Strands {
	s := &Strands{G: g, HeadBone: sk.Bone("head")}
	for _, gd := range g.Guides {
		a := gd.Root
		s.Inf = append(s.Inf, blend([][]mh.Influence{inf[a.V[0]], inf[a.V[1]], inf[a.V[2]]}, a.W[:], root))
	}
	return s
}

// Move skins the guides with bone transforms xf, and sets their out
// directions.
func (s *Strands) Move(xf []mh.Affine) {
	g := s.G
	if len(s.Pts) != len(g.Rest) {
		s.Pts = make([]mh.V3, len(g.Rest))
	}
	for gi, gd := range g.Guides {
		// A guide's points share its influences: one blend of the bones.
		var t mh.Affine
		for _, in := range s.Inf[gi] {
			b, w := &xf[in.Bone], in.Weight
			for j := range t.R {
				t.R[j] += b.R[j] * w
			}
			t.T = t.T.Add(b.T.Scale(w))
		}
		for j := range gd.N {
			i := gd.First + j
			s.Pts[i] = t.Apply(g.Rest[i])
		}
	}
	s.Normals = hairstyle.Normals(g.Guides, s.Pts, xf[s.HeadBone].Apply(g.Head), s.Normals)
}

// Place is the cards' vertices on the last Move's guides.
func (s *Strands) Place(out []mh.V3) []mh.V3 {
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
	mat := HairMaterial(HairColor(m[0], m[1]), 1, false)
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
	for _, vs := range [][]mh.V3{s.Pts, s.Normals} {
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
func GrowStrands(m *mh.Model, proxy *mh.Proxy, restSkin, joints []mh.V3, st *hairstyle.Style) (*Strands, error) {
	g, err := hairstyle.Grow(st, StyleBody(m, proxy, restSkin, joints))
	if err != nil {
		return nil, fmt.Errorf("hairstyle %s: %w", st.Name, err)
	}
	return NewStrands(g, m.Skeleton, SkinInfluences(m, proxy), max(m.Skeleton.Bone("root"), 0)), nil
}
