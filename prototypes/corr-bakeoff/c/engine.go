package c

// Model C on a KV store. Rules are YAML (rules.go); the engine is a small op interpreter.
// Every span is emitted complete with IDs that are pure functions of business keys (ids.go).
// State, all in one transaction per event (kv.Store.Update), prefixes under c/:
//
//	dd/<event id>          dedup set (TTL-pruned by Sweep)
//	al/<key>=<value>       alias: key -> (workflow, attempt)
//	wf/<workflow>          current attempt, open flag, origin, root start/attrs/events, link attrs
//	ph/<role>/<local key>  phase record (start, attrs, events, items, end)
//	pe/<key>=<value>       phases waiting for an alias before they can be emitted

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/danielriddell21/tracearr/prototypes/corr-bakeoff/core"
	"github.com/danielriddell21/tracearr/prototypes/corr-bakeoff/kv"
)

// Features: each flag REMOVES one kind of state (all false = full model).
type Features struct {
	NoDedup bool
}

type Stats struct {
	Events, Ignored, Deduped, Emissions, Amends, Parked, Unroutable, Pruned int
}

type Ref struct {
	W string `json:"w"`
	A int    `json:"a"`
	E int64  `json:"e,omitempty"` // workflow epoch, see ids.go
}

type wfState struct {
	Attempt   int              `json:"attempt"`
	Epoch     int64            `json:"epoch"`
	Open      bool             `json:"open"`
	Origin    string           `json:"origin"`
	Start     time.Time        `json:"start"`
	Attrs     map[string]any   `json:"attrs"`
	LinkAttrs map[string]any   `json:"link_attrs,omitempty"`
	Events    []core.SpanEvent `json:"events,omitempty"`
	LastSeen  time.Time        `json:"last_seen"`
}

type phaseRec struct {
	Role     string           `json:"role"`
	LocalKey string           `json:"lk"`
	BaseKey  string           `json:"bk,omitempty"`
	KeyName  string           `json:"kn"`
	Name     string           `json:"name,omitempty"`
	Kind     string           `json:"kind,omitempty"`
	HasStart bool             `json:"has_start,omitempty"`
	Start    time.Time        `json:"start"`
	Attrs    map[string]any   `json:"attrs,omitempty"`
	Events   []core.SpanEvent `json:"events,omitempty"`
	Items    []string         `json:"items,omitempty"`
	Closed   bool             `json:"closed,omitempty"`
	End      time.Time        `json:"end"`
	Err      string           `json:"err,omitempty"`
	Inferred bool             `json:"inferred,omitempty"`
	Emitted  bool             `json:"emitted,omitempty"`
	Ref      *Ref             `json:"ref,omitempty"`
}

type Engine struct {
	NS     string
	Rules  []Rule
	Derive []core.Derivation
	Store  kv.Store
	Out    core.Sink
	F      Features
	Warn   core.Warner
	Strat  core.Strategy
	// Retention is the janitor TTL in event time (default DefaultRetention).
	Retention time.Duration

	smu   sync.Mutex
	stats Stats
}

func NewEngine(ns string, rs *RuleSet, st kv.Store, out core.Sink) (*Engine, error) {
	strat, err := core.ByName(rs.LongSpan)
	if err != nil {
		return nil, err
	}
	core.PrepareDerive(rs.Derive)
	e := &Engine{NS: ns, Rules: rs.Rules, Derive: rs.Derive, Store: st, Out: out, Warn: func(string) {}, Strat: strat, Retention: DefaultRetention}
	return e, core.Drain(st, out)
}

func (e *Engine) Close() error { return nil }
func (e *Engine) Stats() Stats { e.smu.Lock(); defer e.smu.Unlock(); return e.stats }

// run is one transaction's working set.
type run struct {
	*Engine
	st    txStore
	tx    kv.Tx
	cands []string // workflow id candidates of the current event (multi-valued keys)
	d     Stats
	buf   []core.SpanRec
}

