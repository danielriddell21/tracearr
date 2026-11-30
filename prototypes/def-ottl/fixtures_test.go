package defottl

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/danielriddell21/tracearr/prototypes/fixtures"
	"go.opentelemetry.io/collector/pdata/plog"
)

var testSecrets = map[string]string{
	"overseerr_token": "overseerr-fixture-token",
	"script_token":    "script-fixture-token",
	"radarr_password": "arr-fixture-pass",
	"sonarr_password": "arr-fixture-pass",
	"github_secret":   fixtures.GitHubSecret,
}

func newEngine(t testing.TB) *Engine {
	e, err := LoadDir("packs", Options{Experimental: true, Secrets: testSecrets})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// run replays a scenario's deliveries and returns Events by fixture event id.
func run(t testing.TB, e *Engine, name string) (*fixtures.Scenario, map[string][]fixtures.Event) {
	sc, err := fixtures.Load(name)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]fixtures.Event{}
	for _, fe := range sc.Events {
		if fe.Kind == fixtures.KindControl || fe.Kind == fixtures.KindNetwork {
			continue
		}
		ld, err := FromFixture(fe)
		if err != nil {
			t.Fatal(err)
		}
		evs, err := e.Process(context.Background(), ld)
		if err != nil {
			t.Fatalf("%s: %v", fe.ID, err)
		}
		out[fe.ID] = evs
	}
	return sc, out
}

type expSpan struct {
	ID         string         `json:"id"`
	Attrs      map[string]any `json:"attrs"`
	AttrKeys   []string       `json:"attr_keys"`
	StartEvent string         `json:"start_event"`
	EndEvent   string         `json:"end_event"`
	Events     []struct {
		Name    string         `json:"name"`
		AtEvent string         `json:"at_event"`
		Attrs   map[string]any `json:"attrs"`
	} `json:"events"`
}
type expFile struct {
	Traces []struct {
		Spans []expSpan `json:"spans"`
	} `json:"traces"`
	Dropped []string `json:"dropped_events"`
}

func norm(v any) string {
	switch x := v.(type) {
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int64:
		return strconv.FormatInt(x, 10)
	case []string:
		return strings.Join(x, ",")
	}
	return fmt.Sprint(v)
}

// Correlator-derived attributes: no single delivery carries them.
var correlatorOnly = map[string]bool{"media.attempt": true, "media.upgrade_reason": true}

// TestFixturesEvents: every scenario a-g is replayed; expected.json is used for
// what it can say about Events: dropped deliveries yield 0 Events, every
// start/end/at event yields >=1, every span attr/attr_key and span-event name
// is produced by some Event of the scenario (the correlator only needs to copy it).
func TestFixturesEvents(t *testing.T) {
	e := newEngine(t)
	letters := map[string]string{"a": "arr-movie-happy", "b": "arr-series-season-pack", "c": "arr-upgrade",
		"d": "arr-restart-midflow", "e": "arr-out-of-order-dup", "f": "arr-multi-day", "g": "github-pr-to-deploy"}
	for l, name := range letters {
		t.Run(l+"_"+name, func(t *testing.T) {
			_, got := run(t, e, name)
			var exp expFile
			b, _ := os.ReadFile(filepath.Join(fixtures.Dir(), name, "expected.json"))
			if err := json.Unmarshal(b, &exp); err != nil {
				t.Fatal(err)
			}
			dropped := map[string]bool{}
			for _, d := range exp.Dropped {
				dropped[d] = true
				// Dedup is the correlator's job: a duplicate delivery may yield an Event, but
				// it must carry the same Event.ID as an earlier delivery. Test/ping yield none.
				for _, ev := range got[d] {
					dupOf := false
					for id, evs := range got {
						for _, o := range evs {
							if id != d && o.ID == ev.ID && ev.ID != "" {
								dupOf = true
							}
						}
					}
					if !dupOf {
						t.Errorf("dropped event %s produced Event %q that is not a dup of another", d, ev.ID)
					}
				}
			}
			for id, evs := range got {
				if !dropped[id] && len(evs) == 0 {
					t.Errorf("%s: produced no Event (not listed in dropped_events)", id)
				}
			}
			var all []fixtures.Event
			for _, evs := range got {
				all = append(all, evs...)
			}
			hasAttr := func(k, want string, ids ...string) bool {
				for _, id := range ids {
					for _, ev := range got[id] {
						if v, ok := ev.Attrs[k]; ok && (want == "" || norm(v) == want) {
							return true
						}
					}
				}
				return false
			}
			var every []string
			for id := range got {
				every = append(every, id)
			}
			for _, tr := range exp.Traces {
				for _, sp := range tr.Spans {
					for _, id := range []string{sp.StartEvent, sp.EndEvent} {
						if len(got[id]) == 0 {
							t.Errorf("span %s: boundary event %s produced nothing", sp.ID, id)
						}
					}
					for k, v := range sp.Attrs {
						if correlatorOnly[k] {
							continue
						}
						if !hasAttr(k, norm(v), every...) {
							t.Errorf("span %s: no Event carries %s=%s", sp.ID, k, norm(v))
						}
					}
					for _, k := range sp.AttrKeys {
						if correlatorOnly[k] {
							continue
						}
						if !hasAttr(k, "", every...) {
							t.Errorf("span %s: no Event carries attr key %s", sp.ID, k)
						}
					}
					for _, se := range sp.Events {
						found := false
						for _, ev := range got[se.AtEvent] {
							if strings.HasSuffix(ev.Type, se.Name) || strings.HasSuffix(strings.ReplaceAll(ev.Type, "check_suite.completed", "check_suite.completed"), se.Name) {
								found = true
							}
							// github: workflow_run.in_progress <-> "run.in_progress"
							if strings.HasSuffix(se.Name, strings.TrimPrefix(ev.Type[strings.LastIndex(ev.Type, ".")+1:], "")) {
								found = true
							}
						}
						if !found {
							t.Errorf("span %s: span-event %q at %s: Event types %v", sp.ID, se.Name, se.AtEvent, types(got[se.AtEvent]))
						}
						for k, v := range se.Attrs {
							if !hasAttr(k, norm(v), se.AtEvent) {
								t.Errorf("span-event %s: %s=%s missing", se.Name, k, norm(v))
							}
						}
					}
				}
			}
		})
	}
}

