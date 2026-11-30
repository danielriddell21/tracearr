package export

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	collectorpb "go.opentelemetry.io/proto/otlp/collector/trace/v1"

	"github.com/danielriddell21/tracearr/prototypes/corr-a/engine"
)

// Raw builds OTLP protobuf directly (what a Collector receiver would hand to
// consumertrace as ptrace): IDs, parent, flags, timestamps are all plain fields.
type Raw struct {
	Service string
	URL     string // e.g. http://localhost:4318/v1/traces ; empty = just build
	Spans   []*tracepb.Span
}

func hb(s string) []byte { b, _ := hex.DecodeString(s); return b }

func kv(m map[string]any) []*commonpb.KeyValue {
	var out []*commonpb.KeyValue
	for k, v := range m {
		a := &commonpb.AnyValue{}
		switch x := v.(type) {
		case string:
			a.Value = &commonpb.AnyValue_StringValue{StringValue: x}
		case int64:
			a.Value = &commonpb.AnyValue_IntValue{IntValue: x}
		case bool:
			a.Value = &commonpb.AnyValue_BoolValue{BoolValue: x}
		case float64:
			a.Value = &commonpb.AnyValue_DoubleValue{DoubleValue: x}
		case []string:
			arr := &commonpb.ArrayValue{}
			for _, s := range x {
				arr.Values = append(arr.Values, &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: s}})
			}
			a.Value = &commonpb.AnyValue_ArrayValue{ArrayValue: arr}
		default:
			continue
		}
		out = append(out, &commonpb.KeyValue{Key: k, Value: a})
	}
	return out
}

func (r *Raw) Emit(s engine.SpanRec) error {
	sp := &tracepb.Span{
		TraceId: hb(s.TraceID), SpanId: hb(s.SpanID), Name: s.Name,
		Kind:              map[string]tracepb.Span_SpanKind{"SERVER": 2, "CLIENT": 3, "INTERNAL": 1}[s.Kind],
		StartTimeUnixNano: uint64(s.Start.UnixNano()), EndTimeUnixNano: uint64(s.End.UnixNano()),
		Attributes: kv(s.Attrs),
	}
	if s.ParentID != "" {
		sp.ParentSpanId = hb(s.ParentID)
	}
	switch s.Status {
	case "OK":
		sp.Status = &tracepb.Status{Code: tracepb.Status_STATUS_CODE_OK}
	case "ERROR":
		sp.Status = &tracepb.Status{Code: tracepb.Status_STATUS_CODE_ERROR, Message: s.ErrorType}
		sp.Attributes = append(sp.Attributes, kv(map[string]any{"error.type": s.ErrorType})...)
	}
	for _, e := range s.Events {
		sp.Events = append(sp.Events, &tracepb.Span_Event{Name: e.Name, TimeUnixNano: uint64(e.Time.UnixNano()), Attributes: kv(e.Attrs)})
	}
	for _, l := range s.Links {
		sp.Links = append(sp.Links, &tracepb.Span_Link{TraceId: hb(l.TraceID), SpanId: hb(l.SpanID), Attributes: kv(l.Attrs)})
	}
	r.Spans = append(r.Spans, sp)
	return nil
}

func (r *Raw) Request() *collectorpb.ExportTraceServiceRequest {
	return &collectorpb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{{
		Resource:   &resourcepb.Resource{Attributes: kv(map[string]any{"service.name": r.Service})},
		ScopeSpans: []*tracepb.ScopeSpans{{Scope: &commonpb.InstrumentationScope{Name: "tracearr/corr-a-raw"}, Spans: r.Spans}},
	}}}
}

// Send POSTs the buffered spans as OTLP/HTTP protobuf.
func (r *Raw) Send() error {
	b, err := proto.Marshal(r.Request())
	if err != nil {
		return err
	}
	resp, err := http.Post(r.URL, "application/x-protobuf", bytes.NewReader(b))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("otlp http %d: %s", resp.StatusCode, body)
	}
	return nil
}
