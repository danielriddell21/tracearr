# Prototype scorecard (template)

Copy this file to `prototypes/<name>/RESULTS.md` and fill in every section. Write "n/a" with a reason
rather than deleting a row. Back each claim with a test name, a command, or pasted output. Mark
anything you didn't verify as **unverified**.

---

# RESULTS: `<prototype name>`

- **Decision area:** D4 correlation / D5 long-span / D6 definition DSL / D7 network capture
- **Approach in one sentence:**
- **Commit/date, Go version, OS:**
- **How to run:** `cd prototypes/<name> && go test ./...` (plus any backend step)

## 1. Fixtures

| # | Scenario | Pass? | Test name | Notes (variation chosen, deviations) |
|---|---|---|---|---|
| a | arr-movie-happy | y/n/partial | | |
| b | arr-series-season-pack | | | |
| c | arr-upgrade | | | |
| d | arr-restart-midflow | | | |
| e | arr-out-of-order-dup | | | |
| f | arr-multi-day | | | |
| g | github-pr-to-deploy | | | |
| h | network-arr-grab | | | (or n/a for non-capture prototypes) |

Which `expected.json` checks are automated (span count, names, parents, timestamps from `at`,
attrs/attr_keys, status, links, dropped events), and which invariants did you check only by hand?

## 2. Size of the definition

| What | LOC | Files | Notes |
|---|---|---|---|
| Config/script to express the *arr sources (Overseerr, Radarr, Sonarr, SAB, NZBGet) | | | |
| Config/script to express the correlation model for *arr | | | |
| Config/script to express GitHub (source + correlation) | | | |
| Go engine code written for this prototype (excluding tests) | | | `cloc`/`wc -l` |

## 3. Correctness properties

| Property | y/n | Evidence |
|---|---|---|
| Trace/span IDs stable across restart (fixture d: one trace, root emitted once, IDs unchanged) | | |
| Download span not zero-length after restart | | |
| Fan-out correct (b: 1 grab, 1 download, 10 imports, none superseded, root closes at AVAILABLE) | | |
| Out-of-order handled (e: download parented although delivered before the grab) | | |
| Duplicates handled (e: no extra spans or events) | | |
| Upgrade link points to a real, non-zero span ID (c) | | |
| GitHub flow expressed without media-specific code (g) | | |
| Secrets never exported (h, and auth headers everywhere) | | |

## 4. Backend render (Tempo + Jaeger)

Use `prototypes/backends/` (see `QUERY.md`). For a, b, c and f at least, give:
- the trace IDs and the query you ran;
- whether each backend shows one tree, a forest, or orphans, and how links appear;
- the duration and start the backend reports for f (multi-day), and whether **search** finds it as well as fetch-by-ID;
- screenshots (`prototypes/<name>/img/*.png`) or trimmed API JSON.

| Scenario | Tempo | Jaeger |
|---|---|---|
| a | | |
| b | | |
| c | | |
| f | | |

## 5. Cost

| Metric | Value | How measured |
|---|---|---|
| Binary size delta vs a hello-world with the same OTel SDK deps (`go build -trimpath -ldflags="-s -w"`) | | |
| Added dependencies (direct and indirect count) | | |
| Rough µs/event, ingest to span-ready (`go test -bench`) | | |
| Memory / state size after all fixtures | | |
| Persistent state format and location | | |

## 6. Fit

- **Collector-receiver compatibility (D3):** could this run unchanged inside an OTel Collector
  receiver or connector? What blocks it: goroutines, an on-disk store, CGO, a scripting VM,
  config shape vs `confmap`? Rate it yes / with changes / no.
- **User learnability (1–5):** __ / 5. Reason, written from the point of view of a homelab user adding
  a new webhook app without reading Go.

## 7. Verdict

- **Pros:**
- **Cons:**
- **Surprises** (things that contradicted the research docs or our assumptions):
- **Open questions for the owner:**
- **Would you build on this? (yes / with changes / no), in one paragraph:**
