package corrc

// Correlation rules for the *arr and GitHub fixtures, as Go literals. This is
// the "config to express the correlation model": event Type -> ops. Nothing
// here knows about fixture ids.

import "go.opentelemetry.io/otel/trace"

type Rule struct {
	Type          string
	Has, Lacks    []string // key names that must be present / absent
	Via           string   // resolve the workflow through the alias table on this key first
	Workflow      []string // key templates (first fully expandable wins), e.g. "movie:{media.tmdb}"
	StaticAttempt bool     // attempt comes from key cicd.attempt (no stored counter)
	Ops           []Op
}

type Op struct {
	Do            string
	Origin        string
	Attrs         []string
	Event         string
	IfOrigin      []string
	RequireClosed string
	Key           string
	AttemptAttr   string
	OriginAttr    string
	Name          string
	Kind          trace.SpanKind
	LinkAttrs     []string
	As            string
	Role          string
	Items         string
	OnlyIfError   bool
	StartKey      string
	StartFrom     []string
	StartAttr     string
	LinkVia       string
}

var rootAttrs = []string{"media.type", "media.tmdb_id", "media.tvdb_id", "media.title", "media.imdb_id",
	"media.request_id", "media.requested_by", "media.seasons"}

var mediaWF = []string{"movie:{media.tmdb}", "tv:{media.tvdb}"}

var grabAttrs = []string{"media.indexer", "media.release_title", "media.release_group", "media.quality",
	"media.size_bytes", "media.download_client", "media.download_client_id", "media.protocol",
	"media.custom_format_score", "media.episodes"}

func arrGrab(src string) Rule {
	return Rule{Type: src + ".grab", Has: []string{"download.id"}, Workflow: mediaWF, Ops: []Op{
		{Do: "root.open", Origin: src, Attrs: rootAttrs},
		{Do: "alias", Key: "download.id"},
		{Do: "phase.open", Role: "grab", Key: "download.id", Name: "{source}.grab", Kind: trace.SpanKindClient, Attrs: grabAttrs, Items: "media.episode"},
	}}
}

func arrImport(src, key string) Rule {
	return Rule{Type: src + ".import", Has: []string{"download.id"}, Via: "download.id", Workflow: mediaWF, Ops: []Op{
		{Do: "span.instant", Role: "import", Key: key, Name: "{source}.import", Kind: trace.SpanKindInternal,
			Attrs:    []string{"media.import_path", "media.file_size_bytes", "media.codec", "media.season_number", "media.episode_number", "media.is_upgrade", "media.upgrade_reason"},
			StartKey: "download.id", StartFrom: []string{"download.end", "grab.start"}},
		{Do: "phase.item_done", Role: "grab", Key: "download.id", Items: "media.episode"},
		{Do: "root.close", Name: "media.request", Kind: trace.SpanKindServer, IfOrigin: []string{"radarr", "sonarr"},
			RequireClosed: "grab", Key: "download.id", Attrs: []string{"media.upgrade_reason"},
			AttemptAttr: "media.attempt", OriginAttr: "media.source", LinkAttrs: []string{"media.upgrade_reason"}},
	}}
}

func downloader(src string) []Rule {
	dl := []string{"media.download_client_id", "media.category", "download.bytes_downloaded"}
	return []Rule{
		{Type: src + ".download.queued", Has: []string{"download.id"}, Via: "download.id", Ops: []Op{
			{Do: "phase.open", Role: "download", Key: "download.id", Name: "download.transfer", Kind: trace.SpanKindClient, Attrs: dl},
		}},
		{Type: src + ".download.done", Has: []string{"download.id"}, Via: "download.id", Ops: []Op{
			{Do: "phase.close", Role: "download", Key: "download.id", Name: "download.transfer", Kind: trace.SpanKindClient, Attrs: dl},
			{Do: "phase.close", Role: "grab", Key: "download.id", OnlyIfError: true, Name: "{source}.grab", Kind: trace.SpanKindClient},
		}},
	}
}

func ArrRules() []Rule {
	rs := []Rule{
		{Type: "overseerr.request.pending", Workflow: mediaWF, Ops: []Op{{Do: "root.open", Origin: "overseerr", Attrs: rootAttrs}}},
		{Type: "overseerr.request.auto_approved", Workflow: mediaWF, Ops: []Op{{Do: "root.open", Origin: "overseerr", Attrs: rootAttrs}}},
		{Type: "overseerr.request.approved", Workflow: mediaWF, Ops: []Op{
			{Do: "root.open", Origin: "overseerr", Attrs: rootAttrs}, // approved-first: opens if pending was missed
			{Do: "root.event", Event: "request.approved"}}},
		{Type: "overseerr.request.available", Workflow: mediaWF, Ops: []Op{
			{Do: "root.close", Name: "media.request", Kind: trace.SpanKindServer, IfOrigin: []string{"overseerr"},
				Attrs: []string{}, AttemptAttr: "media.attempt", OriginAttr: "media.source"}}},
		arrGrab("radarr"), arrGrab("sonarr"),
		arrImport("radarr", "download.id"), arrImport("sonarr", "download.id,media.episode"),
	}
	rs = append(rs, downloader("sabnzbd")...)
	rs = append(rs, downloader("nzbget")...)
	for _, src := range []string{"radarr", "sonarr"} {
		// callback with ONLY a downloadId: attaches to the grab span by its local key, no alias needed
		rs = append(rs, Rule{Type: src + ".queue.issue", Has: []string{"download.id"}, Ops: []Op{
			{Do: "phase.event", Role: "grab", Key: "download.id", Event: "queue.issue", Attrs: []string{"queue.status", "queue.tracked_state"}}}})
	}
	return rs
}

