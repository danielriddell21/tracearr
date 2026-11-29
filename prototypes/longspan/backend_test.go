package longspan

// Opt-in backend check: PROTO_BACKENDS=1 go test -run TestBackends -v -timeout 10m
//
// Emits fixtures a and f under every strategy, with timestamps shifted into
// the past, to three OTLP/HTTP endpoints at once:
//   tempo        shared Tempo   (localhost:4318, query :3200)
//   tempo-slack  private Tempo with ingestion_time_range_slack=336h (backend/, :24318, query :23200)
//   jaeger       shared Jaeger  (localhost:14318, query :16686)
// Emission is split in two phases: everything up to (not including) the event
// that closes the root, then the rest. Both phases are queried, so "what does
// the backend show while the workflow is still in flight" is measured too.
// Results (JSON) go to $PROTO_OUT or backend/results.json.

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"testing"
	"time"

	fx "github.com/danielriddell21/tracearr/prototypes/fixtures"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

type bcase struct {
	name, scenario string
	shift          func(first, last time.Time, now time.Time) time.Duration
}

var bcases = []bcase{
	{"a-3h", "arr-movie-happy", func(_, l, now time.Time) time.Duration { return now.Add(-3*time.Hour).Sub(l) }},
	{"a-now", "arr-movie-happy", func(_, l, now time.Time) time.Duration { return now.Add(-2*time.Minute).Sub(l) }},
	{"f-end1h", "arr-multi-day", func(_, l, now time.Time) time.Duration { return now.Add(-1*time.Hour).Sub(l) }},
	{"f-start6d", "arr-multi-day", func(f, _, now time.Time) time.Duration { return now.Add(-6*24*time.Hour).Sub(f) }},
}

type endpoint struct{ name, otlp, query string }

var endpoints = []endpoint{
	{"tempo", "localhost:4318", "http://localhost:3200"},
	{"tempo-slack", "localhost:24318", "http://localhost:23200"},
	{"jaeger", "localhost:14318", "http://localhost:16686"},
}

type run struct {
	c        bcase
	strategy string
	service  string
	evs      []fx.FixtureEvent
	mem      *tracetest.InMemoryExporter
	tp       *sdktrace.TracerProvider
	corr     *Correlator
	first    time.Time
	last     time.Time
	runID    string
}

// traceView is what one backend returned for one trace ID.
type traceView struct {
	Found      bool     `json:"found"`
	Spans      int      `json:"spans"`
	DistinctID int      `json:"distinct_span_ids"`
	Orphans    int      `json:"orphans"`
	Roots      []string `json:"roots"`
	DurationH  float64  `json:"duration_h"` // max(end)-min(start)
	RootDurH   float64  `json:"root_duration_h"`
	RootState  string   `json:"root_state,omitempty"` // upsert: which copy the backend shows
	Warnings   []string `json:"warnings,omitempty"`
	Err        string   `json:"err,omitempty"`
}

type searchView struct {
	Window string   `json:"window"`
	Hits   int      `json:"hits"`
	Roots  []string `json:"roots,omitempty"`
	DurMs  []int64  `json:"duration_ms,omitempty"`
	Err    string   `json:"err,omitempty"`
}

type result struct {
	Case     string                           `json:"case"`
	Strategy string                           `json:"strategy"`
	Phase    string                           `json:"phase"`
	Backend  string                           `json:"backend"`
	ByID     map[string]traceView             `json:"by_id"`
	Search   []searchView                     `json:"search"`
	Expected map[string]int                   `json:"expected_spans_by_trace"`
}

