package corrc

import (
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danielriddell21/tracearr/prototypes/fixtures"
)

// Collector is an in-memory Emitter that keeps every emission (to see duplicates) and the last record per span ID.
type Collector struct {
	mu   sync.Mutex
	All  []SpanRecord
	Last map[string]SpanRecord
	N    map[string]int
}

func NewCollector() *Collector { return &Collector{Last: map[string]SpanRecord{}, N: map[string]int{}} }
func (c *Collector) Emit(r SpanRecord) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.All = append(c.All, r)
	k := r.TraceID.String() + "/" + r.SpanID.String()
	c.Last[k] = r
	c.N[k]++
}
func (c *Collector) Spans() []SpanRecord {
	var out []SpanRecord
	for _, r := range c.Last {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	return out
}

func allRules() []Rule { return append(ArrRules(), GitHubRules()...) }

type runOpts struct {
	F         Features
	Skip      map[string]bool // fixture event ids not delivered
	Reorder   func([]fixtures.FixtureEvent) []fixtures.FixtureEvent
	NoRestart bool
	Out       Emitter
	NS        string
	WipeState bool // restart = new engine on EMPTY state (what a truly stateless emitter does)
	Replicas  int  // >1: events dealt round-robin to N engines
	Shared    bool // replicas share one store (like Redis); else each has its own
	ByKey     bool // deal by first key value hash instead of round-robin (sticky LB)
}

// run replays a scenario through Adapt + Engine. A control:restart event closes the engine and opens a NEW
// engine on the same on-disk FileStore (the new engine instance shares nothing in memory).
func runNS(t testing.TB, sc *fixtures.Scenario, ns string) (*Collector, *Engine) {
	return run(t, sc, runOpts{NS: ns})
}

func run(t testing.TB, sc *fixtures.Scenario, o runOpts) (*Collector, *Engine) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.json")
	col := NewCollector()
	var out Emitter = col
	if o.Out != nil {
		out = multi{col, o.Out}
	}
	mk := func() *Engine {
		p := path
		if o.WipeState {
			p = filepath.Join(t.TempDir(), "x.json")
		}
		st, err := OpenFileStore(p)
		if err != nil {
			t.Fatal(err)
		}
		e := NewEngine(nsOf(o), allRules(), st, out)
		e.F = o.F
		return e
	}
	eng := mk()
	var reps []*Engine
	if o.Replicas > 1 {
		shared := NewMemStore()
		for i := 0; i < o.Replicas; i++ {
			var st Store = NewMemStore()
			if o.Shared {
				st = shared
			}
			e := NewEngine(nsOf(o), allRules(), st, out)
			e.F = o.F
			reps = append(reps, e)
		}
	}
	n := 0
	srcIdx := map[string]int{}
	evs := sc.Events
	if o.Reorder != nil {
		evs = o.Reorder(slices.Clone(evs))
	}
	var stats Stats
	for _, fe := range evs {
		if o.Skip[fe.ID] {
			continue
		}
		if fe.Kind == fixtures.KindControl {
			if !o.NoRestart {
				stats = addStats(stats, eng.Stats)
				eng = mk()
			}
			continue
		}
		cs, err := Adapt(fe)
		if err != nil {
			t.Fatalf("%s: %v", fe.ID, err)
		}
		for _, ev := range cs {
			if reps != nil {
				i := n % len(reps)
				if o.ByKey { // sticky: each source gets its own replica, in order of first appearance
					if _, ok := srcIdx[ev.Source]; !ok {
						srcIdx[ev.Source] = len(srcIdx)
					}
					i = srcIdx[ev.Source] % len(reps)
				}
				eng = reps[i]
				n++
			}
			if err := eng.Process(ev); err != nil {
				t.Fatalf("%s: %v", fe.ID, err)
			}
		}
	}
	eng.Stats = addStats(stats, eng.Stats)
	return col, eng
}

func addStats(a, b Stats) Stats {
	return Stats{a.Events + b.Events, a.Ignored + b.Ignored, a.Deduped + b.Deduped, a.Emissions + b.Emissions, a.Amends + b.Amends, a.Parked + b.Parked}
}

type multi []Emitter

