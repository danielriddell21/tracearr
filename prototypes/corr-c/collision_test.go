package corrc

import (
	"testing"
	"time"
)

func evAt(typ string, at string, keys []Key, attrs map[string]any, id string) Event {
	tm, _ := time.Parse(time.RFC3339, at)
	return Event{Source: typ[:len(typ)-len(typ[indexDot(typ):])], Type: typ, Time: tm, ID: id, Keys: keys, Attrs: attrs}
}
func indexDot(s string) int {
	for i := range s {
		if s[i] == '.' {
			return i
		}
	}
	return len(s)
}

func feed(t *testing.T, evs ...Event) *Collector {
	col := NewCollector()
	e := NewEngine("x", allRules(), NewMemStore(), col)
	for _, ev := range evs {
		if err := e.Process(ev); err != nil {
			t.Fatal(err)
		}
	}
	return col
}

// Semantic collision 1: two seasons of one series requested separately share the workflow key (tvdb) -> one trace.
func TestCollisionTwoSeasonRequests(t *testing.T) {
	tv := []Key{{"media.tvdb", "100"}}
	col := feed(t,
		evAt("overseerr.request.pending", "2026-01-01T00:00:00Z", tv, map[string]any{"media.seasons": "1"}, "1"),
		evAt("overseerr.request.pending", "2026-01-01T00:05:00Z", tv, map[string]any{"media.seasons": "2"}, "2"),
		evAt("overseerr.request.available", "2026-01-02T00:00:00Z", tv, nil, "3"),
		evAt("overseerr.request.available", "2026-01-03T00:00:00Z", tv, nil, "4"),
	)
	roots := len(col.Spans())
	t.Logf("two season requests -> %d root span(s) (second request merged into the first; second AVAILABLE ignored)", roots)
	if roots != 1 {
		t.Fatalf("documented collision changed: %d", roots)
	}
}

// Semantic collision 2: the same downloadId reused by a later grab (e.g. torrent hash re-grabbed after a delete):
// the phase records are "consumed", so the second download/grab produce no spans.
func TestCollisionReusedDownloadID(t *testing.T) {
	mk := func(ts string) []Event {
		return []Event{
			{Source: "radarr", Type: "radarr.grab", Time: mustT(ts), Keys: []Key{{"media.tmdb", "5"}, {"download.id", "HASH"}}, Attrs: map[string]any{"media.protocol": "torrent"}},
		}
	}
	imp := func(ts string) Event {
		return Event{Source: "radarr", Type: "radarr.import", Time: mustT(ts), Keys: []Key{{"media.tmdb", "5"}, {"download.id", "HASH"}}, Attrs: map[string]any{}}
	}
	evs := append(mk("2026-01-01T00:00:00Z"), imp("2026-01-01T01:00:00Z"))
	evs = append(evs, mk("2026-01-05T00:00:00Z")...)
	evs = append(evs, imp("2026-01-05T01:00:00Z"))
	col := feed(t, evs...)
	t.Logf("same downloadId used twice -> %d spans (expected 2 attempts x 3 = 6 if distinct)", len(col.Spans()))
	if len(col.Spans()) >= 6 {
		t.Fatalf("documented collision changed: %d", len(col.Spans()))
	}
}

func mustT(s string) time.Time { x, _ := time.Parse(time.RFC3339, s); return x }

func BenchmarkSeasonPack(b *testing.B) {
	sc := load(b, "arr-series-season-pack")
	var evs []Event
	for _, fe := range sc.Events {
		cs, _ := Adapt(fe)
		evs = append(evs, cs...)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		e := NewEngine("x", allRules(), NewMemStore(), NewCollector())
		for _, ev := range evs {
			e.Process(ev)
		}
	}
	b.ReportMetric(float64(b.Elapsed().Microseconds())/float64(b.N*len(evs)), "us/event")
}

func TestStateSize(t *testing.T) {
	for _, s := range scenarios {
		sc := load(t, s.Name)
		col, eng := run(t, sc, runOpts{})
		n, b := eng.Store.(*FileStore).Size()
		t.Logf("%s: state records=%d bytes=%d spans=%d", s.L, n, b, len(col.Last))
	}
}
