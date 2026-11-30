package proto

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/danielriddell21/tracearr/prototypes/fixtures"
)

// TestDump prints the Events for one fixture event: PROTO_DUMP=scenario/eventid.
func TestDump(t *testing.T) {
	arg := os.Getenv("PROTO_DUMP")
	if arg == "" {
		t.Skip("set PROTO_DUMP=<scenario>/<event id>")
	}
	var sn, id string
	for i := range arg {
		if arg[i] == '/' {
			sn, id = arg[:i], arg[i+1:]
		}
	}
	sc, err := fixtures.Load(sn)
	if err != nil {
		t.Fatal(err)
	}
	for _, ec := range engines() {
		set := loadPack(t, ec)
		evs, err := set.Handle(delivery(sc.Event(id)))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range evs {
			e.Raw = nil
			b, _ := json.Marshal(e)
			t.Logf("%s: %s", ec.name, b)
		}
	}
}
