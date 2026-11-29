// Package netcap is the D7 network-capture spike: a reverse/forward proxy tap
// that records HTTP exchanges between *arr apps, scrubs secrets, and derives
// normalised business events (fixtures.Event) from them with match rules.
//
// Stdlib only. Nothing here is imported from internal/ or cmd/.
package netcap

import (
	"net/http"
	"net/url"
	"time"
)

// Exchange is one captured HTTP request/response pair. It mirrors the
// fixture "network" event body (fixtures/README.md, kind network) so the same
// rule engine can run over fixture replays and over live proxy captures.
type Exchange struct {
	Conn     Conn
	Req      Req
	Resp     Resp
	Start    time.Time // request start (event time)
	End      time.Time // response end
	Truncate bool      // a body was larger than the capture cap

	wall time.Time // wall-clock start, so End = Start + elapsed even with an injected clock
}

type Conn struct {
	SrcApp string // client app identity, if known (listener config, reverse DNS, or fixture)
	DstApp string // server app identity (from the listener in reverse mode)
	Src    string
	Dst    string
	TLS    bool
}

type Req struct {
	Method  string
	URL     *url.URL // path + query; secrets still present until Scrub
	Proto   string
	Headers http.Header
	Body    []byte
}

type Resp struct {
	Status  int
	Headers http.Header
	Body    []byte // decoded (gzip removed) for analysis
}
