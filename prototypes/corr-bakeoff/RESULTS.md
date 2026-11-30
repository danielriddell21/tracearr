# RESULTS: corr-bakeoff (D4: model A vs model C, re-tested against D5, D12, D14, D16, D19, D20)

- **Question:** which correlation model, A (declarative state machine, stored IDs) or C (hashed IDs + explicit store), holds up against the constraints decided since the first prototypes?
- **Status:** a verdict, not a decision. Uncommitted. Go 1.27.1, linux/amd64, 4-core VM, 2026-11-30.
- **Run:** `cd prototypes/corr-bakeoff && go test -count=1 ./` (22 s, no Docker). `go test -v ./ | grep RESULT` prints every number quoted below. `-race` on everything except the 60-day growth and latency runs: clean (36 s).
- **Not run:** Tempo/Jaeger. Both models now emit the same `SpanRec` shape the earlier prototypes sent, and `longspan/RESULTS.md` already covers how backends render each D5 strategy, so I did not repeat it.

## What was built

One Go module, `prototypes/corr-bakeoff`, nothing else touched.

| Package | What | Notes |
|---|---|---|
| `kv/` | D12 seam: `Store.Update(func(Tx))` with `Get/Put/Del/Scan`. `Mem`, `Bolt` (embedded bbolt v1.5.0). | One serializable transaction per delivered event. `Mem.NoIsol` is a negative control (no transactions). |
| `core/` | Shared `SpanRec`, transactional outbox, D5 strategy layer (`hold-open`, `anchor`, `linked`, `events-only`), declared key derivation (`derive:` in a definition file). | Both models call the same 3 hooks: `RootOpen`, `Step`, `RootClose`. |
| `a/` | Model A ported from `corr-a` onto the KV (instance docs, key index, closed index, parked, dedup, janitor). | Random IDs allocated once and persisted. |
| `c/` | Model C ported from `corr-c`, rules moved from Go literals to YAML, state on the KV. | Hashed IDs. |
| `defs/{a,c}/` | `arr`, `github`, `arr-unique` (D20 author keys), `shop` (new pack probe). | The definition language is YAML in both. |
| `adapter/`, `c/adapter.go` | The two earlier hand-coded adapters, unchanged in behaviour. Not judged (D6). | Each model keeps its own, because event type and key names differ. |

Both models were extended where a decided constraint needed it. The extensions are listed in section 8 so the cost is visible; nothing was hidden by tuning only one side.

## 1. Side by side

| Constraint | A | C |
|---|---|---|
| Fixtures a-g, in-memory store | 7/7 | 7/7 |
| Fixtures a-g, bbolt, **real restart (close + reopen file, new engine) after every event** | 7/7 | 7/7 |
| IDs survive restart | yes (persisted, random) | yes (byte-identical to the no-restart run) |
| D16 keys, links, span names in the definition | yes | yes |
| D20 collision: two seasons, separate requests, author key `tvdb+season` | **pass**, 2 traces x 4 spans | **pass**, 2 traces x 4 spans |
| D20 collision: one request for seasons 1,2 then a grab per season (multi-valued key) | pass, no engine change | pass **after +25 LOC** (`wa/` workflow-alias table) |
| D20 collision: reused downloadId, 4 days apart | pass with the **default** keys | fails with default keys (5 of 8 spans); pass after author adds `scope: attempt` to 8 ops |
| D19 neutral label until an import confirms the upgrade | pass | pass |
| D5 all 4 strategies, 6 fixtures (a-f), plain and restart-every-event | 48/48 | 48/48 |
| D12 state behind the KV, bbolt | yes | yes |
| State after 60 days, 1 request / 30 min, TTL 14 d | plateau 6.6k keys, 546 KB | plateau 7.8k keys, 1.0 MB |
| D14 missing optional attr/key | pass (7 fixtures x 2 mutations) | pass (7 x 2) |
| D14 missing **required** join key | degrades silently, 0 warnings, sometimes different output | warns, but loses spans (2 of 4) |
| Concurrent same-key events (10 imports x 100 trials) | 100/100 on 1 engine, 3 engines (mem and bbolt) | 100/100 on 1 engine, 3 engines (mem and bbolt) |
| Same, **no transactions** (negative control) | 73/100 | 0/100 |
| Duplicate delivery x8 at once | applied once, 50/50 | applied once, 50/50 |
| New pack from scratch (D13), in order | pass | pass |
| New pack, terminal event arrives before its shipment is known | **pass** (parked, replayed) | **fails**: root never closes, 0 roots |
| Engine LOC (non-blank, non-comment Go) | 1055 (def 190 + engine 865) | 877 (engine 740 + rules 115 + ids 22) |
| Shared code (`core` 302, `kv` 189) | same | same |
| Definition LOC (arr + github, non-blank non-comment) | 152 | 111 |
| Cost of the D20 author change (diff lines, includes the shared 3-line `derive:`) | 7 | 19 |
| Per-event cost, in-memory / bbolt no-fsync / bbolt fsync (900 events, noisy) | 76 us / 148 us / 1.55 ms | 40 us / 214 us / 1.27 ms |
| Output visible in a backend (arr-multi-day, hold-open) | first span after event 7 of 11 | first span after event 5 of 11 |
| Needs a clock tick to flush | yes, `Advance` (settle windows) | no |

