package def

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/danielriddell21/tracearr/prototypes/fixtures"
)

var (
	ErrNoRoute    = errors.New("no source for this ingress")
	ErrBadPayload = errors.New("bad payload")
)

// Delivery is one inbound request (or poll response).
type Delivery struct {
	Kind    string // webhook | script | poll
	Path    string // request path, or "METHOD URL" for polls
	Headers map[string]string
	Body    []byte // exact wire bytes
	At      time.Time
}

// Route returns the source for a delivery.
func (s *Set) Route(kind, path string) *Source {
	for _, src := range s.Sources {
		if src.Ingress.Kind != kind {
			continue
		}
		if kind == "poll" {
			if strings.HasPrefix(path, src.Ingress.Path) {
				return src
			}
		} else if path == src.Ingress.Path {
			return src
		}
	}
	return nil
}

// Handle runs auth, decode, and the definition. 0 events with a nil error
// means "accepted, dropped".
func (s *Set) Handle(d Delivery) ([]fixtures.Event, error) {
	src := s.Route(d.Kind, d.Path)
	if src == nil {
		return nil, fmt.Errorf("%w: %s %s", ErrNoRoute, d.Kind, d.Path)
	}
	return src.Handle(d)
}

func (src *Source) Handle(d Delivery) ([]fixtures.Event, error) {
	if len(d.Body) > src.Ingress.MaxBody {
		return nil, fmt.Errorf("%w: body exceeds %d bytes", ErrBadPayload, src.Ingress.MaxBody)
	}
	h := make(map[string]string, len(d.Headers))
	for k, v := range d.Headers {
		h[strings.ToLower(k)] = v
	}
	if err := src.auth(h, d.Body, d.At); err != nil {
		return nil, fmt.Errorf("source %s: %w", src.Name, err)
	}
	var body any
	if err := json.Unmarshal(d.Body, &body); err != nil {
		return nil, fmt.Errorf("source %s: %w: %v", src.Name, ErrBadPayload, err)
	}
	return src.Eval(body, h, d)
}

// runtimeErr reports which YAML leaf failed at runtime.
func (src *Source) runtimeErr(e cExpr, path string, err error) error {
	return fmt.Errorf("source %s (%s:%d:%d) %s: %w: %v", src.Name, src.File, e.src.Line, e.src.Col, path, ErrBadPayload, err)
}

// Eval runs the definition over an already-decoded body (bench hook).
func (src *Source) Eval(body any, h map[string]string, d Delivery) ([]fixtures.Event, error) {
	vars := make(map[string]any, len(src.vars))
	act := map[string]any{"body": body, "headers": h, "source": src.Name, "path": d.Path, "vars": vars}
	for _, v := range src.vars {
		r, err := v.e.prog.Eval(act)
		if err != nil {
			return nil, src.runtimeErr(v.e, "vars."+v.name, err)
		}
		vars[v.name] = r
	}
	for _, r := range src.rules {
		ok, err := r.match.prog.Eval(act)
		if err != nil {
			return nil, src.runtimeErr(r.match, "events["+r.name+"].match", err)
		}
		b, isBool := ok.(bool)
		if !isBool {
			return nil, src.runtimeErr(r.match, "events["+r.name+"].match", fmt.Errorf("must return bool, got %T", ok))
		}
		if !b {
			continue
		}
		if r.drop {
			return nil, nil
		}
		items := []any{nil}
		if r.forEach != nil {
			l, err := r.forEach.prog.Eval(act)
			if err != nil {
				return nil, src.runtimeErr(*r.forEach, "events["+r.name+"].for_each", err)
			}
			switch x := l.(type) {
			case nil:
				items = nil
			case []any:
				items = x
			default:
				return nil, src.runtimeErr(*r.forEach, "events["+r.name+"].for_each", fmt.Errorf("must return a list, got %T", l))
			}
		}
		out := make([]fixtures.Event, 0, len(items))
		for _, it := range items {
			if r.forEach != nil {
				act[r.as] = it
			}
			ev, err := src.build(r, act, d)
			if err != nil {
				return nil, err
			}
			out = append(out, ev)
		}
		if r.forEach != nil {
			delete(act, r.as)
		}
		return out, nil
	}
	return nil, nil // no rule matched: dropped
}

