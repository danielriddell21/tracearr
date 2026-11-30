# RESULTS: `corr-a`

- **Decision area:** D4 correlation (model A, declarative state machine per correlation key)
- **Approach in one sentence:** Workflows are YAML data (key specs, span roles, transitions, fan-out, attempts, links); a ~600-line Go engine keeps one persisted instance per key set with pre-allocated trace/root/span IDs, emits spans on close with fixture time, parks early events and replays them when a key is learned.
- **Commit/date, Go version, OS:** uncommitted, 2026-11-30, go1.27.1 linux/amd64, otel/sdk v1.47.0
- **How to run:** `cd prototypes/corr-a && go test ./...` (no Docker). Backends: `go run ./cmd/export a b c d f g` (`-mode raw e` for the hand-built OTLP protobuf path), then query per `backends/QUERY.md`.

Layout: `contract/` (copied Event), `adapter/` (hand-coded payload to Event, inherited from the earlier agents, 420 LOC, not part of the judged work), `engine/` (def.go + engine.go), `workflows/{arr,github}.yaml`, `export/` (SDK and raw OTLP), `runner/` (replay + tests), `cmd/export/`.
Event shape: one delivery = one Event; a season-pack Grab is one Event with 10 `media.episode` keys, so fan-out lives in the correlator (`children:` in the definition).

## 1. Fixtures

| # | Scenario | Pass? | Test name | Notes (variation chosen, deviations) |
|---|---|---|---|---|
| a | arr-movie-happy | y | `TestFixtures/a_*` | Spans are children of the root. Grab ends at import. Optional `wait` span (prowlarr.search) NOT emitted. |
| b | arr-series-season-pack | y | `TestFixtures/b_*` | 1 grab, 1 download, 10 imports (start = download end), all children of root. No per-episode item spans. |
| c | arr-upgrade | y | `TestFixtures/c_*` | Attempt 2 is a new trace with a link to T1's real root span ID. Optional torrent `download` span not emitted. |
| d | arr-restart-midflow | y | `TestFixtures/d_*`, `TestRestartKeepsIDs` | Real restart = `Close()` plus `Open()` on the same gob file, new SDK pipeline. |
| e | arr-out-of-order-dup | y | `TestFixtures/e_*`, `TestOutOfOrderAndDup` | Park-and-replay, park TTL 1 h of event time. Dedup by event ID. |
| f | arr-multi-day | y | `TestFixtures/f_*` | One trace, root ~92.8 h. Failure is not a new attempt. Poll reason is a `queue.issue` span event on grab-1 (needs the 10 min settle window). |
| g | github-pr-to-deploy | y | `TestFixtures/g_*` | Two traces, deploy root linked to PR root by merge SHA. No media vocabulary in the engine. |
| h | network-arr-grab | n/a | none | Not a correlation fixture (network capture). |

Automated against `expected.json` (generic checker in `runner/fixtures_test.go`): each expected span must match an exported span by **name + start + end taken from the events' `at`**, plus kind, status, error.type, attrs, attr_keys, span events (name, time, attrs), parent (or listed alternative), no extra spans, trace grouping and count, links (target trace and span ID, attrs, count), dropped events not applied, restart count. Every scenario is also run with a real restart **after every event** (`TestFixturesRestartEveryEvent`), and the same assertions pass. Not automated: the prose invariants beyond those above (for example "Radarr Test creates no orphan" is covered only through the no-extra-span check). The checker locates actual spans by their times, so a span with the right shape but a wrong role would still pass. Time comes from the events only (no `time.Now` in the engine). The test for the d restart-ID invariant compares IDs read from the live engine before the restart with IDs exported after it.

## 2. Size of the definition

| What | LOC | Files | Notes |
|---|---|---|---|
| Config/script to express the *arr sources | n/a (hand-coded Go adapter 420 LOC) | `adapter/adapter.go` | Out of scope for D4; fixed Go. |
| Config to express the correlation model for *arr | 79 | `workflows/arr.yaml` | One workflow, 3 span roles, 11 transitions. |
| Config to express GitHub (correlation only) | 78 | `workflows/github.yaml` | Two workflows (PR, deploy); source side is hand-coded in the adapter. |
| Go engine code written for this prototype (excluding tests) | def.go 221 + engine.go 864 (incl. blank lines) + export 264 + runner 91 + cmd 82 | | Engine core is def.go + engine.go, ~1.1k. |

## 3. Correctness properties

