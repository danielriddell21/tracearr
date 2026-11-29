package longspan

import (
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	fx "github.com/danielriddell21/tracearr/prototypes/fixtures"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

// logical is a span reassembled from whatever physical shape a strategy chose.
type logical struct {
	role, name, parent string
	start, end         time.Time
	status             codes.Code
	errType            string
	attrs              map[string]string
	events             []evt
}

func attrMap(kvs []attribute.KeyValue) map[string]string {
	m := map[string]string{}
	for _, kv := range kvs {
		m[string(kv.Key)] = kv.Value.Emit()
	}
	return m
}

func eventsOf(s tracetest.SpanStub) []evt {
	var out []evt
	for _, e := range s.Events {
		out = append(out, evt{e.Name, e.Time, e.Attributes})
	}
	return out
}

func errOf(s tracetest.SpanStub) string { return attrMap(s.Attributes)["error.type"] }

// reassemble maps the physical output of each strategy back onto logical
// spans and also checks strategy-specific physical invariants.
func reassemble(t *testing.T, strategy string, stubs tracetest.SpanStubs, logs []LogRecord) []*logical {
	t.Helper()
	byID := map[trace.SpanID]tracetest.SpanStub{}
	countByID := map[trace.SpanID]int{}
	for _, s := range stubs {
		countByID[s.SpanContext.SpanID()]++
		byID[s.SpanContext.SpanID()] = s // last write wins (upsert semantics)
	}
	roleOf := func(id trace.SpanID) string { return attrMap(byID[id].Attributes)[string(AttrLogical)] }
	var out []*logical
	mk := func(s tracetest.SpanStub) *logical {
		a := attrMap(s.Attributes)
		return &logical{role: a[string(AttrLogical)], name: s.Name, start: s.StartTime, end: s.EndTime,
			status: s.Status.Code, errType: errOf(s), attrs: a, events: eventsOf(s)}
	}
	switch strategy {
	case HoldOpen:
		var traceID trace.TraceID
		for i, s := range stubs {
			if i == 0 {
				traceID = s.SpanContext.TraceID()
			}
			if s.SpanContext.TraceID() != traceID {
				t.Errorf("hold-open: more than one trace")
			}
			l := mk(s)
			if s.Parent.IsValid() {
				l.parent = roleOf(s.Parent.SpanID())
			}
			out = append(out, l)
		}
		if last := stubs[len(stubs)-1]; last.Parent.IsValid() {
			t.Errorf("hold-open: expected the root to be exported LAST (that is the behaviour being studied)")
		}
	case Anchor, Upsert:
		var root *logical
		for id, n := range countByID {
			s := byID[id]
			role := attrMap(s.Attributes)[string(AttrSpanRole)]
			if strategy == Upsert && role == "root" && n != 2 {
				t.Errorf("upsert: root emitted %d times, want 2 (early + final)", n)
			} else if role != "root" && n != 1 {
				t.Errorf("%s: span %s emitted %d times", strategy, s.Name, n)
			}
		}
		if strategy == Anchor {
			if first := stubs[0]; attrMap(first.Attributes)[string(AttrSpanRole)] != "anchor" || first.StartTime != first.EndTime {
				t.Errorf("anchor: first exported span must be the zero-length anchor, got %s", first.Name)
			}
		} else if first := stubs[0]; attrMap(first.Attributes)[string(AttrSpanState)] != "in_progress" {
			t.Errorf("upsert: first exported span must be the in-progress root")
		}
		var markers []evt
		var summary *tracetest.SpanStub
		for _, s := range stubs {
			if strategy == Upsert && countByID[s.SpanContext.SpanID()] == 2 && attrMap(s.Attributes)[string(AttrSpanState)] == "in_progress" {
				continue
			}
			switch attrMap(s.Attributes)[string(AttrSpanRole)] {
			case "anchor", "root":
				root = mk(s)
				root.parent = ""
				out = append(out, root)
			case "marker":
				markers = append(markers, evt{s.Name, s.StartTime, nil})
			case "summary":
				ss := s
				summary = &ss
			default:
				l := mk(s)
				l.parent = roleOf(s.Parent.SpanID())
				out = append(out, l)
			}
		}
		if strategy == Anchor {
			if summary == nil || root == nil {
				t.Fatalf("anchor: missing summary or anchor")
			}
			if summary.Parent.SpanID() != SpanIDFor("test", attrWF(root), RootRole) {
				t.Errorf("anchor: summary not parented to anchor")
			}
			root.end, root.status, root.errType = summary.EndTime, summary.Status.Code, errOf(*summary)
			for k, v := range attrMap(summary.Attributes) {
				if _, ok := root.attrs[k]; !ok {
					root.attrs[k] = v
				}
			}
			root.events = markers
		}
	case Linked:
		var root *logical
		var summary *tracetest.SpanStub
		var markers []evt
		segIDs := map[trace.SpanID]bool{}
		for _, s := range stubs {
			switch attrMap(s.Attributes)[string(AttrSpanRole)] {
			case "anchor":
				root = mk(s)
				out = append(out, root)
			case "marker":
				markers = append(markers, evt{s.Name, s.StartTime, nil})
			case "summary":
				ss := s
				summary = &ss
			case "segment":
				if s.Parent.IsValid() || len(s.Links) != 1 {
					t.Errorf("linked: segment %s must be a trace root with one link", s.Name)
				}
				l := mk(s)
				l.parent = roleOf(s.Links[0].SpanContext.SpanID())
				out = append(out, l)
				segIDs[s.SpanContext.SpanID()] = true
			}
		}
		if summary == nil || root == nil {
			t.Fatalf("linked: missing summary/anchor")
		}
		// invariant: one query from the root trace ID reaches every span via links
		reach := 0
		for _, ln := range summary.Links {
			if segIDs[ln.SpanContext.SpanID()] {
				reach++
			}
		}
		if reach != len(segIDs) {
			t.Errorf("linked: summary links reach %d of %d segments", reach, len(segIDs))
		}
		root.end, root.status, root.errType, root.events = summary.EndTime, summary.Status.Code, errOf(*summary), markers
		for k, v := range attrMap(summary.Attributes) {
			if _, ok := root.attrs[k]; !ok {
				root.attrs[k] = v
			}
		}
	case EventsOnly:
		if len(stubs) != 1 {
			t.Fatalf("events-only: want exactly 1 span, got %d", len(stubs))
		}
		r := mk(stubs[0])
		out = append(out, r)
		open := map[string]*logical{}
		var rootEvents []evt
		for _, e := range r.events {
			a := attrMap(e.attrs)
			role := a[string(AttrLogical)]
			switch {
			case strings.HasSuffix(e.name, ".start"):
				l := &logical{role: role, name: strings.TrimSuffix(e.name, ".start"), parent: RootRole, start: e.at, attrs: a}
				open[role] = l
				out = append(out, l)
			case strings.HasSuffix(e.name, ".end"):
				l := open[role]
				l.end = e.at
				for k, v := range a {
					l.attrs[k] = v
				}
				l.errType = a["error.type"]
				l.status = map[string]codes.Code{"Ok": codes.Ok, "Error": codes.Error}[a["status"]]
			case role != "" && role != RootRole:
				open[role].events = append(open[role].events, e)
			default:
				rootEvents = append(rootEvents, e)
			}
		}
		r.events = rootEvents
		if len(logs) == 0 {
			t.Errorf("events-only: no log records")
		}
		for _, lr := range logs {
			if lr.TraceID != stubs[0].SpanContext.TraceID() || lr.SpanID != stubs[0].SpanContext.SpanID() {
				t.Errorf("events-only: log record not correlated to the root span")
			}
		}
	}
	return out
}

func attrWF(l *logical) string {
	return fmt.Sprintf("movie:%s:req:%s", l.attrs["media.tmdb_id"], l.attrs["media.request_id"])
}

func runScenario(t *testing.T, name, strategy string) {
	sc, err := fx.Load(name)
	if err != nil {
		t.Fatal(err)
	}
	exp := tracetest.NewInMemoryExporter()
	tp := NewProvider("proto-longspan-"+strategy, nil, exp)
	var logs []LogRecord
	cfg := Config{Strategy: strategy, Salt: "test", Logs: func(r LogRecord) { logs = append(logs, r) }}
	if err := Replay(sc.Events, cfg, tp, 5*time.Minute, nil); err != nil {
		t.Fatal(err)
	}
	stubs := exp.GetSpans()
	if len(stubs) == 0 {
		t.Fatal("no spans")
	}
	got := reassemble(t, strategy, stubs, logs)
	at := func(id string) time.Time { return sc.Event(id).At }

	trs := sc.Expected["traces"].([]any)
	if len(trs) != 1 {
		t.Fatalf("only single-trace fixtures supported")
	}
	want := trs[0].(map[string]any)["spans"].([]any)
	matched := map[*logical]bool{}
	required := 0
	for _, wv := range want {
		w := wv.(map[string]any)
		opt, _ := w["optional"].(bool)
		if !opt {
			required++
		}
		var l *logical
		for _, g := range got {
			if g.name == w["name"] && g.start.Equal(at(w["start_event"].(string))) && !matched[g] {
				l = g
				break
			}
		}
		if l == nil {
			if !opt {
				t.Errorf("missing span %s (%s)", w["id"], w["name"])
			}
			continue
		}
		matched[l] = true
		if !l.end.Equal(at(w["end_event"].(string))) {
			t.Errorf("%s: end %v want %v", w["id"], l.end, at(w["end_event"].(string)))
		}
		wantSt := map[string]codes.Code{"OK": codes.Ok, "ERROR": codes.Error, "UNSET": codes.Unset}[w["status"].(string)]
		if l.status != wantSt {
			t.Errorf("%s: status %v want %v", w["id"], l.status, wantSt)
		}
		if et, ok := w["error_type"].(string); ok && l.errType != et {
			t.Errorf("%s: error.type %q want %q", w["id"], l.errType, et)
		}
		wantParent := ""
		if p, ok := w["parent"].(string); ok {
			wantParent = p
		}
		okParent := l.parent == wantParent || (wantParent == "request" && l.parent == RootRole)
		if alts, ok := w["parent_alternatives"].([]any); ok && !okParent {
			for _, a := range alts {
				okParent = okParent || strings.HasPrefix(l.parent, strings.Split(a.(string), "-")[0])
			}
		}
		if !okParent {
			t.Errorf("%s: parent %q want %q", w["id"], l.parent, wantParent)
		}
		if am, ok := w["attrs"].(map[string]any); ok {
			for k, v := range am {
				if l.attrs[k] != fmt.Sprint(v) {
					t.Errorf("%s: attr %s=%q want %v", w["id"], k, l.attrs[k], v)
				}
			}
		}
		if ak, ok := w["attr_keys"].([]any); ok {
			for _, k := range ak {
				if _, ok := l.attrs[k.(string)]; !ok {
					t.Errorf("%s: missing attr %s", w["id"], k)
				}
			}
		}
		if evs, ok := w["events"].([]any); ok {
			for _, ev := range evs {
				e := ev.(map[string]any)
				found := false
				for _, ge := range l.events {
					if ge.name == e["name"] && ge.at.Equal(at(e["at_event"].(string))) {
						found = true
					}
				}
				if !found {
					t.Errorf("%s: missing event %s", w["id"], e["name"])
				}
			}
		}
	}
	if len(matched) < required || len(got) != len(matched) {
		var names []string
		for _, g := range got {
			names = append(names, g.name+"@"+g.start.Format(time.RFC3339))
		}
		sort.Strings(names)
		t.Errorf("logical span count %d, matched %d, required %d: %v", len(got), len(matched), required, names)
	}
	// The SDK must have used fixture time, never wall time.
	for _, s := range stubs {
		if time.Since(s.StartTime) < 24*time.Hour {
			t.Errorf("span %s has a wall-clock timestamp", s.Name)
		}
	}
	t.Logf("%s/%s: %d physical spans, %d logical, %d log records", name, strategy, len(stubs), len(got), len(logs))
}

func TestFixtures(t *testing.T) {
	for _, sc := range []string{"arr-movie-happy", "arr-multi-day"} {
		for _, st := range AllStrategies {
			t.Run(sc+"/"+st, func(t *testing.T) { runScenario(t, sc, st) })
		}
	}
}

// Without the close grace, the queue-poll diagnostic in (f) arrives after
// grab-1 has ended and is lost (for hold-open: AddEvent on an ended span is a no-op).
func TestCloseGraceNeededForLatePoll(t *testing.T) {
	sc, _ := fx.Load("arr-multi-day")
	exp := tracetest.NewInMemoryExporter()
	tp := NewProvider("x", nil, exp)
	if err := Replay(sc.Events, Config{Strategy: Anchor, Salt: "test"}, tp, 0, nil); err != nil {
		t.Fatal(err)
	}
	for _, s := range exp.GetSpans() {
		for _, e := range s.Events {
			if e.Name == "queue.issue" {
				t.Fatalf("expected queue.issue to be lost without grace, found on %s", s.Name)
			}
		}
	}
}

func BenchmarkReplayF(b *testing.B) {
	sc, _ := fx.Load("arr-multi-day")
	for _, st := range AllStrategies {
		b.Run(st, func(b *testing.B) {
			tp := NewProvider("x", nil, tracetest.NewNoopExporter())
			for i := 0; i < b.N; i++ {
				_ = Replay(sc.Events, Config{Strategy: st, Salt: fmt.Sprint(i)}, tp, 5*time.Minute, nil)
			}
			b.ReportMetric(float64(b.Elapsed().Microseconds())/float64(b.N*len(sc.Events)), "µs/event")
		})
	}
}
