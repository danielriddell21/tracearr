# breadcrumb: draft architecture

Status: DRAFT. Branch `exp/otel-sidecar-design`. "breadcrumb" is a working name (D22), not final.
Authority: `docs/design/decisions.md` (D1-D22). Evidence: `docs/design/prototype-comparison.md` and `prototypes/*/RESULTS.md`.
This document records no new decisions. Anything undecided is marked **OPEN** with its options. Shapes shown for prototype-derived pieces
(YAML keys, Go signatures) are sketches taken from the prototypes, not committed APIs.

## 1. Goals and non-goals

Goals
- Turn events from any webhook/event-emitting app into correlated OTel traces (D1). *arr is one source pack.
- One shared Go core, two shells: standalone binary now, Collector receiver later (D3, D17).
- Sources are data, not code: YAML + expressions, optional Starlark, no WASM (D6). Mixed authorship (D13).
- Join keys, links and span names live in the source definition (D16); pack authors define execution-unique keys (D20).
- Survive restart without splitting traces or producing zero-length spans (fixture d; D8 bugs 1, 2).
- Long-running workflows (days) exportable under four selectable strategies (D5).
- Pollers (D15) and a supplementary HTTP tap (D7) as additional ingress.

Non-goals
- No eBPF capture (D7). No HTTPS interception requirement (HTTP only; TLS termination is OPEN, see 17).
- No WASM plugins (D6). No `upsert` long-span strategy (D5).
- No HA / multiple concurrent instances now (D12); only the door is left open.
- No Collector-receiver spike now (D17); the core is merely kept Collector-friendly.
- No first-party support for non-*arr packs (D21); the engine stays generic, other packs are community-maintained.
- No separate fixes to main-branch bugs (D8); section 15 lists which the redesign removes by construction.
- Metrics (current RED metrics) carry-over is OPEN (17).

## 2. Component diagram

```mermaid
flowchart LR
  WH[Webhook receiver] --> AUTH[Auth presets]
  PL[Pollers + cursors] --> DEC
  TAP[HTTP proxy tap] --> DEC
  AUTH --> DEC[Decode / route / for_each]
  DEC <--> EXP[expr or CEL via Engine iface]
  DEC -.-> STAR[Starlark hook, optional]
  DEC --> MFP[Missing-field policy D14 + redaction] --> EV([Normalised Event])
  EV --> CORR[Correlator interface: A / A+hash / C]
  CORR <--> KV[(KV iface, bbolt default)]
  CORR --> LS[Long-span strategy layer] --> OB[(Outbox, same tx)] --> EXPT[OTLP exporter]
```

Shells (D3): the diagram above is the shared core. `cmd/breadcrumb` (standalone) wires ingress, config and exporter around it.
A Collector receiver would wrap the same core (ingress via `confighttp`, state via a storage extension, output via `ptrace`); it is
designed for, not spiked (D17).

Per delivery: auth, decode, route, expressions, redact, `Event`; then one KV transaction in which the correlator updates state, the strategy layer
turns lifecycle moments into span records, and those go to an outbox; the exporter drains it (a crash re-exports instead of losing spans).

## 3. Ingress

| Ingress | Role | Notes (evidence) |
|---|---|---|
| Webhook receiver | Primary for *arr semantics | One HTTP server; path per source (`/webhook/<source>`); body cap; auth preset per source. |
| Pollers (D15) | Outbound fetch for data apps do not push (Radarr/Sonarr queue, Prowlarr history) | Credentials from env; cursor persisted in the KV; pagination and equal-timestamp handling are pack/poller concerns. Polling shape is only prototyped at the definition level (`kind: poll`, `for_each`); the scheduler and cursor design are new work (def-yaml-expr: "polling not designed"). |
| HTTP proxy tap (D7) | Supplementary, HTTP only | Reverse and forward modes proved out; transparent mode unverified. Sees SAB/NZBGet traffic that has no webhooks. Not fail-open: it sits in the request path (netcap). |

