# 01 — Codebase audit (tracearr @ `0733377`)

Scope: `cmd/`, `internal/*`, `config.example.yaml`, `deploy/`, `scripts/`. Research only; no code changed.
Build and `go test ./...` pass (Go 1.27.1). All line refs are file-local.

---

## 1. Architecture map

### 1.1 Packages

| Package | LOC (non-test) | Role |
|---|---|---|
| `cmd/tracearr` | 179 | Wiring: config → exporter → store → engine → metrics → janitor → pollers → HTTP server (`main.go:37-179`) |
| `internal/config` | 228 | YAML config, `*_env` secret indirection, defaults, validation (`config.go:114-227`) |
| `internal/receiver` | 315 | HTTP mux, per-route auth, body cap, handler → parser → `Engine.Process` (`handlers.go:57-247`, `auth.go`) |
| `internal/source` | 533 | Vendor payload decoders → `correlate.Event` (one file per app) |
| `internal/poller` | 302 | REST pollers: Sonarr/Radarr `/api/v3/queue` (`queue.go`), Prowlarr `/api/v1/history` (`prowlarr.go`) |
| `internal/correlate` | 1,236 | Domain model (`event.go`), state store (`store.go`, `store_bolt.go`), correlation engine (`engine.go`) |
| `internal/spans` | 252 | `OTelBuilder` (engine → OTel SDK adapter, `builder.go`) and the span/attribute schema (`schema.go`) |
| `internal/exporter` | 159 | TracerProvider + OTLP gRPC/HTTP exporter + TLS + headers (`otlp.go`) |
| `internal/metrics` | 212 | Derived OTel metrics served through a Prometheus pull endpoint (`metrics.go`, `observe.go`) |
| `internal/log` | 76 | slog JSON handler that adds `trace_id`/`span_id` (`log.go`) |
| `scripts/` | 2 × Python | NZBGet queue/pp script and SABnzbd notification script → `POST /script/<client>` |
| `deploy/` | — | Compose (tracearr + otelcol-contrib + Tempo), collector config, Tempo config, Grafana dashboard (metrics-only panels) |

### 1.2 Data flow

```
 Overseerr/Jellyseerr ─┐ POST /webhook/overseerr|jellyseerr (Bearer)
 Sonarr/Radarr ────────┤ POST /webhook/sonarr|radarr (optional HMAC)
 NZBGet/SAB scripts ───┤ POST /script/nzbget|sabnzbd (Bearer)
                       ▼
        receiver.Server.Mux  (handlers.go:57-73; 1 MiB cap :72)
                       │  source.ParseX(body) → []correlate.Event
                       ▼
 queue poller ──NoteQueueIssue(dlID,status)──┐
 prowlarr poller ──EmitProwlarrSearch(q,…)───┤
                       ▼                      ▼
              correlate.Engine  (one global mutex, engine.go:57-75)
               │  Store (memory | bolt)     │ Builder interface (engine.go:20-42)
               │  dedup / traces / dl-index │
               │  / closed-recall           ▼
               │                   spans.OTelBuilder (builder.go) → OTel SDK
               │                            → BatchSpanProcessor → OTLP (exporter/otlp.go)
               └ MetricSink (engine.go:47-54) → metrics.Metrics → /metrics (Prometheus)
 janitor (main.go:107-121, every 5 min) → Engine.Sweep(now, max_trace_duration)
```

All work runs synchronously inside the HTTP handler goroutine (or poller goroutine). Each one takes the engine mutex. Bolt writes (with fsync) happen while that lock is held.

### 1.3 Key types and interfaces

