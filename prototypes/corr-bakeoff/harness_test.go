package bakeoff

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/danielriddell21/tracearr/prototypes/corr-bakeoff/a"
	"github.com/danielriddell21/tracearr/prototypes/corr-bakeoff/adapter"
	"github.com/danielriddell21/tracearr/prototypes/corr-bakeoff/c"
	"github.com/danielriddell21/tracearr/prototypes/corr-bakeoff/core"
	"github.com/danielriddell21/tracearr/prototypes/corr-bakeoff/kv"
	fx "github.com/danielriddell21/tracearr/prototypes/fixtures"
)

// ---- model abstraction ----------------------------------------------------------

type engine interface {
	Event(ev fx.Event) error
	Advance(t time.Time) error
}

type variant struct {
	files     []string // override definition files (relative to the module root)
	strategy  string   // D5 long-span strategy ("" = hold-open)
	warn      core.Warner
	retention time.Duration // D12 TTL for dedup ids, closed instances, consumed phases (0 = model default)
}

type typeNames struct{ pending, available, grab, imp, dlq, dld string }

type model struct {
	name  string
	files []string // default definition files
	uniq  []string // author-chosen execution-unique keys (D20)
	adapt func(fx.FixtureEvent) ([]fx.Event, error)
	open  func(st kv.Store, sink core.Sink, v variant) (engine, error)
	types typeNames
}

type aEng struct{ e *a.Engine }

func (x aEng) Event(ev fx.Event) error   { _, err := x.e.Process(ev); return err }
func (x aEng) Advance(t time.Time) error { return x.e.Advance(t) }

type cEng struct{ e *c.Engine }

func (x cEng) Event(ev fx.Event) error { return x.e.Process(ev) }
func (x cEng) Advance(time.Time) error { return nil }

var modelA = model{
	name:  "A",
	files: []string{"defs/a/arr.yaml", "defs/a/github.yaml"},
	uniq:  []string{"defs/a/arr-unique.yaml", "defs/a/github.yaml"},
	adapt: func(fe fx.FixtureEvent) ([]fx.Event, error) {
		if fe.Kind == fx.KindControl {
			return nil, nil
		}
		return adapter.Adapt(fe)
	},
	types: typeNames{"overseerr.media.pending", "overseerr.media.available", "%s.grab", "%s.download", "sabnzbd.download.queued", "sabnzbd.download.done"},
	open: func(st kv.Store, sink core.Sink, v variant) (engine, error) {
		files := v.files
		d, err := a.LoadDef(files...)
		if err != nil {
			return nil, err
		}
		for _, w := range d.Workflows {
			if w.Name == "media" && v.strategy != "" {
				w.LongSpan = v.strategy
			}
			if v.retention > 0 {
				w.ClosedRetention = a.Duration(v.retention)
			}
		}
		if v.retention > 0 {
			a.DedupTTL = v.retention
		}
		e, err := a.Open(d, st, sink)
		if err != nil {
			return nil, err
		}
		if v.warn != nil {
			e.Warn = v.warn
		}
		return aEng{e}, nil
	},
}

var modelC = model{
	name:  "C",
	files: []string{"defs/c/arr.yaml", "defs/c/github.yaml"},
	uniq:  []string{"defs/c/arr-unique.yaml", "defs/c/github.yaml"},
	adapt: func(fe fx.FixtureEvent) ([]fx.Event, error) { return c.Adapt(fe) },
	types: typeNames{"overseerr.request.pending", "overseerr.request.available", "%s.grab", "%s.import", "sabnzbd.download.queued", "sabnzbd.download.done"},
	open: func(st kv.Store, sink core.Sink, v variant) (engine, error) {
		rs, err := c.LoadRules(v.files...)
		if err != nil {
			return nil, err
		}
		if v.strategy != "" {
			rs.LongSpan = v.strategy
		}
		e, err := c.NewEngine("bakeoff", rs, st, sink)
		if err != nil {
			return nil, err
		}
		if v.warn != nil {
			e.Warn = v.warn
		}
		if v.retention > 0 {
			e.Retention = v.retention
		}
		return cEng{e}, nil
	},
}

