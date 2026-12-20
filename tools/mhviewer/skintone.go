package main

import (
	"fmt"
	"image"
	"math"
	"sync"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	sk "github.com/ahmedtd/gogames/lib/skin"
)

// Skin colour sliders. They live in the viewer's Values beside the
// modifiers, under skin/ IDs; the body's gender, age and ethnicity come
// from the macro modifiers.
var skinSliders = []mh.Modifier{
	{ID: "skin/melanin", Label: "Melanin", Section: "pigment", Kind: mh.KindBipolar, Min: -2.5, Max: 2.5},
	{ID: "skin/hemoglobin", Label: "Blood", Section: "pigment", Kind: mh.KindBipolar, Min: -2, Max: 2},
	{ID: "skin/eumelanin", Label: "Eumelanin fraction", Section: "pigment", Kind: mh.KindUnipolar, Min: 0, Max: 1, Default: sk.DefaultEumelanin},
	{ID: "skin/oxygenation", Label: "Blood oxygenation", Section: "pigment", Kind: mh.KindUnipolar, Min: 0.3, Max: 1, Default: sk.DefaultOxygenation},
	{ID: "skin/variation", Label: "Regional variation", Section: "maps", Kind: mh.KindUnipolar, Min: 0, Max: 2, Default: 1},
	{ID: "skin/detail", Label: "Detail", Section: "maps", Kind: mh.KindUnipolar, Min: 0, Max: 2, Default: 1},
}

func init() {
	for i := range skinSliders {
		skinSliders[i].Tab = "Skin"
	}
}

// extraFormat shows the skin sliders' values: the pigment offsets as
// factors on the ethnic default.
var extraFormat = map[string]func(float64) string{
	"skin/melanin":    func(v float64) string { return fmt.Sprintf("x%.2f", math.Exp(v)) },
	"skin/hemoglobin": func(v float64) string { return fmt.Sprintf("x%.2f", math.Exp(v)) },
}

// skinTone is what the baked texture depends on.
type skinTone struct {
	app                    sk.Appearance
	eumelanin, oxygenation float64
}

func toneOf(mods *mh.Modifiers, v mh.Values) skinTone {
	get := func(id string) float64 {
		for i := range skinSliders {
			if skinSliders[i].ID == id {
				return v.Value(&skinSliders[i])
			}
		}
		panic("no skin slider " + id)
	}
	m := mods.Macro(v)
	return skinTone{
		app: sk.Appearance{
			Male: m.Gender, AgeYears: ageYears(m.Age),
			African: m.African, Asian: m.Asian, Caucasian: m.Caucasian,
			Melanin: get("skin/melanin"), Hemoglobin: get("skin/hemoglobin"),
			Variation: get("skin/variation"), Detail: get("skin/detail"),
		},
		eumelanin:   get("skin/eumelanin"),
		oxygenation: get("skin/oxygenation"),
	}
}

// baker bakes skin textures on a worker goroutine; like the morpher, only
// the latest request matters.
type baker struct {
	layers *sk.Layers
	req    chan skinTone

	mu     sync.Mutex
	latest *image.RGBA
	tone   skinTone // of latest
}

func newBaker(l *sk.Layers) *baker {
	b := &baker{layers: l, req: make(chan skinTone, 1)}
	go b.run()
	return b
}

func (b *baker) request(t skinTone) {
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

func (b *baker) take() (*image.RGBA, skinTone) {
	b.mu.Lock()
	defer b.mu.Unlock()
	img, t := b.latest, b.tone
	b.latest = nil
	return img, t
}

func (b *baker) run() {
	var lut *sk.LUT
	for t := range b.req {
		if lut == nil || lut.Eumelanin != t.eumelanin || lut.Oxygenation != t.oxygenation {
			lut = sk.NewLUT(64, t.eumelanin, t.oxygenation)
		}
		img := b.layers.Bake(t.app, lut)
		b.mu.Lock()
		b.latest, b.tone = img, t
		b.mu.Unlock()
	}
}
