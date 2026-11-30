# RESULTS: `def-yaml-expr`

- **Decision area:** D6 definition DSL (research 04, "Shape A")
- **Approach in one sentence:** Each source is one YAML `Source` document with a typed auth preset (`bearer`, `basic`, `hmac` with configurable header, encoding, prefix, algorithm and signed content, plus `standard-webhooks`) and expression leaves for match, classify (`type`), extract (`keys`, `attrs`, `id`) and fan-out (`for_each`). The same YAML shape is compiled by two interchangeable engines, CEL (`cel.dev/cel-go` v0.33.4) and expr (`expr-lang/expr` v1.18.1). Span naming is a second document kind, `TraceModel`, whose leaves are expressions too.
- **Commit/date, Go version, OS:** uncommitted working tree on `exp/otel-sidecar-design`, 2026-11-30, go1.27.1 linux/amd64, 4-vCPU Xeon @ 2.1 GHz.
- **How to run:** `cd prototypes/def-yaml-expr && go test ./...`. Add `-v -run 'TestBrokenConfigs|TestHotReload'` for the log output quoted below. Benchmarks: `go test -run XXX -bench . -benchtime 2000x .`. Size probe: `go build -trimpath -ldflags="-s -w" -tags cel ./cmd/sizeprobe` (tags `hello`, none, `cel`, `expr`, `cel,expr`).
- **Scope note.** This prototype covers the **definition half** only (raw delivery → `fixtures.Event`). It has **no correlator**. To check span shape I wrote a deliberately dumb "key-join emitter" (`def/sanity.go`, 174 lines): dedup by `Event.ID`, union-find over `join_keys`, and span names taken from `TraceModel` expressions. It has no state, no lifecycle, no restart and no out-of-order buffering. Everything about parents, timestamps, status and trace splitting is therefore **not tested** (see section 1).

## 1. Fixtures

Test: `TestFixtures/<engine>/<letter>-<scenario>` (14 subtests, both engines). `TestEnginesAgree` also asserts byte-identical `Event` JSON from CEL and expr for all 68 deliveries.

| # | Scenario | Pass? | Test name | Notes (variation chosen, deviations) |
|---|---|---|---|---|
| a | arr-movie-happy | y | `TestFixtures/{cel,expr}/a-arr-movie-happy` | Definition-level checks only. Span-name multiset matches (the optional `wait` span is not emitted). |
| b | arr-series-season-pack | y | `.../b-arr-series-season-pack` | Fan-out choice: **one Event for the Grab carrying 10 repeated `media.episode` keys**, plus a `media.episodes` list attr. Sonarr's per-episode Download webhooks use `for_each: body.episodes` (1 Event per episode in the webhook). Emitter output is 1 grab, 1 download, 10 imports. |
| c | arr-upgrade | partial | `.../c-arr-upgrade` | Events, keys and attrs are right (torrent protocol comes from `downloadClientType`, no `isUpgrade` needed on Grab). **Splitting into attempt 1 and 2 (two traces and a link) is correlation, not definition.** The key-join emitter sees one tmdb group, and the test asserts that explicitly (1 group, one fewer root). It does not claim two traces. `media.attempt` and `media.upgrade_reason` are skipped in the attr check (list below). |
| d | arr-restart-midflow | partial | `.../d-arr-restart-midflow` | The `control: restart` event is skipped. The definition layer is stateless, so there is nothing to restart. Restart-stable IDs and the non-zero download span are correlator properties and are **not tested here**. Reload (a related property) is tested in `TestHotReload`. |
| e | arr-out-of-order-dup | y (definition level) | `.../e-arr-out-of-order-dup` | The Radarr `Test` event yields 0 Events (drop rule). `grab-dup` and `dl-done-dup` yield Events whose `id` equals the earlier one (`radarr:grab:<downloadId>`, `sabnzbd:done:<nzo_id>`) and the emitter dedups exactly 2. Out-of-order tolerance is the correlator's job. The emitter orders by `Time`, which only shows that the Events carry the right source time. |
| f | arr-multi-day | y (definition level) | `.../f-arr-multi-day` | The Radarr queue poll (`kind: poll`, `for_each` over `records`) produces `radarr.queue.issue` Events (`error.message`, `queue.status`, key `download.id`) that join to grab-1 and download-1. The correlator turns them into a span event. Backend rendering not run. |
| g | github-pr-to-deploy | y | `.../g-github-pr-to-deploy` | HMAC-SHA256 verified by the YAML auth preset. `ping` is dropped. Emitter output: T1 `pull_request #42` + `CI`, T2 `Deploy` + `deploy production`, and **one link T2→T1** through `links: {from: vcs.sha, to: vcs.merge_sha}`. No `media.*` anywhere. |
| h | network-arr-grab | n/a | | Not a definition-prototype scenario (raw HTTP pairs for the capture spike). |

