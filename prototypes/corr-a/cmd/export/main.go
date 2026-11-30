// Replays fixtures into Tempo + Jaeger over OTLP/HTTP. Usage: go run ./cmd/export [-mode sdk|raw] a b c f ...
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"

	"github.com/danielriddell21/tracearr/prototypes/corr-a/engine"
	"github.com/danielriddell21/tracearr/prototypes/corr-a/export"
	"github.com/danielriddell21/tracearr/prototypes/corr-a/runner"
	"github.com/danielriddell21/tracearr/prototypes/fixtures"
)

var names = map[string]string{"a": "arr-movie-happy", "b": "arr-series-season-pack", "c": "arr-upgrade", "d": "arr-restart-midflow",
	"e": "arr-out-of-order-dup", "f": "arr-multi-day", "g": "github-pr-to-deploy"}

type printSink struct {
	engine.Sink
	letter string
	seen   map[string]bool
}

func (p printSink) Emit(r engine.SpanRec) error {
	if !p.seen[r.TraceID] {
		p.seen[r.TraceID] = true
		fmt.Printf("%s trace %s\n", p.letter, r.TraceID)
	}
	return p.Sink.Emit(r)
}

func main() {
	mode := flag.String("mode", "sdk", "sdk|raw")
	flag.Parse()
	def, err := engine.LoadDef(runner.Workflows(".")...)
	if err != nil {
		panic(err)
	}
	dir, _ := os.MkdirTemp("", "corr-a")
	for _, l := range flag.Args() {
		sc, err := fixtures.Load(names[l])
		if err != nil {
			panic(err)
		}
		var shutdown []func()
		seen := map[string]bool{}
		mk := func() engine.Sink {
			if *mode == "raw" {
				r1 := &export.Raw{Service: "proto-corr-a", URL: "http://localhost:4318/v1/traces"}
				r2 := &export.Raw{Service: "proto-corr-a", URL: "http://localhost:14318/v1/traces"}
				shutdown = append(shutdown, func() { fmt.Println("raw send", r1.Send(), r2.Send()) })
				return printSink{multi{r1, r2}, l, seen}
			}
			var exps []interface{ Shutdown(context.Context) error }
			_ = exps
			t, _ := otlptracehttp.New(context.Background(), otlptracehttp.WithEndpointURL("http://localhost:4318/v1/traces"))
			j, _ := otlptracehttp.New(context.Background(), otlptracehttp.WithEndpointURL("http://localhost:14318/v1/traces"))
			s := export.NewSDK("proto-corr-a", false, t, j)
			shutdown = append(shutdown, func() { fmt.Println("sdk shutdown", s.Shutdown(context.Background())) })
			return printSink{s, l, seen}
		}
		if _, err := runner.Run(sc, def, filepath.Join(dir, l+".gob"), mk, runner.Opts{}); err != nil {
			panic(err)
		}
		for _, f := range shutdown {
			f()
		}
	}
}

type multi []engine.Sink

func (m multi) Emit(r engine.SpanRec) error {
	for _, s := range m {
		s.Emit(r)
	}
	return nil
}
