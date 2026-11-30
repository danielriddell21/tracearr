// Package core holds what both correlation models share: the output record,
// the sink, the long-span strategy layer (D5) and the key-derivation step that
// a source definition declares (D16).
package core

import (
	"sort"
	"sync"
	"time"
)

type SpanEvent struct {
	Name  string         `json:"name"`
	Time  time.Time      `json:"time"`
	Attrs map[string]any `json:"attrs,omitempty"`
}

type Link struct {
	TraceID string         `json:"trace_id"`
	SpanID  string         `json:"span_id"`
	Attrs   map[string]any `json:"attrs,omitempty"`
}

// SpanRec is one complete span with explicit IDs (hex). It is the only thing a model emits.
type SpanRec struct {
	TraceID   string         `json:"trace_id"`
	SpanID    string         `json:"span_id"`
	ParentID  string         `json:"parent_id,omitempty"`
	Name      string         `json:"name"`
	Kind      string         `json:"kind,omitempty"`
	Start     time.Time      `json:"start"`
	End       time.Time      `json:"end"`
	Status    string         `json:"status,omitempty"` // OK | ERROR | UNSET
	ErrorType string         `json:"error_type,omitempty"`
	Attrs     map[string]any `json:"attrs,omitempty"`
	Events    []SpanEvent    `json:"events,omitempty"`
	Links     []Link         `json:"links,omitempty"`
}

type Sink interface{ Emit(SpanRec) error }

// Collector keeps every emission and the last record per (trace, span).
type Collector struct {
	mu   sync.Mutex
	All  []SpanRec
	Last map[string]SpanRec
	N    map[string]int
}

func NewCollector() *Collector { return &Collector{Last: map[string]SpanRec{}, N: map[string]int{}} }
func (c *Collector) Emit(r SpanRec) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.All = append(c.All, r)
	k := r.TraceID + "/" + r.SpanID
	c.Last[k] = r
	c.N[k]++
	return nil
}
func (c *Collector) Spans() []SpanRec {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []SpanRec
	for _, r := range c.Last {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Start.Equal(out[j].Start) {
			return out[i].Start.Before(out[j].Start)
		}
		return out[i].SpanID < out[j].SpanID
	})
	return out
}

// Warner receives non-fatal problems (D14): a skipped field, an unroutable event.
type Warner func(msg string)

func Cp(m map[string]any) map[string]any {
	o := make(map[string]any, len(m))
	for k, v := range m {
		o[k] = v
	}
	return o
}
