package main

import (
	"context"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"slices"
	"strconv"
	"strings"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// capture renders the body offscreen at w x h (the 3D view only) and reads
// it back.
func (r *renderer) capture(format gputypes.TextureFormat, w, h int, cam *orbitCamera) (*image.RGBA, error) {
	tex, err := r.device.CreateTexture(&wgpu.TextureDescriptor{
		Label:         "capture",
		Size:          wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1},
		MipLevelCount: 1,
		SampleCount:   1,
		Dimension:     gputypes.TextureDimension2D,
		Format:        format,
		Usage:         gputypes.TextureUsageRenderAttachment | gputypes.TextureUsageCopySrc,
	})
	if err != nil {
		return nil, err
	}
	defer tex.Release()
	view, err := r.device.CreateTextureView(tex, nil)
	if err != nil {
		return nil, err
	}
	defer view.Release()

	stride := (w*4 + 255) / 256 * 256
	size := uint64(stride * h)
	buf, err := r.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "capture readback", Size: size, Usage: wgpu.BufferUsageMapRead | wgpu.BufferUsageCopyDst,
	})
	if err != nil {
		return nil, err
	}
	defer buf.Release()

	enc, err := r.device.CreateCommandEncoder(&wgpu.CommandEncoderDescriptor{Label: "capture"})
	if err != nil {
		return nil, err
	}
	if err := r.draw(enc, view, w, h, viewport{0, 0, float32(w), float32(h)}, cam); err != nil {
		return nil, err
	}
	enc.CopyTextureToBuffer(tex, buf, []wgpu.BufferTextureCopy{{
		BufferLayout: wgpu.ImageDataLayout{BytesPerRow: uint32(stride), RowsPerImage: uint32(h)},
		TextureBase:  wgpu.ImageCopyTexture{Texture: tex, Aspect: gputypes.TextureAspectAll},
		Size:         wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1},
	}})
	cmd, err := enc.Finish()
	if err != nil {
		return nil, err
	}
	if _, err := r.queue.Submit(cmd); err != nil {
		return nil, err
	}
	if err := buf.Map(context.Background(), wgpu.MapModeRead, 0, size); err != nil {
		return nil, err
	}
	defer buf.Unmap()
	mr, err := buf.MappedRange(0, size)
	if err != nil {
		return nil, err
	}
	src := mr.Bytes()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	bgra := format == gputypes.TextureFormatBGRA8Unorm || format == gputypes.TextureFormatBGRA8UnormSrgb
	for y := range h {
		row := src[y*stride : y*stride+4*w]
		dst := img.Pix[y*img.Stride : y*img.Stride+4*w]
		copy(dst, row)
		if bgra {
			for x := 0; x < 4*w; x += 4 {
				dst[x], dst[x+2] = dst[x+2], dst[x]
			}
		}
		for x := 3; x < 4*w; x += 4 {
			dst[x] = 255
		}
	}
	return img, nil
}

// saveCapture renders the view, puts the panel beside it, and writes a PNG.
func (v *viewer) saveCapture(format gputypes.TextureFormat, fbH int) error {
	const viewW = 900
	img, err := v.gpu.capture(format, viewW, fbH, &v.cam)
	if err != nil {
		return fmt.Errorf("capture: %w", err)
	}
	v.panel.dirty = true
	v.panel.render(v.vals, v.baseline)
	pw := v.panel.width()
	out := image.NewRGBA(image.Rect(0, 0, viewW+pw, fbH))
	draw.Draw(out, img.Bounds(), img, image.Point{}, draw.Src)
	draw.Draw(out, image.Rect(viewW, 0, viewW+pw, fbH), v.panel.img, image.Point{}, draw.Src)
	f, err := os.Create(v.captureTo)
	if err != nil {
		return err
	}
	if err := png.Encode(f, out); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// parseSettings reads "id=value,id=value" slider settings.
func parseSettings(p *panel, vals mh.Values, s string) error {
	if s == "" {
		return nil
	}
	for _, kv := range strings.Split(s, ",") {
		k, val, ok := strings.Cut(kv, "=")
		if !ok {
			return fmt.Errorf("setting %q: want id=value", kv)
		}
		i := slices.IndexFunc(p.all(), func(m *mh.Modifier) bool { return m.ID == k })
		if i < 0 {
			return fmt.Errorf("unknown slider %q", k)
		}
		x, err := strconv.ParseFloat(val, 64)
		if err != nil {
			return fmt.Errorf("setting %q: %w", kv, err)
		}
		p.set(vals, p.all()[i], x)
	}
	return nil
}
