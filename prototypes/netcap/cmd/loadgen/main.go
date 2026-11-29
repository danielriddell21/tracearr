// loadgen replays fixture h requests (the client side: Overseerr/Sonarr/Prowlarr)
// against per-app targets, or measures latency for one request repeated.
//
//	loadgen -targets sabnzbd=http://tap:8081,sonarr=http://tap2:8082
//	loadgen -targets sabnzbd=http://sab:8080 -bench 2000 -event sab-addfile
//
// HTTP_PROXY is honoured (Go's ProxyFromEnvironment) for forward-proxy tests.
package main

import (
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/danielriddell21/tracearr/prototypes/fixtures"
	"github.com/danielriddell21/tracearr/prototypes/netcap"
)

func main() {
	targets := flag.String("targets", "", "app=baseURL,...")
	bench := flag.Int("bench", 0, "repeat -event N times and print latency percentiles")
	event := flag.String("event", "sab-addfile", "fixture event id for -bench")
	flag.Parse()
	tg := map[string]string{}
	for _, kv := range strings.Split(*targets, ",") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			tg[k] = v
		}
	}
	sc, err := fixtures.Load("network-arr-grab")
	if err != nil {
		log.Fatal(err)
	}
	cl := &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, MaxIdleConnsPerHost: 4}}
	do := func(fe fixtures.FixtureEvent) (int, time.Duration, error) {
		app, method, uri, h, body, err := netcap.FixtureRequest(fe)
		if err != nil {
			return 0, 0, err
		}
		base, ok := tg[app]
		if !ok {
			return 0, 0, fmt.Errorf("no target for %s", app)
		}
		req, _ := http.NewRequest(method, base+uri, strings.NewReader(body))
		for k := range h {
			if !strings.EqualFold(k, "Host") && !strings.EqualFold(k, "Connection") && !strings.EqualFold(k, "Accept-Encoding") {
				req.Header.Set(k, h.Get(k))
			}
		}
		req.Header.Set("X-Fixture-At", fe.At.Format(time.RFC3339))
		t0 := time.Now()
		resp, err := cl.Do(req)
		if err != nil {
			return 0, 0, err
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode, time.Since(t0), nil
	}
	if *bench > 0 {
		fe := sc.Event(*event)
		var ds []time.Duration
		for i := 0; i < *bench+50; i++ {
			_, d, err := do(fe)
			if err != nil {
				log.Fatal(err)
			}
			if i >= 50 { // warm-up
				ds = append(ds, d)
			}
		}
		sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
		p := func(q float64) time.Duration { return ds[int(q*float64(len(ds)-1))] }
		fmt.Printf("event=%s n=%d p50=%v p95=%v p99=%v max=%v\n", *event, len(ds), p(.5), p(.95), p(.99), ds[len(ds)-1])
		return
	}
	for _, fe := range sc.Events {
		st, d, err := do(fe)
		fmt.Printf("%-22s status=%d dur=%v err=%v\n", fe.ID, st, d, err)
	}
}
