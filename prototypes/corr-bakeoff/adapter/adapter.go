// Package adapter is a small HAND-CODED source adapter: fixture raw payload ->
// contract.Event. Adapter quality is not what corr-a is judged on (that is D6);
// it exists so the correlator can consume the shared fixtures.
package adapter

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/danielriddell21/tracearr/prototypes/fixtures"
	contract "github.com/danielriddell21/tracearr/prototypes/fixtures"
)

// Credentials used to authenticate fixture deliveries (documented fake values).
var (
	GitHubSecret  = fixtures.GitHubSecret
	OverseerrAuth = "Bearer overseerr-fixture-token"
	ScriptAuth    = "Bearer script-fixture-token"
	ArrBasicUser  = "tracearr"
	ArrBasicPass  = "arr-fixture-pass"
)

// ErrControl is returned for harness control events.
var ErrControl = fmt.Errorf("control event")

// Adapt turns one fixture delivery into 0..N normalised events.
func Adapt(fe fixtures.FixtureEvent) ([]contract.Event, error) {
	if fe.Kind == fixtures.KindControl {
		return nil, ErrControl
	}
	wire, err := fe.WireBody()
	if err != nil {
		return nil, err
	}
	var body map[string]any
	if err := json.Unmarshal(wire, &body); err != nil {
		return nil, fmt.Errorf("non-JSON body: %w", err)
	}
	switch fe.Source {
	case "overseerr":
		if fe.HeaderCI("Authorization") != OverseerrAuth {
			return nil, fmt.Errorf("overseerr: bad auth")
		}
		return overseerr(fe, body), nil
	case "radarr", "sonarr":
		if fe.Kind == fixtures.KindPoll {
			return arrQueuePoll(fe, body), nil
		}
		if !basicOK(fe.HeaderCI("Authorization")) {
			return nil, fmt.Errorf("%s: bad basic auth", fe.Source)
		}
		return arr(fe, body, wire), nil
	case "sabnzbd", "nzbget":
		if fe.HeaderCI("Authorization") != ScriptAuth {
			return nil, fmt.Errorf("%s: bad auth", fe.Source)
		}
		return script(fe, body, wire), nil
	case "github":
		if err := fixtures.VerifyGitHub(fe, GitHubSecret); err != nil {
			return nil, fmt.Errorf("github signature: %w", err)
		}
		return github(fe, body), nil
	}
	return nil, fmt.Errorf("unsupported source %q kind %q", fe.Source, fe.Kind)
}

func basicOK(h string) bool {
	if !strings.HasPrefix(h, "Basic ") {
		return false
	}
	b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(h, "Basic "))
	return err == nil && string(b) == ArrBasicUser+":"+ArrBasicPass
}

func contentID(src string, wire []byte) string {
	s := sha256.Sum256(wire)
	return src + ":sha256:" + hex.EncodeToString(s[:12])
}

// --- tiny JSON helpers ---

func m(v any, path ...string) any {
	for _, p := range path {
		mm, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = mm[p]
	}
	return v
}
func str(v any, path ...string) string {
	switch x := m(v, path...).(type) {
	case string:
		return x
	case float64:
		return strconv.FormatInt(int64(x), 10)
	case bool:
		return strconv.FormatBool(x)
	}
	return ""
}
func num(v any, path ...string) (int64, bool) {
	switch x := m(v, path...).(type) {
	case float64:
		return int64(x), true
	case string:
		n, err := strconv.ParseInt(x, 10, 64)
		return n, err == nil
	}
	return 0, false
}

type evb struct{ contract.Event }

func newEv(src, typ string, fe fixtures.FixtureEvent, id string) *evb {
	return &evb{contract.Event{Source: src, Type: typ, Time: fe.At, ID: id, Attrs: map[string]any{}}}
}
func (e *evb) key(name, val string) {
	if val != "" && val != "0" {
		e.Keys = append(e.Keys, contract.Key{Name: name, Value: val})
	}
}
func (e *evb) attr(name string, v any) {
	switch x := v.(type) {
	case string:
		if x == "" {
			return
		}
	case nil:
		return
	}
	e.Attrs[name] = v
}

