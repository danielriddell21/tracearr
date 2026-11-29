package longspan

import (
	"context"
	"fmt"
	"sort"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// Strategy names (the proposed `traces.long_span.strategy` values).
const (
	HoldOpen   = "hold-open"   // 1: today's behaviour, live spans, export on End
	Anchor     = "anchor"      // 2: zero-length root anchor emitted first, steps emit-on-end, summary child at the end
	Upsert     = "upsert"      // 3: root emitted early AND re-emitted at end with the same span ID
	Linked     = "linked"      // 4: one trace per step, linked to the anchor; summary links forward to every segment
	EventsOnly = "events-only" // 5: one root span; intermediate state as span events (+ OTLP log records)
)

var AllStrategies = []string{HoldOpen, Anchor, Upsert, Linked, EventsOnly}

// Physical-span role markers, so tests (and users' queries) can tell them apart.
const (
	AttrSpanRole  = attribute.Key("tracearr.span.role")  // anchor | summary | marker | segment | step | root
	AttrSpanState = attribute.Key("tracearr.span.state") // in_progress | final
	AttrLogical   = attribute.Key("tracearr.logical_role")
	AttrLinkType  = attribute.Key("tracearr.link.type")
)

// LogRecord is a minimal OTLP-ish log record carrying trace context (strategy 5).
type LogRecord struct {
	At      time.Time
	TraceID trace.TraceID
	SpanID  trace.SpanID
	Body    string
	Attrs   []attribute.KeyValue
}

type LogSink func(LogRecord)

type evt struct {
	name  string
	at    time.Time
	attrs []attribute.KeyValue
}

type lspan struct {
	op     Op // the Open op
	events []evt
	end    time.Time
	status codes.Code
	errT   string
	extra  []attribute.KeyValue
}

// Config is the strategy-selection surface (see RESULTS.md §8 for the YAML).
type Config struct {
	Strategy string
	Salt     string // installation salt for deterministic IDs
	Logs     LogSink
}

// New returns a Sink that emits with the given tracer. The tracer's provider
// must use ForcedIDGenerator for every strategy except hold-open.
func New(cfg Config, tr trace.Tracer) (Sink, error) {
	b := base{tr: tr, salt: cfg.Salt, spans: map[string]*lspan{}, roots: map[string]*lspan{}}
	switch cfg.Strategy {
	case HoldOpen:
		return &holdOpen{tr: tr, live: map[string]trace.Span{}}, nil
	case Anchor:
		return &anchorS{base: b}, nil
	case Upsert:
		return &upsertS{base: b}, nil
	case Linked:
		return &linkedS{base: b, segs: map[string][]trace.SpanContext{}}, nil
	case EventsOnly:
		return &eventsS{base: b, logs: cfg.Logs}, nil
	}
	return nil, fmt.Errorf("unknown long-span strategy %q", cfg.Strategy)
}

// ---------------------------------------------------------------- 1 hold-open

type holdOpen struct {
	tr   trace.Tracer
	live map[string]trace.Span
	ctx  map[string]context.Context
}

func (h *holdOpen) Handle(op Op) {
	if h.ctx == nil {
		h.ctx = map[string]context.Context{}
	}
	k := op.Workflow + "/" + op.Role
	switch op.Kind {
	case OpOpen:
		ctx := context.Background()
		if op.Parent != "" {
			ctx = h.ctx[op.Workflow+"/"+op.Parent]
		}
		c, sp := h.tr.Start(ctx, op.Name, trace.WithTimestamp(op.At), trace.WithSpanKind(op.SpanKind),
			trace.WithAttributes(op.Attrs...), trace.WithAttributes(AttrLogical.String(op.Role)))
		h.live[k], h.ctx[k] = sp, c
	case OpEvent:
		if sp := h.live[k]; sp != nil {
			sp.AddEvent(op.Name, trace.WithTimestamp(op.At), trace.WithAttributes(op.Attrs...))
		}
	case OpClose:
		if sp := h.live[k]; sp != nil {
			sp.SetAttributes(op.Attrs...)
			setStatus(sp, op.Status, op.ErrType)
			sp.End(trace.WithTimestamp(op.At))
			delete(h.live, k)
		}
	}
}

func (h *holdOpen) Flush() {}

// ---------------------------------------------------------------- shared

type base struct {
	tr    trace.Tracer
	salt  string
	spans map[string]*lspan // open, non-root logical spans
	roots map[string]*lspan // open roots by workflow
}

func setStatus(sp trace.Span, st codes.Code, errT string) {
	if st == codes.Error {
		sp.SetAttributes(attribute.String("error.type", errT))
		sp.SetStatus(codes.Error, errT)
	} else if st == codes.Ok {
		sp.SetStatus(codes.Ok, "")
	}
}

// buffer records Open/Event/Close in memory; returns (span, closedNow).
func (b *base) buffer(op Op) (*lspan, bool) {
	k := op.Workflow + "/" + op.Role
	switch op.Kind {
	case OpOpen:
		l := &lspan{op: op}
		if op.Role == RootRole {
			b.roots[op.Workflow] = l
		} else {
			b.spans[k] = l
		}
		return l, false
	case OpEvent:
		l := b.spans[k]
		if op.Role == RootRole {
			l = b.roots[op.Workflow]
		}
		if l != nil {
			l.events = append(l.events, evt{op.Name, op.At, op.Attrs})
		}
		return l, false
	case OpClose:
		l := b.spans[k]
		if op.Role == RootRole {
			l = b.roots[op.Workflow]
			delete(b.roots, op.Workflow)
		} else {
			delete(b.spans, k)
		}
		if l != nil {
			l.end, l.status, l.errT, l.extra = op.At, op.Status, op.ErrType, op.Attrs
		}
		return l, true
	}
	return nil, false
}

type emitOpts struct {
	parent  trace.SpanContext // invalid => new root
	tid     trace.TraceID
	sid     trace.SpanID
	name    string
	kind    trace.SpanKind
	start   time.Time
	end     time.Time
	attrs   []attribute.KeyValue
	events  []evt
	status  codes.Code
	errT    string
	links   []trace.Link
}

func (b *base) emit(o emitOpts) trace.SpanContext {
	ctx := WithIDs(context.Background(), o.tid, o.sid)
	opts := []trace.SpanStartOption{trace.WithTimestamp(o.start), trace.WithSpanKind(o.kind),
		trace.WithAttributes(o.attrs...), trace.WithLinks(o.links...)}
	if o.parent.IsValid() {
		ctx = trace.ContextWithRemoteSpanContext(ctx, o.parent)
	} else {
		opts = append(opts, trace.WithNewRoot())
	}
	_, sp := b.tr.Start(ctx, o.name, opts...)
	for _, e := range o.events {
		sp.AddEvent(e.name, trace.WithTimestamp(e.at), trace.WithAttributes(e.attrs...))
	}
	setStatus(sp, o.status, o.errT)
	sp.End(trace.WithTimestamp(o.end))
	return sp.SpanContext()
}

func (b *base) rootSC(wf string) trace.SpanContext {
	return trace.NewSpanContext(trace.SpanContextConfig{TraceID: TraceIDFor(b.salt, wf, "root"),
		SpanID: SpanIDFor(b.salt, wf, RootRole), TraceFlags: trace.FlagsSampled, Remote: true})
}

func (b *base) step(l *lspan, parent trace.SpanContext, tid trace.TraceID, links []trace.Link, role string) trace.SpanContext {
	attrs := append(append([]attribute.KeyValue{}, l.op.Attrs...), l.extra...)
	attrs = append(attrs, AttrSpanRole.String(role), AttrLogical.String(l.op.Role))
	return b.emit(emitOpts{parent: parent, tid: tid, sid: SpanIDFor(b.salt, l.op.Workflow, l.op.Role),
		name: l.op.Name, kind: l.op.SpanKind, start: l.op.At, end: l.end, attrs: attrs, events: l.events,
		status: l.status, errT: l.errT, links: links})
}

func (b *base) Flush() {}

// ---------------------------------------------------------------- 2 anchor

type anchorS struct{ base }

func (a *anchorS) anchor(op Op) {
	sc := a.rootSC(op.Workflow)
	a.emit(emitOpts{tid: sc.TraceID(), sid: sc.SpanID(), name: op.Name, kind: op.SpanKind, start: op.At, end: op.At,
		attrs: append(append([]attribute.KeyValue{}, op.Attrs...), AttrSpanRole.String("anchor"), AttrLogical.String(RootRole))})
}

func (b *base) marker(wf string, parent trace.SpanContext, op Op) {
	b.emit(emitOpts{parent: parent, tid: parent.TraceID(),
		sid:  SpanIDFor(b.salt, wf, "marker:"+op.Name+":"+op.At.Format(time.RFC3339Nano)),
		name: op.Name, kind: trace.SpanKindInternal, start: op.At, end: op.At,
		attrs: append(append([]attribute.KeyValue{}, op.Attrs...), AttrSpanRole.String("marker"), AttrLogical.String(op.Role))})
}

func (b *base) summary(l *lspan, links []trace.Link) {
	sc := b.rootSC(l.op.Workflow)
	attrs := append(append([]attribute.KeyValue{}, l.op.Attrs...), l.extra...)
	attrs = append(attrs, AttrSpanRole.String("summary"), AttrLogical.String(RootRole),
		attribute.Int64("tracearr.workflow.duration_ms", l.end.Sub(l.op.At).Milliseconds()))
	b.emit(emitOpts{parent: sc, tid: sc.TraceID(), sid: SpanIDFor(b.salt, l.op.Workflow, "summary"),
		name: l.op.Name + ".complete", kind: trace.SpanKindInternal, start: l.op.At, end: l.end,
		attrs: attrs, status: l.status, errT: l.errT, links: links})
}

func (a *anchorS) Handle(op Op) {
	l, closed := a.buffer(op)
	switch {
	case op.Role == RootRole && op.Kind == OpOpen:
		a.anchor(op)
	case op.Role == RootRole && op.Kind == OpEvent:
		a.marker(op.Workflow, a.rootSC(op.Workflow), op)
	case op.Role == RootRole && closed && l != nil:
		a.summary(l, nil)
	case closed && l != nil:
		sc := a.rootSC(op.Workflow)
		a.step(l, sc, sc.TraceID(), nil, "step")
	}
}

// ---------------------------------------------------------------- 3 upsert

type upsertS struct{ base }

func (u *upsertS) root(l *lspan, final bool) {
	sc := u.rootSC(l.op.Workflow)
	attrs := append([]attribute.KeyValue{}, l.op.Attrs...)
	o := emitOpts{tid: sc.TraceID(), sid: sc.SpanID(), name: l.op.Name, kind: l.op.SpanKind, start: l.op.At}
	if final {
		attrs = append(append(attrs, l.extra...), AttrSpanState.String("final"))
		o.end, o.events, o.status, o.errT = l.end, l.events, l.status, l.errT
	} else {
		attrs = append(attrs, AttrSpanState.String("in_progress"))
		o.end = l.op.At
	}
	o.attrs = append(attrs, AttrSpanRole.String("root"), AttrLogical.String(RootRole))
	u.emit(o)
}

func (u *upsertS) Handle(op Op) {
	l, closed := u.buffer(op)
	switch {
	case op.Role == RootRole && op.Kind == OpOpen:
		u.root(l, false)
	case op.Role == RootRole && closed && l != nil:
		u.root(l, true)
	case op.Role != RootRole && closed && l != nil:
		sc := u.rootSC(op.Workflow)
		u.step(l, sc, sc.TraceID(), nil, "step")
	}
}

// ---------------------------------------------------------------- 4 linked

type linkedS struct {
	base
	segs map[string][]trace.SpanContext
}

func (k *linkedS) Handle(op Op) {
	l, closed := k.buffer(op)
	switch {
	case op.Role == RootRole && op.Kind == OpOpen:
		(&anchorS{k.base}).anchor(op)
	case op.Role == RootRole && op.Kind == OpEvent:
		k.marker(op.Workflow, k.rootSC(op.Workflow), op)
	case op.Role == RootRole && closed && l != nil:
		var links []trace.Link
		for _, sc := range k.segs[op.Workflow] {
			links = append(links, trace.Link{SpanContext: sc, Attributes: []attribute.KeyValue{AttrLinkType.String("segment")}})
		}
		delete(k.segs, op.Workflow)
		k.summary(l, links)
	case closed && l != nil:
		root := k.rootSC(op.Workflow)
		link := trace.Link{SpanContext: root, Attributes: []attribute.KeyValue{AttrLinkType.String("workflow_root")}}
		sc := k.step(l, trace.SpanContext{}, TraceIDFor(k.salt, op.Workflow, op.Role), []trace.Link{link}, "segment")
		k.segs[op.Workflow] = append(k.segs[op.Workflow], sc)
	}
}

// ---------------------------------------------------------------- 5 events-only

type eventsS struct {
	base
	logs LogSink
}

func (e *eventsS) Handle(op Op) {
	sc := e.rootSC(op.Workflow)
	if e.logs != nil {
		body := op.Name
		if body == "" {
			body = "close " + op.Role
		}
		e.logs(LogRecord{At: op.At, TraceID: sc.TraceID(), SpanID: sc.SpanID(), Body: body,
			Attrs: append(append([]attribute.KeyValue{}, op.Attrs...), AttrLogical.String(op.Role),
				attribute.String("tracearr.op", [...]string{"open", "event", "close"}[op.Kind]))})
	}
	if op.Role != RootRole {
		// Child ops become span events on the root, buffered with the root.
		r := e.roots[op.Workflow]
		if r == nil {
			return
		}
		attrs := append(append([]attribute.KeyValue{}, op.Attrs...), AttrLogical.String(op.Role))
		switch op.Kind {
		case OpOpen:
			r.events = append(r.events, evt{op.Name + ".start", op.At, attrs})
			if e.spans[op.Workflow+"/"+op.Role] == nil {
				e.spans[op.Workflow+"/"+op.Role] = &lspan{op: op}
			}
		case OpEvent:
			r.events = append(r.events, evt{op.Name, op.At, attrs})
		case OpClose:
			name := op.Role
			if s := e.spans[op.Workflow+"/"+op.Role]; s != nil {
				name = s.op.Name
				delete(e.spans, op.Workflow+"/"+op.Role)
			}
			attrs = append(attrs, attribute.String("status", op.Status.String()))
			if op.ErrType != "" {
				attrs = append(attrs, attribute.String("error.type", op.ErrType))
			}
			r.events = append(r.events, evt{name + ".end", op.At, attrs})
		}
		return
	}
	l, closed := e.buffer(op)
	if closed && l != nil {
		sort.SliceStable(l.events, func(i, j int) bool { return l.events[i].at.Before(l.events[j].at) })
		attrs := append(append(append([]attribute.KeyValue{}, l.op.Attrs...), l.extra...), AttrSpanRole.String("root"), AttrLogical.String(RootRole))
		e.emit(emitOpts{tid: sc.TraceID(), sid: sc.SpanID(), name: l.op.Name, kind: l.op.SpanKind,
			start: l.op.At, end: l.end, attrs: attrs, events: l.events, status: l.status, errT: l.errT})
	}
}
