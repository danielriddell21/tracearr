// Package corr is the "correlation in Starlark too" experiment (variant B''
// in research/04-plugin-dsl.md). The Go host only provides:
//
//   - a persistent key/value store (`state`), JSON-encoded, flushed to
//     <dir>/state.json after every event (atomic rename);
//   - random trace/span IDs;
//   - export(span_dict) -> builds an OTel ReadOnlySpan and hands it to an exporter.
//
// Everything else (which event opens/closes which span, parking out-of-order
// events, dedup, attempts, links) is written in models/*.star.
package corr

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/danielriddell21/tracearr/prototypes/def-starlark/defstar"
	"github.com/danielriddell21/tracearr/prototypes/fixtures"
	starjson "go.starlark.net/lib/json"
	"go.starlark.net/starlark"
	"go.starlark.net/starlarkstruct"
	"go.starlark.net/syntax"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/instrumentation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

// MaxSteps per on_event call.
const MaxSteps = 1_000_000

// Engine is one correlator "process". Restart = Close + New on the same dir.
type Engine struct {
	dir      string
	exp      sdktrace.SpanExporter
	res      *resource.Resource
	models   map[string]starlark.Callable // model name -> on_event
	route    map[string]string            // source -> model name
	state    map[string]string            // "model/key" -> JSON
	dirty    bool
	cur      string // model currently running (namespaces state)
	Steps    uint64 // steps used by the last Process
	encode   starlark.Value
	decode   starlark.Value
	modelDir string
	cache    map[string]starlark.StringDict
}

