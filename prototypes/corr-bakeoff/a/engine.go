package a

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/danielriddell21/tracearr/prototypes/corr-bakeoff/core"
	"github.com/danielriddell21/tracearr/prototypes/corr-bakeoff/kv"
	contract "github.com/danielriddell21/tracearr/prototypes/fixtures"
)

// Model A on a KV store. Layout (all JSON):
//
//	a/meta            seq, event-time high-water mark, last sweep, stats
//	a/i/<id>          instance (open: full; closed: identity only)
//	a/open/<id>       marker for open instances (so sweeps do not decode closed ones)
//	a/ix/<wf>|<k>     open-instance index: key -> instance id
//	a/cl/<wf>|<k>     closed instances by key (attempt / link lookups), oldest first
//	a/pk              parked events
//	a/seen/<event id> dedup set (event time), TTL 30 d of event time
//	ob/*, lp/*        outbox and strategy state (core)

// ---- persistent model --------------------------------------------------------------

type Instance struct {
	ID, WF      string
	Attempt     int
	TraceID     string
	RootID      string
	State       string
	StartedBy   string
	Start, Last time.Time
	Keys        []string
	Attrs       map[string]any
	Events      []core.SpanEvent
	Links       []core.Link
	Spans       map[string]*Span // role|disc
	IsClosed    bool
	ClosedAt    time.Time
	Status      string
}

type Span struct {
	Role, Disc string
	ID, Name   string
	Start, End time.Time
	Done       bool
	Flushed    bool
	FlushAt    time.Time
	Status     string
	ErrType    string
	Attrs      map[string]any
	Events     []core.SpanEvent
	Pending    map[string]bool
	Inferred   bool
}

type Parked struct {
	WF string
	Ev contract.Event
}

type meta struct {
	Seq       int
	HW        time.Time
	LastSweep time.Time
	LastPrune time.Time
	Stats     map[string]int
}

type Result string

const (
	Applied Result = "applied"
	Parked_ Result = "parked"
	Dup     Result = "duplicate"
	Ignored Result = "ignored"
)

// ---- engine ------------------------------------------------------------------

// SweepEvery is how much event time may pass between full sweeps of open instances
// (idle timeouts, park TTL, settle flushes of untouched instances).
const SweepEvery = time.Minute

// DedupTTL bounds the dedup set (event time).
var DedupTTL = 30 * 24 * time.Hour

type Engine struct {
	def   *Def
	store kv.Store
	sink  core.Sink
	Warn  core.Warner
	strat map[string]core.Strategy
	mu    sync.Mutex // unused: correctness comes from store.Update
}

func Open(def *Def, store kv.Store, sink core.Sink) (*Engine, error) {
	e := &Engine{def: def, store: store, sink: sink, strat: map[string]core.Strategy{}, Warn: func(string) {}}
	core.PrepareDerive(def.Derive)
	for _, w := range def.Workflows {
		s, err := core.ByName(w.LongSpan)
		if err != nil {
			return nil, err
		}
		e.strat[w.Name] = s
	}
	return e, core.Drain(store, sink) // at-least-once: whatever a crash left in the outbox goes out first
}

func (e *Engine) Close() error { return nil }

func (e *Engine) Stats() map[string]int {
	var m meta
	_ = e.store.Update(func(tx kv.Tx) error { kv.GetJSON(tx, "a/meta", &m); return nil })
	return m.Stats
}

// sess is the working set of one transaction.
type sess struct {
	e      *Engine
	tx     kv.Tx
	m      meta
	insts  map[string]*Instance
	orig   map[string][]byte
	parked []*Parked
	pload  bool
	pdirty bool
	dirt   bool
	out    []core.SpanRec
}

func (e *Engine) run(fn func(s *sess) error) error {
	err := e.store.Update(func(tx kv.Tx) error {
		s := &sess{e: e, tx: tx, insts: map[string]*Instance{}, orig: map[string][]byte{}}
		kv.GetJSON(tx, "a/meta", &s.m)
		if s.m.Stats == nil {
			s.m.Stats = map[string]int{}
		}
		if err := fn(s); err != nil {
			return err
		}
		return s.commit()
	})
	if err != nil {
		return err
	}
	return core.Drain(e.store, e.sink)
}