Tap rules must become declarative (netcap) and feed the same `Event` pipeline; poll-diff state must be persisted. Rule format: OPEN (17).

## 4. Pack runtime

- **Pack** = YAML documents: a `Source` per ingress (auth, decode, events with match/type/id/keys/attrs/for_each) and the trace-shape
  rules (D16, see section 8). Prototype shape: def-yaml-expr.
- **Expression engine (D11):** both `expr` and CEL behind one `Engine` interface (`Compile(src, decls, want) -> Program`; `Eval(vars)`).
  Cost: two expression dialects to test; the prototype measured 56 of 371 pack lines differing between them. Built-in packs
  ship in one dialect (which one: OPEN, see 17). Host helpers are needed in both (e.g. zero-padded `S02E05`, `int()` for JSON floats).
- **Optional Starlark (D6):** a per-rule `handle()` hook behind a build tag, for payload-to-Event only; correlation stays declarative
  (def-starlark). Known gaps carried as risks: no memory or wall-clock bound.
- **Auth presets:** `bearer`, `basic`, configurable `hmac` (header, encoding, prefix, algorithm, signed content), `standard-webhooks`,
  `none`; empty-secret is an explicit policy (default reject).
  Secrets come from env references only (section 10).
- **Missing-field policy (D14):** a leaf that fails to evaluate is skipped, a warning is logged, the event continues. A per-field
  `required: true` drops the event (and warns). Implementation consequence: leaf evaluation is per-field with its own error
  handling (the prototype aborted the whole delivery; def-yaml-expr con).
- **Redaction:** attributes are an allow-list per event rule; `Raw` payload is debug-only and never exported.
- **Load-time diagnostics:** `file:line:col` + YAML path, all errors in one pass (def-yaml-expr). Typos in payload field paths are
  only detectable at run time; the warning in D14 is how they surface.
- **Hot reload** (atomic swap, tested under `-race` in the prototype) and **pack reuse** (`include`/`extends`/`vars`; SAB and NZBGet are near-copies) are OPEN (17).

## 5. Normalised Event

The only thing that crosses from pack runtime to correlator (prototype contract, `corr-a/contract`):

```go
type Key struct{ Name, Value string }
type Event struct {
    Source, Type string        // "radarr", "radarr.grab" (namespaced; correlator config matches on Type)
    Time  time.Time            // SOURCE time (D18)
    ID    string               // dedup identity; "" = no dedup
    Keys  []Key                // join keys; names may repeat (season pack: many media.episode)
    Attrs map[string]any       // allow-listed + redacted: string|bool|int64|float64|[]string
    Raw   []byte               // debug/replay only, never exported
}
```

Fan-out convention (all prototypes): one Grab Event with N repeated `media.episode` keys; per-episode imports via `for_each`.

## 6. Correlator (D4 is OPEN: designed behind an interface)

State of the decision (D4): A (declarative state machine, stored IDs) and C (hashed IDs + explicit store) are kept as parallel tracks.
The owner is choosing between **A**, **A + C's hashed IDs**, and **C**. The architecture must not depend on the answer.

### 6.1 The seam

The correlator is a pure function of (Event, state-in-transaction) -> span records. It owns no I/O except the KV transaction it is given
and the strategy hooks.

```go
// Correlator consumes Events and produces span records. One call = one serializable KV transaction.
type Correlator interface {
    Name() string
    Handle(tx kv.Tx, ev Event, now time.Time, out Emitter, warn Warner) error
    Advance(tx kv.Tx, now time.Time, out Emitter) error   // clock-driven work (settle windows, idle timeouts, TTL sweep)
}

// Emitter is what a correlator calls at the three lifecycle moments; the long-span strategy implements it (section 7).
type Strategy interface {
    Name() string
    RootOpen(tx kv.Tx, root SpanRec) []SpanRec
    Step(tx kv.Tx, s SpanRec) []SpanRec
    RootClose(tx kv.Tx, root SpanRec) []SpanRec
}
```

