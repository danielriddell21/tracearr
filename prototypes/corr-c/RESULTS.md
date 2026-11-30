# RESULTS: `corr-c` (model C: near-stateless emitter, deterministic hashed IDs)

- **Decision area:** D4 correlation
- **Approach in one sentence:** every span is emitted complete and retroactively (explicit IDs, source timestamps, no TracerProvider) with `traceID = H(ns, workflow, attempt)`, `rootID = H(ns, workflow, attempt)`, `phaseSpanID = H(ns, role, local key)`. A small KV holds only what hashing cannot recover, and `Features` switches each piece off so tests map the frontier.
- **Date / Go / OS:** 2026-11-29/30, go1.27.1, linux/amd64, OTel SDK 1.46/1.47. No commit made.
- **How to run:** `cd prototypes/corr-c && go test ./...` (no Docker). Backends: `go run ./cmd/emit -ns <fresh-ns> [-only root|nonroot] [-shift-to-now -age 24h]`, then query as in `backends/QUERY.md`. `go test -v -run Frontier` prints the frontier tables.
- **Copied from elsewhere:** `contract.go` (verbatim, fixtures contract). Fixtures used through `replace`. `adapter.go` is hand-written Go standing in for the D6 half (auth/HMAC checks, secret and PII stripping, dedup id).
- **Fan-out choice (contract):** a season-pack Grab is ONE Event with N `media.episode` keys. Each Sonarr Download webhook is one Event.

## 1. Fixtures

| # | Scenario | Pass? | Test name | Notes |
|---|---|---|---|---|
| a | arr-movie-happy | y | `TestFixtures/a_*` | optional inferred `wait` span (prowlarr.search) NOT emitted. download/import are children of the root. Grab ends at import. |
| b | arr-series-season-pack | y | `TestFixtures/b_*` | 1 grab, 1 download, 10 imports, 13 spans. Grab ends at import-e10 (per-episode item counter in `ph/grab/<id>.items`). |
| c | arr-upgrade | y | `TestFixtures/c_*` | optional T2 `download` not emitted. Link T2->T1 has the real recomputed root span id. |
| d | arr-restart-midflow | y | `TestFixtures/d_*` | real restart: new `FileStore`+`Engine` re-read from the JSON file. |
| e | arr-out-of-order-dup | y | `TestFixtures/e_*` | no buffer: download phase parked until its alias exists. Dups dropped by dedup set. |
| f | arr-multi-day | y | `TestFixtures/f_*` | `queue.issue` span event added by RE-EMITTING grab-1 with the same span id (7 emissions, 6 distinct spans). Grab-1 ends at dl-failed-1. |
| g | github-pr-to-deploy | y | `TestFixtures/g_*` | two traces + link by SHA alias. Variation: a separate trace for the deploy run. |
| h | network-arr-grab | n/a | | network capture, not a correlation prototype |

Automated against `expected.json` (`Check` in `harness_test.go`): every expected span found by name + start/end == the events' `at` + exact attrs, no unexpected extra spans, parent (or an alternative), one trace id per expected trace and distinct across traces, status/`error_type`, `attr_keys`, span events (name, time, attrs, no extras), links (target must be the real, non-zero span id, plus link count), `dropped_events` (rerun without them gives byte-identical spans). Optional spans are noted in the log if omitted. The `expected.json` prose invariants are covered only as far as the checks above imply them. "Root emitted exactly once" is implicit (one record per root id, asserted via distinct-span count). Event time comes from the fixture `at`, never wall time.

Deviations/honesty: the root is only exported when it closes (late root, see 4). `media.upgrade_reason` is read from the import's `isUpgrade` (the Grab doesn't carry it), so the T2 root attribute and link attribute exist only once the import arrives. The `wait`/`prowlarr.search` and torrent `download` optional spans are not implemented. Rules for GitHub deploy-vs-CI use `Has/Lacks: vcs.change`, which is a heuristic for "run belongs to a PR".

## 2. Size of the definition

