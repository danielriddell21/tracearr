package netcap

import (
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestScrubURL(t *testing.T) {
	cases := []struct{ in, mustNot string }{
		{"/api?mode=addfile&apikey=5ab0f1c2d3e4f5a6b7c8d9e0f1a2b3c4&cat=tv", "5ab0f1c2"},
		{"/api?mode=queue&ma_username=bob&ma_password=hunter22", "hunter22"},
		{"/api?mode=addurl&name=https%3A%2F%2Fidx.example%2Fapi%3Ft%3Dget%26apikey%3Dindexersecret99&apikey=x1x2x3x4", "indexersecret99"},
		{"/nzbuser:nzbpass123/jsonrpc", "nzbpass123"},
		{"/1/api?t=tvsearch&tvdbid=1&APIKEY=prowlarrkey777", "prowlarrkey777"},
	}
	for _, c := range cases {
		u, _ := url.ParseRequestURI(c.in)
		got := ScrubURL(u)
		if strings.Contains(got, c.mustNot) {
			t.Errorf("ScrubURL(%s) = %s leaks %s", c.in, got, c.mustNot)
		}
		t.Logf("%s\n    -> %s", c.in, got)
	}
}

func TestScrubHeadersAndBodies(t *testing.T) {
	h := http.Header{}
	h.Set("X-Api-Key", "50a7700a1b2c3d4e5f60718293a4b5c6")
	h.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("nzbget:tegbzn6789")))
	h.Set("User-Agent", "Sonarr/4")
	sh := ScrubHeaders(h)
	if sh.Get("X-Api-Key") != redacted || sh.Get("Authorization") != redacted || sh.Get("User-Agent") == redacted {
		t.Errorf("headers: %v", sh)
	}
	// Sonarr download-client payloads carry secrets as {"name":"apiKey","value":...}
	body := `{"name":"SAB","fields":[{"name":"host","value":"sab"},{"name":"apiKey","value":"deadbeefcafe"},{"name":"password","value":"pw12345"}],"nested":{"accessToken":"tok999999"},"duplicate_key":"andor/2"}`
	out := string(ScrubJSON([]byte(body)))
	for _, s := range []string{"deadbeefcafe", "pw12345", "tok999999"} {
		if strings.Contains(out, s) {
			t.Errorf("ScrubJSON leaks %s: %s", s, out)
		}
	}
	if !strings.Contains(out, "andor/2") {
		t.Errorf("ScrubJSON over-redacted duplicate_key: %s", out)
	}
	nzb := `<head><meta type="name">x</meta><meta type="password">s3cretRar</meta></head>`
	if strings.Contains(string(ScrubNZB([]byte(nzb))), "s3cretRar") {
		t.Error("NZB password leaked")
	}
	// Secrets() must find Basic-auth parts for the taint list.
	x := &Exchange{Req: Req{URL: &url.URL{Path: "/jsonrpc"}, Headers: h}, Resp: Resp{Headers: http.Header{}}}
	sec := strings.Join(Secrets(x), ",")
	if !strings.Contains(sec, "tegbzn6789") || !strings.Contains(sec, "50a7700a") {
		t.Errorf("Secrets() missed: %s", sec)
	}
}

// A rule that copies a raw field must be caught by the taint check.
func TestTaintCatchesSloppyRule(t *testing.T) {
	eng := NewEngine()
	eng.Rules = append(eng.Rules, &Rule{Name: "sloppy", Path: sabAPIPath, Query: map[string]string{"mode": "queue"},
		Extract: func(x *Exchange, st *State) []fixturesEvent { return sloppy(x) }})
	u, _ := url.ParseRequestURI("/api?mode=queue&apikey=5ab0f1c2d3e4f5a6b7c8d9e0f1a2b3c4")
	evs := eng.Process(&Exchange{Req: Req{Method: "GET", URL: u, Headers: http.Header{}}, Resp: Resp{Status: 200, Body: []byte(`{"queue":{"slots":[]}}`)}})
	if eng.State.Leaks != 1 {
		t.Fatalf("Leaks=%d", eng.State.Leaks)
	}
	for _, e := range evs {
		if strings.Contains(e.Attrs["url"].(string), "5ab0f1c2") {
			t.Error("taint did not redact")
		}
	}
}
