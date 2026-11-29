package netcap

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/danielriddell21/tracearr/prototypes/fixtures"
)

// fixtureClock is the injected event clock: X-Fixture-At, as fixtures/replay sends it.
func fixtureClock(r *http.Request) time.Time {
	t, err := time.Parse(time.RFC3339, r.Header.Get("X-Fixture-At"))
	if err != nil {
		return time.Time{}
	}
	return t
}

type liveRig struct {
	stubs   map[string]*httptest.Server // app -> stub upstream
	taps    map[string]*httptest.Server // app -> reverse tap in front of it
	fwd     *httptest.Server            // forward (HTTP_PROXY) tap
	got     chan *Exchange
	closeFn []func()
}

func newRig(t testing.TB, sc *fixtures.Scenario) *liveRig {
	r := &liveRig{stubs: map[string]*httptest.Server{}, taps: map[string]*httptest.Server{}, got: make(chan *Exchange, 1024)}
	sink := func(x *Exchange) { r.got <- x }
	for _, app := range []string{"sabnzbd", "sonarr", "nzbget"} {
		st := httptest.NewServer(NewStub(app, sc))
		u, _ := url.Parse(st.URL)
		tap := httptest.NewServer(&Tap{Mode: ModeReverse, Upstream: u, DstApp: app, Sink: sink, Now: fixtureClock,
			SrcApps: map[string]string{"127.0.0.1": "loopback-client"}})
		r.stubs[app], r.taps[app] = st, tap
		r.closeFn = append(r.closeFn, st.Close, tap.Close)
	}
	r.fwd = httptest.NewServer(&Tap{Mode: ModeForward, Sink: sink, Now: fixtureClock})
	r.closeFn = append(r.closeFn, r.fwd.Close)
	t.Cleanup(func() {
		for _, f := range r.closeFn {
			f()
		}
	})
	return r
}

// send replays one fixture client request to base (or via proxy).
func send(t testing.TB, cl *http.Client, base string, fe fixtures.FixtureEvent) []byte {
	_, method, uri, h, body, err := FixtureRequest(fe)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(method, base+uri, strings.NewReader(body))
	for k := range h {
		if k != "Host" && k != "Connection" {
			req.Header.Set(k, h.Get(k))
		}
	}
	req.Header.Set("X-Fixture-At", fe.At.Format(time.RFC3339))
	resp, err := cl.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return b
}