func (s *sess) commit() error {
	for id, in := range s.insts {
		b, _ := json.Marshal(in)
		if string(b) != string(s.orig[id]) {
			s.tx.Put("a/i/"+id, b)
		}
		if in.IsClosed {
			s.tx.Del("a/open/" + id)
		} else {
			s.tx.Put("a/open/"+id, nil)
		}
	}
	if s.pdirty {
		kv.PutJSON(s.tx, "a/pk", s.parked)
	}
	kv.PutJSON(s.tx, "a/meta", s.m)
	core.Enqueue(s.tx, s.out)
	return nil
}

func (s *sess) inst(id string) *Instance {
	if in, ok := s.insts[id]; ok {
		return in
	}
	b, ok := s.tx.Get("a/i/" + id)
	if !ok {
		return nil
	}
	var in Instance
	if json.Unmarshal(b, &in) != nil {
		return nil
	}
	s.insts[id], s.orig[id] = &in, b
	return &in
}

func (s *sess) getParked() []*Parked {
	if !s.pload {
		kv.GetJSON(s.tx, "a/pk", &s.parked)
		s.pload = true
	}
	return s.parked
}

func (s *sess) ixGet(k string) (string, bool) {
	b, ok := s.tx.Get("a/ix/" + k)
	return string(b), ok
}
func (s *sess) closedIDs(k string) []string {
	var ids []string
	kv.GetJSON(s.tx, "a/cl/"+k, &ids)
	return ids
}

// Process feeds one normalised event. Time is taken from ev.Time only.
func (e *Engine) Process(ev contract.Event) (Result, error) {
	ev = core.ApplyDerive(e.def.Derive, ev)
	res := Ignored
	err := e.run(func(s *sess) error {
		if ev.Time.After(s.m.HW) {
			s.m.HW = ev.Time
		}
		if ev.ID != "" {
			if _, dup := s.tx.Get("a/seen/" + ev.ID); dup {
				s.m.Stats["dup"]++
				res = Dup
				return nil
			}
			kv.PutJSON(s.tx, "a/seen/"+ev.ID, ev.Time)
		}
		for _, wf := range e.def.Workflows {
			switch s.deliver(wf, ev, false) {
			case outApplied:
				res = Applied
			case outPark:
				if res != Applied {
					res = Parked_
				}
			}
		}
		if res == Ignored && !e.matchesAny(ev) {
			s.m.Stats["unmatched"]++
		}
		s.replay()
		s.tick(s.m.HW, false)
		return nil
	})
	return res, err
}

func (e *Engine) matchesAny(ev contract.Event) bool {
	for _, wf := range e.def.Workflows {
		for _, t := range wf.Transitions {
			if t.matches(ev.Type) {
				return true
			}
		}
	}
	return false
}

// Advance moves the clock (idle timeouts, park TTL, settle flushes) without an event.
func (e *Engine) Advance(t time.Time) error {
	return e.run(func(s *sess) error {
		if t.After(s.m.HW) {
			s.m.HW = t
		}
		s.tick(t, true)
		return nil
	})
}

type outcome int

const (
	outNone outcome = iota
	outApplied
	outPark
	outDrop
)

func (s *sess) deliver(wf *Workflow, ev contract.Event, replay bool) outcome {
	var trs []*Transition
	for _, t := range wf.Transitions {
		if t.matches(ev.Type) && matchAttrs(t.When, ev) {
			trs = append(trs, t)
		}
	}
	if len(trs) == 0 {
		return outNone
	}
	inst := s.lookup(wf, ev)
	created := false
	if inst == nil {
		var start *Transition
		park := false
		for _, t := range trs {
			if t.Start && start == nil {
				start = t
			}
			if t.Early == "park" {
				park = true
			}
		}
		if start == nil {
			if park {
				if !replay {
					s.parked = append(s.getParked(), &Parked{WF: wf.Name, Ev: ev})
					s.pdirty = true
					s.m.Stats["parked"]++
				}
				return outPark
			}
			s.m.Stats["dropped_unroutable"]++
			s.e.Warn(fmt.Sprintf("%s: no workflow instance for %s (join key missing or unknown); event dropped", wf.Name, ev.Type))
			return outDrop
		}
		inst = s.create(wf, ev, start)
		created = true
	}
	s.bind(wf, inst, ev)
	outAt := len(s.out)
	any := false
	for _, t := range trs {
		if len(t.From) > 0 && !contains(t.From, inst.State) {
			continue
		}
		s.apply(wf, inst, t, ev)
		any = true
		if inst.IsClosed {
			break
		}
	}
	if created { // anchor goes out before whatever the first event closed
		open := s.e.strat[wf.Name].RootOpen(s.tx, s.rootRec(wf, inst, inst.Start, "UNSET", ""))
		s.out = append(s.out[:outAt], append(open, s.out[outAt:]...)...)
	}
	if ev.Time.After(inst.Last) {
		inst.Last = ev.Time
	}
	if !inst.IsClosed {
		s.settle(wf, inst, ev.Time)
	}
	if any {
		return outApplied
	}
	return outDrop
}

