package bakeoff

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/danielriddell21/tracearr/prototypes/corr-bakeoff/core"
	"github.com/danielriddell21/tracearr/prototypes/corr-bakeoff/kv"
	fx "github.com/danielriddell21/tracearr/prototypes/fixtures"
)

func newCol() *core.Collector { return core.NewCollector() }

// A season pack of 10 episodes: grab, download, then the 10 imports delivered CONCURRENTLY
// (shuffled across goroutines and across 3 engine instances sharing one store), then "available".
// Lost updates would show up as a grab span that never closes, a missing import, or a second root.
func packTrial(t *testing.T, m model, st kv.Store, engines int, trial int) (spans, grabs, roots, imports int) {
	col := newCol()
	var es []engine
	for i := 0; i < engines; i++ {
		e, err := m.open(st, col, m.variant(variant{}))
		if err != nil {
			t.Fatal(err)
		}
		es = append(es, e)
	}
	s := &syn{m: m}
	t0 := mustT("2026-05-01T10:00:00Z").Add(time.Duration(trial) * 24 * time.Hour)
	tvdb := fmt.Sprintf("%d", 1000+trial)
	dl := fmt.Sprintf("DL%d", trial)
	s.request("pending", t0, "RQ"+dl, tvdb, "1")
	var eps []string
	for i := 1; i <= 10; i++ {
		eps = append(eps, fmt.Sprintf("S01E%02d", i))
	}
	s.sonarrGrab(t0.Add(time.Minute), dl, tvdb, "pack", eps...)
	s.add(m.types.dlq, "sabnzbd", t0.Add(2*time.Minute), []fx.Key{k("download.id", dl)}, map[string]any{})
	s.add(m.types.dld, "sabnzbd", t0.Add(30*time.Minute), []fx.Key{k("download.id", dl)}, map[string]any{"download.status": "completed"})
	for i, e := range eps {
		s.sonarrImport(t0.Add(time.Hour+time.Duration(i)*time.Second), dl, tvdb, e)
	}
	s.request("available", t0.Add(3*time.Hour), "RQ"+dl, tvdb, "1")
	for _, ev := range s.evs[:4] {
		if err := es[0].Event(ev); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	for i, ev := range s.evs[4:14] {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := es[i%engines].Event(ev); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if err := es[0].Event(s.evs[14]); err != nil {
		t.Fatal(err)
	}
	if err := es[0].Advance(t0.Add(48 * time.Hour)); err != nil {
		t.Fatal(err)
	}
	for _, sp := range col.Spans() {
		switch {
		case sp.ParentID == "":
			roots++
		case sp.Name == "sonarr.grab":
			grabs++
		case sp.Name == "sonarr.import":
			imports++
		}
	}
	return len(col.Spans()), grabs, roots, imports
}

func TestConcurrentSameKey(t *testing.T) {
	const trials = 100
	for _, m := range models {
		for _, cfg := range []struct {
			name    string
			mk      func(testing.TB) kv.Store
			engines int
			mustOK  bool
		}{
			{"mem, 1 engine", func(testing.TB) kv.Store { return kv.NewMem() }, 1, true},
			{"mem, 3 engines on one shared store", func(testing.TB) kv.Store { return kv.NewMem() }, 3, true},
			{"bolt, 3 engines on one shared store", func(tb testing.TB) kv.Store { s, _ := boltFactory(true).new(tb); return s }, 3, true},
			{"NEGATIVE CONTROL: shared store WITHOUT transactions, 3 engines", func(testing.TB) kv.Store { s := kv.NewMem(); s.NoIsol = true; return s }, 3, false},
		} {
			ok := 0
			var last string
			for trial := 0; trial < trials; trial++ {
				st := cfg.mk(t)
				spans, grabs, roots, imports := packTrial(t, m, st, cfg.engines, 0)
				if spans == 13 && grabs == 1 && roots == 1 && imports == 10 {
					ok++
				} else {
					last = fmt.Sprintf("spans=%d grabs=%d roots=%d imports=%d", spans, grabs, roots, imports)
				}
				st.Close()
			}
			t.Logf("RESULT %s concurrency %-62s: %d/%d trials complete (want 13 spans: 1 root, 1 grab, 10 imports); last bad: %s", m.name, cfg.name, ok, trials, last)
			if cfg.mustOK && ok != trials {
				t.Errorf("%s %s: lost updates in %d/%d trials (%s)", m.name, cfg.name, trials-ok, trials, last)
			}
		}
	}
}

// The same delivery arriving 8x at once (webhook retries) must apply exactly once.
func TestConcurrentDuplicateDelivery(t *testing.T) {
	for _, m := range models {
		bad := 0
		for trial := 0; trial < 50; trial++ {
			st := kv.NewMem()
			col := newCol()
			var es []engine
			for i := 0; i < 3; i++ {
				e, _ := m.open(st, col, m.variant(variant{}))
				es = append(es, e)
			}
			s := &syn{m: m}
			t0 := mustT("2026-05-01T10:00:00Z")
			s.movieChain(t0, "DUP", "9", false)
			for _, ev := range s.evs[:3] {
				_ = es[0].Event(ev)
			}
			var wg sync.WaitGroup
			for i := 0; i < 8; i++ {
				wg.Add(1)
				go func() { defer wg.Done(); _ = es[i%3].Event(s.evs[3]) }()
			}
			wg.Wait()
			n := 0
			for _, sp := range col.Spans() {
				if sp.Name == "radarr.import" || sp.Name == "media.request" {
					n++
				}
			}
			if n != 2 || len(col.All) != 4 {
				bad++
			}
		}
		t.Logf("RESULT %s duplicate delivery x8 concurrent: %d/50 trials wrong", m.name, bad)
		if bad > 0 {
			t.Errorf("%s: duplicate concurrent deliveries applied more than once in %d trials", m.name, bad)
		}
	}
}
