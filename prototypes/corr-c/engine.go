package corrc

// Model C engine: a small, generic op interpreter. Rules (rules.go) map an
// event Type to a list of ops. Every span is emitted complete and
// retroactively, with IDs that are pure functions of business keys
// (ids.go). The only state is the KV in store.go. Features lets tests switch
// individual pieces of state off to map the "how stateless can it be"
// frontier (frontier_test.go).

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/trace"
)

// Features: each flag REMOVES one kind of state (all false = full model).
type Features struct {
	NoDedup   bool // no dd/ set: duplicates are only caught by phase "consumption"
	NoAlias   bool // no al/ table: events that lack the workflow key go to an orphan trace
	NoStarts  bool // no start times stored: every span is zero-length at its end event
	NoAttempt bool // attempt is always 1 (no per-workflow attempt counter)
	NoAmend   bool // late enrichment of an already-emitted span is dropped, not re-emitted
}

type Stats struct {
	Events, Ignored, Deduped, Emissions, Amends, Parked int
}

type Ref struct {
	W string `json:"w"`
	A int    `json:"a"`
}

type wfState struct {
	Attempt int            `json:"attempt"`
	Open    bool           `json:"open"`
	Origin  string         `json:"origin"`
	Start   time.Time      `json:"start"`
	Attrs   map[string]any `json:"attrs"`
	Events  []SpanEvent    `json:"events,omitempty"`
}

type phaseRec struct {
	Role     string         `json:"role"`
	LocalKey string         `json:"lk"`
	KeyName  string         `json:"kn"`
	Name     string         `json:"name,omitempty"`
	Kind     trace.SpanKind `json:"kind,omitempty"`
	HasStart bool           `json:"has_start,omitempty"`
	Start    time.Time      `json:"start"`
	Attrs    map[string]any `json:"attrs,omitempty"`
	Events   []SpanEvent    `json:"events,omitempty"`
	Items    []string       `json:"items,omitempty"`
	Closed   bool           `json:"closed,omitempty"`
	End      time.Time      `json:"end"`
	Err      string         `json:"err,omitempty"`
	Inferred bool           `json:"inferred,omitempty"`
	Emitted  bool           `json:"emitted,omitempty"`
	Ref      *Ref           `json:"ref,omitempty"`
}

type Engine struct {
	mu    sync.Mutex
	NS    string
	Rules []Rule
	Store Store
	Out   Emitter
	F     Features
	Stats Stats
}

func NewEngine(ns string, rules []Rule, st Store, out Emitter) *Engine {
	return &Engine{NS: ns, Rules: rules, Store: st, Out: out}
}

func (e *Engine) Process(ev Event) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.Stats.Events++
	if !e.F.NoDedup && ev.ID != "" {
		var x bool
		if e.Store.Get("dd/"+ev.ID, &x) {
			e.Stats.Deduped++
			return nil
		}
	}
	r := e.match(ev)
	if r == nil {
		e.Stats.Ignored++
		return nil
	}
	ref, ok := e.resolve(r, ev)
	for _, op := range r.Ops {
		if err := e.apply(op, ev, &ref, &ok); err != nil {
			return fmt.Errorf("%s %s: %w", ev.Type, op.Do, err)
		}
	}
	if !e.F.NoDedup && ev.ID != "" {
		e.Store.Put("dd/"+ev.ID, true) // same Flush as the state change: at-least-once
	}
	return e.Store.Flush()
}

func (e *Engine) match(ev Event) *Rule {
	for i := range e.Rules {
		r := &e.Rules[i]
		if r.Type != ev.Type {
			continue
		}
		okr := true
		for _, k := range r.Has {
			okr = okr && ev.Key(k) != ""
		}
		for _, k := range r.Lacks {
			okr = okr && ev.Key(k) == ""
		}
		if okr {
			return r
		}
	}
	return nil
}

var ph = regexp.MustCompile(`\{([^}]+)\}`)

// expand fills {key}, {attr:name} and {source}; ok=false if anything is missing.
func expand(tmpl string, ev Event) (string, bool) {
	ok := true
	out := ph.ReplaceAllStringFunc(tmpl, func(p string) string {
		name := p[1 : len(p)-1]
		var v string
		switch {
		case name == "source":
			v = ev.Source
		case strings.HasPrefix(name, "attr:"):
			if a, has := ev.Attrs[name[5:]]; has {
				v = fmt.Sprint(a)
			}
		default:
			v = ev.Key(name)
		}
		if v == "" {
			ok = false
		}
		return v
	})
	return out, ok
}

