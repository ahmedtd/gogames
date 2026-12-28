package main

// Body paint (see clothing.PaintLayer): the worn garments' paint is laid
// over the baked skin on a worker goroutine, which hands back the painted
// texture and the surface texture (paint coverage and gloss) with their
// mip chains, for every skin mesh.

import (
	"github.com/ahmedtd/gogames/lib/figure"
	"github.com/ahmedtd/gogames/lib/hairstyle"
	"image"
	"sync"

	"github.com/ahmedtd/gogames/lib/clothing"
)

// paintJob is what the painted skin depends on.
type paintJob struct {
	base     *image.RGBA // the baked skin, sRGB
	patterns []*clothing.Pattern
	// style, a grown hairstyle, tints the scalp under its regions.
	style  *hairstyle.Style
	serial int
}

// painter paints skins on a worker goroutine; only the latest request
// matters.
type painter struct {
	req chan paintJob

	mu     sync.Mutex
	latest *figure.Painted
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
func (p *painter) take() *figure.Painted {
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
		base := j.base
		if j.style != nil {
			base = figure.TintScalp(base, j.style)
		}
		r := figure.Paint(base, j.patterns)
		p.mu.Lock()
		p.latest, p.done = r, j.serial
		p.mu.Unlock()
	}
}

// paintKey is what the viewer last asked the painter for.
type paintKey struct {
	base    *image.RGBA
	version int // the wardrobe's
	worn    bool
	edGen   int // the editor's paintGen, or -1
	style   *hairstyle.Style
}

func (v *viewer) requestPaint() {
	if v.painter == nil || v.paintBase == nil {
		return
	}
	k := paintKey{base: v.paintBase, version: v.wear.version, worn: v.wear.worn, edGen: -1, style: v.hair.grown.worn()}
	if v.con.ed != nil {
		k.edGen = v.con.ed.paintGen
	}
	if k == v.paintKey {
		return
	}
	v.paintKey = k
	j := paintJob{base: v.paintBase, style: v.hair.grown.worn()}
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
		if err := v.gpu.UpdateTexture(s.mesh, r.AlbedoMips); err != nil {
			return err
		}
		if err := v.gpu.UpdateSurface(s.mesh, r.SurfaceMips); err != nil {
			return err
		}
	}
	v.con.view.setTexture(r.Albedo)
	return nil
}