`SpanRec` is one complete span with explicit hex trace/span/parent IDs, kind, start/end, status, attrs, events, links. It is the only
thing a correlator emits (corr-bakeoff `core.SpanRec`). Both prototype models already run behind exactly this seam, and 96 strategy runs
passed across both.

What the seam deliberately does NOT fix: how IDs are produced (random-and-stored vs hashed), how the correlation config looks, and
whether `Advance` is needed (A needs a ticker; C does not; C's implementation may make it a no-op).

### 6.2 How each option plugs in

| | Option A | Option A + C's hashed IDs | Option C |
|---|---|---|---|
| Correlator impl | state-machine `Handle` (instances, key index, parked events, `Advance` for settle/idle) | same engine; the `IDSource` below returns hashes of the instance identity instead of random stored IDs | rule engine (`on/has/via/ops`); IDs derived, small alias/start/attempt/dedup store |
| ID source | `IDSource` = random, allocated at instance creation, persisted | `IDSource` = `H(ns, instance-identity, attempt)`; recomputable. **Untested** in the prototypes (corr-bakeoff: "IDs could be hashed from the instance ID in A; untested") | built in: `H(ns, workflow, attempt)` / `H(ns, role, key)`; TTL pruning needs an epoch in the hash |
| Correlation config in pack (D16) | `workflows:` (instance_keys, attempt, spans, transitions) | same as A | `rules:` (workflow templates, ops) |
| Needs `Advance` | yes (wall-clock ticker, settle windows) | yes | no (re-emits same span ID on amend) |
| Parking out-of-order events | generic (event-level) | generic | closed phases only; `root.close` cannot be parked (bakeoff failure 1) |

Shared plug points (switching is an impl + config change, not a rewrite):

```go
type IDSource interface {   // A: random+persist; A+hash and C: hashing
    Trace(tx kv.Tx, identity string, attempt int) TraceID
    Span(tx kv.Tx, t TraceID, role, key string, attempt int) SpanID
}
type Factory func(cfg yaml.Node, ids IDSource, st Strategy, s kv.Store) (Correlator, error)
var Registry = map[string]Factory{"a": newA, "a+hash": newAHash, "c": newC} // unchosen ones get deleted
```

Pack impact: Event contract, auth, keys/attrs, span names and links (D16) are identical under all three; only the correlation section differs
(A `workflows:` vs C `rules:`). Whether `correlator:` is a pack key or global setting: OPEN (17).

### 6.3 Properties common to every option

State in the KV, one transaction per event, outbox in the same transaction; dedup by `Event.ID` with TTL (janitor inside the transaction);
D19 neutral `new_attempt` label until an import confirms; D20 collisions are the pack author's to solve in every option (bakeoff: A 7 diff
lines vs C 19 for the two-seasons fix); D14 "skip, warn, continue" must hold (A degraded silently on a missing required key, C dropped with
a warning).

### 6.4 State behind a KV interface (D12)

Single instance now; embedded bbolt default; HA (multiple concurrent instances) is a door left open, not a feature.

```go
package kv
type Tx interface {
    Get(k string) ([]byte, bool)
    Put(k string, v []byte)
    Del(k string)
    Scan(prefix string, fn func(k string, v []byte) bool)
}
type Store interface {
    Update(fn func(Tx) error) error   // MUST be atomic and serializable
    Close() error
    Usage() (keys int, bytes int64)
}
```

Implementations: `Mem` (tests), `Bolt` (default, bbolt v1.5.0). A future shared backend (Redis MULTI, Postgres, etcd txn) only needs
these four methods plus serializable `Update`. Without serializable transactions, concurrent same-key events lose updates (negative
control: A 73/100, C 0/100 complete). Collector `file_storage` is bbolt underneath, so it fits the same shape (03-feasibility), with the
caveat that only `file_storage` implements the `Walker` needed for rehydrate/scan.

## 7. Long-span strategy layer (D5)