func (s *sess) emit(r []core.SpanRec) { s.out = append(s.out, r...) }

// replay retries parked events until no more make progress.
func (s *sess) replay() {
	for s.dirt {
		s.dirt = false
		ps := s.getParked()
		sort.SliceStable(ps, func(i, j int) bool { return ps[i].Ev.Time.Before(ps[j].Ev.Time) })
		var rest []*Parked
		for _, p := range ps {
			wf := s.e.wf(p.WF)
			if s.deliver(wf, p.Ev, true) == outPark {
				rest = append(rest, p)
			} else {
				s.m.Stats["replayed"]++
			}
		}
		if len(rest) != len(ps) {
			s.pdirty = true
		}
		s.parked = rest
	}
}

func (e *Engine) wf(name string) *Workflow {
	for _, w := range e.def.Workflows {
		if w.Name == name {
			return w
		}
	}
	return nil
}

// tick: park TTL, idle timeouts and settle flushes of open instances, dedup TTL, closed retention.
// Full sweeps run at most every SweepEvery of event time (or when forced), so per-event cost stays O(touched).
func (s *sess) tick(now time.Time, force bool) {
	if !force && now.Sub(s.m.LastSweep) < SweepEvery {
		return
	}
	s.m.LastSweep = now
	var rest []*Parked
	for _, p := range s.getParked() {
		if now.Sub(p.Ev.Time) > s.e.wf(p.WF).ParkTTL.D() {
			s.m.Stats["park_expired"]++
			s.pdirty = true
			continue
		}
		rest = append(rest, p)
	}
	s.parked = rest
	var ids []string
	s.tx.Scan("a/open/", func(k string, _ []byte) bool { ids = append(ids, strings.TrimPrefix(k, "a/open/")); return true })
	for _, id := range ids {
		inst := s.inst(id)
		if inst == nil || inst.IsClosed {
			continue
		}
		wf := s.e.wf(inst.WF)
		if now.Sub(inst.Last) > wf.IdleTimeout.D() {
			s.m.Stats["timeouts"]++
			inst.Attrs["workflow.timeout"] = true
			s.closeInstance(wf, inst, inst.Last.Add(wf.IdleTimeout.D()), "UNSET", "")
		} else {
			s.settle(wf, inst, now)
		}
	}
	if now.Sub(s.m.LastPrune) < 24*time.Hour && !force {
		return
	}
	s.m.LastPrune = now
	var dead []string
	s.tx.Scan("a/seen/", func(k string, v []byte) bool { // bounded dedup memory (D8#5)
		var t time.Time
		if json.Unmarshal(v, &t) == nil && now.Sub(t) > DedupTTL {
			dead = append(dead, k)
		}
		return true
	})
	var closed []string
	s.tx.Scan("a/cl/", func(k string, _ []byte) bool { closed = append(closed, k); return true })
	for _, k := range closed { // retention of closed instances
		var keep []string
		for _, id := range s.closedIDs(strings.TrimPrefix(k, "a/cl/")) {
			in := s.inst(id)
			if in == nil { // instance already pruned through another key
				continue
			}
			if now.Sub(in.ClosedAt) > s.e.wf(in.WF).ClosedRetention.D() {
				s.tx.Del("a/i/" + id)
				delete(s.insts, id)
				s.m.Stats["closed_pruned"]++
				continue
			}
			keep = append(keep, id)
		}
		if len(keep) == 0 {
			s.tx.Del(k)
		} else {
			kv.PutJSON(s.tx, k, keep)
		}
	}
	for _, k := range dead {
		s.tx.Del(k)
		s.m.Stats["seen_pruned"]++
	}
}

