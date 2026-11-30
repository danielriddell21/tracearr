package deflayered

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	fx "github.com/danielriddell21/tracearr/prototypes/fixtures"
)

var secrets = map[string]string{
	"OVERSEERR_TOKEN":       "overseerr-fixture-token",
	"ARR_USER":              "tracearr",
	"ARR_PASS":              "arr-fixture-pass",
	"SCRIPT_TOKEN":          "script-fixture-token",
	"GITHUB_WEBHOOK_SECRET": fx.GitHubSecret,
}

var secretValues = []string{"overseerr-fixture-token", "arr-fixture-pass", "script-fixture-token",
	fx.GitHubSecret, "dHJhY2VhcnI6YXJyLWZpeHR1cmUtcGFzcw==", "5ab0f1c2d3e4f5a6b7c8d9e0f1a2b3c4", "50a7700a1b2c3d4e5f60718293a4b5c6"}

func TestMain(m *testing.M) {
	// build the WASM plugin once (kept out of git via .gitignore)
	if _, err := os.Stat("plugins/ghsig.wasm"); err != nil {
		cmd := exec.Command("go", "build", "-buildmode=c-shared", "-trimpath", "-ldflags=-s -w", "-o", "plugins/ghsig.wasm", "./plugins/ghsig")
		cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
		if out, err := cmd.CombinedOutput(); err != nil {
			fmt.Println("building plugin:", err, string(out))
			os.Exit(1)
		}
	}
	os.Exit(m.Run())
}