func (e *Engine) resolve(r *Rule, ev Event) (Ref, bool) {
	if r.Via != "" && !e.F.NoAlias {
		var ref Ref
		if v := ev.Key(r.Via); v != "" && e.Store.Get("al/"+r.Via+"="+v, &ref) {
			return ref, true
		}
	}
	for _, t := range r.Workflow {
		w, ok := expand(t, ev)
		if !ok {
			continue
		}
		if r.StaticAttempt {
			a, err := strconv.Atoi(ev.Key("cicd.attempt"))
			if err != nil || a < 1 {
				a = 1
			}
			return Ref{w, a}, true
		}
		var st wfState
		e.Store.Get("wf/"+w, &st)
		return Ref{w, st.Attempt}, true // A may be 0 until root.open
	}
	return Ref{}, false
}

func localKey(spec string, ev Event) (string, bool) {
	var parts []string
	for _, k := range strings.Split(spec, ",") {
		v := ev.Key(k)
		if v == "" {
			return "", false
		}
		parts = append(parts, v)
	}
	return strings.Join(parts, "|"), true
}

func pick(src map[string]any, keys []string) map[string]any {
	out := map[string]any{}
	for k, v := range src {
		if k == "error.type" {
			continue
		}
		if keys == nil || slices.Contains(keys, k) {
			out[k] = v
		}
	}
	return out
}

func mergeAbsent(dst, src map[string]any) {
	for k, v := range src {
		if _, ok := dst[k]; !ok {
			dst[k] = v
		}
	}
}

func errOf(ev Event) string { s, _ := ev.Attrs["error.type"].(string); return s }