// ---- keys ----------------------------------------------------------------------

func fmtAny(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case int64:
		return fmt.Sprint(x)
	case bool:
		return fmt.Sprint(x)
	case float64:
		return fmt.Sprint(x)
	}
	return ""
}

func one(ev contract.Event, name string) []string {
	if v := ev.KeyAll(name); len(v) > 0 {
		return v
	}
	if a, ok := ev.Attrs[name]; ok {
		if s := fmtAny(a); s != "" {
			return []string{s}
		}
	}
	return nil
}

// keyVals expands a key spec ("download.id", "media.type+media.tmdb") to "spec=value" strings.
func keyVals(ev contract.Event, spec string) []string {
	res := []string{""}
	for i, p := range strings.Split(spec, "+") {
		vs := one(ev, p)
		if len(vs) == 0 {
			return nil
		}
		var n []string
		for _, r := range res {
			for _, v := range vs {
				if i == 0 {
					n = append(n, v)
				} else {
					n = append(n, r+":"+v)
				}
			}
		}
		res = n
	}
	for i := range res {
		res[i] = spec + "=" + res[i]
	}
	return res
}

func (s *sess) lookup(wf *Workflow, ev contract.Event) *Instance {
	for _, spec := range wf.InstanceKeys {
		for _, k := range keyVals(ev, spec) {
			if id, ok := s.ixGet(wf.Name + "|" + k); ok {
				return s.inst(id)
			}
		}
	}
	return nil
}

// lookupClosed finds the newest closed instance of workflow wfName sharing a key.
func (s *sess) lookupAny(wfName string, specs []string, ev contract.Event) *Instance {
	var best *Instance
	for _, spec := range specs {
		for _, k := range keyVals(ev, spec) {
			if id, ok := s.ixGet(wfName + "|" + k); ok {
				return s.inst(id)
			}
			if ids := s.closedIDs(wfName + "|" + k); len(ids) > 0 {
				c := s.inst(ids[len(ids)-1])
				if c != nil && (best == nil || c.ClosedAt.After(best.ClosedAt)) {
					best = c
				}
			}
		}
	}
	return best
}

func (s *sess) bind(wf *Workflow, inst *Instance, ev contract.Event) {
	for _, spec := range append(append([]string{}, wf.InstanceKeys...), wf.AliasKeys...) {
		for _, k := range keyVals(ev, spec) {
			if _, bound := s.ixGet(wf.Name + "|" + k); bound {
				continue
			}
			if contains(wf.AliasKeys, spec) && !contains(wf.InstanceKeys, spec) {
				inst.Keys = append(inst.Keys, k) // alias: remembered for lookups, never routes
				continue
			}
			s.tx.Put("a/ix/"+wf.Name+"|"+k, []byte(inst.ID))
			inst.Keys = append(inst.Keys, k)
			s.dirt = true // new key learned: parked events may now route
		}
	}
}

func (s *sess) create(wf *Workflow, ev contract.Event, t *Transition) *Instance {
	s.m.Seq++
	inst := &Instance{
		ID: fmt.Sprintf("%s#%d", wf.Name, s.m.Seq), WF: wf.Name, Attempt: 1,
		TraceID: newID(16), RootID: newID(8), StartedBy: ev.Type,
		Start: ev.Time, Last: ev.Time, Attrs: map[string]any{}, Spans: map[string]*Span{},
	}
	s.insts[inst.ID] = inst
	s.dirt = true
	if a := wf.Attempt; a != nil {
		if prior := s.lookupAny(wf.Name, a.Keys, ev); prior != nil && prior.IsClosed {
			inst.Attempt = prior.Attempt + 1
			attrs, root := a.LinkAttrs, a.RootAttrs
			if prior.Status == "ERROR" {
				attrs, root = a.RetryAttrs, a.RetryAttrs
			}
			inst.Links = append(inst.Links, core.Link{TraceID: prior.TraceID, SpanID: prior.RootID, Attrs: cp(attrs)})
			for k, v := range root {
				inst.Attrs[k] = v
			}
		}
		if a.Attr != "" {
			inst.Attrs[a.Attr] = int64(inst.Attempt)
		}
	}
	for _, l := range wf.LinkOnStart {
		for _, o := range s.e.def.Workflows {
			if o.Name != l.Workflow {
				continue
			}
			if other := s.lookupAny(o.Name, []string{l.Key}, ev); other != nil {
				la := map[string]any{}
				for _, a := range l.AttrsFrom {
					if v, ok := ev.Attrs[a]; ok {
						la[a] = v
					}
				}
				inst.Links = append(inst.Links, core.Link{TraceID: other.TraceID, SpanID: other.RootID, Attrs: la})
			}
		}
	}
	return inst
}

