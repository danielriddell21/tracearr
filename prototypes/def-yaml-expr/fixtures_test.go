package proto

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/danielriddell21/tracearr/prototypes/def-yaml-expr/def"
	"github.com/danielriddell21/tracearr/prototypes/def-yaml-expr/engines/celeng"
	"github.com/danielriddell21/tracearr/prototypes/def-yaml-expr/engines/expreng"
	"github.com/danielriddell21/tracearr/prototypes/fixtures"
)

// fake, documented fixture credentials (fixtures/README.md)
var secrets = map[string]string{
	"OVERSEERR_TOKEN":       "overseerr-fixture-token",
	"ARR_USER":              "tracearr",
	"ARR_PASS":              "arr-fixture-pass",
	"SCRIPT_TOKEN":          "script-fixture-token",
	"GITHUB_WEBHOOK_SECRET": fixtures.GitHubSecret,
}

func secret(n string) string { return secrets[n] }

type engineCase struct {
	name string
	eng  def.Engine
}

func engines() []engineCase {
	return []engineCase{{"cel", celeng.New()}, {"expr", expreng.New()}}
}

func loadPack(t testing.TB, e engineCase) *def.Set {
	t.Helper()
	set, err := def.LoadDir("packs/"+e.name, e.eng, secret)
	if err != nil {
		t.Fatalf("load packs/%s: %v", e.name, err)
	}
	return set
}

func model(set *def.Set, name string) *def.Model {
	for _, m := range set.Models {
		if m.Name == name {
			return m
		}
	}
	return nil
}

func delivery(e fixtures.FixtureEvent) def.Delivery {
	b, err := e.WireBody()
	if err != nil {
		panic(err)
	}
	return def.Delivery{Kind: e.Kind, Path: e.Path, Headers: e.Headers, Body: b, At: e.At}
}

// run feeds a scenario through the pack in delivery order.
// perFixture[id] = indexes into all (the flat Event list) produced by that fixture event.
type result struct {
	all        []fixtures.Event
	perFixture map[string][]int
	fixtureOf  []string
}

func run(t *testing.T, set *def.Set, sc *fixtures.Scenario) result {
	t.Helper()
	r := result{perFixture: map[string][]int{}}
	for _, fe := range sc.Events {
		if fe.Kind == fixtures.KindControl {
			continue // definitions are stateless: restart is a no-op here (see RESULTS.md)
		}
		evs, err := set.Handle(delivery(fe))
		if err != nil {
			t.Errorf("%s/%s: %v", sc.Name, fe.ID, err)
			continue
		}
		for _, ev := range evs {
			r.perFixture[fe.ID] = append(r.perFixture[fe.ID], len(r.all))
			r.all = append(r.all, ev)
			r.fixtureOf = append(r.fixtureOf, fe.ID)
		}
	}
	return r
}

var scenarios = []struct{ letter, name, model string }{
	{"a", "arr-movie-happy", "arr"},
	{"b", "arr-series-season-pack", "arr"},
	{"c", "arr-upgrade", "arr"},
	{"d", "arr-restart-midflow", "arr"},
	{"e", "arr-out-of-order-dup", "arr"},
	{"f", "arr-multi-day", "arr"},
	{"g", "github-pr-to-deploy", "github"},
}

// Expected attrs that a definition cannot know because they are correlator
// output (attempt counting, upgrade detection, cross-event copies).
var correlatorOwned = map[string]string{
	"media.attempt":        "attempt counter is correlation state",
	"media.upgrade_reason": "upgrade detection is correlation logic",
	"media.imdb_id":        "request span attr copied by the correlator from a later Radarr event; Overseerr payload has no imdb id",
}

func attrString(v any) string {
	switch x := v.(type) {
	case []string:
		return strings.Join(x, ",")
	case float64:
		return def.Str(x)
	}
	return fmt.Sprint(v)
}

func TestFixtures(t *testing.T) {
	for _, ec := range engines() {
		set := loadPack(t, ec)
		for _, sn := range scenarios {
			sn, ec := sn, ec
			t.Run(ec.name+"/"+sn.letter+"-"+sn.name, func(t *testing.T) {
				sc, err := fixtures.Load(sn.name)
				if err != nil {
					t.Fatal(err)
				}
				checkScenario(t, set, sc, sn.letter, sn.model)
			})
		}
	}
}

