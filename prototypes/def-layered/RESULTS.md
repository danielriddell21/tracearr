# RESULTS: `def-layered`

- **Decision area:** D6 definition DSL (definition half only; produces `fixtures.Event`, no correlator)
- **Approach in one sentence:** YAML packs whose every leaf is an `expr-lang/expr` expression (layer 1, default), with two escape hatches: Starlark hooks per rule (layer 2) and a WASM plugin run by wazero for auth (layer 3). Every layer returns the same raw event, which one shared normaliser turns into a `fixtures.Event`.
- **Date, Go version, OS:** 2026-11-30, go1.27.1 linux/amd64 (expr v1.18.1, wazero v1.12.0, go.starlark.net, yaml.v3)
- **How to run:** `cd prototypes/def-layered && go test ./...` (TestMain builds `plugins/ghsig.wasm` with `GOOS=wasip1`, which is gitignored). Benchmarks: `go test -run XXX -bench . ./...`. Debug CLI: `go run ./cmd/defl <scenario> [packsdir...]`.
- Reused from earlier agents: engine, the expr and Starlark layers, wazero host, ghsig plugin, and the radarr and overseerr packs. I added the sonarr, sabnzbd, nzbget and github packs, `packs-alt/`, the whole test file, the wazero compile cache, and `cmd/`.

## 1. Fixtures

