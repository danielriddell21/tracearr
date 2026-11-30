package c

// Deterministic IDs, githubreceiver-style: sha256 over a namespace and business keys.
// Trace IDs depend on (workflow, attempt); phase span IDs depend ONLY on the phase's local
// key, so any event carrying that key can compute the span ID without state.

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
)

func h(ns string, parts ...string) [32]byte {
	return sha256.Sum256([]byte(ns + "\x00" + strings.Join(parts, "\x00")))
}

// epoch is the event time (unix ns) at which the workflow record was created. It keeps IDs unique
// when an idle workflow record is pruned (D12 TTL) and the same key shows up again later: attempt
// restarts at 1, but the new epoch gives a new trace instead of re-using the old one.
func TraceIDFor(ns, wf string, epoch int64, attempt int) string {
	sum := h(ns, "trace", wf, strconv.FormatInt(epoch, 10), strconv.Itoa(attempt))
	return hex.EncodeToString(sum[:16])
}
func RootSpanIDFor(ns, wf string, epoch int64, attempt int) string {
	return spanID(ns, "root", wf, strconv.FormatInt(epoch, 10), strconv.Itoa(attempt))
}
func PhaseSpanIDFor(ns, role, localKey string) string { return spanID(ns, "span", role, localKey) }
func spanID(ns string, parts ...string) string {
	sum := h(ns, parts...)
	return hex.EncodeToString(sum[:8])
}