func (e *Engine) apply(op Op, ev Event, ref *Ref, ok *bool) error {
	switch op.Do {
	case "root.open":
		if !*ok {
			return nil
		}
		var st wfState
		e.Store.Get("wf/"+ref.W, &st)
		if st.Attempt == 0 || !st.Open {
			if e.F.NoAttempt {
				st.Attempt = 1
			} else {
				st.Attempt++
			}
			st.Open, st.Origin, st.Start, st.Attrs, st.Events = true, op.Origin, ev.Time, map[string]any{}, nil
			if st.Origin == "" {
				st.Origin = ev.Source
			}
		}
		mergeAbsent(st.Attrs, pick(ev.Attrs, op.Attrs))
		ref.A = st.Attempt
		e.Store.Put("wf/"+ref.W, st)

	case "root.event":
		var st wfState
		if !*ok || !e.Store.Get("wf/"+ref.W, &st) || !st.Open {
			return nil
		}
		st.Events = append(st.Events, SpanEvent{Name: op.Event, Time: ev.Time})
		e.Store.Put("wf/"+ref.W, st)

	case "root.close":
		var st wfState
		if !*ok || !e.Store.Get("wf/"+ref.W, &st) || !st.Open || st.Attempt != ref.A {
			return nil // late/duplicate close, or close for an older attempt
		}
		if len(op.IfOrigin) > 0 && !slices.Contains(op.IfOrigin, st.Origin) {
			return nil
		}
		if op.RequireClosed != "" {
			lk, _ := localKey(op.Key, ev)
			var pr phaseRec
			if !e.Store.Get("ph/"+op.RequireClosed+"/"+lk, &pr) || !pr.Closed {
				return nil
			}
		}
		attrs := map[string]any{}
		mergeAbsent(attrs, st.Attrs)
		for k, v := range pick(ev.Attrs, op.Attrs) {
			attrs[k] = v
		}
		if op.AttemptAttr != "" {
			attrs[op.AttemptAttr] = int64(st.Attempt)
		}
		if op.OriginAttr != "" {
			attrs[op.OriginAttr] = st.Origin
		}
		start := st.Start
		if e.F.NoStarts {
			start = ev.Time
		}
		rec := SpanRecord{
			TraceID: TraceIDFor(e.NS, ref.W, ref.A), SpanID: RootSpanIDFor(e.NS, ref.W, ref.A),
			Name: op.Name, Kind: op.Kind, Start: start, End: ev.Time, Attrs: attrs, Events: st.Events, Error: errOf(ev),
		}
		if n, ok2 := expand(op.Name, Event{Source: ev.Source, Attrs: attrs, Keys: ev.Keys}); ok2 {
			rec.Name = n
		}
		if ref.A > 1 {
			rec.Links = []SpanLink{{TraceID: TraceIDFor(e.NS, ref.W, ref.A-1), SpanID: RootSpanIDFor(e.NS, ref.W, ref.A-1), Attrs: pickPresent(attrs, op.LinkAttrs)}}
		}
		e.out(rec)
		st.Open = false
		e.Store.Put("wf/"+ref.W, st)

	case "alias":
		v := ev.Key(op.Key)
		if !*ok || ref.A == 0 || v == "" || e.F.NoAlias {
			return nil
		}
		name := op.As
		if name == "" {
			name = op.Key
		}
		e.Store.Put("al/"+name+"="+v, *ref)
		// flush phases that closed before this alias existed
		var pend []string
		if e.Store.Get("pe/"+name+"="+v, &pend) {
			for _, pk := range pend {
				var pr phaseRec
				if e.Store.Get(pk, &pr) && !pr.Emitted {
					r := *ref
					pr.Ref = &r
					e.emitPhase(pk, &pr)
				}
			}
			e.Store.Del("pe/" + name + "=" + v)
		}

	case "phase.open":
		lk, has := localKey(op.Key, ev)
		if !has {
			return nil
		}
		pk := "ph/" + op.Role + "/" + lk
		var pr phaseRec
		e.Store.Get(pk, &pr)
		if pr.HasStart || pr.Closed {
			return nil // duplicate/late open: first one wins
		}
		pr.Role, pr.LocalKey, pr.KeyName, pr.Kind, pr.HasStart, pr.Start = op.Role, lk, op.Key, op.Kind, true, ev.Time
		pr.Name, _ = expand(op.Name, ev)
		pr.Attrs = pick(ev.Attrs, op.Attrs)
		if op.Items != "" {
			pr.Items = ev.KeyAll(op.Items)
		}
		if *ok && ref.A > 0 {
			r := *ref
			pr.Ref = &r
		}
		e.Store.Put(pk, pr)

	case "phase.close", "phase.item_done":
		lk, has := localKey(op.Key, ev)
		if !has {
			return nil
		}
		pk := "ph/" + op.Role + "/" + lk
		var pr phaseRec
		e.Store.Get(pk, &pr)
		if pr.Closed {
			return nil // consumed: duplicate or already-closed phase
		}
		if op.Do == "phase.item_done" {
			if !pr.HasStart {
				return nil // nothing to complete (e.g. torrent grab never seen)
			}
			if it := ev.Key(op.Items); it != "" {
				pr.Items = slices.DeleteFunc(pr.Items, func(x string) bool { return x == it })
			}
			if len(pr.Items) > 0 {
				e.Store.Put(pk, pr)
				return nil
			}
		} else {
			if op.OnlyIfError && errOf(ev) == "" {
				return nil
			}
			if !pr.HasStart {
				pr.Role, pr.LocalKey, pr.KeyName, pr.Kind, pr.Start, pr.Inferred = op.Role, lk, op.Key, op.Kind, ev.Time, true
				pr.Name, _ = expand(op.Name, ev)
				pr.Attrs = map[string]any{}
			}
			if pr.Attrs == nil {
				pr.Attrs = map[string]any{}
			}
			for k, v := range pick(ev.Attrs, op.Attrs) {
				pr.Attrs[k] = v
			}
			pr.Err = errOf(ev)
		}
		pr.Closed, pr.End = true, ev.Time
		if *ok && ref.A > 0 && pr.Ref == nil {
			r := *ref
			pr.Ref = &r
		}
		e.emitPhase(pk, &pr)

	case "span.instant":
		lk, has := localKey(op.Key, ev)
		if !has {
			return nil
		}
		pk := "ph/" + op.Role + "/" + lk
		var pr phaseRec
		if e.Store.Get(pk, &pr) && pr.Closed {
			return nil
		}
		pr = phaseRec{Role: op.Role, LocalKey: lk, KeyName: op.Key, Kind: op.Kind, Start: ev.Time, End: ev.Time, Closed: true, HasStart: true,
			Attrs: pick(ev.Attrs, op.Attrs), Err: errOf(ev)}
		pr.Name, _ = expand(op.Name, ev)
		found := false
		if sk := ev.Key(op.StartKey); sk != "" && !e.F.NoStarts {
			for _, sf := range op.StartFrom { // "download.end", "grab.start"
				role, field, _ := strings.Cut(sf, ".")
				var o phaseRec
				if e.Store.Get("ph/"+role+"/"+sk, &o) && o.HasStart {
					if field == "end" && o.Closed {
						pr.Start, found = o.End, true
					} else if field == "start" {
						pr.Start, found = o.Start, true
					}
				}
				if found {
					break
				}
			}
		}
		pr.Inferred = !found
		if *ok && ref.A > 0 {
			r := *ref
			pr.Ref = &r
		}
		e.emitPhase(pk, &pr)

	case "phase.event":
		lk, has := localKey(op.Key, ev)
		if !has {
			return nil
		}
		pk := "ph/" + op.Role + "/" + lk
		var pr phaseRec
		e.Store.Get(pk, &pr)
		if pr.Role == "" {
			pr.Role, pr.LocalKey, pr.KeyName = op.Role, lk, op.Key
		}
		for _, x := range pr.Events { // idempotent enrichment
			if x.Name == op.Event && x.Time.Equal(ev.Time) {
				return nil
			}
		}
		pr.Events = append(pr.Events, SpanEvent{Name: op.Event, Time: ev.Time, Attrs: pickPresent(ev.Attrs, op.Attrs)})
		if pr.Emitted {
			if e.F.NoAmend {
				return nil
			}
			e.Stats.Amends++
			e.emitPhase(pk, &pr) // SAME span ID, emitted again with the extra event
			return nil
		}
		e.Store.Put(pk, pr)

	case "span.complete":
		// githubreceiver-style: the end event carries its own start time.
		if !*ok {
			return nil
		}
		start := ev.Time
		if s, _ := ev.Attrs[op.StartAttr].(string); s != "" && !e.F.NoStarts {
			if t, err := time.Parse(time.RFC3339, s); err == nil {
				start = t
			}
		}
		rec := SpanRecord{TraceID: TraceIDFor(e.NS, ref.W, ref.A), Kind: op.Kind, Start: start, End: ev.Time,
			Attrs: pick(ev.Attrs, op.Attrs), Error: errOf(ev)}
		rec.Name, _ = expand(op.Name, ev)
		var pr phaseRec
		pk := ""
		if op.Role == "root" {
			rec.SpanID = RootSpanIDFor(e.NS, ref.W, ref.A)
		} else {
			lk, has := localKey(op.Key, ev)
			if !has {
				return nil
			}
			pk = "ph/" + op.Role + "/" + lk
			e.Store.Get(pk, &pr)
			if pr.Closed {
				return nil
			}
			rec.SpanID = PhaseSpanIDFor(e.NS, op.Role, lk)
			rec.ParentID = RootSpanIDFor(e.NS, ref.W, ref.A)
			rec.Events = pr.Events
		}
		if op.LinkVia != "" {
			var to Ref
			if v := ev.Key(op.LinkVia); v != "" && !e.F.NoAlias && e.Store.Get("al/"+op.LinkVia+"="+v, &to) {
				rec.Links = []SpanLink{{TraceID: TraceIDFor(e.NS, to.W, to.A), SpanID: RootSpanIDFor(e.NS, to.W, to.A), Attrs: pickPresent(ev.Attrs, op.LinkAttrs)}}
			}
		}
		e.out(rec)
		if pk != "" {
			pr.Closed, pr.Emitted, pr.Role = true, true, op.Role
			e.Store.Put(pk, pr)
		}
	default:
		return fmt.Errorf("unknown op %q", op.Do)
	}
	return nil
}