func TestBackends(t *testing.T) {
	if os.Getenv("PROTO_BACKENDS") == "" {
		t.Skip("set PROTO_BACKENDS=1 (needs the shared Tempo/Jaeger and backend/docker-compose.yaml)")
	}
	runID := strconv.FormatInt(time.Now().Unix(), 36)
	now := time.Now().UTC().Truncate(time.Second)
	var runs []*run
	for _, c := range bcases {
		sc, err := fx.Load(c.scenario)
		if err != nil {
			t.Fatal(err)
		}
		first, last := sc.Events[0].At, sc.Events[0].At
		for _, e := range sc.Events {
			if e.At.Before(first) {
				first = e.At
			}
			if e.At.After(last) {
				last = e.At
			}
		}
		d := c.shift(first, last, now)
		for _, st := range AllStrategies {
			r := &run{c: c, strategy: st, service: "proto-longspan-" + st, evs: Shift(sc.Events, d),
				mem: tracetest.NewInMemoryExporter(), first: first.Add(d), last: last.Add(d), runID: runID}
			exps := []sdktrace.SpanExporter{r.mem}
			for _, ep := range endpoints {
				e, err := otlptracehttp.New(context.Background(), otlptracehttp.WithEndpoint(ep.otlp), otlptracehttp.WithInsecure())
				if err != nil {
					t.Fatal(err)
				}
				exps = append(exps, e)
			}
			r.tp = NewProvider(r.service, []attribute.KeyValue{attribute.String("proto.run", runID), attribute.String("proto.case", c.name)}, exps...)
			sink, err := New(Config{Strategy: st, Salt: runID + c.name + st}, r.tp.Tracer("tracearr/proto-longspan"))
			if err != nil {
				t.Fatal(err)
			}
			r.corr = NewCorrelator(sink, 5*time.Minute)
			runs = append(runs, r)
		}
	}
	t.Logf("run %s, now %s", runID, now.Format(time.RFC3339))
	var results []result
	// Phase 1: all but the last event (the root close is always last in a and f).
	for _, r := range runs {
		for _, ev := range r.evs[:len(r.evs)-1] {
			if err := r.corr.Feed(ev); err != nil {
				t.Fatal(err)
			}
		}
		_ = r.tp.ForceFlush(context.Background())
	}
	time.Sleep(25 * time.Second)
	results = append(results, queryAll(t, runs, "in-flight", now)...)
	// Phase 2: the rest.
	for _, r := range runs {
		if err := r.corr.Feed(r.evs[len(r.evs)-1]); err != nil {
			t.Fatal(err)
		}
		r.corr.Done()
		_ = r.tp.ForceFlush(context.Background())
	}
	time.Sleep(25 * time.Second)
	results = append(results, queryAll(t, runs, "final", now)...)
	for _, r := range runs {
		_ = r.tp.Shutdown(context.Background())
	}
	out := os.Getenv("PROTO_OUT")
	if out == "" {
		out = "backend/results.json"
	}
	b, _ := json.MarshalIndent(map[string]any{"run": runID, "now": now, "results": results}, "", " ")
	if err := os.WriteFile(out, b, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote %s", out)
}

func queryAll(t *testing.T, runs []*run, phase string, now time.Time) []result {
	var out []result
	for _, r := range runs {
		exp := map[string]int{}
		for _, s := range r.mem.GetSpans() {
			exp[s.SpanContext.TraceID().String()]++
		}
		for _, ep := range endpoints {
			res := result{Case: r.c.name, Strategy: r.strategy, Phase: phase, Backend: ep.name, ByID: map[string]traceView{}, Expected: exp}
			for tid := range exp {
				if ep.name == "jaeger" {
					res.ByID[tid] = jaegerByID(ep.query, tid)
				} else {
					res.ByID[tid] = tempoByID(ep.query, tid)
				}
			}
			spanWin := [2]time.Time{r.first.Add(-time.Hour), r.last.Add(time.Hour)}
			ingestWin := [2]time.Time{now.Add(-30 * time.Minute), time.Now().Add(5 * time.Minute)}
			wide := [2]time.Time{now.Add(-165 * time.Hour), time.Now().Add(5 * time.Minute)}
			if ep.name == "jaeger" {
				for _, w := range []struct {
					n string
					w *[2]time.Time
				}{{"span-time", &spanWin}, {"ingest-time(last 30m)", &ingestWin}, {"165h", &wide}, {"none", nil}} {
					res.Search = append(res.Search, jaegerSearch(ep.query, r, w.n, w.w))
				}
			} else {
				q := fmt.Sprintf(`{resource.service.name="%s" && resource.proto.case="%s" && resource.proto.run="%s"}`,
					r.service, r.c.name, r.runID)
				for _, w := range []struct {
					n string
					w *[2]time.Time
				}{{"span-time", &spanWin}, {"ingest-time(last 30m)", &ingestWin}, {"165h", &wide}, {"none", nil}} {
					res.Search = append(res.Search, tempoSearch(ep.query, q, w.n, w.w))
				}
			}
			out = append(out, res)
		}
	}
	return out
}


func getJSON(u string, v any) error {
	resp, err := http.Get(u)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return fmt.Errorf("%d %s", resp.StatusCode, truncate(string(b), 160))
	}
	return json.Unmarshal(b, v)
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// ---- OTLP-JSON (Tempo v2 by-ID and Jaeger v3) ----

type otlpSpan struct {
	TraceID      string `json:"traceId"`
	SpanID       string `json:"spanId"`
	ParentSpanID string `json:"parentSpanId"`
	Name         string `json:"name"`
	Start        string `json:"startTimeUnixNano"`
	End          string `json:"endTimeUnixNano"`
	Attributes   []struct {
		Key   string         `json:"key"`
		Value map[string]any `json:"value"`
	} `json:"attributes"`
}

type otlpRS struct {
	Resource struct {
		Attributes []struct {
			Key   string         `json:"key"`
			Value map[string]any `json:"value"`
		} `json:"attributes"`
	} `json:"resource"`
	ScopeSpans []struct {
		Spans []otlpSpan `json:"spans"`
	} `json:"scopeSpans"`
}

func normID(s string) string {
	if len(s) == 16 || len(s) == 32 {
		if _, err := hex.DecodeString(s); err == nil {
			return s
		}
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return s
	}
	return hex.EncodeToString(b)
}

type flatSpan struct {
	id, parent, name, state string
	start, end           int64
}

func analyse(spans []flatSpan) traceView {
	v := traceView{Found: len(spans) > 0, Spans: len(spans)}
	ids := map[string]bool{}
	var minS, maxE int64
	for i, s := range spans {
		ids[s.id] = true
		if i == 0 || s.start < minS {
			minS = s.start
		}
		if s.end > maxE {
			maxE = s.end
		}
	}
	v.DistinctID = len(ids)
	for _, s := range spans {
		if s.parent == "" {
			v.Roots = append(v.Roots, s.name)
			if d := float64(s.end-s.start) / 3.6e12; d > v.RootDurH {
				v.RootDurH = d
			}
			if s.state != "" {
				v.RootState += s.state + " "
			}
		} else if !ids[s.parent] {
			v.Orphans++
		}
	}
	sort.Strings(v.Roots)
	v.DurationH = float64(maxE-minS) / 3.6e12
	return v
}

func flattenOTLP(rss []otlpRS) []flatSpan {
	var out []flatSpan
	for _, rs := range rss {
		for _, ss := range rs.ScopeSpans {
			for _, s := range ss.Spans {
				st, _ := strconv.ParseInt(s.Start, 10, 64)
				en, _ := strconv.ParseInt(s.End, 10, 64)
				f := flatSpan{id: normID(s.SpanID), name: s.Name, start: st, end: en}
				if s.ParentSpanID != "" {
					f.parent = normID(s.ParentSpanID)
				}
				for _, a := range s.Attributes {
					if a.Key == string(AttrSpanState) {
						f.state = fmt.Sprint(a.Value["stringValue"])
					}
				}
				out = append(out, f)
			}
		}
	}
	return out
}

func tempoByID(base, tid string) traceView {
	var resp struct {
		Trace struct {
			ResourceSpans []otlpRS `json:"resourceSpans"`
		} `json:"trace"`
	}
	if err := getJSON(base+"/api/v2/traces/"+tid, &resp); err != nil {
		return traceView{Err: err.Error()}
	}
	return analyse(flattenOTLP(resp.Trace.ResourceSpans))
}

func tempoSearch(base, q, wname string, w *[2]time.Time) searchView {
	v := url.Values{"q": {q}, "limit": {"100"}}
	if w != nil {
		v.Set("start", strconv.FormatInt(w[0].Unix(), 10))
		v.Set("end", strconv.FormatInt(w[1].Unix(), 10))
	}
	var resp struct {
		Traces []struct {
			TraceID       string `json:"traceID"`
			RootTraceName string `json:"rootTraceName"`
			DurationMs    int64  `json:"durationMs"`
		} `json:"traces"`
	}
	sv := searchView{Window: wname}
	if err := getJSON(base+"/api/search?"+v.Encode(), &resp); err != nil {
		sv.Err = err.Error()
		return sv
	}
	sv.Hits = len(resp.Traces)
	for _, tr := range resp.Traces {
		sv.Roots = append(sv.Roots, tr.RootTraceName)
		sv.DurMs = append(sv.DurMs, tr.DurationMs)
	}
	return sv
}

func jaegerByID(base, tid string) traceView {
	var resp struct {
		Data []struct {
			Spans []struct {
				SpanID     string `json:"spanID"`
				Op         string `json:"operationName"`
				StartTime  int64  `json:"startTime"` // µs
				Duration   int64  `json:"duration"`
				References []struct {
					RefType string `json:"refType"`
					TraceID string `json:"traceID"`
					SpanID  string `json:"spanID"`
				} `json:"references"`
				Tags []struct {
					Key   string `json:"key"`
					Value any    `json:"value"`
				} `json:"tags"`
				Warnings []string `json:"warnings"`
			} `json:"spans"`
		} `json:"data"`
		Errors []struct {
			Msg string `json:"msg"`
		} `json:"errors"`
	}
	if err := getJSON(base+"/api/traces/"+tid, &resp); err != nil {
		return traceView{Err: err.Error()}
	}
	if len(resp.Data) == 0 {
		return traceView{}
	}
	var flat []flatSpan
	warn := map[string]bool{}
	for _, s := range resp.Data[0].Spans {
		f := flatSpan{id: s.SpanID, name: s.Op, start: s.StartTime * 1000, end: (s.StartTime + s.Duration) * 1000}
		for _, r := range s.References {
			if r.RefType == "CHILD_OF" && r.TraceID == tid {
				f.parent = r.SpanID
			}
		}
		for _, tg := range s.Tags {
			if tg.Key == string(AttrSpanState) {
				f.state = fmt.Sprint(tg.Value)
			}
		}
		for _, w := range s.Warnings {
			warn[truncate(w, 120)] = true
		}
		flat = append(flat, f)
	}
	v := analyse(flat)
	for w := range warn {
		v.Warnings = append(v.Warnings, w)
	}
	sort.Strings(v.Warnings)
	return v
}

func jaegerSearch(base string, r *run, wname string, w *[2]time.Time) searchView {
	v := url.Values{"query.service_name": {r.service}, "query.search_depth": {"100"}}
	if w != nil {
		v.Set("query.start_time_min", w[0].Format(time.RFC3339))
		v.Set("query.start_time_max", w[1].Format(time.RFC3339))
	}
	sv := searchView{Window: wname}
	var resp struct {
		Result struct {
			ResourceSpans []otlpRS `json:"resourceSpans"`
		} `json:"result"`
	}
	if err := getJSON(base+"/api/v3/traces?"+v.Encode(), &resp); err != nil {
		sv.Err = err.Error()
		return sv
	}
	// keep only this run/case (Jaeger v3 search filters by service + time only here)
	traces := map[string][]flatSpan{}
	for _, rs := range resp.Result.ResourceSpans {
		keep := 0
		for _, a := range rs.Resource.Attributes {
			if (a.Key == "proto.case" && a.Value["stringValue"] == r.c.name) ||
				(a.Key == "proto.run" && a.Value["stringValue"] == r.runID) {
				keep++
			}
		}
		if keep < 2 {
			continue
		}
		for _, ss := range rs.ScopeSpans {
			for _, s := range ss.Spans {
				tid := normID(s.TraceID)
				one := otlpRS{}
				one.ScopeSpans = append(one.ScopeSpans, struct {
					Spans []otlpSpan `json:"spans"`
				}{[]otlpSpan{s}})
				traces[tid] = append(traces[tid], flattenOTLP([]otlpRS{one})...)
			}
		}
	}
	sv.Hits = len(traces)
	for _, fs := range traces {
		a := analyse(fs)
		sv.Roots = append(sv.Roots, fmt.Sprint(a.Roots))
		sv.DurMs = append(sv.DurMs, int64(a.DurationH*3600*1000))
	}
	return sv
}