| What | LOC | Files | Notes |
|---|---|---|---|
| *arr sources (Overseerr, Radarr, Sonarr, SAB, NZBGet) | ~260 | adapter.go (part) | hand-written Go, not a DSL |
| Correlation model for *arr | ~85 | rules.go (part) | Go struct literals: Type -> ops |
| GitHub (source + correlation) | ~130 + ~55 | adapter.go (part), rules.go (part) | generic keys only, no media code |
| Go engine (excl. tests) | 952 | engine, emit, ids, store, contract | rules.go 141 + adapter.go 388 on top. Tests 765 |

## 3. Correctness properties

| Property | y/n | Evidence |
|---|---|---|
| IDs stable across restart (d) | y | `TestFixtures/d`. Trace/root ids are pure functions. The attempt counter is in the file store. |
| Download span not zero-length after restart | y | start kept in `ph/download/<id>`. `-start times` ablation fails everything. |
| Fan-out correct (b) | y | `TestFixtures/b` |
| Out-of-order (e) | y | download delivered before grab is parked in `pe/` and emitted when the alias op runs. `TestFrontierOrdering` (grab after dl-done) also passes. |
| Duplicates (e) | y | `dd/` set. Without it in-window duplicates are still harmless (phases are "consumed"), but a late duplicate Grab opens a phantom attempt 2: `TestFrontierLateDup`. |
| Upgrade link real, non-zero (c) | y | link target = `H(root, wf, attempt-1)`, checked by `Check`. Needs the attempt counter. |
| GitHub without media code (g) | y | `GitHubRules()` shares the engine ops. The `media.*` strings live only in the *arr rules. |
| Secrets never exported | partial | adapter never copies headers/emails/paths into Attrs. `media.import_path` is exported (as in schema.go). No exporter-level redaction test, so **unverified** for raw payload leakage beyond the allow-list. |

## 4. Backend render (Tempo v3 + Jaeger v2)

Backend data in `img/*.json` (trimmed API JSON saved from my queries). Namespace `corrc-run1`. Trace ids: a `69174bf277d1228ee89d6ed716d978e0`, b `b3aad01337fbaec03e8438a88e6044df`, c1 `c9334113dd7bdd081ff0bfe8d1248d6f`, c2 `ad79f62a57696c389833d8be38f693fa`, f `5a0f43f706553a81cfffd437955aca9c`, g1 `97940f9098c7b4a73c3c056c52357a3e`, g2 `6d196501ca135fc33ada7757d58e1305`. Queries: `GET :3200/api/v2/traces/<id>` and `:16686/api/traces/<id>`.

| Scenario | Tempo | Jaeger |
|---|---|---|
| a | one tree, 4 spans, 0 orphans, 27 min | same |
| b | one tree, 13 spans, 0 orphans | same |
| c | two traces. T2 has 1 link, resolvable to T1's root | same, link shown as a non-CHILD_OF reference |
| f | 1 tree, spans 92.8 h wide. Fetch OK. **Duplicate grab-1 appears twice** (7 spans in the API: one without and one with the `queue.issue` event) | 7 spans, same dup, warning "duplicate span IDs; skipping clock skew adjustment" |

Search (TraceQL needs start/end, max window 168 h):
- Fixtures with real (Nov 2-20, 9-27 days old) timestamps: fetch-by-ID works, **search finds none in any window**.
- Control (`-shift-to-now`, same shape, ends "now"): found, root `media.request`, `durationMs` 1646000 for a and 334085000 (92.8 h) for f. So the multi-day span is searchable when it is recent.
- Age sweep, scenario a, search with 7 d window about 1 min after ingest: ages 1 h, 6 h, 24 h, 48 h found. 72 h, 120 h, 160 h, 200 h NOT found (fetch OK). The cutoff is between 48 h and 72 h in this single-binary config. I didn't change Tempo config (ingestion slack), so the cause is **unverified**.
- The Docker stack was restarted mid-run (coordinator). Jaeger memory was wiped. Tempo still served earlier trace ids.

