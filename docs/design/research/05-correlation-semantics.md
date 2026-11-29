# 05 — Correlation semantics: modelling long-lived async workflows as traces

Status: research and options only. Nothing here is decided. Section 9 lists the questions for the owner.
Scope: how a generic "event → trace" correlator should map webhooks that arrive hours or days apart onto OpenTelemetry traces. This note starts from what `internal/correlate` and `internal/spans` do today.

---

## 0. TL;DR

- **The biggest structural risk is not the correlation logic. It is holding live OTel spans open for days.** The SDK exports a span only when it ends, so the root is exported last, and possibly days after its children. Some backends punish this:
  - Datadog rejects spans whose timestamps are more than 18 h in the past.
  - Tempo splits the trace across blocks, so search-time durations are wrong.
  - Honeycomb's default trace window is 2 h.

  Restarts lose every span that is still open.
- **Deterministic IDs** (a hash of the business key) remove most of the stored-state and restart problems. This is the approach the upstream OTel Collector `githubreceiver` takes for GitHub webhooks. The cost is giving up the W3C "random" trace-flag guarantee, and you need to design the key carefully to avoid collisions across re-runs.
- **"Emit complete spans retroactively" is the natural model for webhook correlation.** Each span is emitted when its end is known, with explicit timestamps. The trace is then assembled by the backend, not held in process.
- **Use parent/child only where the parent truly encloses the child, with exactly one parent.** Use links for fan-in (many requests → one download), for re-runs and upgrades, and probably for splitting very long workflows into per-phase traces. Both the OTel messaging semconv and Tempo's own docs recommend this.
- Three candidate generic models (§8):
  - **A.** Declarative keyed state machine (a generalisation of today's engine).
  - **B.** Object-centric event store (inspired by OCEL 2.0) with trace projection.
  - **C.** Near-stateless deterministic-ID span emitter.

  A hybrid of B (or A) with C's ID scheme looks most promising, but that is for the owner to decide.

---

## 1. What tracearr does today (baseline)

Files: `internal/correlate/engine.go`, `store.go`, `store_bolt.go`, `event.go`; `internal/spans/schema.go`, `builder.go`; `internal/exporter/otlp.go`.

| Aspect | Current behaviour |
|---|---|
| Trace boundary | One trace per *attempt* per `MediaKey` (movie, series, or episode). Root `media.request` (SERVER). |
| Children | `sonarr/radarr.grab` (live span, open from Grab until Import), `download.transfer` (live, start→done), `*.import` (synthetic, `UpdatedAt`→import), `prowlarr.search` (synthetic, `SearchStart`→grab). |
| Correlation keys | `MediaKey` (with a series-key fallback for TV), `DownloadID` (secondary index), title substring for Prowlarr history (`lookupByTitle`). |
| IDs | Random, from the SDK. `TraceID` and `RootSpanID` are persisted in BoltDB. |
| Span lifetime | Live `trace.Span` handles are held in `OTelBuilder.openSpans` for as long as the workflow runs (possibly days). Spans are exported via `WithBatcher` only on `End()`. |
| Out-of-order | Only download-before-grab, through `pendingDL` (in memory, TTL). Everything else that arrives "too early" is dropped (`resolveTrace` miss → return). |
| Duplicates | `SeenEvent(source, eventID)` with a 24 h dedup TTL, recorded *before* processing. |
| Missing events | Synthetic zero-length `download.transfer` if start was missed. The janitor `Sweep` closes the trace with `error.type=tracearr.timeout` after a TTL on `UpdatedAt`. |
| Re-runs/upgrades | A new trace with `media.attempt=n+1` and a `trace.Link` to the prior trace, **with an all-zero SpanID** (`linkToPrior`). |
| Restart | `Restore` rebuilds a remote parent `SpanContext` from the persisted IDs. Open grab and download spans are forgotten. The root is later re-emitted as a `SyntheticSpan`. |

Observations relevant to the generic design. These are not bug reports, only places where the current model strains.

1. **The resumed root lands in a different trace.** `onRequestClosed`, `onImported` and `Sweep` call `SyntheticSpan(context.TODO(), …)`. That path adds `WithNewRoot()`, so the SDK assigns a *new* trace ID and span ID. Children emitted after the restart point to the persisted `RootSpanID`, which is never emitted, so the original trace becomes rootless. The standard OTel Go API cannot "emit a span with this exact SpanID". You need either a custom `IDGenerator`, or to construct `ReadOnlySpan`/OTLP data directly. This is the strongest argument for owning ID generation (§3).
2. **Spans open before a restart are lost permanently.** The `Restore` comment acknowledges this. With retroactive emission (§4) no span is ever "open", so the issue disappears.
3. **Fan-out collapses.** A `TraceState` has one `GrabSpanID` and one `DownloadID`. With a series-level request and several per-episode grabs, `resolveTrace` falls back to the series key. Each new grab then closes the previous one as `arr.grab_superseded`, and `byDLID` maps one download to one key. For orphan (Sonarr-sourced) traces, the root closes on the *first* import. Season packs (one download → N episodes) and multi-season requests need a many-to-many model (§6).
4. **The zero-SpanID link.** The OTel API spec says implementations *SHOULD record* links whose SpanContext has an all-zero TraceId/SpanId, as long as attributes or TraceState are non-empty. Backend rendering of such links is not guaranteed. The code comment says "Tempo tolerates this", which is unverified. A deterministic root SpanID would let the link point at a real span.
5. **The title-substring match** (`lookupByTitle`) is ambiguous for short titles ("It", "Up") and nondeterministic over Go map iteration. A generic engine needs explicit match confidence and tie-breaking rules (§7).
6. **Some state is in memory only:** `pendingDL`, `timing` (metrics) and `ctxByKey` are not persisted. After a restart, phase metrics for in-flight traces are skipped.
7. **The synthetic `prowlarr.search`** covers approval→grab, which is mostly queue and wait time, not search time. A generic engine should label gap-fill spans as inferred (§5.4).

---

## 2. Trace topology: parent/child vs links vs separate traces

### 2.1 What the spec says

- The OTel overview says the parent relationship fits "a single parent scenario" where "the parent Span fully encloses the child Span". For scatter/gather and batch cases it recommends *not* setting a parent. Instead, the aggregating span *links* to its inputs. Links can also represent "a long running asynchronous data processing operation" started by one of many fast requests.
  <https://opentelemetry.io/docs/specs/otel/overview/>
- The messaging semconv uses links as the **default** way to correlate producer and consumer. Two reasons: links are the only structure guaranteed in all cases, and "a span can only have a single parent". Parent/child is permitted only for single-message processing, and it is NOT RECOMMENDED when processing already runs inside another ambient span. Batch receive and process spans SHOULD link to each message's creation context.
  <https://opentelemetry.io/docs/specs/semconv/messaging/messaging-spans/>
- The CI/CD semconv (Release Candidate) is the closest existing model for "long workflow made of tasks":
  - a pipeline-run span, kind `SERVER`, with required `cicd.pipeline.result` (`success|failure|error|timeout|cancellation|skip`);
  - task-run spans, kind `INTERNAL`, with `cicd.pipeline.task.run.id` / `.result` / `.url.full`;
  - `error.type` only on failure.

  tracearr's `media.request` (SERVER) plus stage children mirror this. An `Outcome` → `*.result`-style enum aligns well.
  <https://opentelemetry.io/docs/specs/semconv/cicd/cicd-spans/>
- Links can be added after creation (`AddLink`), but "may not be considered by Samplers".
  <https://opentelemetry.io/docs/specs/otel/trace/api/>
- Tempo's guidance for long-running traces is explicit: "Consider using OpenTelemetry span links to split long workflows into separate traces. Each trace can finish sooner…"
  <https://grafana.com/docs/tempo/latest/troubleshooting/querying/long-running-traces/>

### 2.2 Decision heuristics

| Relationship in the domain | Recommended OTel shape | Why |
|---|---|---|
| Stage B is caused by A, happens within A's lifetime, and has exactly one cause | Child of A | Waterfall rendering, critical path, duration rollups |
| B serves many As (one download for N episode requests; one search covering several requests) | B in its own place (its own trace, or a child of one "owner"), with **links** to every A | Single-parent rule. This is the messaging batch pattern. |
| B is a re-run, retry or upgrade of a finished workflow | A new trace, root linked to the prior root (as today), with `attempt` attributes | The prior trace is closed. Re-opening it breaks durations and search. |
| The workflow spans days, and the backend splits or limits long traces | Split into per-phase traces (e.g. "request/approval", "acquisition", "import"), chained by links. Optionally keep a short "summary" root. | Tempo block co-location, Datadog's 18 h window, Honeycomb's default window |
| An observation with no duration (stall, manual intervention, approval) | Span event today. Log-based event in future (§10). | See the span-events deprecation |

### 2.3 Three viable topologies for a generic correlator

1. **Monolithic trace per workflow instance.** One root covers request→available, and everything else is a descendant. This is the best UX in Jaeger/Tempo trace view when it works. It is fragile when the workflow lasts days: block splitting, timestamp windows, and the root arriving last.
2. **Segmented traces with links.** Each phase (or each "object lifecycle": request, release/download, import) is its own trace, and links connect them. Every trace is short-lived and complete quickly. Fan-in and fan-out are natural. The cost is that cross-segment navigation depends on backend link UX (Tempo/Grafana and Jaeger render links; Honeycomb and Datadog support links with varying depth). A whole-workflow duration needs either a summary span or a metric.
3. **Hybrid: segment traces plus a summary trace.** Emit segmented traces as they complete. At the terminal event, also emit a short "summary" trace (or keep the monolithic root) whose root carries total duration and outcome and links to the segments. This gives good dashboards and good backend behaviour, but produces more spans and needs a rule for which segment is canonical.

---

## 3. Deterministic IDs vs stored state

### 3.1 Constraints

- W3C Trace Context Level 2:
  - The trace-id is 16 bytes and the parent-id 8 bytes. All-zero is invalid for both.
  - The trace-id "SHOULD be globally unique". Random generation "SHOULD be preferred".
  - The **random flag** (trace-flags bit 1) means "at least the right-most 7 bytes … MUST be selected randomly". If IDs are derived, the flag must be **0**.
  - Generators "MUST NOT rely on any information as input … that can potentially be personally identifiable".

  <https://www.w3.org/TR/trace-context-2/>
- The OTel SDK MUST randomly generate IDs by default, but MUST provide a mechanism for customising ID generation (`IdGenerator`). Custom generators should declare whether they meet the Level 2 randomness requirements, and samplers presume randomness. In Go: `sdktrace.WithIDGenerator`.
  <https://opentelemetry.io/docs/specs/otel/trace/sdk/>

### 3.2 Precedent

- **OTel Collector `githubreceiver`** (upstream contrib) turns `workflow_run` and `workflow_job` **webhooks** into traces. "Each Trace and Span ID is deterministic":
  - trace = sha256(run_id, run_attempt, "t")[:32 hex];
  - root span = sha256(run_id, attempt, "s")[16:32];
  - job, step and queue spans hash `check_run_id` plus a suffix (`-j`/`-s`/`-q`), and steps also include the step name. Duplicate step names collide and the receiver logs a WARN.

  The design goal is that a running step can compute its own `TRACEPARENT` without any shared state. This is structurally the same problem as tracearr's.
  <https://pkg.go.dev/github.com/open-telemetry/opentelemetry-collector-contrib/receiver/githubreceiver>
- `krzko/setup-telemetry` derives trace and job-span IDs from run ID, attempt and job name. <https://github.com/krzko/setup-telemetry>
- Honeycomb `buildevents`: trace ID = build ID; step span ID = hash of step name; start times are passed in. <https://github.com/honeycombio/buildevents>

### 3.3 Trade-offs

| | Stored random IDs (today) | Deterministic `H(namespace, key, attempt, role)` |
|---|---|---|
| Restart safety | Needs persisted IDs. Live spans are lost. | IDs can be recomputed, and any process can emit any span. |
| Multi-instance / HA | Needs a shared store | Mostly stateless, but `attempt` still needs agreement |
| Late events after close | Must recall the trace ID (the `closed` bucket has a recall TTL) | Recompute and append. The backend merges if it is within its window (§4). |
| Linking to the prior attempt | Needs `RecallClosed`. Today the link has a zero SpanID. | `H(key, attempt-1, "root")` is a real span ID |
| Idempotency | Depends on dedup | A re-emitted span with the same ID is a duplicate the backend may show twice (Tempo/Jaeger do not dedupe by span ID reliably). You still need dedup or "emit once" semantics. |
| Sampling | Ratio samplers work | Ratio/consistent-probability samplers assume randomness. Hashed IDs are uniformly distributed, so in practice they behave, but the random flag must be 0 and tail samplers that rely on the flag may misjudge. |
| Collisions | Negligible | 64-bit span IDs: birthday risk is negligible at home-lab scale. The **real** risk is *semantic* collisions: two distinct executions mapping to the same key (re-download of the same release, a second request for the same media after deletion, two downloads for one episode). The key must contain a discriminator (attempt counter, download ID, request ID, first-seen timestamp). |
| Privacy | n/a | Do not hash PII (e.g. `requested_by`) into IDs. A salted per-installation namespace prevents cross-installation correlation of public IDs like TMDB. |
| Attempt numbering | Stored counter | Still needs state, *or* uses an inherently unique execution ID from the source (request ID, `downloadId`, Sonarr history ID). |

The key insight: deterministic IDs do not eliminate state. They shrink it to "how do I name this execution". Where the source system supplies a unique execution ID (Overseerr request ID, `downloadId`), derive from that. Where it does not (orphan grabs, upgrades), you need a minted, persisted discriminator.

---

## 4. Emitting spans retroactively; open-ended spans; backend behaviour

### 4.1 Emission strategies

1. **Live spans held open** (today). The API spec requires "Any span that is created MUST also be ended". Processors get spans in `OnEnd`, so nothing is visible until the end. There is no standard "partial span" or "span snapshot" export. Spec discussion #3732 and Jaeger discussion #3628 describe this gap. Third-party workarounds exist, e.g. Python `partial-span-processor` and Embrace span snapshots.
   - <https://github.com/open-telemetry/opentelemetry-specification/discussions/3732>
   - <https://github.com/orgs/jaegertracing/discussions/3628>
   - <https://pypi.org/project/partial-span-processor/>
   - <https://www.cncf.io/blog/2024/06/14/why-embrace-created-span-snapshots-for-mobile-observability-with-opentelemetry/>
2. **Retroactive complete spans.** Persist only "B started at t0 with attrs". When the closing event arrives, emit the whole span with `WithTimestamp(start)` / `End(WithTimestamp(end))` (or build OTLP directly), using predetermined IDs. The spec allows explicit start timestamps "only … when span creation time has already passed", which is exactly this case. No process memory is held for open spans, and the approach is restart-safe.
3. **"Marker" spans for in-progress visibility.** Emit a zero-duration `…started` span or log event at start, then the full span at end. This gives visibility without open spans, but doubles span count and needs UI conventions. An attribute such as `tracearr.span.state=in_progress|final` lets queries filter.

### 4.2 Backend behaviour with long or late traces

| Backend | Relevant behaviour | Implication |
|---|---|---|
| **Tempo** (3.x) | `live_store.max_trace_idle` default 5 s, `max_trace_live` 30 s, `max_block_duration` 30 s. Spans arriving in bursts land in different blocks. TraceQL search duration and structural operators then see only part of the trace. Lookup by trace ID merges all blocks. Search `max_duration` default 168 h, `query_backend_after` 15 m. Emits `tempo_warnings_total{reason="rootless_trace_flushed_to_wal"/"disconnected_trace_flushed_to_wal"}`. Recommends links to split long workflows. | Monolithic multi-day traces "work" for view-by-ID but break `{duration > x}` search and structural queries. A root that is emitted last makes every intermediate flush rootless. |
| **Datadog** | Accepts spans with timestamps "up to 18 hours in the past" and 2 h in the future. 1024 tags per span. | A retroactive root whose start is >18 h old is **dropped**. Monolithic multi-day traces are not viable. Segmenting so that each emitted span starts within 18 h of emission, or clamping, is mandatory. |
| **Honeycomb** | The trace view fetches spans whose start falls in the query window. The default is the last 2 h, or the trace link's parameters. Max 32k spans rendered. | Long traces look incomplete unless the trace link carries a wide time range. Late spans are fine once the window covers them. |
| **Jaeger** | `GET /api/traces/{id}` (v1) and `GetTrace` (api_v3) take only a trace ID. Search (`FindTraces`) takes a start-time window and min/max duration. Partial or in-flight spans are unsupported (discussion #3628). | Retrieval by ID is tolerant of long traces. Search is based on span start times and may miss traces whose root is old. Storage-specific behaviour (Cassandra and ES index buckets) is unverified and needs testing. |
| **SigNoz** | Large-trace rendering is documented (100k-span flamegraph). It shows a "missing spans" banner. Behaviour for traces spanning days is **not documented**. | Test empirically. Since it is ClickHouse-backed, the trace detail query probably uses a time bound. |
| Others, for reference | New Relic and Sumo Logic drop spans older than about 24 h. Sumo requires all spans in a trace to fall within 24 h. Coralogix has a 3-day trace window. | Indicates an industry-wide norm: traces are expected to be under 1 day. |

Sources:
- <https://grafana.com/docs/tempo/latest/configuration/>
- <https://grafana.com/docs/tempo/latest/troubleshooting/querying/long-running-traces/>
- <https://docs.datadoghq.com/tracing/troubleshooting/>
- <https://docs.honeycomb.io/troubleshoot/common-issues/data-in-honeycomb>
- <https://docs.honeycomb.io/reference/honeycomb-ui/query/trace-waterfall>
- <https://www.jaegertracing.io/docs/>
- <https://signoz.io/blog/traces-without-limits/>
- <https://docs.newrelic.com/docs/distributed-tracing/troubleshooting/missing-trace-data/>
- <https://www.sumologic.com/help/docs/apm/traces/tracing-ingest/>
- <https://coralogix.com/docs/user-guides/data_exploration/spans/use-cases/large-and-long-traces/>

**Consequence for a generic correlator:** support at least two output profiles:
- "monolithic", for Tempo/Jaeger/self-hosted backends where view-by-ID is the main use;
- "segmented with links", for Datadog-class and SaaS backends.

Expose a configurable **max segment age** and decide what happens to a span that would exceed it: split, clamp start with an attribute recording the real start, or drop with a metric.

---

## 5. Out-of-order, duplicate, missing events; retries; timeouts

### 5.1 Out-of-order

- **Event time vs arrival time.** Always key on `OccurredAt`, the source timestamp, and record arrival time as an attribute (e.g. `tracearr.ingest_delay_ms`). Honeycomb's blog on ingest timestamps uses the same pattern. <https://www.honeycomb.io/blog/ingest-timestamps-debug-event-latency>
- **Buffer-and-replay** (today's `pendingDL`) generalises to a **pending-event table keyed by any unresolved correlation key**, with a TTL and persistence. This is the CEP "watermark plus allowed lateness" idea: Flink CEP buffers and sorts by event time until the watermark passes, and routes events later than that to a side output.
  <https://nightlies.apache.org/flink/flink-docs-stable/docs/libs/cep/>
- **Early child, no parent yet.** Options:
  - park it (today, downloads only);
  - open an *orphan root* (today, grabs);
  - with deterministic IDs, emit the child immediately under the *computed* parent ID and let the parent arrive later. The backend shows a rootless trace until then (Tempo warns about this).
- **Terminal-before-intermediate.** For example, Overseerr AVAILABLE arrives before Sonarr Import. Today the root closes and the import is then dropped, because `resolveTrace` misses. You need either a grace period after the terminal event ("closing" state) or deterministic IDs so that late spans can still attach.

### 5.2 Duplicates and idempotency

- Webhook senders retry, so duplicates are normal. Dedup on `(source, delivery-id)` when the source provides one. Otherwise use a **content hash** of the normalised event (phase, key, occurredAt, salient attrs).
- Today `SeenEvent` marks an event as seen before processing. A crash between marking and processing drops the event permanently, which gives at-most-once delivery. The alternative is to mark in the same transaction as the state change: an outbox, or bbolt `Update` covering both.
- With deterministic span IDs, emission becomes **idempotent by identity, but not by effect**: backends may store two copies. So "emit exactly once" still needs a persisted "emitted" bit per span ID, or acceptance of rare duplicates.
- **Semantic duplicates** are a different case: the same phase arrives twice with different delivery IDs, e.g. a Sonarr re-grab. These are not duplicates but *re-runs within an attempt*. Model them explicitly as sibling spans with `retry`/`superseded` status (today's `arr.grab_superseded`), or as span events.

### 5.3 Missing events

- **Missing start, end present:** synthesise a span (today: a zero-length download). Better: anchor start at the last known predecessor end, and mark it `tracearr.inferred=start`.
- **Missing end:** a timeout closes the span with `error.type=…timeout`. This matches the semconv `timeout` result value. Per-phase timeouts (download stall vs approval wait) are more accurate than a single TTL on `UpdatedAt`.
- **Missing whole phase** (e.g. no download webhook configured): either emit nothing, or emit an inferred gap span between neighbours. Make this configurable per rule.
- **Abandonment vs slow:** separate "timed out" (we stopped waiting) from "failed" (the source said so) from "abandoned" (superseded by a new attempt). The CI/CD semconv distinguishes `timeout`, `cancellation`, `failure` and `error`.

### 5.4 Synthetic / inferred spans

Any span not backed by a start *and* end observation should say so. For example:
- `tracearr.synthetic=true`;
- `tracearr.inferred=start|end|both`;
- `tracearr.inference=gap_fill|missing_start|timeout`.

This keeps duration metrics honest. Dashboards can exclude inferred spans, and today's `prowlarr.search` synthetic would carry this marker.

### 5.5 Timeouts: the CEP view

- Flink CEP: `within(duration)` per pattern. Expired partial matches go to a `TimedOutPartialMatchHandler`, a side output. This is the exact analogue of "close the trace as `timeout` and emit what we have".
- Esper: `timer:within(…)` inside patterns, evaluated per *context partition* (keyed segmented context = per correlation key). <https://esper.espertech.com/release-9.0.0/reference-esper/html/context.html>

---

## 6. Fan-out, fan-in, re-runs

Real cardinalities in the *arr domain:

| Shape | Example | Today | Options |
|---|---|---|---|
| 1 → N (fan-out) | Series/season request → many episode grabs and imports | Collapses onto one series-level state, with a single grab slot | Per-episode child "item" spans under the request root, keyed `(request, S, E)`. The root closes when *all* expected items reach a terminal state, or on Overseerr AVAILABLE. Needs an "expected set", which Overseerr may not provide up front. |
| N → 1 (fan-in) | A season pack: one download satisfies N episode items, possibly from several requests | `byDLID` maps to one key | The download is its own span (or trace). Each episode item links to it, or it links to each item (the messaging batch pattern). Parent/child is impossible without picking an arbitrary owner. |
| N ↔ M | Two users request overlapping seasons, and one pack serves both | Not modelled | Object graph (§7.4) with links, rendering per-request projections |
| Re-run within attempt | Failed download → Sonarr auto-grabs another release | Supersede the grab | Sibling `grab` spans, with the earlier one marked `superseded` or `failed`, under the same root |
| New attempt | Quality upgrade days later; re-request after deletion | New trace linked to prior (`media.attempt`) | Same, but link to a real root SpanID (deterministic or recalled) |

The CI/CD semconv's `cicd.pipeline.task.run.id` "MUST be unique within that run" but MAY be stable across runs. That mirrors needing an item ID that is unique within a workflow instance plus an attempt discriminator across runs.

---

## 7. Generic correlation rule models

### 7.1 Key-based joins (what most event correlators do)

Each event type declares extractors for one or more correlation keys, e.g. `media:{tvdb}:{s}:{e}`, `download:{client}:{id}`, `request:{id}`. Rules state "events sharing key K belong to instance I". Secondary keys are learned from earlier events. For example, Grab carries both `media` and `download`, so it *binds* them; tracearr's `byDLID` index is exactly this.

Generalise this to a **key-binding table** `(key → instance, valid_from, valid_to)`. Bindings can be added by any event and expire on close plus a grace period. Hierarchical fallback (episode → season → series) becomes an ordered list of candidate keys with a declared precedence.

### 7.2 State machines per instance

Each workflow type is a finite-state machine:
- states: `requested → approved → grabbing → downloading → importing → done|failed|timeout`;
- transitions are triggered by event types;
- each transition declares span ops (`open(role)`, `close(role, status)`, `event(name)`, `synthesize(role, from, to)`).

This is what `engine.go` hard-codes in its `on*` handlers. Making it declarative (YAML/CUE) is the obvious generalisation. Invalid transitions, such as import before grab, need a policy per rule: accept, park, or reject.

### 7.3 CEP (Esper, Flink CEP)

Concepts worth borrowing:
- **Pattern sequences** with contiguity: `next` (strict), `followedBy` (relaxed), `followedByAny` (non-deterministic). Relaxed is the norm for webhooks.
- **`within`** time bounds and timed-out partial-match handlers, which map to timeouts and partial traces.
- **After-match skip strategies,** i.e. whether one event can participate in several matches. Fan-in is exactly "one download event participates in N matches" (`NO_SKIP`).
- **Keyed contexts / partitions:** Esper's "context partition per key", Flink's `keyBy`.
- **Event-time watermarks plus a late-data side output.**

CEP engines are designed for high-rate, short-window matching held in memory. Days-long windows with persistence are atypical: Flink can do it with state backends, Esper less so. Use CEP as a vocabulary, not a dependency.

### 7.4 Object-centric event logs (OCEL 2.0) as inspiration

OCEL 2.0 (<https://ocel-standard.org/>, spec <https://arxiv.org/abs/2403.01975>) drops the "single case ID" assumption of classic process mining:
- **events** have an activity, a timestamp and attributes;
- **objects** have types and time-varying attributes;
- **event-to-object (E2O)** relations carry *qualifiers* (role), and an event relates to ≥1 object;
- **object-to-object (O2O)** relations are qualified too;
- exchange formats are SQLite, XML and JSON.

Mapped onto tracearr:
- object types: `request`, `media_item` (movie/episode), `release`, `download`, `file`;
- events: webhooks;
- E2O examples: a Grab relates to `media_item[]` (role `target`), `release` and `download`;
- O2O examples: `request —covers→ media_item`, `download —contains→ release`.

A *trace* is then a **projection** (a "flattening", in process-mining terms) of this graph onto one object type chosen as the case notion: per request, per media item, or per download. Different projections yield different, equally valid traces. That is precisely the fan-in/fan-out problem: process mining calls convergence and divergence the artefacts of forcing a single case notion. Links are OTel's way of preserving the cross-object edges that a tree projection drops.

### 7.5 Others worth knowing

- **Workflow engines.** Temporal/Cadence give every workflow a durable ID, and OTel interceptors export spans for workflow and activity *tasks*, not one span for the whole workflow. They are a useful precedent for segmenting. (Verify against Temporal's OTel interceptor docs before citing details.)
- **CloudEvents** `id`+`source` uniqueness, the basis for dedup; the Distributed Tracing extension carries `traceparent`. <https://github.com/cloudevents/spec/blob/main/cloudevents/extensions/distributed-tracing.md>

---

## 8. Candidate generic models

### Model A — Declarative keyed state machine (generalised current engine)

**Shape:** config defines workflow types, key extractors (with fallback chains), states, transitions → span ops, per-state timeouts, and a pending buffer for unresolved keys. Per-instance state persists in an embedded KV store (bbolt). Spans are emitted retroactively, never held open, with IDs from a pluggable scheme (random-stored or deterministic).

**Pros**
- Closest to today's code, so migration is incremental.
- Easy to explain to users ("when Grab arrives in state approved, open `grab`").
- Timeouts and invalid-transition policies are explicit.
- Works with monolithic or segmented output.

**Cons**
- One instance = one tree, so fan-in (season pack → N items) needs bolt-on "shared child" rules.
- State machines explode combinatorially with optional phases.
- Each new app needs a hand-written machine.
- Re-runs within an attempt need special transition types.

### Model B — Object-centric event store plus trace projection (OCEL-inspired)

**Shape:**
- Ingest: normalise each webhook into an event with qualified E2O relations, and maintain O2O relations. Rules are "event type X relates to object types {…} by key extractors". Append to an event log (SQLite schema close to OCEL's relational format).
- Project: a projector per chosen case notion (e.g. `request`, `download`) walks the graph and emits spans. Lifecycle pairs (start/end activities per object) become spans. E2O/O2O edges that cross case boundaries become links. Projection runs on object terminal events plus a grace period, or incrementally per segment.

**Pros**
- Handles 1:N, N:1 and N:M natively.
- Late events are just new rows, and re-projection is possible.
- The log is replayable for debugging and for changing span schemas retroactively.
- Can export OCEL for real process-mining tools (PM4Py, Celonis-style analysis) as a bonus.
- A clear separation between "what happened" (log) and "how to show it" (projection).

**Cons**
- The most complex option, and the biggest departure from the current code.
- Projection semantics (when is a trace "done"? which object owns a span?) need careful definition.
- Storage grows unless compacted.
- Re-projection after emission creates duplicate spans in the backend, so you need an emit-once ledger.
- Harder for users to write rules for.

### Model C — Near-stateless deterministic-ID emitter (githubreceiver-style)

**Shape:** every span's IDs are pure functions of business keys:

```
trace = H(ns, workflow_key, attempt)
span  = H(ns, workflow_key, attempt, role, item_key)
```

Each event that *completes* something emits a complete span immediately: the end event carries, or can look up, the start time. Parents are referenced by computed ID even if not yet emitted. The root is emitted at the terminal event or by the sweeper. Minimal state:
- the dedup set;
- start timestamps of open phases;
- key aliases (download ID → media key);
- the attempt counter.

**Pros**
- Restart-safe and multi-instance-friendly.
- Late and out-of-order events attach without buffering.
- Links to prior attempts point to real spans.
- Proven in the upstream OTel Collector for webhook-sourced traces.
- Minimal memory.

**Cons**
- The trace is rootless or disconnected until the root arrives; Tempo warns about this.
- The W3C random flag must be 0, and samplers that assume randomness may behave oddly.
- Semantic-collision design is subtle: attempt and item discriminators must exist.
- Still needs *some* state (attempt numbering, aliases, start times), so it is "less state", not "no state".
- Duplicate emission is possible without a ledger.
- Fan-in still needs links, and the ID scheme must decide ownership.

### Comparison

| Criterion | A | B | C |
|---|---|---|---|
| Fan-in / N:M | Weak | Strong | Medium (links by computed ID) |
| Restart / HA | Medium (persisted state) | Strong (log is truth) | Strong |
| Late events after close | Needs grace period | Natural | Natural |
| Implementation effort from today | Low | High | Medium |
| Rule authoring for new apps | Medium | Harder (object model) | Easy for linear flows |
| Backend portability (Datadog 18 h etc.) | Via segment profile | Via projection choice | Via segment profile |
| Replay / schema evolution | Weak | Strong | Weak |

These are not mutually exclusive. A plausible combination: B's (or A's) correlation, C's ID scheme, retroactive emission, and segmented output profiles.

---

## 9. Open questions for the owner (not decided)

1. **Primary backend(s)?** If Datadog or another SaaS with a ≤24 h span-age limit is in scope, monolithic multi-day traces are off the table, and segmentation becomes a hard requirement, not just an option.
2. **What is "the trace"?**
   - one per user request;
   - one per media item;
   - one per acquisition attempt (today);
   - several per workflow, linked together.

   Which question must a single trace view answer?
3. **Is in-progress visibility required?** Should a download that is still running be visible in the trace UI, or are metrics and logs enough until completion? This decides between retroactive-only emission and marker spans.
4. **Deterministic IDs:** acceptable to clear the W3C random flag? Should the namespace be salted per installation? Which source-supplied IDs are trustworthy execution discriminators per app?
5. **Fan-out contract:** must a series or season request wait for *all* episodes before closing? Where does the "expected set" come from (Overseerr payload, Sonarr API poll, none)?
6. **Fan-in rendering:** for a season pack serving N items, should the download be a child of one item plus links from the others, or its own trace linked from all of them?
7. **Late events after terminal state:** how long is the grace period? Should a post-close event amend (deterministic IDs append to the old trace) or start a linked trace?
8. **Delivery semantics:** at-most-once (today, mark-before-process) or at-least-once with an emit-once ledger?
9. **Synthetic spans:** keep them, mark them, or replace gap spans with span attributes and events?
10. **Generic scope:** is the target "any webhook app via config" (needs a DSL: model A or C) or "a library others embed" (needs an object model: model B)? Is OCEL export a goal or only inspiration?
11. **Event signal:** should observation-only signals (stalls, approvals, manual interaction) move to OTel log-based events now, given the span-events API deprecation (§10)?
12. **Restart semantics:** is reconstructing the exact original root (needs ID control) a requirement, or is "rootless trace plus summary trace" acceptable?

---

## 10. Alternatives and complements to traces

- **Logs/events signal.** OTel is deprecating the *Span Events API* (`AddEvent`, `RecordException`) in favour of log-based events (OTEP 4430). Existing data and UIs keep working, and SDKs will offer a bridge back to span events.
  <https://opentelemetry.io/blog/2026/deprecating-span-events/>

  Log events with `trace_id`/`span_id` set are exported **immediately**, not at span end. This is the cleanest standard way to get in-progress visibility for long workflows. Emit `media.phase.changed` on every transition, correlated to the computed trace and span IDs. Logs also tolerate late arrival better in most backends.
- **Metrics.** Duration histograms per phase, in-flight gauges per phase, and attempt counters. `metrics.MetricSink` already does this. Metrics are the robust source for SLOs (time-to-available) because they do not depend on trace completeness. Exemplars can point to trace IDs. Caveat: duration observed at close time means "in flight for 3 days" is only visible through the gauge.
- **A raw event log as the source of truth** (model B), with traces, metrics and logs as derived views. This also enables re-derivation when the span schema changes.
- **Summary span pattern:** a single short span emitted at terminal time with `workflow.duration_ms`, `outcome` and links to segments. It is searchable in every backend regardless of trace-age limits.

---

## 11. Sources

- OTel overview (links): <https://opentelemetry.io/docs/specs/otel/overview/>
- OTel Trace API (links, timestamps, validity): <https://opentelemetry.io/docs/specs/otel/trace/api/>
- OTel Trace SDK (IdGenerator, OnEnd): <https://opentelemetry.io/docs/specs/otel/trace/sdk/>
- OTel messaging spans semconv: <https://opentelemetry.io/docs/specs/semconv/messaging/messaging-spans/>
- OTel CI/CD spans semconv: <https://opentelemetry.io/docs/specs/semconv/cicd/cicd-spans/>
- OTel blog, deprecating span events: <https://opentelemetry.io/blog/2026/deprecating-span-events/>
- Spec discussion on long-running spans: <https://github.com/open-telemetry/opentelemetry-specification/discussions/3732>
- W3C Trace Context Level 2: <https://www.w3.org/TR/trace-context-2/>
- Collector githubreceiver (deterministic IDs from webhooks): <https://pkg.go.dev/github.com/open-telemetry/opentelemetry-collector-contrib/receiver/githubreceiver>
- krzko/setup-telemetry: <https://github.com/krzko/setup-telemetry>
- Honeycomb buildevents: <https://github.com/honeycombio/buildevents>
- Tempo configuration: <https://grafana.com/docs/tempo/latest/configuration/>
- Tempo long-running traces: <https://grafana.com/docs/tempo/latest/troubleshooting/querying/long-running-traces/>
- Datadog APM troubleshooting (18 h window): <https://docs.datadoghq.com/tracing/troubleshooting/>
- Honeycomb, data troubleshooting and trace waterfall: <https://docs.honeycomb.io/troubleshoot/common-issues/data-in-honeycomb>, <https://docs.honeycomb.io/reference/honeycomb-ui/query/trace-waterfall>
- Honeycomb ingest timestamps: <https://www.honeycomb.io/blog/ingest-timestamps-debug-event-latency>
- Jaeger partial spans discussion: <https://github.com/orgs/jaegertracing/discussions/3628>
- Jaeger api_v3: <https://pkg.go.dev/github.com/jaegertracing/jaeger/proto-gen/api_v3>
- SigNoz large traces: <https://signoz.io/blog/traces-without-limits/>
- New Relic missing trace data: <https://docs.newrelic.com/docs/distributed-tracing/troubleshooting/missing-trace-data/>
- Sumo Logic tracing ingest: <https://www.sumologic.com/help/docs/apm/traces/tracing-ingest/>
- Coralogix large/long traces: <https://coralogix.com/docs/user-guides/data_exploration/spans/use-cases/large-and-long-traces/>
- Flink CEP: <https://nightlies.apache.org/flink/flink-docs-stable/docs/libs/cep/>
- Esper contexts: <https://esper.espertech.com/release-9.0.0/reference-esper/html/context.html>
- OCEL 2.0: <https://ocel-standard.org/>, <https://arxiv.org/abs/2403.01975>
- CloudEvents distributed tracing extension: <https://github.com/cloudevents/spec/blob/main/cloudevents/extensions/distributed-tracing.md>
- partial-span-processor: <https://pypi.org/project/partial-span-processor/>
- Embrace span snapshots: <https://www.cncf.io/blog/2024/06/14/why-embrace-created-span-snapshots-for-mobile-observability-with-opentelemetry/>

Items to verify empirically before relying on them:
- SigNoz and Jaeger (Cassandra/ES) handling of traces spanning several days;
- how Tempo, Jaeger and Grafana render links with an all-zero SpanID;
- details of Temporal's OTel interceptor span model.