**What is automated** (per scenario, per engine):
- Every non-dropped event yields at least 1 Event. Dropped events yield 0, or only IDs already seen.
- `Event.Time` equals the fixture `at`.
- Trace count (except c), span name **and kind** multiset (non-optional spans), link count, and the dedup count.
- For each non-optional expected span: every `attrs` value and every `attr_keys` entry must be present on the union of that span's `start_event` and `end_event` Events (end event wins). Values are compared as strings, as the fixtures README allows.
- No secret (any fixture credential, the Basic header, the SAB/Sonarr API keys) and no email address appears in `Keys` or `Attrs`. `Raw` is excluded, per contract.

**Expected attrs skipped on purpose** (the `correlatorOwned` map in `fixtures_test.go`):

| Attr | Why a definition cannot produce it |
|---|---|
| `media.attempt` | attempt counter is correlation state |
| `media.upgrade_reason` | upgrade detection compares two attempts |
| `media.imdb_id` on the Overseerr-rooted request span | Overseerr payloads have no imdb id. Only Radarr's grab does, so the correlator has to copy it. |

**Checked only by hand or not at all:** parents, `start`/`end` timestamps beyond `Event.Time`, span status and `error_type` (the Events carry `error.type: download.failed` and `download.status`, but nothing maps them to span status here), links for c, root-closing rules, restart invariants. Those belong to D4 prototypes.

## 2. Size of the definition

Line counts are `wc -l` of the YAML in `packs/cel/`. The expr pack has the same line count per file, and 56 of 371 lines differ only in expression syntax. There are no comment-only or blank lines to subtract (inline comments are rare).

| What | LOC | Files | Notes |
|---|---|---|---|
| Config/script to express the *arr sources (Overseerr, Radarr, Sonarr, SAB, NZBGet) | **215** (+19 for the optional Radarr queue-poll source = 234) | 5 (+1) | Overseerr 28, Radarr 47, Sonarr 57, SABnzbd 41, NZBGet 42, Radarr queue poll 19. Includes auth, protocol classification, 10-episode fan-out, dedup IDs, redaction by allow-list. Radarr, SAB and NZBGet use YAML anchors to share key and attr blocks. SAB and NZBGet are almost the same file (41 vs 42 lines): there is no cross-file reuse. |
| Config/script to express the correlation model for *arr | **20** | 1 (`arr-model.yaml`) | **Not a correlation model.** Join keys plus span names for the sanity emitter only. Real lifecycle, attempts and long-span handling are untouched. |
| Config/script to express GitHub (source + correlation) | **94 + 23 = 117** | 2 | Source 94 (HMAC auth, 5 event families, drop `ping`, delivery-ID dedup, merged/deployment status mapping). Model 23 (join keys, cross-trace link rule, root and span names). |
| Go engine code written for this prototype (excluding tests) | **1,579** | | `def/` 1,357 (schema 205, load/compile 310, run 230, auth presets 253, values 137, engine interface 48, sanity emitter 174), `celeng` 145, `expreng` 77. Test code is another ~700 lines. The 174-line sanity emitter is throwaway, and `standard-webhooks` is a preset no fixture needs. |