| Type | Location | Notes |
|---|---|---|
| `correlate.Event` | `event.go:104-134` | The "vendor-agnostic" input. In practice it is media-shaped: `MediaKey`, `Release`, `RequestID`, `ImportPath`, `Codec`… |
| `Phase` (8 consts) | `event.go:19-31` | Closed enum. The engine dispatches on it (`engine.go:186-205`) |
| `Source` (7 consts) | `event.go:34-45` | Closed enum, also used for behaviour (span name, root-close rule) |
| `MediaKey` | `event.go:50-64` | Correlation primary key `{Type,TMDB,TVDB,Season,Episode}`, plus `SeriesKey()` fallback |
| `Release` / `EpisodeRef` | `event.go:79-100` | Grab/download payload; `DownloadID` is the secondary join key |
| `TraceState` | `store.go:10-53` | Persisted per-trace record with phase-specific slots (`GrabSpanID/HasGrab`, `DownloadSpanID/HasDownload`, `DownloadID`, `SearchStart`, …) |
| `Store` | `store.go:57-97` | `Get`, `GetByDownloadID`, `Put`, `Delete`, `Stale`, `SeenEvent`, `RememberClosed`, `RecallClosed`, `LoadAll`, `Close` |
| `Builder` | `engine.go:20-42` | `OpenRoot`, `OpenChild`, `CloseSpan`, `SyntheticSpan`, `AddSpanEvent`. This is the clean seam between correlation and emission |
| `MetricSink` | `engine.go:47-54` | Six media-specific methods |
| `receiver.Engine` | `handlers.go:16-18` | `Process(ctx, Event)`, fire-and-forget with no result |
| `poller.QueueObserver` / `SearchEmitter` | `queue.go:21-23`, `prowlarr.go:19-21` | Typed side-channels into the engine. They bypass `Process` and dedup |

---

## 2. Per-package: *arr-specific vs generic

Legend: **G** = generic and reusable as-is or nearly so. **S** = *arr-specific. **C** = coupling point that blocks generalisation.

### `cmd/tracearr`
- G: lifecycle and shutdown ordering, signal handling, janitor loop.
- C: hardcoded `ServiceName:"tracearr"`, `Namespace:"media"` (`main.go:61-62`). Dedup TTL 24h and recall TTL 30d are hardcoded (`:80,:86`). The janitor interval is fixed at 5 min (`:111`). Pollers are wired by app name (`:124-138`). There is no source registry.

### `internal/config`
- G: the `*_env` secret policy and fail-closed resolve (`config.go:169-214`), the OTLP/TLS block, and the defaults/validate pattern.
- C: `SourcesConfig` is a fixed struct with seven named apps (`:46-54`). `AppSource` mixes webhook, poller and script concerns (`:57-70`). `resolveSecrets` enumerates apps by hand (`:192-213`). `CorrelationConfig` names Prowlarr and download (`:40-43`).
- Dead config: `correlation.prowlarr_buffer`, `sampling.strategy`, `logs.format`, `logs.otlp.enabled`, `metrics.export_interval` and `sources.overseerr.base_url` are parsed or defaulted but never read. `yaml.Unmarshal` is not strict, so typos are silently ignored.
- `storage.max_trace_duration` is actually an *idle* TTL: `Stale` compares against `UpdatedAt` (`store.go:173-184`). It is not total duration.

### `internal/receiver`
- G: `payloadCap`, `logMiddleware`, `readBody`, `writeError` (`handlers.go:77-108`). `verifyHMACSHA256` and `verifyBearer` use constant-time compares (`auth.go:22-59`).
- C: routes are hardcoded per vendor (`handlers.go:59-64`). The auth scheme is bound to the route rather than configured. There are three near-duplicate handler bodies (`handleOverseerr`, `handleArr`, `handleScript`). The metric `eventType` label is just the first event's phase. The `dedup` result documented in `observe.go` is never emitted, because `Process` returns nothing.
- Risk: Sonarr/Radarr do not natively send `X-Webhook-Signature` (they support Basic auth on the webhook connection). With `webhook_secret_env` unset, `verifyHMACSHA256` returns nil (`auth.go:23-25`), so those routes are effectively unauthenticated. Overseerr and the scripts are also unauthenticated when their secret is unset.

