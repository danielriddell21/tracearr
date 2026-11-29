# 03 — Shipping tracearr as an OpenTelemetry Collector component: feasibility

Status: research only. Nothing here is a decision. Evidence date: 2026-11-29.

Versions checked: collector core `v1.72.0` (stable modules) / `v0.166.0` (unstable modules), contrib `v0.166.0`, `pkg/ottl v1.5.0`, ocb `v0.166.0`. Sources were read from the Go module proxy, not from memory.

## TL;DR

- **Best fit: a receiver** (`tracearrreceiver`, traces signal, and metrics too if wanted). It owns the HTTP webhook endpoints and the API pollers, keeps the correlation state, and pushes finished spans into `consumer.Traces`. Processor and extension do not fit. A connector fits only a split design (see section 1).
- **The core can be reused mostly unchanged.** The spike shows that the existing OTel-SDK-based `spans.OTelBuilder` can run inside a receiver through an `otlptrace.Client` adapter that turns SDK spans into `ptrace.Traces`. The correlation engine, its mutex, and its "re-synthesise after restart" logic would carry over as they are.
- **Persistence works through `file_storage`**, which is bbolt underneath, the same bbolt version tracearr uses (v1.5.0). The data model has to be flattened to prefixed keys in one bucket. Startup rehydrate and `Stale()` need the optional `storage.Walker`, and as of v0.166 only `file_storage` implements it.
- **Scaling is single-instance.** Webhooks are keyed by media, not by trace ID, so the load-balancing exporter cannot shard them. Active-active replicas are not feasible without a redesign.
- **Contrib acceptance is a long shot** (sponsor, 3 codeowners, niche *arr scope, Apache-2.0 relicense). The supported route is an external module listed on the OTel registry and built with ocb.

## 0. Spike (throwaway, outside the repo)

Files are in `/tmp/claude-0/-home-user-tracearr/7e0f73a0-23f2-565b-a177-adb7249a5bbc/scratchpad/` under `spike/`, `builder.yaml`, `otel.yaml` and `dist/out/`. What it showed:

1. **Skeleton receiver** (`spike/factory.go`). It uses `confighttp.ServerConfig` with `ToListener`/`ToServer`, gets a storage client from a configured extension, and type-asserts `storage.Walker`. It emits a span that started 72 h ago with a deterministic (SHA-256-derived) trace/span ID and a link. It compiled against collector v1.72.0/v0.166.0.
2. **ocb build** with `path:` pointing at the local module, plus `debugexporter` and contrib `file_storage`. The result was a 36 MB binary. A POST to `/webhook/sonarr` produced the span in the debug exporter with `Start time: 2026-11-26…`, `End time: 2026-11-29…` and the link intact. `file_storage` created `receiver_tracearr_` in its directory (one bbolt file per component ID).
   - Gotcha: the ocb manifest needs `envprovider` as well as `fileprovider`, or the binary fails with `DefaultScheme not found in providers list`.
3. **SDK→pdata bridge** (`spike/bridge.go` and `bridge_test.go`, test passes). `otlptrace.NewUnstarted(client)` takes a custom `otlptrace.Client` whose `UploadTraces([]*tracepb.ResourceSpans)` proto-marshals a `TracesData` and calls `ptrace.ProtoUnmarshaler`, then `next.ConsumeTraces`. A span started 48 h earlier arrives in `consumertest.TracesSink` intact.
   - `otlptrace.Client` is marked "DO NOT CHANGE … outside of a new major release", so it is a stable seam.

## 1. Which component type?

