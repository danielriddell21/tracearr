package netcap

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/danielriddell21/tracearr/prototypes/fixtures"
)

// netBody is the fixture "network" event body (fixtures/README.md).
type netBody struct {
	Conn struct {
		SrcApp string `json:"src_app"`
		Src    string `json:"src"`
		DstApp string `json:"dst_app"`
		Dst    string `json:"dst"`
		TLS    bool   `json:"tls"`
	} `json:"conn"`
	Request struct {
		Method  string            `json:"method"`
		URL     string            `json:"url"`
		Proto   string            `json:"proto"`
		Headers map[string]string `json:"headers"`
		Body    string            `json:"body"`
	} `json:"request"`
	Response struct {
		Status  int               `json:"status"`
		Headers map[string]string `json:"headers"`
		Body    string            `json:"body"`
		At      time.Time         `json:"at"`
	} `json:"response"`
	DurationMS int `json:"duration_ms"`
}

func hdr(m map[string]string) http.Header {
	h := http.Header{}
	for k, v := range m {
		h.Set(k, v)
	}
	return h
}

// FromFixture converts a kind=network fixture event to an Exchange, using the
// fixture's `at` as the start time (injected clock; never time.Now()).
func FromFixture(fe fixtures.FixtureEvent) (*Exchange, error) {
	if fe.Kind != fixtures.KindNetwork {
		return nil, fmt.Errorf("%s: not a network event", fe.ID)
	}
	var b netBody
	if err := json.Unmarshal(fe.Body, &b); err != nil {
		return nil, err
	}
	u, err := url.ParseRequestURI(b.Request.URL)
	if err != nil {
		return nil, err
	}
	return &Exchange{
		Conn:  Conn{SrcApp: b.Conn.SrcApp, DstApp: b.Conn.DstApp, Src: b.Conn.Src, Dst: b.Conn.Dst, TLS: b.Conn.TLS},
		Req:   Req{Method: b.Request.Method, URL: u, Proto: b.Request.Proto, Headers: hdr(b.Request.Headers), Body: []byte(b.Request.Body)},
		Resp:  Resp{Status: b.Response.Status, Headers: hdr(b.Response.Headers), Body: []byte(b.Response.Body)},
		Start: fe.At,
		End:   b.Response.At,
	}, nil
}

// FixtureRequest returns the raw request of a network fixture event (for driving stubs/proxies).
func FixtureRequest(fe fixtures.FixtureEvent) (dstApp, method, uri string, h http.Header, body string, err error) {
	var b netBody
	if err = json.Unmarshal(fe.Body, &b); err != nil {
		return
	}
	return b.Conn.DstApp, b.Request.Method, b.Request.URL, hdr(b.Request.Headers), b.Request.Body, nil
}

// Stub replays fixture responses for one app (sabnzbd, sonarr, nzbget).
// Responses are keyed by METHOD + path + SAB mode; repeated keys are served
// in fixture order, the last one sticking. NZBGet has no fixture-h traffic,
// so append is answered synthetically (documented in RESULTS.md).
type Stub struct {
	App   string
	mu    sync.Mutex
	resps map[string][]netBody
	next  map[string]int
}

func stubKey(method string, u *url.URL) string {
	k := strings.ToUpper(method) + " " + u.Path
	if m := u.Query().Get("mode"); m != "" {
		k += "?mode=" + strings.ToLower(m)
	}
	return k
}

func NewStub(app string, sc *fixtures.Scenario) *Stub {
	s := &Stub{App: app, resps: map[string][]netBody{}, next: map[string]int{}}
	for _, fe := range sc.Events {
		if fe.Kind != fixtures.KindNetwork {
			continue
		}
		var b netBody
		if json.Unmarshal(fe.Body, &b) != nil || b.Conn.DstApp != app {
			continue
		}
		u, _ := url.ParseRequestURI(b.Request.URL)
		k := stubKey(b.Request.Method, u)
		s.resps[k] = append(s.resps[k], b)
	}
	return s
}

func (s *Stub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Body != nil {
		var sink [4096]byte
		for {
			if _, err := r.Body.Read(sink[:]); err != nil {
				break
			}
		}
	}
	if s.App == "nzbget" && strings.HasSuffix(r.URL.Path, "/jsonrpc") {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"version":"1.1","result":4242}`))
		return
	}
	k := stubKey(r.Method, r.URL)
	s.mu.Lock()
	list := s.resps[k]
	i := s.next[k]
	if i < len(list)-1 {
		s.next[k] = i + 1
	}
	s.mu.Unlock()
	if len(list) == 0 {
		http.Error(w, "stub: no fixture for "+k, http.StatusNotFound)
		return
	}
	b := list[i]
	for k, v := range b.Response.Headers {
		w.Header().Set(k, v)
	}
	w.WriteHeader(b.Response.Status)
	w.Write([]byte(b.Response.Body))
}