## 2. Fixtures a-g and restart

`TestFixtures` runs every scenario three ways per model: in-memory, bbolt, and bbolt with a close, reopen and new engine after **every** event (the stricter form of fixture d). The checker is the C `expected.json` checker ported to the shared record, so it is strict about span events and link counts.

- All 42 runs pass. `TestRestartKeepsIDs`: C's span, trace and parent IDs are identical with and without restarts. A is checked indirectly (random IDs, so no run-to-run comparison): the checker fails if one expected trace is split across trace IDs, and with the `anchor` strategy every child's parent must equal the anchor root ID that was exported before the restarts.
- One deviation found in the earlier A prototype: it added a root event `request.auto_approved` that `expected.json` does not list (fixture e). The original A checker did not count extra events, so it passed. Removed here (`defs/a/arr.yaml`).

## 3. D16 / D20 key collisions

D16 is met by both: join keys, links and span names are YAML. The pack author's execution-unique key is a `derive:` rule (shared by both, 2 lines: season from `S02E05` and from the request's "Requested Seasons") plus a key choice.

| Case | Default keys | Author keys A | Author keys C |
|---|---|---|---|
| Two separate season requests of one series (`TestCollisionTwoSeasons`) | 1 trace, 7 spans, 4 imports and 2 grabs merged under request R1 (both models) | 2 traces x (root, grab, 2 imports); each grab under its own request | same |
| One request for seasons "1,2", then a grab per season | not run | 1 trace, 2 grabs | 1 trace, 2 grabs, but only after the `wa/` extension (before it: 2 traces, one root with no request id) |
| Same torrent hash grabbed twice, 4 days apart | A: 2 traces x 4 spans (correct) | unchanged | C: 2 traces but 5 spans (second grab, download and import swallowed as "consumed") |

How the author fixes it:
- **A:** change `instance_keys` and `attempt.keys` from `media.type+media.tvdb` to `media.type+media.tvdb+media.season`. 7 diff lines in total including the 3-line `derive:`. A multi-valued key just binds both values to one instance. The reused-hash case needs nothing, because A releases a key when its instance closes (so the hash is free for the next grab).
- **C:** change the workflow template to `tv:{media.tvdb}:s{media.season}` and add `scope: attempt` to every op that uses `download.id` as a phase key (8 ops, 19 diff lines). The `scope` suffixes the phase key with the workflow attempt, which is an engine counter, not a payload field, so the author is picking an engine-internal value. A multi-valued key needed an engine feature (see section 8).

Honest reading: with the right keys both separate the executions. C's collisions come from phase records outliving their trace; the author has to know which ops hold that kind of state. A's come only from keys that are not unique, which is the thing D20 asks the author to think about anyway.

## 4. D19 neutral attempt label

`TestNeutralAttemptLabel`, run with the `anchor` strategy so the open root is observable. After the attempt-2 grab and before its import, the exported anchor root and its link to attempt 1 carry `media.attempt_reason=new_attempt` and **no** `media.upgrade_reason`, in both models. After an import with `isUpgrade=true` the final root and link carry `quality_upgrade`; after an import with `isUpgrade=false` the label stays `new_attempt`. `expected.json` fixture c still passes.

One interaction D19 x D5: an exported anchor cannot be amended, so the anchor keeps the neutral link and the `.complete` summary repeats the link with the final label. A backend therefore shows two links from one trace to attempt 1 under `anchor`/`linked`. It is the same for both models and is in `core/strategy.go`.

## 5. D5 long-span strategies

All four strategies sit behind one interface (`core.Strategy`). A model calls it at three points inside the event transaction and emits what it returns:

| Hook | A calls it | C calls it |
|---|---|---|
| `RootOpen` | when an instance is created (root and trace IDs already allocated; anchor goes out before whatever the first event closes) | in `root.open` when a new attempt starts (IDs derived from the hash) |
| `Step` | when a span is flushed (after its settle window) | when a phase is emitted (immediately, re-emitted with the same ID on amend) |
| `RootClose` | in `closeInstance` | in `root.close` |

| Strategy | What the sink sees | Tests |
|---|---|---|
| `hold-open` | steps as they end, root at close. The live state is in the KV, so a restart loses nothing (an SDK-held span would). | a-f x both models x plain/restart-every-event: pass |
| `anchor` | zero-length root at open, steps as they end, `<root>.complete` with real duration and final attrs at close | pass |
| `linked` | anchor, each step its own trace with a link to the root, summary links every segment | pass |
| `events-only` | one root span at close, steps as span events, nothing before | pass |

Check method: anchor and linked output is reassembled into the logical shape and run through the same `expected.json` checker; events-only is checked for one span per trace with an event per expected child at its end time. Totals: 2 models x 4 strategies x 6 fixtures x 2 restart modes = 96 runs, all pass.

When is the first span visible (arr-multi-day, 11 events; `TestLongSpanVisibility`)?

| | hold-open | anchor | linked | events-only |
|---|---|---|---|---|
| A | after event 7 | 1 | 1 | 11 (at close) |
| C | after event 5 | 1 | 1 | 11 (at close) |

A holds each step until its settle window passes (10 min of event time, to catch late evidence such as a queue poll); C exports at once and re-emits the same span ID when evidence arrives. The cost of C's approach is a duplicate row in Tempo and Jaeger for the amended span (measured in `corr-c/RESULTS.md`, not repeated here).

Neither model makes a strategy hard. The model-specific part is only where the three hooks sit.

## 6. D12 state behind a KV

Single instance, bbolt, store behind `kv.Store`. A shared backend needs the 4 `Tx` methods and "`Update` is atomic and isolated". Both models do all their state work in that one transaction and write their output to an outbox in it, so a crash re-exports instead of losing spans.

State after replaying fixtures a-g into one store: A 32 keys / 4.1 KB, C 17 keys / 2.7 KB.

Growth with a synthetic 60-day run (48 requests per day, 6 events each, 17k events, 1 in 7 is a re-request). `k` = keys.

| After day | 1 | 7 | 14 | 21 | 30 | 45 | 60 |
|---|---|---|---|---|---|---|---|
| A, defaults (closed 90 d, dedup 30 d) | 476k / 37 KB | 3.3k / 266 KB | 6.6k / 533 KB | 9.9k / 801 KB | 14.2k / 1.15 MB | 17.0k / 1.58 MB | 19.8k / 2.0 MB |
| A, TTL 14 d | 476k / 37 KB | 3.3k / 266 KB | 6.6k / 533 KB | 6.6k / 535 KB | 6.6k / 542 KB | 6.6k / 546 KB | 6.6k / 546 KB |
| C, defaults (30 d for everything) | 524k / 65 KB | 3.7k / 464 KB | 7.3k / 930 KB | 10.9k / 1.4 MB | 15.6k / 2.0 MB | 16.2k / 2.1 MB | 16.2k / 2.1 MB |
| C, TTL 14 d | 524k / 65 KB | 3.7k / 464 KB | 7.3k / 930 KB | 7.8k / 999 KB | 7.8k / 1.0 MB | 7.8k / 1.0 MB | 7.8k / 1.0 MB |

(`524k` in the day-1 column means 524 keys; the other columns are thousands.)

- Both plateau at the TTL; both janitors run inside the event transaction, at most once per 24 h of event time, so there is no ticker. A pruning bug was found and fixed in the port (A kept ids of already-pruned instances in the closed index).
- C's plateau is about twice A's because consumed phase records keep their attributes (685 KB of 1.0 MB). Trimming them to a marker after emit would help; not done.
- C's deterministic IDs make TTL unsafe unless the workflow epoch is part of the hash. Without it, a title re-requested after its record is pruned restarts at attempt 1 and reuses the old trace ID. The port adds an epoch to the ID (section 8). A has random IDs and no such hazard.
- Cost per event: in-memory 40-76 us, bbolt without fsync 150-210 us, bbolt with fsync 1.3-1.5 ms (900 events, one run, noisy). A rewrites the whole instance document per touched instance, so a very large pack (a 200-episode series) is O(instance size) per event; **not measured**. C's cost per event is per phase record, but its item list also lives in the grab record.
- bbolt's file lock should enforce "single instance" (D12) but I did not test a second open.

