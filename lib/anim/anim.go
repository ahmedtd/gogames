// Package anim holds key-frame animations of the MakeHuman body: the
// artist's keys on a timeline, and the poses between them.
//
// A key is a pose at a frame for some of the body: the bone groups it
// keys (the whole body, or say only the arms). Each joint's angles, in
// its limit's joint frame (lib/makehuman/limits.go), move on a curve
// through the keys that set them, so an arm keyed at frames 0 and 30 and
// a leg keyed at 0, 10, 20 and 30 move on their own schedules. The root
// group is the body's place: its offset from where it stands at rest,
// and its heading, pitch and roll.
//
// docs/animation.md has the plan this is the first step of: later, the
// in-betweens come from a solve for the least muscle effort, and the
// keys get stiffnesses and the timeline contacts and loads.
package anim

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

// Version is the format's version; a file of another is refused.
const Version = 4

// Ext is an animation file's extension.
const Ext = ".anim"

// DefaultRate is a new animation's frames a second.
const DefaultRate = 30

// Animation is an animation as the artist made it.
type Animation struct {
	Version int    `json:"version"`
	Name    string `json:"name"`
	// Rate is in frames a second.
	Rate float64 `json:"rate"`
	// Frames is the length: frames 0 to Frames-1 play.
	Frames int `json:"frames"`
	// Loops: the last frame runs on into the first, as a cycle (a walk,
	// an idle), and the curves join smoothly across the seam. The body's
	// place loops too: a cycle that travels comes back to where it began.
	Loops bool `json:"loops,omitempty"`
	// Keys are in frame order, one a frame.
	Keys []Key `json:"keys"`
	// Loads are masses held in the hands over spans of frames.
	Loads []Held `json:"loads,omitempty"`
	// Limp are spans where a bone group's muscles are weak or gone: it
	// moves only as its parent and gravity move it, and keys on it are
	// ignored there.
	Limp []Limp `json:"limp,omitempty"`
	// Settings weigh the solve's aims against each other.
	Settings Settings `json:"settings,omitzero"`
}

// Limp is a bone group's strength over a span of frames.
type Limp struct {
	Group string `json:"group"`
	// Strength is a fraction of the group's full: 0 is limp, 1 full.
	Strength float64 `json:"strength"`
	// From and To are its first and last frames.
	From int `json:"from"`
	To   int `json:"to"`
}

// LimpGroups are the groups a limp span may weaken: those with muscles
// of the body's mechanism (not the root, not the fingers).
var LimpGroups = []string{"torso", "head", "arm.L", "arm.R", "leg.L", "leg.R"}

// Settings weigh the solve's aims (docs/animation.md): each a factor of
// its default, 0 meaning 1.
type Settings struct {
	// Smoothness is how much the solve avoids changing the motion's
	// accelerations.
	Smoothness float64 `json:"smoothness,omitempty"`
	// Support is how hard the solve works for the body to be held up by
	// the floor alone, with no push from nowhere.
	Support float64 `json:"support,omitempty"`
	// Follow is how closely the solve keeps to the keys' interpolation
	// between them: the posture the artist gave, given up where the body
	// can't keep it (to balance, or for want of strength).
	Follow float64 `json:"follow,omitempty"`
}

// Or is x, or 1 for 0.
func Or(x float64) float64 {
	if x == 0 {
		return 1
	}
	return x
}

// Held is a load: a mass held over a span of frames.
type Held struct {
	// Mass is in kg.
	Mass float64 `json:"mass"`
	// Hands hold it: HandsBoth (shared equally), HandsLeft or
	// HandsRight.
	Hands string `json:"hands"`
	// From and To are its first and last frames.
	From int `json:"from"`
	To   int `json:"to"`
}

// The hands a load may be held in.
const (
	HandsBoth  = "both"
	HandsLeft  = "left"
	HandsRight = "right"
)

// HandsNames are the hands, in the order the panel shows them.
var HandsNames = []string{HandsBoth, HandsLeft, HandsRight}

// StrengthAt is group's strength at frame: the product of its limp
// spans' there.
func (a *Animation) StrengthAt(group string, frame int) float64 {
	s := 1.0
	for _, l := range a.Limp {
		if l.Group == group && frame >= l.From && frame <= l.To {
			s *= l.Strength
		}
	}
	return s
}

