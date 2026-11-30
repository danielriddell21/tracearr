package engine

import (
	"crypto/rand"
	"encoding/gob"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/danielriddell21/tracearr/prototypes/corr-a/contract"
)

func init() {
	gob.Register([]string{})
	gob.Register(int64(0))
}

// ---- output model ----------------------------------------------------------

// SpanRec is a finished span, with stable IDs (hex). It is the engine's only
// output; export/ turns it into SDK spans or raw OTLP.
type SpanRec struct {
	TraceID, SpanID, ParentID string
	Name, Kind                string
	Start, End                time.Time
	Status                    string // OK | ERROR | UNSET
	ErrorType                 string
	Attrs                     map[string]any
	Events                    []SpanEvent
	Links                     []Link
	Workflow, Role, Disc      string // for tests/debug, never exported
}
type SpanEvent struct {
	Name  string
	Time  time.Time
	Attrs map[string]any
}
type Link struct {
	TraceID, SpanID string
	Attrs           map[string]any
}

// Sink receives finished spans (at-least-once: a crash between save and emit
// re-emits the outbox with identical IDs).
type Sink interface{ Emit(SpanRec) error }

// ---- persistent state --------------------------------------------------------

type State struct {
	Seq       int
	HW        time.Time // high-water mark of event time: the engine's only clock
	Instances map[string]*Instance
	Index     map[string]string   // "wf|spec=value" -> open instance id
	Closed    map[string][]string // "wf|spec=value" -> closed instance ids (oldest first)
	Parked    []*Parked
	Seen      map[string]time.Time
	Outbox    []SpanRec
	Stats     map[string]int
}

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
	Events      []SpanEvent
	Links       []Link
	Spans       map[string]*Span // role|disc
	IsClosed    bool
	ClosedAt    time.Time
	Status      string
}

type Span struct {
	Role, Disc string
	ID, Name   string
	Start, End time.Time
	Done       bool // end known
	Flushed    bool // handed to outbox
	FlushAt    time.Time
	Status     string
	ErrType    string
	Attrs      map[string]any
	Events     []SpanEvent
	Pending    map[string]bool // fan-out children still expected
	Inferred   bool
}

type Parked struct {
	WF string
	Ev contract.Event
}

type Result string

const (
	Applied Result = "applied"
	Parked_ Result = "parked"
	Dup     Result = "duplicate"
	Ignored Result = "ignored"
)

// ---- engine ------------------------------------------------------------------

type Engine struct {
	def  *Def
	st   *State
	path string
	sink Sink
	dirt bool
}

// Open loads (or creates) persistent state at statePath. A "restart" is
// Close() + Open() on the same path.
func Open(def *Def, statePath string, sink Sink) (*Engine, error) {
	e := &Engine{def: def, path: statePath, sink: sink}
	e.st = &State{}
	if b, err := os.ReadFile(statePath); err == nil {
		f, _ := os.Open(statePath)
		defer f.Close()
		_ = b
		if err := gob.NewDecoder(f).Decode(e.st); err != nil {
			return nil, fmt.Errorf("load state: %w", err)
		}
	}
	if e.st.Instances == nil {
		e.st.Instances = map[string]*Instance{}
		e.st.Index = map[string]string{}
		e.st.Closed = map[string][]string{}
		e.st.Seen = map[string]time.Time{}
		e.st.Stats = map[string]int{}
	}
	// at-least-once: anything left in the outbox from before a crash goes out first
	return e, e.Flush()
}

func (e *Engine) Close() error { return e.save() }

func (e *Engine) Stats() map[string]int { return e.st.Stats }

func (e *Engine) save() error {
	if e.path == "" {
		return nil
	}
	tmp := e.path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if err := gob.NewEncoder(f).Encode(e.st); err != nil {
		f.Close()
		return err
	}
	f.Close()
	return os.Rename(tmp, e.path)
}

// Flush drains the outbox to the sink.
func (e *Engine) Flush() error {
	if err := e.save(); err != nil {
		return err
	}
	n := 0
	for _, r := range e.st.Outbox {
		if e.sink != nil {
			if err := e.sink.Emit(r); err != nil {
				e.st.Outbox = e.st.Outbox[n:]
				return err
			}
		}
		n++
	}
	if n > 0 {
		e.st.Outbox = nil
		return e.save()
	}
	return nil
}

