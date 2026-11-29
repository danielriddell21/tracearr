package netcap

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/danielriddell21/tracearr/prototypes/fixtures"
)

type expSpan struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Parent      *string        `json:"parent"`
	ParentAlt   []string       `json:"parent_alternatives"`
	StartEvent  string         `json:"start_event"`
	EndEvent    string         `json:"end_event"`
	Attrs       map[string]any `json:"attrs"`
	Optional    bool           `json:"optional"`
	Events      []struct {
		Name    string         `json:"name"`
		AtEvent string         `json:"at_event"`
		Attrs   map[string]any `json:"attrs"`
	} `json:"events"`
}

type expected struct {
	Traces []struct {
		ID    string    `json:"id"`
		Spans []expSpan `json:"spans"`
	} `json:"traces"`
	Dropped []string `json:"dropped_events"`
	Secrets []string `json:"secrets_must_not_leak"`
}

func loadH(t *testing.T) (*fixtures.Scenario, expected) {
	t.Helper()
	sc, err := fixtures.Load("network-arr-grab")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(sc.Expected)
	var exp expected
	if err := json.Unmarshal(raw, &exp); err != nil {
		t.Fatal(err)
	}
	return sc, exp
}

// runH feeds every fixture-h exchange through the engine in delivery order.
// It returns all events, and events per fixture event id.
func runH(t *testing.T, sc *fixtures.Scenario) (*Engine, []fixtures.Event, map[string][]fixtures.Event, []string) {
	eng := NewEngine()
	var all []fixtures.Event
	per := map[string][]fixtures.Event{}
	var evidence []string // what a tap would log: scrubbed URL + headers
	for _, fe := range sc.Events {
		x, err := FromFixture(fe)
		if err != nil {
			t.Fatal(err)
		}
		evs := eng.Process(x)
		per[fe.ID] = evs
		all = append(all, evs...)
		hb, _ := json.Marshal(ScrubHeaders(x.Req.Headers))
		evidence = append(evidence, ScrubURL(x.Req.URL), string(hb), string(ScrubJSON(x.Req.Body)), string(ScrubJSON(x.Resp.Body)))
	}
	return eng, all, per, evidence
}

