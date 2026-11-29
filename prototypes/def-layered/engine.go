// Package deflayered is the "layered definition" prototype for D6.
//
// Layer 1 (default): YAML + expr-lang/expr expressions (rules: when/type/id/keys/attrs, for_each).
// Layer 2 (escape hatch): Starlark hooks, inline or from a file, that return event dicts.
// Layer 3 (escape hatch): WASM modules run by wazero (used here for auth: GitHub dual HMAC).
//
// Every layer produces the same fixtures.Event (the proposed contract), and every value goes
// through the same normaliser, so the correlator cannot tell which layer produced an event.
package deflayered

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	fx "github.com/danielriddell21/tracearr/prototypes/fixtures"
	"gopkg.in/yaml.v3"
)

type Event = fx.Event
type Key = fx.Key

// Delivery is one raw inbound request (or poll response) as the receiver sees it.
type Delivery struct {
	Kind    string            // webhook | script | poll
	Path    string            // receiver path, or "METHOD URL" for polls
	Headers map[string]string // as sent
	Body    []byte            // exact wire bytes
	At      time.Time         // injected clock (fixture `at`)
}

// ---- pack config -------------------------------------------------------------------------

type Pack struct {
	Source string     `yaml:"source"`
	Routes []string   `yaml:"routes"` // "<kind> <path-prefix>"
	Auth   AuthSpec   `yaml:"auth"`
	Vars   OrderedMap `yaml:"vars"`
	Rules  []RuleSpec `yaml:"rules"`

	dir   string
	vars  []namedProg
	rules []*rule
	auth  authenticator
}

type RuleSpec struct {
	Name         string     `yaml:"name"`
	When         string     `yaml:"when"`
	Drop         bool       `yaml:"drop"`
	Type         string     `yaml:"type"`
	ForEach      string     `yaml:"for_each"`
	As           string     `yaml:"as"`
	ID           string     `yaml:"id"`
	Keys         OrderedMap `yaml:"keys"`
	Attrs        OrderedMap `yaml:"attrs"`
	Starlark     string     `yaml:"starlark"`      // inline hook source, defines handle(req)
	StarlarkFile string     `yaml:"starlark_file"` // hook file, relative to the pack
	Limits       Limits     `yaml:"limits"`
}

type Limits struct {
	Steps    uint64        `yaml:"steps"`
	Timeout  time.Duration `yaml:"timeout"`
	MemoryMB uint32        `yaml:"memory_mb"`
}

// OrderedMap keeps YAML key order (so keys and attrs come out in author order).
type OrderedMap struct {
	Keys []string
	Vals []string
}

func (m *OrderedMap) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: expected a mapping", n.Line)
	}
	for i := 0; i < len(n.Content); i += 2 {
		m.Keys = append(m.Keys, n.Content[i].Value)
		m.Vals = append(m.Vals, n.Content[i+1].Value)
	}
	return nil
}

// ---- engine ------------------------------------------------------------------------------

type Engine struct {
	packs   []*Pack
	secrets map[string]string
	Trace   func(format string, args ...any) // optional debug tracer
}

// Load reads every *.yaml pack in dirs; a pack file in a later dir replaces the
// same-named file from an earlier one (used for the expr-only alternative packs).
// secrets stands in for the process environment.
func Load(secrets map[string]string, dirs ...string) (*Engine, error) {
	byName := map[string]string{}
	for _, dir := range dirs {
		fs, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
		if err != nil {
			return nil, err
		}
		for _, f := range fs {
			byName[filepath.Base(f)] = f
		}
	}
	var files []string
	for _, f := range byName {
		files = append(files, f)
	}
	sort.Strings(files)
	e := &Engine{secrets: secrets}
	for _, f := range files {
		p, err := loadPack(f, secrets)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(f), err)
		}
		e.packs = append(e.packs, p)
	}
	return e, nil
}

func loadPack(file string, secrets map[string]string) (*Pack, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var p Pack
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&p); err != nil {
		return nil, err
	}
	p.dir = filepath.Dir(file)
	if p.auth, err = buildAuth(p.Auth, p.dir, secrets); err != nil {
		return nil, fmt.Errorf("auth: %w", err)
	}
	for i, name := range p.Vars.Keys {
		prog, err := compileExpr(p.Vars.Vals[i])
		if err != nil {
			return nil, fmt.Errorf("vars.%s: %w", name, err)
		}
		p.vars = append(p.vars, namedProg{name, prog})
	}
	for i, rs := range p.Rules {
		r, err := compileRule(rs, p.dir)
		if err != nil {
			return nil, fmt.Errorf("rules[%d] %s: %w", i, rs.Name, err)
		}
		p.rules = append(p.rules, r)
	}
	return &p, nil
}

func (p *Pack) matches(d *Delivery) bool {
	for _, r := range p.Routes {
		kind, prefix, _ := strings.Cut(r, " ")
		if kind == d.Kind && strings.HasPrefix(d.Path, prefix) {
			return true
		}
	}
	return false
}

// Result explains what happened to a delivery (for debugging and tests).
type Result struct {
	Pack   string
	Rule   string // rule name or index that matched; "" = no rule matched
	Layer  string // expr | starlark
	Drop   bool
	Events []Event
}

var ErrUnauthorized = fmt.Errorf("unauthorized")
var ErrNoRoute = fmt.Errorf("no route")