| Type | What it can do | Fit for tracearr |
|---|---|---|
| **Receiver** | Brings data into pipelines. It may open listeners (`confighttp`) and run goroutines (pollers). It can support several signals from one factory (`receiver.WithTraces`, `receiver.WithMetrics`). | **Good.** This is a direct mapping of `cmd/tracearr/main.go`: `receiver.Server.Mux()` is already an `http.Handler` that can be passed to `ServerConfig.ToServer`. Precedent: `githubreceiver` (alpha, traces and metrics) receives webhooks, does its own HMAC check, derives trace/span IDs by SHA-256 and emits completed spans whose start is in the past. `gitlabreceiver` (alpha, traces) works the same way. |
| **Processor** | Transforms data already in a pipeline. Cannot originate data from HTTP without abusing the model. | **Poor.** Nothing upstream produces "Sonarr Grab" telemetry. |
| **Connector** | Exporter of one pipeline and receiver of another, for example logs→traces. Stateful precedents exist (`spanmetrics`). | **Possible as a split design:** `webhookevent` receiver (beta, logs, has `hmac_signature`) → `transform` (OTTL: `ParseJSON` and attribute mapping) → `tracearr` connector (logs→traces, stateful) → exporters. Costs: one `webhookevent` instance and listener (port) per path, so 6 ports for tracearr's 6 endpoints; pollers do not fit a connector; per-source auth differs. This decouples ingestion but adds a lot of config surface. |
| **Extension** | Auxiliary services (auth, storage, health, middleware). Cannot emit into pipelines. | **Not as the main component.** Relevant only as dependencies: `file_storage`, `bearertokenauth`, a possible HMAC middleware extension, `healthcheckv2`. |

Refs:
- https://opentelemetry.io/docs/collector/building/
- https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/receiver/githubreceiver
- https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/receiver/gitlabreceiver
- https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/receiver/webhookeventreceiver
- https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/connector/spanmetricsconnector

## 2. Building and distributing

- **ocb** (`go.opentelemetry.io/collector/cmd/builder`, v0.166.0) generates `main.go`, `components.go` and `go.mod` from a manifest, then compiles. Entries take `gomod:` and optionally `path:` for a local checkout; the spike confirmed `path:` works. Top-level `replaces:` is also supported.
  - https://opentelemetry.io/docs/collector/extend/ocb/
  - https://github.com/open-telemetry/opentelemetry-collector/tree/main/cmd/builder
- **External hosting is the documented first step**, even for components that might later be donated: *"we require that you build your component outside of the opentelemetry-collector-contrib repository"*. The component is then listed on the registry.
  - https://github.com/open-telemetry/opentelemetry-collector-contrib/blob/main/docs/new-components.md
  - https://opentelemetry.io/ecosystem/registry/adding/
- **Contrib donation criteria** (same doc):
  - a **sponsor** (approver or maintainer) *from a different company*;
  - **≥3 codeowners**, one of them an approver or maintainer;
  - a list of similar components;
  - a config proposal;
  - Makefile, `metadata.yaml` and mdatagen, `crosslink`, about 80% coverage, e2e tests;
  - 3 PRs: skeleton → implementation → alpha;
  - codeowners must keep up with breaking changes to the collector API, or the component is excluded;
  - "development" components that never reach alpha can be removed as unmaintained.

  Not stated in the doc but implied: contrib is Apache-2.0 with "The OpenTelemetry Authors" headers, and tracearr is MIT, so a donation needs the owner's relicensing consent. The *arr scope is also narrow.
- **Stability levels**: Development → Alpha → Beta → Stable, plus Deprecated and Unmaintained. Stable requires >80% coverage, a lifecycle and a benchmark test per signal, and *"if stateful, how to configure the component to use persistent storage"*.
  - https://github.com/open-telemetry/opentelemetry-collector/blob/main/docs/component-stability.md
- **"Statefulness" standard warning**: *"needs all data from a producer to be sent to the same Collector instance"*. `tailsampling` and `groupbytrace` carry it, and tracearr would too.
  - https://github.com/open-telemetry/opentelemetry-collector/blob/main/docs/standard-warnings.md#statefulness
- **Options for users**:
  - (a) a tracearr-published custom distro, for example `otelcol-tracearr` built with ocb in CI with a curated component set;
  - (b) users add one `gomod:` line to their own ocb manifest;
  - (c) inclusion in `otelcol-contrib`, which requires the donation route plus a PR to `opentelemetry-collector-releases`.

## 3. Stateful processing in the collector

**Precedents.** All of these keep state in memory with count or time bounds. `tailsamplingprocessor` additionally has an experimental `tail_storage` behind the feature gate `processor.tailsamplingprocessor.tailstorageextension`.

| Component | State | Bound | Persistence |
|---|---|---|---|
| `tailsamplingprocessor` (beta) | Spans per trace and decision caches | `num_traces` (50k), `decision_wait` 30 s | Optional `tail_storage` (gated) |
| `groupbytraceprocessor` (beta) | Spans per trace | `num_traces` (1M), `wait_duration` 1 s | none |
| `spanmetricsconnector` (alpha) | Metric series | Cache sizes and expiry | none |
| `deltatocumulativeprocessor` | Cumulative streams | `max_streams`, `max_stale` | none |

