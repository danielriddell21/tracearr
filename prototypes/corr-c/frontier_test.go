package corrc

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/danielriddell21/tracearr/prototypes/fixtures"
)

// The "how stateless can it be" frontier. Each case removes one piece of state (or perturbs delivery) and
// records, per fixture, whether the output still matches expected.json. Output is a table in the test log;
// the assertions pin the documented result so a behaviour change fails the test.

func verdict(sc *fixtures.Scenario, o runOpts, t testing.TB) (bool, string) {
	col, _ := run(t, sc, o)
	p, _ := Check(sc, col)
	if len(p) == 0 {
		return true, ""
	}
	return false, fmt.Sprintf("%d problems; first: %s", len(p), p[0])
}

func moveAfter(evs []fixtures.FixtureEvent, id, after string) []fixtures.FixtureEvent {
	var mv fixtures.FixtureEvent
	var rest []fixtures.FixtureEvent
	for _, e := range evs {
		if e.ID == id {
			mv = e
		} else {
			rest = append(rest, e)
		}
	}
	var out []fixtures.FixtureEvent
	for _, e := range rest {
		out = append(out, e)
		if e.ID == after {
			out = append(out, mv)
		}
	}
	return out
}

type ablation struct {
	Name string
	O    runOpts
	// Want maps scenario letter -> expected pass. Missing letters are only logged.
	Want map[string]bool
}

func TestFrontierAblations(t *testing.T) {
	all := Features{NoDedup: true, NoAlias: true, NoStarts: true, NoAttempt: true, NoAmend: true}
	cases := []ablation{
		{"full model", runOpts{}, map[string]bool{"a": true, "b": true, "c": true, "d": true, "e": true, "f": true, "g": true}},
		{"-dedup (no dd/ set)", runOpts{F: Features{NoDedup: true}}, map[string]bool{"a": true, "e": true}},
		{"-alias (no al/ table)", runOpts{F: Features{NoAlias: true}}, map[string]bool{"a": false, "b": false, "d": false, "e": false, "g": false}},
		{"-start times (no ph/ start stored)", runOpts{F: Features{NoStarts: true}}, map[string]bool{"a": false, "g": false}},
		{"-attempt counter", runOpts{F: Features{NoAttempt: true}}, map[string]bool{"a": true, "c": false}},
		{"-amend (no re-emit)", runOpts{F: Features{NoAmend: true}}, map[string]bool{"f": false}},
		{"state wiped at restart (d only)", runOpts{WipeState: true}, map[string]bool{"d": false}},
		{"ALL removed (pure stateless)", runOpts{F: all}, map[string]bool{"a": false, "b": false, "c": false, "e": false, "g": false}},
	}
	for _, c := range cases {
		var row []string
		for _, s := range scenarios {
			sc := load(t, s.Name)
			ok, why := verdict(sc, c.O, t)
			mark := "pass"
			if !ok {
				mark = "FAIL"
			}
			row = append(row, s.L+"="+mark)
			if w, has := c.Want[s.L]; has && w != ok {
				t.Errorf("%s / %s: pass=%v, documented %v (%s)", c.Name, s.L, ok, w, why)
			}
			if !ok {
				t.Logf("  [%s] %s: %s", c.Name, s.L, why)
			}
		}
		t.Logf("%-38s %s", c.Name, strings.Join(row, " "))
	}
}

func TestFrontierOrdering(t *testing.T) {
	type c struct {
		Name    string
		Scn     string
		Reorder func([]fixtures.FixtureEvent) []fixtures.FixtureEvent
		F       Features
		Want    bool
	}
	grabAfterAll := func(e []fixtures.FixtureEvent) []fixtures.FixtureEvent { return moveAfter(e, "grab", "dl-done") }
	grabBeforeReq := func(e []fixtures.FixtureEvent) []fixtures.FixtureEvent {
		// grab+queued+done delivered before the Overseerr request (Radarr-first is common: request webhook lags)
		var out []fixtures.FixtureEvent
		var late []fixtures.FixtureEvent
		for _, x := range e {
			if x.Source == "overseerr" && x.ID != "req-available" {
				late = append(late, x)
			}
		}
		for _, x := range e {
			if !(x.Source == "overseerr" && x.ID != "req-available") {
				out = append(out, x)
			}
		}
		// put request events after dl-done but before import
		res := []fixtures.FixtureEvent{}
		for _, x := range out {
			res = append(res, x)
			if x.ID == "dl-done" {
				res = append(res, late...)
			}
		}
		return res
	}
	importBeforeDone := func(e []fixtures.FixtureEvent) []fixtures.FixtureEvent { return moveAfter(e, "import", "dl-queued") }
	availBeforeImport := func(e []fixtures.FixtureEvent) []fixtures.FixtureEvent {
		return moveAfter(e, "req-available", "dl-done")
	}
	grab2BeforeImport1 := func(e []fixtures.FixtureEvent) []fixtures.FixtureEvent { return moveAfter(e, "import-1", "grab-2") }
	dupLate := func(e []fixtures.FixtureEvent) []fixtures.FixtureEvent {
		return moveAfter(e, "grab-dup", "req-available")
	}
	checkSuiteFirst := func(e []fixtures.FixtureEvent) []fixtures.FixtureEvent {
		return moveAfter(e, "checksuite-completed", "pr-opened")
	}
	deployFirst := func(e []fixtures.FixtureEvent) []fixtures.FixtureEvent {
		return moveAfter(e, "pr-merged", "deploy-completed")
	}
	cs := []c{
		{"a: grab delivered after dl-done (parked phase)", "arr-movie-happy", grabAfterAll, Features{}, true},
		{"a: request webhook lags until after dl-done (radarr opens orphan root first)", "arr-movie-happy", grabBeforeReq, Features{}, false},
		{"a: radarr import before sab dl-done", "arr-movie-happy", importBeforeDone, Features{}, false},
		{"a: req-available before radarr import (terminal first)", "arr-movie-happy", availBeforeImport, Features{}, true},
		{"c: upgrade grab before previous import (attempt not closed)", "arr-upgrade", grab2BeforeImport1, Features{}, false},
		{"e: duplicate grab arriving AFTER root close, dedup on", "arr-out-of-order-dup", dupLate, Features{}, true},
		{"g: check_suite before ci-requested", "github-pr-to-deploy", checkSuiteFirst, Features{}, true},
		{"g: deploy completes before PR-merged is seen (link lost)", "github-pr-to-deploy", deployFirst, Features{}, false},
	}
	for _, x := range cs {
		sc := load(t, x.Scn)
		ok, why := verdict(sc, runOpts{Reorder: x.Reorder, F: x.F}, t)
		t.Logf("%-80s pass=%v %s", x.Name, ok, why)
		if ok != x.Want {
			t.Errorf("%s: pass=%v want %v (%s)", x.Name, ok, x.Want, why)
		}
	}
}

