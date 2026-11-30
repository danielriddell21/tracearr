package corrc

import (
	"os"
	"testing"
)

// Prints the deterministic trace ids per scenario (for the backend queries). Run: go test -run TestPrintIDs -v -args -ns=corrc-run1
func TestPrintIDs(t *testing.T) {
	ns := os.Getenv("CORRC_NS")
	if ns == "" {
		ns = "corrc-run1"
	}
	for _, s := range scenarios {
		sc := load(t, s.Name)
		col, _ := runNS(t, sc, ns)
		seen := map[string]bool{}
		for _, r := range col.Spans() {
			if !seen[r.TraceID.String()] {
				seen[r.TraceID.String()] = true
				t.Logf("%s %s %s root-start=%s", s.L, s.Name, r.TraceID, r.Start.Format("2006-01-02T15:04Z"))
			}
		}
	}
}
