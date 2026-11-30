package bakeoff

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	fx "github.com/danielriddell21/tracearr/prototypes/fixtures"
)

var descriptive = map[string]bool{"media.title": true, "media.quality": true, "media.indexer": true, "media.release_group": true,
	"media.codec": true, "media.import_path": true, "media.size_bytes": true, "media.file_size_bytes": true, "media.custom_format_score": true,
	"media.release_title": true, "media.requested_by": true, "queue.message": true, "vcs.change.title": true, "media.protocol": true,
	"media.resolution": true, "media.import_quality": true, "media.download_client": true}

func dropAttrs(pred func(string) bool) func(fx.Event) fx.Event {
	return func(ev fx.Event) fx.Event {
		na := map[string]any{}
		for k, v := range ev.Attrs {
			if !pred(k) {
				na[k] = v
			}
		}
		ev.Attrs = na
		return ev
	}
}

// D14: optional payload fields that are absent are skipped; nothing aborts, spans still correlate.
func TestMissingOptionalFields(t *testing.T) {
	for _, m := range models {
		for _, s := range scenarios {
			t.Run(m.name+"/"+s.L+"/descriptive-attrs-absent", func(t *testing.T) {
				sc := load(t, s.Name)
				out := runFixture(t, m, sc, runOpts{mutate: dropAttrs(func(k string) bool { return descriptive[k] })})
				for _, p := range Check(sc, out.col.Spans(), checkOpts{ignoreAttrs: true}) {
					t.Error(p)
				}
			})
			t.Run(m.name+"/"+s.L+"/optional-alias-key-absent", func(t *testing.T) {
				sc := load(t, s.Name)
				out := runFixture(t, m, sc, runOpts{mutate: func(ev fx.Event) fx.Event {
					var ks []fx.Key
					for _, k := range ev.Keys {
						if k.Name != "media.imdb" {
							ks = append(ks, k)
						}
					}
					ev.Keys = ks
					return ev
				}})
				for _, p := range Check(sc, out.col.Spans(), checkOpts{}) {
					t.Error(p)
				}
			})
		}
		t.Run(m.name+"/name-field-absent-gives-fallback-name", func(t *testing.T) {
			sc := load(t, "github-pr-to-deploy")
			out := runFixture(t, m, sc, runOpts{mutate: dropAttrs(func(k string) bool { return k == "cicd.pipeline.name" })})
			if len(out.col.Spans()) == 0 {
				t.Fatal("no spans")
			}
			for _, sp := range out.col.Spans() {
				if strings.TrimSpace(sp.Name) == "" {
					t.Errorf("unnamed span %+v", sp)
				}
			}
		})
	}
}

// D14: a missing REQUIRED join key must not abort; the event is warned about (or degrades gracefully) and processing continues.
func TestMissingRequiredKey(t *testing.T) {
	for _, m := range models {
		sc := load(t, "arr-movie-happy")
		base := runFixture(t, m, sc, runOpts{})
		for _, kind := range []struct{ name, typ string }{
			{"import", fmt.Sprintf(m.types.imp, "radarr")}, {"grab", "radarr.grab"},
			{"download.queued", m.types.dlq}, {"download.done", m.types.dld},
		} {
			dropped := 0
			out := runFixture(t, m, sc, runOpts{mutate: func(ev fx.Event) fx.Event {
				if ev.Type == kind.typ {
					var ks []fx.Key
					for _, k := range ev.Keys {
						if k.Name != "download.id" {
							ks = append(ks, k)
						}
					}
					if len(ks) != len(ev.Keys) {
						dropped++
					}
					ev.Keys = ks
				}
				return ev
			}})
			same := slices.Equal(signature(base.col.Spans()), signature(out.col.Spans()))
			t.Logf("RESULT %s D14 download.id absent on %-15s: mutated=%d warnings=%d spans=%d/%d identical-to-baseline=%v",
				m.name, kind.name, dropped, len(out.warns), len(out.col.Spans()), len(base.col.Spans()), same)
		}
	}
}

// Garbage in: no panic, no error, no state change that breaks later events.
func TestGarbageEvents(t *testing.T) {
	for _, m := range models {
		st, _ := memStore.new(t)
		col := newCol()
		e, err := m.open(st, col, m.variant(variant{}))
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range []fx.Event{
			{}, {Type: "radarr.grab"}, {Type: "radarr.grab", Source: "radarr", Time: mustT("2026-01-01T00:00:00Z")},
			{Type: "sabnzbd.download.done", Keys: []fx.Key{{Name: "download.id", Value: ""}}},
			{Type: "nothing.we.know", Keys: []fx.Key{{Name: "x", Value: "y"}}, Attrs: map[string]any{"a": nil}},
		} {
			if err := e.Event(ev); err != nil {
				t.Errorf("%s: %+v: %v", m.name, ev, err)
			}
		}
	}
}
