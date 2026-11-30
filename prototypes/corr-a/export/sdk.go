// Package export turns engine.SpanRec into OTLP, two ways:
//   - SDK: the Go SDK with a context-driven IDGenerator so the SDK emits OUR trace/span IDs;
//   - Raw: hand-built OTLP protobuf (the pdata-equivalent path) POSTed to /v1/traces.
package export

import (
	"context"
	"encoding/hex"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"github.com/danielriddell21/tracearr/prototypes/corr-a/engine"
)

type idsKey struct{}
type ids struct {
	t trace.TraceID
	s trace.SpanID
}

// ctxIDGen makes the SDK use IDs carried in the Start context. This is the
// whole trick that lets the SDK replay a span with a pre-allocated identity.
type ctxIDGen struct{ fallback sdktrace.IDGenerator }

func (g ctxIDGen) NewIDs(ctx context.Context) (trace.TraceID, trace.SpanID) {
	if v, ok := ctx.Value(idsKey{}).(ids); ok {
		return v.t, v.s
	}
	return g.fallback.NewIDs(ctx)
}
func (g ctxIDGen) NewSpanID(ctx context.Context, t trace.TraceID) trace.SpanID {
	if v, ok := ctx.Value(idsKey{}).(ids); ok {
		return v.s
	}
	return g.fallback.NewSpanID(ctx, t)
}

type randGen struct{}

func (randGen) NewIDs(ctx context.Context) (trace.TraceID, trace.SpanID) {
	t, _ := trace.TraceIDFromHex("00000000000000000000000000000001")
	return t, trace.SpanID{1}
}
func (randGen) NewSpanID(context.Context, trace.TraceID) trace.SpanID { return trace.SpanID{1} }

// SDK emits through an sdktrace.TracerProvider.
type SDK struct {
	TP *sdktrace.TracerProvider
	tr trace.Tracer
}

// NewSDK: exp is any SpanExporter; sync=true uses a SimpleSpanProcessor (tests).
func NewSDK(service string, sync bool, exps ...sdktrace.SpanExporter) *SDK {
	opts := []sdktrace.TracerProviderOption{
		sdktrace.WithIDGenerator(ctxIDGen{randGen{}}),
		sdktrace.WithResource(resource.NewSchemaless(attribute.String("service.name", service))),
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
	}
	for _, e := range exps {
		if sync {
			opts = append(opts, sdktrace.WithSpanProcessor(sdktrace.NewSimpleSpanProcessor(e)))
		} else {
			opts = append(opts, sdktrace.WithBatcher(e))
		}
	}
	tp := sdktrace.NewTracerProvider(opts...)
	return &SDK{TP: tp, tr: tp.Tracer("tracearr/corr-a")}
}

func (s *SDK) Shutdown(ctx context.Context) error { return s.TP.Shutdown(ctx) }

func kind(k string) trace.SpanKind {
	switch k {
	case "SERVER":
		return trace.SpanKindServer
	case "CLIENT":
		return trace.SpanKindClient
	case "PRODUCER":
		return trace.SpanKindProducer
	case "CONSUMER":
		return trace.SpanKindConsumer
	}
	return trace.SpanKindInternal
}

func Attrs(m map[string]any) []attribute.KeyValue {
	var out []attribute.KeyValue
	for k, v := range m {
		switch x := v.(type) {
		case string:
			out = append(out, attribute.String(k, x))
		case int64:
			out = append(out, attribute.Int64(k, x))
		case int:
			out = append(out, attribute.Int(k, x))
		case float64:
			out = append(out, attribute.Float64(k, x))
		case bool:
			out = append(out, attribute.Bool(k, x))
		case []string:
			out = append(out, attribute.StringSlice(k, x))
		}
	}
	return out
}

func (s *SDK) Emit(r engine.SpanRec) error {
	tid, err := trace.TraceIDFromHex(r.TraceID)
	if err != nil {
		return err
	}
	sid, err := trace.SpanIDFromHex(r.SpanID)
	if err != nil {
		return err
	}
	ctx := context.WithValue(context.Background(), idsKey{}, ids{tid, sid})
	if r.ParentID != "" {
		pid, _ := trace.SpanIDFromHex(r.ParentID)
		// The SDK can only parent through a SpanContext; it is marked remote. Cosmetic: see RESULTS.
		ctx = trace.ContextWithSpanContext(ctx, trace.NewSpanContext(trace.SpanContextConfig{
			TraceID: tid, SpanID: pid, TraceFlags: trace.FlagsSampled, Remote: true}))
	}
	var links []trace.Link
	for _, l := range r.Links {
		lt, _ := trace.TraceIDFromHex(l.TraceID)
		ls, _ := trace.SpanIDFromHex(l.SpanID)
		links = append(links, trace.Link{
			SpanContext: trace.NewSpanContext(trace.SpanContextConfig{TraceID: lt, SpanID: ls, TraceFlags: trace.FlagsSampled}),
			Attributes:  Attrs(l.Attrs)})
	}
	_, sp := s.tr.Start(ctx, r.Name, trace.WithTimestamp(r.Start), trace.WithSpanKind(kind(r.Kind)),
		trace.WithAttributes(Attrs(r.Attrs)...), trace.WithLinks(links...))
	if got := sp.SpanContext(); got.TraceID() != tid || got.SpanID() != sid {
		return fmt.Errorf("SDK did not keep IDs: want %s/%s got %s/%s", r.TraceID, r.SpanID, got.TraceID(), got.SpanID())
	}
	for _, e := range r.Events {
		sp.AddEvent(e.Name, trace.WithTimestamp(e.Time), trace.WithAttributes(Attrs(e.Attrs)...))
	}
	switch r.Status {
	case "OK":
		sp.SetStatus(codes.Ok, "")
	case "ERROR":
		sp.SetStatus(codes.Error, r.ErrorType)
		sp.SetAttributes(attribute.String("error.type", r.ErrorType))
	}
	sp.End(trace.WithTimestamp(r.End))
	return nil
}

var _ = hex.EncodeToString
var _ = time.Now
