package longspan

import (
	"context"
	"crypto/rand"
	"crypto/sha256"

	"go.opentelemetry.io/otel/trace"
)

// Deterministic IDs: H(salt | workflow | role). Salt is per installation (and
// per backend run here, so repeated runs do not collide in the backends).

func TraceIDFor(salt, workflow, segment string) trace.TraceID {
	h := sha256.Sum256([]byte("t|" + salt + "|" + workflow + "|" + segment))
	var t trace.TraceID
	copy(t[:], h[:16])
	return t
}

func SpanIDFor(salt, workflow, role string) trace.SpanID {
	h := sha256.Sum256([]byte("s|" + salt + "|" + workflow + "|" + role))
	var s trace.SpanID
	copy(s[:], h[:8])
	return s
}

type forcedKey struct{}

type forcedIDs struct {
	t trace.TraceID
	s trace.SpanID
}

// WithIDs makes the next span started with ctx use these IDs (requires
// ForcedIDGenerator on the TracerProvider). The standard OTel Go API has no
// "start span with this SpanID", so this is the minimal hook.
func WithIDs(ctx context.Context, t trace.TraceID, s trace.SpanID) context.Context {
	return context.WithValue(ctx, forcedKey{}, forcedIDs{t, s})
}

// ForcedIDGenerator implements sdktrace.IDGenerator: forced IDs from the
// context when present, random otherwise (strategy 1 = today's behaviour).
type ForcedIDGenerator struct{}

func (ForcedIDGenerator) NewIDs(ctx context.Context) (trace.TraceID, trace.SpanID) {
	if f, ok := ctx.Value(forcedKey{}).(forcedIDs); ok {
		return f.t, f.s
	}
	var t trace.TraceID
	var s trace.SpanID
	_, _ = rand.Read(t[:])
	_, _ = rand.Read(s[:])
	return t, s
}

func (ForcedIDGenerator) NewSpanID(ctx context.Context, _ trace.TraceID) trace.SpanID {
	if f, ok := ctx.Value(forcedKey{}).(forcedIDs); ok {
		return f.s
	}
	var s trace.SpanID
	_, _ = rand.Read(s[:])
	return s
}
