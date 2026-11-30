package a

import (
	"fmt"
	"os"
	"path"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/danielriddell21/tracearr/prototypes/corr-bakeoff/core"
)

// Def is a set of workflow definitions, loaded from YAML. Everything the
// correlator knows about a domain (arr, GitHub, ...) lives here, not in Go.
type Def struct {
	Derive    []core.Derivation `yaml:"derive"`
	Workflows []*Workflow       `yaml:"workflows"`
}

// Workflow is one declarative state machine. One instance = one trace.
type Workflow struct {
	Name string `yaml:"name"`
	// LongSpan is the D5 strategy: hold-open (default) | anchor | linked | events-only.
	LongSpan string `yaml:"long_span"`
	// InstanceKeys are tried in order to find the instance an event belongs
	// to. Every value an accepted event carries for them is bound to the
	// instance (key learning: grab binds download.id). "a+b" composes two
	// key/attr values ("media.type+media.tmdb" -> "movie:693134").
	InstanceKeys []string `yaml:"instance_keys"`
	// AliasKeys are bound too, but only used for cross-instance lookups
	// (links, attempts), never to route events.
	AliasKeys []string `yaml:"alias_keys"`
	// Attempt: when a start transition creates a new instance and one of
	// these keys hits a CLOSED instance of this workflow, the new instance is
	// attempt n+1 and its root links to the old root.
	Attempt *AttemptDef `yaml:"attempt"`
	// LinkOnStart: on instance creation, look up another workflow's
	// instance (active or closed) by key and link the new root to its root.
	LinkOnStart []LinkDef           `yaml:"link_on_start"`
	Root        RootDef             `yaml:"root"`
	Spans       map[string]*SpanDef `yaml:"spans"`
	States      []string            `yaml:"states"`
	Transitions []*Transition       `yaml:"transitions"`

	IdleTimeout     Duration `yaml:"idle_timeout"`     // no event for this long -> close as timeout
	ParkTTL         Duration `yaml:"park_ttl"`         // how long an early event waits for its instance
	ClosedRetention Duration `yaml:"closed_retention"` // how long closed instances answer attempt/link lookups
}

type AttemptDef struct {
	Keys       []string          `yaml:"keys"`
	Attr       string            `yaml:"attr"`        // root attr that receives the attempt number
	LinkAttrs  map[string]string `yaml:"link_attrs"`  // when prior attempt ended OK
	RootAttrs  map[string]string `yaml:"root_attrs"`  // when prior attempt ended OK
	RetryAttrs map[string]string `yaml:"retry_attrs"` // when prior attempt ended in error
}

type LinkDef struct {
	Workflow  string   `yaml:"workflow"`
	Key       string   `yaml:"key"`
	AttrsFrom []string `yaml:"attrs_from"` // copy these event attrs onto the link
}

type RootDef struct {
	Name  string   `yaml:"name"` // template: "{attr}" placeholders from root attrs
	Kind  string   `yaml:"kind"`
	Attrs []string `yaml:"attrs"` // fill-if-absent from every accepted event
}

// SpanDef is a child span role.
type SpanDef struct {
	Name string `yaml:"name"` // template; {source} = event source, {attr} = event attr
	Kind string `yaml:"kind"`
	// By: discriminator keys. A role can have many concurrent spans (two
	// grabs, ten imports); an event addresses the one sharing a By value.
	By []string `yaml:"by"`
	// Children: fan-out. The opening event's values of this key are the
	// expected child set; `close` only really closes once every child value
	// has been seen on a closing event.
	Children string   `yaml:"children"`
	Attrs    []string `yaml:"attrs"`
	// Settle: keep a closed span unexported for this long (event time) so
	// late evidence (a poll, a status) can still be attached.
	Settle Duration `yaml:"settle"`
}

type Transition struct {
	On    StrList           `yaml:"on"`   // event types, path.Match globs
	When  map[string]string `yaml:"when"` // event attr equality guards ("!x" = not equal)
	From  StrList           `yaml:"from"` // allowed current states (empty = any)
	To    string            `yaml:"to"`
	Start bool              `yaml:"start"` // may create an instance
	Early string            `yaml:"early"` // "park" or "drop" (default) when no instance / wrong state
	Do    []*Action         `yaml:"do"`
}

