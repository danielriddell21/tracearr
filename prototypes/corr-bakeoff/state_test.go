package bakeoff

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/danielriddell21/tracearr/prototypes/corr-bakeoff/core"
	"github.com/danielriddell21/tracearr/prototypes/corr-bakeoff/kv"
	fx "github.com/danielriddell21/tracearr/prototypes/fixtures"
)

func prefixUsage(st kv.Store) map[string][2]int64 {
	m := map[string][2]int64{}
	_ = st.Update(func(tx kv.Tx) error {
		tx.Scan("", func(k string, v []byte) bool {
			p := k
			if i := strings.IndexAny(k, "/."); i > 0 {
				p = k[:i]
				if p == "a" || p == "c" {
					if j := strings.IndexAny(k[i+1:], "/."); j > 0 {
						p = k[:i+1+j]
					}
				}
			}
			u := m[p]
			u[0]++
			u[1] += int64(len(k) + len(v))
			m[p] = u
			return true
		})
		return nil
	})
	return m
}

// State after replaying every fixture a-g into ONE bbolt store (what a long-running instance accumulates).
func TestStateSizeAfterFixtures(t *testing.T) {
	for _, m := range models {
		st, _ := boltFactory(true).new(t)
		col := core.NewCollector()
		e, err := m.open(st, col, m.variant(variant{}))
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		var last time.Time
		for i, s := range scenarios {
			sc := load(t, s.Name)
			shift := time.Duration(i) * 24 * time.Hour * 40 // keep scenarios apart in event time
			for _, fe := range sc.Events {
				fe.At = fe.At.Add(shift)
				if fe.Kind == fx.KindControl {
					continue
				}
				evs, err := m.adapt(fe)
				if err != nil {
					t.Fatal(err)
				}
				for _, ev := range evs {
					ev.ID = fmt.Sprintf("%s-%d-%s", s.L, i, ev.ID) // scenarios reuse delivery ids
					if err := e.Event(ev); err != nil {
						t.Fatal(err)
					}
					n++
					last = ev.Time
				}
			}
		}
		_ = e.Advance(last.Add(time.Hour))
		keys, bytes := st.Usage()
		t.Logf("RESULT %s state after all fixtures (%d events, %d spans out): %d keys, %d B payload, bolt file %d B; by prefix %v",
			m.name, n, len(col.Spans()), keys, bytes, st.(*kv.Bolt).FileSize(), prefixUsage(st))
		_, _ = os.Stat("")
	}
}

type flow struct{ i int }

// movie flow: request, grab, download queued/done, import, available. Every 7th flow re-requests the previous title (attempt 2).
func flowEvents(m model, i int, t0 time.Time) []fx.Event {
	s := &syn{m: m, n: i * 10}
	tmdb := fmt.Sprintf("%d", i)
	if i%7 == 0 && i > 0 {
		tmdb = fmt.Sprintf("%d", i-3)
	}
	dl := fmt.Sprintf("DL%d", i)
	req := fmt.Sprintf("RQ%d", i)
	s.add(m.types.pending, "overseerr", t0, []fx.Key{k("request.id", req), k("media.tmdb", tmdb)}, map[string]any{"media.type": "movie", "media.title": "Movie " + tmdb, "media.request_id": req})
	keys := []fx.Key{k("media.tmdb", tmdb), k("download.id", dl)}
	s.add(fmt.Sprintf(m.types.grab, "radarr"), "radarr", t0.Add(time.Minute), keys, map[string]any{"media.type": "movie", "media.release_title": "Movie.1080p", "media.indexer": "x"})
	s.add(m.types.dlq, "sabnzbd", t0.Add(2*time.Minute), []fx.Key{k("download.id", dl)}, map[string]any{})
	s.add(m.types.dld, "sabnzbd", t0.Add(12*time.Minute), []fx.Key{k("download.id", dl)}, map[string]any{"download.status": "completed"})
	s.add(fmt.Sprintf(m.types.imp, "radarr"), "radarr", t0.Add(13*time.Minute), keys, map[string]any{"media.type": "movie", "media.import_path": "/m/x.mkv"})
	s.add(m.types.available, "overseerr", t0.Add(14*time.Minute), []fx.Key{k("request.id", req), k("media.tmdb", tmdb)}, map[string]any{"media.type": "movie", "media.request_id": req})
	return s.evs
}

// Growth and TTL: 1 request every 30 min for 60 days (2880 flows, 17k events). Retention 14 days of event time.
func TestStateGrowthWithTTL(t *testing.T) {
	const days, perDay = 60, 48
	for _, m := range models {
		for _, ttl := range []time.Duration{0, 14 * 24 * time.Hour} {
			st, _ := boltFactory(true).new(t)
			col := core.NewCollector()
			v := variant{}
			if ttl > 0 {
				v.retention = ttl
			}
			e, err := m.open(st, col, m.variant(v))
			if err != nil {
				t.Fatal(err)
			}
			t0 := mustT("2026-01-01T00:00:00Z")
			var rows []string
			i := 0
			for d := 1; d <= days; d++ {
				for j := 0; j < perDay; j++ {
					for _, ev := range flowEvents(m, i, t0.Add(time.Duration(i)*30*time.Minute)) {
						if err := e.Event(ev); err != nil {
							t.Fatal(err)
						}
					}
					i++
				}
				if d == 1 || d == 7 || d == 14 || d == 21 || d == 30 || d == 45 || d == 60 {
					_ = e.Advance(t0.Add(time.Duration(d) * 24 * time.Hour))
					keys, bytes := st.Usage()
					rows = append(rows, fmt.Sprintf("d%d:%dk/%.0fKB", d, keys, float64(bytes)/1024))
				}
			}
			name := "default"
			if ttl > 0 {
				name = "TTL 14d"
			}
			t.Logf("RESULT %s growth %-7s (keys/KB after day): %s; bolt file %.0f KB; final by prefix %v", m.name, name, strings.Join(rows, " "), float64(st.(*kv.Bolt).FileSize())/1024, prefixUsage(st))
		}
	}
}

// Per-event cost with the store configurations that matter.
func TestEventLatency(t *testing.T) {
	for _, m := range models {
		for _, sf := range []storeFactory{memStore, boltFactory(true), boltFactory(false)} {
			st, _ := sf.new(t)
			col := core.NewCollector()
			e, _ := m.open(st, col, m.variant(variant{retention: 14 * 24 * time.Hour}))
			n, flows := 0, 150
			t0 := mustT("2026-01-01T00:00:00Z")
			start := time.Now()
			for i := 0; i < flows; i++ {
				for _, ev := range flowEvents(m, i, t0.Add(time.Duration(i)*30*time.Minute)) {
					_ = e.Event(ev)
					n++
				}
			}
			el := time.Since(start)
			t.Logf("RESULT %s latency store=%s: %d events in %v = %.0f us/event", m.name, sf.name, n, el.Round(time.Millisecond), float64(el.Microseconds())/float64(n))
		}
	}
}
