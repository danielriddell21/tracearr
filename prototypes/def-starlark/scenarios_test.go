package defstarlark

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/danielriddell21/tracearr/prototypes/def-starlark/corr"
	"github.com/danielriddell21/tracearr/prototypes/def-starlark/defstar"
	"github.com/danielriddell21/tracearr/prototypes/fixtures"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/resource"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

var route = map[string]string{"overseerr": "media", "radarr": "media", "sonarr": "media", "sabnzbd": "media", "nzbget": "media", "github": "github"}

func newEngine(t testing.TB, dir string, exp *tracetest.InMemoryExporter) *corr.Engine {
	e, err := corr.New(dir, "corr/models", route, exp, resource.Empty())
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// run replays a scenario: definitions -> events -> Starlark correlator -> spans.
func run(t testing.TB, name string) (*fixtures.Scenario, tracetest.SpanStubs) {
	sc, err := fixtures.Load(name)
	if err != nil {
		t.Fatal(err)
	}
	d := newDefs(t)
	exp := tracetest.NewInMemoryExporter()
	dir := t.TempDir()
	e := newEngine(t, dir, exp)
	for _, fe := range sc.Events {
		if fe.Kind == fixtures.KindControl {
			if fe.ID == "restart" { // real restart: new engine, same on-disk state
				e.Close()
				e = newEngine(t, dir, exp)
			}
			continue
		}
		evs, err := d.Decode(fe)
		if err != nil && !errors.Is(err, defstar.ErrRejected) {
			t.Fatalf("%s: decode: %v", fe.ID, err)
		}
		if err != nil {
			t.Fatalf("%s: unexpectedly rejected: %v", fe.ID, err)
		}
		for _, ev := range evs {
			if err := e.Process(ev); err != nil {
				t.Fatalf("%s: process: %v", fe.ID, err)
			}
		}
	}
	e.Close()
	return sc, exp.GetSpans()
}

func ts(sc *fixtures.Scenario, id string) time.Time { return sc.Event(id).At.UTC() }

func str(v any) string {
	if f, ok := v.(float64); ok && f == float64(int64(f)) {
		return fmt.Sprint(int64(f))
	}
	return fmt.Sprint(v)
}

func TestScenarios(t *testing.T) {
	for _, name := range arrScenarios {
		t.Run(name, func(t *testing.T) { checkScenario(t, name) })
	}
}

func checkScenario(t *testing.T, name string) {
	sc, spans := run(t, name)
	exp := sc.Expected
	used := map[int]bool{}
	assigned := map[string]int{} // "T1.grab" -> span index
	var optional int
	for _, tr := range exp["traces"].([]any) {
		trm := tr.(map[string]any)
		tid := trm["id"].(string)
		var traceID string
		for _, sp := range trm["spans"].([]any) {
			s := sp.(map[string]any)
			sid := s["id"].(string)
			idx := -1
			for i, a := range spans {
				if used[i] || a.Name != s["name"] || !a.StartTime.Equal(ts(sc, s["start_event"].(string))) || !a.EndTime.Equal(ts(sc, s["end_event"].(string))) {
					continue
				}
				if traceID != "" && a.SpanContext.TraceID().String() != traceID {
					continue
				}
				idx = i
				break
			}
			if idx < 0 {
				if s["optional"] == true {
					optional++
					continue
				}
				t.Errorf("%s.%s: no span named %q from %v to %v", tid, sid, s["name"], s["start_event"], s["end_event"])
				continue
			}
			used[idx] = true
			assigned[tid+"."+sid] = idx
			a := spans[idx]
			if traceID == "" {
				traceID = a.SpanContext.TraceID().String()
			}
			if k, ok := s["kind"].(string); ok && !strings.EqualFold(a.SpanKind.String(), k) {
				t.Errorf("%s.%s: kind %s want %s", tid, sid, a.SpanKind, k)
			}
			got := map[string]string{}
			for _, kv := range a.Attributes {
				got[string(kv.Key)] = attrStr(kv.Value)
			}
			for k, v := range asMap(s["attrs"]) {
				if got[k] != str(v) {
					t.Errorf("%s.%s: attr %s=%q want %v", tid, sid, k, got[k], v)
				}
			}
			for _, k := range asList(s["attr_keys"]) {
				if _, ok := got[k.(string)]; !ok {
					t.Errorf("%s.%s: missing attr %v", tid, sid, k)
				}
			}
			want := "UNSET"
			if st, ok := s["status"].(string); ok {
				want = st
			}
			gotSt := map[codes.Code]string{codes.Ok: "OK", codes.Error: "ERROR", codes.Unset: "UNSET"}[a.Status.Code]
			if gotSt != want {
				t.Errorf("%s.%s: status %s want %s", tid, sid, gotSt, want)
			}
			if et, ok := s["error_type"].(string); ok && got["error.type"] != et {
				t.Errorf("%s.%s: error.type %q want %q", tid, sid, got["error.type"], et)
			}
			evs := asList(s["events"])
			if len(a.Events) != len(evs) {
				t.Errorf("%s.%s: %d span events, want %d", tid, sid, len(a.Events), len(evs))
			} else {
				for i, e := range evs {
					em := e.(map[string]any)
					if a.Events[i].Name != em["name"] || !a.Events[i].Time.Equal(ts(sc, em["at_event"].(string))) {
						t.Errorf("%s.%s: event %d = %s@%v want %v@%v", tid, sid, i, a.Events[i].Name, a.Events[i].Time, em["name"], em["at_event"])
					}
				}
			}
		}
	}
	// parents, after all spans are assigned
	for _, tr := range exp["traces"].([]any) {
		trm := tr.(map[string]any)
		tid := trm["id"].(string)
		for _, sp := range trm["spans"].([]any) {
			s := sp.(map[string]any)
			idx, ok := assigned[tid+"."+s["id"].(string)]
			if !ok {
				continue
			}
			a := spans[idx]
			if s["parent"] == nil {
				if a.Parent.IsValid() {
					t.Errorf("%s.%s: want root, has parent", tid, s["id"])
				}
				continue
			}
			okp := false
			for _, p := range append([]any{s["parent"]}, asList(s["parent_alternatives"])...) {
				if pi, ok := assigned[tid+"."+p.(string)]; ok && spans[pi].SpanContext.SpanID() == a.Parent.SpanID() && spans[pi].SpanContext.TraceID() == a.SpanContext.TraceID() {
					okp = true
				}
			}
			if !okp {
				t.Errorf("%s.%s: wrong parent", tid, s["id"])
			}
		}
	}
	// no unexpected extra spans (duplicates, tests, orphans)
	if len(used)+optional < len(spans) || len(used) > len(spans) {
		t.Errorf("span count: %d exported, %d matched", len(spans), len(used))
	}
	// links
	nl := 0
	for _, s := range spans {
		nl += len(s.Links)
	}
	links := asList(exp["links"])
	if nl != len(links) {
		t.Errorf("links: %d exported, %d expected", nl, len(links))
	}
	for _, l := range links {
		lm := l.(map[string]any)
		from, to := assigned[lm["from"].(string)], assigned[lm["to"].(string)]
		found := false
		for _, ln := range spans[from].Links {
			if ln.SpanContext.SpanID() == spans[to].SpanContext.SpanID() && ln.SpanContext.SpanID().IsValid() {
				found = true
				for k, v := range asMap(lm["attrs"]) {
					if !hasAttr(ln.Attributes, k, str(v)) {
						t.Errorf("link %v: attr %s", lm["from"], k)
					}
				}
			}
		}
		if !found {
			t.Errorf("link %v -> %v missing or points at a different span id", lm["from"], lm["to"])
		}
	}
	// secrets must never leak
	for _, s := range spans {
		for _, kv := range s.Attributes {
			for _, sec := range Secrets {
				if strings.Contains(attrStr(kv.Value), sec) {
					t.Errorf("secret leaked in %s", kv.Key)
				}
			}
		}
	}
}

func hasAttr(kvs []attribute.KeyValue, k, v string) bool {
	for _, kv := range kvs {
		if string(kv.Key) == k && attrStr(kv.Value) == v {
			return true
		}
	}
	return false
}
func attrStr(v attribute.Value) string { return fmt.Sprint(v.AsInterface()) }
func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}
func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

func newExp() *tracetest.InMemoryExporter { return tracetest.NewInMemoryExporter() }