| Property | y/n | Evidence |
|---|---|---|
| Trace/span IDs stable across restart | y | `TestRestartKeepsIDs`: instance/root/grab/download IDs read from the live engine at `dl-queued` equal the exported ones; 1 root, 1 trace. Also the every-event-restart run. |
| Download span not zero-length after restart | y | Same test: download start = dl-queued `at`, length greater than 1 min (`expected.json` timestamps also match). |
| Fan-out correct (b) | y | Pack grab carries 10 episode keys; grab closes only when all 10 are imported (ends at import-e10); 10 imports; 0 error spans; root closes at AVAILABLE. |
| Out-of-order handled (e) | y | `dl-queued` result = parked, replayed when the grab binds `download.id` (`Stats.replayed >= 1`); download is a child of the root with start 16:00:42. |
| Duplicates handled (e) | y | `Stats.dup == 2`; span count and attrs unchanged. |
| Upgrade link points to a real non-zero span ID (c) | y | Link matches T1 root span ID in the SDK output; Tempo and Jaeger API output confirm it (section 4). Also holds across a restart (every-event-restart run). |
| GitHub flow without media-specific code (g) | y | Engine has no media strings; all domain terms are in YAML (plus the adapter). One residual: the engine's `Attrs` value type is shared. |
| Secrets never exported | partial | Secrets are stripped by the adapter and the engine only copies glob-allow-listed attrs (`Raw` is never exported), so none appear. There is no automated "no secret in any attribute" assertion, and h is not covered. **Unverified** by a dedicated test. |

## 4. Backend render (Tempo + Jaeger)

Service `proto-corr-a`, exported over OTLP/HTTP with the SDK (e: raw OTLP protobuf path, sent to both; not queried back). Queries were `GET :3200/api/traces/<id>` and `GET :16686/api/traces/<id>`.

| Scenario | Trace ID | Tempo | Jaeger |
|---|---|---|---|
| a | 240e2bc3f2ceb2303774321011f3f7f1 | 4 spans, 1 root, 0 orphans, root 0.46 h | 4 spans, 3 CHILD_OF, no missing-parent warning |
| b | a176f0138be04cfd6c61b7f610b61b7f | 13 spans, 1 root, 0 orphans | 13 spans, 12 CHILD_OF |
| c | T1 c0dc7b014695a4e7196ad91c44404b8f, T2 11edcc96091fb230d8f8254af75828a7 | T2 root has `links[0]` with T1's root span ID and `media.upgrade_reason` | T2 root has one `FOLLOWS_FROM` ref (T1 trace and root span ID `919d64b15637919b`) |
| d | 4f661ccdecc16d4b5bccecec193cbbdd | 4 spans, 1 root (restart invisible) | same |
| f | 703580048ef39394fc16d2cf10c8982b | 6 spans, 1 root, 0 orphans, root duration **92.8 h** by trace-by-ID | 6 spans, root duration 92.8 h |

- **Fetch by ID works in both. Search:** Tempo `/api/search` (TraceQL `{resource.service.name="proto-corr-a"}`, with start/end) returned **0 traces** for every window tried (last 7 days, around Nov 12 to 19, around Nov 1 to 8). This confirms D8#16 for fixture f and for the other fixtures (all have 2 to 27 day old timestamps); I did not test whether a "now"-stamped trace from this prototype would be found, nor the cause (ingestion slack vs block range). Jaeger v3 search by service and time range returned the traces (9 resource batches; I did not diff per trace).
- No screenshots (no browser). Jaeger shows no warnings in the API JSON; the UI render itself is **unverified**.
- Raw OTLP path: the HTTP POST was accepted by both backends (`raw send <nil> <nil>`); I did not query trace e back.

## 5. Cost

| Metric | Value | How measured |
|---|---|---|
| Binary size delta vs hello-world with same SDK deps | +0.85 MB (15.38 MB vs 14.53 MB), mostly yaml, protobuf (raw path) and the `fixtures`/adapter code | `go build -trimpath -ldflags="-s -w"` of `cmd/export` vs a 10-line SDK + otlptracehttp main (removed afterwards) |
| Added dependencies | 1 direct (`gopkg.in/yaml.v3`) beyond OTel; `go.opentelemetry.io/proto/otlp` + protobuf only for the raw path (`export/raw.go`); about 201 packages in `cmd/export` deps in total | `go list -deps` |
| Rough µs/event | ~92 µs without persistence, ~128 µs with a full gob state write + rename per event (4-core VM) | `go test ./runner -bench .` (season-pack, 16 events, includes loading nothing but replay and SDK-free sink) |
| Memory / state size after all fixtures | 10.9 KB gob file (all scenarios in one state); 4 MB heap in use for the test binary | `TestStateSize` |
| Persistent state format and location | One `encoding/gob` file, written atomically (temp + rename) after every event; holds open instances, key index, closed-instance index, parked events, dedup set (30 d pruned by event time), outbox | `engine.State` |