### `internal/source`
- G: the pattern "decode → zero-or-many Events, ignore Test events" and the `atoi` helper. The script payload (`download.go:17-25`) is already a small generic envelope `{event, download_id, name, status, size_bytes, ts}`.
- S: everything else. Payload structs, `eventType` → `Phase` mapping, title formatting (`radarr.go:55-58`), and `arrProtocol` (`sonarr.go:225-234`).
- C: every parser constructs `MediaKey`/`Release` directly. EventIDs are built ad hoc (`radarr.go:82,99,108`; `sonarr.go:144,188,219`; `overseerr.go:78`; `download.go:55`).
- **OccurredAt is `time.Now()` at receipt** for Overseerr, Sonarr and Radarr (`overseerr.go:70`, `sonarr.go:77`, `radarr.go:53`). Only the scripts carry a source timestamp (`download.go:36-41`).
- `download.go:48` hardcodes `Protocol:"usenet"`.
- `sonarr.go:115` comment ("Radarr reuses this code") is stale, because Radarr has its own parser.

### `internal/poller`
- G: the poll loop shape (ticker, ctx cancel, cursor or diff-suppression, typed emitter interface).
- S: the API paths and response structs. `stalledStatuses` (`queue.go:116-118`).
- C: the emitter interfaces are bespoke engine methods rather than `Event`s, so poll-sourced signals skip dedup, metrics and the generic dispatch.
- Risks:
  - The Prowlarr cursor is anchored at process start (`prowlarr.go:59`), so searches made during downtime are lost.
  - Only 100 records are fetched per tick (`:96`), so bursts beyond that are lost.
  - The cursor is in-memory only.

### `internal/correlate`
- G (conceptually): dedup by `(source,eventID)`, a secondary-index lookup, the look-back buffer for out-of-order children, idle-timeout sweep, recall of closed traces in order to link new attempts, restore-from-disk, and the `Builder` seam.
- S/C: nearly every concrete type. See §3 and §5.

### `internal/spans`
- G: `OTelBuilder` (`builder.go`) is fully generic. It is a span-ID → `trace.Span` map with string span kinds.
- S/C: `schema.go` is all media vocabulary. That covers 7 span names (`:10-18`), about 30 `media.*`, `download.*` and `prowlarr.*` keys (`:21-73`), error reasons (`:77-84`) and upgrade reasons (`:99-103`).
- Unused constants: `AttrMediaIMDBID`, `AttrMediaSeasons`, `AttrMediaIndexerID`, `AttrMediaCategory`, `AttrDownloadDurationMs`, `ErrImportFailed`, `Source*`, `Protocol*`.
- The engine writes the bare strings `queue.status`, `queue.message`, `error.type` and `arr.grab_superseded` outside the schema (`engine.go:346,398,735-741`).

### `internal/exporter`
- G: essentially fully generic. The service name and namespace defaults and `AlwaysSample` (`otlp.go:76`) would need to be configurable. `BatchTimeout` is not exposed in config.

### `internal/metrics`
- S: six domain instruments (`metrics.go:34-97`). `New` ignores its `serviceName/namespace/version` args (`:93-95`). Output is Prometheus pull only, on the webhook port, with no auth.
- G: the nil-receiver no-op pattern.

### `internal/log`
- G: trace-context injection. `service.name` is hardcoded (`log.go:61`). The `logs.format` config is ignored.

### `scripts/`, `deploy/`
- Scripts: S, but they show a good pattern of "tiny shim → generic JSON envelope → bearer POST". Both fail open (exit 0 or 93) so the download client is never blocked.
- deploy: G (collector + Tempo). The dashboard is metrics-only and *arr-specific, with no trace panels or exemplars.

---

## 3. Correlation engine deep-dive

