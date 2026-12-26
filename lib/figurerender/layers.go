package figurerender

import (
	"fmt"
	"image"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// layerArray is a 2D texture array, every layer size x size with a full
// mip chain, that the meshes' textures share, a layer each (the ray
// tracer's shader can't pick one of many textures). Layer 0 is a solid
// default for the meshes without one. It grows as layers are needed.
type layerArray struct {
	r      *Renderer
	label  string
	format gputypes.TextureFormat
	srgb   bool
	size   int
	def    [4]uint8 // layer 0's colour
	tex    *wgpu.Texture
	view   *wgpu.TextureView
	cap    int   // layers
	next   int   // the first never used
	free   []int // released
	gen    int   // counts textures, for bind groups to follow
}

func newLayerArray(r *Renderer, label string, format gputypes.TextureFormat, srgb bool, size int, def [4]uint8) (*layerArray, error) {
	a := &layerArray{r: r, label: label, format: format, srgb: srgb, size: size, def: def}
	if err := a.grow(4); err != nil {
		return nil, err
	}
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	copy(img.Pix, def[:])
	if _, err := a.add(img); err != nil {
		return nil, err
	}
	return a, nil
}

// grow makes the array n layers, keeping those it has.
func (a *layerArray) grow(n int) error {
	levels := uint32(mipLevels(image.Pt(a.size, a.size)))
	tex, err := a.r.device.CreateTexture(&wgpu.TextureDescriptor{
		Label:         a.label,
		Size:          wgpu.Extent3D{Width: uint32(a.size), Height: uint32(a.size), DepthOrArrayLayers: uint32(n)},
		MipLevelCount: levels,
		SampleCount:   1,
		Dimension:     gputypes.TextureDimension2D,
		Format:        a.format,
		Usage:         gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopyDst | gputypes.TextureUsageCopySrc,
	})
	if err != nil {
		return fmt.Errorf("%s: %w", a.label, err)
	}
	view, err := a.r.device.CreateTextureView(tex, &wgpu.TextureViewDescriptor{
		Label: a.label, Format: a.format, Dimension: gputypes.TextureViewDimension2DArray,
		Aspect: gputypes.TextureAspectAll, MipLevelCount: levels, ArrayLayerCount: uint32(n),
	})
	if err != nil {
		tex.Release()
		return err
	}
	if a.tex != nil && a.next > 0 {
		enc, err := a.r.device.CreateCommandEncoder(&wgpu.CommandEncoderDescriptor{Label: a.label + " growth"})
		if err != nil {
			return err
		}
		var regions []wgpu.TextureCopy
		for l := range levels {
			s := uint32(max(1, a.size>>l))
			regions = append(regions, wgpu.TextureCopy{
				Source:      wgpu.ImageCopyTexture{Texture: a.tex, MipLevel: l, Aspect: gputypes.TextureAspectAll},
				Destination: wgpu.ImageCopyTexture{Texture: tex, MipLevel: l, Aspect: gputypes.TextureAspectAll},
				Size:        wgpu.Extent3D{Width: s, Height: s, DepthOrArrayLayers: uint32(a.next)},
			})
		}
		enc.CopyTextureToTexture(a.tex, tex, regions)
		cmd, err := enc.Finish()
		if err != nil {
			return err
		}
		if _, err := a.r.queue.Submit(cmd); err != nil {
			return err
		}
	}
	if a.tex != nil {
		old, oldView := a.tex, a.view
		a.r.retire(func() { oldView.Release(); old.Release() })
	}
	a.tex, a.view, a.cap = tex, view, n
	a.gen++
	return nil
}

// add puts img in a layer, scaled to the array's size, and returns it.
func (a *layerArray) add(img *image.RGBA) (int, error) {
	var layer int
	switch {
	case len(a.free) > 0:
		layer = a.free[len(a.free)-1]
		a.free = a.free[:len(a.free)-1]
	default:
		if a.next == a.cap {
			if err := a.grow(2 * a.cap); err != nil {
				return 0, err
			}
		}
		layer = a.next
		a.next++
	}
	if err := a.write(layer, MipChain(fitImage(img, a.size, a.srgb), a.srgb)); err != nil {
		a.free = append(a.free, layer)
		return 0, err
	}
	return layer, nil
}

// write replaces a layer with a mip chain (from MipChain); one of
// another size is scaled to the array's.
func (a *layerArray) write(layer int, mips []*image.RGBA) error {
	if mips[0].Bounds().Dx() != a.size || mips[0].Bounds().Dy() != a.size {
		mips = MipChain(fitImage(mips[0], a.size, a.srgb), a.srgb)
	}
	for l, m := range mips {
		w, h := m.Bounds().Dx(), m.Bounds().Dy()
		if err := a.r.queue.WriteTexture(
			&wgpu.ImageCopyTexture{Texture: a.tex, MipLevel: uint32(l), Origin: wgpu.Origin3D{Z: uint32(layer)}, Aspect: gputypes.TextureAspectAll},
			m.Pix,
			&wgpu.ImageDataLayout{BytesPerRow: uint32(4 * w), RowsPerImage: uint32(h)},
			&wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1},
		); err != nil {
			return fmt.Errorf("%s layer %d mip %d: %w", a.label, layer, l, err)
		}
	}
	return nil
}