// A duplicate Grab delivered after the root closed: spans are unchanged either way (phase "first one wins"),
// but without the dedup set root.open starts a phantom attempt 2 that never closes.
func TestFrontierLateDup(t *testing.T) {
	sc := load(t, "arr-out-of-order-dup")
	dupLate := func(e []fixtures.FixtureEvent) []fixtures.FixtureEvent {
		return moveAfter(e, "grab-dup", "req-available")
	}
	for _, nd := range []bool{false, true} {
		col, eng := run(t, sc, runOpts{Reorder: dupLate, F: Features{NoDedup: nd}})
		var st wfState
		eng.Store.Get("wf/movie:1184918", &st)
		p, _ := Check(sc, col)
		t.Logf("NoDedup=%v: spans ok=%v attempt counter=%d open=%v", nd, len(p) == 0, st.Attempt, st.Open)
		want := 1
		if nd {
			want = 2
		}
		if len(p) != 0 || st.Attempt != want {
			t.Errorf("NoDedup=%v: problems=%v attempt=%d want %d", nd, p, st.Attempt, want)
		}
	}
}

func TestFrontierReplicas(t *testing.T) {
	type c struct {
		Name string
		O    runOpts
		Want map[string]bool
	}
	cs := []c{
		{"2 replicas, shared store, round-robin (sequential)", runOpts{Replicas: 2, Shared: true}, map[string]bool{"a": true, "b": true, "c": true, "e": true, "f": true, "g": true}},
		{"2 replicas, separate stores, round-robin", runOpts{Replicas: 2}, map[string]bool{"a": false, "b": false}},
		{"3 replicas, separate stores, one replica per source (sticky by webhook URL)", runOpts{Replicas: 3, ByKey: true}, map[string]bool{"a": false, "b": false}},
	}
	for _, x := range cs {
		var row []string
		for _, s := range scenarios {
			if s.L == "d" {
				continue
			}
			sc := load(t, s.Name)
			ok, why := verdict(sc, x.O, t)
			row = append(row, fmt.Sprintf("%s=%v", s.L, ok))
			if w, has := x.Want[s.L]; has && w != ok {
				t.Errorf("%s/%s pass=%v documented %v (%s)", x.Name, s.L, ok, w, why)
			}
		}
		t.Logf("%-55s %s", x.Name, strings.Join(row, " "))
	}
}

// Real concurrency on a shared store with no transactions: 10 per-episode imports hit 3 replicas at once.
// Read-modify-write on ph/grab/<id> (the Items list) loses updates, so the grab/root sometimes never close.
func TestFrontierConcurrentRMW(t *testing.T) {
	sc := load(t, "arr-series-season-pack")
	closed, trials := 0, 150
	for i := 0; i < trials; i++ {
		col := NewCollector()
		st := NewMemStore()
		var engs []*Engine
		for r := 0; r < 3; r++ {
			engs = append(engs, NewEngine("tracearr-proto", allRules(), st, col))
		}
		var pre, imports []Event
		for _, fe := range sc.Events {
			cs, _ := Adapt(fe)
			if strings.HasPrefix(fe.ID, "import-") {
				imports = append(imports, cs...)
			} else if fe.ID != "req-available" {
				pre = append(pre, cs...)
			}
		}
		for _, ev := range pre {
			engs[0].Process(ev)
		}
		var wg sync.WaitGroup
		for j, ev := range imports {
			wg.Add(1)
			go func() { defer wg.Done(); engs[j%3].Process(ev) }()
		}
		wg.Wait()
		for _, r := range col.Spans() {
			if r.Name == "sonarr.grab" {
				closed++
			}
		}
	}
	t.Logf("concurrent imports on shared store: grab span emitted in %d/%d trials", closed, trials)
	if closed == trials {
		t.Log("no lost update observed in this run (race is timing dependent)")
	}

}