func newID(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Process feeds one normalised event. Time is taken from ev.Time only.
func (e *Engine) Process(ev contract.Event) (Result, error) {
	if ev.Time.After(e.st.HW) {
		e.st.HW = ev.Time
	}
	if ev.ID != "" {
		if _, dup := e.st.Seen[ev.ID]; dup {
			e.st.Stats["dup"]++
			return Dup, nil
		}
		e.st.Seen[ev.ID] = ev.Time
	}
	res := Ignored
	for _, wf := range e.def.Workflows {
		switch e.deliver(wf, ev, false) {
		case outApplied:
			res = Applied
		case outPark:
			if res != Applied {
				res = Parked_
			}
		}
	}
	e.replay()
	e.tick(e.st.HW)
	return res, e.Flush()
}

// Advance moves the clock (idle timeouts, park TTL, settle flushes) without an event.
func (e *Engine) Advance(t time.Time) error {
	if t.After(e.st.HW) {
		e.st.HW = t
	}
	e.tick(t)
	return e.Flush()
}

type outcome int

const (
	outNone outcome = iota
	outApplied
	outPark
	outDrop
)

func (e *Engine) deliver(wf *Workflow, ev contract.Event, replay bool) outcome {
	var trs []*Transition
	for _, t := range wf.Transitions {
		if t.matches(ev.Type) && matchAttrs(t.When, ev) {
			trs = append(trs, t)
		}
	}
	if len(trs) == 0 {
		return outNone
	}
	inst := e.lookup(wf, ev)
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
					e.st.Parked = append(e.st.Parked, &Parked{WF: wf.Name, Ev: ev})
					e.st.Stats["parked"]++
				}
				return outPark
			}
			e.st.Stats["dropped_unroutable"]++
			return outDrop
		}
		inst = e.create(wf, ev, start)
	}
	e.bind(wf, inst, ev)
	any := false
	for _, t := range trs {
		if len(t.From) > 0 && !contains(t.From, inst.State) {
			continue
		}
		e.apply(wf, inst, t, ev)
		any = true
		if inst.IsClosed {
			break
		}
	}
	if ev.Time.After(inst.Last) {
		inst.Last = ev.Time
	}
	if !inst.IsClosed {
		e.settle(wf, inst, ev.Time)
	}
	if any {
		return outApplied
	}
	return outDrop
}

