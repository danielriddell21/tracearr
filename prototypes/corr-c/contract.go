// Copied verbatim from prototypes/fixtures/contract.go (only the package name
// changed): the PROPOSED normalised event contract (see fixtures/contract.md).
//
// Prototypes can depend on this module through a replace directive:
//
//	require github.com/danielriddell21/tracearr/prototypes/fixtures v0.0.0
//	replace github.com/danielriddell21/tracearr/prototypes/fixtures => ../fixtures
//
// They can also copy this file. It is stdlib-only and has no init side effects.
package corrc

import (
	"encoding/json"
	"time"
)

// Event is the PROPOSED normalised event. Source-definition prototypes
// (YAML+CEL/expr, Starlark, OTTL-style, ...) emit it, and correlation
// prototypes (state machine, deterministic IDs, ...) consume it. It is
// deliberately minimal. See contract.md for the field rules and for what was
// left out on purpose.
type Event struct {
	// Source is the configured source instance name, e.g. "radarr", "sabnzbd" or "github".
	Source string `json:"source"`
	// Type is the source-namespaced event type, e.g. "radarr.grab",
	// "sabnzbd.download.done" or "github.workflow_run.completed".
	// Correlation config matches on it.
	Type string `json:"type"`
	// Time is the source time of the event, or the receive time when the
	// source gives none. Fixtures carry it as the event's `at`.
	Time time.Time `json:"time"`
	// ID is the dedup identity of the event. Use the source's delivery ID when
	// one exists (X-GitHub-Delivery). Otherwise derive it from content. Empty
	// means "no dedup".
	ID string `json:"id,omitempty"`
	// Keys are correlation keys, as namespaced name/value pairs. A name can
	// repeat to give multiple values. For example, a season-pack grab carries
	// several "media.episode" keys.
	Keys []Key `json:"keys"`
	// Attrs are span-attribute candidates (OTel attribute key -> value) that
	// were already allow-listed and redacted by the source definition. Values
	// are string, bool, int64, float64, or []string.
	Attrs map[string]any `json:"attrs,omitempty"`
	// Raw is the original payload. It is for debugging and replay only and
	// must never be exported as an attribute.
	Raw json.RawMessage `json:"raw,omitempty"`
}

// Key is one correlation key. Recommended names, as a convention and not a schema:
//
//	media.tmdb, media.tvdb, media.imdb      movie/series identity
//	media.episode                           "S02E05" (repeatable)
//	request.id                              Overseerr request id
//	download.id                             nzo_id / NZBGet drone / torrent hash
//	vcs.repo, vcs.change, vcs.sha           GitHub repo full name, PR number, commit
//	cicd.run                                workflow run id
//	deployment.id
type Key struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Key returns the first value of the key named name, or "" if there is none.
func (e Event) Key(name string) string {
	for _, k := range e.Keys {
		if k.Name == name {
			return k.Value
		}
	}
	return ""
}

// KeyAll returns every value of the key named name, in order.
func (e Event) KeyAll(name string) []string {
	var out []string
	for _, k := range e.Keys {
		if k.Name == name {
			out = append(out, k.Value)
		}
	}
	return out
}