// release gives a layer back; layer 0 is kept.
func (a *layerArray) release(layer int) {
	if layer > 0 {
		a.free = append(a.free, layer)
	}
}

// fitImage is img scaled to size x size: down through its mip chain to
// the smallest level at least that size, then bilinearly, in linear
// light if srgb, or by copying texels when size is a multiple of its. An
// image of that size is returned as it is.
func fitImage(img *image.RGBA, size int, srgb bool) *image.RGBA {
	b := img.Bounds()
	if b.Dx() == size && b.Dy() == size && b.Min == (image.Point{}) {
		return img
	}
	src := img
	if b.Dx() > size || b.Dy() > size {
		for _, m := range MipChain(img, srgb) {
			if m.Bounds().Dx() < size || m.Bounds().Dy() < size {
				break
			}
			src = m
		}
	}
	if src.Bounds().Min != (image.Point{}) {
		src = MipChain(src, srgb)[0] // at the origin
	}
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	if size%sw == 0 && size%sh == 0 {
		// Scaled up a whole number of times, texels are copied, so the
		// mip chain reaches the image itself.
		out := image.NewRGBA(image.Rect(0, 0, size, size))
		for y := range size {
			for x := range size {
				copy(out.Pix[y*out.Stride+4*x:][:4], src.Pix[(y*sh/size)*src.Stride+4*(x*sw/size):])
			}
		}
		return out
	}
	var toLin [256]float64
	for i := range toLin {
		toLin[i] = float64(i) / 255
		if srgb {
			toLin[i] = SRGBToLinear(toLin[i])
		}
	}
	at := func(x, y, c int) float64 {
		x, y = min(max(x, 0), sw-1), min(max(y, 0), sh-1)
		v := src.Pix[y*src.Stride+4*x+c]
		if c == 3 {
			return float64(v) / 255
		}
		return toLin[v]
	}
	out := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		fy := (float64(y)+0.5)*float64(sh)/float64(size) - 0.5
		y0 := int(fy)
		if fy < 0 {
			y0 = -1
		}
		ty := fy - float64(y0)
		for x := range size {
			fx := (float64(x)+0.5)*float64(sw)/float64(size) - 0.5
			x0 := int(fx)
			if fx < 0 {
				x0 = -1
			}
			tx := fx - float64(x0)
			for c := range 4 {
				v := (1-ty)*((1-tx)*at(x0, y0, c)+tx*at(x0+1, y0, c)) + ty*((1-tx)*at(x0, y0+1, c)+tx*at(x0+1, y0+1, c))
				if c < 3 && srgb {
					v = LinearToSRGB(v)
				}
				out.Pix[y*out.Stride+4*x+c] = uint8(min(max(v, 0), 1)*255 + 0.5)
			}
		}
	}
	return out
}
