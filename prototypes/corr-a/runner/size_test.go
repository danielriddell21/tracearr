package runner

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/danielriddell21/tracearr/prototypes/corr-a/engine"
)

// Reports persisted state size (single shared state file, all scenarios) and heap.
func TestStateSize(t *testing.T) {
	f := filepath.Join(t.TempDir(), "all.gob")
	for _, n := range scenarios {
		sc, _ := load(t, n)
		if _, err := Run(sc, def(t), f, func() engine.Sink { return nop{} }, Opts{}); err != nil {
			t.Fatal(err)
		}
	}
	fi, _ := os.Stat(f)
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	t.Logf("state file after all fixtures: %d bytes; heap in use %d KiB", fi.Size(), m.HeapInuse/1024)
}
