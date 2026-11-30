package bakeoff

import (
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/danielriddell21/tracearr/prototypes/corr-bakeoff/core"
	fx "github.com/danielriddell21/tracearr/prototypes/fixtures"
)

// syn builds model-neutral synthetic events (same keys and attrs as both adapters produce).
type syn struct {
	m   model
	n   int
	evs []fx.Event
}

func (s *syn) add(typ, src string, at time.Time, keys []fx.Key, attrs map[string]any) {
	s.n++
	s.evs = append(s.evs, fx.Event{Source: src, Type: typ, Time: at, ID: fmt.Sprintf("syn-%d", s.n), Keys: keys, Attrs: attrs})
}
func k(n, v string) fx.Key { return fx.Key{Name: n, Value: v} }

func (s *syn) request(kind string, at time.Time, reqID, tvdb, seasons string) {
	typ := s.m.types.pending
	if kind == "available" {
		typ = s.m.types.available
	}
	s.add(typ, "overseerr", at, []fx.Key{k("request.id", reqID), k("media.tvdb", tvdb)},
		map[string]any{"media.type": "tv", "media.seasons": seasons, "media.request_id": reqID, "media.title": "Series"})
}
func (s *syn) sonarrGrab(at time.Time, dl, tvdb, title string, eps ...string) {
	keys := []fx.Key{k("media.tvdb", tvdb), k("download.id", dl)}
	for _, e := range eps {
		keys = append(keys, k("media.episode", e))
	}
	s.add(fmt.Sprintf(s.m.types.grab, "sonarr"), "sonarr", at, keys, map[string]any{"media.type": "tv", "media.release_title": title, "media.protocol": "usenet"})
}
func (s *syn) sonarrImport(at time.Time, dl, tvdb, ep string) {
	s.add(fmt.Sprintf(s.m.types.imp, "sonarr"), "sonarr", at, []fx.Key{k("media.tvdb", tvdb), k("download.id", dl), k("media.episode", ep)},
		map[string]any{"media.type": "tv", "media.episode_number": ep})
}
func (s *syn) movieChain(at time.Time, dl, tmdb string, upgrade bool) {
	keys := []fx.Key{k("media.tmdb", tmdb), k("download.id", dl)}
	a := map[string]any{"media.type": "movie"}
	s.add(fmt.Sprintf(s.m.types.grab, "radarr"), "radarr", at, keys, a)
	s.add(s.m.types.dlq, "sabnzbd", at.Add(time.Minute), []fx.Key{k("download.id", dl)}, map[string]any{})
	s.add(s.m.types.dld, "sabnzbd", at.Add(10*time.Minute), []fx.Key{k("download.id", dl)}, map[string]any{"download.status": "completed"})
	ia := map[string]any{"media.type": "movie", "media.is_upgrade": upgrade}
	if upgrade {
		ia["media.upgrade_reason"] = "quality_upgrade" // model C's adapter sets this on isUpgrade
	}
	s.add(fmt.Sprintf(s.m.types.imp, "radarr"), "radarr", at.Add(11*time.Minute), keys, ia)
}