### 3.1 Keys and joins
- **Primary key:** `MediaKey` struct equality (`event.go:50-56`). Equality covers *all* fields, so `{tv, TMDB:5, TVDB:7}` ≠ `{tv, TVDB:7}`.
  - Risk: Overseerr TV payloads carry both ids. Sonarr v3 payloads lack `tmdbId` (v4 has it). If the id sets differ between sources, they never join. Movies are safe only because Overseerr's `tvdbId` is empty for movies.
- **Hierarchical fallback:** `resolveTrace` tries the exact key, then `SeriesKey()` for TV (`engine.go:210-221`). An Overseerr series-level request therefore absorbs episode-level *arr events.
- **Secondary key:** `DownloadID`. The Grab sets `state.DownloadID` (`engine.go:411-413`), and the store indexes it (`store.go:159-161`, bolt `dl_index`). Download-client events and queue polls join only through this key.
  - There is **one** DownloadID per trace and one trace per DownloadID. A Sonarr season-pack grab emits N per-episode events sharing a DownloadID, so the index points at whichever episode's trace was `Put` last.
- **Title join (fuzzy):** Prowlarr history → in-flight trace by normalised substring match in either direction (`engine.go:687-706`). It iterates a Go map, so the result is non-deterministic, and short titles ("It", "Up") match broadly.
- **Dedup:** `SeenEvent(source, eventID)` runs *before* dispatch (`engine.go:179-184`), so an event that later finds no trace still burns its ID. Some EventIDs degrade when `downloadId` is empty: for example a manual import gives `":import"`, which dedups every later manual import of any movie for 24h (`radarr.go:99`).

### 3.2 Trace shape and lifecycle (Phase → action)

| Phase | Handler | Effect |
|---|---|---|
| `request.opened` | `engine.go:223-272` | If no trace exists, it recalls the prior closed trace (attempt+1, Link, `media.upgrade_reason`), opens a SERVER root `media.request` and stores state. A duplicate open is a no-op |
| `request.approved` | `:310-323` | Sets `SearchStart` and adds a root span event. Dropped if no trace |
| `arr.grab` | `:373-438` | Opens an orphan root if there is no trace (`:616-655`). It also emits a synthetic `prowlarr.search` for SearchStart→grab, supersedes any open grab (error), opens a `sonarr.grab`/`radarr.grab` child, records DownloadID and replays any parked download-start |
| `download.start` | `:440-479` | Joins via DownloadID and opens a `download.transfer` child. Unmatched events are parked in `pendingDL` |
| `download.done` | `:481-509` | Closes the transfer, or emits a zero-duration synthetic one if the start was missed. Dropped if unmatched (not parked) |
| `arr.import` | `:511-593` | Defensively closes the download and emits a synthetic `*.import` (start = last `UpdatedAt`). It closes the grab. If the root's Source is Sonarr or Radarr (an orphan), it closes the root too (`:573`) |
| `arr.manual` | `:595-609` | Adds a span event on the grab or root and sets `LastError` |
| `request.closed` | `:325-371` | Closes any open children (as OK) and closes the root with outcome status, then calls `RememberClosed` |
| (poll) queue issue | `:722-744` | Adds a `queue.stalled` event on the grab or root, joined by DownloadID |
| (poll) prowlarr | `:661-682` | Emits a synthetic `prowlarr.search` under the title-matched root, or else an orphan `prowlarr.unmatched` root |

Behaviour is hardcoded per Source: the span name is chosen with `ev.Source == SourceRadarr` (`:402-405`, `:537-540`), and the root-close rule is "Source is Sonarr or Radarr" (`:573`).

### 3.3 State store
- **memory** (`store.go:109-253`): five maps under one mutex. Dedup and closed-recall GC run as an O(n) scan on every `SeenEvent`/`RememberClosed`.
- **bolt** (`store_bolt.go`): four buckets (`traces`, `dl_index`, `dedup`, `closed`; `:15-19`). Reads come from a full in-memory mirror loaded at open (`:71-109`). Each `Put`/`Delete`/`SeenEvent`/`RememberClosed` is a separate `db.Update` (fsync), and errors are silently discarded (`:164-166,:178`).
  - The `dedup` bucket is never garbage-collected; it grows forever.
  - The `closed` bucket is GC'd only when the same key is recalled after expiry.