// Process turns one delivery into 0..N normalised events.
func (e *Engine) Process(d *Delivery) (*Result, error) {
	var p *Pack
	for _, c := range e.packs {
		if c.matches(d) {
			p = c
			break
		}
	}
	if p == nil {
		return nil, ErrNoRoute
	}
	res := &Result{Pack: p.Source}
	if d.Kind != "poll" { // polls are our own outbound requests; nothing to authenticate
		if err := p.auth.verify(d); err != nil {
			return res, fmt.Errorf("%w: %s: %v", ErrUnauthorized, p.Source, err)
		}
	}
	body, err := decodeJSON(d.Body)
	if err != nil {
		return res, fmt.Errorf("%s: bad payload: %w", p.Source, err)
	}
	hdr := map[string]any{}
	for k, v := range d.Headers {
		hdr[strings.ToLower(k)] = v
	}
	sum := sha256.Sum256(d.Body)
	env := map[string]any{
		"body": body, "headers": hdr, "kind": d.Kind, "path": d.Path,
		"rawhash": hex.EncodeToString(sum[:8]), "source": p.Source, "vars": nil, "item": nil,
	}
	vars := map[string]any{}
	env["vars"] = vars
	for _, v := range p.vars {
		val, err := runExpr(v.prog, env)
		if err != nil {
			return res, fmt.Errorf("%s vars.%s: %w", p.Source, v.name, err)
		}
		vars[v.name] = val
	}
	for i, r := range p.rules {
		ok, err := r.when(env)
		if err != nil {
			return res, fmt.Errorf("%s rule %s when: %w", p.Source, r.label(i), err)
		}
		if !ok {
			continue
		}
		res.Rule, res.Layer, res.Drop = r.label(i), r.layer(), r.spec.Drop
		if r.spec.Drop {
			e.tracef("%s: rule %s drops", p.Source, res.Rule)
			return res, nil
		}
		raws, err := r.produce(env, d)
		if err != nil {
			return res, fmt.Errorf("%s rule %s (%s): %w", p.Source, res.Rule, res.Layer, err)
		}
		for j, re := range raws {
			ev, err := normalise(p.Source, d, re)
			if err != nil {
				return res, fmt.Errorf("%s rule %s event %d: %w", p.Source, res.Rule, j, err)
			}
			res.Events = append(res.Events, ev)
		}
		e.tracef("%s: rule %s (%s) -> %d events", p.Source, res.Rule, res.Layer, len(res.Events))
		return res, nil
	}
	e.tracef("%s: no rule matched -> dropped", p.Source)
	return res, nil
}

func (e *Engine) tracef(f string, a ...any) {
	if e.Trace != nil {
		e.Trace(f, a...)
	}
}

// decodeJSON decodes with UseNumber and turns numbers into int64 when integral, else float64,
// so 64-bit ids (GitHub run ids, sizes) never go through float64.
func decodeJSON(b []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, err
	}
	return fixNumbers(v), nil
}

func fixNumbers(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			t[k] = fixNumbers(x)
		}
	case []any:
		for i, x := range t {
			t[i] = fixNumbers(x)
		}
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return i
		}
		f, _ := t.Float64()
		return f
	}
	return v
}

// ---- the layer-neutral raw event and its normaliser -----------------------------------

// rawEvent is what every layer hands back before normalisation.
type rawEvent struct {
	Type  string
	ID    any
	Keys  []kv
	Attrs []kv
}

type kv struct {
	K string
	V any
}

func normalise(source string, d *Delivery, r rawEvent) (Event, error) {
	if r.Type == "" {
		return Event{}, fmt.Errorf("event has no type")
	}
	ev := Event{Source: source, Type: r.Type, Time: d.At, Raw: json.RawMessage(d.Body)}
	if r.ID != nil {
		ev.ID = scalarString(r.ID)
	}
	for _, k := range r.Keys {
		for _, v := range flattenKey(k.V) {
			ev.Keys = append(ev.Keys, Key{Name: k.K, Value: v})
		}
	}
	for _, a := range r.Attrs {
		v, ok, err := attrValue(a.V)
		if err != nil {
			return ev, fmt.Errorf("attr %s: %w", a.K, err)
		}
		if ok {
			if ev.Attrs == nil {
				ev.Attrs = map[string]any{}
			}
			ev.Attrs[a.K] = v
		}
	}
	return ev, nil
}

func scalarString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case float64:
		if t == float64(int64(t)) {
			return fmt.Sprintf("%d", int64(t))
		}
		return fmt.Sprintf("%g", t)
	default:
		return fmt.Sprint(t)
	}
}

// flattenKey: nil, "" and "0"-ish zero ids are dropped; lists give repeated keys.
func flattenKey(v any) []string {
	switch t := v.(type) {
	case nil:
		return nil
	case []any:
		var out []string
		for _, x := range t {
			out = append(out, flattenKey(x)...)
		}
		return out
	case []string:
		var out []string
		for _, x := range t {
			out = append(out, flattenKey(x)...)
		}
		return out
	}
	s := scalarString(v)
	if s == "" {
		return nil
	}
	return []string{s}
}

// attrValue maps to the contract's value set: string, bool, int64, float64, []string.
// nil and "" mean "omit".
func attrValue(v any) (any, bool, error) {
	switch t := v.(type) {
	case nil:
		return nil, false, nil
	case string:
		return t, t != "", nil
	case bool:
		return t, true, nil
	case int:
		return int64(t), true, nil
	case int64:
		return t, true, nil
	case float64:
		if t == float64(int64(t)) {
			return int64(t), true, nil
		}
		return t, true, nil
	case []string:
		return t, len(t) > 0, nil
	case []any:
		out := make([]string, 0, len(t))
		for _, x := range t {
			out = append(out, scalarString(x))
		}
		return out, len(out) > 0, nil
	}
	return nil, false, fmt.Errorf("unsupported attribute type %T", v)
}
