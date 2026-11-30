# Design decisions log

Branch: `exp/otel-sidecar-design`. Research inputs: `docs/design/research/01..07`.

| # | Topic | Decision | Status |
|---|---|---|---|
| D1 | Scope | Generic "any webhook/event app → correlated OTel traces"; *arr becomes one source pack | Decided |
| D2 | Form factors in scope | Standalone sidecar, OTel Collector component, network observer | Decided |
| D3 | Packaging | One shared Go core, two shells: standalone binary + Collector receiver | Decided |
| D4 | Correlation model | Keep both A (state machine, stored IDs) and C (hashed IDs + explicit store) as parallel tracks for now | Decided (open) |
| D5 | Long-lived span handling | Ship all strategies (`anchor`, `hold-open`, `linked`, `events-only`) selectable via config; `upsert` excluded | Decided |
| D6 | Source definition model | YAML + expressions, with optional Starlark escape hatch in first release; no WASM | Decided |
| D7 | Network capture | Supplementary reverse/forward-proxy tap, HTTP only, alongside webhooks; eBPF not pursued | Decided |
| D8 | Bugs found on main | Note only (see below); no fix now | Decided |
| D9 | Prototype location | `prototypes/<name>/` on this branch, self-contained Go modules | Decided |
| D10 | Prototype evaluation | Shared fixtures (*arr flows incl. season pack, upgrade, restart; one non-media flow), real Tempo/Jaeger check, common scorecard | Decided |

| D11 | Expression engine | Both expr and CEL behind a pluggable engine interface | Decided |
| D12 | State store / HA | Single instance, embedded KV; store behind an interface so a shared backend can be added later (HA = multiple concurrent instances) | Decided |
| D13 | Pack authors | Mixed: maintainers ship curated packs, users make light YAML edits | Decided |
| D14 | Missing payload field | Skip the field, warn, continue; per-field `required` flag drops the event | Decided |
| D15 | Polling | In scope: outbound fetch, credentials, persisted cursors | Decided |
| D16 | Trace-shape rules home | Join keys, links and span names live in source definitions | Decided |
| D17 | Collector receiver | Design core to be Collector-friendly; no spike yet | Decided |
| D18 | Timestamps | Source time; document Tempo `ingestion_time_range_slack` for old-trace search | Decided |
| D19 | Upgrade semantics | Neutral "new attempt" label until import confirms upgrade | Decided |
| D20 | Key collisions | Pack author defines execution-unique keys per source | Decided |
| D22 | Name | Working name **breadcrumb** (replaces tracearr). Not final: breadcrumb.dev, Docker `breadcrumb` and npm taken; free variants breadcrumbhq / usebreadcrumb / breadcrumbio. Note clash with Sentry "breadcrumbs" concept. Naming exploration (13 rounds) removed from repo; see git history | Working |
| D21 | Pack support scope | Project ships and supports preconfigured *arr-stack packs only; the engine stays generic so users write and maintain their own packs for anything else (community, not first-party) | Decided |

Evidence: `docs/design/prototype-comparison.md`, `prototypes/*/RESULTS.md`.

Rule: anything needing a decision whose pros/cons are unverified gets a prototype first.

## Known bugs on main (D8: noted, not fixed)

From `research/01-codebase-audit.md` and `05-correlation-semantics.md`; found by reading, not reproduced.

1. Restart splits traces: root re-emitted after restart lands in a new trace (`internal/correlate/engine.go`, `internal/spans/builder.go`); `restart_test.go` masks it.
2. `DownloadStartedAt` persisted but never read → zero-length download span after restart.
3. Season packs: each subsequent episode grab closes the previous grab as an error.
4. Sonarr/Radarr send no HMAC signature; the check is effectively absent → routes unauthenticated (apps offer Basic auth only).
5. Bolt dedup bucket grows unbounded.
6. In-flight grab gauge never decrements.
7. Upgrade links point at an all-zero span ID.
8. Prowlarr title-substring match ambiguous for short titles.
9. Prowlarr poller cursor starts at boot (downtime events lost), skips equal timestamps; no pagination/persisted state.
10. Dead config keys: `prowlarr_buffer`, `sampling.strategy`, `logs.format`, `logs.otlp`, `metrics.export_interval`.
11. Webhook events stamped with arrival time, not source time.
12. `go.mod` says go 1.27.1, README badge says 1.26.
13. NZBGet script sends `NZBID`, but Sonarr/Radarr's downloadId for NZBGet is a different value → downloads never join (found while building fixtures).
14. Radarr Grab payload has no `isUpgrade` field; code reads it.
15. Webhook `mediaInfo` has width/height, not `resolution`.
16. Tempo search ignores spans with multi-day-old timestamps unless start/end passed; even then 6-day-old not found (fetch by ID works).