- Neither store persists `pendingDL`, the `timing` map (metrics) or poller cursors. Those are in-process only (`engine.go:66-74`).

### 3.4 Restart behaviour
- `Engine.Restore` (`engine.go:136-156`) reloads traces and installs a *remote* parent SpanContext built from the persisted `TraceID/RootSpanID`. It clears `HasGrab/HasDownload`, so child spans opened before the crash are lost because they were never `End()`ed. Root closure on a resumed trace emits a `SyntheticSpan` with the original start time.
- **Bug: the resumed root lands in a different trace.** `SyntheticSpan(context.TODO(), …)` (`engine.go:348,575,766`) passes a non-nil context that carries no span. `builder.go:127` only adds `WithNewRoot` when ctx is nil, so the SDK starts a fresh trace with a new TraceID and SpanID. Post-restart children are parented to the *old* TraceID/RootSpanID, whose root is never exported, while the "root" appears in a separate one-span trace.
  - `restart_test.go:170-175` acknowledges this (`_ = originalTraceID`), and its comment wrongly says the OTel builder would preserve the context.
  - The OTel SDK cannot emit a span with a chosen SpanID without a custom `IDGenerator`, so a faithful fix is a structural question. It argues for building OTLP/pdata spans directly; see Q-list.
- **Bug: unused restart field.** `DownloadStartedAt` is persisted "so that a post-restart download.done can synthesise a span with accurate start time" (`store.go:30-33`), but `onDownloadDone` never reads it. It emits a zero-length span at `ev.OccurredAt` (`engine.go:495-499`). The grab start is not persisted at all.
- `memoryStore.LoadAll` does not set `Resumed`. This is harmless because it is always empty on boot.
- Metrics timing is lost across a restart, so request, grab, import and in-flight metrics are silently skipped for resumed traces.

### 3.5 Trace duration and timeouts
- Spans are exported only on `End()`. A root therefore lives in process memory until close, which can be days. This is the reason restore logic exists at all.
- `Sweep` (`engine.go:748-779`) closes traces idle longer than `max_trace_duration` (default 14d). It marks the open grab or download and the root as `tracearr.timeout` and records `OutcomeTimeout`. Sweep emits **no metrics**, so the in-flight gauges drift.
- The timeout is per trace and global. It cannot be set per phase, which means "grabbed but no download for 6h" cannot be detected.

### 3.6 Late and out-of-order handling
- Handled:
  - download.start before grab: parked in `pendingDL` for `download_lookback` (default 60s) and replayed on the matching grab (`:432-437`, `:440-452`). GC happens only when another event is parked, and parked events are lost on restart.
  - import before download.done: the open download is closed defensively.
  - Overseerr close while children are still open: they are closed as OK.
  - Grab with no request: an orphan root is opened.
- Not handled (dropped silently, no metric):
  - download.done before grab.
  - approved before opened.
  - import or manual after the root closed. A grab after close opens a new orphan attempt, but an import after close is dropped.
  - Any event for an unknown key except grab.
- Timestamps: spans use receipt time for all webhook sources, so clock skew and delivery delay are folded into span durations. There is no reordering window and no source-time watermark.
- **Bug: multi-episode grabs misreport.** Each per-episode grab resolves to the same series-level trace via `SeriesKey`. The second grab sees `HasGrab` and closes the first as an error with `arr.grab_superseded` (`engine.go:397-400`). A season pack therefore yields N-1 error grab spans. This was found by inspection; no test covers N>1 episodes against a series-level request.