func (e *Engine) Process(ev Event) error {
	ev = core.ApplyDerive(e.Derive, ev)
	var d Stats
	err := e.Store.Update(func(tx kv.Tx) error {
		r := &run{Engine: e, st: txStore{tx}, tx: tx}
		defer func() { d = r.d }()
		r.d.Events++
		if !e.F.NoDedup && ev.ID != "" {
			var x time.Time
			if r.st.Get("dd/"+ev.ID, &x) {
				r.d.Deduped++
				return nil
			}
		}
		r.maybeSweep(ev.Time)
		rule := r.match(ev)
		if rule == nil {
			r.d.Ignored++
			if r.typeKnown(ev.Type) {
				e.Warn(fmt.Sprintf("%s: skipped, a required key is missing (rule has/lacks not satisfied)", ev.Type))
			}
			return nil
		}
		ref, ok := r.resolve(rule, ev)
		if !ok {
			r.d.Unroutable++
			e.Warn(fmt.Sprintf("%s: no workflow key could be built (missing join key); ops needing a workflow are skipped", ev.Type))
		}
		for _, op := range rule.Ops {
			if err := r.apply(op, ev, &ref, &ok); err != nil {
				return fmt.Errorf("%s %s: %w", ev.Type, op.Do, err)
			}
		}
		if !e.F.NoDedup && ev.ID != "" {
			r.st.Put("dd/"+ev.ID, ev.Time) // same transaction as the state change
		}
		core.Enqueue(tx, r.buf)
		return nil
	})
	e.smu.Lock()
	e.stats = addStats(e.stats, d)
	e.smu.Unlock()
	if err != nil {
		return err
	}
	return core.Drain(e.Store, e.Out)
}

func addStats(a, b Stats) Stats {
	return Stats{a.Events + b.Events, a.Ignored + b.Ignored, a.Deduped + b.Deduped, a.Emissions + b.Emissions, a.Amends + b.Amends, a.Parked + b.Parked, a.Unroutable + b.Unroutable, a.Pruned + b.Pruned}
}

// DefaultRetention bounds every record that is only needed for late events: dedup ids, consumed
// phases, idle workflow records and their aliases.
const DefaultRetention = 30 * 24 * time.Hour

// maybeSweep runs the janitor inside the event transaction, at most once per 24 h of event time.
func (e *run) maybeSweep(now time.Time) {
	var last time.Time
	e.st.Get("c/sweep", &last)
	if now.Sub(last) < 24*time.Hour {
		return
	}
	e.st.Put("c/sweep", now)
	e.d.Pruned += sweep(e.tx, now, e.Retention)
}

// Sweep is exposed for tests and for a wall-clock janitor.
func (e *Engine) Sweep(now time.Time) (pruned int, err error) {
	err = e.Store.Update(func(tx kv.Tx) error { pruned = sweep(tx, now, e.Retention); return nil })
	return
}

func sweep(tx kv.Tx, now time.Time, ttl time.Duration) int {
	st := txStore{tx}
	var dead []string
	gone := map[string]bool{}
	tx.Scan("dd/", func(k string, v []byte) bool {
		var t time.Time
		if st.Get(k, &t) && now.Sub(t) > ttl {
			dead = append(dead, k)
		}
		return true
	})
	tx.Scan("ph/", func(k string, v []byte) bool {
		var p phaseRec
		if st.Get(k, &p) && p.Closed && p.Emitted && now.Sub(p.End) > ttl {
			dead = append(dead, k)
		}
		return true
	})
	tx.Scan("wf/", func(k string, v []byte) bool {
		var w wfState
		if st.Get(k, &w) && !w.Open && now.Sub(w.LastSeen) > ttl {
			dead = append(dead, k)
			gone[strings.TrimPrefix(k, "wf/")] = true
		}
		return true
	})
	tx.Scan("al/", func(k string, v []byte) bool {
		var r Ref
		if st.Get(k, &r) && gone[r.W] {
			dead = append(dead, k)
		}
		return true
	})
	tx.Scan("wa/", func(k string, v []byte) bool {
		var w string
		if st.Get(k, &w) && gone[w] {
			dead = append(dead, k)
		}
		return true
	})
	for _, k := range dead {
		tx.Del(k)
	}
	return len(dead)
}

type txStore struct{ tx kv.Tx }