Sits between correlator and exporter. All four strategies behind `Strategy` (6.1); chosen by config, overridable per workflow.

| Strategy | Emission | Use |
|---|---|---|
| `anchor` | zero-length root at open; steps as they end; `<root>.complete` child with real duration at close | prototype's suggested default; **default choice is OPEN** (17) |
| `hold-open` | steps and root exported as they end; root at close; live state lives in the KV, not an SDK span | short workflows (e.g. PR checks) |
| `linked` | anchor; each step its own trace with a link to the root; summary links all segments | very long flows, SaaS age caps |
| `events-only` | one root span at close; steps become span events; optional OTLP logs | fewest spans |

Config surface (longspan section 7, minus `upsert`):

```yaml
traces:
  long_span:
    strategy: anchor          # anchor | hold-open | linked | events-only
    close_grace: 5m           # late evidence (queue poll) arrives after close; also emit_after, segment_over (linked), ids.salt, logs
  overrides:
    - match: {workflow: github.pr}
      strategy: hold-open
```

Known interaction (D19 x D5): under `anchor`/`linked` an exported anchor cannot be amended, so a backend shows two links to the prior attempt
(neutral on the anchor, final on `.complete`); presentation OPEN (17). Anchor root duration is 0 s (real duration on `.complete`). Tempo and Jaeger
never dedup duplicate span IDs, so amend/re-emit logic lives in the emitter.

## 8. Pack format sketch (D16, D20)

One *arr example (Radarr), modelled on def-yaml-expr and corr-bakeoff packs. Join keys, links and span names are in the **source
definition** (D16); the author picks execution-unique keys (D20). The correlation block shown is option A's shape for illustration;
under C the same facts appear as `rules:` (OPEN, D4).

```yaml
apiVersion: breadcrumb/v1alpha1        # prototypes used tracearr.dev/...; group name OPEN with the product name (D22)
kind: Source
metadata: { name: radarr }
spec:
  ingress: { kind: webhook, path: /webhook/radarr }
  auth: { preset: basic, username_env: ARR_USER, password_env: ARR_PASS }   # *arr apps offer Basic only
  decode: json
  vars:
    protocol: "(body.downloadClientType ?? '') in ['SABnzbd','Nzbget'] ? 'usenet' : 'torrent'"
  events:
    - { name: ignore, match: "body.eventType not in ['Grab','Download']", drop: true }
    - name: grab
      match: "body.eventType == 'Grab'"
      type: radarr.grab
      id: "radarr:grab:{{ body.downloadId }}"
      keys:                                   # join keys (D16); author-defined uniqueness (D20)
        media.tmdb: body.movie.tmdbId
        download.id: { expr: body.downloadId, required: true }   # D14: missing -> drop + warn
      attrs:                                  # allow-list; missing leaf -> skipped + warned (D14)
        media.title: "body.movie.title"
        media.indexer: body.release?.indexer
        media.protocol: vars.protocol
    - name: import
      match: "body.eventType == 'Download'"
      type: radarr.import
      id: "radarr:import:{{ body.downloadId }}:{{ body.movieFile.id }}"
      keys: { media.tmdb: body.movie.tmdbId, download.id: body.downloadId }
      attrs: { media.import_path: body.movieFile.path, media.is_upgrade: body.isUpgrade }
---
kind: TraceModel                              # D16: lives with the source definition, not in global config
metadata: { name: arr }
spec:
  join_keys: [media.tmdb, media.tvdb, download.id]
  links:                                      # cross-trace links (GitHub pack: from vcs.sha to vcs.merge_sha)
    - { from: media.attempt-1, to: media.attempt, reason: new_attempt }   # D19: neutral label
  spans:
    - { when: "event.type in ['overseerr.request.pending']", root: true, name: media.request, kind: SERVER }
    - { when: "event.type in ['radarr.grab','sonarr.grab']", name: "{{ event.type }}", kind: CLIENT }
    - { when: "event.type endsWith '.import'", name: "{{ event.type }}", kind: INTERNAL }
```

