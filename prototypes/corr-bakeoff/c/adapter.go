package c

// Hand-coded source "definitions": fixture delivery -> []Event (the contract).
// This is deliberately plain Go, not a DSL; the D6 prototypes own that half.
// It does auth checks, strips secrets/PII (never copies headers, emails), and
// derives a dedup ID. Fan-out choice: a season-pack Grab is ONE Event carrying
// N media.episode keys; each Sonarr Download webhook is one Event (one episode).

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/danielriddell21/tracearr/prototypes/fixtures"
)

// Fixture credentials (documented fakes in fixtures/README.md).
const (
	overseerrToken = "Bearer overseerr-fixture-token"
	scriptToken    = "Bearer script-fixture-token"
	arrBasicUser   = "tracearr"
	arrBasicPass   = "arr-fixture-pass"
)

// ErrRejected is returned for deliveries that fail auth.
type ErrRejected struct{ Reason string }

func (e ErrRejected) Error() string { return "rejected: " + e.Reason }

// Adapt converts one fixture delivery into 0..N contract Events.
func Adapt(fe fixtures.FixtureEvent) ([]Event, error) {
	switch fe.Kind {
	case fixtures.KindControl, fixtures.KindNetwork:
		return nil, nil
	}
	wire, err := fe.WireBody()
	if err != nil {
		return nil, err
	}
	contentID := fe.Source + ":" + shortHash(wire)
	var body map[string]any
	if err := json.Unmarshal(wire, &body); err != nil {
		return nil, fmt.Errorf("%s: %w", fe.ID, err)
	}
	switch fe.Source {
	case "overseerr":
		if fe.HeaderCI("Authorization") != overseerrToken {
			return nil, ErrRejected{"overseerr bearer"}
		}
		return adaptOverseerr(fe, body, contentID), nil
	case "radarr", "sonarr":
		if fe.Kind == fixtures.KindPoll {
			return adaptQueuePoll(fe, body), nil
		}
		if !basicOK(fe.HeaderCI("Authorization")) {
			return nil, ErrRejected{"arr basic auth"}
		}
		return adaptArr(fe, body, contentID), nil
	case "sabnzbd", "nzbget":
		if fe.HeaderCI("Authorization") != scriptToken {
			return nil, ErrRejected{"script bearer"}
		}
		return adaptDownloader(fe, body, contentID), nil
	case "github":
		if err := fixtures.VerifyGitHub(fe, fixtures.GitHubSecret); err != nil {
			return nil, ErrRejected{"github signature: " + err.Error()}
		}
		return adaptGitHub(fe, body), nil
	}
	return nil, nil
}

func shortHash(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:12]) }

func basicOK(h string) bool {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(h, "Basic "))
	return err == nil && string(raw) == arrBasicUser+":"+arrBasicPass
}