## 7. D14 missing fields, and concurrency

**Missing optional fields.** Dropping descriptive attrs (title, quality, indexer, codec, path, ...) on every event, or the optional `media.imdb` alias key, still passes every fixture on both models (`ignoreAttrs` for the first, strict for the second). A missing name field gives a span named after its role instead of an empty name; this needed a fix in both (C's `span.complete` root as well).

**Missing required join key** (`download.id` dropped from one event of fixture a):

| Event | A: warnings / spans / same as baseline | C: warnings / spans |
|---|---|---|
| import | 0 / 4 of 4 / yes (routes by tmdb) | 1 / 2 of 4 |
| grab | 0 / 4 of 4 / no | 3 / 2 of 4 |
| download.queued | 0 / 3 of 4 / no | 1 / 4 of 4 |
| download.done | 0 / 4 of 4 / no | 1 / 3 of 4 |

Neither aborts. C tells the operator (a rule whose `has:` is not met warns), but throws the event away; A guesses from other keys and says nothing. D14 asked for "skip, warn, continue", so A is missing the warn, C is missing the "degrade". Garbage events (empty type, no keys, no time) produce no error and no panic in either.

**Concurrency** (`TestConcurrentSameKey`): a 10-episode pack, 10 imports delivered concurrently across goroutines, over 1 engine and over 3 engines sharing one store, 100 trials each, expecting exactly 13 spans (1 root, 1 grab, 10 imports). Both pass 100/100 on `Mem` and `Bolt` (the earlier C result of lost updates on a shared store is gone with transactions). The negative control, the same test on a shared store with no transactions, fails: A 73/100, C 0/100, which shows the test can see lost updates. Both models therefore need the same thing from a future shared store: serializable transactions (or an equivalent compare-and-set per key set). Concurrent duplicate deliveries (8 at once, 3 engines) apply once in 50/50 trials for both.

## 8. Extensions made to each model (so the comparison is not hiding effort)

| | A | C |
|---|---|---|
| Needed for the earlier prototype to run on the KV | state split from one gob blob into per-record keys; open-instance marker; sweep gated to once per minute of event time; fix to a closed-index leak | rules moved from Go literals to YAML (115 LOC loader); `Store` interface replaced by transaction adapter; per-run stats; janitor inside the transaction |
| D5 | 3 hook calls (about 12 lines) | 3 hook calls (about 12 lines) |
| D19 | `confirm_attempt` action (about 20 lines) | `new_attempt` on `root.open` and a `root.confirm` op (about 25 lines) |
| D20 | nothing | `scope: attempt` (about 15 lines), `wa/` workflow-alias table and `expandAll` for multi-valued keys (about 40 lines) |
| D12 TTL | none beyond the port | workflow epoch in the hash, `wf/`, `al/`, `wa/` pruning (about 40 lines) |
| D14 | name fallback | name fallback, warn when a rule's `has:` is unmet |

## 9. Complexity and readability for a "mixed" pack author (D13)

Counts are non-blank, non-comment lines. Engine: A 1055, C 877. Definition (arr + github): A 152, C 111. C is smaller on both counts but leans on YAML anchors and merge keys (`&media`, `*import`, `<<:`) to get there, and an author editing it has to understand them.

Same event, "an import closes the grab and maybe the root":

```yaml
# A: reads as a step list per event
- on: [radarr.download, sonarr.download]
  to: imported
  do:
    - {span: import, status: ok, start_from: [download.end, grab.start]}
    - if: {attrs: {media.is_upgrade: "true"}}
      confirm_attempt: {root_attrs: {...}, link_attrs: {...}}
    - {close: grab, status: ok}
    - if: {started_by: [radarr.*, sonarr.*], role_closed: grab}
      close_root: true
```
```yaml
# C: reads as ops, with the join machinery visible in the rule
- on: radarr.import
  has: [download.id]
  via: download.id                 # find the trace through the alias a grab wrote
  workflow: *media
  ops:
    - &import {do: span.instant, role: import, key: download.id, name: "{source}.import", kind: internal,
               start_key: download.id, start_from: [download.end, grab.start], attrs: [...]}
    - &item_done {do: phase.item_done, role: grab, key: download.id, items: media.episode}
    - &confirm {do: root.confirm, if_attr: media.upgrade_reason, set: {...}, link_set: {...}}
    - &close_import {do: root.close, ..., require_closed: grab, key: download.id}
```

Vocabulary to learn: A about 12 words (`start`, `early: park`, `by`, `children`, `settle`, `role_closed`, `started_by`, `start_from`, `close_root`, `confirm_attempt`, ...). C about 14 (`root.open/close/confirm/event`, `alias`, `via`, `phase.open/close/item_done/event`, `span.instant/complete`, `scope`, `require_closed`, `start_key`). A's `states:` list is mostly decorative, as the first A report said.

The from-scratch probe (`defs/{a,c}/shop.yaml`, an order, payment, shipment, delivered flow whose last event carries only a shipment id): A 13 lines, C 20 lines, both correct in order and with a restart after every event. With the terminal event arriving **before** the shipment event (a very ordinary webhook race), A parks it and replays it (complete trace); C ends with payment and shipment spans and no root, because C can park a closed phase waiting for an alias but cannot park a `root.close`. That is a data-loss path an author cannot see from the YAML.

Where C is easier: explaining *why* a span has a given ID ("hash of these keys"), and no clock tick is needed to flush (A's `Advance` must be called by a ticker in the real shell, or settled spans wait for the next event).

## 10. Failures and gaps found

1. **C, out-of-order terminal event** (`TestNewPackFromScratch`): `root.close` cannot be parked; the root is silently lost. Fixable in the engine; not fixed here.
2. **C, reused downloadId** with default keys: the second grab, download and import vanish (5 of 8 spans). Fixed only by the author scoping 8 ops to the attempt.
3. **C, TTL hazard**: pruning workflow records reuses trace IDs unless an epoch is hashed in (done here; it changes every ID the earlier C prototype produced).
4. **C, state size**: consumed phases keep their attributes, plateau about 2x A.
5. **A, silent degradation** on a missing required key (no warning; sometimes a different shape than the full flow).
6. **A, needs a ticker**: spans and idle timeouts only advance on events or an explicit `Advance`.
7. **A, authored-spec drift** found: the earlier A emitted an extra root event on `auto_approved` that `expected.json` does not allow (fixed).
8. **Both, D19 under anchor/linked**: two links to the prior attempt (neutral on the anchor, final on the summary).
9. **Both**: all concurrency safety depends on the store giving serializable transactions. A shared store without them loses updates (73/100 and 0/100 complete).
10. **Not measured**: very large instance documents (A), a real shared backend, Tempo/Jaeger render of the new anchor summary link, second-open of the bbolt file, Collector pdata path.

## 11. Verdict

**A.** Reasons, in order of weight:

1. **The decided constraints fall on the author more heavily under C.** D20 makes the pack author responsible for execution-unique keys. In A that is a key list (7 diff lines, and the reused-id case needs none). In C the same job needs 19 diff lines, 8 ops of them carrying an engine-internal `scope: attempt` the author cannot derive from a payload, and the multi-valued key needed engine work. D13 says authors are mixed and mostly make light YAML edits; A's failures are visible as wrong keys, C's as phase records that outlive their trace.
2. **Ordering robustness is generic in A and partial in C.** A parks and replays any early event; C parks only closed phases (and the shop probe is 13 lines in A against 20 in C). The shop probe is the cheapest proof: same pack, same events, A complete, C rootless. Webhook races are the normal case for D1's "any webhook app".
3. **State is smaller and TTL is simpler in A** (plateau 0.55 MB vs 1.0 MB, no ID-reuse hazard because IDs are random).
4. **Everything else is a tie.** Fixtures a-g with restart after every event, all four D5 strategies, D19, D12 behind a KV, D14 optional fields and concurrency (given a transactional store) pass in both. C is a little cheaper in LOC (877 vs 1055 engine, 111 vs 152 definition) and in-memory time per event (40 vs 76 us), and shows spans earlier. None of that decides it.

What C does better, and is worth taking even if A is picked: deterministic IDs (restart safety and the HA story need no stored IDs; IDs could be hashed from the instance ID in A; **untested**), immediate export with amend, no flush ticker, and an explicit warning when a required key is missing.

What would change this verdict: (a) if D12's shared-store HA becomes near-term and the store cannot give serializable transactions, C's derivable IDs make partial failure more graceful, but both models still need alias/start/attempt state (the earlier C frontier test); (b) if the owner decides that pack authors will never touch keys (curated packs only), the D20 advantage shrinks to the ordering one; (c) if very large season packs are common, A's whole-instance rewrite per event needs measuring first.

Smallest next steps if A is chosen: a wall-clock `Advance` ticker, a warning when an event is routed without its declared join key, per-span instance records to avoid whole-document rewrites, and a decision on the duplicate-link behaviour under anchor/linked.