func (src *Source) tmpl(t cTemplate, act map[string]any, path string) (string, error) {
	if len(t.parts) == 0 {
		return t.lits[0], nil
	}
	var b strings.Builder
	for i, p := range t.parts {
		b.WriteString(t.lits[i])
		v, err := p.prog.Eval(act)
		if err != nil {
			return "", src.runtimeErr(p, path, err)
		}
		b.WriteString(Str(v))
	}
	b.WriteString(t.lits[len(t.lits)-1])
	return b.String(), nil
}

func (src *Source) build(r cRule, act map[string]any, d Delivery) (fixtures.Event, error) {
	p := "events[" + r.name + "]"
	ev := fixtures.Event{Source: src.Name, Time: d.At, Raw: d.Body, Keys: []fixtures.Key{}}
	var err error
	if ev.Type, err = src.tmpl(r.typ, act, p+".type"); err != nil {
		return ev, err
	}
	if len(r.id.lits) > 0 {
		if ev.ID, err = src.tmpl(r.id, act, p+".id"); err != nil {
			return ev, err
		}
	}
	for _, k := range r.keys {
		v, err := k.e.prog.Eval(act)
		if err != nil {
			return ev, src.runtimeErr(k.e, p+".keys."+k.name, err)
		}
		for _, s := range normKeys(v) {
			ev.Keys = append(ev.Keys, fixtures.Key{Name: k.name, Value: s})
		}
	}
	for _, a := range r.attrs {
		v, err := a.e.prog.Eval(act)
		if err != nil {
			return ev, src.runtimeErr(a.e, p+".attrs."+a.name, err)
		}
		nv, ok, err := normAttr(v, a.typ)
		if err != nil {
			return ev, src.runtimeErr(a.e, p+".attrs."+a.name, err)
		}
		if ok {
			if ev.Attrs == nil {
				ev.Attrs = map[string]any{}
			}
			ev.Attrs[a.name] = nv
		}
	}
	return ev, nil
}

// Live holds the current Set and swaps it atomically on reload. A reload
// that fails to compile leaves the previous Set serving.
type Live struct{ cur atomic.Pointer[Set] }

func (l *Live) Get() *Set { return l.cur.Load() }

func (l *Live) Reload(dir string, eng Engine, secret func(string) string) error {
	s, err := LoadDir(dir, eng, secret)
	if err != nil {
		return err
	}
	l.cur.Store(s)
	return nil
}

// EventView is the `event` variable visible to TraceModel expressions.
func EventView(e fixtures.Event) map[string]any {
	keys := map[string]any{}
	for _, k := range e.Keys {
		if _, ok := keys[k.Name]; !ok {
			keys[k.Name] = k.Value
		}
	}
	attrs := map[string]any{}
	for k, v := range e.Attrs {
		if ss, ok := v.([]string); ok {
			l := make([]any, len(ss))
			for i, s := range ss {
				l[i] = s
			}
			v = l
		}
		attrs[k] = v
	}
	return map[string]any{"source": e.Source, "type": e.Type, "id": e.ID, "keys": keys, "attrs": attrs}
}

// SpanName evaluates the model's span rules for an event.
func (m *Model) SpanName(e fixtures.Event) (name, kind string, ok bool, err error) {
	act := map[string]any{"event": EventView(e)}
	for _, r := range m.Spans {
		v, err := r.When.prog.Eval(act)
		if err != nil {
			return "", "", false, err
		}
		if b, _ := v.(bool); b {
			n, err := (&Source{Name: m.Name}).tmpl(r.Name, act, "span.name")
			return n, r.Kind, true, err
		}
	}
	return "", "", false, nil
}

// RootName evaluates the root name template for the trace's first event.
func (m *Model) RootName(e fixtures.Event) (string, error) {
	return (&Source{Name: m.Name}).tmpl(m.Root, map[string]any{"event": EventView(e)}, "root.name")
}
