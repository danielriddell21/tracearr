package core

import (
	"regexp"
	"strings"

	fx "github.com/danielriddell21/tracearr/prototypes/fixtures"
)

// Derivation is a declared key-derivation step of a source definition (D16):
// it adds a join key from another key or attribute. It lets a pack author build
// an execution-unique key (series + season) from payload fields without Go code.
type Derivation struct {
	Key      string `yaml:"key"`       // key to add
	FromKey  string `yaml:"from_key"`  // read values of this key ...
	FromAttr string `yaml:"from_attr"` // ... or this attribute
	Regex    string `yaml:"regex"`     // first capture group is the value (optional)
	Split    string `yaml:"split"`     // split the attribute on this separator (optional)
	TrimLeft string `yaml:"trim_left"`
	re       *regexp.Regexp
}

// PrepareDerive compiles the regexes; call once at load.
func PrepareDerive(ds []Derivation) {
	for i := range ds {
		if ds[i].Regex != "" {
			ds[i].re = regexp.MustCompile(ds[i].Regex)
		}
	}
}

// ApplyDerive adds derived keys. A missing source or a non-matching value adds nothing (D14: skip, do not abort).
func ApplyDerive(ds []Derivation, ev fx.Event) fx.Event {
	if len(ds) == 0 {
		return ev
	}
	keys := append([]fx.Key{}, ev.Keys...)
	have := map[string]bool{}
	for _, k := range keys {
		have[k.Name+"="+k.Value] = true
	}
	for i := range ds {
		d := &ds[i]
		var vals []string
		if d.FromKey != "" {
			vals = ev.KeyAll(d.FromKey)
		} else if a, ok := ev.Attrs[d.FromAttr]; ok {
			s, _ := a.(string)
			if d.Split != "" {
				for _, p := range strings.Split(s, d.Split) {
					vals = append(vals, strings.TrimSpace(p))
				}
			} else if s != "" {
				vals = []string{s}
			}
		}
		for _, v := range vals {
			if d.re != nil {
				m := d.re.FindStringSubmatch(v)
				if len(m) < 2 {
					continue
				}
				v = m[1]
			}
			if d.TrimLeft != "" {
				if t := strings.TrimLeft(v, d.TrimLeft); t != "" {
					v = t
				}
			}
			if v == "" || have[d.Key+"="+v] {
				continue
			}
			have[d.Key+"="+v] = true
			keys = append(keys, fx.Key{Name: d.Key, Value: v})
		}
	}
	ev.Keys = keys
	return ev
}