### 3.7 Upgrades, retries and attempts
- `RememberClosed` stores `{TraceID, Attempt, Outcome, ClosedAt}` per key for 30d. A new root for the same key (`onRequestOpened` or `openOrphanRoot`) increments `media.attempt` and adds a span **Link** to the prior trace. TV falls back to the series key (`store.go:199-220`).
- Upgrade reason:
  - `Release.IsUpgrade` → `quality_upgrade`.
  - prior failed or timeout → `failed_retry`.
  - otherwise `manual` (`engine.go:299-308, 620-634`).
  - The Overseerr path ignores `IsUpgrade` and maps prior available → `quality_upgrade`.
- `linkToPrior` uses a zero SpanID (`engine.go:283-297`). The SDK keeps the link because it has attributes, but the result is an invalid SpanContext on the wire, and some backends drop or reject it.
- Redundant double `RecallClosed` in `onRequestOpened` (`:229` and `:242`).

### 3.8 Metrics correctness issues (by inspection)
- In `onRequestClosed` and `onImported`, `AdjustInFlight("grab",-1)` is guarded by `state.HasGrab`, which was already set to false a few lines earlier (`engine.go:336-339` then `:360`; `:550-553` then `:587`). The grab gauge therefore only ever increases.
- A superseded grab doesn't decrement the gauge. The defensive download close in import and close doesn't decrement the download gauge. Sweep adjusts nothing.
- `CountAttempt` hardcodes `upgrade_reason=""` (Overseerr path) or `"manual"` (orphan path), regardless of the computed reason.

---

## 4. Strengths worth preserving / tech debt and risks

### Strengths
1. **`Builder` seam** (`engine.go:20-42`). The engine never touches SDK span objects, which makes it unit-testable with a recording fake (`fake_builder_test.go`). This is the natural place to plug in a pdata/Collector emitter.
2. **Parse → normalised Event → engine** layering. Parsers are pure functions with table-testable inputs.
3. **Store interface** with memory and bolt backends, a write-through mirror, and dedup, recall and secondary index built in. The concepts generalise well.
4. **Correlation primitives** already exist in miniature: primary key plus hierarchical fallback, a secondary join key learned from an event, a look-back buffer, idle timeout, attempt counting and links to prior traces, restore after restart.
5. **Security posture:** secrets only via env with fail-closed resolution, constant-time compares, body cap before auth, no echo of internal errors.
6. **Fail-open helper scripts**, plus a tiny generic JSON envelope (`download.go:17-25`).
7. Small dependency surface (otel, bbolt, yaml, prom). There is CI with lint and mutation testing (`.gremlins.yaml`, 55% efficacy).
8. Logs carry `trace_id`/`span_id` for log↔trace pivot.

### Tech debt and risks (ranked)
1. **Resumed root emitted into a new trace** (§3.4). This is the restart story's core promise, and it is broken in production while the test masks it.
2. **Span model depends on in-process live spans.** Long-lived roots, lost children on crash, and synthetic re-emission is lossy. This is fundamental to the SDK-tracer approach.
3. **Closed enums drive behaviour:** `Phase` switch, `Source` checks, fixed `TraceState` slots (one grab, one download, one DownloadID).
4. **Join fragility:** full-struct `MediaKey` equality across sources with differing id sets. Single-valued DownloadID index (§3.1). Title substring join.
5. **Multi-episode superseded-grab errors** (§3.6). **Gauge leaks** (§3.8).
6. **Receipt-time timestamps.** There is no source event time for webhooks.
7. **Silent drops:** unmatched events, failed bolt writes and dedup collisions on empty-ID-derived EventIDs leave no metric or log above debug.
8. **Global mutex plus fsync per Put on the request path.** This is fine for a homelab but a ceiling for a generic product. There is no queue or backpressure, and senders block on the engine.
9. **Unbounded bolt dedup bucket.** Non-persisted pendingDL, poller cursors and metric timing.
10. **Dead config and schema** (§2). This misleads users and dashboard authors.
11. **Auth gaps:** *arr HMAC is not a native *arr feature, and every secret-less route is open.
12. **Test gaps:** no tests for config, exporter, HTTP handlers end-to-end, multi-episode against a series request, restart of the download path, or real `OTelBuilder` trace-ID continuity.