var models = []model{modelA, modelC}

func (m model) variant(v variant) variant {
	if v.files == nil {
		v.files = m.files
	}
	return v
}

// ---- store factories ---------------------------------------------------------------

type storeFactory struct {
	name string
	new  func(t testing.TB) (kv.Store, func() (kv.Store, error)) // store, reopen (a real restart for bolt)
}

var memStore = storeFactory{"mem", func(t testing.TB) (kv.Store, func() (kv.Store, error)) {
	m := kv.NewMem()
	return m, func() (kv.Store, error) { return m, nil }
}}

func boltFactory(noSync bool) storeFactory {
	nm := "bolt-fsync"
	if noSync {
		nm = "bolt-nosync"
	}
	return storeFactory{nm, func(t testing.TB) (kv.Store, func() (kv.Store, error)) {
		p := filepath.Join(t.TempDir(), "state.db")
		b, err := kv.OpenBolt(p, noSync)
		if err != nil {
			t.Fatal(err)
		}
		cur := b
		t.Cleanup(func() { cur.Close() })
		return b, func() (kv.Store, error) {
			_ = cur.Close()
			nb, err := kv.OpenBolt(p, noSync)
			cur = nb
			return nb, err
		}
	}}
}

// ---- running a fixture --------------------------------------------------------------

type runOpts struct {
	v            variant
	sf           storeFactory
	restartEvery bool
	skip         map[string]bool
	mutate       func(fx.Event) fx.Event // applied after the adapter (D14 tests)
	afterEach    func(id string, col *core.Collector)
}

type outcome struct {
	col      *core.Collector
	st       kv.Store
	restarts int
	warns    []string
}

func load(t testing.TB, name string) *fx.Scenario {
	sc, err := fx.Load(name)
	if err != nil {
		t.Fatal(err)
	}
	return sc
}

func runFixture(t testing.TB, m model, sc *fx.Scenario, o runOpts) *outcome {
	t.Helper()
	if o.sf.new == nil {
		o.sf = memStore
	}
	st, reopen := o.sf.new(t)
	col := core.NewCollector()
	out := &outcome{col: col, st: st}
	o.v = m.variant(o.v)
	o.v.warn = func(s string) { out.warns = append(out.warns, s) }
	open := func() engine {
		e, err := m.open(st, col, o.v)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	restart := func() {
		var err error
		if st, err = reopen(); err != nil {
			t.Fatal(err)
		}
		out.st = st
		out.restarts++
	}
	eng := open()
	for _, fe := range sc.Events {
		if o.skip[fe.ID] {
			continue
		}
		if fe.Kind == fx.KindControl {
			restart()
			eng = open()
			continue
		}
		evs, err := m.adapt(fe)
		if err != nil {
			t.Fatalf("%s: adapt: %v", fe.ID, err)
		}
		for _, ev := range evs {
			if o.mutate != nil {
				ev = o.mutate(ev)
			}
			if err := eng.Event(ev); err != nil {
				t.Fatalf("%s: %v", fe.ID, err)
			}
		}
		if o.afterEach != nil {
			o.afterEach(fe.ID, col)
		}
		if o.restartEvery {
			restart()
			eng = open()
		}
	}
	// a real shell has a wall-clock ticker; here: advance event time to flush settle windows
	if err := eng.Advance(sc.Events[len(sc.Events)-1].At.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	return out
}

// ---- checker (expected.json) --------------------------------------------------------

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
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
	case int64:
		return strconv.FormatInt(x, 10)
	case int:
		return strconv.Itoa(x)
	}
	return fmt.Sprint(v)
}

type matched struct {
	exp  map[string]any
	rec  core.SpanRec
	have bool
}

type checkOpts struct{ ignoreAttrs bool }