The whole state is rewritten per event, which is O(state) per delivery: fine for a homelab, not for thousands of concurrent instances (a KV store would be needed; unmeasured).

## 6. Fit

- **Collector-receiver compatibility (D3): with changes.** The engine is plain Go with no goroutines, CGO or scripting VM; `Process(Event)` and `Advance(t)` map onto a receiver or connector. `SpanRec` converts to `ptrace` trivially (the raw path in `export/raw.go` is that shape, with all IDs, parent, links and timestamps as plain fields, so pdata does not hit the SDK ID limitation). Blockers: (1) an on-disk store, so it needs a `storage` extension client instead of the gob file; (2) a wall-clock ticker must call `Advance` (event time only today); (3) the YAML workflow definition would need to fit `confmap` (it is plain nested maps, so likely OK; **unverified**); (4) emitting through the SDK inside a Collector is the wrong layer, the pdata path should be used.
- **User learnability (1 to 5): 3 / 5.** A homelab user adding a new webhook app can copy `github.yaml` and edit key names, roles and transitions without reading Go, and the vocabulary (`start`, `early: park`, `by`, `children`, `settle`, `close_root`) is small. But it still requires understanding keys vs roles vs discriminators and the order of `do` actions (for example `close: grab` before `close_root` with `role_closed`), and nothing validates semantics beyond state/role names. Source-side parsing is not covered here.

## 7. Verdict

- **Pros:** The restart, season-pack, upgrade, out-of-order and dedup bugs from D8 (#1, #2, #3, #7) fall out of the model rather than needing special code. IDs are allocated at instance creation, so children and links never point at a missing or zero ID and the root is emitted exactly once. Domain knowledge is in data; the engine has no media strings. Persistence is simple and inspectable via Go; every scenario also passes with a restart after every event.
- **Cons:**
  - Stateful: state loss splits traces, and a spans-on-close model means nothing is visible in a backend until the root closes (a 4 day request is invisible for 4 days, unless D5 emits segments).
  - Key routing is by value and can mis-route: two concurrent Overseerr requests for the same series (different seasons) share one tvdb-bound instance; an unrelated tmdb collision is guarded only by `media.type`.
  - The attempt/upgrade link is inferred (a new grab after a closed instance), not detected; the `quality_upgrade` reason is a guess.
  - Parking happens at event level only: a `check_suite.completed` that arrives before its CI span exists is silently skipped (not parked); fixture g does not exercise it.
  - The `states:` list is mostly decorative here (only validated and recorded, `from:` is unused in these definitions), so this is closer to "event-driven span rules per key" than a strict state machine.
  - Expressing "closes when all N children done", settle windows and `role_closed` conditions already needs engine-specific vocabulary.
- **Surprises:**
  - The SDK **can** preserve IDs, but only through a custom `IDGenerator` reading the IDs from the Start context. Parenting needs a fake remote parent `SpanContext`, so every child carries the "parent is remote" flag in OTLP (cosmetic, backends ignore it). Timestamps (`WithTimestamp` on start, events and end) and links work. It is workable but a trick; the raw OTLP/pdata path needs none of it.
  - The poll event arrives after the span fails, so spans need a settle window; this is not in the research docs.
  - Tempo search not finding old-timestamp traces extends to all fixtures, not only f.
  - `isUpgrade` is absent on Grab, so the link rule cannot depend on it, as the fixture says.
- **Open questions for the owner:**
  - Should the correlator be allowed to hold a root open for days and emit on close (current), or must it emit a root placeholder early (D5)?
  - Is guessing "upgrade" from a closed instance acceptable, or should the link reason be neutral (`media.attempt` only)?
  - Which store for state when run as a Collector component?
- **Would you build on this? (yes / with changes / no):** With changes. The ID pre-allocation, park/replay, fan-in and attempt/link mechanics are the right backbone and cheap (about 1.1k LOC engine, about 160 lines of YAML for both domains); I would keep the data-driven definition. Before adopting it I would add span-level parking, make the key-conflict and multi-season cases explicit, replace gob with a KV store, and emit via pdata rather than the SDK in the Collector shell. D5 (placeholder/segment strategy) must be decided together with it, because emit-on-close makes long traces invisible until they end.
