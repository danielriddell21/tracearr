package defstarlark

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/danielriddell21/tracearr/prototypes/def-starlark/defstar"
	"github.com/danielriddell21/tracearr/prototypes/fixtures"
)

// Secrets are the documented fixture credentials (fixtures/README.md).
var Secrets = map[string]string{
	"github":    fixtures.GitHubSecret,
	"overseerr": "overseerr-fixture-token",
	"arr_basic": "tracearr:arr-fixture-pass",
	"script":    "script-fixture-token",
}

var arrScenarios = []string{"arr-movie-happy", "arr-series-season-pack", "arr-upgrade", "arr-restart-midflow", "arr-out-of-order-dup", "arr-multi-day", "github-pr-to-deploy"}

func newDefs(t testing.TB) *Defs {
	d, err := NewDefs("packs", Secrets)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDumpEvents(t *testing.T) {
	if !testing.Verbose() {
		t.Skip()
	}
	d := newDefs(t)
	for _, name := range arrScenarios {
		sc, _ := fixtures.Load(name)
		for _, fe := range sc.Events {
			if fe.Kind == fixtures.KindControl {
				continue
			}
			evs, err := d.Decode(fe)
			if err != nil && !errors.Is(err, defstar.ErrRejected) {
				t.Fatalf("%s/%s: %v", name, fe.ID, err)
			}
			for _, e := range evs {
				e.Raw = nil
				b, _ := json.Marshal(e)
				fmt.Printf("%s/%s %s\n", name, fe.ID, b)
			}
			if len(evs) == 0 {
				fmt.Printf("%s/%s (none) %v\n", name, fe.ID, err)
			}
		}
	}
}