---

## 5. Refactor to pluggable sources + correlation rules: what it touches

### 5.1 Target concepts (descriptive, not a decision)
- **Source** = transport (webhook route + auth | poller + cursor | script envelope) + **decoder** (payload → generic event).
- **Generic event** = `{source, type, time (source or receipt), id (dedup), keys map[string]string, attrs map[string]any}`.
- **Correlation rule (trace definition)** = which event opens a root and under which key. Then which child spans open and close on which event pairs, which events add span events, and which keys alias or index the trace (e.g. learn `download_id` from the grab). It also covers the key hierarchy or fallback (series ⊃ episode), the close and outcome conditions, the idle and per-phase timeouts, the out-of-order buffer policy, and the link-to-prior and attempt policy.
- **Emitter** = `Builder` implementation (OTel SDK tracer, or OTLP/pdata direct).

### 5.2 Extraction seams (lowest risk first)

| Seam | Today | Change |
|---|---|---|
| A. Emitter | `Builder` (`engine.go:20-42`), `OTelBuilder` | Keep the interface and make `attribute.KeyValue`/`trace.Link` engine-neutral. Add a pdata/OTLP builder that owns span records so it can emit with preserved IDs (fixes §3.4) |
| B. Transport | `receiver/handlers.go:57-247`, `poller/*` | Make the route→source table config-driven, and turn auth into a per-source strategy (bearer, HMAC with configurable header and format, basic, none). Pollers emit generic events into the same `Process` path (removes `NoteQueueIssue`/`EmitProwlarrSearch` side-channels) |
| C. Decoders | `source/*.go` | Wrap the existing parsers as built-in decoders producing generic events with `keys{tmdb,tvdb,season,episode,download_id}`. Optionally add a declarative mapping (JSONPath/CEL/OTTL-like) for new apps |
| D. Event model | `event.go:8-134` | Replace `Phase`/`Source` enums, `MediaKey`, `Release` and media fields with the generic event. Keep the *arr model as a "media" rule pack |
| E. State | `store.go:10-97`, `store_bolt.go` | `TraceState` becomes `{traceID, rootSpan, attempt, keys, openSpans map[name]spanRecord, attrs, timestamps}`. Multi-valued secondary indexes `(indexName,value) → traceKey`. Generic `RecallClosed(key)`. Persist the buffer, cursors and span start times. Batch writes and GC dedup |
| F. Engine | `engine.go:175-779` | Replace the phase switch and per-phase handlers with a rule interpreter: resolve trace (primary → aliases → hierarchy), apply the transition, buffer if the parent is missing, and sweep with per-rule timeouts. `openOrphanRoot`, supersede, defensive-close and upgrade-reason logic become rule options |
| G. Schema | `spans/schema.go` | Move it into the media rule pack. Engine-level attrs become generic (`attempt`, `upgrade_reason` → link attrs, `error.type`) |
| H. Metrics | `metrics/*`, `MetricSink` | Generic instruments keyed by rule, span name and outcome (span duration histogram, attempts, in-flight by rule and phase, events received/dropped/unmatched/dedup by source and type). Or delegate to the Collector's spanmetrics connector |
| I. Config | `config.go:15-70`, `main.go:77-138` | `sources: [ {name, type, transport, auth, decoder/mapping} ]` and `traces: [rules]`. Strict YAML. Expose TTLs, service.name and sampling. Keep the `*_env` secret policy |

Approximate blast radius: `correlate` (~1.2k LOC) is effectively rewritten. `source`, `receiver`, `poller` and `config` are substantially reshaped. `exporter`, `log`, `auth.go` helpers and the `OTelBuilder` survive. Existing engine tests are valuable as behavioural fixtures for an "*arr rule pack" regression suite. Ports are only needed for the Event shape.

