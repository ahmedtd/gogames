package makehuman

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ahmedtd/gogames/lib/datadir"
)

// ModifierKind says how a modifier's value maps to targets.
type ModifierKind int

const (
	// KindMacro modifiers set a Macro field; see Macro.Targets.
	KindMacro ModifierKind = iota
	// KindBipolar modifiers range over [-1, 1]: negative weights the Lo target,
	// positive the Hi target.
	KindBipolar
	// KindUnipolar modifiers range over [0, 1] and weight one target.
	KindUnipolar
)

// Modifier is one named control (a MakeHuman slider).
type Modifier struct {
	// ID is MakeHuman's slider id: "group/target-lo|hi" for bipolar
	// modifiers, "group/target" for unipolar ones and "group/Var" for
	// macro variables.
	ID    string
	Label string
	// Tab and Section place the modifier in MakeHuman's slider layout.
	Tab, Section string
	Kind         ModifierKind
	Min, Max     float64
	Default      float64
	// Lo and Hi are target paths relative to targets/ (Lo is empty for
	// unipolar modifiers).
	Lo, Hi string
	// MacroVar is the macro variable name for macro modifiers.
	MacroVar string
}

// Modifiers is the full set of MakeHuman modifiers, in slider layout order.
type Modifiers struct {
	List []Modifier
	byID map[string]int
}

// Values holds modifier values by ID. Missing entries take the default.
type Values map[string]float64

// LoadModifiers reads modifiers/*_modifiers.json and the slider layout in
// modifiers/*_sliders.json.
func LoadModifiers(dataDir string) (*Modifiers, error) {
	ms := &Modifiers{byID: map[string]int{}}
	var defs []Modifier
	for _, f := range []string{"modeling_modifiers.json", "measurement_modifiers.json", "bodyshapes_modifiers.json"} {
		var groups []struct {
			Group     string `json:"group"`
			Modifiers []struct {
				Target, Min, Max, MacroVar, ModifierType string
			} `json:"modifiers"`
		}
		if err := readJSON(filepath.Join(dataDir, "modifiers", f), &groups); err != nil {
			return nil, err
		}
		for _, g := range groups {
			for _, m := range g.Modifiers {
				var d Modifier
				switch {
				case m.MacroVar != "":
					d = Modifier{ID: g.Group + "/" + m.MacroVar, Kind: KindMacro, MacroVar: m.MacroVar, Min: 0, Max: 1, Default: 0.5}
					if m.ModifierType == "EthnicModifier" {
						d.Default = 1.0 / 3
					}
				case m.Min != "":
					stem := g.Group + "/" + m.Target
					d = Modifier{
						ID: stem + "-" + m.Min + "|" + m.Max, Kind: KindBipolar, Min: -1, Max: 1,
						Lo: stem + "-" + m.Min + ".target", Hi: stem + "-" + m.Max + ".target",
					}
				default:
					d = Modifier{ID: g.Group + "/" + m.Target, Kind: KindUnipolar, Min: 0, Max: 1, Hi: g.Group + "/" + m.Target + ".target"}
				}
				defs = append(defs, d)
			}
		}
	}
	byDef := map[string]*Modifier{}
	for i := range defs {
		byDef[defs[i].ID] = &defs[i]
	}

	// Slider layout: tabs in sortOrder, sections and sliders in file order.
	type slider struct {
		Mod, Label string
	}
	type tab struct {
		name     string
		order    float64
		sections []string
		sliders  map[string][]slider
	}
	var tabs []tab
	for _, f := range []string{"modeling_sliders.json", "measurement_sliders.json", "bodyshapes_sliders.json"} {
		data, err := os.ReadFile(filepath.Join(dataDir, "modifiers", f))
		if err != nil {
			return nil, err
		}
		var raw map[string]struct {
			Label     string                     `json:"label"`
			SortOrder *float64                   `json:"sortOrder"`
			Modifiers map[string]json.RawMessage `json:"modifiers"`
		}
		if err := json.Unmarshal(data, &raw); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		for _, tn := range orderedKeys(data) {
			t := raw[tn]
			tb := tab{name: tn, order: 1e9, sliders: map[string][]slider{}}
			if t.Label != "" {
				tb.name = t.Label
			}
			if t.SortOrder != nil {
				tb.order = *t.SortOrder
			}
			// Sections keep the file's order, which a Go map loses.
			for _, sn := range orderedKeys(findObject(findObject(data, tn), "modifiers")) {
				var ss []slider
				if err := json.Unmarshal(t.Modifiers[sn], &ss); err != nil {
					return nil, fmt.Errorf("%s: %s/%s: %w", f, tn, sn, err)
				}
				tb.sections = append(tb.sections, sn)
				tb.sliders[sn] = ss
			}
			tabs = append(tabs, tb)
		}
	}
	slices.SortStableFunc(tabs, func(a, b tab) int {
		switch {
		case a.order < b.order:
			return -1
		case a.order > b.order:
			return 1
		}
		return 0
	})
	add := func(d Modifier) {
		ms.byID[d.ID] = len(ms.List)
		ms.List = append(ms.List, d)
	}
	for _, t := range tabs {
		for _, sn := range t.sections {
			for _, s := range t.sliders[sn] {
				d, ok := byDef[s.Mod]
				if !ok {
					return nil, fmt.Errorf("slider %q names no modifier", s.Mod)
				}
				if _, dup := ms.byID[d.ID]; dup {
					continue
				}
				m := *d
				m.Tab, m.Section, m.Label = t.name, sn, s.Label
				if m.Label == "" {
					m.Label = defaultLabel(m.ID)
				}
				add(m)
			}
		}
	}
	for _, d := range defs {
		if _, ok := ms.byID[d.ID]; !ok {
			d.Tab, d.Section, d.Label = "Other", strings.Split(d.ID, "/")[0], defaultLabel(d.ID)
			add(d)
		}
	}
	return ms, nil
}

