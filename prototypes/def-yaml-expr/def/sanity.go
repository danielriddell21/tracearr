package def

import (
	"sort"

	"github.com/danielriddell21/tracearr/prototypes/fixtures"
)

// Sanity key-join emitter. NOT a correlator: no state, no lifecycle, no
// restart handling, no out-of-order buffering. It exists only so the fixtures
// can check that Events carry the right keys, types and attrs, and that the
// TraceModel's span-naming expressions give the expected span names:
//
//   - dedup by Event.ID
//   - union-find over events sharing a value of any join key  -> one group = one trace
//   - the group's earliest event (by Time, then delivery order) is the root if a
//     `root: true` span rule matches it, else a synthetic root named root_fallback
//   - every other event (and a non-root first event) yields at most one span: the first matching rule

type SpanOut struct {
	Name  string
	Kind  string
	Event int // index into the input events (the opening event)
	Root  bool
}

type TraceOut struct {
	Spans  []SpanOut
	Events []int
}

type LinkOut struct{ From, To int } // trace indexes

type Emitted struct {
	Traces  []TraceOut
	Links   []LinkOut
	Deduped []int // input indexes dropped as duplicate IDs
}

func (m *Model) spanFor(e fixtures.Event, root bool) (name, kind string, ok bool, err error) {
	act := map[string]any{"event": EventView(e)}
	for _, r := range m.Spans {
		if r.Root != root {
			continue
		}
		v, err := r.When.prog.Eval(act)
		if err != nil {
			return "", "", false, err
		}
		if b, _ := v.(bool); b {
			n, err := (&Source{Name: m.Name}).tmpl(r.Name, act, "span.name")
			return n, r.Kind, true, err
		}
	}
	return "", "", false, nil
}

func (m *Model) Emit(in []fixtures.Event) (*Emitted, error) {
	out := &Emitted{}
	seen := map[string]bool{}
	var evs []int
	for i, e := range in {
		if e.ID != "" {
			if seen[e.ID] {
				out.Deduped = append(out.Deduped, i)
				continue
			}
			seen[e.ID] = true
		}
		evs = append(evs, i)
	}
	// union-find
	parent := map[int]int{}
	var find func(int) int
	find = func(x int) int {
		if parent[x] != x {
			parent[x] = find(parent[x])
		}
		return parent[x]
	}
	for _, i := range evs {
		parent[i] = i
	}
	join := map[string]bool{}
	for _, k := range m.JoinKeys {
		join[k] = true
	}
	owner := map[string]int{}
	for _, i := range evs {
		for _, k := range in[i].Keys {
			if !join[k.Name] {
				continue
			}
			id := k.Name + "\x00" + k.Value
			if o, ok := owner[id]; ok {
				parent[find(i)] = find(o)
			} else {
				owner[id] = i
			}
		}
	}
	groups := map[int][]int{}
	for _, i := range evs {
		r := find(i)
		groups[r] = append(groups[r], i)
	}
	var order []int
	for r, g := range groups {
		sort.SliceStable(g, func(a, b int) bool {
			ta, tb := in[g[a]].Time, in[g[b]].Time
			if !ta.Equal(tb) {
				return ta.Before(tb)
			}
			return g[a] < g[b]
		})
		groups[r] = g
		order = append(order, r)
	}
	sort.Slice(order, func(a, b int) bool { return groups[order[a]][0] < groups[order[b]][0] })
	for _, r := range order {
		g := groups[r]
		t := TraceOut{Events: g}
		first := in[g[0]]
		name, kind, ok, err := m.spanFor(first, true)
		if err != nil {
			return nil, err
		}
		rootConsumed := ok
		if !ok {
			name, err = (&Source{Name: m.Name}).tmpl(m.Fallback, map[string]any{"event": EventView(first)}, "root_fallback.name")
			if err != nil {
				return nil, err
			}
		}
		if !rootConsumed {
			kind = m.FallbackKind
		}
		t.Spans = append(t.Spans, SpanOut{Name: name, Kind: kind, Event: g[0], Root: true})
		for n, i := range g {
			if n == 0 && rootConsumed {
				continue
			}
			sn, sk, ok, err := m.spanFor(in[i], false)
			if err != nil {
				return nil, err
			}
			if ok {
				t.Spans = append(t.Spans, SpanOut{Name: sn, Kind: sk, Event: i})
			}
		}
		out.Traces = append(out.Traces, t)
	}
	for _, l := range m.Links {
		for a, ta := range out.Traces {
			for _, i := range ta.Events {
				for _, from := range in[i].KeyAll(l.From) {
					for b, tb := range out.Traces {
						if a == b {
							continue
						}
						for _, j := range tb.Events {
							for _, to := range in[j].KeyAll(l.To) {
								if from == to {
									out.Links = append(out.Links, LinkOut{a, b})
								}
							}
						}
					}
				}
			}
		}
	}
	return out, nil
}