## 3. Correctness properties

| Property | y/n | Evidence |
|---|---|---|
| Trace/span IDs stable across restart (fixture d) | n/a | The definition layer has no IDs. Event `id` and `keys` are pure functions of the payload, so they are trivially restart-stable. The d subtest only checks that. |
| Download span not zero-length after restart | n/a | Correlator property |
| Fan-out correct (b) | y at definition level | `TestFixtures/*/b-*`: 1 grab Event with 10 `media.episode` keys, 10 import Events (one per episode), 1 download. No superseded or error markers are produced. Root-closing is the correlator's. |
| Out-of-order handled (e) | n/a / partial | Events carry the join keys regardless of order, and the emitter (which sorts by `Time`) parents nothing. The real check is the correlator's. |
| Duplicates handled (e) | y (identity only) | Duplicates get identical `Event.ID`s (templated from content) and the emitter drops them. Whether the correlator keeps its dedup bucket bounded is its problem. |
| Upgrade link points to a real, non-zero span ID (c) | n/a | No span IDs here. The linking rule itself (`links: {from, to}`) works for g. |
| GitHub flow expressed without media-specific code (g) | **y** | `github.yaml` and `github-model.yaml` use only `vcs.*`, `cicd.*` and `deployment.*`, and the engine has no media code. The same Go binary loads both packs. |
| Secrets never exported (auth headers everywhere) | y at definition level | Attrs are allow-listed per rule, so nothing leaks by default, and the test scans every Event's keys and attrs for all fixture credentials. `Raw` still contains the payload by contract. Auth headers are never copied into `Raw` (it is the body only). |

Auth presets are tested in `TestAuthPresets` (15 cases × 2 engines, plus a tampered GitHub body and a Radarr request with no `Authorization`): sha256 hex with prefix, sha1 hex (`X-Hub-Signature`), base64 without prefix, `{ts}.{body}` signed content with tolerance (and a stale timestamp rejected), `standard-webhooks`, bearer with a custom header and empty prefix, basic, wrong credentials, a missing signature header, and `when_secret_empty` reject (default) vs skip. A wrong preset field combination is a load-time error (see section 5, bad-auth).

## 4. Backend render (Tempo + Jaeger)

n/a. This prototype emits normalised `Event`s, not spans, so there is nothing to export. **Unverified** for all rows.

| Scenario | Tempo | Jaeger |
|---|---|---|
| a | n/a | n/a |
| b | n/a | n/a |
| c | n/a | n/a |
| f | n/a | n/a |

## 5. Cost

Machine: 4-vCPU Xeon @ 2.1 GHz, go1.27.1.

