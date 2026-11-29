// Package longspan is a throwaway prototype for decision D5 (long-lived span
// handling). It has two layers:
//
//   - correlate.go: a deliberately MINIMAL *arr movie correlator (Overseerr,
//     Radarr, SABnzbd script, Radarr queue poll). It only understands movie
//     flows (fixtures a and f) and turns fixture events into logical span
//     operations (Open / Event / Close). It is not the subject of this
//     prototype; it exists so the strategies have real input.
//   - strategy*.go: five emission strategies that turn the same logical ops
//     into physical OTel spans in different ways. That is the subject.
package longspan

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	fx "github.com/danielriddell21/tracearr/prototypes/fixtures"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

type OpKind int

const (
	OpOpen OpKind = iota
	OpEvent
	OpClose
)

// Op is one logical span operation. Role is unique within a workflow; the
// root role is always "request".
type Op struct {
	Kind     OpKind
	Workflow string // workflow key, e.g. movie:696506:req:105
	Role     string
	Name     string // span name (Open) or event name (Event)
	SpanKind trace.SpanKind
	Parent   string // parent role (Open), "" for root
	At       time.Time
	Attrs    []attribute.KeyValue
	Status   codes.Code
	ErrType  string
}

const RootRole = "request"

// Sink receives logical ops in order.
type Sink interface {
	Handle(op Op)
	Flush() // end of stream: emit anything pending
}

type spanState struct {
	role, name string
	start      time.Time
	open       bool
}

type workflow struct {
	key      string
	tmdb     int
	grabs    int
	imdb     string // learned from Radarr, added to the root at close
	spans    map[string]*spanState
	dlByID   map[string]int       // download id -> grab/download number
	dlDoneAt map[string]time.Time // download id -> post_processed at
}

type pendingClose struct {
	op      Op
	flushAt time.Time
}

// Correlator turns fixture events into Ops. CloseGrace delays ERROR closes by
// event time so that a late diagnostic (e.g. the Radarr queue poll in fixture
// f, 67 s after SAB reported the failure) can still attach as a span event
// before the span is ended/emitted. OK closes are not delayed.
type Correlator struct {
	Sink       Sink
	CloseGrace time.Duration
	byTMDB     map[int]*workflow
	byDL       map[string]*workflow
	pending    []pendingClose
}

func NewCorrelator(s Sink, grace time.Duration) *Correlator {
	return &Correlator{Sink: s, CloseGrace: grace, byTMDB: map[int]*workflow{}, byDL: map[string]*workflow{}}
}

func (c *Correlator) emit(op Op) { c.Sink.Handle(op) }

// advance flushes pending closes whose grace expired at event time `now`.
func (c *Correlator) advance(now time.Time, force bool) {
	keep := c.pending[:0]
	var due []pendingClose
	for _, p := range c.pending {
		if force || !now.Before(p.flushAt) {
			due = append(due, p)
		} else {
			keep = append(keep, p)
		}
	}
	c.pending = keep
	sort.SliceStable(due, func(i, j int) bool { return due[i].op.At.Before(due[j].op.At) })
	for _, p := range due {
		c.emit(p.op)
	}
}

func (c *Correlator) closeSpan(w *workflow, role string, at time.Time, st codes.Code, errType string, attrs ...attribute.KeyValue) {
	s := w.spans[role]
	if s == nil || !s.open {
		return
	}
	s.open = false
	op := Op{Kind: OpClose, Workflow: w.key, Role: role, At: at, Status: st, ErrType: errType, Attrs: attrs}
	if st == codes.Error && c.CloseGrace > 0 {
		c.pending = append(c.pending, pendingClose{op: op, flushAt: at.Add(c.CloseGrace)})
		return
	}
	c.emit(op)
}

func (c *Correlator) open(w *workflow, role, name string, kind trace.SpanKind, parent string, at time.Time, attrs ...attribute.KeyValue) {
	w.spans[role] = &spanState{role: role, name: name, start: at, open: true}
	c.emit(Op{Kind: OpOpen, Workflow: w.key, Role: role, Name: name, SpanKind: kind, Parent: parent, At: at, Attrs: attrs})
}

