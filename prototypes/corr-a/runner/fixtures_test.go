package runner

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	oteltrace "go.opentelemetry.io/otel/trace"

	"github.com/danielriddell21/tracearr/prototypes/corr-a/contract"
	"github.com/danielriddell21/tracearr/prototypes/corr-a/engine"
	"github.com/danielriddell21/tracearr/prototypes/corr-a/export"
	"github.com/danielriddell21/tracearr/prototypes/fixtures"
)

// ---- expected.json schema (subset we assert) ----
type expSpan struct {
	ID, Name, Kind, Parent string
	ParentAlt              []string `json:"parent_alternatives"`
	StartEvent             string   `json:"start_event"`
	EndEvent               string   `json:"end_event"`
	Status                 string
	ErrorType              string `json:"error_type"`
	Attrs                  map[string]any
	AttrKeys               []string `json:"attr_keys"`
	Events                 []struct {
		Name    string
		AtEvent string `json:"at_event"`
		Attrs   map[string]any
	}
	Optional bool
}
type expLink struct {
	From, To string
	Attrs    map[string]any
}
type expected struct {
	Traces []struct {
		ID    string
		Spans []expSpan
	}
	Links         []expLink
	DroppedEvents []string `json:"dropped_events"`
	ControlEvents []string `json:"control_events"`
}

func load(t *testing.T, name string) (*fixtures.Scenario, *expected) {
	sc, err := fixtures.Load(name)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(sc.Expected)
	var ex expected
	if err := json.Unmarshal(b, &ex); err != nil {
		t.Fatal(err)
	}
	return sc, &ex
}