func checkScenario(t *testing.T, set *def.Set, sc *fixtures.Scenario, letter, modelName string) {
	r := run(t, set, sc)
	exp := sc.Expected
	asStrings := func(v any) []string {
		var out []string
		for _, x := range v.([]any) {
			out = append(out, x.(string))
		}
		return out
	}

	// 1. dropped events produce nothing (or only duplicates of an earlier ID); everything else produces >= 1 Event.
	dropped := map[string]bool{}
	if v, ok := exp["dropped_events"]; ok {
		for _, id := range asStrings(v) {
			dropped[id] = true
		}
	}
	seen := map[string]bool{}
	for _, fe := range sc.Events {
		if fe.Kind == fixtures.KindControl {
			continue
		}
		idx := r.perFixture[fe.ID]
		if dropped[fe.ID] {
			for _, i := range idx {
				if r.all[i].ID == "" || !seen[r.all[i].ID] {
					t.Errorf("event %s should be dropped/duplicate but produced fresh Event %s", fe.ID, r.all[i].Type)
				}
			}
		} else if len(idx) == 0 {
			t.Errorf("event %s produced no Event", fe.ID)
		}
		for _, i := range idx {
			seen[r.all[i].ID] = true
		}
		// event time is the fixture `at`
		for _, i := range idx {
			if !r.all[i].Time.Equal(fe.At) {
				t.Errorf("event %s: Time %v != at %v", fe.ID, r.all[i].Time, fe.At)
			}
		}
	}

	// 2. emit through the sanity key-join model
	m := model(set, modelName)
	if m == nil {
		t.Fatalf("no TraceModel %q", modelName)
	}
	em, err := m.Emit(r.all)
	if err != nil {
		t.Fatal(err)
	}

	// 3. span name+kind multiset vs expected (non-optional spans)
	type spanExp struct {
		trace, id, name, kind string
		start, end            string
		attrs                 map[string]any
		attrKeys              []string
		optional              bool
	}
	var want []spanExp
	for _, tr := range exp["traces"].([]any) {
		tm := tr.(map[string]any)
		for _, s := range tm["spans"].([]any) {
			sm := s.(map[string]any)
			se := spanExp{trace: tm["id"].(string), id: sm["id"].(string), name: sm["name"].(string), kind: sm["kind"].(string)}
			se.start, _ = sm["start_event"].(string)
			se.end, _ = sm["end_event"].(string)
			se.optional, _ = sm["optional"].(bool)
			se.attrs, _ = sm["attrs"].(map[string]any)
			if v, ok := sm["attr_keys"]; ok {
				se.attrKeys = asStrings(v)
			}
			want = append(want, se)
		}
	}
	var wantNames, gotNames []string
	for _, w := range want {
		if !w.optional {
			wantNames = append(wantNames, w.name+"|"+w.kind)
		}
	}
	for _, tr := range em.Traces {
		for _, s := range tr.Spans {
			gotNames = append(gotNames, s.Name+"|"+s.Kind)
		}
	}
	sort.Strings(wantNames)
	sort.Strings(gotNames)
	if letter == "c" {
		// KNOWN DEVIATION: attempt splitting (2 traces) is correlation logic. The key-join
		// emitter sees one tmdb group, so we expect exactly one fewer root.
		if len(em.Traces) != 1 {
			t.Errorf("c: key-join emitter should see 1 group, got %d", len(em.Traces))
		}
		wantNames = removeOne(wantNames, "media.request|SERVER")
	} else if got, w := len(em.Traces), len(exp["traces"].([]any)); got != w {
		t.Errorf("traces: got %d want %d", got, w)
	}
	if strings.Join(gotNames, ";") != strings.Join(wantNames, ";") {
		t.Errorf("span names/kinds differ\n got  %v\n want %v", gotNames, wantNames)
	}

	// 4. expected links
	if links, _ := exp["links"].([]any); len(links) > 0 && letter != "c" {
		uniq := map[def.LinkOut]bool{}
		for _, l := range em.Links {
			uniq[l] = true
		}
		if len(uniq) != len(links) {
			t.Errorf("links: got %d want %d", len(uniq), len(links))
		}
	}

	// 5. dedup count
	wantDedup := 0
	for id := range dropped {
		if strings.HasSuffix(id, "-dup") {
			wantDedup++
		}
	}
	if len(em.Deduped) != wantDedup {
		t.Errorf("deduped %d events, want %d", len(em.Deduped), wantDedup)
	}

	// 6. attrs / attr_keys of each non-optional expected span must be on the union of its start/end events' attrs
	for _, w := range want {
		if w.optional {
			continue
		}
		union := map[string]any{}
		for _, ref := range []string{w.start, w.end} {
			for _, i := range r.perFixture[ref] {
				for k, v := range r.all[i].Attrs {
					union[k] = v // later event (end) wins, like a span attribute update
				}
			}
		}
		for k, v := range w.attrs {
			if _, own := correlatorOwned[k]; own {
				continue
			}
			got, ok := union[k]
			if !ok {
				t.Errorf("span %s.%s: attr %s missing (events %s,%s)", w.trace, w.id, k, w.start, w.end)
			} else if attrString(got) != attrString(v) {
				t.Errorf("span %s.%s: attr %s = %v, want %v", w.trace, w.id, k, got, v)
			}
		}
		for _, k := range w.attrKeys {
			if _, own := correlatorOwned[k]; own {
				continue
			}
			if _, ok := union[k]; !ok {
				t.Errorf("span %s.%s: attr key %s missing (events %s,%s)", w.trace, w.id, k, w.start, w.end)
			}
		}
	}

	// 7. secrets never in keys/attrs (Raw is allowed to hold the payload; it is debug-only per contract)
	hdrSecrets := []string{}
	for _, v := range secrets {
		hdrSecrets = append(hdrSecrets, v)
	}
	hdrSecrets = append(hdrSecrets, "dHJhY2VhcnI6", "5ab0f1c2d3e4f5a6b7c8d9e0f1a2b3c4", "@example.com")
	for _, ev := range r.all {
		c := ev
		c.Raw = nil
		b, _ := json.Marshal(c)
		for _, s := range hdrSecrets {
			if strings.Contains(string(b), s) {
				t.Errorf("event %s leaks %q into keys/attrs", ev.Type, s)
			}
		}
	}
}

func removeOne(s []string, x string) []string {
	for i, v := range s {
		if v == x {
			return append(append([]string{}, s[:i]...), s[i+1:]...)
		}
	}
	return s
}
