package longspan

// Opt-in: PROTO_BACKENDS=1 go test -run TestBackendsDupLate -v
// Duplicate handling (same span ID exported twice, identically and with a
// different end) and late-root behaviour (children first, root minutes later),
// with 2-day-old timestamps.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/trace"
)

func TestBackendsDupLate(t *testing.T) {
	if os.Getenv("PROTO_BACKENDS") == "" {
		t.Skip("PROTO_BACKENDS")
	}
	runID := strconv.FormatInt(time.Now().Unix(), 36)
	t0 := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Second)
	salt := "duplate" + runID
	tid := TraceIDFor(salt, "w", "root")
	rootSC := trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: SpanIDFor(salt, "w", "root"), TraceFlags: trace.FlagsSampled, Remote: true})
	tid2 := TraceIDFor(salt, "late", "root")
	root2 := trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid2, SpanID: SpanIDFor(salt, "late", "root"), TraceFlags: trace.FlagsSampled, Remote: true})

	exps := map[string]*struct {
		tp interface{ ForceFlush(context.Context) error }
	}{}
	_ = exps
	var tps []*struct {
		ep endpoint
		b  *base
		tp interface{ ForceFlush(context.Context) error }
	}
	for _, ep := range endpoints {
		e, err := otlptracehttp.New(context.Background(), otlptracehttp.WithEndpoint(ep.otlp), otlptracehttp.WithInsecure())
		if err != nil {
			t.Fatal(err)
		}
		tp := NewProvider("proto-longspan-duplate-late", []attribute.KeyValue{attribute.String("proto.run", runID)}, e)
		tps = append(tps, &struct {
			ep endpoint
			b  *base
			tp interface{ ForceFlush(context.Context) error }
		}{ep, &base{tr: tp.Tracer("x"), salt: salt}, tp})
	}
	emit := func(b *base, o emitOpts) { b.emit(o) }
	for _, x := range tps {
		// duplicates: step "s1" exported twice identically, then "s2" twice with different end; root once.
		for i := 0; i < 2; i++ {
			emit(x.b, emitOpts{parent: rootSC, tid: tid, sid: SpanIDFor(salt, "w", "s1"), name: "dup.identical", start: t0, end: t0.Add(time.Hour)})
		}
		emit(x.b, emitOpts{parent: rootSC, tid: tid, sid: SpanIDFor(salt, "w", "s2"), name: "dup.changed", start: t0, end: t0.Add(time.Hour)})
		emit(x.b, emitOpts{parent: rootSC, tid: tid, sid: SpanIDFor(salt, "w", "s2"), name: "dup.changed", start: t0, end: t0.Add(5 * time.Hour)})
		emit(x.b, emitOpts{tid: tid, sid: rootSC.SpanID(), name: "dup.root", start: t0, end: t0.Add(6 * time.Hour)})
		// late root: children now, root later
		emit(x.b, emitOpts{parent: root2, tid: tid2, sid: SpanIDFor(salt, "late", "c1"), name: "late.child", start: t0.Add(time.Hour), end: t0.Add(2 * time.Hour)})
		_ = x.tp.ForceFlush(context.Background())
	}
	time.Sleep(25 * time.Second)
	out := map[string]any{}
	snap := func(label string) {
		for _, x := range tps {
			var v1, v2 traceView
			if x.ep.name == "jaeger" {
				v1, v2 = jaegerByID(x.ep.query, tid.String()), jaegerByID(x.ep.query, tid2.String())
			} else {
				v1, v2 = tempoByID(x.ep.query, tid.String()), tempoByID(x.ep.query, tid2.String())
			}
			out[label+"/"+x.ep.name+"/dup"] = v1
			out[label+"/"+x.ep.name+"/late"] = v2
			if x.ep.name != "jaeger" {
				q := fmt.Sprintf(`{resource.proto.run="%s" && name="late.child"}`, runID)
				out[label+"/"+x.ep.name+"/late-search"] = tempoSearch(x.ep.query, q, "span-time", &[2]time.Time{t0.Add(-time.Hour), t0.Add(4 * time.Hour)})
			}
		}
	}
	snap("before-root")
	for _, x := range tps {
		emit(x.b, emitOpts{tid: tid2, sid: root2.SpanID(), name: "late.root", start: t0, end: t0.Add(3 * time.Hour)})
		_ = x.tp.ForceFlush(context.Background())
	}
	time.Sleep(25 * time.Second)
	snap("after-root")
	b, _ := json.MarshalIndent(out, "", " ")
	_ = os.WriteFile("backend/dup_late.json", b, 0o644)
}