Refs:
- https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/processor/tailsamplingprocessor
- https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/processor/groupbytraceprocessor
- https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/processor/deltatocumulativeprocessor

tracearr is unusual because its state lives for **hours to 30 days** (dedup 24 h, recall 30 d, `MaxTraceDuration`) and must survive restarts. None of the precedents do that, but the storage API was built for this kind of need: filelog checkpoints and the exporter persistent queue use it.

**Storage API** (`go.opentelemetry.io/collector/extension/xextension/storage`, module v0.166.0, README says "under development"):
- `Get`, `Set`, `Delete`, `Batch` (transactional in `file_storage`) and `Close`;
- optional `Walker.Walk(fn)`, which iterates all keys in unspecified order and applies the returned ops in the same transaction;
- `GetClient(ctx, kind, id, name)`, which returns a client namespaced per component.

**`file_storage`** (contrib, beta) is bbolt v1.5.0, one file per client, a single `default` bucket, with optional compaction. It implements `Walker`. `redis_storage` and `db_storage` (both alpha) do **not** implement `Walker` as of v0.166.0.

**Mapping tracearr's `boltStore`:**
- The 4 buckets (`traces`, `dl_index`, `dedup`, `closed`) become key prefixes in one keyspace.
- The in-memory mirror is rehydrated at `Start` with `Walk`.
- `Stale()` keeps working off the mirror.
- `SeenEvent` uses `Batch`.
- Without `Walker`, tracearr would need its own index key, a JSON list of keys rewritten on each put. That is feasible at tracearr's cardinality (tens to hundreds of in-flight items) but costs extra writes.
- `file_storage` `Walk` runs inside `db.Update`, a write transaction, and scans every key. That is acceptable only at startup.

**Alternatives:**
- Keep opening a private bbolt file at a configured path. This is simplest and keeps the code identical, but it is non-idiomatic, likely to be rejected in contrib review, and loses the shared `directory`, permissions and compaction config.
- Keep the in-memory store only, with no persistence.

**Restart semantics** are unchanged from standalone. tracearr already handles lost SDK span handles by re-synthesising, through the `TraceState.Resumed` path in `Restore()`.

**Bonus:** downstream exporters can use `sending_queue` with `storage: file_storage` for a persistent export queue. Standalone tracearr does not have that durability today.

**Scaling and HA:**
- `loadbalancingexporter` (beta) routes by `traceID`, `service`, `resource`, `attributes` and other keys. It only helps for data that already carries the key. tracearr ingress is raw webhooks from Sonarr, Radarr and others, correlated by media key, download ID or title, so nothing in front can route by trace ID.
- Multiple replicas would split one media lifecycle across instances. Shared storage (redis) has no CAS or locking in the API, so it would race.
- **Realistic model: one replica**, a StatefulSet with a PVC for the `file_storage` directory, optionally active/passive. Set the Statefulness warning.
  - https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/exporter/loadbalancingexporter
- **Downstream interaction.** tracearr emits spans of one trace hours or days apart. If the same collector, or a tier behind it, runs `tailsampling` or `groupbytrace`, each emission is a separate "trace" fragment; `decision_wait` of 30 s is far shorter than the lifecycle. Users should run tracearr in its own pipeline without trace-completeness processors. Trace-ID-hash samplers such as `probabilistic_sampler` stay consistent across fragments.

**Memory.** tracearr's working set is tiny. `memory_limiter` matters because of refusals: when downstream returns an error from `ConsumeTraces`, the engine has already mutated state. With the SDK bridge, export errors also go to the otel global error handler and are effectively dropped, the same as standalone's batcher.

Decisions here:
- return 503 to the webhook so the sender retries, versus accept and lose the span;
- whether dedup (`SeenEvent`) makes retries safe. It probably does, since it is keyed by event ID.

## 4. Emitting spans: past starts, long-lived spans, links, deterministic IDs, pdata

