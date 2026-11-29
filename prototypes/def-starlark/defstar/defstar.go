// Package defstar runs per-source Starlark "packs" that turn a raw delivery
// into normalised fixtures.Event values (the D6 contract).
//
// A pack is one .star file per source exposing:
//
//	def verify(req) -> True | False | "reason"    (optional; omitted = no auth)
//	def handle(req) -> [event(...), ...]          (empty list / None = drop)
//
// Packs may load("common.star", "x") siblings from the same directory, and
// nothing else.
package defstar

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/danielriddell21/tracearr/prototypes/fixtures"
	startime "go.starlark.net/lib/time"
	"go.starlark.net/starlark"
	"go.starlark.net/starlarkstruct"
	"go.starlark.net/syntax"
)

// DefaultMaxSteps bounds one verify()+handle() call. A season-pack grab
// (10 episodes) needs ~3k steps; see RESULTS.md.
const DefaultMaxSteps = 200_000

var fileOpts = &syntax.FileOptions{} // no while, no recursion, no top-level if/for

// Request is what the receiver hands a pack.
type Request struct {
	Source  string
	Kind    string // webhook | script | poll
	Path    string
	Headers map[string]string
	Body    []byte // exact wire bytes
	At      time.Time
}

// ErrRejected is returned (wrapped) when verify() says no.
var ErrRejected = errors.New("rejected")

// Pack is a loaded source definition.
type Pack struct {
	Name     string
	File     string
	MaxSteps uint64
	verify   starlark.Callable
	handle   starlark.Callable
	globals  starlark.StringDict
}

// Loader loads packs from one directory and caches load()ed modules.
type Loader struct {
	Dir     string
	Secrets map[string]string
	Print   func(string) // where print() goes; nil = discard

	mu    sync.Mutex
	cache map[string]*entry
}

type entry struct {
	globals starlark.StringDict
	err     error
}

func (l *Loader) predeclared() starlark.StringDict { return Builtins(l.Secrets) }

func (l *Loader) thread(name string, steps uint64) *starlark.Thread {
	th := &starlark.Thread{Name: name, Load: l.load}
	th.Print = func(_ *starlark.Thread, msg string) {
		if l.Print != nil {
			l.Print(msg)
		}
	}
	if steps > 0 {
		th.SetMaxExecutionSteps(steps)
	}
	return th
}