### 5.3 Collector-component fit (observations)
- As a Collector **receiver**, the transport, decoder and engine would live inside the receiver. It would emit `ptrace.Traces` to the next consumer, which makes the pdata builder (seam A) natural and gives free control of IDs.
- State persistence could use the Collector `storage` extension (file_storage) in place of bolt. Self-metrics would use the Collector telemetry or spanmetrics connector in place of `/metrics`.
- Splitting it further (an existing webhook receiver → logs, then a logs→traces correlating connector) maps to "decoder" and "engine" separately. It needs events as log records with key attributes. Ordering and statefulness across connector instances become an issue.
- The sidecar and the component could share one core library (rule engine + store interface + builder interface) with two thin hosts.

---

## 6. Open questions for the owner

**Product and scope**
1. Primary form factor: standalone sidecar, Collector component (receiver, or receiver + connector), or both from one core library? Must the core build under the Collector's module and version constraints?
2. Must the *arr behaviour stay byte-for-byte compatible after the refactor (span names, `media.*` attributes, metric names and the Grafana dashboard)? Or is a v2 schema acceptable?
3. Target sources beyond *arr? Examples: CI/CD webhooks, payment/order events, GitHub, generic CloudEvents. Which 2-3 should be reference integrations?
4. Is a declarative mapping language (JSONPath / CEL / OTTL) in scope? Or are new sources Go plugins or compiled-in decoders only?

**Correlation semantics**
5. Should correlation rules be pure config or code? What minimum expressiveness do they need: key hierarchy, aliases learned from events, multi-valued indexes, fuzzy/title joins?
6. Should fuzzy title matching (Prowlarr) survive in a generic product, or be dropped or made opt-in?
7. Event time: trust source-supplied timestamps when present (with skew bounds) or receipt time? Is a reorder or watermark window wanted?
8. Policy for unmatched events: drop, buffer (how long, persisted?), or emit orphan spans or log records?
9. One trace per *attempt* with Links (current), or one long trace per entity with attempts as children? Should the link target a real span ID?
10. How to treat multi-entity events (season packs: one download, N episodes)? Options: one span with N keys, fan-out, or a parent "batch" span.
11. Should timeouts be per rule or per phase (e.g. "no download 6h after grab")? Should a timeout close the trace or only annotate it?

**Emission and state**
12. Is it acceptable to move off the OTel SDK tracer to direct OTLP/pdata emission, which is needed to re-emit a root with its original span ID after restart? Or should we keep the SDK with a custom IDGenerator?
13. Should long-lived roots be emitted only at close (current) or early as well? For example, a placeholder root at open plus a final root on close, or span events/logs while in flight. Backends dislike multi-day spans.
14. Durability target: is it OK to lose in-flight state on crash, or is it required to survive? Is single-node bolt enough, or is HA/shared state (multiple replicas) in scope, which implies an external store and sticky routing?
15. Expected throughput (events/s) and in-flight cardinality? This decides whether the global mutex and per-write fsync must go.

**Ops and security**
16. Is a per-source configurable auth scheme acceptable, including Basic for *arr? Should unauthenticated routes be refused by default?
17. Self-metrics: keep the Prometheus pull endpoint, push OTLP metrics, or rely on Collector spanmetrics?
18. Should the existing bugs be fixed on the current codebase before or independent of the refactor? These are the resumed-root trace ID (§3.4), unused `DownloadStartedAt`, multi-episode supersede, gauge leaks, unbounded dedup bucket and empty-ID EventIDs.
19. Should dead config keys be removed or implemented: `prowlarr_buffer`, `sampling.strategy`, `logs.format`, `logs.otlp`, `metrics.export_interval`?
20. Licensing, naming and repo: does the generic product keep the `tracearr` name and repo, with *arr as a bundled "rule pack"?
