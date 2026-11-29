package longspan

import (
	"context"
	"time"

	fx "github.com/danielriddell21/tracearr/prototypes/fixtures"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// NewProvider builds a TracerProvider with ForcedIDGenerator and one
// *synchronous* span processor per exporter, so a span reaches the backend at
// the moment the strategy emits it (that timing is what is being measured).
func NewProvider(service string, extra []attribute.KeyValue, exps ...sdktrace.SpanExporter) *sdktrace.TracerProvider {
	attrs := append([]attribute.KeyValue{attribute.String("service.name", service)}, extra...)
	opts := []sdktrace.TracerProviderOption{
		sdktrace.WithIDGenerator(ForcedIDGenerator{}),
		sdktrace.WithResource(resource.NewSchemaless(attrs...)),
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
	}
	for _, e := range exps {
		opts = append(opts, sdktrace.WithSpanProcessor(sdktrace.NewSimpleSpanProcessor(e)))
	}
	return sdktrace.NewTracerProvider(opts...)
}

// Shift returns a copy of the events with every `at` moved by d (used to put
// fixture timestamps hours/days before "now" for backend runs).
func Shift(evs []fx.FixtureEvent, d time.Duration) []fx.FixtureEvent {
	out := make([]fx.FixtureEvent, len(evs))
	for i, e := range evs {
		e.At = e.At.Add(d)
		out[i] = e
	}
	return out
}

// Replay feeds events through a correlator into the strategy. between, if
// non-nil, is called after each event (backend runs sleep there so spans
// reach the backend in separate waves, like days-apart emission would).
func Replay(evs []fx.FixtureEvent, cfg Config, tp *sdktrace.TracerProvider, grace time.Duration, between func(i int)) error {
	sink, err := New(cfg, tp.Tracer("tracearr/proto-longspan"))
	if err != nil {
		return err
	}
	c := NewCorrelator(sink, grace)
	for i, ev := range evs {
		if err := c.Feed(ev); err != nil {
			return err
		}
		if between != nil {
			between(i)
		}
	}
	c.Done()
	return tp.ForceFlush(context.Background())
}
