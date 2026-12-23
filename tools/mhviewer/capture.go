package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// capture renders a w x h frame offscreen with draw and reads it back.
func (r *renderer) capture(w, h int, draw func(*wgpu.CommandEncoder, *wgpu.TextureView) error) (*image.RGBA, error) {
	format := r.format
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
	if err := draw(enc, view); err != nil {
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

// captureWidth is a -capture frame's width: 900 pixels of body beside
// the panel, or in construction mode 1500 (the layout gives the body
// 2/5 of them, the UV view the rest).
func (v *viewer) captureWidth() (int, error) {
	scale := v.uiScale
	if scale <= 0 {
		scale = 1
	}
	if err := v.ui.SetScale(float32(scale)); err != nil {
		return 0, err
	}
	w := 900
	if v.con.on && v.con.ed != nil {
		w = 1500
	}
	return w + v.panel.width(v.ui), nil
}

// saveCapture renders a frame and writes a PNG.
func (v *viewer) saveCapture(fbW, fbH int) error {
	// Again, for status lines that tell of this frame's results.
	v.buildUI(fbW, fbH, nil)
	out, err := v.gpu.capture(fbW, fbH, func(enc *wgpu.CommandEncoder, view *wgpu.TextureView) error {
		return v.drawFrame(enc, view, fbW, fbH)
	})
	if err != nil {
		return fmt.Errorf("capture: %w", err)
	}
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

// runHeadless renders without a window for -capture: it makes its own GPU
// device, runs frames until the capture is ready (saveCapture exits), and
// gives up after a few minutes.
func (v *viewer) runHeadless(height int) error {
	instance, err := wgpu.CreateInstance(&wgpu.InstanceDescriptor{Backends: wgpu.BackendsVulkan})
	if err != nil {
		return fmt.Errorf("headless: %w", err)
	}
	defer instance.Release()
	adapter, err := instance.RequestAdapter(nil)
	if err != nil {
		return fmt.Errorf("headless: %w", err)
	}
	defer adapter.Release()
	device, err := adapter.RequestDevice(nil)
	if err != nil {
		return fmt.Errorf("headless: %w", err)
	}
	defer device.Release()
	if err := v.initGPU(device, device.Queue(), gputypes.TextureFormatBGRA8UnormSrgb); err != nil {
		return err
	}
	v.devScale = 1
	const dt = 1.0 / 60
	for start := time.Now(); time.Since(start) < 5*time.Minute; time.Sleep(5 * time.Millisecond) {
		w, err := v.captureWidth()
		if err != nil {
			return err
		}
		if _, err := v.update(w, height, dt, nil); err != nil {
			return err
		}
	}
	return errors.New("headless: the capture never became ready")
}
