package main

// Body paint (see clothing.PaintLayer): the worn garments' paint is laid
// over the baked skin on a worker goroutine, which hands back the painted
// texture and the surface texture (paint coverage and gloss) with their
// mip chains, for every skin mesh.

import (
	fr "github.com/ahmedtd/gogames/lib/figurerender"
	"image"
	"image/color"
	"sync"

	"github.com/ahmedtd/gogames/lib/clothing"
)

// paintJob is what the painted skin depends on.
type paintJob struct {
	base     *image.RGBA // the baked skin, sRGB
	patterns []*clothing.Pattern
	serial   int
}

// paintResult is a painted skin: the texture for the UV view, and the
// mip chains to upload.
type paintResult struct {
	albedo      *image.RGBA
	albedoMips  []*image.RGBA
	surfaceMips []*image.RGBA
	painted     bool // anything is painted
}

// painter paints skins on a worker goroutine; only the latest request
// matters.
type painter struct {
	req chan paintJob

	mu     sync.Mutex
	latest *paintResult
	// asked is the serial of the last request, done of the last job
	// finished.
	asked, done int
}

func newPainter() *painter {
	p := &painter{req: make(chan paintJob, 1)}
	go p.run()
	return p
}

func (p *painter) request(j paintJob) {
	p.mu.Lock()
	p.asked++
	j.serial = p.asked
	p.mu.Unlock()
	for {
		select {
		case p.req <- j:
			return
		default:
			select {
			case <-p.req:
			default:
			}
		}
	}
}

// take returns the newest result not yet taken, or nil.
func (p *painter) take() *paintResult {
	p.mu.Lock()
	defer p.mu.Unlock()
	r := p.latest
	p.latest = nil
	return r
}

// pending reports whether the last request is unfinished or its result
// untaken.
func (p *painter) pending() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.done < p.asked || p.latest != nil
}

func (p *painter) run() {
	for j := range p.req {
		r := paint(j)
		p.mu.Lock()
		p.latest, p.done = r, j.serial
		p.mu.Unlock()
	}
}

// paint lays the job's paint over its base.
func paint(j paintJob) *paintResult {
	n := j.base.Bounds().Dx()
	l := clothing.NewPaintLayer(n)
	for _, p := range j.patterns {
		l.Add(p)
	}
	r := &paintResult{albedo: j.base}
	var surface *image.RGBA
	if r.painted = !l.Empty(); r.painted {
		r.albedo, surface = l.Composite(j.base)
	} else {
		surface = image.NewRGBA(image.Rect(0, 0, n, n))
	}
	r.albedoMips = fr.MipChain(r.albedo, true)
	r.surfaceMips = fr.MipChain(surface, false)
	return r
}

// paintKey is what the viewer last asked the painter for.
type paintKey struct {
	base    *image.RGBA
	version int // the wardrobe's
	worn    bool
	edGen   int // the editor's paintGen, or -1
}

// solidSkin is a texture of one colour, linear c, for painting on when
// there is no baked skin.
func solidSkin(n int, c [4]float32) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	px := color.RGBA{
		uint8(255*fr.LinearToSRGB(float64(c[0])) + 0.5),
		uint8(255*fr.LinearToSRGB(float64(c[1])) + 0.5),
		uint8(255*fr.LinearToSRGB(float64(c[2])) + 0.5),
		255,
	}
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = px.R, px.G, px.B, px.A
	}
	return img
}

// requestPaint asks for the skin to be painted again if the base, the
// garments or the edited paint changed.
func (v *viewer) requestPaint() {
	if v.painter == nil || v.paintBase == nil {
		return
	}
	k := paintKey{base: v.paintBase, version: v.wear.version, worn: v.wear.worn, edGen: -1}
	if v.con.ed != nil {
		k.edGen = v.con.ed.paintGen
	}
	if k == v.paintKey {
		return
	}
	v.paintKey = k
	j := paintJob{base: v.paintBase}
	if v.wear.worn {
		// The edited garment as it is now, not as last conformed.
		for i, p := range v.wear.patterns {
			if v.wear.hidden[i] {
				continue
			}
			if i == v.con.slot && v.con.ed != nil {
				p = v.con.ed.pattern()
			}
			j.patterns = append(j.patterns, p)
		}
	}
	v.painter.request(j)
}

// takePaint uploads a painted skin when one is ready.
func (v *viewer) takePaint() error {
	if v.painter == nil {
		return nil
	}
	r := v.painter.take()
	if r == nil {
		return nil
	}
	for _, s := range v.skins {
		if err := v.gpu.UpdateTexture(s.mesh, r.albedoMips); err != nil {
			return err
		}
		if err := v.gpu.UpdateSurface(s.mesh, r.surfaceMips); err != nil {
			return err
		}
	}
	v.con.view.setTexture(r.albedo)
	return nil
}
