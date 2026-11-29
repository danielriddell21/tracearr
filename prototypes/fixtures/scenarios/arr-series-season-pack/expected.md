# (b) arr-series-season-pack: Overseerr TV season request -> Sonarr season-pack grab -> NZBGet -> 10 per-episode imports

Fan-out and fan-in. Overseerr requests season 2 of a series. Sonarr grabs a **season pack**, which is
one Grab webhook listing 10 episodes and carrying one `downloadId`. NZBGet downloads it as a single job.
Sonarr then sends **one Download webhook per episode file** (10 in total), and every one carries the
same `downloadId`. Overseerr sends AVAILABLE once all requested episodes are present.

The keys are `tvdbId` (Overseerr ↔ Sonarr) and `downloadId` = the NZBGet `drone` PP-param
(Sonarr ↔ NZBGet). The Overseerr payload names the requested seasons only through
`extra[name="Requested Seasons"]`.

## Events (delivery order)

| # | id | at (source time) | source | kind |
|---|---|---|---|---|
| 0 | `req-pending` | 2026-11-05T20:31:02Z | overseerr | webhook |
| 1 | `req-approved` | 2026-11-05T20:53:42Z | overseerr | webhook |
| 2 | `grab` | 2026-11-05T20:54:47Z | sonarr | webhook |
| 3 | `dl-queued` | 2026-11-05T20:54:48Z | nzbget | script |
| 4 | `dl-done` | 2026-11-05T21:36:00Z | nzbget | script |
| 5 | `import-e01` | 2026-11-05T21:36:48Z | sonarr | webhook |
| 6 | `import-e02` | 2026-11-05T21:36:54Z | sonarr | webhook |
| 7 | `import-e03` | 2026-11-05T21:37:02Z | sonarr | webhook |
| 8 | `import-e04` | 2026-11-05T21:37:10Z | sonarr | webhook |
| 9 | `import-e05` | 2026-11-05T21:37:19Z | sonarr | webhook |
| 10 | `import-e06` | 2026-11-05T21:37:28Z | sonarr | webhook |
| 11 | `import-e07` | 2026-11-05T21:37:38Z | sonarr | webhook |
| 12 | `import-e08` | 2026-11-05T21:37:49Z | sonarr | webhook |
| 13 | `import-e09` | 2026-11-05T21:38:01Z | sonarr | webhook |
| 14 | `import-e10` | 2026-11-05T21:38:13Z | sonarr | webhook |
| 15 | `req-available` | 2026-11-05T21:43:24Z | overseerr | webhook |

## Expected spans

Machine-readable form: `expected.json`. Summary:

- **T1** (one trace per (series request, attempt); a single season-pack grab and download fan out to 10 episode imports)
  - `request` media.request [SERVER] parent=(root) req-pending→req-available status=OK
  - `grab` sonarr.grab [CLIENT] parent=request grab→import-e10 status=OK
  - `download` download.transfer [CLIENT] parent=request dl-queued→dl-done status=OK
  - `import-e01` sonarr.import [INTERNAL] parent=request dl-done→import-e01 status=OK
  - `import-e02` sonarr.import [INTERNAL] parent=request dl-done→import-e02 status=OK
  - `import-e03` sonarr.import [INTERNAL] parent=request dl-done→import-e03 status=OK
  - `import-e04` sonarr.import [INTERNAL] parent=request dl-done→import-e04 status=OK
  - `import-e05` sonarr.import [INTERNAL] parent=request dl-done→import-e05 status=OK
  - `import-e06` sonarr.import [INTERNAL] parent=request dl-done→import-e06 status=OK
  - `import-e07` sonarr.import [INTERNAL] parent=request dl-done→import-e07 status=OK
  - `import-e08` sonarr.import [INTERNAL] parent=request dl-done→import-e08 status=OK
  - `import-e09` sonarr.import [INTERNAL] parent=request dl-done→import-e09 status=OK
  - `import-e10` sonarr.import [INTERNAL] parent=request dl-done→import-e10 status=OK

Invariants:
- Exactly 1 grab span and exactly 1 download span. The pack is one download and must not produce 10.
- Exactly 10 import spans (or 10 episode item spans, see the variations). Each carries season and episode attributes.
- No span ends with error, and none is marked superseded. Today's engine closes grab N-1 as superseded, which is bug D8#3.
- The root ends at req-available. It does not end at the first or last import.
- media.episodes on the grab lists all 10 episodes.

Allowed variations (say which one you chose in RESULTS.md):
- Per-episode item spans (`media.episode` S02E01..E10) under the root. Each has its own import child and links to the shared grab and download spans (fan-in through links). This is the Model B / object-centric shape.
- Import spans can be children of grab or of the per-episode item spans.
- The grab span can end at dl-done or at the last import.
