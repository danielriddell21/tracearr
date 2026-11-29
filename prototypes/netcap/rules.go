package netcap

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime"
	"mime/multipart"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/danielriddell21/tracearr/prototypes/fixtures"
)

// Rule is one match rule. Match is declarative (method, path regex, required
// query params); Extract turns a matched exchange into zero or more events.
// Extract only reads allow-listed fields, so raw URLs/headers/bodies never
// reach an Event.
type Rule struct {
	Name    string
	Method  string            // "" = any
	Path    *regexp.Regexp    // matched against URL.Path
	Query   map[string]string // param -> regexp the value must match (case-insensitive)
	Status  func(int) bool    // nil = 2xx
	Extract func(x *Exchange, st *State) []fixtures.Event
}

func (r *Rule) matches(x *Exchange) bool {
	if r.Method != "" && !strings.EqualFold(r.Method, x.Req.Method) {
		return false
	}
	if x.Req.URL == nil || !r.Path.MatchString(x.Req.URL.Path) {
		return false
	}
	q := x.Req.URL.Query()
	for k, re := range r.Query {
		if !regexp.MustCompile("(?i)^(" + re + ")$").MatchString(q.Get(k)) {
			return false
		}
	}
	ok := r.Status
	if ok == nil {
		ok = func(s int) bool { return s >= 200 && s < 300 }
	}
	return ok(x.Resp.Status)
}

// State is the diff/dedup state that turns periodic polls into edge events.
// It is in memory only: after a restart, the first history poll re-emits
// completions unless this is persisted (see RESULTS.md).
type State struct {
	mu        sync.Mutex
	done      map[string]bool // nzo_id -> completion emitted
	progress  map[string]int  // nzo_id -> last emitted percent
	bindings  map[string]bool // seriesId|downloadId emitted
	Unmatched int             // exchanges no rule matched
	Leaks     int             // emitted values caught by the taint check
}

func NewState() *State {
	return &State{done: map[string]bool{}, progress: map[string]int{}, bindings: map[string]bool{}}
}

// Engine runs the rules over exchanges.
type Engine struct {
	Rules []*Rule
	State *State
	// ProgressStep is the minimum percent change that emits a progress event.
	ProgressStep int
}

func NewEngine() *Engine {
	return &Engine{Rules: DefaultRules(), State: NewState(), ProgressStep: 10}
}

// Process returns the events derived from one exchange, after the taint check.
func (e *Engine) Process(x *Exchange) []fixtures.Event {
	e.State.mu.Lock()
	defer e.State.mu.Unlock()
	var out []fixtures.Event
	matched := false
	for _, r := range e.Rules {
		if !r.matches(x) {
			continue
		}
		matched = true
		for _, ev := range r.Extract(x, e.State) {
			if ev.Attrs == nil {
				ev.Attrs = map[string]any{}
			}
			ev.Attrs["net.rule"] = r.Name
			if x.Conn.SrcApp != "" {
				ev.Attrs["client.app"] = x.Conn.SrcApp
			}
			out = append(out, ev)
		}
	}
	if !matched {
		e.State.Unmatched++
	}
	secrets := Secrets(x)
	for i := range out {
		out[i] = taint(out[i], secrets, &e.State.Leaks)
	}
	return out
}

// taint redacts any secret value that slipped into an event. It should never
// fire with the default rules; tests assert Leaks == 0.
func taint(ev fixtures.Event, secrets []string, leaks *int) fixtures.Event {
	b, _ := json.Marshal(ev)
	dirty := false
	for _, s := range secrets {
		if bytes.Contains(b, []byte(s)) {
			b = bytes.ReplaceAll(b, []byte(s), []byte(redacted))
			dirty = true
		}
	}
	if dirty {
		*leaks++
		var clean fixtures.Event
		_ = json.Unmarshal(b, &clean)
		return clean
	}
	return ev
}

// ---------------------------------------------------------------- rules

// sabAPIPath accepts SAB's /api and the /sabnzbd/api form (url_base).
var sabAPIPath = regexp.MustCompile(`(?i)^(/[^/]+)?/api/?$`)