func (s txStore) Get(k string, v any) bool { return kv.GetJSON(s.tx, k, v) }
func (s txStore) Put(k string, v any)      { kv.PutJSON(s.tx, k, v) }
func (s txStore) Del(k string)             { s.tx.Del(k) }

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

func (e *run) typeKnown(t string) bool {
	for i := range e.Rules {
		if e.Rules[i].matchType(t) {
			return true
		}
	}
	return false
}

func (e *run) match(ev Event) *Rule {
	for i := range e.Rules {
		r := &e.Rules[i]
		if !r.matchType(ev.Type) {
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

func (e *run) resolve(r *Rule, ev Event) (Ref, bool) {
	if r.Via != "" {
		var ref Ref
		if v := ev.Key(r.Via); v != "" && e.st.Get("al/"+r.Via+"="+v, &ref) {
			return ref, true
		}
	}
	for _, t := range r.Workflow {
		cands, ok := expandAll(t, ev)
		if !ok {
			continue
		}
		w := cands[0]
		for _, c := range cands { // multi-valued join key (one request, seasons 1 and 2): any candidate may already be aliased
			var canon string
			if e.st.Get("wa/"+c, &canon) {
				w = canon
				break
			}
		}
		e.cands = cands
		if r.StaticAttempt {
			a, err := strconv.Atoi(ev.Key("cicd.attempt"))
			if err != nil || a < 1 {
				a = 1
			}
			return Ref{W: w, A: a}, true
		}
		var st wfState
		e.st.Get("wf/"+w, &st)
		return Ref{W: w, A: st.Attempt, E: st.Epoch}, true // A may be 0 until root.open
	}
	return Ref{}, false
}

// expandAll is expand over every value of multi-valued keys (cross product); ok=false if a key is missing.
func expandAll(tmpl string, ev Event) ([]string, bool) {
	res := []string{tmpl}
	for _, m := range ph.FindAllString(tmpl, -1) {
		name := m[1 : len(m)-1]
		var vals []string
		switch {
		case name == "source":
			vals = []string{ev.Source}
		case strings.HasPrefix(name, "attr:"):
			if a, has := ev.Attrs[name[5:]]; has {
				vals = []string{fmt.Sprint(a)}
			}
		default:
			vals = ev.KeyAll(name)
		}
		if len(vals) == 0 {
			return nil, false
		}
		var next []string
		for _, r := range res {
			for _, v := range vals {
				next = append(next, strings.Replace(r, m, v, 1))
			}
		}
		res = next
	}
	return res, true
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

// pkey builds the phase record key. With scope "attempt" the local key is suffixed by the
// workflow attempt the event resolved to, so a reused downloadId in a later attempt is a new phase.
func (e *run) pkey(op Op, ev Event, ref *Ref, ok *bool) (pk, lk, base string, has bool) {
	base, has = localKey(op.Key, ev)
	if !has {
		return
	}
	lk = base
	if op.Scope == "attempt" && *ok && ref.A > 0 {
		lk = base + "@" + strconv.Itoa(ref.A)
	}
	return "ph/" + op.Role + "/" + lk, lk, base, true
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

func status(err string) string {
	if err != "" {
		return "ERROR"
	}
	return "OK"
}

func (e *run) apply(op Op, ev Event, ref *Ref, ok *bool) error {
	switch op.Do {
	case "root.open":
		if !*ok {
			return nil
		}
		var st wfState
		e.st.Get("wf/"+ref.W, &st)
		fresh := false
		if st.Attempt == 0 || !st.Open {
			if st.Attempt == 0 {
				st.Epoch = ev.Time.UnixNano()
			}
			st.Attempt++
			st.Open, st.Origin, st.Start, st.Attrs, st.Events, st.LinkAttrs = true, op.Origin, ev.Time, map[string]any{}, nil, nil
			if st.Origin == "" {
				st.Origin = ev.Source
			}
			if st.Attempt > 1 { // D19: neutral label; "upgrade" only once an import confirms it
				st.LinkAttrs = map[string]any{}
				for k, v := range op.NewAttempt {
					st.Attrs[k], st.LinkAttrs[k] = v, v
				}
			}
			fresh = true
		}
		mergeAbsent(st.Attrs, pick(ev.Attrs, op.Attrs))
		ref.A, ref.E = st.Attempt, st.Epoch
		for _, c := range e.cands { // every other value of a multi-valued workflow key routes here too
			if c != ref.W {
				e.st.Put("wa/"+c, ref.W)
			}
		}
		st.LastSeen = ev.Time
		e.st.Put("wf/"+ref.W, st)
		if fresh {
			rec := e.rootRec(ref, st, op.Name, op.Kind, ev.Time, st.Start, nil)
			e.emit(e.Strat.RootOpen(e.tx, rec))
		}

	case "root.event":
		var st wfState
		if !*ok || !e.st.Get("wf/"+ref.W, &st) || !st.Open {
			return nil
		}
		st.Events = append(st.Events, core.SpanEvent{Name: op.Event, Time: ev.Time})
		e.st.Put("wf/"+ref.W, st)

	case "root.confirm":
		var st wfState
		if !*ok || !e.st.Get("wf/"+ref.W, &st) || !st.Open || st.Attempt < 2 || st.Attempt != ref.A {
			return nil
		}
		if op.IfAttr != "" && ev.Attrs[op.IfAttr] == nil {
			return nil
		}
		for k, v := range op.Set {
			st.Attrs[k] = v
		}
		if st.LinkAttrs == nil {
			st.LinkAttrs = map[string]any{}
		}
		for k, v := range op.LinkSet {
			st.LinkAttrs[k] = v
		}
		e.st.Put("wf/"+ref.W, st)

	case "root.close":
		var st wfState
		if !*ok || !e.st.Get("wf/"+ref.W, &st) || !st.Open || st.Attempt != ref.A {
			return nil // late/duplicate close, or close for an older attempt
		}
		if len(op.IfOrigin) > 0 && !slices.Contains(op.IfOrigin, st.Origin) {
			return nil
		}
		if op.RequireClosed != "" {
			rop := op
			rop.Role = op.RequireClosed
			pk, _, _, has := e.pkey(rop, ev, ref, ok)
			var pr phaseRec
			if !has || !e.st.Get(pk, &pr) || !pr.Closed {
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
		rec := e.rootRec(ref, st, op.Name, op.Kind, ev.Time, st.Start, attrs)
		rec.Attrs = attrs
		rec.Status, rec.ErrorType = status(errOf(ev)), errOf(ev)
		if n, ok2 := expand(op.Name, Event{Source: ev.Source, Attrs: attrs, Keys: ev.Keys}); ok2 {
			rec.Name = n
		}
		e.emit(e.Strat.RootClose(e.tx, rec))
		st.Open = false
		st.LastSeen = ev.Time
		e.st.Put("wf/"+ref.W, st)

	case "alias":
		v := ev.Key(op.Key)
		if !*ok || ref.A == 0 || v == "" {
			return nil
		}
		name := op.Key
		if op.As != "" {
			name = op.As
		}
		e.st.Put("al/"+name+"="+v, *ref)
		// flush phases that closed before this alias existed
		var pend []string
		if e.st.Get("pe/"+name+"="+v, &pend) {
			for _, pk := range pend {
				var pr phaseRec
				if e.st.Get(pk, &pr) && !pr.Emitted {
					r := *ref
					pr.Ref = &r
					e.emitPhase(pk, &pr)
				}
			}
			e.st.Del("pe/" + name + "=" + v)
		}

	case "phase.open":
		pk, lk, base, has := e.pkey(op, ev, ref, ok)
		if !has {
			return nil
		}
		var pr phaseRec
		e.st.Get(pk, &pr)
		if pr.HasStart || pr.Closed {
			return nil // duplicate/late open: first one wins
		}
		pr.Role, pr.LocalKey, pr.BaseKey, pr.KeyName, pr.Kind, pr.HasStart, pr.Start = op.Role, lk, base, op.Key, op.Kind, true, ev.Time
		pr.Name, _ = expand(op.Name, ev)
		pr.Attrs = pick(ev.Attrs, op.Attrs)
		if op.Items != "" {
			pr.Items = ev.KeyAll(op.Items)
		}
		if *ok && ref.A > 0 {
			r := *ref
			pr.Ref = &r
		}
		e.st.Put(pk, pr)

	case "phase.close", "phase.item_done":
		pk, lk, base, has := e.pkey(op, ev, ref, ok)
		if !has {
			return nil
		}
		var pr phaseRec
		e.st.Get(pk, &pr)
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
				e.st.Put(pk, pr)
				return nil
			}
		} else {
			if op.OnlyIfError && errOf(ev) == "" {
				return nil
			}
			if !pr.HasStart {
				pr.Role, pr.LocalKey, pr.BaseKey, pr.KeyName, pr.Kind, pr.Start, pr.Inferred = op.Role, lk, base, op.Key, op.Kind, ev.Time, true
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
		pk, lk, base, has := e.pkey(op, ev, ref, ok)
		if !has {
			return nil
		}
		var pr phaseRec
		if e.st.Get(pk, &pr) && pr.Closed {
			return nil
		}
		pr = phaseRec{Role: op.Role, LocalKey: lk, BaseKey: base, KeyName: op.Key, Kind: op.Kind, Start: ev.Time, End: ev.Time, Closed: true, HasStart: true,
			Attrs: pick(ev.Attrs, op.Attrs), Err: errOf(ev)}
		pr.Name, _ = expand(op.Name, ev)
		found := false
		if sk := ev.Key(op.StartKey); sk != "" {
			for _, sf := range op.StartFrom { // "download.end", "grab.start"
				role, field, _ := strings.Cut(sf, ".")
				var o phaseRec
				ok2 := e.st.Get("ph/"+role+"/"+sk+scopeSuffix(op, ref, ok), &o)
				if !ok2 && op.Scope == "attempt" {
					ok2 = e.st.Get("ph/"+role+"/"+sk, &o)
				}
				if ok2 && o.HasStart {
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
		pk, lk, base, has := e.pkey(op, ev, ref, ok)
		if !has {
			return nil
		}
		var pr phaseRec
		e.st.Get(pk, &pr)
		if pr.Role == "" {
			pr.Role, pr.LocalKey, pr.BaseKey, pr.KeyName = op.Role, lk, base, op.Key
		}
		for _, x := range pr.Events { // idempotent enrichment
			if x.Name == op.Event && x.Time.Equal(ev.Time) {
				return nil
			}
		}
		pr.Events = append(pr.Events, core.SpanEvent{Name: op.Event, Time: ev.Time, Attrs: pickPresent(ev.Attrs, op.Attrs)})
		if pr.Emitted {
			e.d.Amends++
			e.emitPhase(pk, &pr) // SAME span ID, emitted again with the extra event
			return nil
		}
		e.st.Put(pk, pr)

	case "span.complete":
		// githubreceiver-style: the end event carries its own start time.
		if !*ok {
			return nil
		}
		start := ev.Time
		if s, _ := ev.Attrs[op.StartAttr].(string); s != "" {
			if t, err := time.Parse(time.RFC3339, s); err == nil {
				start = t
			}
		}
		rec := core.SpanRec{TraceID: TraceIDFor(e.NS, ref.W, ref.E, ref.A), Kind: op.Kind, Start: start, End: ev.Time,
			Attrs: pick(ev.Attrs, op.Attrs), Status: status(errOf(ev)), ErrorType: errOf(ev)}
		rec.Name, _ = expand(op.Name, ev)
		if strings.TrimSpace(rec.Name) == "" {
			rec.Name = op.Role // D14: missing name field must not give an unnamed span
		}
		var pr phaseRec
		pk := ""
		if op.Role == "root" {
			rec.SpanID = RootSpanIDFor(e.NS, ref.W, ref.E, ref.A)
		} else {
			var lk string
			var has bool
			pk, lk, _, has = e.pkey(op, ev, ref, ok)
			if !has {
				return nil
			}
			e.st.Get(pk, &pr)
			if pr.Closed {
				return nil
			}
			rec.SpanID = PhaseSpanIDFor(e.NS, op.Role, lk)
			rec.ParentID = RootSpanIDFor(e.NS, ref.W, ref.E, ref.A)
			rec.Events = pr.Events
		}
		if op.LinkVia != "" {
			var to Ref
			if v := ev.Key(op.LinkVia); v != "" && e.st.Get("al/"+op.LinkVia+"="+v, &to) {
				rec.Links = []core.Link{{TraceID: TraceIDFor(e.NS, to.W, to.E, to.A), SpanID: RootSpanIDFor(e.NS, to.W, to.E, to.A), Attrs: pickPresent(ev.Attrs, op.LinkAttrs)}}
			}
		}
		if op.Role == "root" {
			e.emit([]core.SpanRec{rec}) // self-describing run: complete in one event, no open/close lifecycle
		} else {
			e.emit(e.Strat.Step(e.tx, rec))
		}
		if pk != "" {
			pr.Closed, pr.Emitted, pr.Role = true, true, op.Role
			e.st.Put(pk, pr)
		}
	default:
		return fmt.Errorf("unknown op %q", op.Do)
	}
	return nil
}

func scopeSuffix(op Op, ref *Ref, ok *bool) string {
	if op.Scope == "attempt" && *ok && ref.A > 0 {
		return "@" + strconv.Itoa(ref.A)
	}
	return ""
}

func (e *run) rootRec(ref *Ref, st wfState, name, kind string, end, start time.Time, attrs map[string]any) core.SpanRec {
	if attrs == nil {
		attrs = core.Cp(st.Attrs)
	}
	r := core.SpanRec{TraceID: TraceIDFor(e.NS, ref.W, ref.E, ref.A), SpanID: RootSpanIDFor(e.NS, ref.W, ref.E, ref.A), Name: name, Kind: kind,
		Start: start, End: end, Status: "UNSET", Attrs: attrs, Events: append([]core.SpanEvent(nil), st.Events...)}
	if n, ok := expand(name, Event{Attrs: attrs}); ok {
		r.Name = n
	}
	if strings.TrimSpace(r.Name) == "" {
		r.Name = "root"
	}
	if ref.A > 1 {
		la := core.Cp(st.LinkAttrs)
		r.Links = []core.Link{{TraceID: TraceIDFor(e.NS, ref.W, ref.E, ref.A-1), SpanID: RootSpanIDFor(e.NS, ref.W, ref.E, ref.A-1), Attrs: la}}
	}
	return r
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
func (e *run) emitPhase(pk string, pr *phaseRec) {
	base := pr.BaseKey
	if base == "" {
		base = pr.LocalKey
	}
	if pr.Ref == nil {
		var r Ref
		if pr.KeyName != "" && !strings.Contains(pr.KeyName, ",") && e.st.Get("al/"+pr.KeyName+"="+base, &r) {
			pr.Ref = &r
		}
	}
	if strings.TrimSpace(pr.Name) == "" { // D14: a missing name field must not produce an unnamed span
		pr.Name = pr.Role
	}
	rec := core.SpanRec{SpanID: PhaseSpanIDFor(e.NS, pr.Role, pr.LocalKey), Name: pr.Name, Kind: pr.Kind,
		Start: pr.Start, End: pr.End, Attrs: map[string]any{}, Events: pr.Events, Status: status(pr.Err), ErrorType: pr.Err}
	mergeAbsent(rec.Attrs, pr.Attrs)
	if pr.Inferred {
		rec.Attrs["tracearr.inferred"] = "start"
	}
	if pr.Ref == nil {
		var pend []string
		pek := "pe/" + pr.KeyName + "=" + base
		e.st.Get(pek, &pend)
		if !slices.Contains(pend, pk) {
			pend = append(pend, pk)
		}
		e.st.Put(pek, pend)
		e.st.Put(pk, pr)
		e.d.Parked++
		return
	}
	rec.TraceID = TraceIDFor(e.NS, pr.Ref.W, pr.Ref.E, pr.Ref.A)
	rec.ParentID = RootSpanIDFor(e.NS, pr.Ref.W, pr.Ref.E, pr.Ref.A)
	e.emit(e.Strat.Step(e.tx, rec))
	pr.Emitted = true
	e.st.Put(pk, pr)
}

func (e *run) emit(rs []core.SpanRec) {
	e.d.Emissions += len(rs)
	e.buf = append(e.buf, rs...)
}

var _ = path.Match