func types(evs []fixtures.Event) (o []string) {
	for _, e := range evs {
		o = append(o, e.Type)
	}
	return
}

// (b) season pack: ONE grab Event with 10 media.episode keys, ONE download
// start/done, TEN import Events each with exactly one episode key.
func TestSeasonPack(t *testing.T) {
	e := newEngine(t)
	_, got := run(t, e, "arr-series-season-pack")
	g := got["grab"]
	if len(g) != 1 || g[0].Type != "sonarr.grab" || len(g[0].KeyAll("media.episode")) != 10 {
		t.Fatalf("grab: %+v", g)
	}
	if eps := g[0].KeyAll("media.episode"); eps[0] != "S02E01" || eps[9] != "S02E10" {
		t.Errorf("episodes %v", eps)
	}
	if got["dl-queued"][0].Type != "nzbget.download.queued" || got["dl-done"][0].Type != "nzbget.download.done" {
		t.Errorf("nzbget types")
	}
	seen := map[string]bool{}
	for i := 1; i <= 10; i++ {
		id := fmt.Sprintf("import-e%02d", i)
		evs := got[id]
		if len(evs) != 1 || evs[0].Type != "sonarr.import" || len(evs[0].KeyAll("media.episode")) != 1 {
			t.Fatalf("%s: %+v", id, evs)
		}
		if seen[evs[0].ID] {
			t.Errorf("duplicate Event.ID %s", evs[0].ID)
		}
		seen[evs[0].ID] = true
		if evs[0].Key("download.id") != g[0].Key("download.id") {
			t.Errorf("%s download.id differs from grab", id)
		}
	}
}

// (e) duplicate deliveries must carry the same dedup ID; Radarr Test is dropped.
func TestDupIDs(t *testing.T) {
	e := newEngine(t)
	_, got := run(t, e, "arr-out-of-order-dup")
	for _, p := range [][2]string{{"grab", "grab-dup"}, {"dl-done", "dl-done-dup"}} {
		if got[p[0]][0].ID == "" || got[p[0]][0].ID != got[p[1]][0].ID {
			t.Errorf("%s vs %s IDs: %q %q", p[0], p[1], got[p[0]][0].ID, got[p[1]][0].ID)
		}
	}
	if len(got["radarr-test"]) != 0 {
		t.Error("Test event not dropped")
	}
}

