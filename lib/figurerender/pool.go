package figurerender

import (
	"fmt"
	"slices"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// spans hands out ranges of [0, cap) units, first fit.
type spans struct {
	free [][2]uint64 // [start, end), sorted, apart
}

// alloc takes n units, and reports false if no free range is that long.
func (s *spans) alloc(n uint64) (uint64, bool) {
	for i, f := range s.free {
		if f[1]-f[0] < n {
			continue
		}
		if f[1]-f[0] == n {
			s.free = slices.Delete(s.free, i, i+1)
		} else {
			s.free[i][0] += n
		}
		return f[0], true
	}
	return 0, false
}

// release gives back [start, start+n), merging it with its neighbours.
func (s *spans) release(start, n uint64) {
	if n == 0 {
		return
	}
	end := start + n
	i, _ := slices.BinarySearchFunc(s.free, start, func(f [2]uint64, x uint64) int {
		switch {
		case f[0] < x:
			return -1
		case f[0] > x:
			return 1
		}
		return 0
	})
	s.free = slices.Insert(s.free, i, [2]uint64{start, end})
	if i+1 < len(s.free) && s.free[i][1] == s.free[i+1][0] {
		s.free[i][1] = s.free[i+1][1]
		s.free = slices.Delete(s.free, i+1, i+2)
	}
	if i > 0 && s.free[i-1][1] == s.free[i][0] {
		s.free[i-1][1] = s.free[i][1]
		s.free = slices.Delete(s.free, i, i+1)
	}
}

// arena is a GPU buffer shared by the meshes, a range each, that grows
// as they need: its contents move to a buffer twice as large.
type arena struct {
	r     *Renderer
	label string
	usage gputypes.BufferUsage
	unit  uint64 // bytes in a unit
	min   uint64 // units in its first buffer
	buf   *wgpu.Buffer
	cap   uint64 // units
	spans spans
	// gen counts the buffers it has had, for bind groups to follow.
	gen int
}

// alloc takes n units of the arena.
func (a *arena) alloc(n uint64) (uint64, error) {
	if n == 0 {
		return 0, nil
	}
	if at, ok := a.spans.alloc(n); ok {
		return at, nil
	}
	if err := a.grow(n); err != nil {
		return 0, err
	}
	at, _ := a.spans.alloc(n)
	return at, nil
}

// grow moves the arena to a buffer with room for n more units: twice
// as large, or its first.
func (a *arena) grow(n uint64) error {
	capacity := max(2*a.cap, a.cap+n, a.min)
	buf, err := a.r.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: a.label, Size: capacity * a.unit, Usage: a.usage | wgpu.BufferUsageCopyDst | wgpu.BufferUsageCopySrc,
	})
	if err != nil {
		return fmt.Errorf("%s: %w", a.label, err)
	}
	if a.buf != nil {
		// The old buffer's writes are queued before this copy.
		enc, err := a.r.device.CreateCommandEncoder(&wgpu.CommandEncoderDescriptor{Label: a.label + " growth"})
		if err != nil {
			buf.Release()
			return err
		}
		enc.CopyBufferToBuffer(a.buf, 0, buf, 0, a.cap*a.unit)
		cmd, err := enc.Finish()
		if err != nil {
			buf.Release()
			return err
		}
		if _, err := a.r.queue.Submit(cmd); err != nil {
			buf.Release()
			return err
		}
		a.r.retire(a.buf.Release)
	}
	a.spans.release(a.cap, capacity-a.cap)
	a.buf, a.cap = buf, capacity
	a.gen++
	return nil
}

// write writes b at unit at.
func (a *arena) write(at uint64, b []byte) error {
	if len(b) == 0 {
		return nil
	}
	return a.r.queue.WriteBuffer(a.buf, at*a.unit, b)
}