func (m multi) Emit(r SpanRecord) {
	for _, e := range m {
		e.Emit(r)
	}
}

// ---- expected.json checker ----------------------------------------------------

func asMap(v any) map[string]any { m, _ := v.(map[string]any); return m }
func asList(v any) []any         { l, _ := v.([]any); return l }
func asStr(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatInt(int64(x), 10)
	case nil:
		return ""
	}
	return fmt.Sprint(v)
}

func attrStr(v any) string {
	switch x := v.(type) {
	case float64:
		return strconv.FormatInt(int64(x), 10)
	case int64:
		return strconv.FormatInt(x, 10)
	case int:
		return strconv.Itoa(x)
	}
	return fmt.Sprint(v)
}

type matched struct {
	exp  map[string]any
	rec  SpanRecord
	have bool
}

// Check compares the collector's final spans with expected.json. Returns a list of problems (empty = pass),
// the number of "required" checks done, and notes (e.g. optional spans omitted).
func Check(sc *fixtures.Scenario, col *Collector) (problems []string, notes []string) {
	at := map[string]time.Time{}
	for _, e := range sc.Events {
		at[e.ID] = e.At
	}
	spans := col.Spans()
	used := map[int]bool{}
	byRole := map[string]matched{} // "T1.request"
	for _, tr := range asList(sc.Expected["traces"]) {
		tm := asMap(tr)
		tid := asStr(tm["id"])
		for _, sp := range asList(tm["spans"]) {
			s := asMap(sp)
			role := tid + "." + asStr(s["id"])
			st, en := at[asStr(s["start_event"])], at[asStr(s["end_event"])]
			found := -1
			for i, r := range spans {
				if used[i] || r.Name != asStr(s["name"]) || !r.Start.Equal(st) || !r.End.Equal(en) {
					continue
				}
				ok := true
				for k, v := range asMap(s["attrs"]) {
					if attrStr(r.Attrs[k]) != attrStr(v) {
						ok = false
					}
				}
				if ok {
					found = i
					break
				}
			}
			if found < 0 {
				if s["optional"] == true {
					notes = append(notes, "optional span not emitted: "+role)
					continue
				}
				problems = append(problems, fmt.Sprintf("%s: no span named %q %s..%s with expected attrs", role, s["name"], st.Format(time.RFC3339), en.Format(time.RFC3339)))
				continue
			}
			used[found] = true
			byRole[role] = matched{s, spans[found], true}
		}
	}
	for i, r := range spans {
		if !used[i] {
			problems = append(problems, fmt.Sprintf("unexpected extra span %q %s..%s", r.Name, r.Start.Format(time.RFC3339), r.End.Format(time.RFC3339)))
		}
	}
	// per-span checks
	traceIDs := map[string]string{}
	for role, m := range byRole {
		tid := strings.SplitN(role, ".", 2)[0]
		s, r := m.exp, m.rec
		if p, ok := traceIDs[tid]; ok && p != r.TraceID.String() {
			problems = append(problems, tid+": spans in more than one trace ("+role+")")
		}
		traceIDs[tid] = r.TraceID.String()
		// parent
		if s["parent"] == nil {
			if r.ParentID.IsValid() {
				problems = append(problems, role+": expected root, has parent")
			}
		} else {
			okp := false
			for _, p := range append([]any{s["parent"]}, asList(s["parent_alternatives"])...) {
				if pm, ok := byRole[tid+"."+asStr(p)]; ok && pm.rec.SpanID == r.ParentID {
					okp = true
				}
			}
			if !okp {
				problems = append(problems, role+": wrong/absent parent")
			}
		}
		// status
		switch s["status"] {
		case "OK":
			if r.Error != "" {
				problems = append(problems, role+": expected OK, error "+r.Error)
			}
		case "ERROR":
			if r.Error != asStr(s["error_type"]) {
				problems = append(problems, role+": expected error "+asStr(s["error_type"])+" got "+r.Error)
			}
		}
		for _, k := range asList(s["attr_keys"]) {
			if _, ok := r.Attrs[asStr(k)]; !ok {
				problems = append(problems, role+": missing attr key "+asStr(k))
			}
		}
		for _, ev := range asList(s["events"]) {
			em := asMap(ev)
			okE := false
			for _, x := range r.Events {
				if x.Name == asStr(em["name"]) && x.Time.Equal(at[asStr(em["at_event"])]) {
					okE = true
					for k, v := range asMap(em["attrs"]) {
						if attrStr(x.Attrs[k]) != attrStr(v) {
							okE = false
						}
					}
				}
			}
			if !okE {
				problems = append(problems, fmt.Sprintf("%s: missing span event %v", role, em["name"]))
			}
		}
		if len(r.Events) > len(asList(s["events"])) {
			problems = append(problems, fmt.Sprintf("%s: %d span events, expected %d", role, len(r.Events), len(asList(s["events"]))))
		}
	}
	seen := map[string]string{}
	for tid, id := range traceIDs {
		if o, dup := seen[id]; dup {
			problems = append(problems, tid+" and "+o+" share a trace id")
		}
		seen[id] = tid
	}
	// links
	for _, l := range asList(sc.Expected["links"]) {
		lm := asMap(l)
		from, to := byRole[asStr(lm["from"])], byRole[asStr(lm["to"])]
		if !from.have || !to.have {
			problems = append(problems, "link endpoints not found")
			continue
		}
		okl := false
		for _, x := range from.rec.Links {
			if x.TraceID == to.rec.TraceID && x.SpanID == to.rec.SpanID && x.SpanID.IsValid() {
				okl = true
				for k, v := range asMap(lm["attrs"]) {
					if attrStr(x.Attrs[k]) != attrStr(v) {
						okl = false
					}
				}
			}
		}
		if !okl {
			problems = append(problems, fmt.Sprintf("link %v -> %v missing or points at wrong/zero span", lm["from"], lm["to"]))
		}
	}
	nl := 0
	for _, m := range byRole {
		nl += len(m.rec.Links)
	}
	if nl != len(asList(sc.Expected["links"])) {
		problems = append(problems, fmt.Sprintf("%d links emitted, expected %d", nl, len(asList(sc.Expected["links"]))))
	}
	return
}