// Fan-out: does OTTL do 1 -> N? Not natively. The custom Explode editor does it.
func TestFanOut(t *testing.T) {
	e := newEngine(t)
	sc, _ := fixtures.Load("arr-multi-day")
	fe := sc.Event("queue-poll")
	var body map[string]any
	_ = json.Unmarshal(fe.Body, &body)
	recs := body["records"].([]any)
	for i := 1; i < 3; i++ { // 1 record -> 3
		r := map[string]any{}
		b, _ := json.Marshal(recs[0])
		_ = json.Unmarshal(b, &r)
		r["downloadId"] = fmt.Sprintf("SABnzbd_nzo_extra%d", i)
		recs = append(recs, r)
	}
	body["records"] = recs
	fe.Body, _ = json.Marshal(body)
	ld, _ := FromFixture(fe)
	evs, err := e.Process(context.Background(), ld)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 3 {
		t.Fatalf("want 3 Events from 3 records, got %d", len(evs))
	}
	ids := map[string]bool{}
	for _, ev := range evs {
		ids[ev.Key("download.id")] = true
		if ev.Type != "radarr.queue.issue" {
			t.Errorf("type %s", ev.Type)
		}
	}
	if len(ids) != 3 {
		t.Errorf("distinct download.ids: %v", ids)
	}
	// Without Explode, the same statements can only yield one record: a pack
	// without the editor compiles to 1 log record in -> 1 Event out.
	t.Logf("fan-out via Explode: 1 delivery -> %d Events", len(evs))
}

// Auth failures are rejected before any statement runs.
func TestAuthRejects(t *testing.T) {
	e := newEngine(t)
	sc, _ := fixtures.Load("github-pr-to-deploy")
	fe := sc.Event("pr-opened")
	fe.Body = json.RawMessage(strings.Replace(string(fe.Body), "Add retry", "Add RETRY", 1)) // tamper
	ld, _ := FromFixture(fe)
	if _, err := e.Process(context.Background(), ld); err == nil || !strings.Contains(err.Error(), "unauthorized") {
		t.Errorf("tampered github body accepted: %v", err)
	}
	fe = sc.Event("pr-opened")
	fe.Headers = map[string]string{"X-GitHub-Event": "pull_request"}
	ld, _ = FromFixture(fe)
	if _, err := e.Process(context.Background(), ld); err == nil {
		t.Error("missing signature accepted")
	}
	sc2, _ := fixtures.Load("arr-movie-happy")
	fe = sc2.Event("grab")
	fe.Headers = map[string]string{"Authorization": "Basic d3Jvbmc6d3Jvbmc="}
	ld, _ = FromFixture(fe)
	if _, err := e.Process(context.Background(), ld); err == nil {
		t.Error("wrong basic auth accepted")
	} else {
		t.Logf("auth error text: %v", err)
	}
	for _, id := range []string{"ping", "pr-opened"} { // positives
		if err := fixtures.VerifyGitHub(sc.Event(id), fixtures.GitHubSecret); err != nil {
			t.Fatal(err)
		}
	}
}

// No secret value or header may appear in any Event (Raw excluded: Raw is
// debug-only and never exported, per contract).
func TestNoSecretsInEvents(t *testing.T) {
	e := newEngine(t)
	for _, n := range []string{"arr-movie-happy", "arr-series-season-pack", "arr-multi-day", "github-pr-to-deploy"} {
		_, got := run(t, e, n)
		for id, evs := range got {
			for _, ev := range evs {
				ev.Raw = nil
				b, _ := json.Marshal(ev)
				s := strings.ToLower(string(b))
				for _, bad := range []string{"fixture-token", "fixture-pass", "fixture-secret", "authorization", "bearer ", "x-hub-signature", "header."} {
					if strings.Contains(s, bad) {
						t.Errorf("%s/%s leaks %q: %s", n, id, bad, s)
					}
				}
			}
		}
	}
}

// Print a compact dump for the RESULTS write-up: go test -run TestDump -v
func TestDump(t *testing.T) {
	if os.Getenv("DUMP") == "" {
		t.Skip("set DUMP=1")
	}
	e := newEngine(t)
	for _, n := range []string{"arr-movie-happy", "github-pr-to-deploy"} {
		sc, got := run(t, e, n)
		for _, fe := range sc.Events {
			for _, ev := range got[fe.ID] {
				ev.Raw = nil
				b, _ := json.Marshal(ev)
				fmt.Printf("%s %s\n", fe.ID, b)
			}
		}
	}
}

