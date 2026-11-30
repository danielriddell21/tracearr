package runner

import (
	"path/filepath"
	"testing"

	"github.com/danielriddell21/tracearr/prototypes/corr-a/engine"
	"github.com/danielriddell21/tracearr/prototypes/fixtures"
)

type nop struct{}

func (nop) Emit(engine.SpanRec) error { return nil }

// BenchmarkSeasonPack: ingest->span-ready per delivery, WITH a gob state save per event (persistence on).
func BenchmarkSeasonPack(b *testing.B) {
	sc, _ := fixtures.Load("arr-series-season-pack")
	d, _ := engine.LoadDef(Workflows("..")...)
	dir := b.TempDir()
	for i := 0; i < b.N; i++ {
		Run(sc, d, filepath.Join(dir, "s.gob"), func() engine.Sink { return nop{} }, Opts{})
	}
	b.ReportMetric(float64(b.Elapsed().Microseconds())/float64(b.N)/float64(len(sc.Events)), "us/event")
}

func BenchmarkSeasonPackNoPersist(b *testing.B) {
	sc, _ := fixtures.Load("arr-series-season-pack")
	d, _ := engine.LoadDef(Workflows("..")...)
	for i := 0; i < b.N; i++ {
		Run(sc, d, "", func() engine.Sink { return nop{} }, Opts{})
	}
	b.ReportMetric(float64(b.Elapsed().Microseconds())/float64(b.N)/float64(len(sc.Events)), "us/event")
}