// New loads models from modelDir and state from dir.
func New(dir, modelDir string, route map[string]string, exp sdktrace.SpanExporter, res *resource.Resource) (*Engine, error) {
	e := &Engine{dir: dir, exp: exp, res: res, route: route, models: map[string]starlark.Callable{},
		state: map[string]string{}, modelDir: modelDir, cache: map[string]starlark.StringDict{},
		encode: starjson.Module.Members["encode"], decode: starjson.Module.Members["decode"]}
	if b, err := os.ReadFile(filepath.Join(dir, "state.json")); err == nil {
		if err := json.Unmarshal(b, &e.state); err != nil {
			return nil, fmt.Errorf("state.json: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	seen := map[string]bool{}
	for _, m := range route {
		if seen[m] {
			continue
		}
		seen[m] = true
		g, err := e.load(e.thread(m), m+".star")
		if err != nil {
			return nil, defstar.FormatErr(err)
		}
		fn, ok := g["on_event"].(starlark.Callable)
		if !ok {
			return nil, fmt.Errorf("%s.star: must define on_event(ev)", m)
		}
		e.models[m] = fn
	}
	return e, nil
}

func (e *Engine) thread(name string) *starlark.Thread {
	th := &starlark.Thread{Name: name, Load: e.load}
	th.SetMaxExecutionSteps(MaxSteps)
	return th
}

func (e *Engine) load(th *starlark.Thread, module string) (starlark.StringDict, error) {
	if strings.ContainsAny(module, `/\`) || !strings.HasSuffix(module, ".star") {
		return nil, fmt.Errorf("load(%q): only sibling .star files", module)
	}
	if g, ok := e.cache[module]; ok {
		return g, nil
	}
	src, err := os.ReadFile(filepath.Join(e.modelDir, module))
	if err != nil {
		return nil, err
	}
	g, err := starlark.ExecFileOptions(&syntax.FileOptions{}, th, module, src, e.predeclared())
	if err != nil {
		return nil, err
	}
	g.Freeze()
	e.cache[module] = g
	return g, nil
}

func (e *Engine) builtin(name string, fn func(th *starlark.Thread, args starlark.Tuple, kw []starlark.Tuple) (starlark.Value, error)) *starlark.Builtin {
	return starlark.NewBuiltin(name, func(th *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kw []starlark.Tuple) (starlark.Value, error) {
		return fn(th, args, kw)
	})
}

func (e *Engine) predeclared() starlark.StringDict {
	return starlark.StringDict{
		"json":   starjson.Module,
		"struct": starlark.NewBuiltin("struct", starlarkstruct.Make),
		"state": &starlarkstruct.Module{Name: "state", Members: starlark.StringDict{
			"get": e.builtin("state.get", func(th *starlark.Thread, args starlark.Tuple, kw []starlark.Tuple) (starlark.Value, error) {
				var k string
				var def starlark.Value = starlark.None
				if err := starlark.UnpackPositionalArgs("state.get", args, kw, 1, &k, &def); err != nil {
					return nil, err
				}
				raw, ok := e.state[e.cur+"/"+k]
				if !ok {
					return def, nil
				}
				return starlark.Call(th, e.decode, starlark.Tuple{starlark.String(raw)}, nil)
			}),
			"put": e.builtin("state.put", func(th *starlark.Thread, args starlark.Tuple, kw []starlark.Tuple) (starlark.Value, error) {
				var k string
				var v starlark.Value
				if err := starlark.UnpackPositionalArgs("state.put", args, kw, 2, &k, &v); err != nil {
					return nil, err
				}
				s, err := starlark.Call(th, e.encode, starlark.Tuple{v}, nil)
				if err != nil {
					return nil, fmt.Errorf("state.put(%q): value is not JSON-serialisable: %v", k, err)
				}
				e.state[e.cur+"/"+k] = string(s.(starlark.String))
				e.dirty = true
				return starlark.None, nil
			}),
			"delete": e.builtin("state.delete", func(th *starlark.Thread, args starlark.Tuple, kw []starlark.Tuple) (starlark.Value, error) {
				var k string
				if err := starlark.UnpackPositionalArgs("state.delete", args, kw, 1, &k); err != nil {
					return nil, err
				}
				delete(e.state, e.cur+"/"+k)
				e.dirty = true
				return starlark.None, nil
			}),
		}},
		"new_trace_id": e.builtin("new_trace_id", func(*starlark.Thread, starlark.Tuple, []starlark.Tuple) (starlark.Value, error) {
			return starlark.String(randHex(16)), nil
		}),
		"new_span_id": e.builtin("new_span_id", func(*starlark.Thread, starlark.Tuple, []starlark.Tuple) (starlark.Value, error) {
			return starlark.String(randHex(8)), nil
		}),
		"export": e.builtin("export", func(th *starlark.Thread, args starlark.Tuple, kw []starlark.Tuple) (starlark.Value, error) {
			var d *starlark.Dict
			if err := starlark.UnpackPositionalArgs("export", args, kw, 1, &d); err != nil {
				return nil, err
			}
			s, err := starlark.Call(th, e.encode, starlark.Tuple{d}, nil)
			if err != nil {
				return nil, err
			}
			return starlark.None, e.export([]byte(s.(starlark.String)))
		}),
	}
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// EventDict is the Starlark-side shape of a contract Event:
// {source,type,ts(unix ns),id,keys:{name:[v...]},attrs:{}}. Being a plain
// dict it can be parked in state as-is.
func EventDict(ev fixtures.Event) ([]byte, error) {
	keys := map[string][]string{}
	order := []string{}
	for _, k := range ev.Keys {
		if _, ok := keys[k.Name]; !ok {
			order = append(order, k.Name)
		}
		keys[k.Name] = append(keys[k.Name], k.Value)
	}
	_ = order
	return json.Marshal(map[string]any{
		"source": ev.Source, "type": ev.Type, "ts": ev.Time.UnixNano(), "id": ev.ID, "keys": keys, "attrs": ev.Attrs,
	})
}

// Process routes one Event to its model's on_event and persists state.
func (e *Engine) Process(ev fixtures.Event) error {
	m, ok := e.route[ev.Source]
	if !ok {
		return fmt.Errorf("no model for source %q", ev.Source)
	}
	raw, err := EventDict(ev)
	if err != nil {
		return err
	}
	th := e.thread(m + ".on_event")
	e.cur = m
	v, err := starlark.Call(th, e.decode, starlark.Tuple{starlark.String(raw)}, nil)
	if err != nil {
		return err
	}
	_, err = starlark.Call(th, e.models[m], starlark.Tuple{v}, nil)
	e.Steps = th.ExecutionSteps()
	if err != nil {
		return defstar.FormatErr(err)
	}
	return e.Flush()
}

// Flush writes state.json atomically when something changed.
func (e *Engine) Flush() error {
	if !e.dirty {
		return nil
	}
	b, err := json.Marshal(e.state)
	if err != nil {
		return err
	}
	tmp := filepath.Join(e.dir, "state.json.tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	e.dirty = false
	return os.Rename(tmp, filepath.Join(e.dir, "state.json"))
}

// StateSize is the persisted state in bytes.
func (e *Engine) StateSize() int {
	b, _ := json.Marshal(e.state)
	return len(b)
}

// Close flushes; the engine must not be used afterwards.
func (e *Engine) Close() error { return e.Flush() }

type spanJSON struct {
	TraceID   string         `json:"trace_id"`
	SpanID    string         `json:"span_id"`
	ParentID  string         `json:"parent_id"`
	Name      string         `json:"name"`
	Kind      string         `json:"kind"`
	Start     int64          `json:"start"`
	End       int64          `json:"end"`
	Status    string         `json:"status"`
	ErrorType string         `json:"error_type"`
	Attrs     map[string]any `json:"attrs"`
	Events    []struct {
		Name  string         `json:"name"`
		TS    int64          `json:"ts"`
		Attrs map[string]any `json:"attrs"`
	} `json:"events"`
	Links []struct {
		TraceID string         `json:"trace_id"`
		SpanID  string         `json:"span_id"`
		Attrs   map[string]any `json:"attrs"`
	} `json:"links"`
}

var kinds = map[string]trace.SpanKind{"SERVER": trace.SpanKindServer, "CLIENT": trace.SpanKindClient,
	"INTERNAL": trace.SpanKindInternal, "PRODUCER": trace.SpanKindProducer, "CONSUMER": trace.SpanKindConsumer}

func (e *Engine) export(raw []byte) error {
	var s spanJSON
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(&s); err != nil {
		return fmt.Errorf("export: %v", err)
	}
	tid, err := trace.TraceIDFromHex(s.TraceID)
	if err != nil {
		return fmt.Errorf("export %q: trace_id: %v", s.Name, err)
	}
	sid, err := trace.SpanIDFromHex(s.SpanID)
	if err != nil {
		return fmt.Errorf("export %q: span_id: %v", s.Name, err)
	}
	if s.End < s.Start {
		return fmt.Errorf("export %q: end before start", s.Name)
	}
	stub := tracetest.SpanStub{
		Name:                 s.Name,
		SpanContext:          trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid, TraceFlags: trace.FlagsSampled}),
		SpanKind:             kinds[s.Kind],
		StartTime:            time.Unix(0, s.Start).UTC(),
		EndTime:              time.Unix(0, s.End).UTC(),
		Attributes:           attrs(s.Attrs),
		Resource:             e.res,
		InstrumentationScope: instrumentation.Scope{Name: "tracearr/def-starlark"},
	}
	if s.ParentID != "" {
		pid, err := trace.SpanIDFromHex(s.ParentID)
		if err != nil {
			return fmt.Errorf("export %q: parent_id: %v", s.Name, err)
		}
		stub.Parent = trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: pid, TraceFlags: trace.FlagsSampled})
	}
	switch s.Status {
	case "OK":
		stub.Status = sdktrace.Status{Code: codes.Ok}
	case "ERROR":
		stub.Status = sdktrace.Status{Code: codes.Error, Description: s.ErrorType}
		if s.ErrorType != "" {
			stub.Attributes = append(stub.Attributes, attribute.String("error.type", s.ErrorType))
		}
	}
	for _, ev := range s.Events {
		stub.Events = append(stub.Events, sdktrace.Event{Name: ev.Name, Time: time.Unix(0, ev.TS).UTC(), Attributes: attrs(ev.Attrs)})
	}
	for _, l := range s.Links {
		lt, err1 := trace.TraceIDFromHex(l.TraceID)
		ls, err2 := trace.SpanIDFromHex(l.SpanID)
		if err1 != nil || err2 != nil {
			return fmt.Errorf("export %q: bad link", s.Name)
		}
		stub.Links = append(stub.Links, sdktrace.Link{
			SpanContext: trace.NewSpanContext(trace.SpanContextConfig{TraceID: lt, SpanID: ls, TraceFlags: trace.FlagsSampled}),
			Attributes:  attrs(l.Attrs)})
	}
	return e.exp.ExportSpans(context.Background(), []sdktrace.ReadOnlySpan{stub.Snapshot()})
}

func attrs(m map[string]any) []attribute.KeyValue {
	var out []attribute.KeyValue
	for k, v := range m {
		switch v := v.(type) {
		case string:
			out = append(out, attribute.String(k, v))
		case bool:
			out = append(out, attribute.Bool(k, v))
		case json.Number:
			if i, err := v.Int64(); err == nil {
				out = append(out, attribute.Int64(k, i))
			} else if f, err := v.Float64(); err == nil {
				out = append(out, attribute.Float64(k, f))
			}
		case []any:
			ss := make([]string, 0, len(v))
			for _, x := range v {
				ss = append(ss, fmt.Sprint(x))
			}
			out = append(out, attribute.StringSlice(k, ss))
		case nil:
		default:
			out = append(out, attribute.String(k, fmt.Sprint(v)))
		}
	}
	return out
}
