// netcap is the tap binary: reverse, forward (HTTP_PROXY) or transparent
// (iptables REDIRECT) proxy that prints scrubbed exchanges and derived events
// as JSON lines on stdout.
package main

import (
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/danielriddell21/tracearr/prototypes/fixtures"
	"github.com/danielriddell21/tracearr/prototypes/netcap"
)

type line struct {
	Exchange map[string]any   `json:"exchange"`
	Events   []fixtures.Event `json:"events,omitempty"`
}

func main() {
	mode := flag.String("mode", "reverse", "reverse | forward | transparent")
	listen := flag.String("listen", ":8081", "listen address")
	upstream := flag.String("upstream", "", "reverse mode: upstream base URL")
	dst := flag.String("dst-app", "", "reverse mode: upstream app name")
	src := flag.String("src-apps", "", "ip=app,ip=app")
	resolve := flag.Bool("resolve-src", true, "reverse-DNS client IPs to container names")
	quiet := flag.Bool("quiet", false, "do not print lines (benchmarks)")
	flag.Parse()

	eng := netcap.NewEngine()
	var outMu sync.Mutex
	enc := json.NewEncoder(os.Stdout)
	tap := &netcap.Tap{Mode: netcap.Mode(*mode), DstApp: *dst, ResolveSrc: *resolve, SrcApps: map[string]string{}}
	for _, kv := range strings.Split(*src, ",") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			tap.SrcApps[k] = v
		}
	}
	if *upstream != "" {
		u, err := url.Parse(*upstream)
		if err != nil {
			log.Fatal(err)
		}
		tap.Upstream = u
	}
	tap.Sink = func(x *netcap.Exchange) {
		evs := eng.Process(x)
		if *quiet {
			return
		}
		l := line{Exchange: map[string]any{
			"method": x.Req.Method, "url": netcap.ScrubURL(x.Req.URL), "status": x.Resp.Status,
			"src_app": x.Conn.SrcApp, "src": x.Conn.Src, "dst_app": x.Conn.DstApp, "dst": x.Conn.Dst,
			"dur_ms": float64(x.End.Sub(x.Start).Microseconds()) / 1000, "truncated": x.Truncate,
			"req_bytes": len(x.Req.Body), "resp_bytes": len(x.Resp.Body),
		}, Events: evs}
		outMu.Lock()
		enc.Encode(l)
		outMu.Unlock()
	}
	srv := &http.Server{Addr: *listen, Handler: tap, ReadHeaderTimeout: 30 * time.Second}
	if *mode == "transparent" {
		srv.ConnContext = netcap.ConnContext
	}
	log.Printf("netcap %s on %s upstream=%s dst=%s", *mode, *listen, *upstream, *dst)
	log.Fatal(srv.ListenAndServe())
}