func DefaultRules() []*Rule {
	return []*Rule{
		{
			Name: "sonarr.series.add", Method: "POST", Path: regexp.MustCompile(`(?i)^(/[^/]+)?/api/v3/series/?$`),
			Extract: func(x *Exchange, st *State) []fixtures.Event {
				return arrAdd(x, "sonarr", "series", "tvdbId", "media.tvdb")
			},
		},
		{
			Name: "radarr.movie.add", Method: "POST", Path: regexp.MustCompile(`(?i)^(/[^/]+)?/api/v3/movie/?$`),
			Extract: func(x *Exchange, st *State) []fixtures.Event {
				return arrAdd(x, "radarr", "movie", "tmdbId", "media.tmdb")
			},
		},
		{
			Name: "sabnzbd.grab", Path: sabAPIPath, Query: map[string]string{"mode": "addfile|addurl|addlocalfile"},
			Extract: sabGrab,
		},
		{
			Name: "sabnzbd.queue", Path: sabAPIPath, Query: map[string]string{"mode": "queue"},
			Extract: sabQueue,
		},
		{
			Name: "sabnzbd.history", Path: sabAPIPath, Query: map[string]string{"mode": "history"},
			Extract: sabHistory,
		},
		{
			Name: "nzbget.append", Method: "POST", Path: regexp.MustCompile(`(?i)/jsonrpc/?$`),
			Extract: nzbgetAppend,
		},
		{
			Name: "arr.queue.binding", Method: "GET", Path: regexp.MustCompile(`(?i)^(/[^/]+)?/api/v3/queue/?$`),
			Extract: arrQueueBinding,
		},
	}
}

func dstApp(x *Exchange, def string) string {
	if x.Conn.DstApp != "" {
		return x.Conn.DstApp
	}
	return def
}

func host(x *Exchange) string {
	h := x.Req.Headers.Get("Host")
	if h == "" && x.Req.URL != nil {
		h = x.Req.URL.Host
	}
	if i := strings.LastIndex(h, ":"); i > 0 {
		h = h[:i]
	}
	return h
}

func decodeJSON(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	return d.Decode(v)
}

func num(v any) (int64, bool) {
	switch t := v.(type) {
	case json.Number:
		n, err := t.Int64()
		return n, err == nil
	case float64:
		return int64(t), true
	case string:
		n, err := strconv.ParseInt(t, 10, 64)
		return n, err == nil
	}
	return 0, false
}

// POST /api/v3/series|movie: the request has tvdbId/tmdbId, the RESPONSE has the new id.
func arrAdd(x *Exchange, app, kind, idField, keyName string) []fixtures.Event {
	var req, resp map[string]any
	if decodeJSON(x.Req.Body, &req) != nil {
		return nil
	}
	_ = decodeJSON(x.Resp.Body, &resp) // may be absent (body not captured): degrade
	extID, ok := num(req[idField])
	if !ok {
		return nil
	}
	ev := fixtures.Event{
		Source: dstApp(x, app), Type: app + "." + kind + ".add", Time: x.Start,
		Keys: []fixtures.Key{{Name: keyName, Value: strconv.FormatInt(extID, 10)}},
		Attrs: map[string]any{
			"media." + strings.ToLower(idField[:4]) + "_id": extID,
			"http.request.method":                           x.Req.Method,
			"http.response.status_code":                     int64(x.Resp.Status),
			"server.address":                                host(x),
		},
	}
	if t, ok := req["title"].(string); ok {
		ev.Attrs["media.title"] = t
	}
	if id, ok := num(resp["id"]); ok {
		ev.Keys = append(ev.Keys, fixtures.Key{Name: app + ".series", Value: strconv.FormatInt(id, 10)})
		if kind == "movie" {
			ev.Keys[len(ev.Keys)-1].Name = app + ".movie"
		}
		ev.Attrs[app+"."+kind+"_id"] = id
	} else {
		ev.Attrs["net.missing"] = "response.id"
	}
	if ao, ok := req["addOptions"].(map[string]any); ok {
		for _, k := range []string{"searchForMissingEpisodes", "searchForMovie"} {
			if b, ok := ao[k].(bool); ok {
				ev.Attrs["media.search_requested"] = b
			}
		}
	}
	return []fixtures.Event{ev}
}

