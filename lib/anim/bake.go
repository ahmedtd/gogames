package anim

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
)

// BakeVersion is the bake format's version; a file of another is
// refused.
const BakeVersion = 2

// BakeExt is a bake's extension.
const BakeExt = ".bake"

// Bake is an animation as one body moves through it, solved: the pose at
// every frame, ready to play without solving (docs/animation.md, "The
// format"). It is only right for the body it was solved for, and for the
// animation as it was.
type Bake struct {
	Version int    `json:"version"`
	Name    string `json:"name"`
	// Of is the animation's Fingerprint when it was solved.
	Of    string  `json:"of"`
	Rate  float64 `json:"rate"`
	Loops bool    `json:"loops,omitempty"`
	// Travel is how far a loop goes in a round (the animation's).
	Travel [3]float64 `json:"travel,omitzero"`
	// Body is the modifier values of the body it was solved for.
	Body map[string]float64 `json:"body"`
	// Bones are the bones the frames turn, by name; every other bone is
	// at rest throughout.
	Bones []string `json:"bones"`
	// Frames are the poses, one a frame.
	Frames []BakedFrame `json:"frames"`
}

// BakedFrame is a frame's pose.
type BakedFrame struct {
	// Place is the body's offset from where it stands at rest (m).
	Place [3]float64 `json:"place"`
	// Turns are Bones' rotations from their parents, as quaternions
	// (x, y, z, w).
	Turns [][4]float64 `json:"turns"`
}

// Fingerprint identifies what an animation asks of the solve: its
// file's contents but its name.
func (a *Animation) Fingerprint() string {
	c := *a
	c.Name = ""
	b, err := json.Marshal(&c)
	if err != nil {
		return ""
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:12])
}

// BakePath is where the bake of the animation at path is written: beside
// it, with the bake's extension.
func BakePath(path string) string {
	return strings.TrimSuffix(path, Ext) + BakeExt
}

// Marshal is the bake's file bytes: a frame a line. Numbers are rounded
// to what playback can tell apart.
func (b *Bake) Marshal() ([]byte, error) {
	r := func(x, unit float64) float64 { return math.Round(x/unit) * unit }
	c := *b
	c.Frames = make([]BakedFrame, len(b.Frames))
	for i, f := range b.Frames {
		nf := BakedFrame{Turns: make([][4]float64, len(f.Turns))}
		for k := range 3 {
			nf.Place[k] = r(f.Place[k], 1e-5)
		}
		for j, q := range f.Turns {
			for k := range 4 {
				nf.Turns[j][k] = r(q[k], 1e-5)
			}
		}
		c.Frames[i] = nf
	}
	frames := c.Frames
	c.Frames = nil
	head, err := json.MarshalIndent(&c, "", "  ")
	if err != nil {
		return nil, err
	}
	// The frames, a line each, in place of the empty list.
	var sb strings.Builder
	sb.WriteString("[\n")
	for i, f := range frames {
		line, err := json.Marshal(f)
		if err != nil {
			return nil, err
		}
		sb.WriteString("    ")
		sb.Write(line)
		if i < len(frames)-1 {
			sb.WriteByte(',')
		}
		sb.WriteByte('\n')
	}
	sb.WriteString("  ]")
	out := strings.Replace(string(head), `"frames": null`, `"frames": `+sb.String(), 1)
	return []byte(out + "\n"), nil
}

// Save writes the bake to path.
func (b *Bake) Save(path string) error {
	data, err := b.Marshal()
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// ParseBake reads a bake from its file's bytes.
func ParseBake(data []byte) (*Bake, error) {
	var b Bake
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, err
	}
	if b.Version != BakeVersion {
		return nil, fmt.Errorf("bake format version %d, want %d", b.Version, BakeVersion)
	}
	if !(b.Rate > 0) || len(b.Frames) == 0 {
		return nil, fmt.Errorf("bake of %d frames at %g a second", len(b.Frames), b.Rate)
	}
	for i, f := range b.Frames {
		if len(f.Turns) != len(b.Bones) {
			return nil, fmt.Errorf("bake frame %d turns %d bones, want %d", i, len(f.Turns), len(b.Bones))
		}
	}
	return &b, nil
}

// LoadBake reads the bake at path.
func LoadBake(path string) (*Bake, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	b, err := ParseBake(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return b, nil
}