// signature of the final span set, for "dropped events change nothing".
func signature(c *Collector) []string {
	var out []string
	for _, r := range c.Spans() {
		var ks []string
		for k, v := range r.Attrs {
			ks = append(ks, k+"="+attrStr(v))
		}
		sort.Strings(ks)
		out = append(out, fmt.Sprintf("%s|%s|%s|%s|%s|%d|%v|%s", r.TraceID, r.SpanID, r.ParentID, r.Start.Format(time.RFC3339Nano), r.End.Format(time.RFC3339Nano), len(r.Events), len(r.Links), strings.Join(ks, ",")))
	}
	sort.Strings(out)
	return out
}

func load(t testing.TB, name string) *fixtures.Scenario {
	sc, err := fixtures.Load(name)
	if err != nil {
		t.Fatal(err)
	}
	return sc
}

var scenarios = []struct{ L, Name string }{
	{"a", "arr-movie-happy"}, {"b", "arr-series-season-pack"}, {"c", "arr-upgrade"}, {"d", "arr-restart-midflow"},
	{"e", "arr-out-of-order-dup"}, {"f", "arr-multi-day"}, {"g", "github-pr-to-deploy"},
}

func TestFixtures(t *testing.T) {
	for _, s := range scenarios {
		t.Run(s.L+"_"+s.Name, func(t *testing.T) {
			sc := load(t, s.Name)
			col, _ := run(t, sc, runOpts{})
			probs, notes := Check(sc, col)
			for _, p := range probs {
				t.Error(p)
			}
			for _, n := range notes {
				t.Log(n)
			}
			// dropped events must not create or alter spans
			if d := asList(sc.Expected["dropped_events"]); len(d) > 0 {
				skip := map[string]bool{}
				for _, x := range d {
					skip[asStr(x)] = true
				}
				col2, _ := run(t, sc, runOpts{Skip: skip})
				if !slices.Equal(signature(col), signature(col2)) {
					t.Errorf("dropped events %v changed the output", d)
				}
			}
			t.Logf("emissions=%d distinct spans=%d", len(col.All), len(col.Last))
		})
	}
}

func nsOf(o runOpts) string {
	if o.NS != "" {
		return o.NS
	}
	return "tracearr-proto"
}