func TestFixtureH_NetworkArrGrab(t *testing.T) {
	sc, exp := loadH(t)
	eng, all, per, evidence := runH(t, sc)
	spans := Join(all)
	for _, e := range all {
		t.Logf("event %-28s %s keys=%v", e.Type, e.Time.Format(time.RFC3339), e.Keys)
	}
	byName := map[string]*LogicalSpan{}
	for _, s := range spans {
		p := "(root)"
		if s.Parent != nil {
			p = s.Parent.Name
		}
		t.Logf("span %-20s trace=%-22s parent=%-18s %s -> %s", s.Name, s.Trace, p, s.Start.Format(time.TimeOnly), s.End.Format(time.TimeOnly))
		byName[s.Name] = s
	}

	// span count: T1 has 3, T2 (optional) has 1 -> we emit it.
	if len(spans) != 4 {
		t.Errorf("span count = %d, want 4 (3 in T1 + optional T2)", len(spans))
	}
	traceOf := map[string]string{}
	for _, tr := range exp.Traces {
		roleName := map[string]string{}
		for _, es := range tr.Spans {
			roleName[es.ID] = es.Name
		}
		for _, es := range tr.Spans {
			s := byName[es.Name]
			if s == nil {
				if !es.Optional {
					t.Errorf("%s/%s: missing span %s", tr.ID, es.ID, es.Name)
				}
				continue
			}
			// trace membership
			if prev, ok := traceOf[tr.ID]; ok && prev != s.Trace {
				t.Errorf("%s/%s: in trace %s, want same trace as %s", tr.ID, es.ID, s.Trace, prev)
			}
			traceOf[tr.ID] = s.Trace
			// parent
			want := []string{}
			if es.Parent != nil {
				want = append(want, roleName[*es.Parent])
				for _, a := range es.ParentAlt {
					want = append(want, roleName[a])
				}
			}
			got := ""
			if s.Parent != nil {
				got = s.Parent.Name
			}
			if (len(want) == 0) != (got == "") || (got != "" && !contains(want, got)) {
				t.Errorf("%s/%s: parent %q, want one of %v", tr.ID, es.ID, got, want)
			}
			// timestamps from `at`
			if st := sc.Event(es.StartEvent).At; !s.Start.Equal(st) {
				t.Errorf("%s/%s: start %v want %v", tr.ID, es.ID, s.Start, st)
			}
			endAt := sc.Event(es.EndEvent).At
			if es.Name == "download.transfer" {
				// Variation (allowed by the fixture note): end = history.completed
				// from the body (19:53:34), which is <= the poll's capture time.
				if want := time.Date(2026, 11, 22, 19, 53, 34, 0, time.UTC); !s.End.Equal(want) || s.End.After(endAt) {
					t.Errorf("download end %v, want history.completed %v (<= %v)", s.End, want, endAt)
				}
			} else if !s.End.Equal(endAt) {
				t.Errorf("%s/%s: end %v want %v", tr.ID, es.ID, s.End, endAt)
			}
			// attrs
			for k, v := range es.Attrs {
				if fmt.Sprint(s.Attrs[k]) != fmt.Sprint(v) {
					t.Errorf("%s/%s: attr %s = %v, want %v", tr.ID, es.ID, k, s.Attrs[k], v)
				}
			}
			// span events
			for _, ee := range es.Events {
				found := false
				for _, ev := range s.Events {
					if ev.Time.Equal(sc.Event(ee.AtEvent).At) {
						found = true
						for k, v := range ee.Attrs {
							if fmt.Sprint(ev.Attrs[k]) != fmt.Sprint(v) {
								t.Errorf("%s/%s event %s: %s=%v want %v", tr.ID, es.ID, ee.Name, k, ev.Attrs[k], v)
							}
						}
					}
				}
				if !found {
					t.Errorf("%s/%s: missing span event %s at %s", tr.ID, es.ID, ee.Name, ee.AtEvent)
				}
			}
		}
	}
	if traceOf["T1"] == traceOf["T2"] {
		t.Errorf("unrelated addurl joined T1")
	}
	// dropped events produce nothing
	for _, id := range exp.Dropped {
		if len(per[id]) != 0 {
			t.Errorf("dropped event %s produced %v", id, per[id])
		}
	}
	if len(per["ov-lookup"]) != 0 {
		t.Errorf("lookup should produce no event")
	}
	// secrets: neither in events nor in the scrubbed evidence dump
	blob, _ := json.Marshal(all)
	for _, s := range exp.Secrets {
		if strings.Contains(string(blob), s) {
			t.Errorf("secret %s leaked into events", s)
		}
		for _, ev := range evidence {
			if strings.Contains(ev, s) {
				t.Errorf("secret %s leaked into evidence: %s", s, ev)
			}
		}
	}
	if eng.State.Leaks != 0 {
		t.Errorf("taint check fired %d times: extraction is not allow-list clean", eng.State.Leaks)
	}
}

// Restarting the engine loses poll-diff state: the next history poll would
// re-emit the completion. Documented, not fixed (persist State.done).
func TestFixtureH_RestartReemitsHistory(t *testing.T) {
	sc, _ := loadH(t)
	x, _ := FromFixture(sc.Event("sab-history"))
	e1 := NewEngine()
	if n := len(e1.Process(x)); n != 1 {
		t.Fatalf("first history poll: %d events", n)
	}
	if n := len(e1.Process(x)); n != 0 {
		t.Fatalf("same engine re-poll: %d events, want 0", n)
	}
	e2 := NewEngine() // "restart" without persisted state
	if n := len(e2.Process(x)); n != 1 {
		t.Fatalf("after restart: %d events", n)
	}
	t.Log("after restart without persisted diff state the completion is re-emitted once (consumer must dedup by Event.ID)")
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}
