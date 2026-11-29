package netcap

import (
	"sort"
	"time"

	"github.com/danielriddell21/tracearr/prototypes/fixtures"
)

// LogicalSpan is a minimal span shape used to check fixture h's join
// invariants. This prototype is the CAPTURE half (events in the contract
// format); Join is a deliberately tiny key-join stand-in for the real
// correlator (D4), not a proposal for it.
type LogicalSpan struct {
	Trace      string // root span's role key
	Name       string
	Parent     *LogicalSpan
	Start, End time.Time
	Attrs      map[string]any
	Events     []fixtures.Event
}

// Join builds traces from capture events using ONLY keys:
//
//	series-add (media.tvdb + sonarr.series) --sonarr.series--> queue.binding --download.id--> grab / progress / done
//
// Titles are never compared. A grab whose download.id is never bound to a
// series becomes its own root. Failure modes: no Overseerr/UI queue poll ->
// no binding -> grab is orphaned; the binding arrives minutes after the grab,
// so a streaming correlator must re-parent late (here we join after the fact).
func Join(evs []fixtures.Event) []*LogicalSpan {
	sorted := append([]fixtures.Event(nil), evs...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Time.Before(sorted[j].Time) })
	roots := map[string]*LogicalSpan{} // "sonarr.series=27" -> root
	bind := map[string]string{}        // download.id -> root key
	var out []*LogicalSpan
	for _, e := range sorted {
		switch e.Type {
		case "sonarr.series.add", "radarr.movie.add":
			for _, k := range e.Keys {
				if k.Name == "sonarr.series" || k.Name == "radarr.movie" {
					s := &LogicalSpan{Name: e.Type, Start: e.Time, End: e.Time, Attrs: e.Attrs}
					s.Trace = k.Name + "=" + k.Value
					roots[s.Trace] = s
					out = append(out, s)
				}
			}
		case "sonarr.queue.binding", "radarr.queue.binding":
			var rk, dl string
			for _, k := range e.Keys {
				if k.Name == "download.id" {
					dl = k.Value
				} else {
					rk = k.Name + "=" + k.Value
				}
			}
			if _, ok := roots[rk]; ok && dl != "" {
				bind[dl] = rk
			}
		}
	}
	grabs := map[string]*LogicalSpan{}
	dls := map[string]*LogicalSpan{}
	for _, e := range sorted {
		dl := e.Key("download.id")
		if dl == "" {
			continue
		}
		root := roots[bind[dl]]
		switch e.Type {
		case "sabnzbd.grab", "nzbget.grab":
			s := &LogicalSpan{Start: e.Time, End: e.Time, Attrs: e.Attrs, Parent: root}
			if root != nil {
				s.Trace = root.Trace
				app, _ := e.Attrs["client.app"].(string)
				if app == "" {
					app = "arr"
				}
				s.Name = app + ".grab"
			} else {
				s.Trace = "download.id=" + dl
				mode, _ := e.Attrs["sabnzbd.api.mode"].(string)
				s.Name = e.Source + "." + mode
				if mode == "" {
					s.Name = e.Type
				}
			}
			grabs[dl] = s
			out = append(out, s)
		case "sabnzbd.download.progress", "sabnzbd.download.done", "sabnzbd.download.failed":
			d := dls[dl]
			if d == nil {
				g := grabs[dl]
				d = &LogicalSpan{Name: "download.transfer", Parent: root, Attrs: map[string]any{"media.download_client_id": dl}}
				if g != nil {
					d.Start, d.Trace = g.Start, g.Trace
					if root == nil {
						d.Parent = g
					}
				} else {
					d.Start = e.Time
					d.Trace = "download.id=" + dl
				}
				dls[dl] = d
				out = append(out, d)
			}
			if e.Type == "sabnzbd.download.progress" {
				d.Events = append(d.Events, e)
			} else {
				d.End = e.Time
				if e.Type == "sabnzbd.download.failed" {
					d.Attrs["error.type"] = "download.failed"
				}
			}
		}
	}
	return out
}
