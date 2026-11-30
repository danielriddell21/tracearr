# Prototype comparison (D4 to D7)

Branch `exp/otel-sidecar-design`. Inputs: `docs/design/decisions.md`, `prototypes/SCORECARD.md`, and the eight `prototypes/*/RESULTS.md`.
All "verdicts" below are the **prototypes' own** conclusions. Nothing here is a decision; the owner decides.
Citations use the directory name, e.g. (corr-c) = `prototypes/corr-c/RESULTS.md`.

Caveat common to all: every prototype ran on one 4-vCPU VM, go1.27.1, and numbers are order-of-magnitude. The def-* prototypes cover the definition half only (raw delivery to `fixtures.Event`), so they never produced spans, and none was rendered in Tempo/Jaeger except corr-a, corr-c and longspan.

---

## D4. Correlation model: A (declarative state machine) vs C (hashed IDs)

### Scorecard

| Axis | corr-a | corr-c |
|---|---|---|
| Fixtures a-g | all pass | all pass |
| Restart after every event | pass (`TestFixturesRestartEveryEvent`) | d passes; per-event restart not stated |
| Engine LOC (excl. tests) | ~1.1k (def 221 + engine 864) + export 264 | 952 (+ rules 141, adapter 388) |
| Definition form | YAML, 79 (arr) + 78 (github) lines | Go struct literals, ~85 + ~55 lines (not user-editable) |
| Learnability (1-5) | 3 | 2 as built (3 with a YAML front-end) |
| IDs | pre-allocated at instance creation, persisted in gob | `H(ns, workflow, attempt)` / `H(ns, role, key)`, recomputable |
| Persisted state | one gob file: instances, key index, parked events, dedup, outbox | one JSON file: alias, start-times, attempt counter, dedup, item sets, parked phases |
| State write cost | whole file per event, ~128 us/event (92 us without) | whole file per event; ~30 us/event on MemStore, FileStore not benchmarked |
| Binary delta | +0.85 MB vs SDK hello-world | unverified (14.6 MB total, no baseline) |
| Tempo / Jaeger render | a, b, c, d, f clean: 0 orphans, real links | a, b, c, f, g clean; f shows duplicate grab-1 (re-emit amend) |
| Late root | not tested | self-heals in both backends |
| Multi-replica | not tested | IDs replica-safe; alias/start/attempt state is not; shared store lost updates (grab span emitted in ~43-51 of 150 trials) |
| Collector fit (D3) | with changes (storage ext, ticker, pdata) | with changes (Store iface, config shape, pdata) |
| Own verdict | build on it, with changes | build on it, with changes (take the ID scheme) |

### Options, evidence-backed

**A: declarative state machine** (corr-a)
- Pros: D8 bugs #1, #2, #3, #7 fall out of the model; root emitted once; no zero/missing link IDs; domain terms live in YAML (g has no media code); park-and-replay and fan-in (`children:`) handled; pass with a restart after every event.
- Cons: stateful, so state loss splits traces; spans emit on close so a 4-day request is invisible for 4 days; key routing by value can mis-route (two seasons of one series share a tvdb-bound instance); upgrade link is inferred from a closed instance, so the `quality_upgrade` reason is a guess; parking is event-level only (a `check_suite` before its CI span is silently skipped); `states:` is mostly decorative; settle windows and "all N children" need engine vocabulary; gob rewritten per event is O(state).

**C: near-stateless, hashed IDs** (corr-c)
- Pros: restart-safe IDs by construction; out-of-order terminal events and check_suite-before-CI are free; real link targets recomputed (`H(root, wf, attempt-1)`); a late root heals in both backends; nothing held open, so no long-span SDK problem; amend = re-emit.
- Cons: "near-stateless" holds only for IDs. The ablation table shows removing the alias breaks a-g (all fail), removing start-times breaks a-g (zero-length spans), removing the attempt counter breaks c. That is A's state in a different shape. Re-emit amends show as duplicate rows in Tempo/Jaeger. Root invisible until it closes (rootless children meanwhile). Rules are Go literals today. Concurrency on a shared FileStore loses updates (needs per-item keys or CAS; fix unverified).