// isOpenOrGraced: span still accepts events (open, or closed but its close is
// still pending in the grace buffer).
func (c *Correlator) acceptsEvents(w *workflow, role string) bool {
	if s := w.spans[role]; s != nil && s.open {
		return true
	}
	for _, p := range c.pending {
		if p.op.Workflow == w.key && p.op.Role == role {
			return true
		}
	}
	return false
}

func (c *Correlator) Done() { c.advance(time.Time{}, true); c.Sink.Flush() }

// Feed processes one fixture event, using ev.At as event time.
func (c *Correlator) Feed(ev fx.FixtureEvent) error {
	c.advance(ev.At, false)
	var b map[string]any
	if err := json.Unmarshal(ev.Body, &b); err != nil {
		return fmt.Errorf("%s: %w", ev.ID, err)
	}
	switch {
	case ev.Source == "overseerr":
		return c.overseerr(ev, b)
	case ev.Source == "radarr" && ev.Kind == fx.KindWebhook:
		return c.radarr(ev, b)
	case ev.Source == "radarr" && ev.Kind == fx.KindPoll:
		return c.radarrPoll(ev, b)
	case ev.Source == "sabnzbd":
		return c.sab(ev, b)
	case ev.Kind == fx.KindControl:
		return nil
	}
	return fmt.Errorf("%s: unsupported source %s/%s (prototype only handles movie flows)", ev.ID, ev.Source, ev.Kind)
}

func str(m map[string]any, path ...string) string {
	var cur any = m
	for _, p := range path {
		mm, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur = mm[p]
	}
	switch v := cur.(type) {
	case string:
		return v
	case float64:
		return strconv.FormatInt(int64(v), 10)
	case bool:
		return strconv.FormatBool(v)
	}
	return ""
}

func num(m map[string]any, path ...string) int64 {
	n, _ := strconv.ParseInt(str(m, path...), 10, 64)
	return n
}

func (c *Correlator) overseerr(ev fx.FixtureEvent, b map[string]any) error {
	tmdb := int(num(b, "media", "tmdbId"))
	nt := str(b, "notification_type")
	w := c.byTMDB[tmdb]
	switch nt {
	case "MEDIA_PENDING", "MEDIA_AUTO_APPROVED":
		if w != nil {
			return nil
		}
		w = &workflow{key: fmt.Sprintf("movie:%d:req:%s", tmdb, str(b, "request", "request_id")), tmdb: tmdb,
			spans: map[string]*spanState{}, dlByID: map[string]int{}, dlDoneAt: map[string]time.Time{}}
		c.byTMDB[tmdb] = w
		c.open(w, RootRole, "media.request", trace.SpanKindServer, "", ev.At,
			attribute.String("media.type", str(b, "media", "media_type")),
			attribute.Int("media.tmdb_id", tmdb),
			attribute.String("media.title", str(b, "subject")),
			attribute.Int("media.attempt", 1),
			attribute.String("media.request_id", str(b, "request", "request_id")),
			attribute.String("media.requested_by", str(b, "request", "requestedBy_username")),
			attribute.String("media.source", "overseerr"))
		if nt == "MEDIA_AUTO_APPROVED" {
			c.emit(Op{Kind: OpEvent, Workflow: w.key, Role: RootRole, Name: "request.approved", At: ev.At})
		}
	case "MEDIA_APPROVED":
		if w != nil {
			c.emit(Op{Kind: OpEvent, Workflow: w.key, Role: RootRole, Name: "request.approved", At: ev.At})
		}
	case "MEDIA_AVAILABLE":
		if w != nil {
			c.advance(time.Time{}, true) // children close before the root
			c.closeSpan(w, RootRole, ev.At, codes.Ok, "", attribute.String("media.imdb_id", w.imdb))
			delete(c.byTMDB, tmdb)
		}
	}
	return nil
}

func protocolFor(clientType string) string {
	switch strings.ToLower(clientType) {
	case "sabnzbd", "nzbget":
		return "usenet"
	case "qbittorrent", "transmission", "deluge", "rtorrent":
		return "torrent"
	}
	return "unknown"
}

