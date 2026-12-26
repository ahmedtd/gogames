package main

import (
	"errors"
	"fmt"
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
	out, err := v.gpu.Capture(fbW, fbH, func(enc *wgpu.CommandEncoder, view *wgpu.TextureView) error {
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
	var features gputypes.Features
	if adapter.Features().Contains(gputypes.FeatureRayQuery) {
		features = gputypes.Features(gputypes.FeatureRayQuery)
	}
	device, err := adapter.RequestDevice(&wgpu.DeviceDescriptor{RequiredFeatures: features})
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