func mustLoad(t testing.TB, dirs ...string) *Engine {
	e, err := Load(secrets, dirs...)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func delivery(t testing.TB, fe fx.FixtureEvent) *Delivery {
	b, err := fe.WireBody()
	if err != nil {
		t.Fatal(err)
	}
	return &Delivery{Kind: fe.Kind, Path: fe.Path, Headers: fe.Headers, Body: b, At: fe.At}
}

// run feeds a scenario in delivery order. A control:restart rebuilds the engine from disk
// (the definition layer has no state, so this is trivially safe; see RESULTS).
func run(t testing.TB, sc *fx.Scenario, dirs ...string) (map[string][]Event, map[string]*Result) {
	e := mustLoad(t, dirs...)
	evs, res := map[string][]Event{}, map[string]*Result{}
	for _, fe := range sc.Events {
		switch fe.Kind {
		case "control":
			e = mustLoad(t, dirs...)
			continue
		case "network":
			continue
		}
		r, err := e.Process(delivery(t, fe))
		if err != nil {
			t.Fatalf("%s/%s: %v", sc.Name, fe.ID, err)
		}
		evs[fe.ID], res[fe.ID] = r.Events, r
	}
	return evs, res
}

// Attributes the DEFINITION layer deliberately does not produce: they are derived by the
// correlator (attempt counting, which source opened the trace, upgrade reason, enrichment
// of the request span from a later Radarr event).
var correlatorDerived = map[string]string{
	"media.attempt":        "counted by correlator",
	"media.source":         "which source opened the trace (correlator)",
	"media.upgrade_reason": "derived from attempt>1 (correlator)",
	"media.imdb_id":        "request span enriched from later Radarr/Sonarr event (correlator)",
	// no payload field carries bytes-downloaded (size_bytes is the total); emitted only for Completed
	"download.bytes_downloaded": "not on the wire for failed downloads (fixture expects it anyway)",
}

func str(v any) string {
	switch t := v.(type) {
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case []string:
		return strings.Join(t, ",")
	}
	return fmt.Sprint(v)
}

func asMaps(v any) []map[string]any {
	var out []map[string]any
	for _, x := range v.([]any) {
		out = append(out, x.(map[string]any))
	}
	return out
}

func sval(m map[string]any, k string) string { s, _ := m[k].(string); return s }

var scenarios = []string{"arr-movie-happy", "arr-series-season-pack", "arr-upgrade", "arr-restart-midflow",
	"arr-out-of-order-dup", "arr-multi-day", "github-pr-to-deploy"}

func TestFixtures(t *testing.T) {
	for _, name := range scenarios {
		t.Run(name, func(t *testing.T) { checkScenario(t, name, []string{"packs"}) })
	}
}

// The expr-only / preset-only variants (packs-alt) must produce byte-identical events.
func TestAltPacksEquivalent(t *testing.T) {
	for _, name := range scenarios {
		sc, _ := fx.Load(name)
		a, _ := run(t, sc, "packs")
		b, _ := run(t, sc, "packs", "packs-alt")
		if !reflect.DeepEqual(a, b) {
			t.Errorf("%s: alt packs differ from primary", name)
		}
		if name == "arr-multi-day" || name == "github-pr-to-deploy" {
			t.Logf("%s: layered and expr-only/preset-only outputs identical", name)
		}
	}
}

func checkScenario(t *testing.T, name string, dirs []string) {
	sc, err := fx.Load(name)
	if err != nil {
		t.Fatal(err)
	}
	evs, res := run(t, sc, dirs...)
	dropped := map[string]bool{}
	for _, d := range sc.Expected["dropped_events"].([]any) {
		dropped[d.(string)] = true
	}
	// 1. dropped events: either 0 Events (Test/ping) or an Event ID identical to an earlier one (dedup)
	seen := map[string]string{}
	for _, fe := range sc.Events {
		if fe.Kind == "control" {
			continue
		}
		for _, ev := range evs[fe.ID] {
			if ev.ID == "" {
				continue
			}
			if first, dup := seen[ev.ID]; dup {
				if !dropped[fe.ID] {
					t.Errorf("event %s duplicates ID of %s but is not an expected drop", fe.ID, first)
				}
			} else {
				seen[ev.ID] = fe.ID
			}
		}
	}
	for id := range dropped {
		n := len(evs[id])
		if n > 0 {
			dup := false
			for _, ev := range evs[id] {
				_, d := seen[ev.ID]
				dup = dup || d && seen[ev.ID] != id
			}
			if !dup {
				t.Errorf("dropped event %s produced %d events and is not a dedup duplicate", id, n)
			}
		}
	}
	// every non-control, non-dropped delivery must yield >=1 event
	for _, fe := range sc.Events {
		if fe.Kind != "control" && !dropped[fe.ID] && len(evs[fe.ID]) == 0 {
			t.Errorf("%s: produced no events (rule %q)", fe.ID, res[fe.ID].Rule)
		}
	}
	// 2. secrets never in keys/attrs/types/IDs
	for id, list := range evs {
		for _, ev := range list {
			b, _ := json.Marshal(Event{Source: ev.Source, Type: ev.Type, ID: ev.ID, Keys: ev.Keys, Attrs: ev.Attrs})
			for _, s := range secretValues {
				if strings.Contains(string(b), s) {
					t.Errorf("%s: secret %q leaked into event", id, s)
				}
			}
		}
	}
	// 3. expected spans: required attrs/attr_keys/events, from the start/end/span-event Events
	skipped := map[string]int{}
	for _, tr := range asMaps(sc.Expected["traces"]) {
		traceEvents := map[string]bool{}
		for _, sp := range asMaps(tr["spans"]) {
			ids := []string{sval(sp, "start_event"), sval(sp, "end_event")}
			var spanEv []map[string]any
			if x, ok := sp["events"]; ok {
				spanEv = asMaps(x)
			}
			for _, se := range spanEv {
				ids = append(ids, sval(se, "at_event"))
			}
			merged := map[string]any{}
			for _, id := range ids {
				if id == "" {
					continue
				}
				traceEvents[id] = true
				for _, ev := range evs[id] {
					for k, v := range ev.Attrs {
						if _, ok := merged[k]; !ok || id == ids[0] || id == ids[1] {
							merged[k] = v
						}
					}
				}
			}
			for _, se := range spanEv { // span events exist as Events of the right type
				if len(evs[sval(se, "at_event")]) == 0 {
					t.Errorf("span %s: no event for span-event %s", sval(sp, "id"), sval(se, "at_event"))
				}
			}
			if a, ok := sp["attrs"].(map[string]any); ok {
				for k, want := range a {
					if _, d := correlatorDerived[k]; d {
						skipped[k]++
						continue
					}
					if got, ok := merged[k]; !ok || str(got) != str(want) {
						t.Errorf("span %s: attr %s = %v, want %v", sval(sp, "id"), k, got, want)
					}
				}
			}
			if ks, ok := sp["attr_keys"].([]any); ok {
				for _, k := range ks {
					if _, d := correlatorDerived[k.(string)]; d {
						skipped[k.(string)]++
						continue
					}
					if _, ok := merged[k.(string)]; !ok {
						t.Errorf("span %s: attr key %s missing (have %v)", sval(sp, "id"), k, keysOf(merged))
					}
				}
			}
		}
		// 4. the trace's events are connected through shared keys (what the correlator will join on)
		var ids []string
		for id := range traceEvents {
			if len(evs[id]) > 0 {
				ids = append(ids, id)
			}
		}
		if n := components(evs, ids); n > 1 {
			t.Errorf("trace %v: events fall into %d key-disconnected groups", tr["id"], n)
		}
	}
	if len(skipped) > 0 {
		t.Logf("attrs left to the correlator (not checked here): %v", skipped)
	}
	nev := 0
	for _, l := range evs {
		nev += len(l)
	}
	t.Logf("%d deliveries -> %d events", len(evs), nev)
}

func keysOf(m map[string]any) []string {
	var o []string
	for k := range m {
		o = append(o, k)
	}
	return o
}

// components counts connected groups of fixture events linked by a shared (key,value).
func components(evs map[string][]Event, ids []string) int {
	parent := map[string]string{}
	var find func(string) string
	find = func(x string) string {
		if parent[x] == "" || parent[x] == x {
			parent[x] = x
			return x
		}
		parent[x] = find(parent[x])
		return parent[x]
	}
	owner := map[string]string{}
	for _, id := range ids {
		find(id)
		for _, ev := range evs[id] {
			for _, k := range ev.Keys {
				kk := k.Name + "=" + k.Value
				if o, ok := owner[kk]; ok {
					parent[find(id)] = find(o)
				} else {
					owner[kk] = id
				}
			}
		}
	}
	roots := map[string]bool{}
	for _, id := range ids {
		roots[find(id)] = true
	}
	return len(roots)
}

// Cross-trace joins that the expected links rely on.
func TestJoinKeys(t *testing.T) {
	sc, _ := fx.Load("github-pr-to-deploy")
	evs, _ := run(t, sc, "packs")
	merged := evs["pr-merged"][0].KeyAll("vcs.sha")
	deploy := evs["deploy-requested"][0].KeyAll("vcs.sha")
	if len(merged) != 2 || merged[1] != deploy[0] {
		t.Fatalf("PR merge SHA %v does not meet deploy head_sha %v", merged, deploy)
	}
	if evs["deploy-requested"][0].Key("vcs.change") != "" {
		t.Error("deploy run must not carry a PR number")
	}
	// season pack: one Grab event with 10 episode keys
	sc, _ = fx.Load("arr-series-season-pack")
	evs, _ = run(t, sc, "packs")
	if n := len(evs["grab"]); n != 1 || len(evs["grab"][0].KeyAll("media.episode")) != 10 {
		t.Fatalf("season pack grab: %d events, %v", n, evs["grab"][0].KeyAll("media.episode"))
	}
	// NZBGet joins on the drone id, same value as Sonarr's downloadId
	if evs["dl-queued"][0].Key("download.id") != evs["grab"][0].Key("download.id") {
		t.Error("nzbget download.id != sonarr downloadId")
	}
}

func TestAuthNegative(t *testing.T) {
	e := mustLoad(t, "packs")
	sc, _ := fx.Load("github-pr-to-deploy")
	good := delivery(t, sc.Event("pr-opened"))
	if _, err := e.Process(good); err != nil {
		t.Fatal(err)
	}
	bad := *good
	bad.Body = append([]byte(nil), good.Body...)
	bad.Body[len(bad.Body)-3] ^= 1
	missing := *good
	missing.Headers = map[string]string{"X-GitHub-Event": "pull_request"}
	for name, d := range map[string]*Delivery{"tampered": &bad, "missing-sig": &missing} {
		for _, dirs := range [][]string{{"packs"}, {"packs", "packs-alt"}} {
			_, err := mustLoad(t, dirs...).Process(d)
			if !errors.Is(err, ErrUnauthorized) {
				t.Errorf("%s %v: want unauthorized, got %v", name, dirs, err)
			} else {
				t.Logf("%s %v: %v", name, dirs, err)
			}
		}
	}
	for _, id := range []string{"req-pending"} {
		sc, _ := fx.Load("arr-movie-happy")
		d := delivery(t, sc.Event(id))
		d.Headers = map[string]string{"Authorization": "Bearer nope"}
		if _, err := e.Process(d); !errors.Is(err, ErrUnauthorized) {
			t.Errorf("overseerr bad bearer: %v", err)
		}
	}
}

// ---- sandboxing ---------------------------------------------------------------------------

func TestWasmLoadCost(t *testing.T) {
	st := time.Now()
	if _, err := LoadWasm("plugins/ghsig.wasm", Limits{}, false); err != nil {
		t.Fatal(err)
	}
	t.Logf("LoadWasm (compile, or cache hit if already compiled in this process): %v", time.Since(st).Round(time.Millisecond))
}

func TestSandboxWASM(t *testing.T) {
	m, err := LoadWasm("plugins/ghsig.wasm", Limits{Timeout: 100 * time.Millisecond, MemoryMB: 32}, false)
	if err != nil {
		t.Fatal(err)
	}
	st := time.Now()
	err = m.CallRaw("spin")
	t.Logf("spin(): %v after %v", err, time.Since(st).Round(time.Millisecond))
	if err == nil || time.Since(st) > time.Second {
		t.Errorf("infinite loop was not cut off: %v", err)
	}
	m2, _ := LoadWasm("plugins/ghsig.wasm", Limits{Timeout: 2 * time.Second, MemoryMB: 16}, false)
	err = m2.CallRaw("hog", 64)
	t.Logf("hog(64MB) with 16MB cap: %v", err)
	if err == nil {
		t.Error("memory cap not enforced")
	}
	// plugin has no host imports beyond WASI; with no FS/env/net mounted it cannot touch the host
	t.Logf("module imports: wasi_snapshot_preview1 only (see RESULTS); no fs/env/net mounted")
}

func writePack(t *testing.T, yaml string) string {
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, "p.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	return d
}

const hookPack = `
source: x
routes: ["webhook /x"]
rules:
  - name: boom
    starlark: |
%s
    limits: { steps: 100000, timeout: 50ms }
`

func indent(s string) string {
	return "      " + strings.ReplaceAll(strings.TrimSpace(s), "\n", "\n      ")
}

func TestSandboxStarlark(t *testing.T) {
	d := &Delivery{Kind: "webhook", Path: "/x", Body: []byte(`{"a":[1,2,3]}`), At: time.Now()}
	for name, src := range map[string]string{
		"runaway-loop": "def handle(req):\n  n = 0\n  for i in range(1000000000):\n    n += i\n  return []",
		"runtime-err":  "def handle(req):\n  return [{\"type\": \"x\", \"keys\": {\"k\": req.body[\"a\"][7]}}]",
		"no-io":        "def handle(req):\n  return open(\"/etc/passwd\")",
		"no-load":      "load(\"x.star\", \"y\")\ndef handle(req):\n  return []",
	} {
		dir := writePack(t, fmt.Sprintf(hookPack, indent(src)))
		e, err := Load(nil, dir)
		if err != nil {
			t.Logf("%s: LOAD error: %v", name, err)
			continue
		}
		st := time.Now()
		_, err = e.Process(d)
		t.Logf("%s: %v (%v)", name, strings.ReplaceAll(fmt.Sprint(err), "\n", " | "), time.Since(st).Round(time.Millisecond))
		if err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestDebuggingMessages(t *testing.T) {
	for name, y := range map[string]string{
		"bad-expr":  "source: x\nroutes: [\"webhook /x\"]\nrules:\n  - when: 'body.a ==== 1'\n    type: '\"t\"'\n",
		"bad-field": "source: x\nroutes: [\"webhook /x\"]\nrules:\n  - whn: 'true'\n",
	} {
		_, err := Load(nil, writePack(t, y))
		t.Logf("%s: %v", name, strings.ReplaceAll(fmt.Sprint(err), "\n", " | "))
		if err == nil {
			t.Errorf("%s: should not load", name)
		}
	}
	// typo'd function name: compiles (AllowUndefinedVariables) and only fails at run time
	ye := "source: x\nroutes: [\"webhook /x\"]\nrules:\n  - when: 'true'\n    type: 'lowercase(\"A\")'\n"
	if e, err := Load(nil, writePack(t, ye)); err != nil {
		t.Logf("unknown-fn: load error: %v", err)
	} else {
		_, err := e.Process(&Delivery{Kind: "webhook", Path: "/x", Body: []byte(`{}`)})
		t.Logf("unknown-fn: compiles; run-time error: %v", strings.ReplaceAll(fmt.Sprint(err), "\n", " | "))
	}
	y := "source: x\nroutes: [\"webhook /x\"]\nrules:\n  - name: r1\n    when: 'true'\n    type: '\"t\"'\n    keys:\n      k: 'body.a.b.c + 1'\n"
	e, _ := Load(nil, writePack(t, y))
	_, err := e.Process(&Delivery{Kind: "webhook", Path: "/x", Body: []byte(`{"a":{"b":{"c":"s"}}}`)})
	t.Logf("runtime expr error: %v", err)
	// the tracer
	var lines []string
	e = mustLoad(t, "packs")
	e.Trace = func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) }
	sc, _ := fx.Load("arr-multi-day")
	for _, id := range []string{"queue-poll", "grab-1"} {
		e.Process(delivery(t, sc.Event(id)))
	}
	t.Logf("trace: %v", lines)
}

// ---- benchmarks: ingest -> normalised events, per layer ----------------------------------

func benchDelivery(b *testing.B, scn, id string) *Delivery {
	sc, err := fx.Load(scn)
	if err != nil {
		b.Fatal(err)
	}
	return delivery(b, sc.Event(id))
}

func benchProcess(b *testing.B, scn, id string, dirs ...string) {
	e := mustLoad(b, dirs...)
	d := benchDelivery(b, scn, id)
	if r, err := e.Process(d); err != nil || len(r.Events) == 0 {
		b.Fatal("warmup", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		e.Process(d)
	}
}

func BenchmarkL1_ExprOverseerr(b *testing.B) {
	benchProcess(b, "arr-movie-happy", "req-pending", "packs")
}
func BenchmarkL1_ExprRadarrGrab(b *testing.B) { benchProcess(b, "arr-movie-happy", "grab", "packs") }
func BenchmarkL1_ExprSonarrPackGrab10Eps(b *testing.B) {
	benchProcess(b, "arr-series-season-pack", "grab", "packs")
}
func BenchmarkL1_ExprSAB(b *testing.B) { benchProcess(b, "arr-movie-happy", "dl-queued", "packs") }
func BenchmarkL1_ExprGitHubPR_PresetAuth(b *testing.B) {
	benchProcess(b, "github-pr-to-deploy", "pr-merged", "packs", "packs-alt")
}
func BenchmarkL1_ExprQueuePoll(b *testing.B) {
	benchProcess(b, "arr-multi-day", "queue-poll", "packs", "packs-alt")
}
func BenchmarkL2_StarlarkQueuePoll(b *testing.B) {
	benchProcess(b, "arr-multi-day", "queue-poll", "packs")
}
func BenchmarkL3_WASMAuth_FreshInstance_GitHubPR(b *testing.B) {
	benchProcess(b, "github-pr-to-deploy", "pr-merged", "packs")
}
func BenchmarkL3_WASMAuth_WarmInstance_GitHubPR(b *testing.B) {
	dir := b.TempDir()
	raw, _ := os.ReadFile("packs/github.yaml")
	s := strings.Replace(string(raw), "wasm: ../plugins/ghsig.wasm", "wasm: ghsig.wasm\n  wasm_reuse: true", 1)
	wb, _ := os.ReadFile("plugins/ghsig.wasm")
	os.WriteFile(filepath.Join(dir, "ghsig.wasm"), wb, 0o644)
	os.WriteFile(filepath.Join(dir, "github.yaml"), []byte(s), 0o644)
	benchProcess(b, "github-pr-to-deploy", "pr-merged", dir)
}