type Action struct {
	If *Cond `yaml:"if"`
	// exactly one of:
	Open      string    `yaml:"open"`
	Close     string    `yaml:"close"`
	Span      string    `yaml:"span"` // complete span ending now
	Event     *EventDef `yaml:"event"`
	CloseRoot bool      `yaml:"close_root"`
	// ConfirmAttempt upgrades the neutral "new attempt" label (D19) once this event proves it.
	ConfirmAttempt *Confirm `yaml:"confirm_attempt"`
	// modifiers
	Status    string   `yaml:"status"` // ok | error | unset
	ErrorType string   `yaml:"error_type"`
	Set       []string `yaml:"set"`        // close/close_root: overwrite attrs (globs) from the event
	StartFrom []string `yaml:"start_from"` // for span: "role.start" | "role.end" | "event"
}

type Confirm struct {
	RootAttrs map[string]string `yaml:"root_attrs"`
	LinkAttrs map[string]string `yaml:"link_attrs"`
}

type EventDef struct {
	Role  string   `yaml:"role"` // "root" or a span role
	Name  string   `yaml:"name"`
	Attrs []string `yaml:"attrs"`
}

type Cond struct {
	StartedBy  StrList           `yaml:"started_by"`
	RoleClosed string            `yaml:"role_closed"`
	State      StrList           `yaml:"state"`
	Attrs      map[string]string `yaml:"attrs"`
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

type Duration time.Duration

func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	s := n.Value
	if strings.HasSuffix(s, "d") {
		var days int
		if _, err := fmt.Sscanf(s, "%dd", &days); err != nil {
			return err
		}
		*d = Duration(time.Duration(days) * 24 * time.Hour)
		return nil
	}
	v, err := time.ParseDuration(s)
	*d = Duration(v)
	return err
}
func (d Duration) D() time.Duration { return time.Duration(d) }

// LoadDef reads and validates YAML definition files.
func LoadDef(files ...string) (*Def, error) {
	def := &Def{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		var d Def
		dec := yaml.NewDecoder(strings.NewReader(string(b)))
		dec.KnownFields(true)
		if err := dec.Decode(&d); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		def.Workflows = append(def.Workflows, d.Workflows...)
		def.Derive = append(def.Derive, d.Derive...)
	}
	return def, def.validate()
}

func (d *Def) validate() error {
	for _, w := range d.Workflows {
		states := map[string]bool{}
		for _, s := range w.States {
			states[s] = true
		}
		if _, err := core.ByName(w.LongSpan); err != nil {
			return fmt.Errorf("%s: %w", w.Name, err)
		}
		if w.IdleTimeout == 0 {
			w.IdleTimeout = Duration(14 * 24 * time.Hour)
		}
		if w.ParkTTL == 0 {
			w.ParkTTL = Duration(time.Hour)
		}
		if w.ClosedRetention == 0 {
			w.ClosedRetention = Duration(90 * 24 * time.Hour)
		}
		for i, t := range w.Transitions {
			if len(t.On) == 0 {
				return fmt.Errorf("%s: transition %d has no `on`", w.Name, i)
			}
			for _, s := range append(append([]string{}, t.From...), t.To) {
				if s != "" && !states[s] {
					return fmt.Errorf("%s: transition %d: unknown state %q", w.Name, i, s)
				}
			}
			for _, a := range t.Do {
				if a.ConfirmAttempt != nil && w.Attempt == nil {
					return fmt.Errorf("%s: transition %d: confirm_attempt needs an attempt: block", w.Name, i)
				}
				for _, r := range []string{a.Open, a.Close, a.Span} {
					if r != "" && w.Spans[r] == nil {
						return fmt.Errorf("%s: transition %d: unknown span role %q", w.Name, i, r)
					}
				}
				if a.Event != nil && a.Event.Role != "root" && w.Spans[a.Event.Role] == nil {
					return fmt.Errorf("%s: transition %d: unknown event role %q", w.Name, i, a.Event.Role)
				}
			}
		}
	}
	return nil
}

func (t *Transition) matches(typ string) bool {
	for _, p := range t.On {
		if ok, _ := path.Match(p, typ); ok {
			return true
		}
	}
	return false
}