func cp(m map[string]string) map[string]any {
	o := map[string]any{}
	for k, v := range m {
		o[k] = v
	}
	return o
}

// ---- transitions -----------------------------------------------------------------

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func globAny(pats []string, s string) bool {
	for _, p := range pats {
		if ok, _ := path.Match(p, s); ok {
			return true
		}
	}
	return false
}

func matchAttrs(m map[string]string, ev contract.Event) bool {
	for k, want := range m {
		got := fmtAny(ev.Attrs[k])
		neg := strings.HasPrefix(want, "!")
		hit := contains(strings.Split(strings.TrimPrefix(want, "!"), "|"), got)
		if hit == neg {
			return false
		}
	}
	return true
}

func copyAttrs(dst, src map[string]any, globs []string, overwrite bool) {
	for k, v := range src {
		if globAny(globs, k) {
			if _, ok := dst[k]; ok && !overwrite {
				continue
			}
			dst[k] = v
		}
	}
}

func render(tpl string, ev contract.Event, fallback map[string]any) string {
	var sb strings.Builder
	for {
		i := strings.Index(tpl, "{")
		j := strings.Index(tpl, "}")
		if i < 0 || j < i {
			sb.WriteString(tpl)
			break
		}
		sb.WriteString(tpl[:i])
		k := tpl[i+1 : j]
		switch {
		case k == "source":
			sb.WriteString(ev.Source)
		default:
			if v, ok := ev.Attrs[k]; ok {
				sb.WriteString(fmtAny(v))
			} else if v, ok := fallback[k]; ok {
				sb.WriteString(fmtAny(v))
			}
		}
		tpl = tpl[j+1:]
	}
	return sb.String()
}

func (s *sess) cond(wf *Workflow, c *Cond, inst *Instance, ev contract.Event) bool {
	if c == nil {
		return true
	}
	if len(c.StartedBy) > 0 && !globAny(c.StartedBy, inst.StartedBy) {
		return false
	}
	if len(c.State) > 0 && !contains(c.State, inst.State) {
		return false
	}
	if !matchAttrs(c.Attrs, ev) {
		return false
	}
	if c.RoleClosed != "" {
		n := 0
		for _, sp := range inst.Spans {
			if sp.Role == c.RoleClosed {
				if !sp.Done {
					return false
				}
				n++
			}
		}
		if n == 0 {
			return false
		}
	}
	return true
}

func (s *sess) apply(wf *Workflow, inst *Instance, t *Transition, ev contract.Event) {
	copyAttrs(inst.Attrs, ev.Attrs, wf.Root.Attrs, false)
	if t.To != "" {
		inst.State = t.To
	}
	for _, a := range t.Do {
		if inst.IsClosed {
			return
		}
		if !s.cond(wf, a.If, inst, ev) {
			continue
		}
		switch {
		case a.Open != "":
			s.open(wf, inst, a.Open, ev)
		case a.Close != "":
			s.close(wf, inst, a, ev)
		case a.Span != "":
			s.complete(wf, inst, a, ev)
		case a.Event != nil:
			s.addEvent(wf, inst, a.Event, ev)
		case a.ConfirmAttempt != nil:
			s.confirm(inst, a.ConfirmAttempt)
		case a.CloseRoot:
			copyAttrs(inst.Attrs, ev.Attrs, a.Set, true)
			st := strings.ToUpper(a.Status)
			if st == "" {
				st = "OK"
			}
			s.closeInstance(wf, inst, ev.Time, st, a.ErrorType)
		}
	}
}