func (r *liveRig) collect(t testing.TB, n int) []*Exchange {
	var out []*Exchange
	for i := 0; i < n; i++ {
		select {
		case x := <-r.got:
			out = append(out, x)
		case <-time.After(5 * time.Second):
			t.Fatalf("only %d/%d exchanges captured", i, n)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	return out
}

func summary(evs []fixtures.Event) []string {
	var s []string
	for _, e := range evs {
		s = append(s, fmt.Sprintf("%s %s %v", e.Type, e.Time.UTC().Format(time.RFC3339), e.Keys))
	}
	return s
}

// The live proxy path (real HTTP through httputil.ReverseProxy / forward
// proxy, stub upstreams replaying fixture h responses) must produce the same
// events as the offline fixture path, and the client must get the upstream's
// bytes unchanged.
func TestLiveTap_ReverseAndForward_MatchOffline(t *testing.T) {
	sc, _ := loadH(t)
	_, offline, _, _ := runH(t, sc)
	want := summary(offline)

	for _, mode := range []string{"reverse", "forward"} {
		t.Run(mode, func(t *testing.T) {
			rig := newRig(t, sc)
			cl := &http.Client{Transport: &http.Transport{}}
			if mode == "forward" {
				pu, _ := url.Parse(rig.fwd.URL)
				cl.Transport = &http.Transport{Proxy: http.ProxyURL(pu)}
			}
			for _, fe := range sc.Events {
				app, _, _, _, _, _ := FixtureRequest(fe)
				base := rig.taps[app].URL
				if mode == "forward" {
					base = rig.stubs[app].URL // absolute URL to the real upstream; the proxy sees it
				}
				got := send(t, cl, base, fe)
				var nb netBody
				_ = json.Unmarshal(fe.Body, &nb)
				if string(got) != nb.Response.Body {
					t.Errorf("%s: client got altered body (%d vs %d bytes)", fe.ID, len(got), len(nb.Response.Body))
				}
			}
			xs := rig.collect(t, len(sc.Events))
			eng := NewEngine()
			var live []fixtures.Event
			for _, x := range xs {
				if mode == "forward" {
					x.Conn.DstApp = "" // forward mode only knows 127.0.0.1; rules fall back to their default app name
				}
				live = append(live, eng.Process(x)...)
			}
			gotS := summary(live)
			if strings.Join(gotS, "\n") != strings.Join(want, "\n") {
				t.Errorf("live %s events differ from offline:\n got:\n  %s\nwant:\n  %s", mode, strings.Join(gotS, "\n  "), strings.Join(want, "\n  "))
			}
			if eng.State.Leaks != 0 {
				t.Errorf("taint fired %d", eng.State.Leaks)
			}
			spans := Join(live)
			if len(spans) != 4 {
				t.Errorf("spans=%d want 4", len(spans))
			}
			t.Logf("%s: %d exchanges -> %d events -> %d logical spans", mode, len(xs), len(live), len(spans))
		})
	}
}

// NZBGet: fixture h has no NZBGet traffic, so this is a synthetic append in
// the shape Sonarr's NzbgetProxy sends (JSON-RPC over POST /jsonrpc, Basic
// auth, PPParameters drone=<guid>). The stub answers result=4242.
func TestLiveTap_NZBGetAppend_Synthetic(t *testing.T) {
	sc, _ := loadH(t)
	rig := newRig(t, sc)
	body := `{"jsonrpc":"2.0","method":"append","id":1,"params":["Andor.S02E01.1080p.WEB-DL.nzb","PG56Lz4+base64nzb...","tv",0,false,false,"",0,"SCORE",[{"Name":"drone","Value":"0f1e2d3c4b5a69788796a5b4c3d2e1f0"}]]}`
	req, _ := http.NewRequest("POST", rig.taps["nzbget"].URL+"/jsonrpc", strings.NewReader(body))
	req.SetBasicAuth("nzbget", "tegbzn6789")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Fixture-At", "2026-11-22T19:40:50Z")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	x := rig.collect(t, 1)[0]
	eng := NewEngine()
	evs := eng.Process(x)
	if len(evs) != 1 || evs[0].Type != "nzbget.grab" || evs[0].Key("download.id") != "0f1e2d3c4b5a69788796a5b4c3d2e1f0" || evs[0].Attrs["nzbget.nzbid"] != "4242" {
		t.Fatalf("nzbget append -> %+v", evs)
	}
	b, _ := json.Marshal(evs)
	if strings.Contains(string(b), "tegbzn6789") || eng.State.Leaks != 0 {
		t.Errorf("basic auth leaked / taint=%d", eng.State.Leaks)
	}
	t.Logf("nzbget event: %s", b)
}

// Rule fragility: realistic variations of the same business action. Each row
// records what the default rules do today. "miss" rows are documented
// limitations, asserted so a change in behaviour is noticed.
func TestRuleFragility(t *testing.T) {
	sc, _ := loadH(t)
	base, _ := FromFixture(sc.Event("sab-addfile"))
	gz := func(b []byte) []byte {
		var buf bytes.Buffer
		w := gzip.NewWriter(&buf)
		w.Write(b)
		w.Close()
		return buf.Bytes()
	}
	clone := func(f func(x *Exchange)) *Exchange {
		c := *base
		u := *base.Req.URL
		c.Req.URL = &u
		c.Req.Headers = base.Req.Headers.Clone()
		c.Resp.Headers = base.Resp.Headers.Clone()
		f(&c)
		return &c
	}
	setQ := func(x *Exchange, k, v string) {
		q := x.Req.URL.Query()
		if v == "" {
			q.Del(k)
		} else {
			q.Set(k, v)
		}
		x.Req.URL.RawQuery = q.Encode()
	}
	cases := []struct {
		name    string
		x       *Exchange
		wantKey bool // download.id extracted
		wantEv  bool // a grab event at all
	}{
		{"baseline (Sonarr 4 addfile, output=json)", base, true, true},
		{"url_base /sabnzbd/api", clone(func(x *Exchange) { x.Req.URL.Path = "/sabnzbd/api" }), true, true},
		{"MODE=AddFile (case)", clone(func(x *Exchange) { setQ(x, "mode", "AddFile") }), true, true},
		{"output=xml response", clone(func(x *Exchange) {
			x.Resp.Body = []byte(`<?xml version="1.0"?><result><status>True</status><nzo_ids><item>SABnzbd_nzo_k2m4p6r8</item></nzo_ids></result>`)
		}), false, true},
		{"mode in multipart body, not query", clone(func(x *Exchange) { setQ(x, "mode", "") }), false, false},
		{"response body not captured (eBPF-like, empty)", clone(func(x *Exchange) { x.Resp.Body = nil }), false, true},
		{"response gzip, decoded by tap", clone(func(x *Exchange) {
			x.Resp.Body = gz(base.Resp.Body)
			x.Resp.Headers.Set("Content-Encoding", "gzip")
		}), false, true}, // offline Exchange is not decoded; the live Tap decodes (see TestLiveTap_Gzip)
		{"SAB rejected (status:false)", clone(func(x *Exchange) { x.Resp.Body = []byte(`{"status":false,"error":"API Key Incorrect"}`) }), false, true},
		{"HTTP 403", clone(func(x *Exchange) { x.Resp.Status = 403 }), false, false},
	}
	for _, c := range cases {
		evs := NewEngine().Process(c.x)
		gotEv, gotKey := len(evs) > 0, len(evs) > 0 && evs[0].Key("download.id") != ""
		t.Logf("%-46s events=%d key=%v missing=%v type=%v", c.name, len(evs), gotKey, attr(evs, "net.missing"), typ(evs))
		if gotEv != c.wantEv || gotKey != c.wantKey {
			t.Errorf("%s: event=%v key=%v, want event=%v key=%v", c.name, gotEv, gotKey, c.wantEv, c.wantKey)
		}
	}
}

func attr(evs []fixtures.Event, k string) any {
	if len(evs) == 0 {
		return nil
	}
	return evs[0].Attrs[k]
}
func typ(evs []fixtures.Event) string {
	if len(evs) == 0 {
		return ""
	}
	return evs[0].Type
}

// The live tap transparently gunzips captured response bodies for analysis
// while passing the original gzip bytes to the client.
func TestLiveTap_Gzip(t *testing.T) {
	sc, _ := loadH(t)
	var nb netBody
	_ = json.Unmarshal(sc.Event("sab-addfile").Body, &nb)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		zw := gzip.NewWriter(w)
		zw.Write([]byte(nb.Response.Body))
		zw.Close()
	}))
	defer up.Close()
	u, _ := url.Parse(up.URL)
	got := make(chan *Exchange, 1)
	tap := httptest.NewServer(&Tap{Mode: ModeReverse, Upstream: u, DstApp: "sabnzbd", Sink: func(x *Exchange) { got <- x }, Now: fixtureClock})
	defer tap.Close()
	// DisableCompression: the client asks for gzip itself, like Sonarr's Accept-Encoding.
	cl := &http.Client{Transport: &http.Transport{DisableCompression: true}}
	send(t, cl, tap.URL, sc.Event("sab-addfile"))
	x := <-got
	evs := NewEngine().Process(x)
	if len(evs) != 1 || evs[0].Key("download.id") != "SABnzbd_nzo_k2m4p6r8" {
		t.Fatalf("gzip: %+v", evs)
	}
}