func (s *syn) run(t testing.TB, v variant) *outcome {
	t.Helper()
	st, _ := memStore.new(t)
	col := core.NewCollector()
	var warns []string
	v = s.m.variant(v)
	v.warn = func(m string) { warns = append(warns, m) }
	e, err := s.m.open(st, col, v)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range s.evs {
		if err := e.Event(ev); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.Advance(s.evs[len(s.evs)-1].Time.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	return &outcome{col: col, st: st, warns: warns}
}

// traces groups spans by trace ID and returns a printable summary.
func traces(spans []core.SpanRec) map[string][]core.SpanRec {
	m := map[string][]core.SpanRec{}
	for _, s := range spans {
		m[s.TraceID] = append(m[s.TraceID], s)
	}
	return m
}

func summary(spans []core.SpanRec) string {
	var parts []string
	for _, tr := range traces(spans) {
		var names []string
		req := ""
		for _, s := range tr {
			names = append(names, s.Name)
			if s.ParentID == "" {
				req = fmt.Sprint(s.Attrs["media.request_id"])
			}
		}
		sort.Strings(names)
		parts = append(parts, fmt.Sprintf("trace[req=%s]{%s}", req, strings.Join(names, ",")))
	}
	sort.Strings(parts)
	return fmt.Sprintf("%d traces, %d spans: %s", len(parts), len(spans), strings.Join(parts, " "))
}

func seriesTwoSeasons(m model) *syn {
	s := &syn{m: m}
	t0 := mustT("2026-02-01T10:00:00Z")
	s.request("pending", t0, "R1", "100", "1")
	s.request("pending", t0.Add(5*time.Minute), "R2", "100", "2")
	s.sonarrGrab(t0.Add(10*time.Minute), "D1", "100", "S01 pack", "S01E01", "S01E02")
	s.sonarrGrab(t0.Add(15*time.Minute), "D2", "100", "S02 pack", "S02E01", "S02E02")
	s.sonarrImport(t0.Add(time.Hour), "D1", "100", "S01E01")
	s.sonarrImport(t0.Add(time.Hour+time.Minute), "D1", "100", "S01E02")
	s.sonarrImport(t0.Add(2*time.Hour), "D2", "100", "S02E01")
	s.sonarrImport(t0.Add(2*time.Hour+time.Minute), "D2", "100", "S02E02")
	s.request("available", t0.Add(24*time.Hour), "R1", "100", "1")
	s.request("available", t0.Add(25*time.Hour), "R2", "100", "2")
	return s
}

// grabTrace returns the root request id of the trace holding the grab span with this title.
func grabsByRequest(spans []core.SpanRec) map[string]string {
	rootReq := map[string]string{}
	for _, s := range spans {
		if s.ParentID == "" {
			rootReq[s.TraceID] = fmt.Sprint(s.Attrs["media.request_id"])
		}
	}
	out := map[string]string{}
	for _, s := range spans {
		if title, ok := s.Attrs["media.release_title"]; ok {
			out[fmt.Sprint(title)] = rootReq[s.TraceID]
		}
	}
	return out
}

// D20 collision 1: two separate season requests of one series.
func TestCollisionTwoSeasons(t *testing.T) {
	for _, m := range models {
		base := seriesTwoSeasons(m).run(t, variant{})
		uniq := seriesTwoSeasons(m).run(t, variant{files: m.uniq})
		t.Logf("RESULT %s two-seasons default-keys   : %s", m.name, summary(base.col.Spans()))
		t.Logf("RESULT %s two-seasons author-keys    : %s", m.name, summary(uniq.col.Spans()))
		if n := len(traces(uniq.col.Spans())); n != 2 {
			t.Errorf("%s author keys: %d traces, want 2", m.name, n)
		}
		g := grabsByRequest(uniq.col.Spans())
		if g["S01 pack"] != "R1" || g["S02 pack"] != "R2" {
			t.Errorf("%s author keys: grabs attached to wrong request: %v", m.name, g)
		}
		if got := len(uniq.col.Spans()); got != 8 {
			t.Errorf("%s author keys: %d spans, want 8 (2 x root+grab+2 imports)", m.name, got)
		}
	}
}

// One request for seasons 1 AND 2 (multi-valued join key), then a grab per season: should stay one trace.
func TestCollisionMultiSeasonRequest(t *testing.T) {
	for _, m := range models {
		s := &syn{m: m}
		t0 := mustT("2026-02-01T10:00:00Z")
		s.request("pending", t0, "R1", "100", "1,2")
		s.sonarrGrab(t0.Add(10*time.Minute), "D1", "100", "S01 pack", "S01E01")
		s.sonarrGrab(t0.Add(15*time.Minute), "D2", "100", "S02 pack", "S02E01")
		s.sonarrImport(t0.Add(time.Hour), "D1", "100", "S01E01")
		s.sonarrImport(t0.Add(2*time.Hour), "D2", "100", "S02E01")
		s.request("available", t0.Add(24*time.Hour), "R1", "100", "1,2")
		out := s.run(t, variant{files: m.uniq})
		n := len(traces(out.col.Spans()))
		t.Logf("RESULT %s multi-season-request author-keys: %s", m.name, summary(out.col.Spans()))
		t.Logf("RESULT %s multi-season-request one-trace=%v", m.name, n == 1)
	}
}

func hashReuse(m model) *syn {
	s := &syn{m: m}
	s.movieChain(mustT("2026-03-01T10:00:00Z"), "HASH", "5", false)
	s.movieChain(mustT("2026-03-05T10:00:00Z"), "HASH", "5", false)
	return s
}

// D20 collision 2: the same downloadId (torrent hash) re-grabbed days later.
func TestCollisionReusedDownloadID(t *testing.T) {
	for _, m := range models {
		base := hashReuse(m).run(t, variant{})
		uniq := hashReuse(m).run(t, variant{files: m.uniq})
		t.Logf("RESULT %s reused-downloadId default-keys: %s", m.name, summary(base.col.Spans()))
		t.Logf("RESULT %s reused-downloadId author-keys : %s", m.name, summary(uniq.col.Spans()))
		sp := uniq.col.Spans()
		if len(sp) != 8 || len(traces(sp)) != 2 {
			t.Errorf("%s author keys: want 2 traces x 4 spans, got %s", m.name, summary(sp))
		}
		links := 0
		for _, s := range sp {
			links += len(s.Links)
		}
		if links != 1 {
			t.Errorf("%s author keys: %d links, want 1 (attempt 2 -> attempt 1)", m.name, links)
		}
	}
}

// D19: the attempt label stays neutral until an import confirms an upgrade.
func TestNeutralAttemptLabel(t *testing.T) {
	for _, m := range models {
		for _, upgrade := range []bool{true, false} {
			s := &syn{m: m}
			s.movieChain(mustT("2026-03-01T10:00:00Z"), "D1", "7", false)
			s.movieChain(mustT("2026-03-05T10:00:00Z"), "D2", "7", upgrade)
			// anchor: after the attempt-2 grab, before its import, the anchor already exists with the neutral label
			st, _ := memStore.new(t)
			col := core.NewCollector()
			v := m.variant(variant{strategy: "anchor"})
			e, err := m.open(st, col, v)
			if err != nil {
				t.Fatal(err)
			}
			for i, ev := range s.evs {
				_ = e.Event(ev)
				if i == 4 { // attempt-2 grab delivered, nothing else
					var anchor *core.SpanRec
					for _, sp := range col.Spans() {
						if sp.Attrs["tracearr.anchor"] == true && len(sp.Links) > 0 {
							x := sp
							anchor = &x
						}
					}
					if anchor == nil {
						t.Fatalf("%s: no attempt-2 anchor after its grab", m.name)
					}
					if anchor.Attrs["media.attempt_reason"] != "new_attempt" || anchor.Attrs["media.upgrade_reason"] != nil ||
						anchor.Links[0].Attrs["media.attempt_reason"] != "new_attempt" || anchor.Links[0].Attrs["media.upgrade_reason"] != nil {
						t.Errorf("%s: anchor label not neutral: attrs=%v link=%v", m.name, anchor.Attrs, anchor.Links[0].Attrs)
					}
				}
			}
			_ = e.Advance(s.evs[len(s.evs)-1].Time.Add(time.Hour))
			var sum *core.SpanRec
			for _, sp := range col.Spans() {
				if strings.HasSuffix(sp.Name, ".complete") && sp.Attrs["media.attempt"] != nil && attrStr(sp.Attrs["media.attempt"]) == "2" {
					x := sp
					sum = &x
				}
			}
			if sum == nil {
				t.Fatalf("%s: no attempt-2 summary", m.name)
			}
			up := sum.Attrs["media.upgrade_reason"] == "quality_upgrade"
			t.Logf("RESULT %s D19 import is_upgrade=%v -> final attempt_reason=%v upgrade_reason=%v", m.name, upgrade, sum.Attrs["media.attempt_reason"], sum.Attrs["media.upgrade_reason"])
			if up != upgrade {
				t.Errorf("%s: upgrade_reason confirmed=%v, import said upgrade=%v", m.name, up, upgrade)
			}
			if !upgrade && sum.Attrs["media.attempt_reason"] != "new_attempt" {
				t.Errorf("%s: unconfirmed attempt lost its neutral label: %v", m.name, sum.Attrs)
			}
		}
	}
}