**Both** (corr-a, corr-c): neither survives semantic key collisions (two seasons of one series; a reused downloadId or torrent hash) without the user picking execution-unique keys. Both emit via the SDK only through an `IDGenerator`/fake-parent trick; a Collector shell must use pdata (`ptrace`, tried by neither).

### Unverified (D4)
- `ptrace`/pdata emission and `storage` extension use in a real Collector (both).
- Hot restart under concurrency with a real KV and CAS (both). corr-a state size at scale ("a KV store would be needed; unmeasured").
- corr-c binary delta; FileStore benchmark; exporter-level secret-leak test (both: no dedicated "no secret in any attribute" test).
- Whether corr-a's YAML fits `confmap`.
- Radarr-first/Overseerr-lagging and import-before-SAB ordering fail in C even with all state; A's behaviour on those was not stated.

### Prototype verdicts
- corr-c: "Take C's ID scheme but not as a stateless model: pair it with a small explicit store (alias, start, attempt, dedup with TTL) with atomic per-key ops, and a YAML rule front-end." Its frontier says A and C converge; C's derived IDs are strictly better for restart and late links.
- corr-a: keep the data-driven definition, ID pre-allocation, park/replay, fan-in; add span-level parking, explicit key-conflict handling, a KV instead of gob, and pdata in the Collector shell. Decide D5 together with it.

---

## D5. Long-span strategies (longspan; also corr-a and corr-c on Tempo)

### Matrix (fixture f, 92.8 h real duration; clean run `tpa4pr`)

| Strategy | Visible in flight | Tree in backend | Duration shown | Dup-ID / search problems | Spans for f | Prototype view |
|---|---|---|---|---|---|---|
| `hold-open` (today) | no (exported on End); ended children arrive rootless (5 orphans) | 1 tree, root 92.8 h | correct | lost on crash; SaaS caps measured from start | 6 | simplest; fine for short workflows |
| `anchor` | yes (zero-length root at start) | 1 tree, late-root safe | trace 92.8 h; root span 0 s, real duration only on `<root>.complete` child | `rootDuration` queries wrong | 10 | **best default** |
| `upsert` (same span ID twice) | yes | tree, but 2 root copies in Jaeger; Tempo showed the stale `in_progress` copy | unreliable | backend-dependent which copy wins | 10 | not recommended |
| `linked` (segment per step, links) | yes | 6 separate traces | per-segment correct | search returns 6 hits per workflow; no cross-segment waterfall | 6 traces | robust for very long flows and SaaS caps |
| `events-only` (1 span at close; steps as span events; optional OTLP logs) | no | 1 span with events | correct | loses step waterfall; log path not sent to a log backend (unverified) | 1 (+logs) | fewest spans |

Also needed: a late `queue.issue` poll event requires a close grace, else lost (`TestCloseGraceNeededForLatePoll`); deterministic IDs need an ID hook the OTel Go API lacks (`ForcedIDGenerator`).

### Proposed config surface (longspan section 7, unchanged)

```yaml
traces:
  long_span:
    strategy: anchor        # hold-open | anchor | upsert | linked | events-only
    emit_after: 5m          # emit anchor/root when a workflow is older than this; 0 = immediately
    timestamps: source      # source | emit  (emit = arrival time, for age-capped SaaS backends)
    close_grace: 5m         # keep a workflow open this long after close for late events
    segment_over: 24h       # linked: also cut a segment when a step exceeds this
    ids: {salt: ""}         # deterministic IDs, stable across restart
    logs: false             # events-only: also emit OTLP log records with trace context
  overrides:                # per workflow/source
    - match: {workflow: github.pr}
      strategy: hold-open
```

