package figurerender

import (
	"context"
	"fmt"
	"image"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// HeadlessDevice makes a Vulkan device without a window, for Capture,
// asking for ray queries where the adapter has them. release frees it.
func HeadlessDevice() (device *wgpu.Device, release func(), err error) {
	instance, err := wgpu.CreateInstance(&wgpu.InstanceDescriptor{Backends: wgpu.BackendsVulkan})
	if err != nil {
		return nil, nil, fmt.Errorf("headless: %w", err)
	}
	adapter, err := instance.RequestAdapter(nil)
	if err != nil {
		instance.Release()
		return nil, nil, fmt.Errorf("headless: %w", err)
	}
	var features gputypes.Features
	if adapter.Features().Contains(gputypes.FeatureRayQuery) {
		features = gputypes.Features(gputypes.FeatureRayQuery)
	}
	device, err = adapter.RequestDevice(&wgpu.DeviceDescriptor{RequiredFeatures: features})
	if err != nil {
		adapter.Release()
		instance.Release()
		return nil, nil, fmt.Errorf("headless: %w", err)
	}
	return device, func() {
		device.Release()
		adapter.Release()
		instance.Release()
	}, nil
}

// Capture renders a w x h frame offscreen with draw (which might call
// Draw) and reads it back, opaque.
func (r *Renderer) Capture(w, h int, draw func(*wgpu.CommandEncoder, *wgpu.TextureView) error) (*image.RGBA, error) {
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