// replay retries parked events until no more make progress.
func (e *Engine) replay() {
	for e.dirt {
		e.dirt = false
		ps := e.st.Parked
		sort.SliceStable(ps, func(i, j int) bool { return ps[i].Ev.Time.Before(ps[j].Ev.Time) })
		var rest []*Parked
		for _, p := range ps {
			wf := e.wf(p.WF)
			if e.deliver(wf, p.Ev, true) == outPark {
				rest = append(rest, p)
			} else {
				e.st.Stats["replayed"]++
			}
		}
		e.st.Parked = rest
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

func (e *Engine) tick(now time.Time) {
	var rest []*Parked
	for _, p := range e.st.Parked {
		if now.Sub(p.Ev.Time) > e.wf(p.WF).ParkTTL.D() {
			e.st.Stats["park_expired"]++
			continue
		}
		rest = append(rest, p)
	}
	e.st.Parked = rest
	for _, inst := range e.st.Instances {
		if inst.IsClosed {
			continue
		}
		wf := e.wf(inst.WF)
		if now.Sub(inst.Last) > wf.IdleTimeout.D() {
			e.st.Stats["timeouts"]++
			inst.Attrs["workflow.timeout"] = true
			e.closeInstance(wf, inst, inst.Last.Add(wf.IdleTimeout.D()), "UNSET", "")
		} else {
			e.settle(wf, inst, now)
		}
	}
	for id, t := range e.st.Seen { // bounded dedup memory (D8#5)
		if now.Sub(t) > 30*24*time.Hour {
			delete(e.st.Seen, id)
		}
	}
	for k, ids := range e.st.Closed { // retention of closed instances
		var keep []string
		for _, id := range ids {
			if in := e.st.Instances[id]; in != nil && now.Sub(in.ClosedAt) > e.wf(in.WF).ClosedRetention.D() {
				delete(e.st.Instances, id)
				continue
			}
			keep = append(keep, id)
		}
		if len(keep) == 0 {
			delete(e.st.Closed, k)
		} else {
			e.st.Closed[k] = keep
		}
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

func (e *Engine) lookup(wf *Workflow, ev contract.Event) *Instance {
	for _, spec := range wf.InstanceKeys {
		for _, k := range keyVals(ev, spec) {
			if id, ok := e.st.Index[wf.Name+"|"+k]; ok {
				return e.st.Instances[id]
			}
		}
	}
	return nil
}

// lookupClosed finds the newest closed instance of workflow wfName sharing a key.
func (e *Engine) lookupAny(wfName string, specs []string, ev contract.Event) *Instance {
	var best *Instance
	for _, spec := range specs {
		for _, k := range keyVals(ev, spec) {
			if id, ok := e.st.Index[wfName+"|"+k]; ok {
				return e.st.Instances[id]
			}
			if ids := e.st.Closed[wfName+"|"+k]; len(ids) > 0 {
				c := e.st.Instances[ids[len(ids)-1]]
				if c != nil && (best == nil || c.ClosedAt.After(best.ClosedAt)) {
					best = c
				}
			}
		}
	}
	return best
}

func (e *Engine) bind(wf *Workflow, inst *Instance, ev contract.Event) {
	for _, spec := range append(append([]string{}, wf.InstanceKeys...), wf.AliasKeys...) {
		for _, k := range keyVals(ev, spec) {
			full := wf.Name + "|" + k
			if _, bound := e.st.Index[full]; bound {
				continue
			}
			if contains(wf.AliasKeys, spec) && !contains(wf.InstanceKeys, spec) {
				inst.Keys = append(inst.Keys, k) // alias: remembered for lookups, never routes
				continue
			}
			e.st.Index[full] = inst.ID
			inst.Keys = append(inst.Keys, k)
			e.dirt = true // new key learned: parked events may now route
		}
	}
}

func (e *Engine) create(wf *Workflow, ev contract.Event, t *Transition) *Instance {
	e.st.Seq++
	inst := &Instance{
		ID: fmt.Sprintf("%s#%d", wf.Name, e.st.Seq), WF: wf.Name, Attempt: 1,
		TraceID: newID(16), RootID: newID(8), StartedBy: ev.Type,
		Start: ev.Time, Last: ev.Time, Attrs: map[string]any{}, Spans: map[string]*Span{},
	}
	e.st.Instances[inst.ID] = inst
	e.dirt = true
	if a := wf.Attempt; a != nil {
		if prior := e.lookupAny(wf.Name, a.Keys, ev); prior != nil && prior.IsClosed {
			inst.Attempt = prior.Attempt + 1
			attrs, root := a.LinkAttrs, a.RootAttrs
			if prior.Status == "ERROR" {
				attrs, root = a.RetryAttrs, a.RetryAttrs
			}
			inst.Links = append(inst.Links, Link{prior.TraceID, prior.RootID, cp(attrs)})
			for k, v := range root {
				inst.Attrs[k] = v
			}
		}
		if a.Attr != "" {
			inst.Attrs[a.Attr] = int64(inst.Attempt)
		}
	}
	for _, l := range wf.LinkOnStart {
		for _, o := range e.def.Workflows {
			if o.Name != l.Workflow {
				continue
			}
			if other := e.lookupAny(o.Name, []string{l.Key}, ev); other != nil {
				la := map[string]any{}
				for _, a := range l.AttrsFrom {
					if v, ok := ev.Attrs[a]; ok {
						la[a] = v
					}
				}
				inst.Links = append(inst.Links, Link{other.TraceID, other.RootID, la})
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

func (e *Engine) cond(wf *Workflow, c *Cond, inst *Instance, ev contract.Event) bool {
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

func (e *Engine) apply(wf *Workflow, inst *Instance, t *Transition, ev contract.Event) {
	copyAttrs(inst.Attrs, ev.Attrs, wf.Root.Attrs, false)
	if t.To != "" {
		inst.State = t.To
	}
	for _, a := range t.Do {
		if inst.IsClosed {
			return
		}
		if !e.cond(wf, a.If, inst, ev) {
			continue
		}
		switch {
		case a.Open != "":
			e.open(wf, inst, a.Open, ev)
		case a.Close != "":
			e.close(wf, inst, a, ev)
		case a.Span != "":
			e.complete(wf, inst, a, ev)
		case a.Event != nil:
			e.addEvent(wf, inst, a.Event, ev)
		case a.CloseRoot:
			copyAttrs(inst.Attrs, ev.Attrs, a.Set, true)
			st := strings.ToUpper(a.Status)
			if st == "" {
				st = "OK"
			}
			e.closeInstance(wf, inst, ev.Time, st, a.ErrorType)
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

func (e *Engine) open(wf *Workflow, inst *Instance, role string, ev contract.Event) *Span {
	sd := wf.Spans[role]
	key := role + "|" + discOf(sd, ev)
	if sp := inst.Spans[key]; sp != nil && !sp.Done {
		copyAttrs(sp.Attrs, ev.Attrs, sd.Attrs, false)
		return sp
	}
	sp := &Span{Role: role, Disc: discOf(sd, ev), ID: newID(8), Start: ev.Time, Attrs: map[string]any{},
		Name: render(sd.Name, ev, inst.Attrs)}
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

func (e *Engine) close(wf *Workflow, inst *Instance, a *Action, ev contract.Event) {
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
	e.endSpan(sd, sp, ev.Time, st, a.ErrorType, ev, a.Set)
}

func (e *Engine) endSpan(sd *SpanDef, sp *Span, at time.Time, st, errType string, ev contract.Event, set []string) {
	sp.End, sp.Done, sp.Status, sp.ErrType = at, true, st, errType
	copyAttrs(sp.Attrs, ev.Attrs, sd.Attrs, true)
	copyAttrs(sp.Attrs, ev.Attrs, set, true)
	sp.FlushAt = at.Add(sd.Settle.D())
}

// complete creates a span and closes it in one step (e.g. an import).
func (e *Engine) complete(wf *Workflow, inst *Instance, a *Action, ev contract.Event) {
	sd := wf.Spans[a.Span]
	sp := e.open(wf, inst, a.Span, ev)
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
	e.endSpan(sd, sp, ev.Time, st, a.ErrorType, ev, a.Set)
}

func (e *Engine) addEvent(wf *Workflow, inst *Instance, d *EventDef, ev contract.Event) {
	attrs := map[string]any{}
	copyAttrs(attrs, ev.Attrs, d.Attrs, true)
	se := SpanEvent{Name: d.Name, Time: ev.Time, Attrs: attrs}
	if d.Role == "root" {
		inst.Events = append(inst.Events, se)
		return
	}
	if sp := findSpan(inst, wf.Spans[d.Role], d.Role, ev, false); sp != nil && !sp.Flushed {
		sp.Events = append(sp.Events, se)
	}
}

// settle flushes finished spans whose settle window has passed (event time).
func (e *Engine) settle(wf *Workflow, inst *Instance, now time.Time) {
	for _, sp := range inst.Spans {
		if sp.Done && !sp.Flushed && !sp.FlushAt.After(now) {
			e.flushSpan(wf, inst, sp)
		}
	}
}

func (e *Engine) flushSpan(wf *Workflow, inst *Instance, sp *Span) {
	sp.Flushed = true
	attrs := map[string]any{}
	for k, v := range sp.Attrs {
		attrs[k] = v
	}
	if sp.Inferred {
		attrs["tracearr.inferred"] = true
	}
	e.st.Outbox = append(e.st.Outbox, SpanRec{
		TraceID: inst.TraceID, SpanID: sp.ID, ParentID: inst.RootID, Name: sp.Name, Kind: wf.Spans[sp.Role].Kind,
		Start: sp.Start, End: sp.End, Status: sp.Status, ErrorType: sp.ErrType, Attrs: attrs, Events: sp.Events,
		Workflow: wf.Name, Role: sp.Role, Disc: sp.Disc,
	})
}

func (e *Engine) closeInstance(wf *Workflow, inst *Instance, at time.Time, status, errType string) {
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
			e.flushSpan(wf, inst, sp)
		}
	}
	attrs := map[string]any{}
	for k, v := range inst.Attrs {
		attrs[k] = v
	}
	if errType != "" {
		attrs["error.type"] = errType
	}
	e.st.Outbox = append(e.st.Outbox, SpanRec{
		TraceID: inst.TraceID, SpanID: inst.RootID, Name: renderRoot(wf, inst), Kind: wf.Root.Kind,
		Start: inst.Start, End: at, Status: status, ErrorType: errType, Attrs: attrs, Events: inst.Events,
		Links: inst.Links, Workflow: wf.Name, Role: "root",
	})
	inst.IsClosed, inst.ClosedAt, inst.Status = true, at, status
	for _, k := range inst.Keys {
		full := wf.Name + "|" + k
		if e.st.Index[full] == inst.ID {
			delete(e.st.Index, full)
		}
		e.st.Closed[full] = append(e.st.Closed[full], inst.ID)
	}
	inst.Spans, inst.Events, inst.Attrs = nil, nil, nil // closed instances keep only identity
}

func renderRoot(wf *Workflow, inst *Instance) string {
	return render(wf.Root.Name, contract.Event{}, inst.Attrs)
}

// Peek returns a copy-free view of an instance by key spec value, for tests/debug.
func (e *Engine) Peek(wf, keyspec string) *Instance {
	if id, ok := e.st.Index[wf+"|"+keyspec]; ok {
		return e.st.Instances[id]
	}
	return nil
}

// StateBytes is the size of the persisted state file.
func (e *Engine) StateBytes() int64 {
	if fi, err := os.Stat(e.path); err == nil {
		return fi.Size()
	}
	return 0
}