// --- Overseerr ---

func overseerr(fe fixtures.FixtureEvent, b map[string]any) []contract.Event {
	nt := str(b, "notification_type")
	typ := map[string]string{
		"MEDIA_PENDING": "overseerr.media.pending", "MEDIA_APPROVED": "overseerr.media.approved",
		"MEDIA_AUTO_APPROVED": "overseerr.media.auto_approved", "MEDIA_AVAILABLE": "overseerr.media.available",
		"MEDIA_DECLINED": "overseerr.media.declined", "MEDIA_FAILED": "overseerr.media.failed",
	}[nt]
	if typ == "" {
		return nil // TEST_NOTIFICATION etc.
	}
	reqID := str(b, "request", "request_id")
	e := newEv("overseerr", typ, fe, "overseerr:"+nt+":"+reqID)
	mt := str(b, "media", "media_type")
	e.key("request.id", reqID)
	e.key("media.tmdb", str(b, "media", "tmdbId"))
	e.key("media.tvdb", str(b, "media", "tvdbId"))
	e.attr("media.type", mt)
	e.attr("media.title", str(b, "subject"))
	if n, ok := num(b, "media", "tmdbId"); ok && n != 0 {
		e.attr("media.tmdb_id", n)
	}
	if n, ok := num(b, "media", "tvdbId"); ok && n != 0 {
		e.attr("media.tvdb_id", n)
	}
	e.attr("media.request_id", reqID)
	e.attr("media.requested_by", str(b, "request", "requestedBy_username"))
	e.attr("media.source", "overseerr")
	if ex, ok := b["extra"].([]any); ok {
		for _, x := range ex {
			if str(x, "name") == "Requested Seasons" {
				e.attr("media.seasons", str(x, "value"))
			}
		}
	}
	return []contract.Event{e.Event}
}

// --- Radarr / Sonarr webhooks ---

func protocol(clientType string) string {
	switch strings.ToLower(clientType) {
	case "sabnzbd", "nzbget", "nzbvortex", "pneumatic", "usenetblackhole":
		return "usenet"
	case "qbittorrent", "transmission", "deluge", "rtorrent", "utorrent", "aria2", "flood", "torrentblackhole":
		return "torrent"
	}
	return ""
}

