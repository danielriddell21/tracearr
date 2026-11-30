package bakeoff

import (
	"slices"
	"testing"
	"time"

	fx "github.com/danielriddell21/tracearr/prototypes/fixtures"
)

// D13 authoring probe: a brand-new, non-media pack, in both definition languages, run straight through
// (with a restart after every event on bbolt) and with the terminal event arriving before the shipment is known.
func TestNewPackFromScratch(t *testing.T) {
	files := map[string][]string{"A": {"defs/a/shop.yaml"}, "C": {"defs/c/shop.yaml"}}
	t0 := mustT("2026-06-01T09:00:00Z")
	mkEvs := func(ooo bool) []fx.Event {
		o := fx.Event{Source: "shop", Type: "shop.order.created", Time: t0, ID: "1", Keys: []fx.Key{k("order.id", "O1")}, Attrs: map[string]any{"order.id": "O1", "order.total": 42.5}}
		p := fx.Event{Source: "shop", Type: "shop.order.paid", Time: t0.Add(time.Minute), ID: "2", Keys: []fx.Key{k("order.id", "O1")}, Attrs: map[string]any{"payment.method": "card"}}
		s := fx.Event{Source: "shop", Type: "shop.shipment.created", Time: t0.Add(time.Hour), ID: "3", Keys: []fx.Key{k("order.id", "O1"), k("shipment.id", "S1")}, Attrs: map[string]any{"carrier": "dhl"}}
		d := fx.Event{Source: "shop", Type: "shop.shipment.delivered", Time: t0.Add(48 * time.Hour), ID: "4", Keys: []fx.Key{k("shipment.id", "S1")}}
		if ooo {
			return []fx.Event{o, p, d, s} // delivered arrives before the shipment (and its id) is known
		}
		return []fx.Event{o, p, s, d}
	}
	for _, m := range models {
		for _, ooo := range []bool{false, true} {
			if ooo && m.name == "C" {
				// C parks only *closed phases* awaiting an alias; a root.close with no alias cannot be parked. Documented, still run.
			}
			st, reopen := boltFactory(true).new(t)
			col := newCol()
			open := func() engine {
				e, err := m.open(st, col, variant{files: files[m.name]})
				if err != nil {
					t.Fatal(err)
				}
				return e
			}
			e := open()
			for _, ev := range mkEvs(ooo) {
				if err := e.Event(ev); err != nil {
					t.Fatal(err)
				}
				var err error
				if st, err = reopen(); err != nil {
					t.Fatal(err)
				}
				e = open()
			}
			_ = e.Advance(t0.Add(72 * time.Hour))
			var names []string
			roots := 0
			for _, sp := range col.Spans() {
				names = append(names, sp.Name)
				if sp.ParentID == "" {
					roots++
				}
			}
			slices.Sort(names)
			t.Logf("RESULT %s new-pack out-of-order=%v restart-every-event: spans=%v roots=%d traces=%d", m.name, ooo, names, roots, len(traces(col.Spans())))
			if !ooo && (len(names) != 3 || roots != 1 || len(traces(col.Spans())) != 1) {
				t.Errorf("%s in-order: %v roots=%d", m.name, names, roots)
			}
		}
	}
}