**Late root** (`-only nonroot`, then `-only root` from a fresh state): with only the children, both backends return the 3 spans with 3 dangling parents. Jaeger warns "parent span ID ... is not in the trace"; Tempo has no warning in the by-ID API. After the root is exported the same trace id heals to 4 spans with 0 missing parents, in both. So a late root is safe and self-healing, in both backends. Re-running the whole scenario on the old on-disk state emits nothing new (everything is dedup'd). Re-deriving a root needs a replay on empty state.

**Duplicate span emission** (same scenario exported twice, identical content): Tempo returned 8 spans (4 distinct ids), Jaeger returned 4. Changed content under the same span id (f amend): both returned both copies (Jaeger with a warning). Conclusion: do not rely on the backend deduping, so the emit-once bit and amend logic must be in the emitter. Amending a span by re-emitting is visible as a duplicate row in Tempo and Jaeger.

## 5. Cost

| Metric | Value | How measured |
|---|---|---|
| Binary delta | **unverified**. `cmd/emit` is 14.6 MB (`-trimpath -ldflags="-s -w"`), including otlpgrpc and the full SDK. I built no hello-world baseline. | `go build` |
| Added deps | 23 lines in go.mod (direct + indirect). 196 packages in `go list -deps ./cmd/emit`. | |
| µs/event | ~30 µs/event with MemStore (`BenchmarkSeasonPack`, 16 events, JSON-encoded records). The FileStore rewrites the whole JSON file per event, which is O(state) and worse. Not benchmarked. | `go test -bench` |
| State after fixtures | 11 to 30 records, 2 to 7.8 KB per scenario (b is the largest) (`TestStateSize`) | |
| Format | one JSON file (tmp+rename) of prefixed keys: `dd/`, `al/`, `wf/`, `ph/`, `pe/`. No TTL or GC implemented (so dedup grows unbounded, same as D8#5). | `store.go` |

## 6. Fit

### How stateless can it be? (the frontier)

`TestFrontierAblations`, one piece of state removed at a time (pass=all fixtures a-g unless noted):

| State kept | Removed | Result |
|---|---|---|
| everything | | a-g pass |
| `dd/` dedup set | | a-g pass (in-window dups are absorbed by phase consumption). Breaks only on a LATE duplicate after close: phantom attempt 2 (`TestFrontierLateDup`) |
| `al/` alias (key -> workflow, attempt) | **yes** | **a-g all fail**. Every callback that carries only a downloadId (SAB/NZBGet, queue poll) or only a SHA (check_suite, deploy link) lands in an orphan, rootless trace: the span id is computable, but the trace id and the parent are not |
| start-time store (`ph/`, `wf/` start) | **yes** | a-g all fail: every span that starts at one event and ends at another becomes zero-length. Only "end event carries its own start" spans survive, i.e. the GitHub deploy-run root (`span.complete`, githubreceiver style) |
| attempt counter (`wf/`) | **yes** | c fails (upgrade collides with attempt 1). a, b, d, e, f, g pass |
| amend/re-emit | **yes** | f fails: the poll's failure reason can't be attached to an already exported span |
| state wiped at restart | | d fails (new attempt and no start times) |
| all removed ("pure stateless") | | a-g all fail |

So the honest frontier: **parent/child ids are derivable from keys only when the event carries the keys of the whole path**. The minimal state is four things.
1. An alias/key-index `key=value -> (workflow, attempt)`, written by the one event that sees both keys (Grab: tmdb + downloadId). It rescues downloadId-only callbacks. It is the real "minimal state".
2. A start-time cache for any span whose start and end are different events.
3. A per-workflow attempt counter plus open flag (upgrades, re-requests).
4. A dedup set (late duplicates only).

Plus item sets for fan-in (b) and a parked-phase list for out-of-order.

Ordering/semantic breaks that remain even with all state (`TestFrontierOrdering`, `TestCollision*`):
- Radarr first, Overseerr request lagging: the Radarr grab opens an orphan root, so the request's attrs/start differ (fails). The alias is only as early as the first event that knows both keys.
- Radarr import before the SAB `post_processed` callback: the import span's start (= download end) is unknown, so it is wrong or inferred. No state rescues this without buffering (fails).
- Next attempt's grab arriving before the previous root closed: no new attempt, merged trace (fails). Needs a timeout/sweeper, so a clock and state.
- Deploy completing before PR-merged is seen: the SHA link is lost (fails). Links need the target to be known.
- Two seasons of the same series requested separately share `tvdb` and collapse to one root. The same downloadId reused (torrent hash re-grab) is consumed, and the second download/grab produces no spans. These are the "semantic collisions" from research 05 §3.3 and they are real for *arr, while the key isn't an execution id.
- Terminal-before-intermediate (AVAILABLE before import) and check_suite before CI both pass. This is where deterministic ids genuinely help.

### Multi-replica scaling
- Shared store, sequential events, round-robin: a-g pass (`TestFrontierReplicas`).
- Separate store per replica, round-robin: a-g all fail. Sticky by source (each source to its own replica): a, b, c, e, f fail, g passes (single source). So **ids are replica-safe but alias/start/attempt state is not**. Replicas need a shared KV or key-affine routing, which a webhook LB can't do since the key is in the body.
- Concurrency on a shared store without transactions: 10 concurrent episode imports over 3 engines emitted the grab span in only about 43-51 of 150 trials. Lost updates on the `items` read-modify-write. It needs per-item keys or an atomic op or CAS (not implemented, **fix unverified**).
- The one genuinely stateless piece is `span.complete` with `StaticAttempt` (deploy run: `(repo, run, attempt)` all in the payload) and amends of any known-id span.

- **Collector-receiver compatibility (D3): with changes.** The core is pure functions plus a `Store` interface and builds `SpanRecord`s, which map directly to `ptrace.Span` (explicit ids/timestamps are natural there, and no TracerProvider is needed). The blockers are not goroutines or CGO: (a) the Store. The file KV works for one process, but a Collector-safe design needs `storage.Extension`/a shared KV and CAS, (b) config shape: rules are Go literals now, and (c) the emit path as written uses the SDK `ReadOnlySpan` stub. A real receiver would build pdata. `ptrace` was not tried (**unverified**).
- **User learnability (1-5): 2 / 5** as built (rules are Go). The concept is simple for a homelab user: "pick a key, say which event starts/ends the span". But the user has to know which key joins which source and where an alias is needed (`alias`, `Via`), which is the same knowledge as in model A, and the rule ops (`phase.open/close/item_done`, `span.instant`) are not trivially learnable. A YAML front-end would make it ~3.

## 7. Verdict

- **Pros:** restart-safe IDs by construction. The late root heals in both backends. Out-of-order terminal events and check_suite-before-CI are free. Real link targets (upgrade, PR->deploy) with no zero span IDs. Fully stateless emission works for self-describing events (the GitHub deploy run). Nothing is held open, so no long-span SDK problem. Amend = re-emit.
- **Cons:** "near-stateless" is true only for the IDs. The alias table, start cache, attempt counter, dedup set and item sets are exactly model A's state in a different shape, and they still need a shared store with atomic ops for replicas. Late events cannot be fixed up without re-emitting (duplicate rows in Tempo/Jaeger). The root can't be seen until it closes (children are rootless in the meantime). Semantic key collisions (seasons, reused downloadIds) need the user to choose execution-unique keys.
- **Surprises:** (1) the alias, not the span ids, is the irreducible state: removing only it breaks every fixture. (2) Tempo and Jaeger don't dedupe changed-content duplicates, and Tempo doesn't dedupe identical ones either. (3) Tempo search missed anything older than 48-72 h, but fetch by ID always worked, and the late root healed without warnings in the Tempo API. (4) Dedup is nearly redundant in-window thanks to phase consumption, but late dups need it. (5) The shared FileStore design loses updates under concurrency.
- **Open questions for the owner:** Is a shared KV (or Collector `storage` extension) acceptable for HA? Is a visible rootless child period acceptable, or should the root be exported early as a placeholder (needs amend, which causes duplicate rows)? Which keys count as execution ids for the semantic-collision cases (request id vs tvdb)? Is search on >2-3-day-old traces a requirement (Tempo config) or is fetch-by-ID enough?
- **Would you build on this? With changes.** Take C's ID scheme (it makes restart, late events and real links nearly free) but not as a "stateless" model: pair it with a small, explicit store (alias, start, attempt, dedup with TTL) that has atomic per-key operations, and a rule front-end in YAML. The frontier says A and C converge here: the differentiator is only how the state is shaped (ids derived vs stored), and C's derived ids are strictly better for the restart and late-link cases.