// LoadsAt are the loads held at frame.
func (a *Animation) LoadsAt(frame int) []Held {
	var out []Held
	for _, l := range a.Loads {
		if frame >= l.From && frame <= l.To {
			out = append(out, l)
		}
	}
	return out
}

// Key is a pose at a frame for the bone groups it keys.
type Key struct {
	Frame  int      `json:"frame"`
	Groups []string `json:"groups"`
	// Motion is how the body moves through the key.
	Motion Motion `json:"motion,omitempty"`
	// Stiffness is how hard the solve holds to the key: a factor of the
	// default, 0 meaning 1. Exact keys are hit exactly however hard.
	Stiffness float64 `json:"stiffness,omitempty"`
	Exact     bool    `json:"exact,omitempty"`
	// Root is the body's place, for a key of the root group.
	Root Root `json:"root"`
	// Joints are joint angles by bone name, for the bones of the key's
	// groups; a bone of them not here is at rest.
	Joints map[string]Angles `json:"joints,omitempty"`
}

// Motion is how the body moves through a key: the joints it sets, at
// least.
type Motion string

const (
	// MotionAuto keeps a joint moving through the key unless it turns
	// back there, where it stops: the pose keyed is the extreme of its
	// move, never overshot. It is the default ("").
	MotionAuto Motion = ""
	// MotionPass keeps every joint moving through the key, a joint that
	// turns back there going on a little past it first: a pose passed
	// through mid-swing.
	MotionPass Motion = "pass"
	// MotionStop brings the joints to rest at the key. Two Stop keys
	// with one pose hold it.
	MotionStop Motion = "stop"
)

// Motions are the motions, in the order the panel shows them.
var Motions = []Motion{MotionAuto, MotionPass, MotionStop}

// Name is the motion's name in the panel.
func (m Motion) Name() string {
	switch m {
	case MotionPass:
		return "Pass"
	case MotionStop:
		return "Stop"
	}
	return "Auto"
}

// Angles are a joint's angles in its joint frame, in degrees: swing
// about A and B, and twist (a hinge has only A).
type Angles struct {
	A     float64 `json:"a"`
	B     float64 `json:"b,omitempty"`
	Twist float64 `json:"twist,omitempty"`
}

// Root is the body's place: Pos its offset in metres from where it
// stands at rest (x to its left, y up, z forward, as it faces at rest),
// and its orientation in degrees: Heading turns it to its left, Pitch
// leans it forward and Roll to its left, applied roll, then pitch, then
// heading, about its root joint.
type Root struct {
	Pos     [3]float64 `json:"pos"`
	Heading float64    `json:"heading,omitempty"`
	Pitch   float64    `json:"pitch,omitempty"`
	Roll    float64    `json:"roll,omitempty"`
}

// New is an empty animation, frames long.
func New(name string, frames int) *Animation {
	return &Animation{Version: Version, Name: name, Rate: DefaultRate, Frames: frames}
}