func arr(fe fixtures.FixtureEvent, b map[string]any, wire []byte) []contract.Event {
	src := fe.Source
	et := str(b, "eventType")
	var typ string
	switch et {
	case "Grab":
		typ = src + ".grab"
	case "Download":
		typ = src + ".download"
	default:
		return nil // Test, Health, Rename, ... dropped
	}
	e := newEv(src, typ, fe, contentID(src, wire))
	media := "movie"
	if src == "sonarr" {
		media = "series"
	}
	mtype := map[string]string{"movie": "movie", "series": "tv"}[media]
	e.attr("media.type", mtype)
	e.attr("media.title", str(b, media, "title"))
	e.attr("media.source", src)
	e.key("media.tmdb", str(b, media, "tmdbId"))
	e.key("media.tvdb", str(b, media, "tvdbId"))
	e.key("media.imdb", str(b, media, "imdbId"))
	if n, ok := num(b, media, "tmdbId"); ok && n != 0 {
		e.attr("media.tmdb_id", n)
	}
	if n, ok := num(b, media, "tvdbId"); ok && n != 0 {
		e.attr("media.tvdb_id", n)
	}
	e.attr("media.imdb_id", str(b, media, "imdbId"))
	dl := str(b, "downloadId")
	e.key("download.id", dl)
	e.attr("media.download_client", str(b, "downloadClient"))
	e.attr("media.download_client_id", dl)
	e.attr("media.protocol", protocol(str(b, "downloadClientType")))
	var eps []string
	if list, ok := b["episodes"].([]any); ok {
		for _, x := range list {
			s, _ := num(x, "seasonNumber")
			n, _ := num(x, "episodeNumber")
			code := fmt.Sprintf("S%02dE%02d", s, n)
			eps = append(eps, code)
			e.key("media.episode", code)
		}
		if len(list) == 1 {
			s, _ := num(list[0], "seasonNumber")
			n, _ := num(list[0], "episodeNumber")
			e.attr("media.season_number", s)
			e.attr("media.episode_number", n)
		}
	}
	if len(eps) > 0 {
		e.attr("media.episodes", eps)
	}
	rt := str(b, "release", "releaseTitle")
	e.attr("media.release_title", rt)
	e.attr("media.indexer", str(b, "release", "indexer"))
	if typ == src+".grab" {
		e.attr("media.quality", str(b, "release", "quality"))
		if n, ok := num(b, "release", "size"); ok {
			e.attr("media.size_bytes", n)
		}
		rg := str(b, "release", "releaseGroup")
		if rg == "" && strings.Contains(rt, "-") {
			rg = rt[strings.LastIndex(rt, "-")+1:]
		}
		e.attr("media.release_group", rg)
		if n, ok := num(b, "customFormatInfo", "customFormatScore"); ok {
			e.attr("media.custom_format_score", n)
		}
	} else {
		file := media + "File"
		if media == "series" {
			file = "episodeFile"
		}
		e.attr("media.import_path", str(b, file, "path"))
		if n, ok := num(b, file, "size"); ok {
			e.attr("media.file_size_bytes", n)
		}
		e.attr("media.codec", str(b, file, "mediaInfo", "videoCodec"))
		w, _ := num(b, file, "mediaInfo", "width")
		h, _ := num(b, file, "mediaInfo", "height")
		if w > 0 {
			e.attr("media.resolution", fmt.Sprintf("%dx%d", w, h)) // D8#15: width/height, not resolution
		}
		if up, ok := m(b, "isUpgrade").(bool); ok {
			e.attr("media.is_upgrade", up)
		}
		e.attr("media.import_quality", str(b, file, "quality"))
	}
	return []contract.Event{e.Event}
}

func arrQueuePoll(fe fixtures.FixtureEvent, b map[string]any) []contract.Event {
	var out []contract.Event
	recs, _ := b["records"].([]any)
	for _, r := range recs {
		st := str(r, "status")
		ts := str(r, "trackedDownloadState")
		if st != "failed" && st != "warning" && str(r, "trackedDownloadStatus") != "warning" {
			continue
		}
		dl := str(r, "downloadId")
		e := newEv(fe.Source, fe.Source+".queue.issue", fe, fe.Source+":queue:"+str(r, "id")+":"+st+":"+ts)
		e.key("download.id", dl)
		e.attr("queue.status", st)
		e.attr("queue.tracked_state", ts)
		e.attr("queue.message", str(r, "errorMessage"))
		out = append(out, e.Event)
	}
	return out
}

// --- SABnzbd / NZBGet helper scripts ---

func script(fe fixtures.FixtureEvent, b map[string]any, wire []byte) []contract.Event {
	src := fe.Source
	var typ string
	switch str(b, "event") {
	case "queue_added":
		typ = src + ".download.queued"
	case "post_processed":
		typ = src + ".download.done"
	default:
		return nil
	}
	e := newEv(src, typ, fe, contentID(src, wire))
	dl := str(b, "download_id")
	e.key("download.id", dl)
	e.attr("media.download_client_id", dl)
	e.attr("media.category", str(b, "category"))
	e.attr("nzbget.nzbid", str(b, "nzbget_nzbid"))
	if typ == src+".download.done" {
		if n, ok := num(b, "size_bytes"); ok {
			e.attr("download.bytes_downloaded", n)
		}
		s := strings.ToUpper(str(b, "status"))
		st := "completed"
		if strings.HasPrefix(s, "FAIL") || strings.HasPrefix(s, "FAILURE") || strings.Contains(s, "DELETED") {
			st = "failed"
		}
		e.attr("download.status", st)
	}
	return []contract.Event{e.Event}
}

