// emit replays fixture scenarios through the model-C engine and exports the complete, retroactive spans over
// OTLP/gRPC to Tempo and Jaeger. Flags let the backend checks stage a LATE ROOT (-only=nonroot, then -only=root)
// and a DUPLICATE emission (run the same thing twice). Not part of go test.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	corrc "github.com/danielriddell21/tracearr/prototypes/corr-c"
	"github.com/danielriddell21/tracearr/prototypes/fixtures"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
)

type filter struct {
	only  string
	next  corrc.Emitter
	delta time.Duration // shift every timestamp (control run: "same shape, but ending now")
}

func (f filter) Emit(r corrc.SpanRecord) {
	isRoot := !r.ParentID.IsValid()
	if (f.only == "root" && !isRoot) || (f.only == "nonroot" && isRoot) {
		return
	}
	if f.delta != 0 {
		r.Start, r.End = r.Start.Add(f.delta), r.End.Add(f.delta)
		for i := range r.Events {
			r.Events[i].Time = r.Events[i].Time.Add(f.delta)
		}
	}
	f.next.Emit(r)
}

func main() {
	scn := flag.String("scenarios", "arr-movie-happy,arr-series-season-pack,arr-upgrade,arr-multi-day,github-pr-to-deploy", "comma list")
	ns := flag.String("ns", "tracearr-proto", "ID namespace (change it to get fresh trace ids)")
	only := flag.String("only", "", "'' | root | nonroot")
	state := flag.String("state", "/tmp/corrc-state", "dir for the on-disk state (one file per scenario)")
	age := flag.Duration("age", 0, "with -shift-to-now: scenario ends this long ago")
	toNow := flag.Bool("shift-to-now", false, "control: shift each scenario so its last event is 'now'")
	flag.Parse()
	ctx := context.Background()
	var exps []corrc.Exporter
	for _, ep := range []string{"localhost:4317", "localhost:14317"} {
		e, err := otlptracegrpc.New(ctx, otlptracegrpc.WithEndpoint(ep), otlptracegrpc.WithInsecure())
		if err != nil {
			panic(err)
		}
		exps = append(exps, e)
	}
	os.MkdirAll(*state, 0o755)
	for _, name := range strings.Split(*scn, ",") {
		sc, err := fixtures.Load(name)
		if err != nil {
			panic(err)
		}
		em := corrc.NewExportEmitter("proto-corr-c", exps...)
		path := filepath.Join(*state, name+"-"+*ns+".json")
		st, err := corrc.OpenFileStore(path)
		if err != nil {
			panic(err)
		}
		var delta time.Duration
		if *toNow {
			delta = time.Since(sc.Events[len(sc.Events)-1].At) - *age
		}
		eng := corrc.NewEngine(*ns, append(corrc.ArrRules(), corrc.GitHubRules()...), st, filter{*only, em, delta})
		for _, fe := range sc.Events {
			if fe.Kind == fixtures.KindControl {
				st2, _ := corrc.OpenFileStore(path) // real restart: new engine on the on-disk state
				eng = corrc.NewEngine(*ns, append(corrc.ArrRules(), corrc.GitHubRules()...), st2, filter{*only, em, delta})
				continue
			}
			evs, err := corrc.Adapt(fe)
			if err != nil {
				panic(err)
			}
			for _, ev := range evs {
				if err := eng.Process(ev); err != nil {
					panic(err)
				}
			}
		}
		for _, r := range em.Errs {
			fmt.Println("export error:", r)
		}
		fmt.Printf("%s: emissions=%d\n", name, eng.Stats.Emissions)
	}
	for _, e := range exps {
		_ = e.Shutdown(ctx)
	}
}