func discOf(sd *SpanDef, ev contract.Event) string {
	var p []string
	for _, b := range sd.By {
		v := one(ev, b)
		if len(v) > 0 {
			p = append(p, v[0])
		} else {
			p = append(p, "")
		}
	}
	return strings.Join(p, "|")
}

// find returns the span for a role addressed by the event; falls back to the
// only span of the role when the event carries no discriminator.
func findSpan(inst *Instance, sd *SpanDef, role string, ev contract.Event, openOnly bool) *Span {
	if sp := inst.Spans[role+"|"+discOf(sd, ev)]; sp != nil && (!openOnly || !sp.Done) {
		return sp
	}
	if discOf(sd, ev) != "" && len(sd.By) > 0 && one(ev, sd.By[0]) != nil {
		return nil // addressed explicitly, and no such span
	}
	var found *Span
	for _, sp := range inst.Spans {
		if sp.Role == role && (!openOnly || !sp.Done) {
			if found != nil {
				return nil
			}
			found = sp
		}
	}
	return found
}

func (s *sess) open(wf *Workflow, inst *Instance, role string, ev contract.Event) *Span {
	sd := wf.Spans[role]
	key := role + "|" + discOf(sd, ev)
	if sp := inst.Spans[key]; sp != nil && !sp.Done {
		copyAttrs(sp.Attrs, ev.Attrs, sd.Attrs, false)
		return sp
	}
	sp := &Span{Role: role, Disc: discOf(sd, ev), ID: newID(8), Start: ev.Time, Attrs: map[string]any{},
		Name: render(sd.Name, ev, inst.Attrs)}
	if strings.TrimSpace(sp.Name) == "" { // D14: a missing name field must not produce an unnamed span
		sp.Name = role
	}
	copyAttrs(sp.Attrs, ev.Attrs, sd.Attrs, false)
	if sd.Children != "" {
		sp.Pending = map[string]bool{}
		for _, v := range ev.KeyAll(sd.Children) {
			sp.Pending[v] = true
		}
	}
	inst.Spans[key] = sp
	return sp
}

func (s *sess) close(wf *Workflow, inst *Instance, a *Action, ev contract.Event) {
	sd := wf.Spans[a.Close]
	sp := findSpan(inst, sd, a.Close, ev, true)
	if sp == nil {
		return
	}
	st := strings.ToUpper(a.Status)
	if st == "" {
		st = "OK"
	}
	if sd.Children != "" && st != "ERROR" { // fan-in: wait for every expected child
		for _, v := range ev.KeyAll(sd.Children) {
			delete(sp.Pending, v)
		}
		if len(sp.Pending) > 0 {
			return
		}
	}
	s.endSpan(sd, sp, ev.Time, st, a.ErrorType, ev, a.Set)
}

func (s *sess) endSpan(sd *SpanDef, sp *Span, at time.Time, st, errType string, ev contract.Event, set []string) {
	sp.End, sp.Done, sp.Status, sp.ErrType = at, true, st, errType
	copyAttrs(sp.Attrs, ev.Attrs, sd.Attrs, true)
	copyAttrs(sp.Attrs, ev.Attrs, set, true)
	sp.FlushAt = at.Add(sd.Settle.D())
}

// complete creates a span and closes it in one step (e.g. an import).
func (s *sess) complete(wf *Workflow, inst *Instance, a *Action, ev contract.Event) {
	sd := wf.Spans[a.Span]
	sp := s.open(wf, inst, a.Span, ev)
	for _, sf := range a.StartFrom {
		role, end, _ := strings.Cut(sf, ".")
		if role == "event" {
			break
		}
		o := wf.Spans[role]
		if o == nil {
			continue
		}
		if src := findSpan(inst, o, role, ev, false); src != nil {
			if end == "end" && src.Done {
				sp.Start = src.End
				break
			} else if end == "start" {
				sp.Start = src.Start
				break
			}
		}
	}
	st := strings.ToUpper(a.Status)
	if st == "" {
		st = "OK"
	}
	s.endSpan(sd, sp, ev.Time, st, a.ErrorType, ev, a.Set)
}