func Check(sc *fx.Scenario, spans []core.SpanRec, co checkOpts) (problems []string) {
	at := map[string]time.Time{}
	for _, e := range sc.Events {
		at[e.ID] = e.At
	}
	used := map[int]bool{}
	byRole := map[string]matched{}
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
				if !co.ignoreAttrs {
					for k, v := range asMap(s["attrs"]) {
						if attrStr(r.Attrs[k]) != attrStr(v) {
							ok = false
						}
					}
				}
				if ok {
					found = i
					break
				}
			}
			if found < 0 {
				if s["optional"] == true {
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
	traceIDs := map[string]string{}
	for role, m := range byRole {
		tid := strings.SplitN(role, ".", 2)[0]
		s, r := m.exp, m.rec
		if p, ok := traceIDs[tid]; ok && p != r.TraceID {
			problems = append(problems, tid+": spans in more than one trace ("+role+")")
		}
		traceIDs[tid] = r.TraceID
		if s["parent"] == nil {
			if r.ParentID != "" {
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
		switch s["status"] {
		case "OK":
			if r.ErrorType != "" {
				problems = append(problems, role+": expected OK, error "+r.ErrorType)
			}
		case "ERROR":
			if r.ErrorType != asStr(s["error_type"]) {
				problems = append(problems, role+": expected error "+asStr(s["error_type"])+" got "+r.ErrorType)
			}
		}
		if !co.ignoreAttrs {
			for _, k := range asList(s["attr_keys"]) {
				if _, ok := r.Attrs[asStr(k)]; !ok {
					problems = append(problems, role+": missing attr key "+asStr(k))
				}
			}
		}
		for _, ev := range asList(s["events"]) {
			em := asMap(ev)
			okE := false
			for _, x := range r.Events {
				if x.Name == asStr(em["name"]) && x.Time.Equal(at[asStr(em["at_event"])]) {
					okE = true
					if !co.ignoreAttrs {
						for k, v := range asMap(em["attrs"]) {
							if attrStr(x.Attrs[k]) != attrStr(v) {
								okE = false
							}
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
	for _, l := range asList(sc.Expected["links"]) {
		lm := asMap(l)
		from, to := byRole[asStr(lm["from"])], byRole[asStr(lm["to"])]
		if !from.have || !to.have {
			problems = append(problems, "link endpoints not found")
			continue
		}
		okl := false
		for _, x := range from.rec.Links {
			if x.TraceID == to.rec.TraceID && x.SpanID == to.rec.SpanID && x.SpanID != "" && strings.Trim(x.SpanID, "0") != "" {
				okl = true
				if !co.ignoreAttrs {
					for k, v := range asMap(lm["attrs"]) {
						if attrStr(x.Attrs[k]) != attrStr(v) {
							okl = false
						}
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

// signature is ID-free (model A allocates random IDs): shape, times, attrs, parent structure.
func signature(spans []core.SpanRec) []string {
	idx := map[string]string{}
	for _, r := range spans {
		idx[r.SpanID] = r.Name
	}
	var out []string
	for _, r := range spans {
		var ks []string
		for k, v := range r.Attrs {
			ks = append(ks, k+"="+attrStr(v))
		}
		sort.Strings(ks)
		out = append(out, fmt.Sprintf("%s|%s|%s|%s|parent=%s|%d|%d|%s", r.Name, r.Kind, r.Start.Format(time.RFC3339Nano), r.End.Format(time.RFC3339Nano), idx[r.ParentID], len(r.Events), len(r.Links), strings.Join(ks, ",")))
	}
	sort.Strings(out)
	return out
}

var scenarios = []struct{ L, Name string }{
	{"a", "arr-movie-happy"}, {"b", "arr-series-season-pack"}, {"c", "arr-upgrade"}, {"d", "arr-restart-midflow"},
	{"e", "arr-out-of-order-dup"}, {"f", "arr-multi-day"}, {"g", "github-pr-to-deploy"},
}

func mustT(s string) time.Time {
	x, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return x
}

func writeTemp(t testing.TB, content string) string {
	p := filepath.Join(t.TempDir(), "x.yaml")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

var _ = slices.Contains[[]string]
