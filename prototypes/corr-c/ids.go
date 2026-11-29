package corrc

// Deterministic IDs, githubreceiver-style: sha256 over a namespace and
// business keys. Trace IDs depend on (workflow, attempt); span IDs of phase
// spans depend ONLY on the phase's local key (e.g. download.id), so any event
// that carries that key can compute the span ID without state. Only the trace
// ID and the parent need the alias table.

import (
	"crypto/sha256"
	"strconv"
	"strings"

	"go.opentelemetry.io/otel/trace"
)

func h(ns string, parts ...string) [32]byte {
	return sha256.Sum256([]byte(ns + "\x00" + strings.Join(parts, "\x00")))
}

// TraceIDFor returns H(ns,"trace",workflow,attempt)[:16].
func TraceIDFor(ns, wf string, attempt int) trace.TraceID {
	var t trace.TraceID
	sum := h(ns, "trace", wf, strconv.Itoa(attempt))
	copy(t[:], sum[:16])
	if !t.IsValid() {
		t[15] = 1
	}
	return t
}

// RootSpanIDFor returns H(ns,"root",workflow,attempt)[:8].
func RootSpanIDFor(ns, wf string, attempt int) trace.SpanID {
	return spanID(ns, "root", wf, strconv.Itoa(attempt))
}

// PhaseSpanIDFor returns H(ns,"span",role,localKey)[:8].
func PhaseSpanIDFor(ns, role, localKey string) trace.SpanID {
	return spanID(ns, "span", role, localKey)
}

func spanID(ns string, parts ...string) trace.SpanID {
	var s trace.SpanID
	sum := h(ns, parts...)
	copy(s[:], sum[:8])
	if !s.IsValid() {
		s[7] = 1
	}
	return s
}