// --- tiny JSON helpers -------------------------------------------------------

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
func s(v any, path ...string) string {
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
func n(v any, path ...string) (int64, bool) {
	switch x := m(v, path...).(type) {
	case float64:
		return int64(x), true
	case string:
		i, err := strconv.ParseInt(x, 10, 64)
		return i, err == nil
	}
	return 0, false
}
func list(v any, path ...string) []any { l, _ := m(v, path...).([]any); return l }

type evb struct{ e Event }

func newEv(src, typ string, fe fixtures.FixtureEvent, id string) *evb {
	return &evb{Event{Source: src, Type: typ, Time: fe.At, ID: id, Attrs: map[string]any{}}}
}
func (b *evb) key(name, val string) *evb {
	if val != "" && val != "0" {
		b.e.Keys = append(b.e.Keys, Key{name, val})
	}
	return b
}
func (b *evb) attr(k string, v any) *evb {
	switch x := v.(type) {
	case string:
		if x == "" {
			return b
		}
	case nil:
		return b
	}
	b.e.Attrs[k] = v
	return b
}
func (b *evb) num(k string, v int64, ok bool) *evb {
	if ok {
		b.e.Attrs[k] = v
	}
	return b
}

// --- Overseerr ---------------------------------------------------------------

func adaptOverseerr(fe fixtures.FixtureEvent, body map[string]any, id string) []Event {
	var typ string
	switch s(body, "notification_type") {
	case "MEDIA_PENDING":
		typ = "overseerr.request.pending"
	case "MEDIA_APPROVED":
		typ = "overseerr.request.approved"
	case "MEDIA_AUTO_APPROVED":
		typ = "overseerr.request.auto_approved"
	case "MEDIA_AVAILABLE":
		typ = "overseerr.request.available"
	default:
		return nil // TEST_NOTIFICATION, issues, ...
	}
	mt := s(body, "media", "media_type")
	b := newEv(fe.Source, typ, fe, id).
		key("request.id", s(body, "request", "request_id")).
		attr("media.type", mt).
		attr("media.title", s(body, "subject")).
		attr("media.request_id", s(body, "request", "request_id")).
		attr("media.requested_by", s(body, "request", "requestedBy_username")) // username only; email (PII) dropped
	tmdb, okT := n(body, "media", "tmdbId")
	tvdb, okV := n(body, "media", "tvdbId")
	if mt == "tv" {
		b.key("media.tvdb", s(body, "media", "tvdbId")).num("media.tvdb_id", tvdb, okV)
	} else {
		b.key("media.tmdb", s(body, "media", "tmdbId")).num("media.tmdb_id", tmdb, okT)
	}
	for _, x := range list(body, "extra") {
		if s(x, "name") == "Requested Seasons" {
			b.attr("media.seasons", s(x, "value"))
		}
	}
	return []Event{b.e}
}

// --- Radarr / Sonarr webhooks -------------------------------------------------

func protocolOf(clientType string) string {
	switch strings.ToLower(clientType) {
	case "sabnzbd", "nzbget":
		return "usenet"
	case "qbittorrent", "transmission", "deluge", "rtorrent", "utorrent":
		return "torrent"
	}
	return ""
}

func adaptArr(fe fixtures.FixtureEvent, body map[string]any, id string) []Event {
	src := fe.Source
	var typ string
	switch s(body, "eventType") {
	case "Grab":
		typ = src + ".grab"
	case "Download":
		typ = src + ".import"
	default:
		return nil // Test, Rename, Health, ...
	}
	b := newEv(src, typ, fe, id).key("download.id", s(body, "downloadId"))
	if src == "radarr" {
		tmdb, ok := n(body, "movie", "tmdbId")
		b.key("media.tmdb", s(body, "movie", "tmdbId")).key("media.imdb", s(body, "movie", "imdbId")).
			attr("media.type", "movie").num("media.tmdb_id", tmdb, ok).
			attr("media.imdb_id", s(body, "movie", "imdbId")).
			attr("media.title", fmt.Sprintf("%s (%s)", s(body, "movie", "title"), s(body, "movie", "year")))
	} else {
		tvdb, ok := n(body, "series", "tvdbId")
		b.key("media.tvdb", s(body, "series", "tvdbId")).key("media.imdb", s(body, "series", "imdbId")).
			attr("media.type", "tv").num("media.tvdb_id", tvdb, ok).
			attr("media.imdb_id", s(body, "series", "imdbId")).
			attr("media.title", fmt.Sprintf("%s (%s)", s(body, "series", "title"), s(body, "series", "year")))
		var eps []string
		for _, e := range list(body, "episodes") {
			sn, _ := n(e, "seasonNumber")
			en, _ := n(e, "episodeNumber")
			code := fmt.Sprintf("S%02dE%02d", sn, en)
			eps = append(eps, code)
			b.key("media.episode", code)
		}
		if typ == src+".grab" && len(eps) > 0 {
			b.attr("media.episodes", eps)
		}
		if typ == src+".import" && len(list(body, "episodes")) == 1 {
			e := list(body, "episodes")[0]
			sn, _ := n(e, "seasonNumber")
			en, _ := n(e, "episodeNumber")
			b.attr("media.season_number", sn).attr("media.episode_number", en)
		}
	}
	b.attr("media.download_client", s(body, "downloadClient")).
		attr("media.download_client_id", s(body, "downloadId")).
		attr("media.protocol", protocolOf(s(body, "downloadClientType")))
	if typ == src+".grab" {
		sz, ok := n(body, "release", "size")
		cf, okc := n(body, "release", "customFormatScore")
		b.attr("media.indexer", s(body, "release", "indexer")).
			attr("media.release_title", s(body, "release", "releaseTitle")).
			attr("media.release_group", s(body, "release", "releaseGroup")).
			attr("media.quality", s(body, "release", "quality")).
			num("media.size_bytes", sz, ok).num("media.custom_format_score", cf, okc)
	} else {
		file := m(body, "movieFile")
		if file == nil {
			file = m(body, "episodeFile")
		}
		sz, ok := n(file, "size")
		b.attr("media.import_path", s(file, "path")).num("media.file_size_bytes", sz, ok).
			attr("media.codec", s(file, "mediaInfo", "videoCodec"))
		if up, _ := m(body, "isUpgrade").(bool); up {
			b.attr("media.is_upgrade", true).attr("media.upgrade_reason", "quality_upgrade")
		}
	}
	return []Event{b.e}
}

// Radarr/Sonarr /api/v3/queue poll: one Event per record with a problem.
func adaptQueuePoll(fe fixtures.FixtureEvent, body map[string]any) []Event {
	var out []Event
	for _, r := range list(body, "records") {
		st := s(r, "status")
		if st != "failed" && s(r, "trackedDownloadStatus") != "warning" {
			continue
		}
		dl := s(r, "downloadId")
		b := newEv(fe.Source, fe.Source+".queue.issue", fe, fe.Source+":queue:"+dl+":"+st+":"+s(r, "trackedDownloadState")).
			key("download.id", dl).
			attr("queue.status", st).attr("queue.tracked_state", s(r, "trackedDownloadState")).
			attr("queue.error_message", s(r, "errorMessage"))
		out = append(out, b.e)
	}
	return out
}

// --- SABnzbd / NZBGet helper scripts -----------------------------------------

func adaptDownloader(fe fixtures.FixtureEvent, body map[string]any, id string) []Event {
	src := fe.Source
	var typ string
	switch s(body, "event") {
	case "queue_added":
		typ = src + ".download.queued"
	case "post_processed":
		typ = src + ".download.done"
	default:
		return nil
	}
	b := newEv(src, typ, fe, id).key("download.id", s(body, "download_id")).
		attr("media.download_client_id", s(body, "download_id")).
		attr("media.category", s(body, "category")).
		attr("nzbget.nzbid", s(body, "nzbget_nzbid"))
	if typ == src+".download.done" {
		st := s(body, "status")
		sz, ok := n(body, "size_bytes")
		b.attr("download.status", st).num("download.bytes_downloaded", sz, ok)
		if st == "Failed" || strings.HasPrefix(st, "FAILURE") {
			b.attr("error.type", "download.failed")
		}
	}
	return []Event{b.e}
}

// --- GitHub ------------------------------------------------------------------

func adaptGitHub(fe fixtures.FixtureEvent, body map[string]any) []Event {
	ev := fe.HeaderCI("X-GitHub-Event")
	id := "github:" + fe.HeaderCI("X-GitHub-Delivery")
	repo := s(body, "repository", "full_name")
	repoURL := s(body, "repository", "html_url")
	switch ev {
	case "pull_request":
		pr := m(body, "pull_request")
		action := s(body, "action")
		state := "open"
		if action == "closed" {
			action, state = "closed", "closed"
			if merged, _ := m(pr, "merged").(bool); merged {
				action, state = "merged", "merged"
			}
		}
		b := newEv("github", "github.pull_request."+action, fe, id).
			key("vcs.repo", repo).key("vcs.change", s(body, "number")).key("vcs.sha", s(pr, "head", "sha")).
			attr("vcs.provider.name", "github").attr("vcs.repository.url.full", repoURL).
			attr("vcs.change.id", s(body, "number")).attr("vcs.change.title", s(pr, "title")).
			attr("vcs.change.state", state).attr("vcs.ref.head.name", s(pr, "head", "ref")).
			attr("vcs.ref.head.revision", s(pr, "head", "sha")).attr("vcs.ref.base.name", s(pr, "base", "ref")).
			attr("_start", s(pr, "created_at"))
		if state == "merged" {
			b.key("vcs.merge_sha", strings.ToLower(s(pr, "merge_commit_sha")))
		}
		return []Event{b.e}
	case "workflow_run":
		wr := m(body, "workflow_run")
		b := newEv("github", "github.workflow_run."+s(body, "action"), fe, id).
			key("vcs.repo", repo).key("cicd.run", s(wr, "id")).key("cicd.attempt", s(wr, "run_attempt")).
			key("cicd.check_suite", s(wr, "check_suite_id")).key("vcs.sha", strings.ToLower(s(wr, "head_sha"))).
			attr("cicd.pipeline.name", s(wr, "name")).attr("cicd.pipeline.run.id", s(wr, "id")).
			attr("cicd.pipeline.run.url.full", s(wr, "html_url")).
			attr("vcs.ref.head.revision", strings.ToLower(s(wr, "head_sha"))).
			attr("_start", s(wr, "created_at"))
		if prs := list(wr, "pull_requests"); len(prs) > 0 {
			b.key("vcs.change", s(prs[0], "number"))
		}
		if c := s(wr, "conclusion"); c != "" {
			b.attr("cicd.pipeline.result", c)
			if c != "success" && c != "skipped" && c != "neutral" {
				b.attr("error.type", c)
			}
		}
		return []Event{b.e}
	case "check_suite":
		cs := m(body, "check_suite")
		b := newEv("github", "github.check_suite."+s(body, "action"), fe, id).
			key("vcs.repo", repo).key("cicd.check_suite", s(cs, "id")).key("vcs.sha", s(cs, "head_sha")).
			attr("check_suite.conclusion", s(cs, "conclusion"))
		return []Event{b.e}
	case "deployment", "deployment_status":
		d := m(body, "deployment")
		typ := "github.deployment." + s(body, "action")
		b := newEv("github", typ, fe, id)
		if ev == "deployment_status" {
			st := s(body, "deployment_status", "state")
			b.e.Type = "github.deployment_status." + st
			switch st {
			case "success":
				b.attr("deployment.status", "succeeded")
			case "failure", "error":
				b.attr("deployment.status", "failed").attr("error.type", st)
			}
		}
		b.key("vcs.repo", repo).key("deployment.id", s(d, "id")).key("cicd.run", s(body, "workflow_run", "id")).
			key("cicd.attempt", s(body, "workflow_run", "run_attempt")).key("vcs.sha", strings.ToLower(s(d, "sha"))).
			attr("deployment.id", s(d, "id")).attr("deployment.environment.name", s(d, "environment")).
			attr("_start", s(d, "created_at"))
		return []Event{b.e}
	}
	return nil // ping, ...
}

type Event = fixtures.Event
type Key = fixtures.Key