func (c *Correlator) radarr(ev fx.FixtureEvent, b map[string]any) error {
	tmdb := int(num(b, "movie", "tmdbId"))
	w := c.byTMDB[tmdb]
	if w == nil {
		return nil // orphan flows are out of scope for this prototype
	}
	dl := str(b, "downloadId")
	if im := str(b, "remoteMovie", "imdbId"); im != "" {
		w.imdb = im
	}
	switch str(b, "eventType") {
	case "Grab":
		w.grabs++
		n := w.grabs
		w.dlByID[dl] = n
		c.byDL[dl] = w
		c.open(w, fmt.Sprintf("grab-%d", n), "radarr.grab", trace.SpanKindClient, RootRole, ev.At,
			attribute.String("media.indexer", str(b, "release", "indexer")),
			attribute.String("media.release_title", str(b, "release", "releaseTitle")),
			attribute.String("media.release_group", str(b, "release", "releaseGroup")),
			attribute.String("media.quality", str(b, "release", "quality")),
			attribute.Int64("media.size_bytes", num(b, "release", "size")),
			attribute.Int64("media.custom_format_score", num(b, "customFormatInfo", "customFormatScore")),
			attribute.String("media.download_client", str(b, "downloadClient")),
			attribute.String("media.download_client_id", dl),
			attribute.String("media.protocol", protocolFor(str(b, "downloadClientType"))),
			attribute.Int("media.attempt", 1))
	case "Download":
		n, ok := w.dlByID[dl]
		if !ok {
			return nil
		}
		start, ok := w.dlDoneAt[dl]
		if !ok {
			start = w.spans[fmt.Sprintf("grab-%d", n)].start
		}
		role := fmt.Sprintf("import-%d", n)
		c.open(w, role, "radarr.import", trace.SpanKindInternal, RootRole, start,
			attribute.String("media.import_path", str(b, "movieFile", "path")),
			attribute.Int64("media.file_size_bytes", num(b, "movieFile", "size")),
			attribute.String("media.codec", str(b, "movieFile", "mediaInfo", "videoCodec")))
		c.closeSpan(w, role, ev.At, codes.Ok, "")
		c.closeSpan(w, fmt.Sprintf("grab-%d", n), ev.At, codes.Ok, "")
	}
	return nil
}

func (c *Correlator) radarrPoll(ev fx.FixtureEvent, b map[string]any) error {
	recs, _ := b["records"].([]any)
	for _, r := range recs {
		rec, _ := r.(map[string]any)
		dl := str(rec, "downloadId")
		w := c.byDL[dl]
		if w == nil {
			continue
		}
		st := str(rec, "status")
		if st != "failed" && str(rec, "trackedDownloadStatus") == "ok" {
			continue
		}
		role := fmt.Sprintf("grab-%d", w.dlByID[dl])
		if !c.acceptsEvents(w, role) {
			continue // would need to go on the root; out of scope
		}
		c.emit(Op{Kind: OpEvent, Workflow: w.key, Role: role, Name: "queue.issue", At: ev.At, Attrs: []attribute.KeyValue{
			attribute.String("queue.status", st),
			attribute.String("queue.tracked_state", str(rec, "trackedDownloadState")),
			attribute.String("queue.error_message", str(rec, "errorMessage")),
		}})
	}
	return nil
}

func (c *Correlator) sab(ev fx.FixtureEvent, b map[string]any) error {
	dl := str(b, "download_id")
	w := c.byDL[dl]
	if w == nil {
		return nil // download-before-grab is out of scope here (fixture e)
	}
	n := w.dlByID[dl]
	role := fmt.Sprintf("download-%d", n)
	switch str(b, "event") {
	case "queue_added":
		c.open(w, role, "download.transfer", trace.SpanKindClient, RootRole, ev.At,
			attribute.String("media.download_client_id", dl),
			attribute.String("media.category", str(b, "category")))
	case "post_processed":
		bytes := attribute.Int64("download.bytes_downloaded", num(b, "size_bytes"))
		if str(b, "status") == "Completed" {
			w.dlDoneAt[dl] = ev.At
			c.closeSpan(w, role, ev.At, codes.Ok, "", bytes)
		} else {
			c.closeSpan(w, role, ev.At, codes.Error, "download.failed", bytes)
			c.closeSpan(w, fmt.Sprintf("grab-%d", n), ev.At, codes.Error, "download.failed")
		}
	}
	return nil
}
