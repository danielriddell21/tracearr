package c

import (
	"fmt"
	"os"
	"path"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/danielriddell21/tracearr/prototypes/corr-bakeoff/core"
)

// RuleSet is a C rules file. Rules map an event type to ops; nothing here knows fixture ids.
type RuleSet struct {
	LongSpan string            `yaml:"long_span"`
	Derive   []core.Derivation `yaml:"derive"`
	Rules    []Rule            `yaml:"rules"`
}

// StrList accepts a scalar or a sequence.
type StrList []string

func (s *StrList) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		*s = StrList{n.Value}
		return nil
	}
	var l []string
	if err := n.Decode(&l); err != nil {
		return err
	}
	*s = l
	return nil
}

type Rule struct {
	On            StrList  `yaml:"on"`
	Has           []string `yaml:"has"`
	Lacks         []string `yaml:"lacks"`
	Via           string   `yaml:"via"`      // resolve the workflow through the alias table on this key first
	Workflow      []string `yaml:"workflow"` // key templates, first fully expandable wins, e.g. "movie:{media.tmdb}"
	StaticAttempt bool     `yaml:"static_attempt"`
	Ops           []Op     `yaml:"ops"`
}

type Op struct {
	Do            string         `yaml:"do"`
	Origin        string         `yaml:"origin"`
	Attrs         []string       `yaml:"attrs"`
	Event         string         `yaml:"event"`
	IfOrigin      []string       `yaml:"if_origin"`
	RequireClosed string         `yaml:"require_closed"`
	Key           string         `yaml:"key"`
	Scope         string         `yaml:"scope"` // "attempt": local key is suffixed with the workflow attempt
	AttemptAttr   string         `yaml:"attempt_attr"`
	OriginAttr    string         `yaml:"origin_attr"`
	Name          string         `yaml:"name"`
	Kind          string         `yaml:"kind"`
	LinkAttrs     []string       `yaml:"link_attrs"`
	As            string         `yaml:"as"`
	Role          string         `yaml:"role"`
	Items         string         `yaml:"items"`
	OnlyIfError   bool           `yaml:"only_if_error"`
	StartKey      string         `yaml:"start_key"`
	StartFrom     []string       `yaml:"start_from"`
	StartAttr     string         `yaml:"start_attr"`
	LinkVia       string         `yaml:"link_via"`
	NewAttempt    map[string]any `yaml:"new_attempt"` // root.open: neutral labels (root + link) when attempt > 1 (D19)
	IfAttr        string         `yaml:"if_attr"`     // root.confirm: only when the event carries this attribute
	Set           map[string]any `yaml:"set"`
	LinkSet       map[string]any `yaml:"link_set"`
}

func (r *Rule) matchType(t string) bool {
	for _, p := range r.On {
		if ok, _ := path.Match(p, t); ok {
			return true
		}
	}
	return false
}

var kinds = map[string]string{"client": "CLIENT", "server": "SERVER", "internal": "INTERNAL"}

var knownOps = map[string]bool{"root.open": true, "root.event": true, "root.confirm": true, "root.close": true, "alias": true,
	"phase.open": true, "phase.close": true, "phase.item_done": true, "span.instant": true, "phase.event": true, "span.complete": true}

// LoadRules reads and validates YAML rule files and concatenates them.
func LoadRules(files ...string) (*RuleSet, error) {
	out := &RuleSet{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		var rs RuleSet
		dec := yaml.NewDecoder(strings.NewReader(string(b)))
		dec.KnownFields(true)
		if err := dec.Decode(&rs); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		if rs.LongSpan != "" {
			out.LongSpan = rs.LongSpan
		}
		out.Derive = append(out.Derive, rs.Derive...)
		out.Rules = append(out.Rules, rs.Rules...)
	}
	for i := range out.Rules {
		r := &out.Rules[i]
		if len(r.On) == 0 {
			return nil, fmt.Errorf("rule %d has no `on`", i)
		}
		for j := range r.Ops {
			o := &r.Ops[j]
			if !knownOps[o.Do] {
				return nil, fmt.Errorf("rule %v: unknown op %q", r.On, o.Do)
			}
			if o.Kind != "" {
				k, ok := kinds[strings.ToLower(o.Kind)]
				if !ok {
					return nil, fmt.Errorf("rule %v: unknown kind %q", r.On, o.Kind)
				}
				o.Kind = k
			}
		}
	}
	_, err := core.ByName(out.LongSpan)
	return out, err
}