var ciAttrs = []string{"cicd.pipeline.name", "cicd.pipeline.run.id", "cicd.pipeline.run.url.full", "vcs.ref.head.revision"}

func GitHubRules() []Rule {
	pr := "pr:{vcs.repo}:{vcs.change}"
	return []Rule{
		{Type: "github.pull_request.opened", Workflow: []string{pr}, Ops: []Op{
			{Do: "root.open", Origin: "github", Attrs: []string{"vcs.provider.name", "vcs.repository.url.full", "vcs.change.id", "vcs.change.title",
				"vcs.ref.head.name", "vcs.ref.head.revision", "vcs.ref.base.name"}},
			{Do: "alias", Key: "vcs.sha"}}},
		{Type: "github.pull_request.merged", Workflow: []string{pr}, Ops: []Op{
			{Do: "alias", Key: "vcs.merge_sha", As: "vcs.sha"},
			{Do: "root.close", Name: "pull_request #{vcs.change}", Kind: trace.SpanKindServer, Attrs: []string{"vcs.change.state"}}}},
		{Type: "github.workflow_run.requested", Has: []string{"vcs.change"}, Workflow: []string{pr}, Ops: []Op{
			{Do: "phase.open", Role: "ci", Key: "cicd.check_suite", Name: "{attr:cicd.pipeline.name}", Kind: trace.SpanKindInternal, Attrs: ciAttrs}}},
		{Type: "github.workflow_run.in_progress", Has: []string{"vcs.change"}, Workflow: []string{pr}, Ops: []Op{
			{Do: "phase.event", Role: "ci", Key: "cicd.check_suite", Event: "run.in_progress"}}},
		// check_suite carries only repo + head sha + suite id: the sha alias finds the PR trace
		{Type: "github.check_suite.completed", Via: "vcs.sha", Ops: []Op{
			{Do: "phase.event", Role: "ci", Key: "cicd.check_suite", Event: "check_suite.completed"}}},
		{Type: "github.workflow_run.completed", Has: []string{"vcs.change"}, Workflow: []string{pr}, Ops: []Op{
			{Do: "phase.close", Role: "ci", Key: "cicd.check_suite", Name: "{attr:cicd.pipeline.name}", Kind: trace.SpanKindInternal,
				Attrs: append([]string{"cicd.pipeline.result"}, ciAttrs...)}}},
		// push-triggered deploy run: no PR. Fully stateless root: ids from (repo, run, attempt), start from the payload's created_at.
		{Type: "github.workflow_run.completed", Lacks: []string{"vcs.change"}, StaticAttempt: true, Workflow: []string{"run:{vcs.repo}:{cicd.run}"}, Ops: []Op{
			{Do: "span.complete", Role: "root", Name: "{attr:cicd.pipeline.name}", Kind: trace.SpanKindServer, StartAttr: "_start",
				Attrs: append([]string{"cicd.pipeline.result"}, ciAttrs...), LinkVia: "vcs.sha", LinkAttrs: []string{"vcs.ref.head.revision"}}}},
		{Type: "github.deployment.created", StaticAttempt: true, Workflow: []string{"run:{vcs.repo}:{cicd.run}"}, Ops: []Op{
			{Do: "phase.open", Role: "deployment", Key: "deployment.id", Name: "deploy {attr:deployment.environment.name}", Kind: trace.SpanKindInternal,
				Attrs: []string{"deployment.environment.name", "deployment.id"}}}},
		{Type: "github.deployment_status.in_progress", StaticAttempt: true, Workflow: []string{"run:{vcs.repo}:{cicd.run}"}, Ops: []Op{
			{Do: "phase.event", Role: "deployment", Key: "deployment.id", Event: "deployment_status.in_progress"}}},
		{Type: "github.deployment_status.success", StaticAttempt: true, Workflow: []string{"run:{vcs.repo}:{cicd.run}"}, Ops: []Op{
			{Do: "phase.close", Role: "deployment", Key: "deployment.id", Name: "deploy {attr:deployment.environment.name}", Kind: trace.SpanKindInternal,
				Attrs: []string{"deployment.environment.name", "deployment.id", "deployment.status"}}}},
	}
}