- **Past start times work.** `ptrace.Span.SetStartTimestamp` and `SetEndTimestamp` take any `pcommon.Timestamp`; the spike used −72 h. The SDK's `trace.WithTimestamp` (used today) survives the bridge.
- **There are no "open" spans in pdata or OTLP.** A span only exists when it is emitted, after it ends, and pdata has no update or append-to-span. tracearr already works this way: open handles live in SDK memory until `End()`, and resumed traces are re-synthesised. This is the same constraint as standalone; the collector adds nothing new.
  - Option: keep the bridge, so the SDK holds open spans.
  - Option: drop the SDK and build `ptrace` directly from `TraceState`, which makes the engine fully restart-symmetric because everything is synthesised from persisted state.
- **Links.** `Span.Links().AppendEmpty()` takes TraceID, SpanID, TraceState, attributes and flags. A zero SpanID (tracearr's `linkToPrior`) passes through pdata unchanged; backend tolerance is the same as today.
- **Deterministic IDs.** pdata accepts any 16- or 8-byte value. `githubreceiver` derives IDs from `sha256(runID, attempt, …)`, which is a precedent. In the SDK path, `sdktrace.WithIDGenerator` would do it.
  - Benefit: idempotent re-emission after crashes, and an active/passive failover would produce the same root IDs.
  - Risk: a change to the hash inputs changes IDs, which is a compatibility concern.
- **Resource and scope.** In standalone, `exporter.New` sets the resource (`service.name=tracearr` and others). In the bridge, the SDK `TracerProvider` resource is carried into `ResourceSpans`. With direct pdata, the receiver sets it.
- **Collector-specific nuance.** The receiver should use `receiverhelper.ObsReport` (`StartTracesOp`/`EndTracesOp`) so the collector's own telemetry counts accepted and refused spans, as `githubreceiver` does.

## 5. HTTP endpoints, auth and pollers

- **`confighttp.ServerConfig`** (module v1.72.0; component stability beta for traces, metrics and logs) provides endpoint, TLS, CORS, `auth`, `max_request_body_size`, read/write timeouts, `middlewares` and `include_metadata`. Use `ToListener` + `ToServer(ctx, host.GetExtensions(), telemetry, handler)`.
  - One server can mount all 6 tracearr paths on one mux, unlike `webhookevent`, which has one path per instance.
  - https://github.com/open-telemetry/opentelemetry-collector/tree/main/config/confighttp
- **Server auth extensions** (`extensionauth.Server.Authenticate(ctx, sources map[string][]string)`) see **headers only, not the body**. HMAC-over-body therefore cannot be an auth extension.
- **`bearertokenauth`** (beta) supports `header`, `scheme`, `tokens` (list) and `filename`. It applies to the **whole server**: it cannot give Overseerr, NZBGet and Sonarr different secrets per path, and it would also gate `/healthz`. Options:
  - (a) keep per-path auth inside the receiver, as `githubreceiver` and `webhookevent` `hmac_signature` do;
  - (b) one server per source, each with its own auth extension;
  - (c) a custom `extensionmiddleware.HTTPServer` (module v0.166.0, `GetHTTPHandler` wraps `http.Handler`, so it does see the body) for HMAC. No generic contrib HMAC middleware was found.
- **Secrets.** Use `configopaque.String` and `${env:VAR}` expansion, which replaces tracearr's `*_env` indirection.
- **Pollers.** `scraperhelper` supports **metrics and logs only**: it has `NewMetricsController` and `NewLogsController` but no traces. tracearr's pollers feed the engine rather than emitting metrics, so they should stay plain goroutines started in `Start` and stopped in `Shutdown`, using `confighttp.ClientConfig` for TLS and timeouts. `githubreceiver` mixes a scraper (metrics) and a webhook (traces) in one factory. Poller cursors (Prowlarr `cursor`, queue `seen`) could be persisted in storage; today they are in memory and anchored to startup time.
- **Multi-signal receivers.** If the same receiver should also emit tracearr's RED metrics as a metrics signal, the traces and metrics instances need to share one server and engine. Contrib uses `internal/sharedcomponent` for this, which external modules cannot import, so tracearr would reimplement a small equivalent. Alternative: drop the metrics and point users at `spanmetricsconnector`, or emit them as component internal telemetry through `TelemetrySettings.MeterProvider`. That is the same otel-go metric API tracearr already uses in `internal/metrics`.

## 6. One core, two front-ends: modules and dependencies

- **`internal/` blocks reuse.** A component in a *separate* Go module cannot import `github.com/danielriddell21/tracearr/internal/...`. Options:
  - (a) put the component inside the main module (for example `collector/tracearrreceiver/`). This works, but ocb users then pull the whole tracearr module and its `go` directive;
  - (b) promote `correlate`, `source`, `spans` and parts of `receiver` and `poller` to public packages (for example `pkg/`) and put the component in a **nested module** with its own `go.mod`, tagged `collector/tracearrreceiver/vX.Y.Z` (the per-path tag scheme contrib uses).
- **Dependency weight is small.** The spike distro's `go.mod` already contains `prometheus/client_golang v1.24.1`, `go.etcd.io/bbolt v1.5.0`, `otel/sdk v1.47.0`, `otlptracegrpc v1.47.0`, `otel/exporters/prometheus v0.69.0` and `grpc v1.85.0`. tracearr's direct dependencies are a subset of a typical distro's; only `gopkg.in/yaml.v3` would be new, and the component would not need it.
- **Version skew under MVS.** Collector v0.166 pulls otel-go **v1.47.0** and grpc **v1.85.0**; tracearr is on v1.46.0 and v1.84.0, so builds bump them. otel-go 1.x is API-stable, so that is fine. `otel/exporters/prometheus` is **0.x** (tracearr v0.68, collector v0.69), so any core code touching it must compile against whatever the collector picks. Keeping the shared core free of exporter and prometheus imports is cheap insurance.
- **Collector churn.**
  - Stable 1.x modules: `pdata`, `component`, `consumer`, `receiver`, `confighttp`.
  - 0.x modules: `xextension/storage` (README: "under development"), `scraperhelper`, `extensionmiddleware`, `connector`, `cmd/builder`. These can break in any minor release.
  - Releases are roughly bi-weekly. Contrib's guidance: *"make a release at least every time there is a breaking change on any of the Go modules you depend on."* That implies a bot such as Renovate or Dependabot plus a release cadence tied to the collector's.
- **Go version.** The collector tracks the two supported Go minors, and the first release after Go N drops N−2 (https://github.com/open-telemetry/opentelemetry-collector#compatibility). Collector modules declare `go 1.26.0`. tracearr's `go.mod` says **`go 1.27.1`**, while the README badge says 1.26, which is inconsistent. A component module declaring 1.27.1 forces every ocb build that includes it onto ≥1.27.1, with toolchain auto-download under `GOTOOLCHAIN=auto`. The component module could declare the collector's minimum instead.
- **Config.** Standalone uses yaml.v3 with tracearr's own schema. The collector uses mapstructure via confmap. The component needs a mapstructure-tagged `Config` and a translation into the core's options; the core should take a plain options struct, not `config.Config`.

## 7. OTTL

- `pkg/ottl` is **stable (v1.5.0) for traces, metrics and logs**. Contexts: resource, scope, span, spanevent, log, metric, datapoint, plus `ottlotelcol`. It works on **pdata records one at a time**, with functions such as `ParseJSON`, `set` and `merge_maps`, and conditions.
  - https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/pkg/ottl
- **Fits:**
  - per-source payload → normalised event mapping in the connector design: `webhookevent` logs + `transform` with `ParseJSON(body)` and setting `attributes["media.tvdb_id"]`;
  - letting users post-process tracearr spans (rename, redact `media.requested_by`, add attributes) with the standard `transform` processor;
  - optionally embedding OTTL in the receiver so per-source field mappings are user-configurable, as some contrib components do with `ottl.Parser`.
- **Limits:**
  - no cross-record state or lookups;
  - cannot create new spans or records from statements;
  - cannot hold or close spans;
  - no access to raw HTTP or non-pdata input unless it is first wrapped in a pdata record;
  - the `transform` processor carries "Unsound Transformations / Identity Conflict / Orphaned Telemetry" warnings.

  Correlation (the engine) cannot be expressed in OTTL. Only mapping and normalisation at the edges can.

## 8. Verdict list

**Possible**
- tracearr as a receiver with traces (and optionally metrics), built into a custom distro with ocb from an external Go module (spike-verified).
- Serving all webhook and script endpoints from one `confighttp` server inside the receiver, with TLS, CORS, body limits and timeouts from config.
- Emitting spans with start times days in the past, span links (including zero-SpanID trace links) and deterministic trace/span IDs through pdata (spike-verified).
- Reusing the SDK-based `spans.OTelBuilder` unchanged through an `otlptrace.Client` → `consumer.Traces` bridge (spike-verified).
- Persisting correlation state through `file_storage` (bbolt, `Batch` transactions, `Walk` for rehydrate).
- Running pollers as receiver-owned goroutines with `confighttp.ClientConfig`.
- Publishing to the OTel registry, and shipping an `otelcol-tracearr` distro from tracearr CI.
- Users post-processing tracearr spans with OTTL (`transform`, `filter`).

**Possible with caveats**
- **Storage-agnostic persistence**: only `file_storage` implements `Walker`. Other backends need a self-maintained key index, and the storage API module is 0.x / "under development".
- **Bearer auth via `bearertokenauth`**: server-wide, not per path; it would also gate `/healthz`.
- **HMAC via a custom `extensionmiddleware`**: the middleware API is 0.x.
- **Sharing one core across the binary and the component**: needs `internal/` → public packages or same-module placement, a nested module and tag scheme, and a release cadence that tracks collector breaking changes. otel-go and grpc get bumped by MVS, and the otel prometheus exporter is 0.x and skews.
- **Connector-based split** (`webhookevent` + OTTL mapping + logs→traces connector): one port per path, pollers do not fit, more user config.
- **Traces plus metrics from one receiver**: needs a self-written shared-component helper (contrib's is `internal/`).
- **Backpressure**: refusals from `memory_limiter` or exporters after engine state has advanced need a policy (503 plus dedup, or accept loss).
- **HA**: active/passive only, single writer per storage directory.
- **Contrib donation**: sponsor from another company, 3 codeowners, Apache-2.0 relicense, niche scope. Not guaranteed.
- **Coexisting with `tailsampling`/`groupbytrace`**: long-lived traces arrive as fragments, so tracearr needs a separate pipeline.

**Not possible (without redesign)**
- Implementing tracearr as a processor or extension.
- Active-active horizontal scaling or trace-ID load balancing of the ingress (the trace ID is the output of correlation, not an input; the storage API has no CAS or locking).
- Emitting, updating or "re-opening" a span before it ends: no partial spans in OTLP or pdata.
- HMAC-over-body as an `extensionauth.Server` (headers only).
- Using `scraperhelper` for the pollers' trace or engine work (metrics and logs only).
- Expressing correlation logic in OTTL.
- Importing contrib's `internal/sharedcomponent` from an external module.

## 9. Open questions for the owner

1. **Goal:** is the collector component a *replacement* for the standalone binary, an *alternative* front-end, or the only distribution eventually? This decides whether `internal/` gets restructured into public packages.
2. **Repo layout:** a nested Go module in this repo (with path-prefixed tags), or a separate repo? Who owns keeping up with collector releases every ~2 weeks?
3. **Ambition:** registry listing only, a tracearr-published `otelcol-tracearr` distro, or pursuing contrib donation? The last needs MIT → Apache-2.0 relicensing, a sponsor and 3 codeowners.
4. **Span construction:** keep the OTel SDK and the bridge (least change), or emit `ptrace` directly from persisted `TraceState` (more restart-symmetric, no SDK dependency in the component)?
5. **Deterministic IDs:** adopt hash-derived trace and root-span IDs (githubreceiver-style) to make re-emission and failover idempotent? Which inputs (media key + attempt?) would be stable?
6. **Storage:** require `file_storage` (`Walker`), support any storage extension through a self-maintained index, or keep a private bbolt path option for parity with standalone?
7. **Auth model:** per-path secrets inside the receiver (current behaviour), or lean on collector auth extensions at the cost of per-server granularity?
8. **Metrics:** keep tracearr's RED metrics as a metrics signal from the receiver, move them to component internal telemetry, or drop them in favour of `spanmetricsconnector`?
9. **Failure policy:** when downstream refuses (`memory_limiter`, exporter queue full), should webhooks get 503 so senders retry and rely on dedup, or 2xx and accept span loss?
10. **Go directive:** pin the component module to the collector's minimum (currently `go 1.26.0`) rather than tracearr's `go 1.27.1`? The README badge (1.26) and `go.mod` (1.27.1) also disagree today.
11. **Connector variant:** is a `webhookevent` + OTTL + connector design worth offering for users who want declarative per-source mapping, or is it out of scope?
