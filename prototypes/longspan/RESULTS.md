# RESULTS: longspan (D5 long-span strategy)

- **Decision area:** D5. **Date/env:** 2026-11-29, Go 1.27.1, Linux; Tempo v3.0.0, Jaeger v2 (shared stack) plus a private Tempo (`backend/`, compose project `proto-longspan`, ports 23200/24318) with `ingestion_time_range_slack: 336h`.
- **Approach:** one `Sink` interface fed by a small *arr correlator (a, f only; correlator is prototype-grade, covers Overseerr/Radarr/SAB). Five strategies implemented in `strategy.go` with deterministic IDs (`ids.go`, `ForcedIDGenerator`, needed because the OTel Go API cannot start a span with a chosen span ID).
- **Run:** `go test ./...` (offline: fixtures a, f x 5 strategies, in-memory exporter, fixture-time clock). Backend: `PROTO_BACKENDS=1 go test -run 'TestBackends' -v` (writes `backend/results.json`, `backend/dup_late.json`). Run IDs: `tpa4pr` (matrix), see json. Timestamps shifted: a at now-3h and now-2min; f ending now-1h and f starting now-6d.

## Strategies (config values)

| # | Value | Emission | Physical spans (f) |
|---|---|---|---|
| 1 | `hold-open` | live spans, exported on End (today) | 6 |
| 2 | `anchor` | zero-length root at start; each step emitted on end, parent = root ID; summary child `<root>.complete` with real duration at close | 10 |
| 3 | `upsert` | root emitted at start (`state=in_progress`, zero-length) and again at end with the SAME span ID (`state=final`) | 10 |
| 4 | `linked` | anchor as in 2; each step its own trace with a link to the root; summary links to all segments | 6 traces |
| 5 | `events-only` | one root span exported at close, steps become span events; OTLP log records (with trace/span ID) emitted as they happen | 1 span (+logs) |

## 1. Offline fixtures (a, f)

| Scenario | Pass | Test |
|---|---|---|
| a arr-movie-happy | y, all 5 strategies | `TestFixtures/arr-movie-happy/*` |
| f arr-multi-day | y, all 5 strategies (reassembled to the logical shape in `expected.json`) | `TestFixtures/arr-multi-day/*` |
| f late poll event (`queue.issue`) needs a close grace, else lost (hold-open: AddEvent on ended span is a no-op) | y | `TestCloseGraceNeededForLatePoll` |
b-e, g, h: not attempted (out of scope).

## 2. Backend matrix (final state, clean run `tpa4pr`)

Legend: tree = one connected tree, no orphans; dur = duration the backend reports for the trace (f = 92.8 h real); search = TraceQL/Jaeger v3 search by service/resource attrs.

| Strategy | By ID (Tempo, Jaeger) | Tree | Duration shown | Search, span-time window | Notes |
|---|---|---|---|---|---|
| hold-open | found, both | tree, root duration 92.8 h | correct | see §3 | Nothing exported until a span ends; in flight, ended children arrive with NO root (5 orphans, no root; Tempo shows `<root span not yet received>` style, Jaeger warns). Process crash/restart loses all live spans (not tested, by design). |
| anchor | found | tree | trace 92.8 h but root span itself 0 s; real duration only on the `.complete` summary child | | Root is cheap, visible immediately; most TraceQL `rootDuration` queries are wrong (0). |
| upsert | found | tree | Jaeger lists BOTH root copies (2 roots, final 92.8 h). Tempo showed ONE copy and in the f case it was the `in_progress` one (trace 88.1 h, root 0 s) | | Duplicate span IDs: backend-dependent which copy wins. Unreliable. |
| linked | found (6 traces) | each segment its own tree; root trace has anchor + summary | per-segment durations correct; root-trace 92.8 h | | Links in API; no waterfall across segments. Search returns 6 hits for one workflow. |
| events-only | found | 1 span with events | correct 92.8 h | | Only appears at close (nothing in flight). Logs path emitted but not checked in a log backend (**unverified**). |

Reproducibility caveat: first run had a harness bug (all strategies shared one trace ID, giving false orphan/duplicate counts). Fixed (`Salt` includes strategy); the matrix above is from the rerun.

## 3. Search (the multi-day question)

Window variants: span-time (span window +-1 h), ingest-time (last 30 min), 165 h (Tempo max range is 168 h; `7d` is rejected 400), none.

| Data age | Shared Tempo (default slack) | Private Tempo (slack 336h) | Jaeger |
|---|---|---|---|
| ~2 min old (control) | found (after ~25 s-few min) | found, all windows incl. none | found (windows needed) |
| 3 h old (a) | NOT found after 10+ min | found after minutes (all strategy traces, 8/8) | found immediately |
| 1 h end / 6 d start (f) | NOT found | found after minutes (10/10) for window 165 h; windows used: span-time, 165 h | found immediately |

