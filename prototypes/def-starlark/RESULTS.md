# RESULTS: `def-starlark`

- **Decision area:** D6 definition DSL (shape B / B', with an optional experiment on D4: correlation written in Starlark too).
- **Approach in one sentence:** One `.star` file per source exports `verify(req)` and `handle(req) -> [event(...)]`, with a small host builtin set (`json`, `time`, `hmac`, `base64`, `secret`, `event`, `req.json()/header()`) and `load()` limited to sibling files. The Events feed a correlator that is *also* Starlark (`corr/models/*.star` on a Go KV store and span exporter) so that the fixtures can be checked against `expected.json`.
- **Commit/date, Go version, OS:** uncommitted working tree on `exp/otel-sidecar-design`, 2026-11-29, go1.27.1, linux/amd64, `go.starlark.net` 4f4267fb (2026-10).
- **How to run:** `cd prototypes/def-starlark && go test ./...` (add `-v -run TestBuggyPacks` to see the error messages, `-run xxx -bench .` for costs). No Docker or network needed.

## 1. Fixtures

Pipeline per scenario: fixture delivery, then `verify` (webhook and script kinds), `handle`, Event, Starlark correlator, `tracetest.InMemoryExporter`, then compared with `expected.json` in `scenarios_test.go`.

| # | Scenario | Pass? | Test name | Notes |
|---|---|---|---|---|
| a | arr-movie-happy | y | `TestScenarios/arr-movie-happy` | |
| b | arr-series-season-pack | y | `TestScenarios/arr-series-season-pack` | Sonarr Grab is ONE event with 10 `media.episode` keys; the correlator fans out (grab closes when the last episode imports). NZBGet uses the `drone` id, per fixture divergence 1. |
| c | arr-upgrade | y | `TestScenarios/arr-upgrade` | Link target is the real T1 root span id. |
| d | arr-restart-midflow | y | `TestScenarios/arr-restart-midflow` | Real restart: `Engine.Close()`, then a new `corr.New` on the same `state.json`. |
| e | arr-out-of-order-dup | y | `TestScenarios/arr-out-of-order-dup` | Early download events are parked in state by `download.id` and replayed at the grab. Dedup is on `Event.ID`. |
| f | arr-multi-day | y | `TestScenarios/arr-multi-day` | |
| g | github-pr-to-deploy | y | `TestScenarios/github-pr-to-deploy` | Variation: two traces plus a link (the primary shape), joined by merge SHA. No `media.*`. |
| h | network-arr-grab | n/a | | Not a capture prototype. |

**Automated per span:** name, kind, start/end from the events' `at`, parent (or `parent_alternatives`), status, `error_type`, `attrs`, `attr_keys`, span events (name, order and time, exact count), links (count, target span id and attrs), total span count (so dups, Test and ping produce nothing), and a secret-leak scan of exported attrs.
**Not automated:** the prose `invariants` (covered only indirectly by the above), and `dropped_events` is checked only through the span count and event count.
**Also tested:** `TestRejects` (tampered GitHub body, unsigned GitHub, bad Radarr Basic auth are rejected); `TestPackUnit`.
**Not tested:** `optional`/`inferred` spans (none emitted), and secrets in fixture h.

## 2. Size of the definition

| What | LOC | Files | Notes |
|---|---|---|---|
| Config/script for the *arr sources | 292 | 8 | overseerr 48, radarr 38, sonarr 53, sabnzbd 7, nzbget 11, plus shared `arr` 62, `dlclient` 29, `common` 44. Per source it is 7 to 53 lines. Radarr and Sonarr each carry a queue-poll handler. |
| Correlation model for *arr | 232 | 2 | `media.star` 198 and `lib.star` 34, with a Go host of 369 lines. |
| GitHub (source + correlation) | 184 | 2 | source `github.star` 85 and model `corr/models/github.star` 99. |
| Go engine code (no tests) | 917 | 4 | `defstar/defstar.go` 368 (loader, Request, Event conversion), `builtins.go` 115, `corr/corr.go` 369 (KV store, ids, exporter), `defs.go` 65. Tests: 430 lines. |

## 3. Correctness properties

| Property | y/n | Evidence |
|---|---|---|
| IDs stable across restart | y | `arr-restart-midflow`. Ids are random but persisted in `state.json` (atomic rename after every event). |
| Download span not zero-length after restart | y | Start and end are matched to dl-queued and dl-done `at`. |
| Fan-out (b) | y | 1 grab, 1 download, 10 imports, no ERROR, root closes at AVAILABLE. |
| Out-of-order (e) | y | Download parked, then parented at the grab. |
| Duplicates (e) | y | Span count and span-event count are exact. |
| Upgrade link real and non-zero (c) | y | The link's span id is asserted equal to T1 root's. |
| GitHub without media code (g) | y | The model uses `vcs.*`, `cicd.*` and `deployment.*` only. |
| Secrets never exported | partial | `email` is not copied, auth headers are never read into Events, and `TestScenarios` scans attrs for the fixture secrets. Fixture h not run. |

## 4. Backend render (Tempo + Jaeger)

**Not run (unverified).** The exporter is an in-memory `SpanStub` snapshot and no OTLP exporter is wired in this prototype.

| Scenario | Tempo | Jaeger |
|---|---|---|
| a | unverified | unverified |
| b | unverified | unverified |
| c | unverified | unverified |
| f | unverified | unverified |

## 5. Cost

| Metric | Value | How measured |
|---|---|---|
| Binary size delta | **+0.70 MB** (6.21 vs 5.52 MB, +12.6%), `-trimpath -s -w`. Includes starlark, its `json` and `time` libs and the correlator's encoding/json. | Throwaway `main` with only `otel/sdk` + `tracetest` vs one importing `defstar` + `corr`. Temp dirs removed. |
| Added dependencies | 1 module (`go.starlark.net`, 8 packages in the build). Its own deps add no extra modules beyond the OTel set (29 modules in `go list -m all`, including the OTel/fixtures ones). | `go list -deps ./defstar ./corr \| grep -c starlark.net` |
| µs/event | **definition only: ~50-59 µs per Event** (verify+handle incl. HMAC and JSON decode, season-pack fixture, one run is 15 deliveries). **Definition + Starlark correlator: ~300-380 µs/Event**, dominated by state JSON encode/decode and a `state.json` rewrite per event. | `go test -bench .`, 4 vCPU box, 3 runs. Steps: Sonarr Grab with 10 episodes = 2800 Starlark steps, one import = 750 steps. |
| Memory / state size | `state.json` after each fixture: 1.2 to 2.2 KB. Alloc per decode pass: ~630 KB/15 deliveries. Total RSS **unverified**. | `TestStateSize`, `-benchmem` |
| Persistent state format and location | One `state.json` (map of `"model/key"` to JSON string), `<dir>/state.json`, rewritten whole per event. The dedup set (`seen/<id>`) is never pruned, so it grows unboundedly and a whole-file rewrite will not scale. | `corr/corr.go` |

## 6. Fit

- **Collector-receiver compatibility (D3):** with changes. A Starlark VM is pure Go (no CGO) and can be called from a receiver goroutine, and step limits plus frozen globals make `Process` safe to run in parallel with separate threads. What blocks it: the correlator's own KV store (a Collector expects `storage` extensions), and a non-`confmap` config shape (`SourcePacks` is a Go map).
- **User learnability (1-5):** **3 / 5.** A homelab user who has seen Python can edit a pack by copying `radarr.star`: it is about 40 lines of dicts and `.get()`. The traps are Starlark-specific: no `%02d` (hence `pad2`), no `try/except`, no `while`, no recursion, no top-level `if`/`for` (recursion verified by `buggy_recursion`; the others are from the language spec, not tested here), `str(None)` is "None", dict key errors abort the whole delivery. A user can add a webhook app without reading Go, but needs the builtin reference, because there is no schema or autocomplete for the `req` struct.

### Sandboxing

- **Step limit:** `SetMaxExecutionSteps`, default 200k per verify and handle call. A runaway `range(1e8)` loop is cancelled with "too many steps" (`buggy_loop`). A 10-episode season pack needs 2.8k, so there is 70x headroom.
- **No IO:** no `os`, `open`, `http`, or `import` exist; `open(...)` gives `undefined: open` at load time. `load()` accepts sibling `.star` files only (`../x.star` refused).
- **Not bounded:** memory (a pack can still build a huge list within the step budget, for example `[0]*10**9` in one step) and wall-clock (cancel via `Thread.Cancel` is not wired). **Unverified:** the allocation bomb, I did not run it.
- The language flags are the defaults (`while`, recursion, top-level control flow off).

### Error quality (`go test -v -run TestBuggyPacks`, files in `examples/`)

| Bug | What the author sees |
|---|---|
| Syntax error | `buggy_syntax.star:2:35: got identifier, want ','` (file:line:col, good) |
| Calling `.get` on None / `None["x"]` | `buggy_typo.star:6:125: in handle` + `unhandled index operation NoneType[string]` (the column is useful, but it is a one-line expression) |
| Wrong method on a dict, 2 frames deep | full traceback: `buggy_name.star:5:70: in handle` / `:2:26: in title` / `dict has no .title field or method` |
| Infinite loop | traceback to the loop line + `too many steps` |
| Recursion | traceback + `function f called recursively` |
| Disallowed `load` | `cannot load ../packs/common.star: ... only sibling .star files may be loaded` |
| Wrong shape returned to Go (`keys={"a":[{...}]}`) | `buggy_shape.handle: event "x" key "a": value must be string or int, got dict`. **No file/line**, because the check runs Go-side after `handle` returned. Fixing that means validating inside `event()` (the builtin already does so for `type` and `time`). |

Overall this is the best of the shapes for stack traces I know of: real Python-style tracebacks with columns. The weak spot is `None` handling: every `dig` needs a default, and errors point at the pack, not at the offending payload field.

### Unit-testing a pack

Good. A pack is a pure function `(req) -> events`. `TestPackUnit` builds a synthetic `Request`, calls `Verify` and `Handle`, and asserts on `fixtures.Event` with no engine, network or fixtures. Individual Starlark functions can also be called through `Pack.Globals()` (`pad2`). No Starlark-native test runner was written (would be a ~20-line `test_*` convention). Pack fixtures can be checked into the pack's own directory.

### Correlation in Starlark: a good idea?

I wrote it (media 198 + lib 34 + github 99 lines) and all 7 scenarios pass, so it is expressible. **My view: no, not as the default, but a fine escape hatch.**
- Good: restart, parking, dedup, held failed grabs and the GitHub SHA join are each a few readable lines; the "rules" are visible code and testable with event lists.
- Bad: the author owns persistence and correctness (every `state.put` of a mutated dict, forgotten `save(f)` means silent state loss, `close` semantics). There is no declarative view, so no linting, docs or "explain this trace". State is whole-JSON per key and re-decoded per event (~6x the cost of the definition step). Recursion being off forced a rewrite (replaying parked events from `on_event` is a cycle). Models cannot be shared as data across D4's two engines.
- Recommendation: keep correlation declarative (Shape A `TraceModel` or the compare winners from D4), and let Starlark own only source decoding.

## 7. Verdict

- **Pros:** Smallest definition and clearest control flow of the shapes: 7 to 53 lines per source, 85 for GitHub, including in-script HMAC verify (`hmac.equal` constant-time) and dedup ids. The sandbox story is strong and cheap (step limit, no IO, deterministic, `load` restricted). Real tracebacks. Pack unit-testing is trivial. One language covers verify, parse, normalise and (if wanted) correlate. Cost is small: +0.7 MB, ~50 µs per delivery.
- **Cons:** Needs programmer-level skills, and Starlark's missing features (`%02d`, `try`, `while`) bite. No static schema, so typos in `"media.tmdb"` key names are silent until correlation. Memory and wall-time are not bounded. Go-side validation of returned shapes lacks source positions. A second language next to YAML config. Correlation in Starlark is possible but expensive and fragile, see section 6.
- **Surprises:** (1) Recursion-off means `on_event` cannot replay parked events by calling itself. (2) Season-pack fan-out was easiest as ONE event with repeated keys, but it pushes the "which episodes are done" bookkeeping to the correlator. (3) `Event.ID` for the queue poll is "" (no dedup), so polls rely on the correlator ignoring repeats. (4) The research doc's "~20 µs incl. JSON decode" holds for the handler alone, but verify (HMAC) and request marshalling bring it to ~50 µs.
- **Open questions for the owner:** Who writes packs, homelab users or developers? Is a second language acceptable? Should `event()` validate key names against a registry? Should the dedup/state belong to the host (a TTL KV) rather than the script?
- **Would you build on this? (with changes):** Yes for source definitions, as shape B: a YAML skeleton (auth presets, routing) with a Starlark `handle()` for the payload-to-Event step, which is where all of Overseerr/Radarr/Sonarr/SAB/NZBGet/GitHub landed in under 300 lines. I would not use it for correlation, and would add: validation in `event()` with source positions, a registry of key names, a wall-clock cancel, and a `test_*` convention for pack tests. A pack-only YAML preset for simple apps would help non-programmers.

## Notes and caveats

- Shared fixtures were not edited. Nothing copied from `internal/` or `cmd/`. `corr` and `defstar` are this prototype's own code.
- Known limits of the models: a `check_suite` delivered after its `workflow_run` completed is dropped (the CI span has already been exported); the superseded-grab loop also closes still-open grabs with end = start.
- Files: `packs/*.star`, `corr/models/*.star`, `examples/buggy_*.star` (plus a copy of `common.star` for `load`), tests in `defs_test.go`, `scenarios_test.go`, `extras_test.go`.