| Metric | Value | How measured |
|---|---|---|
| Binary size delta (stripped, `-trimpath -ldflags="-s -w"`) | hello world **2.24 MB** → YAML + `def`, no engine **3.42 MB** (+1.17). **+CEL 12.98 MB (+9.56 vs the no-engine baseline)**, **+expr 5.19 MB (+1.77)**, both 13.89 MB. | `cmd/sizeprobe` with build tags. **The baseline is not "hello world + OTel SDK"** (this module has no OTel dependency, and the prototype rules forbid importing the repo's). The 2 MB of OTel SDK would be shared, so the engine deltas should hold. Research 04 measured CEL at +7.1 MB on a binary that already links the OTLP gRPC exporter, because protobuf is shared. That is **unverified here**. |
| Added dependencies | expr: **0 new modules** (go.yaml.in/yaml/v3 is already needed by the loader). 21 non-std packages in the build, all from expr itself plus yaml. CEL: **7 new modules** (`cel.dev/expr`, `antlr4-go/antlr/v4`, `golang.org/x/exp`, `golang.org/x/text`, `genproto/googleapis/api`, `genproto/googleapis/rpc`, `google.golang.org/protobuf`) and 83 non-std packages. | `go list -deps`, `go.mod` |
| Rough µs/event, ingest to expression result | **CEL 47 µs/event, expr 42 µs/event** (auth + JSON decode + definition, averaged over all 68 fixture deliveries). `encoding/json` decode alone is **25.8 µs/event**, so the definition itself is about 21 µs (CEL) and 16 µs (expr). The mean is dominated by the large GitHub and *arr bodies (~1.5-5 kB). | `BenchmarkHandle`, `BenchmarkJSONOnly`, `-benchtime 2000x` |
| Expression-only cost (pre-decoded body) | Radarr grab: CEL 12.1 µs / 134 allocs vs expr 5.3 µs / 86. Sonarr 10-episode grab: CEL 35.1 µs / 490 allocs vs expr 20.3 µs / 240. GitHub `workflow_run`: CEL 7.7 µs vs expr 4.4 µs. | `BenchmarkEvalOnly` (`-benchtime 300x`; noisy, ±15%) |
| Cold compile of the whole pack (9 files, 371 lines of YAML) | CEL **17 ms**, expr **7.5 ms** | `BenchmarkLoadPack` |
| Memory / state size after all fixtures | **Unverified** (not measured). The definition layer keeps no per-event state: compiled programs are immutable and safe for concurrent use (`TestHotReload` serves from 4 goroutines). | |
| Persistent state format and location | None. The definition layer is stateless. | |

## 6. Fit

### Type checking, error quality, hot reload (extra axes requested)

**Type checking.** Both engines check expressions at load time with the declared variables (`body` and fan-out items as dynamic, `headers` as `map<string,string>`, `vars` as a map, `source` and `path` as strings), against the field's expected kind (`match` must be bool, `for_each` must be a list). Most mistakes are caught before any traffic arrives. Neither engine can check field paths of the payload, because `body` is dynamic. A misspelt `body.movie.titel` compiles and fails at runtime (CEL: `no such key`). Ahead-of-time schema checking would need a declared payload schema per app. Two limits specific to one engine:
- CEL's static types are stronger: `1 + 'a'` is rejected as "no matching overload for '_+_' applied to '(int, string)'". The checker also knows `.map`, `.filter` and `startsWith` signatures on typed values.
- expr needs a Go sample value for each declared variable. A nil sample is typed `nil` and rejects every field access, so `body` is declared as `map[string]any`. A payload whose top level is an array would be mis-typed.

**Error messages for broken configs** (`TestBrokenConfigs -v`, 12 files × 2 engines in `testdata/broken/`, plus 1 runtime case). Every error carries `file:line:col` of the offending YAML **value**, the YAML path (`spec.events[0].match`) and the engine's message with a caret. All errors in a file are reported in one pass (`three-errors.yaml` yields 3). Selected output:

```
unknown-variable.yaml:8:14: spec.events[0].match: ERROR: <input>:1:1: undeclared reference to 'bodyy' (did you mean 'body'?)      [cel]
unknown-variable.yaml:8:14: spec.events[0].match: unknown name bodyy (1:1)                                                       [expr]
typo-function.yaml:8:14:   spec.events[0].match: ERROR: <input>:1:10: undeclared reference to 'lowerCase'                           [cel]
typo-function.yaml:8:14:   spec.events[0].match: unknown name lowerCase (1:1)                                                    [expr]   <- no "did you mean" in either
match-not-bool.yaml:8:14:  spec.events[0].match: expression must return bool, but its type is string                              [cel]
match-not-bool.yaml:8:14:  spec.events[0].match: expected bool, but got string                                                   [expr]
type-mismatch.yaml:11:27:  ...attrs["media.size_bytes"]: found no matching overload for '_+_' applied to '(int, string)'         [cel]
type-mismatch.yaml:11:27:  ...attrs["media.size_bytes"]: invalid operation: + (mismatched types int and string) (1:3)           [expr]
syntax-error.yaml:8:14:    spec.events[0].match: ERROR: <input>:1:26: Syntax error: missing ')' at '<EOF>'                      [cel]
syntax-error.yaml:8:14:    spec.events[0].match: unexpected token EOF (1:25)                                                     [expr]
fanout-wrong-name.yaml:13:24: spec.events[0].keys["media.episode"]: undeclared reference to 'episode'                           [cel]   (the `as:` name is `ep`)
unterminated-template.yaml:9:13: spec.events[0].type: unterminated {{ in template "x.{{ body.eventType"                          [both]
bad-attr-type.yaml:11:35: ...attrs["media.size_bytes"].type: "integer" is not one of string, int, bool                           [both]
three-errors.yaml:  3 positioned errors, then the caret excerpts, in one report                                                   [both]
runtime: source radarr (radarr.yaml:19:21) events[grab].keys.media.tmdb: bad payload: no such key: movie                          [cel]
runtime: source radarr (radarr.yaml:19:21) events[grab].keys.media.tmdb: bad payload: cannot fetch tmdbId from <nil> (1:12)      [expr]
```

Rough ranking: they are about equal and both good. CEL's carets are a little more precise and it offers "did you mean" for variables. Its syntax errors can be long (an ANTLR token set, see `three-errors`). expr's messages are shorter and read better. Weak spots **in the loader, not the engines**:
- Unknown YAML field (`mach:`) from the strict decoder has a line number but no column and no YAML path: `unknown-yaml-field.yaml: yaml: unmarshal errors: line 8: field mach not found in type def.Rule`.
- Auth preset errors are positioned `1:1` and name only the field (`bad-auth.yaml:1:1: spec.auth: auth.header is required for preset hmac`). `bad-auth.yaml` also has `encoding: base32`, which is only reported after the first is fixed.
- A runtime error names the exact YAML leaf (`radarr.yaml:19:21 events[grab].keys.media.tmdb`) but a missing key in one optional field aborts the whole delivery (see Cons).

**Hot-reload feasibility: yes, cheap.** `def.Live` holds `atomic.Pointer[Set]`. `TestHotReload` (both engines, also green under `go test -race`) reloads a temp copy of the pack twice while 4 goroutines hammer `Handle`: a broken edit is rejected with the old set still serving, a good edit goes live, and ~2,000 concurrent deliveries across both reloads produced 0 errors. A full-pack recompile is 7-17 ms. This works because `Source` definitions are stateless. **Not covered:** hot-reloading a `TraceModel` while traces are in flight (needs the correlator, and is open question 10 of research 04), file watching (only a function call), and CEL env-cache growth over many reloads (**unverified**).

### CEL vs expr verdict table (same YAML shape, 9 files, 68 deliveries, identical output)

| Axis | CEL v0.33.4 | expr v1.18.1 | Winner |
|---|---|---|---|
| Fixtures a–g | pass | pass | tie (outputs byte-identical) |
| Binary size delta | +9.56 MB | +1.77 MB | expr (about 5×) |
| New modules / packages | 7 / 83 | 0 / 21 | expr |
| µs/event (with JSON) | 47 | 42 | expr (small, JSON dominates) |
| Expression-only cost | 1.7-2.3× expr, about 1.7-2× the allocs | | expr |
| Cold pack compile | 17 ms | 7.5 ms | expr |
| Static type check | stronger (typed overloads, optionals, `map<string,string>` for headers) | weaker, needs a Go sample type per variable | CEL |
| Absent-field handling | optional chaining `body.?a.?b` (with `.orValue()`), `has()`, otherwise runtime `no such key` | `body.a?.b`, `?? default`; missing map key is `nil` | expr (shorter, less ceremony) |
| Verbosity (YAML) | `.?` chains and `.orValue('')`; quoting needed: `.?` inside a YAML flow map `{ expr: "body.?x", ... }` is a **parse error unquoted** | `?.` and `??`; also readable | expr |
| Lists and strings | method style `body.episodes.map(e, …)`, needs `ext.Strings` / `ext.Lists`; JSON numbers are doubles, so `int()` casts and the host `fmt()` helper (CEL `format()` has no `%02d`) | `map(xs, …)` with `#`, `lower(s)[6:]`, `startsWith` as an operator, `not in`. Needed the same host `fmt()`. | expr (a little), tie on the host helper |
| Error messages | precise carets, "did you mean", long syntax errors | shorter, clear | tie |
| Sandboxing / cost limits | `CostLimit` per program | `MemoryBudget` per run (allocation only, no step limit seen) | CEL (**partly unverified**: the limits are configured but not stress-tested) |
| Familiarity | k8s / Envoy / Firebase users know CEL | smaller community, Go-centred | CEL |
| Portability of expressions between engines | 56 of 371 YAML lines had to be rewritten for the other engine (null/nil, `.?` vs `?.`, `startsWith` as method vs operator, `map`/`filter` placement). Everything else (structure, templates, auth, `for_each`, `drop`, anchors, `type:` coercion) was shared. | | |

**Verdict: expr**, unless the owner wants CEL specifically for its static types and ecosystem familiarity. For these definitions the extra CEL type safety found no bugs that expr missed, because the dynamic `body` carries most of the risk, while the cost of CEL is a 9.6 MB binary, 7 modules, and noisier absent-field syntax. The YAML shape does not depend on the choice, so the decision can be reversed later at the cost of rewriting about 15% of the expression lines.

### Fit questions

- **Collector-receiver compatibility (D3):** **with changes.** The definition layer is pure functions plus compiled programs, with no goroutines, disk, CGO or VM, so it could run inside a receiver or a processor. The blockers are config shape (this is a `kind/apiVersion/metadata` document, not `confmap`, though it can be loaded from YAML) and that the OTel Collector's `webhookeventreceiver` is logs-only (a logs→traces connector is the native path). With CEL the extra 7 modules (protobuf in particular) may collide with the collector's pinned versions. **Unverified** in a real collector build. Not OTTL-compatible: the expression language is not portable to `transformprocessor`.
- **User learnability (1–5): 3 / 5 with expr, 2.5 / 5 with CEL.** A homelab user adding a new webhook app can copy `sabnzbd.yaml` (41 lines) and change a few fields. `match`, `type`, `keys`, `attrs` read naturally, and load-time errors point at the exact YAML line. But the leaves are real expressions: they need to know the payload field names, that numbers are floats, that missing fields are `nil` (expr) or need `.?` and `.orValue` (CEL), when a YAML scalar needs quoting (`:` followed by a space, `{`, `!`, `.?` inside flow maps), and the `{{ }}` templates. Nothing teaches them what keys to emit. That depends on the trace model.

## 7. Verdict

- **Pros:**
  - It works for both a media flow and a generic one: all of the *arr sources, SAB, NZBGet, a poll source and GitHub fit one schema with no media code in the engine. GitHub needed only HMAC config (`header`, `prefix`, `algorithm`, `encoding`) and generic `vcs.*` keys. The *arr sources total 215 YAML lines (234 with the queue poll) and GitHub 94 (+23 model).
  - Auth is declarative and complete for these apps (bearer, basic, any-header HMAC with prefix, base64 or hex, timestamps with tolerance, `standard-webhooks`). Misconfiguration is a load-time error, and "empty secret" is an explicit policy (`reject` by default) rather than today's silent skip.
  - Two engines behind one 48-line `Engine` interface produced byte-identical Events on 68 deliveries. The engine choice is reversible.
  - Positioned, multi-error load diagnostics and atomic hot reload (broken edits are rejected, old set keeps serving) came almost for free.
  - Fan-out has two natural forms: `for_each` (N Events per delivery) and list-valued keys (one Event, repeated keys). Redaction is by allow-list, so a secret cannot leak by omission.
- **Cons:**
  - **Absent-field fragility.** A missing required field in any leaf aborts the whole delivery (`no such key: movie`). Every optional field has to be written with `.?` / `?.`, and nothing enforces which fields are optional. A real production definition needs a per-leaf "optional / on error: omit" policy that I did not build.
  - No payload schema, so field typos are runtime errors, not load-time. Both engines only know `body` is dynamic.
  - **No reuse across files** (radarr/sonarr/sabnzbd/nzbget duplicate protocol maps, attr lists and auth blocks). YAML anchors work within one file only. A real pack format would need shared `vars`/`include` or a preset library.
  - YAML is a poor container for expressions: quoting hazards (`.?`, `: `, `!`, leading `'`), and constants such as `media.type: "'movie'"` are ugly. A `const:` form would help.
  - The Event contract carries no position or error policy. Complex logic (the multi-way status mapping in `github.yaml`, the 3-level ternary in `dstatus`) is already at the edge of what is readable in one YAML scalar.
  - CEL costs +9.6 MB and 7 modules, and JSON numbers arrive as doubles so `int()`/`fmt()` helpers are needed.
  - The stateful half (attempts, upgrade links, restart, long spans) is **outside** this prototype. The `TraceModel` here is a sanity emitter, not a correlation model, and it cannot express c (two attempts).
- **Surprises:**
  - The research doc's claim that "CEL would look nearly identical" mostly held: only 15% of expression lines differ, and **structure was 100% shared**.
  - Static types caught fewer errors than expected because `body` is dynamic. The typed `headers` and the bool/list kind checks are the only places they bite.
  - CEL does not accept `.?` unquoted inside YAML flow mappings (parse error), which is a trap for users of `{ expr: ..., type: int }`.
  - CEL's `format()` has no zero-padding (`%02d`), so a host `fmt()` was needed in both engines for `S02E05` keys.
  - Optional (`.?`) results from CEL needed explicit unwrapping to `nil` in the host (`ToGo`) to be omitted cleanly.
  - The Event contract was enough for all seven scenarios without changes. The one pressure point is that **the PR→deploy join needed two key names** (`vcs.sha` and `vcs.merge_sha`) plus a `links` rule, because joining on a shared name would have merged the two traces into one. That is a modelling decision the contract leaves implicit.
  - Fixtures found nothing new in the divergences list; the NZBGet fixture's `download_id` = Sonarr's `drone` GUID worked as documented.
- **Open questions for the owner:**
  1. CEL (types, familiarity, +9.6 MB) or expr (small, fast)? My recommendation is expr.
  2. Missing-field policy: abort the delivery, or omit the leaf and continue (default) with a warning? Which fields may be required?
  3. Do we want a payload schema per source (even a list of required paths) so typos fail at load time?
  4. How should shared logic be packaged (protocol maps, auth blocks, the `S02E05` helper): includes, a `vars` library, or host functions?
  5. Should a source be able to pull (the `poll` kind here only transforms a response; outbound fetching, permissions and cursors are not designed)?
  6. Is `TraceModel` (join keys, `links`, span-name expressions) the right seam, or does it belong entirely to the D4 correlator config? The key-join emitter should not be mistaken for D4.
- **Would you build on this? (yes / with changes / no), in one paragraph:** **With changes.** The source half is solid and small: the YAML shape, typed auth presets, positioned load errors, atomic reload and the `Event` output were all verified against fixtures a–g for two interchangeable engines, and I would build on it using **expr** for the leaves. Before adopting it I would (1) add a per-leaf optional/on-error policy so absent fields do not abort a delivery, (2) add shared definitions or includes, (3) decide the `TraceModel` seam with whichever D4 correlator wins instead of keeping my throwaway emitter, and (4) decide whether polling is in scope. I would not choose CEL unless its static typing or ecosystem familiarity is worth +9.6 MB and seven modules, because that did not buy any checking that matters while `body` stays dynamic.
