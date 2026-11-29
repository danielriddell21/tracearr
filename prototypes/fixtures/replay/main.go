// Command replay POSTs a fixture scenario to a running prototype over HTTP.
// It keeps the delivery order (file order) and compresses source-time gaps.
//
//	go run . -scenario arr-movie-happy -target http://localhost:8080
//	go run . -scenario arr-restart-midflow -target http://localhost:8080 \
//	    -on-control 'docker restart proto-foo && sleep 2'
//
// webhook and script events go to target+event.path with the fixture headers
// and the exact wire body. Other kinds (poll, network) are skipped unless
// -raw-path is set. In that case the whole fixture event JSON is POSTed to
// target+raw-path. control events run -on-control (sh -c), or pause for
// Enter when -on-control is "prompt".
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/danielriddell21/tracearr/prototypes/fixtures"
)

// Options configures a replay run.
type Options struct {
	Target         string
	Speed          float64       // source seconds per wall second; <=0 disables waiting
	MaxGap         time.Duration // cap on any single wait
	RawPath        string
	OnControl      string
	FixtureHeaders bool // add X-Fixture-Event-Id / X-Fixture-At
	DryRun         bool
	Client         *http.Client
	Log            *log.Logger
}

func main() {
	var o Options
	name := flag.String("scenario", "", "scenario name under fixtures/scenarios (e.g. arr-movie-happy)")
	flag.StringVar(&o.Target, "target", "http://localhost:8080", "base URL of the prototype receiver")
	flag.Float64Var(&o.Speed, "speed", 3600, "time compression: source seconds per wall second (0 = no waiting)")
	flag.DurationVar(&o.MaxGap, "max-gap", 2*time.Second, "cap on any single inter-event wait")
	flag.StringVar(&o.RawPath, "raw-path", "", "if set, POST poll/network events (whole fixture JSON) to target+raw-path")
	flag.StringVar(&o.OnControl, "on-control", "", `shell command run on control events ("prompt" = wait for Enter)`)
	flag.BoolVar(&o.FixtureHeaders, "fixture-headers", true, "add X-Fixture-Event-Id and X-Fixture-At (source time) headers")
	flag.BoolVar(&o.DryRun, "dry-run", false, "print what would be sent")
	flag.Parse()
	if *name == "" {
		names, _ := fixtures.Names()
		fmt.Fprintf(os.Stderr, "-scenario required; one of: %s\n", strings.Join(names, ", "))
		os.Exit(2)
	}
	sc, err := fixtures.Load(*name)
	if err != nil {
		log.Fatal(err)
	}
	o.Log = log.New(os.Stderr, "replay ", log.Lmicroseconds)
	if err := Run(context.Background(), sc, o); err != nil {
		log.Fatal(err)
	}
}

// Run replays sc according to o. A non-2xx response is logged, not fatal:
// the prototype may legitimately reject an event (for example a bad signature).
func Run(ctx context.Context, sc *fixtures.Scenario, o Options) error {
	if o.Client == nil {
		o.Client = &http.Client{Timeout: 10 * time.Second}
	}
	if o.Log == nil {
		o.Log = log.New(io.Discard, "", 0)
	}
	var prev time.Time
	for i, e := range sc.Events {
		if i > 0 && o.Speed > 0 {
			gap := e.At.Sub(prev) // negative for out-of-order deliveries -> no wait
			if gap > 0 {
				wait := time.Duration(float64(gap) / o.Speed)
				if o.MaxGap > 0 && wait > o.MaxGap {
					wait = o.MaxGap
				}
				select {
				case <-time.After(wait):
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		}
		if e.At.After(prev) {
			prev = e.At
		}
		switch e.Kind {
		case fixtures.KindControl:
			o.Log.Printf("#%d %s control %s", i, e.ID, e.Body)
			if o.DryRun || o.OnControl == "" {
				continue
			}
			if o.OnControl == "prompt" {
				fmt.Fprintf(os.Stderr, "control event %s: press Enter to continue ", e.ID)
				_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
				continue
			}
			cmd := exec.CommandContext(ctx, "sh", "-c", o.OnControl)
			cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("on-control: %w", err)
			}
		case fixtures.KindWebhook, fixtures.KindScript:
			body, err := e.WireBody()
			if err != nil {
				return fmt.Errorf("%s: %w", e.ID, err)
			}
			if err := send(ctx, o, e, o.Target+e.Path, body, e.Headers); err != nil {
				return err
			}
		default:
			if o.RawPath == "" {
				o.Log.Printf("#%d %s skip kind=%s (no -raw-path)", i, e.ID, e.Kind)
				continue
			}
			raw, _ := json.Marshal(e)
			if err := send(ctx, o, e, o.Target+o.RawPath, raw, map[string]string{"Content-Type": "application/json"}); err != nil {
				return err
			}
		}
	}
	return nil
}

func send(ctx context.Context, o Options, e fixtures.FixtureEvent, url string, body []byte, hdr map[string]string) error {
	if o.DryRun {
		o.Log.Printf("DRY %s POST %s (%d bytes)", e.ID, url, len(body))
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	if o.FixtureHeaders {
		req.Header.Set("X-Fixture-Event-Id", e.ID)
		req.Header.Set("X-Fixture-At", e.At.Format(time.RFC3339Nano))
	}
	resp, err := o.Client.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", e.ID, err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	o.Log.Printf("%s POST %s -> %d", e.ID, url, resp.StatusCode)
	return nil
}
