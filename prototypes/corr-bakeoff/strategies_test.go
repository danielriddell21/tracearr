package bakeoff

import (
	"strings"
	"testing"
	"time"

	"github.com/danielriddell21/tracearr/prototypes/corr-bakeoff/core"
	fx "github.com/danielriddell21/tracearr/prototypes/fixtures"
)

// reassemble maps anchor / linked output back to the logical shape expected.json describes.
func reassemble(spans []core.SpanRec) []core.SpanRec {
	anchors := map[string]core.SpanRec{}
	for _, s := range spans {
		if s.Attrs["tracearr.anchor"] == true {
			anchors[s.SpanID] = s
		}
	}
	summaryOf := map[string]core.SpanRec{}
	for _, s := range spans {
		if _, ok := anchors[s.ParentID]; ok && strings.HasSuffix(s.Name, ".complete") {
			summaryOf[s.ParentID] = s
		}
	}
	var out []core.SpanRec
	for _, s := range spans {
		if an, ok := anchors[s.SpanID]; ok {
			sm, done := summaryOf[s.SpanID]
			if !done {
				out = append(out, s) // still open: the anchor is all there is
				continue
			}
			root := sm
			root.SpanID, root.ParentID = an.SpanID, ""
			root.Name = strings.TrimSuffix(sm.Name, ".complete")
			root.Kind = an.Kind
			var final []core.Link
			for _, l := range sm.Links {
				if l.Attrs["tracearr.link"] != nil {
					continue // strategy-internal link to a segment
				}
				final = append(final, l)
			}
			root.Links = final
			out = append(out, root)
			continue
		}
		if _, ok := anchors[s.ParentID]; ok && strings.HasSuffix(s.Name, ".complete") {
			continue
		}
		if s.ParentID == "" {
			var keep []core.Link
			for _, l := range s.Links {
				if l.Attrs["tracearr.link"] == "segment-of" {
					s.TraceID, s.ParentID = l.TraceID, l.SpanID
				} else {
					keep = append(keep, l)
				}
			}
			s.Links = keep
		}
		out = append(out, s)
	}
	return out
}

// checkEventsOnly: one span per trace; every expected child shows up as an event at its end time.
func checkEventsOnly(sc *fx.Scenario, spans []core.SpanRec) (problems []string) {
	at := map[string]time.Time{}
	for _, e := range sc.Events {
		at[e.ID] = e.At
	}
	if len(spans) != len(asList(sc.Expected["traces"])) {
		problems = append(problems, "span count != trace count")
	}
	for _, tr := range asList(sc.Expected["traces"]) {
		for _, sp := range asList(asMap(tr)["spans"]) {
			s := asMap(sp)
			if s["parent"] == nil {
				ok := false
				for _, r := range spans {
					if r.ParentID == "" && r.Name == asStr(s["name"]) && r.Start.Equal(at[asStr(s["start_event"])]) && r.End.Equal(at[asStr(s["end_event"])]) {
						ok = true
						for _, c := range asList(asMap(tr)["spans"]) {
							cm := asMap(c)
							if cm["parent"] == nil || cm["optional"] == true {
								continue
							}
							found := false
							for _, ev := range r.Events {
								if ev.Name == asStr(cm["name"]) && ev.Time.Equal(at[asStr(cm["end_event"])]) {
									found = true
								}
							}
							if !found {
								problems = append(problems, "missing step event "+asStr(cm["name"]))
							}
						}
					}
				}
				if !ok {
					problems = append(problems, "root "+asStr(s["name"])+" missing")
				}
			}
		}
	}
	return
}

var longSpanFixtures = []string{"arr-movie-happy", "arr-series-season-pack", "arr-upgrade", "arr-restart-midflow", "arr-out-of-order-dup", "arr-multi-day"}

func TestLongSpanStrategies(t *testing.T) {
	for _, m := range models {
		for _, strat := range []string{"hold-open", "anchor", "linked", "events-only"} {
			for _, name := range longSpanFixtures {
				for _, restart := range []bool{false, true} {
					label := m.name + "/" + strat + "/" + name
					if restart {
						label += "/restart-every-event"
					}
					t.Run(label, func(t *testing.T) {
						sc := load(t, name)
						out := runFixture(t, m, sc, runOpts{sf: boltFactory(true), restartEvery: restart, v: variant{strategy: strat}})
						spans := out.col.Spans()
						var probs []string
						if strat == "events-only" {
							probs = checkEventsOnly(sc, spans)
						} else {
							probs = Check(sc, reassemble(spans), checkOpts{})
						}
						for _, p := range probs {
							t.Error(p)
						}
					})
				}
			}
		}
	}
}

// When does the first span of the multi-day fixture become visible in a backend, per strategy and model?
func TestLongSpanVisibility(t *testing.T) {
	sc := load(t, "arr-multi-day")
	for _, m := range models {
		for _, strat := range []string{"hold-open", "anchor", "linked", "events-only"} {
			first, rootAt, n := -1, -1, 0
			runFixture(t, m, sc, runOpts{v: variant{strategy: strat}, afterEach: func(id string, col *core.Collector) {
				n++
				if first < 0 && len(col.All) > 0 {
					first = n
				}
				if rootAt < 0 {
					for _, s := range col.All {
						if s.ParentID == "" && s.Attrs["tracearr.anchor"] == nil && s.End.After(s.Start) && !strings.HasSuffix(s.Name, ".complete") {
							rootAt = n
						}
						if strings.HasSuffix(s.Name, ".complete") {
							rootAt = n
						}
					}
				}
			}})
			t.Logf("RESULT %s %-11s first span visible after event %d/%d; full-length root visible after event %d", m.name, strat, first, n, rootAt)
		}
	}
}