### Backend behaviour that constrains the choice
- **Late root** is safe: both backends show the child as an orphan (Jaeger warns, Tempo does not) and heal when the root arrives (longspan, corr-c).
- **Duplicate span IDs** are never fully deduped: Tempo keeps both copies even when identical; Jaeger returns one copy for identical content but warns and keeps both for changed content (longspan, corr-c). So emit-once and amend logic must live in the emitter.
- **Vendor caps** (docs/search only, not tested): Datadog spans accepted up to 18 h in the past; New Relic/Sumo drop spans older than 24 h; Honeycomb, SigNoz, Grafana Cloud undocumented. Hence `timestamps: source|emit`.

### Unverified (D5)
- Ingest-to-searchable delay for old data in Tempo (between ~2 and ~12 min; not timed).
- Strategy 5's log path in a log backend; restart behaviour of the strategies (relies on deterministic IDs; fixture d out of scope); SaaS limits (none tested).
- Only fixtures a and f were run; b-e, g not attempted.

### Prototype verdict
anchor as default, with per-workflow override (e.g. hold-open for PR checks), source-vs-emit timestamps configurable, and the Tempo slack setting documented for users.

---

## D6. Definition model

### Scorecard

| Axis | yaml-expr (CEL) | yaml-expr (expr) | layered (YAML+expr, Starlark, WASM) | Starlark | OTTL |
|---|---|---|---|---|---|
| Fixtures | a-g definition level (c, d partial: correlation) | same, byte-identical Events to CEL on 68 deliveries | a-g at Event level | a-g **end to end** (own Starlark correlator, in-memory exporter) | a-g at Event level (d partial) |
| *arr sources LOC | 215 (+19 poll) | 215, same lines | 169 YAML + 27 `.star` | 292 over 8 files (incl. shared libs) | 194 (147 statements) |
| GitHub source LOC | 94 (+23 model) | same | 97 (+124 Go WASM plugin; preset variant 98) | 85 (+99 correlator) | 79 |
| Engine Go LOC | 1,579 incl. both engines + 174 throwaway emitter | | 1,114 (+49 cmd, +124 plugin) | 917 incl. 369 correlator host | 585 |
| Binary delta | +9.56 MB over YAML+def baseline (7 new modules) | +1.77 MB (0 new modules) | YAML+expr +3.66 vs hello; +1.08 Starlark; +3.61 wazero | +0.70 MB (1 module) | +8.1 MB (195-package graph) |
| Definition us/event | 47 (incl. 26 JSON) | 42 | 14-107 by source (L1); Starlark +23%; WASM auth 1.5-9.5 ms | 50-59 | 21-65 |
| Learnability (1-5) | 2.5 | 3 | 3 (L1), 1 beyond | 3 | 2 |
| Load-time errors | file:line:col + YAML path, all errors in one pass; typo'd field paths only at run time | same | good for syntax/unknown field; misspelt function compiles, fails at run time | real tracebacks with columns; Go-side shape errors have no position | quote statement + column, no file/line; missing payload key silently nil |
| Sandbox | CostLimit (not stress-tested) | MemoryBudget, no step limit seen | Starlark: step limit, **no memory cap**; wazero: timeout, page cap | step limit, no IO, no memory/wall-clock bound | n/a (no loops) |
| Fan-out 1:N | `for_each` or repeated keys | same | expr `for_each`; repeated keys | repeated keys; correlator fans out | **no stock support**; `explode` hack relies on an internal leak; repeated keys avoid it |
| Hot reload | yes, atomic, tested under `-race` | same | not tested | not tested | not tested |
| Collector fit | with changes; CEL protobuf deps may collide | with changes | with changes | with changes | **yes** for statements (paste into `transformprocessor`); custom funcs need a custom build |
| Own verdict | choose expr unless CEL's static types/familiarity are wanted | **build on it, with changes** | build layer 1 + more auth presets; Starlark optional build tag; drop WASM | yes for source decoding as YAML skeleton + `handle()`; **not** for correlation | only if committing to a Collector receiver (D3); otherwise hard to justify |

### Options, evidence-backed

