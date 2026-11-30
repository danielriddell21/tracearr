// Package runner replays a fixture scenario through adapter -> engine -> sink,
// restarting the engine for real (Close + Open on the same on-disk state) on
// control events.
package runner

import (
	"errors"
	"path/filepath"

	"github.com/danielriddell21/tracearr/prototypes/corr-a/adapter"
	"github.com/danielriddell21/tracearr/prototypes/corr-a/engine"
	"github.com/danielriddell21/tracearr/prototypes/fixtures"
)

// Workflows are the definition files, relative to the module root.
func Workflows(root string) []string {
	return []string{filepath.Join(root, "workflows/arr.yaml"), filepath.Join(root, "workflows/github.yaml")}
}

type Outcome struct {
	Results  map[string]engine.Result // fixture event id -> result (last of its adapted events)
	Adapted  map[string]int           // fixture event id -> number of normalised events
	Restarts int
	Stats    map[string]int
	StateDir string
}

// NewSink builds a fresh sink per engine instance (a restarted process has a new exporter).
type NewSink func() engine.Sink

// Opts: RestartEvery restarts the engine after EVERY delivery (stress); AfterEach observes the live engine.
type Opts struct {
	RestartEvery bool
	AfterEach    func(id string, e *engine.Engine)
}

func Run(sc *fixtures.Scenario, def *engine.Def, stateFile string, newSink NewSink, opts Opts) (*Outcome, error) {
	o := &Outcome{Results: map[string]engine.Result{}, Adapted: map[string]int{}}
	eng, err := engine.Open(def, stateFile, newSink())
	if err != nil {
		return nil, err
	}
	for _, fe := range sc.Events {
		evs, err := adapter.Adapt(fe)
		if errors.Is(err, adapter.ErrControl) {
			if err := eng.Close(); err != nil {
				return nil, err
			}
			if eng, err = engine.Open(def, stateFile, newSink()); err != nil {
				return nil, err
			}
			o.Restarts++
			continue
		}
		if err != nil {
			return nil, err
		}
		o.Adapted[fe.ID] = len(evs)
		for _, ev := range evs {
			r, err := eng.Process(ev)
			if err != nil {
				return nil, err
			}
			o.Results[fe.ID] = r
		}
		if opts.AfterEach != nil {
			opts.AfterEach(fe.ID, eng)
		}
		if opts.RestartEvery {
			if err := eng.Close(); err != nil {
				return nil, err
			}
			if eng, err = engine.Open(def, stateFile, newSink()); err != nil {
				return nil, err
			}
			o.Restarts++
		}
	}
	// End of scenario: advance the event-time clock far enough to flush settle windows
	// (a real shell does this with a wall-clock ticker). Not enough to hit idle timeout.
	if err := eng.Advance(sc.Events[len(sc.Events)-1].At.Add(time1h)); err != nil {
		return nil, err
	}
	o.Stats = eng.Stats()
	return o, eng.Close()
}