// SAB addfile (multipart, release from filename) / addurl (nzbname param).
// nzo_ids come only from the RESPONSE.
func sabGrab(x *Exchange, st *State) []fixtures.Event {
	q := x.Req.URL.Query()
	mode := strings.ToLower(q.Get("mode"))
	// SAB form posts may carry mode/cat in the body instead of the URL.
	release := ""
	switch mode {
	case "addfile":
		release = multipartFilename(x.Req.Headers.Get("Content-Type"), x.Req.Body)
	case "addurl", "addlocalfile":
		release = q.Get("nzbname")
	}
	release = strings.TrimSuffix(release, ".nzb")
	var resp struct {
		Status bool     `json:"status"`
		NzoIDs []string `json:"nzo_ids"`
		Error  string   `json:"error"`
	}
	respErr := json.Unmarshal(x.Resp.Body, &resp)
	ev := fixtures.Event{
		Source: dstApp(x, "sabnzbd"), Type: "sabnzbd.grab", Time: x.Start,
		Attrs: map[string]any{
			"media.protocol":   "usenet",
			"sabnzbd.api.mode": mode,
		},
	}
	if release != "" {
		ev.Attrs["media.release_title"] = release
	}
	if c := q.Get("cat"); c != "" {
		ev.Attrs["media.category"] = c
	}
	switch {
	case respErr != nil:
		ev.Attrs["net.missing"] = "response.nzo_ids" // e.g. output=xml, or body not captured
	case !resp.Status:
		ev.Type = "sabnzbd.grab.rejected"
		ev.Attrs["error.type"] = "sabnzbd.rejected"
	}
	for _, id := range resp.NzoIDs {
		ev.Keys = append(ev.Keys, fixtures.Key{Name: "download.id", Value: id})
	}
	if len(resp.NzoIDs) > 0 {
		ev.Attrs["media.download_client_id"] = resp.NzoIDs[0]
		ev.ID = "sab-grab:" + resp.NzoIDs[0]
	}
	return []fixtures.Event{ev}
}

func multipartFilename(ct string, body []byte) string {
	mt, params, err := mime.ParseMediaType(ct)
	if err != nil || !strings.HasPrefix(mt, "multipart/") {
		return ""
	}
	r := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	for {
		p, err := r.NextPart()
		if err != nil {
			return ""
		}
		if fn := p.FileName(); fn != "" {
			return fn
		}
	}
}

// Queue poll: emit progress only when it moves by ProgressStep; idle polls emit nothing.
func sabQueue(x *Exchange, st *State) []fixtures.Event {
	var resp struct {
		Queue struct {
			Slots []struct {
				NzoID      string `json:"nzo_id"`
				Percentage string `json:"percentage"`
				Status     string `json:"status"`
				Filename   string `json:"filename"`
			} `json:"slots"`
		} `json:"queue"`
	}
	if json.Unmarshal(x.Resp.Body, &resp) != nil {
		return nil
	}
	var out []fixtures.Event
	for _, s := range resp.Queue.Slots {
		pct, _ := strconv.Atoi(s.Percentage)
		last, seen := st.progress[s.NzoID]
		if seen && pct-last < 10 {
			continue
		}
		st.progress[s.NzoID] = pct
		out = append(out, fixtures.Event{
			Source: dstApp(x, "sabnzbd"), Type: "sabnzbd.download.progress", Time: x.Start,
			ID:    fmt.Sprintf("sab-progress:%s:%d", s.NzoID, pct),
			Keys:  []fixtures.Key{{Name: "download.id", Value: s.NzoID}},
			Attrs: map[string]any{"download.percent": int64(pct), "sabnzbd.status": s.Status},
		})
	}
	return out
}

// History poll: emit each terminal slot once. Event time = slot.completed (unix),
// not the time the poll was captured.
func sabHistory(x *Exchange, st *State) []fixtures.Event {
	var resp struct {
		History struct {
			Slots []struct {
				NzoID       string `json:"nzo_id"`
				Status      string `json:"status"`
				Completed   int64  `json:"completed"`
				Name        string `json:"name"`
				FailMessage string `json:"fail_message"`
				Bytes       int64  `json:"bytes"`
				DownloadT   int64  `json:"download_time"`
			} `json:"slots"`
		} `json:"history"`
	}
	if json.Unmarshal(x.Resp.Body, &resp) != nil {
		return nil
	}
	var out []fixtures.Event
	for _, s := range resp.History.Slots {
		if s.Status != "Completed" && s.Status != "Failed" {
			continue // Queued/Extracting/Verifying... still in post-processing
		}
		if st.done[s.NzoID] {
			continue
		}
		st.done[s.NzoID] = true
		t := x.Start
		if s.Completed > 0 {
			t = time.Unix(s.Completed, 0).UTC()
		}
		ev := fixtures.Event{
			Source: dstApp(x, "sabnzbd"), Type: "sabnzbd.download.done", Time: t,
			ID:    "sab-done:" + s.NzoID,
			Keys:  []fixtures.Key{{Name: "download.id", Value: s.NzoID}},
			Attrs: map[string]any{"media.download_client_id": s.NzoID, "download.bytes": s.Bytes, "download.duration_s": s.DownloadT},
		}
		if s.Status == "Failed" {
			ev.Type = "sabnzbd.download.failed"
			ev.Attrs["error.type"] = "download.failed"
			if s.FailMessage != "" {
				ev.Attrs["error.message"] = s.FailMessage
			}
		}
		out = append(out, ev)
	}
	return out
}

