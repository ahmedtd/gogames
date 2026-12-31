package wgpuimui

import (
	"context"
	"image"
	"image/color"
	"testing"

	"github.com/ahmedtd/gogames/lib/assets/departuremonofont"
	"github.com/ahmedtd/gogames/lib/datadir"
	"github.com/ahmedtd/gogames/lib/imui"
	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	"golang.org/x/image/font/opentype"
)

// softwareDevice opens wgpu's Pure Go software adapter.
func softwareDevice(t *testing.T) *wgpu.Device {
	t.Helper()
	inst, err := wgpu.CreateInstance(&wgpu.InstanceDescriptor{Backends: gputypes.BackendsSoftware})
	if err != nil {
		t.Skipf("no software instance: %v", err)
	}
	t.Cleanup(inst.Release)
	ad, err := inst.RequestAdapter(&wgpu.RequestAdapterOptions{ForceFallbackAdapter: true})
	if err != nil {
		t.Skipf("no software adapter: %v", err)
	}
	t.Cleanup(ad.Release)
	dev, err := ad.RequestDevice(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dev.Release)
	return dev
}

// render draws one frame of ui, with input in, into a w x h texture of
// format and reads it back.
func render(t *testing.T, dev *wgpu.Device, format gputypes.TextureFormat, w, h int, c *imui.Context, in imui.Input, ui func(r *Renderer)) *image.RGBA {
	t.Helper()
	r, err := New(dev, dev.Queue(), format)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Release()
	tex, err := dev.CreateTexture(&wgpu.TextureDescriptor{
		Label: "target", Size: wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1},
		MipLevelCount: 1, SampleCount: 1, Dimension: gputypes.TextureDimension2D, Format: format,
		Usage: gputypes.TextureUsageRenderAttachment | gputypes.TextureUsageCopySrc,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer tex.Release()
	view, err := dev.CreateTextureView(tex, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer view.Release()

	c.NewFrame(in, float32(w), float32(h))
	ui(r)
	dl := c.EndFrame()

	stride := (w*4 + 255) / 256 * 256
	size := uint64(stride * h)
	buf, err := dev.CreateBuffer(&wgpu.BufferDescriptor{Label: "readback", Size: size, Usage: wgpu.BufferUsageMapRead | wgpu.BufferUsageCopyDst})
	if err != nil {
		t.Fatal(err)
	}
	defer buf.Release()
	enc, err := dev.CreateCommandEncoder(&wgpu.CommandEncoderDescriptor{Label: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Render(enc, view, w, h, dl, c.Font(), &gputypes.Color{R: 1, G: 0, B: 1, A: 1}); err != nil {
		t.Fatal(err)
	}
	enc.CopyTextureToBuffer(tex, buf, []wgpu.BufferTextureCopy{{
		BufferLayout: wgpu.ImageDataLayout{BytesPerRow: uint32(stride), RowsPerImage: uint32(h)},
		TextureBase:  wgpu.ImageCopyTexture{Texture: tex, Aspect: gputypes.TextureAspectAll},
		Size:         wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1},
	}})
	cmd, err := enc.Finish()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dev.Queue().Submit(cmd); err != nil {
		t.Fatal(err)
	}
	if err := buf.Map(context.Background(), wgpu.MapModeRead, 0, size); err != nil {
		t.Fatal(err)
	}
	defer buf.Unmap()
	mr, err := buf.MappedRange(0, size)
	if err != nil {
		t.Fatal(err)
	}
	src := mr.Bytes()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		copy(img.Pix[y*img.Stride:y*img.Stride+4*w], src[y*stride:])
	}
	return img
}

func newContext(t *testing.T) *imui.Context {
	dataDir, err := datadir.Find()
	if err != nil {
		t.Fatal(err)
	}
	otf, err := departuremonofont.LoadOTF(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	f, err := opentype.Parse(otf)
	if err != nil {
		t.Fatal(err)
	}
	c, err := imui.New(imui.FontConfig{Font: f, Size: 11, Pixel: true})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func near(a, b color.RGBA) bool {
	d := func(x, y uint8) int { return max(int(x)-int(y), int(y)-int(x)) }
	return d(a.R, b.R) <= 2 && d(a.G, b.G) <= 2 && d(a.B, b.B) <= 2
}

func TestRender(t *testing.T) {
	dev := softwareDevice(t)
	c := newContext(t)
	var btn imui.Rect
	for _, format := range []gputypes.TextureFormat{gputypes.TextureFormatRGBA8Unorm, gputypes.TextureFormatRGBA8UnormSrgb} {
		t.Run(format.String(), func(t *testing.T) {
			img := render(t, dev, format, 160, 80, c, imui.Input{}, func(*Renderer) {
				c.Begin("w", imui.Rect{X0: 0, Y0: 0, X1: 120, Y1: 80}, 0)
				c.Button("Hello")
				btn = c.LastItem().Rect
				c.End()
			})
			st := c.Style.Colors
			if got := img.RGBAAt(140, 40); !near(got, color.RGBA{255, 0, 255, 255}) {
				t.Errorf("outside the window: %v, want the clear color", got)
			}
			if got := img.RGBAAt(2, 70); !near(got, st.WindowBg) {
				t.Errorf("window: %v, want %v", got, st.WindowBg)
			}
			if got := img.RGBAAt(int(btn.X0)+1, int(btn.Y0)+1); !near(got, st.Frame) {
				t.Errorf("button corner: %v, want %v", got, st.Frame)
			}
			// Some of the label is text colored.
			text := 0
			for y := int(btn.Y0); y < int(btn.Y1); y++ {
				for x := int(btn.X0); x < int(btn.X1); x++ {
					if near(img.RGBAAt(x, y), st.Text) {
						text++
					}
				}
			}
			if text < 20 {
				t.Errorf("%d text pixels in the button", text)
			}
		})
	}
}

func TestRenderImageAndClip(t *testing.T) {
	dev := softwareDevice(t)
	c := newContext(t)
	// A 4x4 texture: red left half, blue right.
	src := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			col := color.RGBA{255, 0, 0, 255}
			if x >= 2 {
				col = color.RGBA{0, 0, 255, 255}
			}
			src.SetRGBA(x, y, col)
		}
	}
	tex, err := dev.CreateTexture(&wgpu.TextureDescriptor{
		Label: "img", Size: wgpu.Extent3D{Width: 4, Height: 4, DepthOrArrayLayers: 1},
		MipLevelCount: 1, SampleCount: 1, Dimension: gputypes.TextureDimension2D, Format: gputypes.TextureFormatRGBA8Unorm,
		Usage: gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopyDst,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer tex.Release()
	if err := dev.Queue().WriteTexture(&wgpu.ImageCopyTexture{Texture: tex, Aspect: gputypes.TextureAspectAll}, src.Pix,
		&wgpu.ImageDataLayout{BytesPerRow: 16, RowsPerImage: 4}, &wgpu.Extent3D{Width: 4, Height: 4, DepthOrArrayLayers: 1}); err != nil {
		t.Fatal(err)
	}
	view, err := dev.CreateTextureView(tex, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer view.Release()

	img := render(t, dev, gputypes.TextureFormatRGBA8Unorm, 64, 64, c, imui.Input{}, func(r *Renderer) {
		id, err := r.RegisterTexture(view)
		if err != nil {
			t.Fatal(err)
		}
		dl := c.DrawList()
		dl.PushClip(imui.Rect{X0: 0, Y0: 0, X1: 64, Y1: 32})
		dl.Image(id, imui.Rect{X0: 0, Y0: 0, X1: 64, Y1: 64}, 0, 0, 4, 4, color.RGBA{255, 255, 255, 255})
		dl.PopClip()
	})
	if got := img.RGBAAt(10, 10); !near(got, color.RGBA{255, 0, 0, 255}) {
		t.Errorf("left: %v", got)
	}
	if got := img.RGBAAt(50, 10); !near(got, color.RGBA{0, 0, 255, 255}) {
		t.Errorf("right: %v", got)
	}
	if got := img.RGBAAt(10, 50); !near(got, color.RGBA{255, 0, 255, 255}) {
		t.Errorf("below the clip: %v, want the clear color", got)
	}
}

func TestRenderShapes(t *testing.T) {
	dev := softwareDevice(t)
	c := newContext(t)
	// A 2x2 texture, red on the left column and blue on the right, to
	// tile.
	src := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		src.SetRGBA(0, y, color.RGBA{255, 0, 0, 255})
		src.SetRGBA(1, y, color.RGBA{0, 0, 255, 255})
	}
	tex, err := dev.CreateTexture(&wgpu.TextureDescriptor{
		Label: "tile", Size: wgpu.Extent3D{Width: 2, Height: 2, DepthOrArrayLayers: 1},
		MipLevelCount: 1, SampleCount: 1, Dimension: gputypes.TextureDimension2D, Format: gputypes.TextureFormatRGBA8Unorm,
		Usage: gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopyDst,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer tex.Release()
	if err := dev.Queue().WriteTexture(&wgpu.ImageCopyTexture{Texture: tex, Aspect: gputypes.TextureAspectAll}, src.Pix,
		&wgpu.ImageDataLayout{BytesPerRow: 8, RowsPerImage: 2}, &wgpu.Extent3D{Width: 2, Height: 2, DepthOrArrayLayers: 1}); err != nil {
		t.Fatal(err)
	}
	view, err := dev.CreateTextureView(tex, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer view.Release()

	black, white := color.RGBA{0, 0, 0, 255}, color.RGBA{255, 255, 255, 255}
	img := render(t, dev, gputypes.TextureFormatRGBA8Unorm, 64, 64, c, imui.Input{}, func(r *Renderer) {
		id, err := r.RegisterTexture(view)
		if err != nil {
			t.Fatal(err)
		}
		dl := c.DrawList()
		dl.RectFilled(imui.Rect{X0: 0, Y0: 0, X1: 64, Y1: 64}, black)
		dl.Line(8, 10, 56, 10, 2, white) // covers rows 9 and 10
		dl.Line(8, 30, 56, 30, 1, white) // half covers rows 29 and 30
		dl.CircleFilled(16, 48, 6, white)
		p := imui.Pack(white)
		dl.Mesh(id, []imui.Vertex{
			{X: 40, Y: 40, U: 40, V: 40, Col: p}, {X: 56, Y: 40, U: 56, V: 40, Col: p},
			{X: 56, Y: 56, U: 56, V: 56, Col: p}, {X: 40, Y: 56, U: 40, V: 56, Col: p},
		}, []uint32{0, 1, 2, 0, 2, 3})
	})
	for _, c := range []struct {
		x, y int
		want color.RGBA
	}{
		{32, 9, white}, {32, 10, white}, {32, 7, black}, {32, 12, black},
		{16, 48, white}, {25, 48, black},
		// The tile repeats: even columns red, odd blue.
		{44, 44, color.RGBA{255, 0, 0, 255}}, {45, 44, color.RGBA{0, 0, 255, 255}},
	} {
		if got := img.RGBAAt(c.x, c.y); !near(got, c.want) {
			t.Errorf("(%d, %d) = %v, want %v", c.x, c.y, got, c.want)
		}
	}
	// The thin line's fringe: about half coverage either side.
	for _, y := range []int{29, 30} {
		if g := img.RGBAAt(32, y).G; g < 100 || g > 156 {
			t.Errorf("(32, %d) = %d, want about half", y, g)
		}
	}
}
