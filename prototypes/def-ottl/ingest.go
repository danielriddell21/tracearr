// Package defottl is a throwaway prototype for D6 "shape C": source
// definitions written as real OTTL statements (pkg/ottl v1.5.0, ottllog
// context) that turn a raw delivery into normalised fixtures.Event values.
//
// The raw delivery is wrapped in a plog.LogRecord with the same shape the
// Collector's webhookeventreceiver produces (body = raw wire bytes as a
// string, headers as "header.<Canonical-Name>" string-slice attributes), so
// the same statements can be pasted into a transformprocessor.
package defottl

import (
	"net/http"
	"strings"

	"github.com/danielriddell21/tracearr/prototypes/fixtures"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
)

// Ingress-owned attribute namespaces. They are stripped before an Event is built.
const (
	attrKind   = "tracearr.kind"   // webhook | script | poll
	attrPath   = "tracearr.path"   // receiver path, or polled URL path (no query string)
	attrMethod = "tracearr.method" // poll only
	resSource  = "tracearr.source" // resource attribute: configured source instance
)

// FromFixture wraps one fixture delivery as plog.Logs (one ResourceLogs, one
// ScopeLogs, one LogRecord). Time comes from the fixture `at` (rule 8).
func FromFixture(fe fixtures.FixtureEvent) (plog.Logs, error) {
	body, err := fe.WireBody()
	if err != nil {
		return plog.Logs{}, err
	}
	ld := plog.NewLogs()
	rl := ld.ResourceLogs().AppendEmpty()
	rl.Resource().Attributes().PutStr(resSource, fe.Source)
	sl := rl.ScopeLogs().AppendEmpty()
	sl.Scope().SetName("tracearr/def-ottl/ingest")
	lr := sl.LogRecords().AppendEmpty()
	ts := pcommon.NewTimestampFromTime(fe.At)
	lr.SetTimestamp(ts)
	lr.SetObservedTimestamp(ts)
	lr.Body().SetStr(string(body))
	a := lr.Attributes()
	a.PutStr(attrKind, fe.Kind)
	path := fe.Path
	if fe.Kind == fixtures.KindPoll {
		if m, rest, ok := strings.Cut(path, " "); ok {
			a.PutStr(attrMethod, m)
			path = rest
		}
		path, _, _ = strings.Cut(path, "?") // never carry query strings (secrets live there)
	}
	a.PutStr(attrPath, path)
	// Same shape as webhookeventreceiver's convert_headers_to_attributes:
	// "header.<http.CanonicalHeaderKey>" -> []string.
	for k, v := range fe.Headers {
		s := a.PutEmptySlice("header." + http.CanonicalHeaderKey(k))
		s.AppendEmpty().SetStr(v)
	}
	return ld, nil
}