// NZBGet JSON-RPC append(NZBFilename, Content, Category, Priority, AddToTop,
// AddPaused, DupeKey, DupeScore, DupeMode, PPParameters[]) - Sonarr passes
// PPParameters [{"Name":"drone","Value":<guid>}] (NzbgetProxy.cs). The NZBID
// is the RESPONSE result.
func nzbgetAppend(x *Exchange, st *State) []fixtures.Event {
	var req struct {
		Method string            `json:"method"`
		Params []json.RawMessage `json:"params"`
	}
	if json.Unmarshal(x.Req.Body, &req) != nil || req.Method != "append" || len(req.Params) < 3 {
		return nil
	}
	var title, cat string
	_ = json.Unmarshal(req.Params[0], &title)
	_ = json.Unmarshal(req.Params[2], &cat)
	ev := fixtures.Event{
		Source: dstApp(x, "nzbget"), Type: "nzbget.grab", Time: x.Start,
		Attrs: map[string]any{"media.protocol": "usenet", "media.release_title": strings.TrimSuffix(title, ".nzb")},
	}
	if cat != "" {
		ev.Attrs["media.category"] = cat
	}
	if len(req.Params) >= 10 {
		var pp []map[string]any
		if json.Unmarshal(req.Params[9], &pp) == nil {
			for _, p := range pp {
				name, _ := p["Name"].(string)
				if strings.EqualFold(name, "drone") {
					v, _ := p["Value"].(string)
					ev.Keys = append(ev.Keys, fixtures.Key{Name: "download.id", Value: v})
					ev.Attrs["media.download_client_id"] = v
					ev.ID = "nzbget-grab:" + v
				}
			}
		}
	}
	var resp struct {
		Result json.Number `json:"result"`
	}
	if decodeJSON(x.Resp.Body, &resp) == nil && resp.Result != "" {
		ev.Attrs["nzbget.nzbid"] = string(resp.Result)
	} else {
		ev.Attrs["net.missing"] = "response.result"
	}
	return []fixtures.Event{ev}
}

// GET /api/v3/queue (Overseerr's sync, Sonarr UI): binds seriesId/movieId to downloadId.
func arrQueueBinding(x *Exchange, st *State) []fixtures.Event {
	var resp struct {
		Records []struct {
			SeriesID   int64  `json:"seriesId"`
			MovieID    int64  `json:"movieId"`
			EpisodeID  int64  `json:"episodeId"`
			DownloadID string `json:"downloadId"`
			Protocol   string `json:"protocol"`
			Indexer    string `json:"indexer"`
		} `json:"records"`
	}
	if json.Unmarshal(x.Resp.Body, &resp) != nil {
		return nil
	}
	app := dstApp(x, "sonarr")
	var out []fixtures.Event
	for _, r := range resp.Records {
		if r.DownloadID == "" {
			continue
		}
		k := fixtures.Key{Name: app + ".series", Value: strconv.FormatInt(r.SeriesID, 10)}
		if r.MovieID != 0 {
			k = fixtures.Key{Name: app + ".movie", Value: strconv.FormatInt(r.MovieID, 10)}
		}
		bk := k.Name + "=" + k.Value + "|" + r.DownloadID
		if st.bindings[bk] {
			continue
		}
		st.bindings[bk] = true
		ev := fixtures.Event{
			Source: app, Type: app + ".queue.binding", Time: x.Start, ID: "bind:" + bk,
			Keys:  []fixtures.Key{k, {Name: "download.id", Value: r.DownloadID}},
			Attrs: map[string]any{"media.protocol": r.Protocol},
		}
		if r.Indexer != "" {
			ev.Attrs["media.indexer"] = r.Indexer
		}
		out = append(out, ev)
	}
	return out
}

// ensure http import is used (Header type in signatures elsewhere)
var _ = http.MethodGet
