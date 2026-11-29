package defstarlark

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/danielriddell21/tracearr/prototypes/def-starlark/defstar"
	"github.com/danielriddell21/tracearr/prototypes/fixtures"
	"go.starlark.net/starlark"
)

func decodeAll(t testing.TB, name string) (n int) {
	sc, _ := fixtures.Load(name)
	d := newDefs(t)
	for _, fe := range sc.Events {
		if fe.Kind == fixtures.KindControl {
			continue
		}
		evs, err := d.Decode(fe)
		if err != nil {
			t.Fatal(err)
		}
		n += len(evs)
	}
	return
}

// Unit test of a pack in isolation: synthetic request in, events out; no engine, no fixtures.
func TestPackUnit(t *testing.T) {
	d := newDefs(t)
	r := defstar.Request{Source: "sabnzbd", Kind: "script", Headers: map[string]string{"Authorization": "Bearer script-fixture-token"},
		Body: []byte(`{"event":"post_processed","download_id":"X1","status":"Failed: unpack","size_bytes":5}`), At: time.Unix(100, 0)}
	if err := d.Packs["sabnzbd"].Verify(d.L, r); err != nil {
		t.Fatal(err)
	}
	evs, err := d.Packs["sabnzbd"].Handle(d.L, r)
	if err != nil || len(evs) != 1 || evs[0].Type != "sabnzbd.download.failed" || evs[0].Attrs["error.type"] != "download.failed" || evs[0].Key("download.id") != "X1" {
		t.Fatalf("%v %+v", err, evs)
	}
	// pure-Starlark function test through the pack's globals
	th := &starlark.Thread{Name: "t"}
	v, err := starlark.Call(th, d.Packs["sonarr"].Globals()["pad2"], starlark.Tuple{starlark.MakeInt(7)}, nil)
	if err != nil || v.String() != `"07"` {
		t.Fatal(v, err)
	}
}

func TestRejects(t *testing.T) {
	d := newDefs(t)
	sc, _ := fixtures.Load("github-pr-to-deploy")
	fe := sc.Event("pr-opened")
	good, _ := Request(fe)
	if err := d.Packs["github"].Verify(d.L, good); err != nil {
		t.Fatal(err)
	}
	bad := good
	bad.Body = append([]byte(nil), good.Body...)
	bad.Body[10] ^= 1
	if err := d.Packs["github"].Verify(d.L, bad); !errors.Is(err, defstar.ErrRejected) {
		t.Fatalf("tampered body accepted: %v", err)
	}
	bad = good
	bad.Headers = map[string]string{"X-GitHub-Event": "ping"}
	if err := d.Packs["github"].Verify(d.L, bad); !errors.Is(err, defstar.ErrRejected) {
		t.Fatalf("unsigned accepted: %v", err)
	}
	// Radarr with wrong basic auth
	sc, _ = fixtures.Load("arr-movie-happy")
	g, _ := Request(sc.Event("grab"))
	g.Headers = map[string]string{"Authorization": "Basic AAAA"}
	if err := d.Packs["radarr"].Verify(d.L, g); !errors.Is(err, defstar.ErrRejected) {
		t.Fatalf("bad basic accepted: %v", err)
	}
}

// Buggy scripts: what does the author see? (-v prints the messages for RESULTS.md)
func TestBuggyPacks(t *testing.T) {
	cases := []struct{ file, want string }{
		{"buggy_syntax", "got identifier"},
		{"buggy_typo", "unhandled index operation NoneType"},
		{"buggy_name", "dict has no .title field or method"},
		{"buggy_loop", "too many steps"},
		{"buggy_io", "undefined: open"},
		{"buggy_load", "only sibling"},
		{"buggy_recursion", "called recursively"},
		{"buggy_shape", "key \"a\""},
	}
	l := &defstar.Loader{Dir: "examples", Secrets: Secrets}
	body := []byte(`{"eventType":"Grab","movie":{"tmdbId":1}}`)
	for _, c := range cases {
		p, err := l.LoadFile(c.file, filepath.Join("examples", c.file+".star"))
		if err == nil {
			p.MaxSteps = 100_000
			_, err = p.Handle(l, defstar.Request{Source: "radarr", Kind: "webhook", Body: body, At: time.Now()})
		}
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err=%v, want substring %q", c.file, err, c.want)
			continue
		}
		if testing.Verbose() {
			fmt.Printf("---- %s\n%v\n", c.file, err)
		}
	}
	_ = os.Stdout
}

// Steps per event, and ns/event for each stage.
func TestSteps(t *testing.T) {
	d := newDefs(t)
	sc, _ := fixtures.Load("arr-series-season-pack")
	for _, id := range []string{"grab", "import-e01"} {
		r, _ := Request(sc.Event(id))
		n, err := d.Packs["sonarr"].HandleSteps(d.L, r)
		t.Logf("sonarr %s: %d steps (err=%v)", id, n, err)
	}
}

func BenchmarkDecode(b *testing.B) {
	d := newDefs(b)
	sc, _ := fixtures.Load("arr-series-season-pack")
	var fes []fixtures.FixtureEvent
	for _, fe := range sc.Events {
		fes = append(fes, fe)
	}
	b.ResetTimer()
	n := 0
	for i := 0; i < b.N; i++ {
		for _, fe := range fes {
			evs, err := d.Decode(fe)
			if err != nil {
				b.Fatal(err)
			}
			n += len(evs)
		}
	}
	b.ReportMetric(float64(b.Elapsed().Microseconds())/float64(n), "µs/event")
}

func BenchmarkDecodeAndCorrelate(b *testing.B) {
	sc, _ := fixtures.Load("arr-series-season-pack")
	d := newDefs(b)
	var evs []fixtures.Event
	for _, fe := range sc.Events {
		e, _ := d.Decode(fe)
		evs = append(evs, e...)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		exp := newExp()
		e := newEngine(b, b.TempDir(), exp)
		b.StartTimer()
		for _, ev := range evs {
			if err := e.Process(ev); err != nil {
				b.Fatal(err)
			}
		}
	}
	b.ReportMetric(float64(b.Elapsed().Microseconds())/float64(b.N*len(evs)), "µs/event")
}

func TestStateSize(t *testing.T) {
	for _, name := range arrScenarios {
		sc, _ := fixtures.Load(name)
		d := newDefs(t)
		e := newEngine(t, t.TempDir(), newExp())
		for _, fe := range sc.Events {
			if fe.Kind == fixtures.KindControl {
				continue
			}
			evs, _ := d.Decode(fe)
			for _, ev := range evs {
				e.Process(ev)
			}
		}
		t.Logf("%s: state %d bytes", name, e.StateSize())
	}
}