Notes: queue polls use `ingress: { kind: poll, path: "GET /api/v3/queue" }` with `for_each`. A key shared by two traces (GitHub PR vs deploy) needs two key
names plus a link rule or they merge. The TraceModel vs correlator-config overlap must be reconciled once D4 is chosen: OPEN (17).

## 9. Config file sketch (runtime, not pack)

```yaml
server:   { listen: "0.0.0.0:8080", max_body: 1MiB }
packs:    { dir: /etc/breadcrumb/packs }                        # reload: OPEN
state:    { backend: bolt, path: /var/lib/breadcrumb/state.db } # memory | bolt; shared backend later (D12)
correlation: { model: <a | a+hash | c>, dedup_ttl: 14d, closed_retention: 14d }   # model: OPEN (D4)
traces:   { long_span: { strategy: anchor } }                   # section 7
timestamps: { mode: source }                                    # D18
sources:  { radarr: { enabled: true, base_url: http://radarr:7878, auth_env: {user: ARR_USER, pass: ARR_PASS}, poll: { interval: 30s } } }
tap:      { enabled: false, mode: reverse, upstreams: { sab: "http://sab:8080" } }   # D7
exporter: { otlp: { endpoint: otel-collector:4317, protocol: grpc, headers_env: OTLP_HEADERS } }
```

All secrets are `*_env` references (section 10).

## 10. Security

- Secrets only via environment (`*_env`); never inline in pack or config; never in attributes. Packs carry env-var names, not values.
- Auth per source via presets; default reject on empty secret (explicit `skip` policy opt-in). Sonarr/Radarr cannot sign
  webhooks (Basic only), so those packs use `basic`/`bearer`; this is documented, not a HMAC.
- Redaction is allow-list by default (only listed attrs leave the process); `Raw` never exported.
- Tap scrubbing: header/query/body allow-list extraction, recursive URL scrubbing (SAB nests the indexer `apikey` inside the `name=`
  query value), taint check; scrub runs off the request path. A leak-scan test over every exported attribute, including at the exporter
  level, is required (no prototype had one for the correlators).
- Expression/Starlark sandboxes: CEL `CostLimit`, expr `MemoryBudget` (not stress-tested); Starlark has a step limit, no memory cap. A pack is code the user chooses to run (D21).

## 11. Timestamps (D18) and persistence/restart

Timestamps: span times use **source time** (`Event.Time`), not arrival time. For old-trace search, Tempo needs
`ingestion_time_range_slack` (tested with 336h; default config missed 3 h to 27 d old data in search, though fetch-by-ID always
works). Document it in the user guide. Tempo's search range filters on span time, max 168 h. SaaS backends with ingest age caps
(Datadog 18 h, New Relic/Sumo 24 h; docs only, untested) are the reason the longspan prototype had a `timestamps: source|emit`
switch; whether to ship that switch is OPEN (17), since D18 chose source time.

Persistence and restart:
- All correlation state, dedup, parked events, poller cursors and the outbox live in the KV; nothing authoritative is held in process
  memory or in an SDK span (hold-open is implemented from the KV).
- One serializable transaction per delivered event; the outbox record is written in the same transaction; exporter drains the outbox
  after commit. At-least-once export: after a crash spans may be re-emitted; backends do not dedup (Tempo keeps both copies), so the
  exporter marks outbox rows done only after OTLP success and accepts rare duplicates. Whether to ack the webhook before or after
  commit/export is OPEN (17).
- Restart: reload state, re-register pollers from persisted cursors (no history loss; no re-emit), resume `Advance` ticker if the
  correlator needs one. Tested: fixtures a-g with close+reopen+new-engine after every event, bbolt, all four strategies, both models.