// Load reads an animation file, checking it against the skeleton and
// its limits.
func Load(path string, s *mh.Skeleton, lim mh.Limits) (*Animation, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	a, err := Parse(data)
	if err == nil {
		err = a.Check(s, lim)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return a, nil
}

// Parse reads an animation from its file's bytes, checking its format
// but not its bones.
func Parse(data []byte) (*Animation, error) {
	var a Animation
	if err := json.Unmarshal(data, &a); err != nil {
		return nil, err
	}
	if a.Version != Version {
		return nil, fmt.Errorf("format version %d, want %d", a.Version, Version)
	}
	return &a, nil
}

// Marshal is the animation's file bytes.
func (a *Animation) Marshal() ([]byte, error) {
	b, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// Save writes the animation to path.
func (a *Animation) Save(path string) error {
	b, err := a.Marshal()
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// Clone is a deep copy.
func (a *Animation) Clone() *Animation {
	c := *a
	c.Loads = slices.Clone(a.Loads)
	c.Limp = slices.Clone(a.Limp)
	c.Keys = make([]Key, len(a.Keys))
	for i, k := range a.Keys {
		c.Keys[i] = k.Clone()
	}
	return &c
}

// Clone is a deep copy.
func (k Key) Clone() Key {
	k.Groups = slices.Clone(k.Groups)
	if k.Joints != nil {
		j := make(map[string]Angles, len(k.Joints))
		for n, x := range k.Joints {
			j[n] = x
		}
		k.Joints = j
	}
	return k
}

// Check reports what in the animation doesn't fit the skeleton: an
// unknown group or bone, a bone outside its key's groups, keys out of
// order or out of the animation.
func (a *Animation) Check(s *mh.Skeleton, lim mh.Limits) error {
	if a.Rate <= 0 || math.IsNaN(a.Rate) {
		return fmt.Errorf("rate %g", a.Rate)
	}
	if a.Frames < 1 {
		return fmt.Errorf("%d frames", a.Frames)
	}
	for _, l := range a.Loads {
		if !(l.Mass > 0) || !slices.Contains(HandsNames, l.Hands) || l.From < 0 || l.From > l.To || l.To >= a.Frames {
			return fmt.Errorf("load of %g kg in %q hands from frame %d to %d", l.Mass, l.Hands, l.From, l.To)
		}
	}
	for _, l := range a.Limp {
		if !slices.Contains(LimpGroups, l.Group) || !(l.Strength >= 0 && l.Strength <= 1) || l.From < 0 || l.From > l.To || l.To >= a.Frames {
			return fmt.Errorf("limp %s at strength %g from frame %d to %d", l.Group, l.Strength, l.From, l.To)
		}
	}
	if st := a.Settings; !(st.Smoothness >= 0) || !(st.Support >= 0) || !(st.Follow >= 0) {
		return fmt.Errorf("solve settings %+v", st)
	}
	for i, k := range a.Keys {
		if !(k.Stiffness >= 0) {
			return fmt.Errorf("key at frame %d: stiffness %g", k.Frame, k.Stiffness)
		}
		if k.Frame < 0 || k.Frame >= a.Frames {
			return fmt.Errorf("key at frame %d outside frames 0 to %d", k.Frame, a.Frames-1)
		}
		if i > 0 && k.Frame <= a.Keys[i-1].Frame {
			return fmt.Errorf("key at frame %d after one at %d", k.Frame, a.Keys[i-1].Frame)
		}
		if !slices.Contains(Motions, k.Motion) {
			return fmt.Errorf("key at frame %d: no motion %q", k.Frame, k.Motion)
		}
		for _, g := range k.Groups {
			if !slices.Contains(Groups, g) {
				return fmt.Errorf("key at frame %d: no bone group %q", k.Frame, g)
			}
		}
		for name := range k.Joints {
			b := s.Bone(name)
			if b < 0 {
				return fmt.Errorf("key at frame %d: no bone %q", k.Frame, name)
			}
			g := GroupOf(s, lim, b)
			if g == "" || g == GroupRoot {
				return fmt.Errorf("key at frame %d: bone %q has no joint frame", k.Frame, name)
			}
			if !slices.Contains(k.Groups, g) {
				return fmt.Errorf("key at frame %d: bone %q is in group %s, which the key doesn't key", k.Frame, name, g)
			}
		}
	}
	return nil
}

// KeyAt is the index of the key at frame, or -1.
func (a *Animation) KeyAt(frame int) int {
	i, ok := slices.BinarySearchFunc(a.Keys, frame, func(k Key, f int) int { return k.Frame - f })
	if !ok {
		return -1
	}
	return i
}

// Insert puts k in its place by frame, replacing a key at its frame, and
// returns its index.
func (a *Animation) Insert(k Key) int {
	i, ok := slices.BinarySearchFunc(a.Keys, k.Frame, func(k Key, f int) int { return k.Frame - f })
	if ok {
		a.Keys[i] = k
	} else {
		a.Keys = slices.Insert(a.Keys, i, k)
	}
	return i
}

// Retime moves key i to frame, within the animation and short of its
// neighbours: keys keep their order.
func (a *Animation) Retime(i, frame int) {
	lo, hi := 0, a.Frames-1
	if i > 0 {
		lo = a.Keys[i-1].Frame + 1
	}
	if i+1 < len(a.Keys) {
		hi = a.Keys[i+1].Frame - 1
	}
	a.Keys[i].Frame = min(max(frame, lo), hi)
}

// Seconds is the animation's length in seconds.
func (a *Animation) Seconds() float64 { return float64(a.Frames) / a.Rate }
