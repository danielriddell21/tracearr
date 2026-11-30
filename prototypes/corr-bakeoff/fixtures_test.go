package bakeoff

import (
	"slices"
	"testing"
)

// Fixtures a-g on both models, with the in-memory store and with bbolt, plain and with a real
// restart (close + reopen of the bbolt file, new engine) after EVERY delivered event.
func TestFixtures(t *testing.T) {
	for _, m := range models {
		for _, s := range scenarios {
			for _, mode := range []struct {
				name string
				o    runOpts
			}{
				{"mem", runOpts{}},
				{"bolt", runOpts{sf: boltFactory(true)}},
				{"bolt+restart-every-event", runOpts{sf: boltFactory(true), restartEvery: true}},
			} {
				t.Run(m.name+"/"+s.L+"_"+s.Name+"/"+mode.name, func(t *testing.T) {
					sc := load(t, s.Name)
					out := runFixture(t, m, sc, mode.o)
					for _, p := range Check(sc, out.col.Spans(), checkOpts{}) {
						t.Error(p)
					}
					if d := asList(sc.Expected["dropped_events"]); len(d) > 0 && mode.name == "mem" {
						skip := map[string]bool{}
						for _, x := range d {
							skip[asStr(x)] = true
						}
						o2 := runFixture(t, m, sc, runOpts{skip: skip})
						if !slices.Equal(signature(out.col.Spans()), signature(o2.col.Spans())) {
							t.Errorf("dropped events %v changed the output", d)
						}
					}
				})
			}
		}
	}
}

// Restart keeps IDs. C: IDs are pure functions, so the run with a restart after every event must be
// byte-identical to the run without. A: IDs are allocated once and persisted, so every span of a
// trace must still agree (the checker fails on a split trace) and every anchor root ID must equal
// the parent of the children emitted after later restarts.
func TestRestartKeepsIDs(t *testing.T) {
	for _, m := range models {
		for _, s := range scenarios {
			t.Run(m.name+"/"+s.L, func(t *testing.T) {
				sc := load(t, s.Name)
				base := runFixture(t, m, sc, runOpts{sf: boltFactory(true)})
				rst := runFixture(t, m, sc, runOpts{sf: boltFactory(true), restartEvery: true})
				if m.name == "C" {
					ids := func(o *outcome) (r []string) {
						for _, x := range o.col.Spans() {
							r = append(r, x.TraceID+"/"+x.SpanID+"/"+x.ParentID)
						}
						return
					}
					if !slices.Equal(ids(base), ids(rst)) {
						t.Errorf("IDs differ between no-restart and restart-every-event runs")
					}
				}
				if !slices.Equal(signature(base.col.Spans()), signature(rst.col.Spans())) {
					t.Errorf("span shape differs after restarts")
				}
				// A anchored run: the anchor root ID emitted at the first event must equal the parent ID of the children
				// emitted after restarts.
				if s.L == "f" || s.L == "c" || s.L == "d" {
					o := runFixture(t, m, sc, runOpts{sf: boltFactory(true), restartEvery: true, v: variant{strategy: "anchor"}})
					anchors := map[string]bool{}
					for _, x := range o.col.Spans() {
						if x.Attrs["tracearr.anchor"] == true {
							anchors[x.SpanID] = true
						}
					}
					for _, x := range o.col.Spans() {
						if x.ParentID != "" && !anchors[x.ParentID] && x.Attrs["tracearr.anchor"] != true {
							t.Errorf("span %q parent %s is not an anchor root ID", x.Name, x.ParentID)
						}
					}
					if len(anchors) == 0 {
						t.Error("no anchors")
					}
				}
			})
		}
	}
}