**YAML + expression leaves** (def-yaml-expr)
- Pros: one schema for all *arr sources, SAB, NZBGet, poll and GitHub with no media code; typed auth presets (bearer, basic, any-header HMAC, timestamped, standard-webhooks; empty-secret is an explicit policy, default reject, versus today's silent skip); allow-list redaction; engine choice reversible (only 56 of 371 YAML lines differ between CEL and expr; structure 100% shared).
- Cons: a missing required field aborts the whole delivery (optional fields need `?.`/`.?` everywhere); no payload schema so field typos are runtime errors; no cross-file reuse (SAB and NZBGet near-copies); YAML quoting hazards (CEL `.?` unquoted in a flow map is a parse error); long ternaries strain a scalar.
- CEL vs expr: expr is ~5x smaller (+1.77 vs +9.56 MB), 0 vs 7 new modules, 7.5 vs 17 ms compile; CEL has stronger static types, `CostLimit` and wider familiarity, but "found no bugs expr missed" because `body` is dynamic.

**Layered** (def-layered)
- Pros: layer 1 alone expressed every fixture; hatches are build-tag removable; one shared normaliser.
- Cons: both hatches were unnecessary on every fixture. WASM is the worst fit (+3.6 MB runtime, 4.7 MB Go-built plugin, 1.8 s cold compile, 15x to 90x slower than the preset). Starlark was ~15 expr lines vs 27 Starlark for the queue poll, +23% per event. Rules are first-match-wins, so a broad `when` silently shadows later rules.

**Starlark** (def-starlark)
- Pros: smallest, clearest control flow (7-53 lines per source); strong sandbox story; best stack traces; pack unit tests trivial (`TestPackUnit`); cheap (+0.7 MB, ~50 us).
- Cons: needs programmer skills; no `%02d`/`try`/`while`; typos in key names silent until correlation; no memory/wall-clock bound; no schema; correlation in Starlark works but is fragile (author owns persistence, ~6x the cost of the definition step, recursion-off forced a rewrite).

**OTTL** (def-ottl)
- Pros: stable `pkg/ottl` v1.5.0; statements are portable to `transformprocessor`; good load-time errors; `Secret()` keeps secrets out of statement text.
- Cons: +8.1 MB; no variables or macros (150+ char lines); no 1:N, no state, no loops, so no correlation or polling; silent nil on typo'd paths; lambdas (`MapEach`) gated alpha; errors have no file/line and target Collector operators, not homelab users. Needs a custom OTTL function set (`Secret`, `VerifyHMAC`, `SecureEquals`).

### Unverified (D6)
- Everything span-side for the four def-* prototypes (no backend render, parents/timestamps/links/status not asserted; "pass" means Events only).
- Stock `transformprocessor` behaviour with the `explode` editor; a real Collector build for OTTL, CEL, or `webhookeventreceiver` (all packs-in-Collector claims are from READMEs).
- CEL cost limits and expr `MemoryBudget` stress tests; Starlark allocation bomb; wall-clock cancel; CEL env-cache growth over many reloads.
- TinyGo WASM size (100-200 KB estimate); confmap fit of YAML packs; polling (outbound fetch, cursors) not designed.
- Binary baselines differ across prototypes (no OTel SDK in the def-* modules), so the size figures are not directly comparable.

### Prototype verdicts
- def-yaml-expr: YAML shape with **expr** leaves; add a per-leaf optional/on-error policy, shared includes, decide the TraceModel seam with the D4 winner, decide whether polling is in scope.
- def-layered: layer 1 (YAML+expr) plus growing auth presets; Starlark as optional build tag; drop WASM; compile with a known function set; add includes.
- def-starlark: YAML skeleton with Starlark `handle()` for payload-to-Event; keep correlation declarative.
- def-ottl: only if D3's Collector receiver is committed to; do the 1:N split in Go; otherwise layered YAML+expr.
- Net: three of four converge on YAML + expr as the base; they differ on the escape hatch (Starlark vs none) and on whether OTTL compatibility matters.

---

## D7. Network capture: tap vs eBPF (netcap)

### Scorecard

| Axis | HTTP tap (reverse / forward / sidecar / transparent) | eBPF (OBI / Beyla) |
|---|---|---|
| Fixture h | pass (`TestFixtureH_NetworkArrGrab`); also run live in Docker, 8 exchanges identical across the 3 verified modes | not run |
| Runs here | yes; Docker anywhere | **no**: both images exit at startup, kernel lacks `CONFIG_KPROBES` (BTF is present) |
| Body capture (`nzo_ids`, request body, query) | yes | unverified; docs show request-scoped header enrichment, response-body support is the open question |
| Latency | +0.3 ms p50, +0.5-1 ms p95 on loopback links; rules+scrub 135 us/exchange, off the request path | unmeasured |
| Binary / deps | 7.5 MB static, 0 deps beyond std lib | unmeasured |
| Failure mode | in the request path, **not fail-open** | out of path |
| HTTPS | opaque via CONNECT unless the tap terminates TLS | unverified |
| Rules | Go regex+extract, 496 LOC, not user-editable; fragile (`output=xml` loses `download.id`; `mode` in multipart body gives no event) | n/a |
| Secrets | pass (events, evidence, live logs grep = 0; nested indexer `apikey` inside SAB `name=` needs recursive scrubbing) | n/a |
| Learnability (1-5) | 2 deploy, 1 for writing rules | n/a |
| Collector fit | with changes (rules need declarative form or OTTL) | n/a |

### Options
- **Tap**: Pros: portable, cheap, sees bodies, only way to see SAB/NZBGet/Prowlarr (no webhooks), exact latencies and failures (403, `status:false`). Cons: apps must be re-pointed (the *arr proxy setting is in the UI, not env); sidecar mode loses source identity (`localhost`); transparent mode unverified (`NET_ADMIN`, no iptables in image); join depends on a Sonarr queue poll the tap does not control (binding arrives ~6 min after grab); poll-diff state not persisted, so a restart re-emits history; NZBGet rule only synthetic-tested.
- **eBPF**: Pros (docs only): no re-pointing, out of the request path. Cons: unproven here, and per research 07 not a baseline path (Unraid kernels reportedly lack BTF; this VM lacks kprobes).
- **What the tap cannot replace**: Sonarr's Grab payload semantics (release, indexer, custom formats, `isUpgrade`), import/upgrade events (on disk, never on the wire), and HTTPS-only deployments.

### Unverified (D7)
Entire eBPF body-capture question (needs a kprobe-enabled kernel: run `ebpf/run.sh`, then fixture h with `OTEL_EBPF_OPEN_PORT`); transparent REDIRECT mode; NZBGet against real traffic; tap spans in Tempo/Jaeger; fail-open behaviour; HTTPS termination.

### Prototype verdict
Build the tap only as a **supplementary** source, not the primary one; webhooks stay primary for *arr semantics. Rules need a declarative form, join state must be persisted. Do not assume eBPF.

---

## Cross-cutting findings

1. **Tempo search and old timestamps (D8 #16, now bounded).** Fetch by ID always works. With default config, search missed fixtures aged 9-27 days in every window (corr-a, corr-c). corr-c's age sweep: found at 1/6/24/48 h, not at 72 h+; longspan's shared Tempo did not find 3 h-old data. A private Tempo with `ingestion_time_range_slack: 336h` found everything after minutes (flush delay, 2-12 min, untimed). The search time range filters on span time, not ingest time; max range 168 h (`7d` is a 400). The two default-config observations (48 h found vs 3 h not found) are inconsistent and the cause is unverified (corr-c did not change config). Jaeger v3 search found old traces immediately but always needs a time range.
2. **Stable IDs: SDK vs raw OTLP.** The OTel Go SDK cannot start a span with a chosen span ID. Workarounds: a custom `IDGenerator` reading IDs from the Start context plus a fake remote parent `SpanContext` (corr-a, longspan `ForcedIDGenerator`), which marks every child "parent is remote" in OTLP (cosmetic). corr-c bypassed the TracerProvider with a `ReadOnlySpan` stub. Raw OTLP/pdata needs none of it and is what the Collector shell must use anyway. The Collector `ptrace` path was never actually built.
3. **State is unavoidable** (corr-a, corr-c, longspan): alias key index, start times, attempt counter, dedup with TTL, parked events. Whole-file rewrite per event is the current store everywhere (gob, JSON, `state.json`); it is O(state) and, shared between engines, loses updates (corr-c). Dedup sets never expire in corr-c and def-starlark (same as D8 #5).
4. **Backend duplicate handling.** No backend dedups changed-content duplicates; Tempo keeps identical duplicates too. Amend-by-re-emit (corr-c f) and `upsert` therefore show doubled rows.
5. **Late root is safe, rootless children are visible** in both backends; Jaeger warns, Tempo is silent.
6. **New data-shape gotchas** (not in research docs):
   - The Radarr queue poll arrives after the span has already failed, so spans need a settle/close grace (corr-a, longspan); hold-open `AddEvent` on an ended span is a no-op.
   - `isUpgrade` is absent on Grab (D8 #14), so upgrade links cannot depend on it; the T2 root attribute exists only once the import arrives (corr-c).
   - NZBGet joins via Sonarr's `drone` GUID (def-starlark, def-yaml-expr, matching D8 #13).
   - `download.bytes_downloaded` is expected on the failed download span but no payload field carries it (def-layered).
   - JSON numbers decode as floats: ids need `int()`/`String(Int(x))`; CEL `format()` has no `%02d`, so all engines need a host `fmt`/`pad2` helper for `S02E05`.
   - GitHub PR-to-deploy join needs two key names (`vcs.sha` and `vcs.merge_sha`) plus a link rule; a shared key name would merge the traces (def-yaml-expr); def-layered instead emits the merge SHA as a second `vcs.sha` key.
   - SAB's nested indexer `apikey` sits inside the `name=` query value; scrubbing must recurse (netcap).
   - Fixture h's join needs the Sonarr queue poll, not the SAB addfile response alone (netcap).
7. **Fan-out convention converged:** all prototypes chose one Grab Event with N repeated `media.episode` keys; the correlator closes the grab when all N are imported. Only the f queue poll needs a real 1:N.
8. **Secrets:** every prototype strips by allow-list, but only def-yaml-expr, def-layered, def-ottl and netcap have a leak-scan test over events; corr-a and corr-c have none at the exporter level. No test covers raw payload leakage past the allow-list.
9. **Prior prototype work was untested:** def-ottl's inherited packs never parsed (YAML flow lists with quotes).
10. **Seam ambiguity:** def-yaml-expr's `TraceModel` (join keys, `links`, span names) overlaps with D4's correlator config; the key-join emitter there is not D4.
11. **D8 bug coverage:** D4 prototypes fix #1, #2, #3, #7 by construction; #4 (no HMAC on Sonarr/Radarr) is addressed only by auth presets (bearer/basic) in def-yaml-expr, not by any signature; #5 and #13-#16 are confirmed or worked around, not fixed. Not re-reproduced from main.

---

## Decisions needed from owner

1. **D4 correlation foundation.** Which base should be built?
   - (a) A: declarative state machine, with its stored IDs.
   - (b) C's hashed-ID scheme plus an explicit store (alias, start, attempt, dedup with TTL) and a YAML rule front-end (both prototypes lean this way).
   - (c) Keep A and C as parallel experiments until the Collector shell is tried.
2. **State store and HA.** What is acceptable for correlation state?
   - (a) Single process with one local file, no HA (homelab default).
   - (b) A KV with atomic per-key ops (e.g. embedded Bolt/Badger), single replica.
   - (c) Shared external KV or the Collector `storage` extension, multi-replica supported.
3. **D5 default long-span strategy.**
   - (a) `anchor` (prototype pick: visible immediately, root span 0 s plus a `.complete` child).
   - (b) `hold-open` (simplest, invisible until the end).
   - (c) `linked` (segments, best for SaaS age caps, fragmented search).
   - (d) Ship the full set (`events-only` too) behind the proposed `traces.long_span` config, `upsert` excluded.
4. **Timestamp policy for old data.** What should the default be?
   - (a) `timestamps: source` always (accurate, depends on Tempo slack and SaaS age limits).
   - (b) `timestamps: emit` for SaaS backends, `source` otherwise, chosen by the user.
   - (c) Source time, with a documented Tempo `ingestion_time_range_slack` requirement.
5. **Is search on traces older than ~2-3 days a requirement?**
   - (a) Yes: document the Tempo slack config as mandatory.
   - (b) No: fetch-by-ID (exemplars, links) is enough.
6. **Visibility of a still-open workflow.** What is acceptable while a request is in flight?
   - (a) Rootless children until close.
   - (b) Anchor/placeholder root exported early (needs duplicate-ID or `.complete` handling).
   - (c) Nothing exported until close.
7. **D6 expression engine (if YAML+expr).**
   - (a) expr (+1.77 MB, 0 new modules; prototype pick).
   - (b) CEL (+9.56 MB, 7 modules, stronger static types, familiarity).
   - (c) Support both behind the 48-line `Engine` interface (cost: two sets of expressions to test).
8. **D6 definition model and escape hatch.**
   - (a) YAML + expr only, with a growing auth preset list.
   - (b) YAML + expr plus optional Starlark `handle()` behind a build tag.
   - (c) OTTL-compatible statements, tied to committing to a Collector receiver.
   - (d) Starlark for all sources.
9. **Who authors packs?** Homelab users editing YAML, or developers shipping packs? (Decides whether Starlark's programmer-level skills and OTTL's learning curve are acceptable.)
   - (a) Homelab users, no programming assumed.
   - (b) Mixed: curated packs by maintainers, light edits by users.
   - (c) Developers only.
10. **Missing-field policy and pack reuse (D6).**
    - (a) Abort the delivery on a missing required field (current prototype behaviour).
    - (b) Omit the leaf and continue with a warning, with a per-leaf `required` flag.
    - And for sharing logic: (c) `include`/`extends`, (d) a `vars` library, or (e) host functions only.
11. **Polling in scope?** Should sources be able to pull (the Radarr queue poll, Prowlarr)?
    - (a) Yes, with outbound fetch, permissions and persisted cursors designed.
    - (b) No: polls are fed by a separate host component.
    - (c) Defer.
12. **TraceModel seam.** Where do join keys, `links` and span-name expressions live?
    - (a) In the source definition (D6).
    - (b) Entirely in the D4 correlator config.
13. **D7 network capture scope.**
    - (a) Supplementary tap shipped alongside webhooks (netcap's pick), HTTP-only.
    - (b) Same, plus TLS termination support.
    - (c) Drop network capture from the first release.
    - (d) Hold until someone runs the eBPF spike on a kprobe-enabled kernel.
14. **Collector shell (D3) priority.** How soon must the Collector receiver be real, given every prototype is "with changes" and pdata emission was never tried?
    - (a) First-class from the start (favours OTTL compatibility and pdata emit).
    - (b) After the standalone binary is solid.
    - (c) Design for it, but a spike is not needed yet.
15. **Upgrade link semantics.** May the correlator guess "upgrade" from a new grab after a closed instance, or should the link reason be neutral (`media.attempt` only), given `isUpgrade` is absent on Grab?
    - (a) Guess (current A/C behaviour).
    - (b) Neutral until the import confirms.
16. **Key collisions (two seasons of one series, reused downloadId).** Who owns the fix?
    - (a) The user picks execution-unique keys per source.
    - (b) The engine adds a request id or season to the default key set.
    - (c) Accept the collision as a documented limitation.