func (s *sess) addEvent(wf *Workflow, inst *Instance, d *EventDef, ev contract.Event) {
	attrs := map[string]any{}
	copyAttrs(attrs, ev.Attrs, d.Attrs, true)
	se := core.SpanEvent{Name: d.Name, Time: ev.Time, Attrs: attrs}
	if d.Role == "root" {
		inst.Events = append(inst.Events, se)
		return
	}
	if sp := findSpan(inst, wf.Spans[d.Role], d.Role, ev, false); sp != nil && !sp.Flushed {
		sp.Events = append(sp.Events, se)
	}
}

// settle flushes finished spans whose settle window has passed (event time).
func (s *sess) settle(wf *Workflow, inst *Instance, now time.Time) {
	for _, sp := range inst.Spans {
		if sp.Done && !sp.Flushed && !sp.FlushAt.After(now) {
			s.flushSpan(wf, inst, sp)
		}
	}
}

func (s *sess) flushSpan(wf *Workflow, inst *Instance, sp *Span) {
	sp.Flushed = true
	attrs := map[string]any{}
	for k, v := range sp.Attrs {
		attrs[k] = v
	}
	if sp.Inferred {
		attrs["tracearr.inferred"] = true
	}
	s.emit(s.e.strat[wf.Name].Step(s.tx, core.SpanRec{
		TraceID: inst.TraceID, SpanID: sp.ID, ParentID: inst.RootID, Name: sp.Name, Kind: wf.Spans[sp.Role].Kind,
		Start: sp.Start, End: sp.End, Status: sp.Status, ErrorType: sp.ErrType, Attrs: attrs, Events: sp.Events,
	}))
}

func (s *sess) rootRec(wf *Workflow, inst *Instance, end time.Time, status, errType string) core.SpanRec {
	attrs := core.Cp(inst.Attrs)
	if errType != "" {
		attrs["error.type"] = errType
	}
	return core.SpanRec{
		TraceID: inst.TraceID, SpanID: inst.RootID, Name: renderRoot(wf, inst), Kind: wf.Root.Kind,
		Start: inst.Start, End: end, Status: status, ErrorType: errType, Attrs: attrs,
		Events: append([]core.SpanEvent(nil), inst.Events...), Links: append([]core.Link(nil), inst.Links...),
	}
}

func (s *sess) closeInstance(wf *Workflow, inst *Instance, at time.Time, status, errType string) {
	keys := make([]string, 0, len(inst.Spans))
	for k := range inst.Spans {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		sp := inst.Spans[k]
		if !sp.Done {
			sp.End, sp.Done, sp.Status, sp.Inferred = at, true, "UNSET", true
		}
		if !sp.Flushed {
			s.flushSpan(wf, inst, sp)
		}
	}
	s.emit(s.e.strat[wf.Name].RootClose(s.tx, s.rootRec(wf, inst, at, status, errType)))
	inst.IsClosed, inst.ClosedAt, inst.Status = true, at, status
	for _, k := range inst.Keys {
		full := wf.Name + "|" + k
		if id, _ := s.ixGet(full); id == inst.ID {
			s.tx.Del("a/ix/" + full)
		}
		ids := append(s.closedIDs(full), inst.ID)
		kv.PutJSON(s.tx, "a/cl/"+full, ids)
	}
	inst.Spans, inst.Events, inst.Attrs = nil, nil, nil // closed instances keep only identity
}

func renderRoot(wf *Workflow, inst *Instance) string {
	if n := render(wf.Root.Name, contract.Event{}, inst.Attrs); strings.TrimSpace(n) != "" {
		return n
	}
	return wf.Name
}

// confirm turns the neutral "new attempt" label into the confirmed reason (D19).
func (s *sess) confirm(inst *Instance, c *Confirm) {
	if inst.Attempt < 2 {
		return
	}
	for k, v := range c.RootAttrs {
		inst.Attrs[k] = v
	}
	if len(inst.Links) > 0 && len(c.LinkAttrs) > 0 {
		inst.Links[0].Attrs = core.Cp(inst.Links[0].Attrs)
		for k, v := range c.LinkAttrs {
			inst.Links[0].Attrs[k] = v
		}
	}
}

func newID(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
