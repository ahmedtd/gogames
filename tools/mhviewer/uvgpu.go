package main

// The UV view on the GPU: its own imui renderer, drawing the view's draw
// list into a texture the UI's renderer shows.

import (
	"image"

	"github.com/ahmedtd/gogames/lib/imui"
	"github.com/ahmedtd/gogames/lib/imui/wgpuimui"
	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// uvTarget is the UV view's GPU state.
type uvTarget struct {
	// r draws the view. Its target is RGBA8Unorm, not sRGB, so that it
	// blends in sRGB like the rest of the UI's colours were chosen for.
	r *wgpuimui.Renderer
	// The view's texture, and its ID in the UI's renderer.
	tex  *wgpu.Texture
	view *wgpu.TextureView
	w, h int
	id   imui.TextureID
	// The skin texture, and the image and generation last uploaded.
	skin          srcTexture
	skinImg       *image.RGBA
	skinGen       int
	stripes, gaps srcTexture
	pending       bool // the draw list is newer than the texture
}

// srcTexture is a texture the UV view's renderer draws from.
type srcTexture struct {
	tex  *wgpu.Texture
	w, h int
	id   imui.TextureID
}

// syncUV rebuilds the UV view's draw list when it changed, for drawFrame
// to render, and readies the textures it uses.
func (v *viewer) syncUV(fbW, fbH int) error {
	c := &v.con
	_, _, w := v.layout(fbW, fbH)
	if c.ed == nil || w <= 0 {
		return nil
	}
	h := fbH
	t := &c.gpu
	c.view.resize(w, h)
	c.ed.scale = c.view.scale
	dev, q := v.gpu.Device(), v.gpu.Queue()
	if t.r == nil {
		var err error
		if t.r, err = wgpuimui.New(dev, q, gputypes.TextureFormatRGBA8Unorm); err != nil {
			return err
		}
		stripes, gaps := hatchTextures()
		if err := t.upload(dev, q, &t.stripes, stripes); err != nil {
			return err
		}
		if err := t.upload(dev, q, &t.gaps, gaps); err != nil {
			return err
		}
		c.view.stripeID, c.view.gapID = t.stripes.id, t.gaps.id
	}
	redraw := c.ed.redraw || t.tex == nil || t.w != w || t.h != h
	if img := c.view.tex; img != nil && (img != t.skinImg || c.view.texGen != t.skinGen) {
		if err := t.upload(dev, q, &t.skin, img); err != nil {
			return err
		}
		c.view.skinID = t.skin.id
		t.skinImg, t.skinGen, redraw = img, c.view.texGen, true
	}
	if t.tex == nil || t.w != w || t.h != h {
		tex, view, err := newTexture(dev, "uv view", w, h, gputypes.TextureUsageRenderAttachment)
		if err != nil {
			return err
		}
		if c.uvID == 0 {
			c.uvID, err = v.uiR.RegisterTexture(view)
		} else {
			err = v.uiR.SetTexture(c.uvID, view)
		}
		if err != nil {
			view.Release()
			tex.Release()
			return err
		}
		if t.tex != nil {
			t.view.Release()
			t.tex.Release()
		}
		t.tex, t.view, t.w, t.h = tex, view, w, h
	}
	if redraw {
		c.view.draw(c.ed)
		c.ed.redraw = false
		t.pending = true
	}
	return nil
}

// renderUV draws the UV view's list into its texture, if it is newer.
func (v *viewer) renderUV(enc *wgpu.CommandEncoder) error {
	t := &v.con.gpu
	if !t.pending || !v.con.on {
		return nil
	}
	t.pending = false
	bg := uvBG
	clear := gputypes.Color{R: float64(bg.R) / 255, G: float64(bg.G) / 255, B: float64(bg.B) / 255, A: 1}
	return t.r.Render(enc, t.view, t.w, t.h, &v.con.view.dl, v.ui.Font(), &clear)
}

// upload puts img in st, making its texture (or remaking it at img's
// size) and registering it with the UV view's renderer as needed.
func (t *uvTarget) upload(dev *wgpu.Device, q *wgpu.Queue, st *srcTexture, img *image.RGBA) error {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if st.tex == nil || st.w != w || st.h != h {
		tex, view, err := newTexture(dev, "uv view source", w, h, gputypes.TextureUsageCopyDst)
		if err != nil {
			return err
		}
		if st.id == 0 {
			st.id, err = t.r.RegisterTexture(view)
		} else {
			err = t.r.SetTexture(st.id, view)
		}
		view.Release() // the renderer's bind group holds it
		if err != nil {
			tex.Release()
			return err
		}
		if st.tex != nil {
			st.tex.Release()
		}
		st.tex, st.w, st.h = tex, w, h
	}
	return q.WriteTexture(
		&wgpu.ImageCopyTexture{Texture: st.tex, Aspect: gputypes.TextureAspectAll},
		img.Pix,
		&wgpu.ImageDataLayout{BytesPerRow: uint32(img.Stride), RowsPerImage: uint32(h)},
		&wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1},
	)
}

// newTexture makes a w x h RGBA8Unorm texture the UI's renderers can
// sample (they take its bytes as sRGB), with the extra usage.
func newTexture(dev *wgpu.Device, label string, w, h int, usage gputypes.TextureUsage) (*wgpu.Texture, *wgpu.TextureView, error) {
	tex, err := dev.CreateTexture(&wgpu.TextureDescriptor{
		Label:         label,
		Size:          wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1},
		MipLevelCount: 1,
		SampleCount:   1,
		Dimension:     gputypes.TextureDimension2D,
		Format:        gputypes.TextureFormatRGBA8Unorm,
		Usage:         gputypes.TextureUsageTextureBinding | usage,
	})
	if err != nil {
		return nil, nil, err
	}
	view, err := dev.CreateTextureView(tex, nil)
	if err != nil {
		tex.Release()
		return nil, nil, err
	}
	return tex, view, nil
}