func TestStatementCounts(t *testing.T) {
	e := newEngine(t)
	c := e.StatementCount()
	var ks []string
	for k := range c {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	for _, k := range ks {
		t.Logf("%-9s statements+conditions: %d", k, c[k])
	}
}

func BenchmarkEvent(b *testing.B) {
	e := newEngine(b)
	for _, n := range []string{"arr-movie-happy", "arr-series-season-pack", "github-pr-to-deploy"} {
		sc, _ := fixtures.Load(n)
		var lds []plog.Logs
		for _, fe := range sc.Events {
			if fe.Kind == fixtures.KindControl {
				continue
			}
			ld, _ := FromFixture(fe)
			lds = append(lds, ld)
		}
		b.Run(n, func(b *testing.B) {
			ctx := context.Background()
			b.ReportAllocs()
			total := 0
			for i := 0; i < b.N; i++ {
				for _, ld := range lds {
					c := plog.NewLogs()
					ld.CopyTo(c) // Process mutates (Explode); fresh copy each time
					evs, err := e.Process(ctx, c)
					if err != nil {
						b.Fatal(err)
					}
					total += len(evs)
				}
			}
			b.ReportMetric(float64(b.Elapsed().Microseconds())/float64(b.N*len(lds)), "us/delivery")
			_ = total
		})
	}
}

// TestErrorQuality logs what an author sees for typical mistakes (see RESULTS.md section 6).
func TestErrorQuality(t *testing.T) {
	load := func(stmt string) error {
		_, err := New([]Pack{{Source: "x", LogStatements: []Group{{Statements: []string{stmt}}}}}, Options{Secrets: testSecrets})
		return err
	}
	for _, s := range []string{
		`set(log.attributes["a"], ParseJSON(log.body)`,                   // missing paren
		`set(log.attributes["a"], ParseJson(log.body))`,                  // wrong case
		`set(log.attributes["a"], Concat(log.body))`,                     // wrong arg type
		`set(log.attrs["a"], "x")`,                                       // bad path
		`set(log.attributes["a"], VerifyHMAC("a", "b", "c", "md5"))`,     // custom fn load error
		`set(log.attributes["a"], Secret("nope"))`,                       // missing secret
		`set(log.attributes["a"], "x") where log.body = "y"`,             // = instead of ==
		`set(log.cache["b"]["x"], MapEach(log.cache["b"], (_, v) => v))`, // gate off
	} {
		t.Logf("LOAD  %-70s => %v", s, load(s))
	}
	run1 := func(body, stmt string) error {
		e, err := New([]Pack{{Source: "x", LogStatements: []Group{{Statements: []string{stmt}}}}}, Options{Secrets: testSecrets})
		if err != nil {
			return err
		}
		ld := plog.NewLogs()
		rl := ld.ResourceLogs().AppendEmpty()
		rl.Resource().Attributes().PutStr(resSource, "x")
		rl.ScopeLogs().AppendEmpty().LogRecords().AppendEmpty().Body().SetStr(body)
		_, err = e.Process(context.Background(), ld)
		return err
	}
	t.Logf("RUN   invalid JSON body            => %v", run1(`{"a":`, `set(log.cache["b"], ParseJSON(log.body))`))
	t.Logf("RUN   Int of a non-number          => %v", run1(`{"a":"x"}`, `set(log.cache["b"], Int(ParseJSON(log.body)["a"]))`))
	t.Logf("RUN   index into a missing object  => %v", run1(`{"a":1}`, `set(log.attributes["z"], ParseJSON(log.body)["m"]["n"])`))
	t.Logf("RUN   index a number               => %v", run1(`{"a":1}`, `set(log.attributes["z"], ParseJSON(log.body)["a"]["n"])`))
	t.Logf("RUN   typo'd key (silent nil)      => %v", run1(`{"a":1}`, `set(log.attributes["z"], ParseJSON(log.body)["aa"])`))
}

// Missing-key semantics matter for optional payload fields.
func TestMissingKeySemantics(t *testing.T) {
	try := func(stmt string) {
		e, err := New([]Pack{{Source: "x", LogStatements: []Group{{Statements: []string{`set(log.cache["b"], ParseJSON(log.body))`, stmt}}}}}, Options{})
		if err != nil {
			t.Logf("%-85s LOAD %v", stmt, err)
			return
		}
		ld := plog.NewLogs()
		rl := ld.ResourceLogs().AppendEmpty()
		rl.Resource().Attributes().PutStr(resSource, "x")
		rl.ScopeLogs().AppendEmpty().LogRecords().AppendEmpty().Body().SetStr(`{"a":1}`)
		_, err = e.Process(context.Background(), ld)
		t.Logf("%-85s => err=%v", stmt, err)
	}
	try(`set(log.attributes["z"], log.cache["b"]["m"]) where log.cache["b"]["m"] != nil`)
	try(`set(log.attributes["z"], "y") where log.cache["b"]["m"] == nil`)
	try(`set(log.attributes["z"], "y") where IsMap(log.cache["b"]["m"])`)
	try(`set(log.attributes["z"], log.cache["b"]["m"])`)
	try(`set(log.attributes["z"], log.cache["b"]["m"]["n"])`)
	try(`set(log.attributes["z"], "y") where log.cache["b"]["m"]["n"] != nil`)
}