- Growth: 60-day synthetic run plateaus at the TTL (A 0.55 MB / C 1.0 MB at TTL 14 d); set TTLs explicitly. bbolt cost per event ~150-210 us without fsync, ~1.3-1.5 ms with (fsync policy OPEN, 17).
- Late root is safe in Tempo and Jaeger; rootless children are visible meanwhile (Jaeger warns, Tempo silent).

## 12. Go module / package layout (proposal)

One module so a Collector shell can later wrap the same packages (nested module or split is OPEN, 17). Module path pending the name (D22).

```
cmd/breadcrumb/                standalone shell: flags, config, wiring
pkg/event  pkg/kv (mem, bolt)  pkg/strategy (anchor, holdopen, linked, eventsonly)
pkg/pack (schema, loader, diagnostics)  pkg/pack/engine/{expr,cel}  pkg/pack/starlark (build tag)  pkg/pack/auth
pkg/ingress/{webhook,poll,tap}  pkg/correlate (iface, IDSource, registry) + correlate/{a,c} (unchosen deleted)
pkg/export/otlp  pkg/packs/arr (embedded first-party packs, D21)
shell/collector/               designed-for, no code now (D17): receiver factory, confighttp, storage ext, ptrace emit
```
(public `pkg/` rather than `internal/` for the core, so a Collector shell can import it.)

Exporter note: the OTel Go SDK cannot start a span with a chosen span ID (needs an `IDGenerator` + fake remote parent, which marks
children "parent is remote" in OTLP, cosmetic). Options: SDK with that workaround (standalone), or build OTLP/pdata directly from
`SpanRec` (what a Collector shell must do; neither prototype built it). Which one the standalone shell uses is OPEN (17); the
`SpanRec -> exporter` boundary keeps both available.

## 13. Key interfaces (summary)

`Ingress.Start(ctx, sink func(Delivery) error)`; `Pack.Handle(ctx, Delivery) ([]Event, []Warning, error)` (auth + decode + route + redact,
D14 inside); `Engine.Compile`/`Program.Eval`; `Correlator` and `Strategy` (6.1); `IDSource` (6.2); `kv.Store` (6.4); `Sink.Emit(SpanRec)`.
`Pack.Handle -> Correlator.Handle` is the only synchronous per-event path; poll scheduling, outbox drain, janitor and `Advance` are
goroutines owned by the shell.

## 14. First-party *arr packs vs community packs (D21, D13)

- The project ships and supports packs for the *arr stack only (Overseerr/Jellyseerr, Sonarr, Radarr, Prowlarr, SABnzbd, NZBGet, plus
  the queue poll). They are embedded in the binary and versioned with it; users make light YAML edits (D13) such as URLs, intervals,
  enabling sources, and perhaps key choices (D20).
- Anything else (GitHub, shop, etc.) is community: the engine is generic and tested against `github` and `shop` probe packs as proof,
  but those are examples, not supported products. Community packs live outside the repo's support surface; user overrides of a first-party
  pack directory vs embedded is OPEN (17).

## 15. Migration from current tracearr and bugs addressed

Current code (`cmd/tracearr`, `internal/{receiver,source,poller,correlate,spans,exporter,metrics}`) is media-shaped: closed `Phase` and
`Source` enums, `MediaKey`, one global mutex, bbolt store behind a `Store` interface, SDK-based `OTelBuilder`.

Proposed path (not a decision): (1) extract `kv.Store` and `Event`, port bbolt to per-record keys; (2) port receiver auth to presets and
`internal/source` decoders to *arr packs, checking Event equality on fixtures a-g (D10); (3) replace `internal/correlate` + `internal/spans`
with Correlator, Strategy and the exporter boundary; (4) move pollers onto the poller runtime with persisted cursors; (5) add the tap;
(6) rename (D22) last.