| # | Scenario | Pass? | Test name | Notes |
|---|---|---|---|---|
| a | arr-movie-happy | y | TestFixtures/arr-movie-happy | |
| b | arr-series-season-pack | y | TestFixtures/arr-series-season-pack | One Grab event with 10 `media.episode` keys (fan-out left to the correlator); one event per Download delivery |
| c | arr-upgrade | y | TestFixtures/arr-upgrade | Definition-level only. The link and attempt numbers belong to the correlator |
| d | arr-restart-midflow | y | TestFixtures/arr-restart-midflow | The engine is rebuilt from disk on `control`. The definition layer is stateless, so this is trivial and proves nothing about correlation |
| e | arr-out-of-order-dup | y | TestFixtures/arr-out-of-order-dup | Duplicates yield identical `Event.ID`s (dedup is the correlator's job). The Radarr Test event yields 0 events |
| f | arr-multi-day | y | TestFixtures/arr-multi-day | The queue poll becomes `radarr.queue.issue` (Starlark hook) |
| g | github-pr-to-deploy | y | TestFixtures/github-pr-to-deploy, TestJoinKeys | The merge SHA is a second `vcs.sha` key on the PR event, so the deploy run meets the PR purely by SHA |
| h | network-arr-grab | n/a | | Not a definition-layer scenario (network capture) |

Automated, since there is no correlator to give spans: (1) the ping and Test events produce 0 events, and `dropped_events` entries are either 0 events or an ID identical to an earlier event; (2) every other delivery produces at least 1 event; (3) every expected span's `attrs` and `attr_keys` are present, with exact values, in the union of its start, end and span-event Events; (4) span-event `at_event`s produce Events; (5) each expected trace's events are connected through shared (key, value) pairs; (6) no known secret string appears in keys, attrs, type or ID; (7) bad credentials and tampered signatures are rejected.

Not checked here, because they need a correlator (listed in `correlatorDerived` in the test, with the reason for each): `media.attempt`, `media.source`, `media.upgrade_reason`, `media.imdb_id` on the request span, and `download.bytes_downloaded`. That last one is not on the wire for failed downloads, so it is emitted only for Completed, yet the fixture expects it on the failed download span. Span names, parents, timestamps, status and links are **not asserted**. Only the Events are.

## 2. Size of the definition

| What | LOC | Files | Notes |
|---|---|---|---|
| *arr sources (Overseerr, Radarr, Sonarr, SAB, NZBGet) | 169 YAML (about 163 without comments), plus a 27-line Starlark hook | 5 YAML plus 1 .star | overseerr 28, radarr 46, sonarr 50, sabnzbd 22, nzbget 23. SAB and NZBGet are near-copies, because there is no include or template feature |
| Correlation model for *arr | n/a | | Definition-only prototype |
| GitHub (source) | 97 YAML, plus a 124-line Go WASM plugin for auth | 1 YAML plus 1 .go | The preset-only variant is 98 lines with no plugin |
| Engine Go code (excluding tests) | 1114 | 8 | engine 406, expr layer 210, wasm host 187, starlark layer 180, auth presets 107, stubs 24. Also cmd/ 49 and plugin 124. Tests 530 |

## 3. Correctness properties

Only the definition-side halves of these properties are answerable here.

| Property | y/n | Evidence |
|---|---|---|
| IDs stable across restart | n/a | No span IDs. Event IDs are content-derived, so identical across an engine rebuild (TestFixtures/arr-restart-midflow) |
| Download span not zero-length after restart | n/a | Correlator |
| Fan-out correct (b) | partial | One Grab event with 10 episode keys, 10 import events, 1 NZBGet job joined by the drone id (TestJoinKeys). Span shape not checked |
| Out-of-order (e) | partial | The SAB event carries only `download.id`, which matches the Grab's `download.id`. The key-connectivity check passes. Parenting is the correlator's job |
| Duplicates (e) | y at the Event level | Identical `Event.ID` for the duplicates |
| Upgrade link (c) | n/a | Correlator |
| GitHub without media-specific code (g) | y | The pack uses only `vcs.*`, `cicd.*` and `deployment.*` |
| Secrets never exported | y for h-less set | The test scans every Event's keys, attrs, type and ID for the fixture secrets and found none. `Raw` is never put in attrs. Fixture h not run |

## 4. Backend render (Tempo + Jaeger)

n/a for all four rows. This prototype emits no spans. **unverified.**

## 5. Cost

| Metric | Value | How measured |
|---|---|---|
| Binary size (`-trimpath -ldflags="-s -w"`, `cmd/defl`) | hello-world 1.51 MB; YAML + expr only 5.17 MB (+3.66); + Starlark 6.25 MB (+1.08); + WASM (wazero) 8.78 MB (+3.61); everything 9.81 MB. **WASM runtime costs about 3.6 MB** (build tags `nowasm`, `nostarlark`). No OTel SDK in this prototype, so there is no like-for-like OTel hello-world baseline. | `go build` per tag set |
| Added modules | expr + yaml.v3 only: 2. + Starlark: 4 (starlark, x/sys). + wazero: 4. All three: 5 | `go list -deps` |
| µs/event (`go test -bench`, 4-core VM) | L1 expr: SAB 14, Overseerr 23, Radarr grab 37, Sonarr 10-episode pack grab 107. Queue poll (1 event): expr 38, **Starlark 47** (+23%). GitHub PR with preset HMAC auth: 132 (the HMAC and JSON decode over about 6 KB dominate). **WASM auth: 9,450 per call with a fresh instance, 1,484 with a warm reused instance**, against about 100 for the preset | BenchmarkL1_*, L2_*, L3_* |
| WASM start-up | 1.8 s cold compile of the 4.7 MB Go-built plugin (it ran about 1.3 to 1.5 s in each engine load). 73 ms with the wazero disk cache (`DEFL_WASM_CACHE`), 49 ms from the in-memory cache. This is why the first test run took 38 s before I added the compile cache | TestWasmLoadCost |
| Memory / state after all fixtures | Stateless. No heap profile taken: **unverified** | |
| Persistent state | None. Optional wazero compile cache dir | |

The 4.7 MB plugin is the Go (wasip1) build for a 100-line function. TinyGo is not installed here, so I could not measure the 100-200 KB plugin that TinyGo would give. **unverified.**

## 6. Fit

- **Collector-receiver compatibility (D3): with changes.** The layers are pure functions delivery -> events, with no goroutines of their own, so they could sit inside a receiver. The Starlark and WASM layers add dependencies. The packs would need mapping onto `confmap`. Pure Go, no CGO.
- **Learnability: 3 / 5 for layer 1, 1 / 5 beyond.** A homelab user can copy `sabnzbd.yaml` and change field names. For YAML + expr, quoting `'...'` inside YAML, `?.` and `??`, and knowing `body`, `vars` and `item` are all learning. Typo'd function names are not caught at load time (see below). Starlark is readable but is a second language and a second contract (the dict shape). A WASM plugin needs a Go toolchain and a hand-rolled ABI.

### Escape hatches: were they needed?

- **Hatch 1, Starlark:** routed the Radarr `/api/v3/queue` poll through it (filter records in a failure state, flatten nested `statusMessages` into one string). `packs-alt/radarr.yaml` does the same in 8 lines of expr (`for_each: filter(...)`, `flatten(map(...))`, `join`). TestAltPacksEquivalent shows byte-identical Events for all 7 scenarios. **Not needed.** Starlark was marginally easier to read for the nested loop (27 vs about 15 lines), but cost +1.1 MB, a dependency, and 23% more time per event. I found no fixture case that needs it. Honest candidates would be stateful or branchy parsing, such as free-text parsing of release names, which no fixture has.
- **Hatch 2, WASM:** routed GitHub's dual HMAC (`X-Hub-Signature-256` required, legacy sha1 verified if present) through a Go plugin. The 14-line `hmac` preset in `packs-alt/github.yaml` accepts, rejects and tampers identically (TestAuthNegative runs both). **Not needed.** It is also the worst-fitting hatch: 3.6 MB of runtime, a 4.7 MB plugin, 1.8 s cold start, about 15x slower per request than the preset even when warm (about 90x when fresh), and a hand-rolled ABI. It would only earn its place for a signature scheme no preset covers (timestamped, multi-part, or rotating keys). That is an argument for a larger preset list first.
- Conclusion: the layering is sound, and layer 1 expressed every fixture. A layered design that ships without hatches 1 and 2 covers all the fixtures here. If a hatch is wanted, Starlark is the cheaper one.

### Sandboxing (tests: TestSandboxWASM, TestSandboxStarlark)

| Hatch | Timeout | Memory | I/O |
|---|---|---|---|
| expr | No loops in the language. Cost bounded by expression size, plus a VM memory budget I did not test (**unverified**) | same | No I/O |
| Starlark | `spin` equivalent (`range(1e9)` loop) is stopped by the step limit in 1 ms (`too many steps`); the wall-clock timer cancel is also wired | **None.** go-starlark has no memory cap. Not tested, because I did not want to exhaust the VM | `open` is undefined and `load` is refused (tested) |
| WASM (wazero) | `spin()` cut after 101 ms via context (tested). The instance is closed | Page cap enforced: `hog(64MB)` under a 16 MB cap traps (tested) | Only WASI with no FS, env, args or network mounted. Imports listed: wasi_snapshot_preview1 only |

### Debugging experience (TestDebuggingMessages, `cmd/defl`, `Engine.Trace`)

- Good: an expr syntax error at load shows the pack file, rule index and a caret (`p.yaml: rules[0]: when: unexpected token Operator("==") (1:10)`). Unknown YAML fields are rejected (`field whn not found`). A runtime error names pack, rule, field and layer (`x rule r1 (expr): keys.k: invalid operation: string + int (1:12)`). A Starlark error has a real traceback with `inline:boom.star:2:52: in handle`. `Result.Rule` and `Layer` say which rule fired. `defl` prints per-event JSON and a trace line.
- Bad: a misspelled function (`lowercase("A")`) compiles, because `AllowUndefinedVariables` is needed for `body.x` access, and fails only at run time with `cannot call nil`. A WASM trap gives a raw stack trace with anonymous function numbers and no plugin source line. `hog` over its cap reports `unreachable`, not "out of memory". Expression values are all dynamic, so types (string vs int attr) are discovered at run time. Rules are first-match-wins, so an earlier broad `when` silently shadows a later rule.

### Cognitive load

Three languages in total (YAML, expr, Starlark), a fourth (Go) for WASM, and three result shapes (expr fields, Starlark dicts, JSON from WASM). The shared normaliser hides which layer ran from the correlator, which is the point of the design, but not from the pack author, who must know the conventions: `id()` drops zero ids, `[]any` makes repeated keys, nil and "" omit the attr. Without includes, SAB and NZBGet are near-duplicates and the GitHub pack repeats `vcs.repo` and `id:` in each of 5 rules.

## 7. Verdict

- **Pros:** Layer 1 alone expressed all 7 applicable fixtures in about 400 YAML lines. The escape hatches are build-tag removable, and the binary cost is itemised (+1.1 MB Starlark, +3.6 MB wazero). All layers feed one normaliser. Error messages at load time are good.
- **Cons:** Both hatches were unnecessary on every fixture, so the design pays complexity for hypothetical needs. WASM is slow (1.5 to 9.5 ms per call, 1.8 s cold start) and heavy. Starlark has no memory limit. Typo'd functions in expr are caught late. No include or templating in packs.
- **Surprises:** (1) The "awkward cases" in the fixtures (dual HMAC, nested queue records, season-pack fan-out, SHA join) all fell to expr or a preset. (2) Cold wazero compile of a Go-built plugin dominated test time until cached. (3) Fixture-wise: `download.bytes_downloaded` is expected on a failed download but no payload field gives it. I left it out and listed it as correlator-derived.
- **Open questions for the owner:** Is extending presets (auth) and adding expr helper functions preferable to shipping any hatch? Is `Event.Keys` with a repeated `vcs.sha` (head and merge SHA) acceptable for the correlator? Where do shared fragments (include or `extends`) belong?
- **Would you build on this? With changes.** Build layer 1 (YAML + expr) plus a growing auth preset list, and make Starlark an optional build tag, since it is the cheaper and more readable hatch. Drop WASM until a real, non-preset need appears. Fix the late typo errors (compile with a known function and variable set instead of `AllowUndefinedVariables`) and add pack includes.