- Tempo search for old spans only found them after blocks were flushed (minutes, not the 25 s wait used in the run); by-ID is instant. The slack setting is required in Tempo; the default drops/clips old-timestamp data from search. (Exact delay unmeasured; between 2 and ~12 min.)
- Tempo `none` (no window) works only for recent data; Jaeger v3 requires a time range always (400 otherwise).
- Tempo ingestion-time window (last 30 min) never matches old data: the search time range filters on span time, not ingest time.

## 4. Late root and duplicates (`backend_dup_test.go`, 2-day-old timestamps, `backend/dup_late.json`)

| Case | Tempo / Jaeger |
|---|---|
| Child exported before its root | Trace found by ID, 1 orphan span, no root, no root name; Jaeger adds warning "parent span not in the trace". Search by TraceQL for the child name: 0 hits (old data). |
| Root exported later (minutes) | Both backends fix the tree on next read (2 spans, 1 root, 3 h). Late root is safe. |
| Identical span exported twice (same ID) | Tempo returns both copies (5 spans, 3 distinct IDs). Jaeger returned 4 spans, 3 distinct, with warning "duplicate span IDs; skipping clock skew adjustment". Neither fully dedups; waterfalls may show doubles. |
| Same ID, different end | Not conclusive which copy wins: both copies returned by Tempo; in the upsert run Tempo showed the earlier copy only. **Unverified cause** (possibly Tempo combiner dedup across blocks vs within a batch). |

## 5. Vendor limits (from vendor docs/search, not tested)

| Vendor | Old-timestamp limit | Source / confidence |
|---|---|---|
| Datadog | APM docs: spans accepted up to 18 h in the past and 2 h in the future; logs older than 18 h dropped at intake. So days-old emission is dropped, only strategies 1 (hold-open, emitted at end with old start) fail too since start is old. | docs.datadoghq.com/tracing/troubleshooting (via search; rejection response code not documented) |
| Honeycomb | No documented ingest age limit found. Trace view/queries are bounded by the query time range (default 2 h in Recent Traces); spans outside it are missing from the waterfall. | search only, **unverified** |
| SigNoz | No documented backfill cutoff found. Hard ClickHouse range 1900-2262; retention TTL (parts dropped by day partition) can delete old-stamped data; SDK-supplied original timestamps work only via raw OTLP. | community posts, **unverified** |
| Grafana Cloud Traces | Docs do not state an age limit; ingestion limits are per-tenant, spans over limits discarded; Tempo itself has `ingestion_time_range_slack`/block time range (we hit this locally). Ask support for tenant limits (`grafanacloud_traces_instance_limits` metric). | docs, partial |
| (also) New Relic / Sumo | spans older than 24 h dropped | search result |

Implication: for SaaS backends a multi-day span will usually have to be emitted at its true start time only if the backend allows >=days; otherwise strategies 4/5 with timestamps of the emission moment (not the source time) are the only safe options. Source-time vs emit-time stamping should itself be configurable.

## 6. Verdict

- **hold-open**: simplest, correct, but invisible until end and root-late; vulnerable to restart and to SaaS age caps measured from start.
- **anchor**: visible immediately, correct tree and late-root safe, no duplicate IDs; cost: root duration is 0 (summary child holds it) and one extra span. Best default, in our view.
- **upsert**: tidy idea, but duplicate-ID behaviour differs by backend (Tempo may show the stale in_progress copy). Not recommended.
- **linked**: robust for very long workflows and SaaS caps (each step recent), but fragments search and trace view.
- **events-only**: fewest spans, good duration, but nothing in flight and loses step spans/waterfall.
- Needs: deterministic IDs (a hook for span ID, not in OTel Go API), and Tempo slack config documented for users.

## 7. Config surface (proposal)

```yaml
traces:
  long_span:
    strategy: anchor          # hold-open | anchor | upsert | linked | events-only
    emit_after: 5m            # emit the anchor/root when a workflow is older than this; 0 = immediately
    timestamps: source        # source | emit  (emit = use arrival time, for age-capped SaaS backends)
    close_grace: 5m           # keep a workflow open this long after close for late events
    segment_over: 24h         # linked: also cut a segment when a step exceeds this
    ids: {salt: ""}           # deterministic IDs, stable across restart
    logs: false               # events-only: also emit OTLP log records with trace context
  overrides:                  # per workflow/source
    - match: {workflow: github.pr}
      strategy: hold-open
```
Per-workflow override matters: short workflows (PR checks) should stay hold-open; only multi-day ones need anchor.

## 8. Open items / unverified
- Delay between ingest and Tempo searchability for old data (not timed).
- Log-record path (strategy 5) not sent to a log backend.
- Restart behaviour not tested here (fixture d out of scope); anchor/upsert/linked survive because IDs are deterministic and state is only the open set.
- Cost sections (binary size, deps) of the scorecard: n/a for this experiment except `BenchmarkReplayF`.
