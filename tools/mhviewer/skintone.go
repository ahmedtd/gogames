package main

import (
	"fmt"
	"image"
	"math"
	"sync"

	"github.com/ahmedtd/gogames/lib/figure"
	sk "github.com/ahmedtd/gogames/lib/skin"
)

// extraFormat shows the skin sliders' values: the pigment offsets as
// factors on the ethnic default.
var extraFormat = map[string]func(float64) string{
	"skin/melanin":    func(v float64) string { return fmt.Sprintf("x%.2f", math.Exp(v)) },
	"skin/hemoglobin": func(v float64) string { return fmt.Sprintf("x%.2f", math.Exp(v)) },
}

// baker bakes skin textures on a worker goroutine; like the morpher, only
// the latest request matters.
type baker struct {
	layers *sk.Layers
	req    chan figure.Tone

	mu     sync.Mutex
	latest *image.RGBA
	tone   figure.Tone // of latest
}

func newBaker(l *sk.Layers) *baker {
	b := &baker{layers: l, req: make(chan figure.Tone, 1)}
	go b.run()
	return b
}

func (b *baker) request(t figure.Tone) {
	for {
		select {
		case b.req <- t:
			return
		default:
			select {
			case <-b.req:
			default:
			}
		}
	}
}

func (b *baker) take() (*image.RGBA, figure.Tone) {
	b.mu.Lock()
	defer b.mu.Unlock()
	img, t := b.latest, b.tone
	b.latest = nil
	return img, t
}

func (b *baker) run() {
	var lut *sk.LUT
	for t := range b.req {
		if lut == nil || lut.Eumelanin != t.Eumelanin || lut.Oxygenation != t.Oxygenation {
			lut = sk.NewLUT(64, t.Eumelanin, t.Oxygenation)
		}
		img := b.layers.Bake(t.Appearance, lut)
		b.mu.Lock()
		b.latest, b.tone = img, t
		b.mu.Unlock()
	}
}
