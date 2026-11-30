# RESULTS: `def-ottl`

- **Decision area:** D6 definition DSL (shape C, OTTL). Correlation is out of scope, so the output is `fixtures.Event`, not spans.
- **Approach in one sentence:** each source is a YAML pack of real `pkg/ottl` statements (ottllog context). The raw delivery is a `plog.LogRecord` (body = wire bytes, headers = `header.<Name>` slice attributes, the same shape `webhookeventreceiver` produces). The statements set `event_name`, attributes and `tracearr.key.*`, and a 60-line mapper turns the record into an `Event`.
- **Commit/date, Go version, OS:** uncommitted, 2026-11-29, go1.27.1 linux/amd64; `pkg/ottl` v1.5.0, `pkg/ottl/xottl` v0.166.0.
- **How to run:** `cd prototypes/def-ottl && go test ./... && go test -bench . -run xxx .` (`DUMP=1 go test -run TestDump -v` prints the Events; `go test -run 'Error|Missing|Counts' -v` prints the logged measurements).

Layout: `engine.go` (pack loader, run loop, record to Event), `funcs.go` (custom OTTL functions), `ingest.go` (fixture to `plog`), `packs/*.yaml` (6 sources), `fixtures_test.go`, `cmd/size` (binary-size probe only).
Earlier agents left engine/funcs/ingest plus 4 packs and no tests. Reused as is, except: `Explode` renamed `explode` (OTTL editors must start lowercase), YAML flow-lists with quotes (`conditions: [..."x"...]`) fixed in all packs (they never parsed), and sonarr/github packs and all tests are new.

## 1. Fixtures

The seam is Event, and `expected.json` describes spans. So "pass" means: every delivery yields the right number of Events, and everything `expected.json` asks of a span (boundary events, `attrs` key/values, `attr_keys`, span-event names/attrs) is produced by some Event. The one exception is `media.attempt` and `media.upgrade_reason`, which are correlator-derived. It does **not** check parents, timing, links or status, because that is the correlator's job.