// load implements load("x.star", ...): sibling files only, no paths.
func (l *Loader) load(th *starlark.Thread, module string) (starlark.StringDict, error) {
	if strings.ContainsAny(module, `/\`) || !strings.HasSuffix(module, ".star") {
		return nil, fmt.Errorf("load(%q): only sibling .star files may be loaded", module)
	}
	l.mu.Lock()
	if l.cache == nil {
		l.cache = map[string]*entry{}
	}
	if e, ok := l.cache[module]; ok {
		l.mu.Unlock()
		if e == nil {
			return nil, fmt.Errorf("load(%q): cycle", module)
		}
		return e.globals, e.err
	}
	l.cache[module] = nil
	l.mu.Unlock()
	g, err := l.execFile(th, filepath.Join(l.Dir, module))
	l.mu.Lock()
	l.cache[module] = &entry{g, err}
	l.mu.Unlock()
	return g, err
}

func (l *Loader) execFile(th *starlark.Thread, path string) (starlark.StringDict, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	g, err := starlark.ExecFileOptions(fileOpts, th, filepath.Base(path), src, l.predeclared())
	if err != nil {
		return nil, err
	}
	g.Freeze()
	return g, nil
}

// LoadPack loads <Dir>/<name>.star.
func (l *Loader) LoadPack(name string) (*Pack, error) {
	return l.LoadFile(name, filepath.Join(l.Dir, name+".star"))
}

// LoadFile loads a pack from an explicit file (used for the buggy-pack demos).
func (l *Loader) LoadFile(name, path string) (*Pack, error) {
	g, err := l.execFile(l.thread("load:"+name, 1_000_000), path)
	if err != nil {
		return nil, FormatErr(err)
	}
	p := &Pack{Name: name, File: path, MaxSteps: DefaultMaxSteps, globals: g}
	if v, ok := g["verify"].(starlark.Callable); ok {
		p.verify = v
	}
	h, ok := g["handle"].(starlark.Callable)
	if !ok {
		return nil, fmt.Errorf("%s: pack must define handle(req)", filepath.Base(path))
	}
	p.handle = h
	return p, nil
}

// Globals exposes the pack's frozen globals (for pack tests).
func (p *Pack) Globals() starlark.StringDict { return p.globals }

// ReqValue builds the Starlark `req` value.
func ReqValue(r Request) starlark.Value {
	hdr := starlark.NewDict(len(r.Headers))
	lower := map[string]string{}
	for k, v := range r.Headers {
		lk := strings.ToLower(k)
		lower[lk] = v
		_ = hdr.SetKey(starlark.String(lk), starlark.String(v))
	}
	hdr.Freeze()
	var decoded starlark.Value
	body := string(r.Body)
	return starlarkstruct.FromStringDict(starlark.String("req"), starlark.StringDict{
		"source":  starlark.String(r.Source),
		"kind":    starlark.String(r.Kind),
		"path":    starlark.String(r.Path),
		"body":    starlark.String(body),
		"at":      startime.Time(r.At),
		"headers": hdr,
		"header": starlark.NewBuiltin("req.header", func(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kw []starlark.Tuple) (starlark.Value, error) {
			var name string
			if err := starlark.UnpackPositionalArgs(b.Name(), args, kw, 1, &name); err != nil {
				return nil, err
			}
			return starlark.String(lower[strings.ToLower(name)]), nil
		}),
		// req.json() decodes the body once per request.
		"json": starlark.NewBuiltin("req.json", func(th *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kw []starlark.Tuple) (starlark.Value, error) {
			if decoded != nil {
				return decoded, nil
			}
			dec := Builtins(nil)["json"].(*starlarkstruct.Module).Members["decode"]
			v, err := starlark.Call(th, dec, starlark.Tuple{starlark.String(body)}, nil)
			if err != nil {
				return nil, fmt.Errorf("req.json: body is not JSON: %v", err)
			}
			decoded = v
			return v, nil
		}),
	})
}

// Verify runs the pack's verify(req). Packs without verify accept everything.
func (p *Pack) Verify(l *Loader, r Request) error {
	if p.verify == nil {
		return nil
	}
	th := l.thread(p.Name+".verify", p.MaxSteps)
	v, err := starlark.Call(th, p.verify, starlark.Tuple{ReqValue(r)}, nil)
	if err != nil {
		return FormatErr(err)
	}
	switch v := v.(type) {
	case starlark.Bool:
		if !v {
			return fmt.Errorf("%s: %w", p.Name, ErrRejected)
		}
		return nil
	case starlark.String:
		return fmt.Errorf("%s: %w: %s", p.Name, ErrRejected, string(v))
	}
	return fmt.Errorf("%s.verify: must return bool or string, got %s", p.Name, v.Type())
}

// Handle runs handle(req) and converts its result.
func (p *Pack) Handle(l *Loader, r Request) ([]fixtures.Event, error) {
	th := l.thread(p.Name+".handle", p.MaxSteps)
	v, err := starlark.Call(th, p.handle, starlark.Tuple{ReqValue(r)}, nil)
	if err != nil {
		return nil, FormatErr(err)
	}
	return ToEvents(p.Name, r, v)
}

// Steps reports how many steps the last call on a fresh thread took; used by
// the cost test.
func (p *Pack) HandleSteps(l *Loader, r Request) (uint64, error) {
	th := l.thread(p.Name+".handle", p.MaxSteps)
	_, err := starlark.Call(th, p.handle, starlark.Tuple{ReqValue(r)}, nil)
	return th.ExecutionSteps(), err
}

// ToEvents converts handle()'s return value into contract Events.
func ToEvents(source string, r Request, v starlark.Value) ([]fixtures.Event, error) {
	if v == starlark.None {
		return nil, nil
	}
	list, ok := v.(*starlark.List)
	if !ok {
		return nil, fmt.Errorf("%s.handle: must return a list of event(...), got %s", source, v.Type())
	}
	raw := json.RawMessage(nil)
	if json.Valid(r.Body) {
		raw = json.RawMessage(r.Body)
	}
	out := make([]fixtures.Event, 0, list.Len())
	for i := 0; i < list.Len(); i++ {
		s, ok := list.Index(i).(*starlarkstruct.Struct)
		if !ok || s.Constructor() != eventCtor {
			return nil, fmt.Errorf("%s.handle: element %d is %s, not event(...)", source, i, list.Index(i).Type())
		}
		ev := fixtures.Event{Source: source, Time: r.At, Raw: raw}
		typ, _ := s.Attr("type")
		ev.Type = string(typ.(starlark.String))
		id, _ := s.Attr("id")
		ev.ID = string(id.(starlark.String))
		if t, _ := s.Attr("time"); t != starlark.None {
			ev.Time = time.Time(t.(startime.Time)).UTC()
		}
		keys, _ := s.Attr("keys")
		kd, ok := keys.(*starlark.Dict)
		if !ok {
			return nil, fmt.Errorf("%s.handle: event %q keys must be a dict", source, ev.Type)
		}
		for _, it := range kd.Items() {
			name, ok := starlark.AsString(it[0])
			if !ok {
				return nil, fmt.Errorf("%s.handle: event %q key names must be strings", source, ev.Type)
			}
			vals := []starlark.Value{it[1]}
			if l, ok := it[1].(*starlark.List); ok {
				vals = vals[:0]
				for j := 0; j < l.Len(); j++ {
					vals = append(vals, l.Index(j))
				}
			}
			for _, kv := range vals {
				s, err := keyString(kv)
				if err != nil {
					return nil, fmt.Errorf("%s.handle: event %q key %q: %v", source, ev.Type, name, err)
				}
				if s != "" {
					ev.Keys = append(ev.Keys, fixtures.Key{Name: name, Value: s})
				}
			}
		}
		attrs, _ := s.Attr("attrs")
		ad, ok := attrs.(*starlark.Dict)
		if !ok {
			return nil, fmt.Errorf("%s.handle: event %q attrs must be a dict", source, ev.Type)
		}
		ev.Attrs = map[string]any{}
		for _, it := range ad.Items() {
			name, _ := starlark.AsString(it[0])
			gv, err := attrValue(it[1])
			if err != nil {
				return nil, fmt.Errorf("%s.handle: event %q attr %q: %v", source, ev.Type, name, err)
			}
			if gv != nil {
				ev.Attrs[name] = gv
			}
		}
		out = append(out, ev)
	}
	return out, nil
}

func keyString(v starlark.Value) (string, error) {
	switch v := v.(type) {
	case starlark.NoneType:
		return "", nil
	case starlark.String:
		return string(v), nil
	case starlark.Int:
		return v.String(), nil
	}
	return "", fmt.Errorf("value must be string or int, got %s", v.Type())
}

// attrValue maps Starlark to OTel-able Go values; None drops the attribute.
func attrValue(v starlark.Value) (any, error) {
	switch v := v.(type) {
	case starlark.NoneType:
		return nil, nil
	case starlark.String:
		if v == "" {
			return nil, nil
		}
		return string(v), nil
	case starlark.Bool:
		return bool(v), nil
	case starlark.Int:
		i, ok := v.Int64()
		if !ok {
			return nil, fmt.Errorf("int out of range")
		}
		return i, nil
	case starlark.Float:
		f := float64(v)
		if f == math.Trunc(f) && math.Abs(f) < 1<<53 {
			return int64(f), nil
		}
		return f, nil
	case *starlark.List:
		out := make([]string, 0, v.Len())
		for i := 0; i < v.Len(); i++ {
			s, ok := starlark.AsString(v.Index(i))
			if !ok {
				return nil, fmt.Errorf("list attrs must hold strings, got %s", v.Index(i).Type())
			}
			out = append(out, s)
		}
		return out, nil
	}
	return nil, fmt.Errorf("unsupported attr type %s", v.Type())
}

// FormatErr turns a Starlark EvalError into a message carrying its backtrace.
func FormatErr(err error) error {
	var ee *starlark.EvalError
	if errors.As(err, &ee) {
		return fmt.Errorf("%s", ee.Backtrace())
	}
	return err
}