D8 bugs (numbered as in decisions.md): the redesign removes by construction: 1 (restart split: state and IDs in KV), 2 (start time
persisted and read), 3 (season pack: fan-out `children` / `items` close rule), 5 (TTL-bounded dedup), 7 (links resolve to a real span
ID, or derived ID), 9 (cursor persisted; pagination in poller), 10 (dead config keys dropped with the new schema), 11 (source time, D18),
13 and 15 (pack fixes: NZBGet joins via Sonarr's `drone` GUID; `resolution` vs width/height), 14 (`isUpgrade` not on Grab: neutral
label, D19). Partly: 4 (auth presets, Basic only for *arr; still no signature), 6 (gauge gone unless metrics carried over), 16 (docs
requirement for Tempo slack; fetch-by-ID works). Unaffected: 8 (Prowlarr substring match is a pack-rule matter, decided per pack), 12
(go.mod vs badge). Per D8 these are not separate fix tasks; this list describes effects of the redesign only. None of this was
re-reproduced on main.

## 16. Risks

- D4 undecided: correlator internals, correlation pack section and state shape are unsettled; the seam limits but does not eliminate
  rework (e.g. A needs `Advance`; hash-derived IDs under TTL need an epoch).
- Two expression engines (D11) double test surface; CEL adds 7 modules and ~+9.6 MB vs expr ~+1.8 MB; CEL protobuf deps may collide
  inside a Collector build.
- Collector shell (D17) untried: pdata emission, storage `Walker`, HMAC middleware, YAML packs via `confmap`; public `pkg/` is a commitment.
- Polling is only prototyped at definition level; scheduler and cursor semantics are new. Sandbox limits for community packs are untested.
- Tap is in the request path, not fail-open; apps must be re-pointed; join depends on a Sonarr queue poll (binding lag ~6 min); HTTPS opaque.
- State size: A rewrites whole instance documents per event (large season packs unmeasured); C's plateau ~2x A.
- Name clash with Sentry "breadcrumbs" (D22). Backends: Tempo old-data search needs slack; SaaS age caps untested. Prototype numbers: one 4-vCPU VM, order of magnitude. Single instance only; active-active is not feasible even in a Collector.

## 17. OPEN items

1. **D4 correlation model**: A, A + C's hashed IDs, or C (plug-in via `Correlator`/`IDSource`, 6.2).
2. Default long-span strategy (D5 ships all four): `anchor` (prototype pick), `hold-open`, or `linked`; and how to present the
   duplicate prior-attempt link under anchor/linked.
3. Built-in packs' expression dialect: `expr` (prototype pick), CEL, or both maintained (D11 requires the interface only).
4. Where `required:`, `links` and join keys sit relative to the D4 correlation block (TraceModel vs `workflows:`/`rules:`); and whether
   the correlator choice is a pack key or a global setting.
5. Pack reuse: `include`/`extends`, `vars` library, or host functions only.
6. Hot reload in v1: yes (tested in prototype) or restart only.
7. Timestamps switch: `source` only (D18) or also a `timestamps: emit` option for age-capped SaaS backends.
8. Ack semantics for webhooks: ack after commit, after export, or before; and failure policy when exporter is down or the collector refuses
   (503 + retry vs accept loss).
9. bbolt fsync policy (per event vs batched) and single-instance enforcement test.
10. Exporter implementation for the standalone shell: SDK with `IDGenerator` trick, or direct OTLP/pdata from `SpanRec`.
11. Tap: declarative rule format (own YAML vs OTTL-like), TLS termination support, whether transparent mode is offered.
12. Metrics: carry over RED metrics (Prometheus pull) as a metrics signal, internal telemetry only, or drop.
13. Collector shell layout when it is built: nested module with path-prefixed tags vs separate repo; who tracks Collector releases;
    whether the Collector receiver replaces or complements the binary.
14. Starlark in the default build flavour (D6: optional; shipped enabled or build-tag only).
15. Pack API group/name and module path (follow the final D22 name); user-override vs embedded pack precedence.
16. Poller design: scheduling, backoff, pagination and cursor schema (D15 says in scope; not prototyped).
17. Prowlarr title-substring ambiguity (D8 bug 8): how the first-party Prowlarr pack resolves it.