func def(t *testing.T) *engine.Def {
	d, err := engine.LoadDef(Workflows("..")...)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

type run struct {
	exp *tracetest.InMemoryExporter
	out *Outcome
}

func replay(t *testing.T, name string, o Opts) (*fixtures.Scenario, *expected, *run) {
	sc, ex := load(t, name)
	mem := tracetest.NewInMemoryExporter()
	out, err := Run(sc, def(t), filepath.Join(t.TempDir(), "state.gob"), func() engine.Sink {
		return export.NewSDK("proto-corr-a", true, mem)
	}, o)
	if err != nil {
		t.Fatal(err)
	}
	return sc, ex, &run{mem, out}
}

func s(v any) string {
	if f, ok := v.(float64); ok && f == float64(int64(f)) {
		return fmt.Sprint(int64(f))
	}
	return fmt.Sprint(v)
}

// check asserts the exported spans against expected.json: span set (name + start + end from the
// events' `at`), kind, status, error type, attrs, attr_keys, span events, parent, links, trace
// grouping, dropped events and control events.
func check(t *testing.T, sc *fixtures.Scenario, ex *expected, r *run) {
	at := func(id string) time.Time { return sc.Event(id).At }
	actual := r.exp.GetSpans()
	used := map[int]bool{}
	matched := map[string]int{} // "T1.request" -> index
	traceOf := map[string]string{}
	for _, tr := range ex.Traces {
		for _, es := range tr.Spans {
			idx := -1
			for i, a := range actual {
				if used[i] || a.Name != es.Name || !a.StartTime.Equal(at(es.StartEvent)) || !a.EndTime.Equal(at(es.EndEvent)) {
					continue
				}
				if want := es.Parent; (want == "") != !a.Parent.IsValid() {
					continue
				}
				// disambiguate same name+times by required attrs
				ok := true
				for k, v := range es.Attrs {
					if !hasAttr(a.Attributes, k, s(v)) {
						ok = false
					}
				}
				if ok {
					idx = i
					break
				}
			}
			if idx < 0 {
				if es.Optional {
					continue
				}
				t.Errorf("%s.%s: no span %q %s->%s (start %s end %s)", tr.ID, es.ID, es.Name, es.StartEvent, es.EndEvent, at(es.StartEvent), at(es.EndEvent))
				continue
			}
			used[idx] = true
			key := tr.ID + "." + es.ID
			matched[key] = idx
			a := actual[idx]
			if prev, ok := traceOf[tr.ID]; ok && prev != a.SpanContext.TraceID().String() {
				t.Errorf("%s: spans of one expected trace are split across trace IDs", key)
			}
			traceOf[tr.ID] = a.SpanContext.TraceID().String()
			if es.Kind != "" && strings.ToUpper(a.SpanKind.String()) != es.Kind {
				t.Errorf("%s kind %s want %s", key, a.SpanKind, es.Kind)
			}
			st := map[string]string{"Ok": "OK", "Error": "ERROR", "Unset": "UNSET"}[a.Status.Code.String()]
			if es.Status != "" && st != es.Status {
				t.Errorf("%s status %s want %s", key, st, es.Status)
			}
			if es.ErrorType != "" && !hasAttr(a.Attributes, "error.type", es.ErrorType) {
				t.Errorf("%s error.type != %s", key, es.ErrorType)
			}
			for k, v := range es.Attrs {
				if !hasAttr(a.Attributes, k, s(v)) {
					t.Errorf("%s attr %s != %v", key, k, v)
				}
			}
			for _, k := range es.AttrKeys {
				if !hasAttr(a.Attributes, k, "") {
					t.Errorf("%s missing attr key %s", key, k)
				}
			}
			for _, ee := range es.Events {
				found := false
				for _, ae := range a.Events {
					if ae.Name == ee.Name && ae.Time.Equal(at(ee.AtEvent)) {
						found = true
						for k, v := range ee.Attrs {
							if !hasAttr(ae.Attributes, k, s(v)) {
								found = false
							}
						}
					}
				}
				if !found {
					t.Errorf("%s missing span event %s@%s", key, ee.Name, ee.AtEvent)
				}
			}
		}
	}
	// parents (second pass, needs all matches)
	for _, tr := range ex.Traces {
		for _, es := range tr.Spans {
			idx, ok := matched[tr.ID+"."+es.ID]
			if !ok {
				continue
			}
			a := actual[idx]
			if es.Parent == "" {
				if a.Parent.IsValid() {
					t.Errorf("%s.%s should be a root", tr.ID, es.ID)
				}
				continue
			}
			okp := false
			for _, p := range append([]string{es.Parent}, es.ParentAlt...) {
				if pi, ok := matched[tr.ID+"."+p]; ok && actual[pi].SpanContext.SpanID() == a.Parent.SpanID() && actual[pi].SpanContext.TraceID() == a.SpanContext.TraceID() {
					okp = true
				}
			}
			if !okp {
				t.Errorf("%s.%s: wrong or orphan parent %s", tr.ID, es.ID, a.Parent.SpanID())
			}
		}
	}
	if len(used) != len(actual) {
		for i, a := range actual {
			if !used[i] {
				t.Errorf("unexpected extra span %q %s->%s", a.Name, a.StartTime, a.EndTime)
			}
		}
	}
	traces := map[string]bool{}
	for _, a := range actual {
		traces[a.SpanContext.TraceID().String()] = true
	}
	if len(traces) != len(ex.Traces) {
		t.Errorf("trace count %d want %d", len(traces), len(ex.Traces))
	}
	for _, l := range ex.Links {
		from, to := matched[l.From], matched[l.To]
		a, b := actual[from], actual[to]
		okl := false
		for _, al := range a.Links {
			if al.SpanContext.SpanID() == b.SpanContext.SpanID() && al.SpanContext.TraceID() == b.SpanContext.TraceID() && al.SpanContext.SpanID().IsValid() {
				okl = true
				for k, v := range l.Attrs {
					if !hasAttr(al.Attributes, k, s(v)) {
						okl = false
					}
				}
			}
		}
		if !okl {
			t.Errorf("link %s -> %s missing / wrong span id / attrs", l.From, l.To)
		}
	}
	nl := 0
	for _, a := range actual {
		nl += len(a.Links)
	}
	if nl != len(ex.Links) {
		t.Errorf("link count %d want %d", nl, len(ex.Links))
	}
	for _, d := range ex.DroppedEvents {
		if res, ok := r.out.Results[d]; ok && res == engine.Applied {
			t.Errorf("dropped event %s was applied", d)
		}
	}
}

func hasAttr(kvs []attrKV, k, v string) bool {
	for _, kv := range kvs {
		if string(kv.Key) == k && (v == "" || kv.Value.Emit() == v) {
			return true
		}
	}
	return false
}

var scenarios = map[string]string{
	"a": "arr-movie-happy", "b": "arr-series-season-pack", "c": "arr-upgrade", "d": "arr-restart-midflow",
	"e": "arr-out-of-order-dup", "f": "arr-multi-day", "g": "github-pr-to-deploy",
}

func TestFixtures(t *testing.T) {
	for l, name := range scenarios {
		t.Run(l+"_"+name, func(t *testing.T) {
			sc, ex, r := replay(t, name, Opts{})
			check(t, sc, ex, r)
			if len(ex.ControlEvents) != r.out.Restarts {
				t.Errorf("restarts %d want %d", r.out.Restarts, len(ex.ControlEvents))
			}
		})
	}
}

// Same assertions with a real restart (Close+Open on disk state, new SDK pipeline) after EVERY event.
func TestFixturesRestartEveryEvent(t *testing.T) {
	for l, name := range scenarios {
		t.Run(l+"_"+name, func(t *testing.T) {
			sc, ex, r := replay(t, name, Opts{RestartEvery: true})
			check(t, sc, ex, r)
		})
	}
}

// d: IDs observed in live engine state before the restart equal the IDs exported after it.
func TestRestartKeepsIDs(t *testing.T) {
	var traceID, rootID, grabID, dlID string
	sc, ex, r := replay(t, "arr-restart-midflow", Opts{AfterEach: func(id string, e *engine.Engine) {
		if id == "dl-queued" {
			in := e.Peek("media", "media.type+media.tmdb=movie:786892")
			if in == nil {
				t.Fatal("no live instance before restart")
			}
			traceID, rootID, grabID, dlID = in.TraceID, in.RootID, in.Spans["grab|SABnzbd_nzo_r8c2fh0e"].ID, in.Spans["download|SABnzbd_nzo_r8c2fh0e"].ID
		}
	}})
	check(t, sc, ex, r)
	if r.out.Restarts != 1 {
		t.Fatalf("restarts=%d", r.out.Restarts)
	}
	got := map[string]string{}
	roots := 0
	for _, sp := range r.exp.GetSpans() {
		if sp.SpanContext.TraceID().String() != traceID {
			t.Errorf("span %s in a different trace after restart", sp.Name)
		}
		got[sp.Name] = sp.SpanContext.SpanID().String()
		if sp.Name == "media.request" {
			roots++
		}
		if sp.Name == "download.transfer" && sp.EndTime.Sub(sp.StartTime) < time.Minute {
			t.Errorf("download span zero-length: %v", sp.EndTime.Sub(sp.StartTime))
		}
	}
	if roots != 1 || got["media.request"] != rootID || got["radarr.grab"] != grabID || got["download.transfer"] != dlID {
		t.Errorf("IDs changed across restart: roots=%d got=%v want root=%s grab=%s dl=%s", roots, got, rootID, grabID, dlID)
	}
}

func TestOutOfOrderAndDup(t *testing.T) {
	_, _, r := replay(t, "arr-out-of-order-dup", Opts{})
	if r.out.Results["dl-queued"] != engine.Parked_ {
		t.Errorf("dl-queued should be parked, got %v", r.out.Results["dl-queued"])
	}
	if r.out.Stats["replayed"] < 1 || r.out.Stats["dup"] != 2 {
		t.Errorf("stats %v", r.out.Stats)
	}
	if r.out.Adapted["radarr-test"] != 0 {
		t.Errorf("Radarr Test should adapt to 0 events")
	}
}

// d: SDK output and the raw OTLP builder agree with the engine on IDs.
func TestRawMatchesSDK(t *testing.T) {
	sc, _ := load(t, "arr-restart-midflow")
	raw := &export.Raw{Service: "proto-corr-a"}
	mem := tracetest.NewInMemoryExporter()
	_, err := Run(sc, def(t), filepath.Join(t.TempDir(), "s.gob"), func() engine.Sink { return tee{export.NewSDK("proto-corr-a", true, mem), raw} }, Opts{})
	if err != nil {
		t.Fatal(err)
	}
	sdk := mem.GetSpans()
	if len(sdk) != len(raw.Spans) || len(sdk) == 0 {
		t.Fatalf("span counts sdk=%d raw=%d", len(sdk), len(raw.Spans))
	}
	for i := range sdk {
		if fmt.Sprintf("%x", raw.Spans[i].SpanId) != sdk[i].SpanContext.SpanID().String() || fmt.Sprintf("%x", raw.Spans[i].TraceId) != sdk[i].SpanContext.TraceID().String() {
			t.Errorf("span %d IDs differ", i)
		}
	}
	_ = oteltrace.SpanID{}
}

type tee []engine.Sink

func (t tee) Emit(r engine.SpanRec) error {
	for _, s := range t {
		if err := s.Emit(r); err != nil {
			return err
		}
	}
	return nil
}

// Synthetic: idle timeout closes an instance, park TTL drops an orphan, both on event time only.
func TestTimeoutAndParkTTL(t *testing.T) {
	d := def(t)
	var got []engine.SpanRec
	eng, _ := engine.Open(d, "", sinkFn(func(r engine.SpanRec) error { got = append(got, r); return nil }))
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	mk := func(typ string, dt time.Duration, keys ...contract.Key) contract.Event {
		return contract.Event{Source: "x", Type: typ, Time: t0.Add(dt), Keys: keys, Attrs: map[string]any{"media.type": "movie"}}
	}
	eng.Process(mk("overseerr.media.pending", 0, contract.Key{Name: "media.tmdb", Value: "1"}, contract.Key{Name: "request.id", Value: "9"}))
	eng.Process(mk("sabnzbd.download.queued", time.Minute, contract.Key{Name: "download.id", Value: "orphan"}))
	eng.Advance(t0.Add(2 * time.Hour)) // park TTL (1h) passes
	if eng.Stats()["park_expired"] != 1 {
		t.Errorf("park not expired: %v", eng.Stats())
	}
	eng.Advance(t0.Add(15 * 24 * time.Hour)) // idle timeout 14d
	if len(got) != 1 || got[0].Status != "UNSET" || got[0].Attrs["workflow.timeout"] != true || !got[0].End.Equal(t0.Add(14*24*time.Hour)) {
		t.Errorf("timeout close wrong: %+v", got)
	}
}

type sinkFn func(engine.SpanRec) error

func (f sinkFn) Emit(r engine.SpanRec) error { return f(r) }