| # | Scenario | Pass? | Test name | Notes |
|---|---|---|---|---|
| a | arr-movie-happy | y (Event level) | `TestFixturesEvents/a_*` | 7 deliveries to 7 Events |
| b | arr-series-season-pack | y (Event level) | `TestFixturesEvents/b_*`, `TestSeasonPack` | variation: **one** grab Event with 10 `media.episode` keys + `media.episodes`; 10 import Events with 1 key each; both NZBGet Events. No fan-out needed |
| c | arr-upgrade | y (Event level) | `TestFixturesEvents/c_*` | `media.upgrade_reason` is the correlator's |
| d | arr-restart-midflow | partial | `TestFixturesEvents/d_*` | Events only. The engine is stateless, so a restart is a no-op here; the control event is skipped |
| e | arr-out-of-order-dup | y (Event level) | `TestFixturesEvents/e_*`, `TestDupIDs` | Radarr Test yields 0 Events; the dup deliveries yield Events with the same `Event.ID` as the originals (dedup is the correlator's) |
| f | arr-multi-day | y (Event level) | `TestFixturesEvents/f_*` | queue poll gives `radarr.queue.issue` with `queue.status`/`queue.tracked_state` |
| g | github-pr-to-deploy | y (Event level) | `TestFixturesEvents/g_*`, `TestAuthRejects` | HMAC-SHA256 verified in the pack; `ping` yields 0 Events; generic `vcs.*`/`cicd.*`/`deployment.*` only |
| h | network-arr-grab | n/a | | not a capture prototype |

Automated: dropped-event count, boundary events, span attrs and attr_keys, span-event names. The fixture HMACs are checked by `fixtures.VerifyGitHub` as a positive control. Also automated: tampered body, missing header and wrong Basic auth are rejected (`TestAuthRejects`), and no secret or header leaks into Events (`TestNoSecretsInEvents`).
By hand (read the `DUMP=1` output): the Event type and key shapes for a and g. Event/key names are my choice. The shared contract only suggests them.
The test is not special-cased per fixture. The checks are generic over `expected.json`, but the dup rule in (e) is deliberately lenient, as described above.

## 2. Size of the definition

Non-blank, non-comment YAML lines (the statement+condition count is in brackets).

| What | LOC | Files | Notes |
|---|---|---|---|
| *arr sources (Overseerr, Radarr, Sonarr, SAB, NZBGet) | 194 (147) | 5 | Overseerr 30, Radarr 71 (incl. queue poll), Sonarr 54, SAB 19, NZBGet 20. Several lines are over 150 chars, since OTTL has no variables or macros (`log.cache["b"]["release"]["indexer"]` repeated) |
| Correlation model for *arr | n/a | | OTTL is per-record and stateless; research 03 §7 reaches the same conclusion |
| GitHub (source) | 79 (63) | 1 | includes 5 per-event-type groups. Correlation n/a |
| Go engine code for this prototype (excluding tests) | 585 | 3 | engine 335, funcs 187, ingest 63. `explode`+`VerifyHMAC`+`SecureEquals`+`Secret` are about 130 of them |

## 3. Correctness properties

Correlation properties are the correlator's, so mostly n/a. Rows are answered for what the definition layer contributes.

| Property | y/n | Evidence |
|---|---|---|
| IDs stable across restart (d) | n/a | stateless; Events are a pure function of the delivery (same input, same output) |
| Download span not zero-length after restart | n/a | |
| Fan-out correct (b) | y for the definition layer | `TestSeasonPack`: 1 grab Event (10 episode keys), 1 queued/done pair, 10 import Events; no superseding is possible at this layer |
| Out-of-order (e) | n/a | Events carry source `Time`, and order does not matter to the definition |
| Duplicates (e) | y (ID only) | `TestDupIDs`: dups get an identical `Event.ID` (content-derived for *arr, `X-GitHub-Delivery` for GitHub) |
| Upgrade link (c) | n/a | |
| GitHub without media-specific code (g) | y | `packs/github.yaml` uses no `media.*`; the same engine binary runs both |
| Secrets never exported | y | `TestNoSecretsInEvents`; `header.*`/`tracearr.*` are stripped in `toEvent`. Secrets come from `Secret("name")` so statement text (which OTTL prints in errors) never holds one; auth conditions are truncated in errors |

## 4. Backend render (Tempo + Jaeger)

n/a: no spans are produced. Not run.

| Scenario | Tempo | Jaeger |
|---|---|---|
| a, b, c, f | n/a | n/a |

## 5. Cost

| Metric | Value | How measured |
|---|---|---|
| Binary size delta | **+8.1 MB** (13.6 MB vs 5.5 MB) | `go build -trimpath -ldflags="-s -w"` of `cmd/size` (engine + OTTL + xottl + pdata + yaml + fixtures loader) vs a hello-world with `otel/sdk` v1.46.0 + `tracetest`. The baseline is a scratch module (not in the repo). Part of the delta is pdata/featuregate/zap, which a real Collector build would share |
| Added dependencies | 27 contrib/collector-style packages in the build; `go list -deps` counts 195 dotted packages vs 55 for the baseline; `go.mod` has 7 direct requires, 48 total | `go list -deps . \| grep -c '\.'` |
| µs/event | 20.6 (movie, 1 delivery, mixed), 44.8 (season pack), 65.5 (GitHub, includes HMAC over a ~4-5 KB body) per delivery, 91-475 KB and 1.8k-8.9k allocs per scenario pass | `go test -bench . -benchtime 2000x`. Includes a `plog.CopyTo` per delivery (needed as `explode` mutates), so slightly pessimistic. 4 vCPU box, single goroutine. Plenty for webhook rates (about 15-50k deliveries/s/core), but 5-10x slower than a hand-written Go mapper would be (**unverified**, not measured) |
| Memory / state after all fixtures | none retained; state is per call | stateless by design. RSS **unverified** |
| Persistent state | none | |

## 6. Fit

- **Collector-receiver compatibility (D3): yes for the statements, with changes for the rest.** The statements are valid `transformprocessor` config as written: `log_statements` shape, `log.*` paths, standard converters. The exceptions are `Secret`, `VerifyHMAC` and `SecureEquals` (custom) and the `tracearr.*` attribute convention. Those three could ship as a contrib-style OTTL function set inside a custom Collector build. A pure-Collector pipeline `webhookeventreceiver` to `transform` to a connector is feasible but not pleasant: (1) `webhookeventreceiver` has one path/port per instance, so 6 instances; (2) HMAC is only available through its `hmac_signature` option, and Overseerr/Radarr/Sonarr use Bearer/Basic, which the receiver only supports via `required_header` (so a header equality check, not a secret-hiding one); (3) polling (queue poll) has no receiver; (4) per-source routing needs the `routing` connector or one pipeline per path; (5) the connector (correlator) is a real custom component anyway. I did not build or run a Collector pipeline (**unverified**), and the `webhookevent` receiver's header/body shape was copied from its README, not run.
- **User learnability (1-5): 2 / 5.** A homelab user must learn the OTTL grammar with its path syntax (`log.cache["b"]["x"]`), editor/converter case rule, `where` clauses and a `tracearr.key.*` convention; there are no variables, no loops except experimental lambdas, no comments inside a statement, and long lines. Plus: the Collector docs, Grafana blogs and the transform-processor playground apply to the same syntax; anyone who has already written a `transform` block will feel at home (reading the fixed shape is easy, writing a Sonarr pack from the Radarr one took me minutes). Minus: errors name the statement but not the YAML file or line (see below), and a typo in a payload key silently yields nil.

### Fan-out: "OTTL cannot fan out one payload into many events"

**Confirmed for stock OTTL, refuted only by a hack.**
- Stock: no function in `ottlfuncs` (`StandardFuncs`) appends records (grep of `ottl@v1.5.0/ottlfuncs` finds none), and a statement runs against one TransformContext, so it is 1:1 or 1:0 (via `drop`/filter).
- Workaround that runs and is tested (`TestFanOut`: a 3-record Radarr queue poll yields 3 Events): the editor `explode(source, into)` in `funcs.go`. It type-asserts the exported accessor `TransformContext.GetScopeSchemaURLItem()` (declared to return `ottl.SchemaURLItem` but really the parent `plog.ScopeLogs`), appends clones of the record with `attributes[into]` set to each element, and relies on the outer loop re-reading `LogRecords().Len()`. Guard: the clone group is conditioned on `tracearr.item == nil`, so clones do not explode again.
- Cost of the workaround: it depends on an accidental implementation detail (the item is a `plog.ScopeLogs`), on the host loop visiting appended records (mine does; whether `transformprocessor` does is **unverified**, so inside a stock `transform` it may be a no-op or crash), and on a per-pack two-stage pattern.
- Cleaner alternatives: (a) don't fan out: emit one Event with repeated keys, which is what b needs and what I chose for the season pack (`media.episode` x10 via `MapEach`); (b) do the split in Go before OTTL (the "layered" approach: an ingress that splits `records[]` into one log record each); (c) the Collector's own pattern, a custom receiver/processor. Of the fixtures only the f queue-poll needs a real 1:N, and its fixture has a single record.

### Other findings

- **Error quality** (`TestErrorQuality`, logged output): load-time errors are good: they quote the statement, give column, say `undefined function "ParseJson"`, `incorrect number of arguments. Expected: 2 Received: 1`, and the invalid-path error lists the valid paths link. Custom function errors surface at load too (`VerifyHMAC: unsupported algorithm "md5"`). Gaps: no file/line, since the pack must wrap the error (we add pack+group index); syntax errors say `expected ")" Key*`; `=` vs `==` gives `expected <opcomparison> Value`. Runtime errors quote the statement but not the delivery (`key not found in map`, `strconv.ParseInt: parsing "x"`, `type float64 does not support string indexing`) and are returned per delivery, not per statement.
- **Silent nils:** indexing a missing key on a path (`log.cache["b"]["m"]["n"]`) is nil-safe and returns no error (`TestMissingKeySemantics`), so a typo in a field name fails silently. Indexing the result of a converter (`ParseJSON(x)["m"]["n"]`) errors with `key not found`. Hence the packs parse once into `log.cache` and index the cache.
- Editors lowercase / converters Capitalised: `Explode` failed to parse. The cost is only a naming rule, but it is an easy trip-up.
- `MapEach`/lambda is gated behind `ottl.functions.enableLambda` and `pkg.ottl.functions.enableExperimental` (alpha), and xottl is v0.166.0. Without the gate it reports `undefined function "MapEach"`, which is misleading. Season-pack episode labels (`S02E01`) need it. Without it, use `media.episodes` from the Overseerr side or Go.
- Numbers: `ParseJSON` yields float64, so ids need `String(Int(x))`, else they would print as `1.1234567801e+10`.

## 7. Verdict

- **Pros:** real stable library (`pkg/ottl` v1.5.0), same syntax as `transformprocessor` so statements are portable and tooling and docs exist; good load-time errors; secrets kept out of statement text with `Secret()`; all six packs expressed in about 270 statements with no Go per source; GitHub needed zero media code; custom functions are about 30 lines each.
- **Cons:** +8 MB binary and a 195-package build graph (contrib-aligned, so free in a Collector build); no variables/macros so heavy repetition and long lines; 20-65 µs per delivery; no 1:N, no state, no loops (so no correlation, no polling); typos fail silent; the lambda gate is alpha; no source positions (file/line) in errors; error text is aimed at Collector operators, not homelab users.
- **Surprises:** (1) `GetScopeSchemaURLItem()` exposes the parent `plog.ScopeLogs`, which makes a working fan-out editor possible, but it is a leak, not an API. (2) The earlier packs never parsed (YAML flow lists with quotes), so the previous work was untested. (3) path indexing is nil-safe while converter-result indexing is not. (4) For the fixtures, fan-out was needed in only one place (a 1-record poll); the season pack needs none.
- **Open questions for the owner:** Is Collector-compat (D3) worth the weight, or is the pack format meant for end users? If end users: is a Go pre-splitter acceptable for polls? Should the shared contract define key/attr names (`media.episode`, `cicd.check_suite`)? I chose them. Does the correlator want the 10 import Events as-is or one per file?
- **Would you build on this? with changes.** Use OTTL for the mapping layer only if the project commits to a Collector receiver (D3), where the statements can be pasted into `transform` and users already know the syntax. Do the 1:N split in Go before OTTL, avoid the `explode` hack, give the pack loader file/line wrapping, and generate repeated paths from a small preamble (the cache pattern). If D3 is not going ahead, the weight and learning cost are hard to justify versus the layered YAML+expr style.
