# Design decisions log

Branch: `exp/otel-sidecar-design`. Research inputs: `docs/design/research/01..07`.

| # | Topic | Decision | Status |
|---|---|---|---|
| D1 | Scope | Generic "any webhook/event app → correlated OTel traces"; *arr becomes one source pack | Decided |
| D2 | Form factors in scope | Standalone sidecar, OTel Collector component, network observer | Decided |
| D3 | Packaging | One shared Go core, two shells: standalone binary + Collector receiver | Decided |
| D4 | Correlation model | Prototype A (declarative state machine per key) vs C (near-stateless, hashed IDs) | Prototyping |
| D5 | Long-lived span handling | Configurable strategy; strategies prototyped against real backends | Prototyping |
| D6 | Source definition model | Prototype 4 styles: YAML+CEL/expr, layered (YAML+expr, Starlark/WASM escape), Starlark, OTTL-style | Prototyping |
| D7 | Network capture | Spike: reverse-proxy tap + eBPF response-body check | Prototyping |
| D8 | Bugs found on main | Note only (see below); no fix now | Decided |
| D9 | Prototype location | `prototypes/<name>/` on this branch, self-contained Go modules | Decided |
| D10 | Prototype evaluation | Shared fixtures (*arr flows incl. season pack, upgrade, restart; one non-media flow), real Tempo/Jaeger check, common scorecard | Decided |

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
