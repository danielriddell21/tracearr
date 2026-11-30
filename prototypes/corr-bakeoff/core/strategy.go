package core

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/danielriddell21/tracearr/prototypes/corr-bakeoff/kv"
)

// Strategy is the D5 seam. A model reports three lifecycle moments of a long
// trace and emits whatever the strategy returns. Both models call it from the
// same three places (root created, child span finished, root closed) inside the
// per-event transaction, so strategy state survives restarts like any other.
//
//	hold-open   nothing at open; steps and root exported as they end (state is held in the KV, not in process memory)
//	anchor      zero-length root at open; steps as they end; "<root>.complete" child with the real duration at close
//	linked      anchor; each step is its own trace linked to the root; the summary links every segment
//	events-only one root span at close; steps become span events
type Strategy interface {
	Name() string
	RootOpen(tx kv.Tx, root SpanRec) []SpanRec
	Step(tx kv.Tx, s SpanRec) []SpanRec
	RootClose(tx kv.Tx, root SpanRec) []SpanRec
}

func ByName(n string) (Strategy, error) {
	switch n {
	case "", "hold-open":
		return holdOpen{}, nil
	case "anchor":
		return anchor{}, nil
	case "linked":
		return linked{}, nil
	case "events-only":
		return eventsOnly{}, nil
	}
	return nil, fmt.Errorf("unknown long_span strategy %q (upsert is excluded, D5)", n)
}

func derive(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

type holdOpen struct{}

func (holdOpen) Name() string                           { return "hold-open" }
func (holdOpen) RootOpen(kv.Tx, SpanRec) []SpanRec      { return nil }
func (holdOpen) Step(_ kv.Tx, s SpanRec) []SpanRec      { return []SpanRec{s} }
func (holdOpen) RootClose(_ kv.Tx, r SpanRec) []SpanRec { return []SpanRec{r} }

type anchor struct{}

func (anchor) Name() string { return "anchor" }
func (anchor) RootOpen(_ kv.Tx, r SpanRec) []SpanRec {
	a := r
	a.End = a.Start
	a.Attrs = Cp(r.Attrs)
	a.Attrs["tracearr.anchor"] = true
	return []SpanRec{a}
}
func (anchor) Step(_ kv.Tx, s SpanRec) []SpanRec { return []SpanRec{s} }
func (anchor) RootClose(_ kv.Tx, r SpanRec) []SpanRec {
	sum := r
	sum.SpanID = derive(r.TraceID, r.SpanID, "complete")[:16]
	sum.ParentID = r.SpanID
	sum.Name = r.Name + ".complete"
	sum.Kind = "INTERNAL"
	// the anchor went out with the neutral attempt link (D19); the summary repeats it with the final label
	sum.Events = r.Events
	return []SpanRec{sum}
}

type linked struct{}

func (linked) Name() string                           { return "linked" }
func (linked) RootOpen(tx kv.Tx, r SpanRec) []SpanRec { return anchor{}.RootOpen(tx, r) }
func (linked) Step(tx kv.Tx, s SpanRec) []SpanRec {
	seg := s
	seg.TraceID = derive("seg", s.TraceID, s.SpanID)[:32]
	seg.Links = append(append([]Link{}, s.Links...), Link{TraceID: s.TraceID, SpanID: s.ParentID, Attrs: map[string]any{"tracearr.link": "segment-of"}})
	seg.ParentID = ""
	var l []Link
	kv.GetJSON(tx, "lp/"+s.TraceID, &l)
	have := false
	for _, x := range l {
		if x.SpanID == s.SpanID {
			have = true
		}
	}
	if !have {
		l = append(l, Link{TraceID: seg.TraceID, SpanID: s.SpanID, Attrs: map[string]any{"tracearr.link": "segment"}})
		kv.PutJSON(tx, "lp/"+s.TraceID, l)
	}
	return []SpanRec{seg}
}
func (linked) RootClose(tx kv.Tx, r SpanRec) []SpanRec {
	out := anchor{}.RootClose(tx, r)
	var l []Link
	kv.GetJSON(tx, "lp/"+r.TraceID, &l)
	out[0].Links = append(append([]Link{}, out[0].Links...), l...)
	tx.Del("lp/" + r.TraceID)
	return out
}

type eventsOnly struct{}

func (eventsOnly) Name() string                      { return "events-only" }
func (eventsOnly) RootOpen(kv.Tx, SpanRec) []SpanRec { return nil }
func (eventsOnly) Step(tx kv.Tx, s SpanRec) []SpanRec {
	var evs []SpanEvent
	kv.GetJSON(tx, "lp/"+s.TraceID, &evs)
	at := map[string]any{"span.start": s.Start.Format("2006-01-02T15:04:05Z07:00"), "span.id": s.SpanID}
	for k, v := range s.Attrs {
		at[k] = v
	}
	if s.ErrorType != "" {
		at["error.type"] = s.ErrorType
	}
	ev := SpanEvent{Name: s.Name, Time: s.End, Attrs: at}
	for i, x := range evs { // an amended re-emit of the same step replaces its event
		if x.Attrs["span.id"] == s.SpanID {
			evs[i] = ev
			ev.Name = ""
		}
	}
	if ev.Name != "" {
		evs = append(evs, ev)
	}
	kv.PutJSON(tx, "lp/"+s.TraceID, evs)
	return nil
}
func (eventsOnly) RootClose(tx kv.Tx, r SpanRec) []SpanRec {
	var evs []SpanEvent
	kv.GetJSON(tx, "lp/"+r.TraceID, &evs)
	tx.Del("lp/" + r.TraceID)
	r.Events = append(append([]SpanEvent{}, r.Events...), evs...)
	return []SpanRec{r}
}