func pickPresent(src map[string]any, keys []string) map[string]any {
	out := map[string]any{}
	for _, k := range keys {
		if v, ok := src[k]; ok {
			out[k] = v
		}
	}
	return out
}

// emitPhase emits (or re-emits) a closed phase. If its workflow cannot be
// resolved yet it is parked under pe/<key>=<value> until an alias appears.
func (e *Engine) emitPhase(pk string, pr *phaseRec) {
	if pr.Ref == nil && !e.F.NoAlias {
		var r Ref
		if v := pr.LocalKey; pr.KeyName != "" && !strings.Contains(pr.KeyName, ",") && e.Store.Get("al/"+pr.KeyName+"="+v, &r) {
			pr.Ref = &r
		}
	}
	rec := SpanRecord{SpanID: PhaseSpanIDFor(e.NS, pr.Role, pr.LocalKey), Name: pr.Name, Kind: pr.Kind,
		Start: pr.Start, End: pr.End, Attrs: map[string]any{}, Events: pr.Events, Error: pr.Err}
	if e.F.NoStarts {
		rec.Start = pr.End
	}
	mergeAbsent(rec.Attrs, pr.Attrs)
	if pr.Inferred {
		rec.Attrs["tracearr.inferred"] = "start"
	}
	switch {
	case pr.Ref != nil:
		rec.TraceID = TraceIDFor(e.NS, pr.Ref.W, pr.Ref.A)
		rec.ParentID = RootSpanIDFor(e.NS, pr.Ref.W, pr.Ref.A)
	case e.F.NoAlias:
		// L0 fallback: a trace derived from the only key we have; orphan root-less trace.
		rec.TraceID = TraceIDFor(e.NS, "orphan:"+pr.KeyName+"="+pr.LocalKey, 1)
	default:
		var pend []string
		pek := "pe/" + pr.KeyName + "=" + pr.LocalKey
		e.Store.Get(pek, &pend)
		if !slices.Contains(pend, pk) {
			pend = append(pend, pk)
		}
		e.Store.Put(pek, pend)
		e.Store.Put(pk, pr)
		e.Stats.Parked++
		return
	}
	e.out(rec)
	pr.Emitted = true
	e.Store.Put(pk, pr)
}

func (e *Engine) out(r SpanRecord) {
	e.Stats.Emissions++
	e.Out.Emit(r)
}
