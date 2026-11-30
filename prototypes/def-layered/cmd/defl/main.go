// defl: debugging CLI. `defl <scenario> [packsdir...]` prints the normalised events per delivery.
package main

import (
	"encoding/json"
	"fmt"
	"os"

	dl "github.com/danielriddell21/tracearr/prototypes/def-layered"
	fx "github.com/danielriddell21/tracearr/prototypes/fixtures"
)

func main() {
	sc, err := fx.Load(os.Args[1])
	if err != nil {
		panic(err)
	}
	dirs := os.Args[2:]
	if len(dirs) == 0 {
		dirs = []string{"packs"}
	}
	e, err := dl.Load(map[string]string{"OVERSEERR_TOKEN": "overseerr-fixture-token", "ARR_USER": "tracearr", "ARR_PASS": "arr-fixture-pass",
		"SCRIPT_TOKEN": "script-fixture-token", "GITHUB_WEBHOOK_SECRET": fx.GitHubSecret}, dirs...)
	if err != nil {
		panic(err)
	}
	e.Trace = func(f string, a ...any) { fmt.Fprintf(os.Stderr, "# "+f+"\n", a...) }
	for _, fe := range sc.Events {
		if fe.Kind == "control" || fe.Kind == "network" {
			continue
		}
		b, _ := fe.WireBody()
		r, err := e.Process(&dl.Delivery{Kind: fe.Kind, Path: fe.Path, Headers: fe.Headers, Body: b, At: fe.At})
		if err != nil {
			fmt.Printf("%s: ERROR %v\n", fe.ID, err)
			continue
		}
		for _, ev := range r.Events {
			ev.Raw = nil
			j, _ := json.Marshal(ev)
			fmt.Printf("%s: %s\n", fe.ID, j)
		}
	}
}
