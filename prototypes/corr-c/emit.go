package corrc

// Emission: build a complete, already-ended span with explicit IDs and past
// timestamps (tracetest.SpanStub -> ReadOnlySpan) and hand it straight to
// SpanExporters. No TracerProvider, no IDGenerator, no open spans. A Collector
// receiver would build ptrace.Traces the same way.

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/instrumentation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

type SpanEvent struct {
	Name  string         `json:"name"`
	Time  time.Time      `json:"time"`
	Attrs map[string]any `json:"attrs,omitempty"`
}

type SpanLink struct {
	TraceID trace.TraceID  `json:"trace_id"`
	SpanID  trace.SpanID   `json:"span_id"`
	Attrs   map[string]any `json:"attrs,omitempty"`
}

// SpanRecord is the engine's output: one complete span.
type SpanRecord struct {
	TraceID  trace.TraceID
	SpanID   trace.SpanID
	ParentID trace.SpanID // zero = root
	Name     string
	Kind     trace.SpanKind
	Start    time.Time
	End      time.Time
	Attrs    map[string]any
	Events   []SpanEvent
	Links    []SpanLink
	Error    string // error.type; "" = OK
}

// Emitter receives complete spans.
type Emitter interface{ Emit(SpanRecord) }

// ExportEmitter converts records and exports them synchronously to every exporter.
type ExportEmitter struct {
	mu        sync.Mutex
	Res       *resource.Resource
	Exporters []sdktrace.SpanExporter
	Errs      []error
}

func NewExportEmitter(service string, exps ...sdktrace.SpanExporter) *ExportEmitter {
	res := resource.NewSchemaless(attribute.String("service.name", service))
	return &ExportEmitter{Res: res, Exporters: exps}
}

func (e *ExportEmitter) Emit(r SpanRecord) {
	ro := ToStub(r, e.Res).Snapshot()
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, x := range e.Exporters {
		if err := x.ExportSpans(context.Background(), []sdktrace.ReadOnlySpan{ro}); err != nil {
			e.Errs = append(e.Errs, err)
		}
	}
}

// ToStub builds the SDK span stub. TraceFlags = sampled only: the W3C
// "random" flag is NOT set because the IDs are derived.
func ToStub(r SpanRecord, res *resource.Resource) tracetest.SpanStub {
	sc := trace.NewSpanContext(trace.SpanContextConfig{TraceID: r.TraceID, SpanID: r.SpanID, TraceFlags: trace.FlagsSampled})
	var parent trace.SpanContext
	if r.ParentID.IsValid() {
		parent = trace.NewSpanContext(trace.SpanContextConfig{TraceID: r.TraceID, SpanID: r.ParentID, TraceFlags: trace.FlagsSampled, Remote: true})
	}
	st := sdktrace.Status{Code: codes.Ok}
	attrs := toKV(r.Attrs)
	if r.Error != "" {
		st = sdktrace.Status{Code: codes.Error, Description: r.Error}
		attrs = append(attrs, attribute.String("error.type", r.Error))
	}
	var evs []sdktrace.Event
	for _, e := range r.Events {
		evs = append(evs, sdktrace.Event{Name: e.Name, Time: e.Time, Attributes: toKV(e.Attrs)})
	}
	var links []sdktrace.Link
	for _, l := range r.Links {
		links = append(links, sdktrace.Link{
			SpanContext: trace.NewSpanContext(trace.SpanContextConfig{TraceID: l.TraceID, SpanID: l.SpanID, TraceFlags: trace.FlagsSampled}),
			Attributes:  toKV(l.Attrs),
		})
	}
	return tracetest.SpanStub{
		Name: r.Name, SpanContext: sc, Parent: parent, SpanKind: r.Kind,
		StartTime: r.Start, EndTime: r.End, Attributes: attrs, Events: evs, Links: links,
		Status: st, Resource: res,
		InstrumentationScope: instrumentation.Scope{Name: "tracearr/proto-corr-c"},
	}
}

func toKV(m map[string]any) []attribute.KeyValue {
	keys := make([]string, 0, len(m))
	for k := range m {
		if strings.HasPrefix(k, "_") { // internal helper attrs never leave the engine
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []attribute.KeyValue
	for _, k := range keys {
		switch v := m[k].(type) {
		case string:
			out = append(out, attribute.String(k, v))
		case bool:
			out = append(out, attribute.Bool(k, v))
		case int:
			out = append(out, attribute.Int64(k, int64(v)))
		case int64:
			out = append(out, attribute.Int64(k, v))
		case float64: // JSON round-trip through the store turns ints into float64
			if v == float64(int64(v)) {
				out = append(out, attribute.Int64(k, int64(v)))
			} else {
				out = append(out, attribute.Float64(k, v))
			}
		case []string:
			out = append(out, attribute.StringSlice(k, v))
		case []any:
			ss := make([]string, 0, len(v))
			for _, x := range v {
				if s, ok := x.(string); ok {
					ss = append(ss, s)
				}
			}
			out = append(out, attribute.StringSlice(k, ss))
		}
	}
	return out
}

// Exporter is the SDK span exporter interface, re-exported for cmd/emit.
type Exporter = sdktrace.SpanExporter
