package netcap

import "github.com/danielriddell21/tracearr/prototypes/fixtures"

type fixturesEvent = fixtures.Event

func sloppy(x *Exchange) []fixtures.Event {
	return []fixtures.Event{{Type: "sloppy", Attrs: map[string]any{"url": x.Req.URL.String()}}}
}