// --- GitHub ---

func github(fe fixtures.FixtureEvent, b map[string]any) []contract.Event {
	ev := fe.HeaderCI("X-GitHub-Event")
	if ev == "ping" || ev == "" {
		return nil
	}
	typ := "github." + ev + "." + str(b, "action")
	e := newEv("github", typ, fe, "github:"+fe.HeaderCI("X-GitHub-Delivery"))
	repo := str(b, "repository", "full_name")
	e.key("vcs.repo", repo)
	e.attr("vcs.repository.url.full", str(b, "repository", "html_url"))
	e.attr("vcs.provider.name", "github")
	prs := func(list any) {
		if l, ok := list.([]any); ok {
			for _, p := range l {
				e.key("vcs.change", repo+"#"+str(p, "number"))
			}
		}
	}
	switch ev {
	case "pull_request":
		pr := m(b, "pull_request")
		e.key("vcs.change", repo+"#"+str(b, "number"))
		e.key("vcs.sha", strings.ToLower(str(pr, "head", "sha")))
		merged, _ := m(pr, "merged").(bool)
		state := str(pr, "state")
		if merged {
			state = "merged"
			e.key("vcs.sha", strings.ToLower(str(pr, "merge_commit_sha")))
		}
		e.attr("vcs.change.id", str(b, "number"))
		e.attr("vcs.change.state", state)
		e.attr("vcs.change.title", str(pr, "title"))
		e.attr("vcs.ref.head.name", str(pr, "head", "ref"))
		e.attr("vcs.ref.head.revision", str(pr, "head", "sha"))
		e.attr("vcs.ref.base.name", str(pr, "base", "ref"))
	case "workflow_run":
		wr := m(b, "workflow_run")
		e.key("cicd.run", str(wr, "id"))
		e.key("cicd.check_suite", str(wr, "check_suite_id"))
		e.key("vcs.sha", strings.ToLower(str(wr, "head_sha")))
		prs(m(wr, "pull_requests"))
		e.attr("cicd.pipeline.name", str(wr, "name"))
		e.attr("cicd.pipeline.run.id", str(wr, "id"))
		e.attr("cicd.pipeline.run.url.full", str(wr, "html_url"))
		e.attr("vcs.ref.head.revision", str(wr, "head_sha"))
		e.attr("github.workflow_run.event", str(wr, "event"))
		if c := str(wr, "conclusion"); c != "" {
			e.attr("cicd.pipeline.result", map[string]string{"success": "success", "failure": "failure",
				"cancelled": "cancellation", "timed_out": "timeout", "skipped": "skip"}[c])
		}
	case "check_suite":
		cs := m(b, "check_suite")
		e.key("cicd.check_suite", str(cs, "id"))
		e.key("vcs.sha", strings.ToLower(str(cs, "head_sha")))
		prs(m(cs, "pull_requests"))
		e.attr("github.check_suite.conclusion", str(cs, "conclusion"))
	case "deployment", "deployment_status":
		d := m(b, "deployment")
		e.key("deployment.id", str(d, "id"))
		e.key("cicd.run", str(b, "workflow_run", "id"))
		e.key("vcs.sha", strings.ToLower(str(d, "sha")))
		e.attr("deployment.id", str(d, "id"))
		e.attr("deployment.environment.name", str(d, "environment"))
		e.attr("vcs.ref.head.revision", str(d, "sha"))
		if ev == "deployment_status" {
			st := str(b, "deployment_status", "state")
			e.attr("deployment.status", map[string]string{"success": "succeeded", "failure": "failed",
				"error": "failed", "in_progress": "in_progress", "queued": "queued", "pending": "pending", "inactive": "inactive"}[st])
		}
	}
	return []contract.Event{e.Event}
}

// VerifyHMAC is exported for tests that tamper with bodies.
func VerifyHMAC(body []byte, sig, secret string) bool {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal([]byte(sig), []byte("sha256="+hex.EncodeToString(mac.Sum(nil))))
}