// ---------------------------------------------------------------- latency

// Benchmarks: same request direct to the stub vs through the reverse tap
// (loopback, keep-alive). The difference is the tap's per-request overhead.
func benchReq(b *testing.B, viaTap bool, id string) {
	sc, err := fixtures.Load("network-arr-grab")
	if err != nil {
		b.Fatal(err)
	}
	st := httptest.NewServer(NewStub("sabnzbd", sc))
	defer st.Close()
	u, _ := url.Parse(st.URL)
	eng := NewEngine()
	tap := httptest.NewServer(&Tap{Mode: ModeReverse, Upstream: u, DstApp: "sabnzbd", Sink: func(x *Exchange) { eng.Process(x) }})
	defer tap.Close()
	base := st.URL
	if viaTap {
		base = tap.URL
	}
	cl := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 4}}
	fe := sc.Event(id)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		send(b, cl, base, fe)
	}
}

func BenchmarkDirect_Addfile(b *testing.B) { benchReq(b, false, "sab-addfile") }
func BenchmarkTap_Addfile(b *testing.B)    { benchReq(b, true, "sab-addfile") }
func BenchmarkDirect_Queue(b *testing.B)   { benchReq(b, false, "sab-queue-poll") }
func BenchmarkTap_Queue(b *testing.B)      { benchReq(b, true, "sab-queue-poll") }

// Rule engine cost alone (scrub taint + match + extract), per exchange.
func BenchmarkEngineProcess_FixtureH(b *testing.B) {
	sc, _ := fixtures.Load("network-arr-grab")
	var xs []*Exchange
	for _, fe := range sc.Events {
		x, _ := FromFixture(fe)
		xs = append(xs, x)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		eng := NewEngine()
		for _, x := range xs {
			eng.Process(x)
		}
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*len(xs))/1000, "µs/exchange")
}
