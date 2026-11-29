// Package defstarlark wires the Starlark source packs (defstar) and the
// Starlark correlation models (corr) to the shared fixtures.
package defstarlark

import (
	"fmt"
	"time"

	"github.com/danielriddell21/tracearr/prototypes/def-starlark/defstar"
	"github.com/danielriddell21/tracearr/prototypes/fixtures"
)

// Defs routes a delivery to its source pack.
type Defs struct {
	L     *defstar.Loader
	Packs map[string]*defstar.Pack
}

// SourcePacks is the "config": source instance -> pack file.
var SourcePacks = map[string]string{
	"overseerr": "overseerr", "radarr": "radarr", "sonarr": "sonarr",
	"sabnzbd": "sabnzbd", "nzbget": "nzbget", "github": "github",
}

func NewDefs(dir string, secrets map[string]string) (*Defs, error) {
	d := &Defs{L: &defstar.Loader{Dir: dir, Secrets: secrets}, Packs: map[string]*defstar.Pack{}}
	for src, file := range SourcePacks {
		p, err := d.L.LoadPack(file)
		if err != nil {
			return nil, err
		}
		p.Name = src
		d.Packs[src] = p
	}
	return d, nil
}

// Request converts a fixture delivery into what a receiver would see.
func Request(fe fixtures.FixtureEvent) (defstar.Request, error) {
	body, err := fe.WireBody()
	if err != nil {
		return defstar.Request{}, err
	}
	return defstar.Request{Source: fe.Source, Kind: fe.Kind, Path: fe.Path, Headers: fe.Headers, Body: body, At: fe.At}, nil
}

// Decode = verify + handle. Polls skip verify (they come from our own poller).
func (d *Defs) Decode(fe fixtures.FixtureEvent) ([]fixtures.Event, error) {
	p := d.Packs[fe.Source]
	if p == nil {
		return nil, fmt.Errorf("no pack for source %q", fe.Source)
	}
	r, err := Request(fe)
	if err != nil {
		return nil, err
	}
	if fe.Kind != fixtures.KindPoll {
		if err := p.Verify(d.L, r); err != nil {
			return nil, err
		}
	}
	return p.Handle(d.L, r)
}

var _ = time.Now