func defaultLabel(id string) string {
	s := id[strings.Index(id, "/")+1:]
	if i := strings.LastIndex(s, "-"); i > 0 && strings.Contains(s[i:], "|") {
		s = s[:i]
	}
	s = strings.ReplaceAll(s, "-", " ")
	if s != "" {
		s = strings.ToUpper(s[:1]) + s[1:]
	}
	return s
}

// orderedKeys returns the keys of the JSON object in data in file order.
func orderedKeys(data []byte) []string {
	dec := json.NewDecoder(bytes.NewReader(data))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	var keys []string
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return keys
		}
		keys = append(keys, t.(string))
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return keys
		}
	}
	return keys
}

// findObject returns the raw value of key in the JSON object data.
func findObject(data []byte, key string) []byte {
	var m map[string]json.RawMessage
	if json.Unmarshal(data, &m) != nil {
		return nil
	}
	return m[key]
}

// Get returns the modifier with the given ID.
func (ms *Modifiers) Get(id string) (*Modifier, bool) {
	i, ok := ms.byID[id]
	if !ok {
		return nil, false
	}
	return &ms.List[i], true
}

// Value returns v's value for modifier m, or its default.
func (v Values) Value(m *Modifier) float64 {
	if x, ok := v[m.ID]; ok {
		return x
	}
	return m.Default
}

// Set sets modifier id to x, clamped to its range. Setting one ethnic
// modifier rescales the other two so the three still sum to 1, as
// MakeHuman's sliders do.
func (ms *Modifiers) Set(v Values, id string, x float64) {
	m, ok := ms.Get(id)
	if !ok {
		return
	}
	x = min(max(x, m.Min), m.Max)
	races := []string{"macrodetails/African", "macrodetails/Asian", "macrodetails/Caucasian"}
	if !slices.Contains(races, id) {
		v[id] = x
		return
	}
	var others []*Modifier
	var rest float64
	for _, r := range races {
		if r != id {
			o, _ := ms.Get(r)
			others = append(others, o)
			rest += v.Value(o)
		}
	}
	v[id] = x
	for _, o := range others {
		if rest > 1e-9 {
			v[o.ID] = v.Value(o) / rest * (1 - x)
		} else {
			v[o.ID] = (1 - x) / 2
		}
	}
}

// Macro returns the macro parameters in v.
func (ms *Modifiers) Macro(v Values) Macro {
	get := func(id string) float64 {
		m, ok := ms.Get(id)
		if !ok {
			return 0.5
		}
		return v.Value(m)
	}
	return Macro{
		Gender:         get("macrodetails/Gender"),
		Age:            get("macrodetails/Age"),
		Muscle:         get("macrodetails-universal/Muscle"),
		Weight:         get("macrodetails-universal/Weight"),
		Height:         get("macrodetails-height/Height"),
		Proportions:    get("macrodetails-proportions/BodyProportions"),
		African:        get("macrodetails/African"),
		Asian:          get("macrodetails/Asian"),
		Caucasian:      get("macrodetails/Caucasian"),
		BreastSize:     get("breast/BreastSize"),
		BreastFirmness: get("breast/BreastFirmness"),
	}
}

// Targets returns the target weights for the modifier values.
func (ms *Modifiers) Targets(v Values) map[string]float64 {
	w := ms.Macro(v).Targets()
	for i := range ms.List {
		m := &ms.List[i]
		x := v.Value(m)
		switch m.Kind {
		case KindBipolar:
			if x < 0 {
				w[m.Lo] += -x
			} else if x > 0 {
				w[m.Hi] += x
			}
		case KindUnipolar:
			if x > 0 {
				w[m.Hi] += x
			}
		}
	}
	return w
}

// DataDir is the MakeHuman data directory within the repository's data
// directory (datadir): third_party/makehuman/data.
func DataDir(dataRoot string) string {
	return filepath.Join(dataRoot, "third_party", "makehuman", "data")
}

// FindDataDir locates the MakeHuman data vendored in this repository
// (data/third_party/makehuman/data) by walking up from the working
// directory, as tests do; programs take --data-dir (datadir.Flag) and use
// DataDir.
func FindDataDir() (string, error) {
	root, err := datadir.Find()
	if err != nil {
		return "", err
	}
	p := DataDir(root)
	if st, err := os.Stat(filepath.Join(p, "3dobjs", "base.obj")); err != nil || st.IsDir() {
		return "", fmt.Errorf("no MakeHuman data in %s", p)
	}
	return p, nil
}
