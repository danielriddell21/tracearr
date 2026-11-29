# (d) arr-restart-midflow: Same as (a) with a process restart while the download is in flight

The same shape as (a), with a `{"kind":"control","body":{"action":"restart"}}` marker after the
SAB `queue_added` and before `post_processed`. At the marker the download is in flight, and a model
that holds live spans has the root, grab and download open.

The prototype must persist its state, stop, start again and resume. Its output must be
indistinguishable from (a).

## Events (delivery order)

| # | id | at (source time) | source | kind |
|---|---|---|---|---|
| 0 | `req-pending` | 2026-11-09T21:12:44Z | overseerr | webhook |
| 1 | `req-approved` | 2026-11-09T21:19:47Z | overseerr | webhook |
| 2 | `grab` | 2026-11-09T21:20:25Z | radarr | webhook |
| 3 | `dl-queued` | 2026-11-09T21:20:27Z | sabnzbd | script |
| 4 | `restart` | 2026-11-09T21:23:27Z | harness | control |
| 5 | `dl-done` | 2026-11-09T21:34:48Z | sabnzbd | script |
| 6 | `import` | 2026-11-09T21:36:08Z | radarr | webhook |
| 7 | `req-available` | 2026-11-09T21:40:10Z | overseerr | webhook |

## Expected spans

Machine-readable form: `expected.json`. Summary:

- **T1** (one trace per (movie, attempt); the restart must be invisible in the output)
  - `request` media.request [SERVER] parent=(root) req-pending→req-available status=OK
  - `wait` prowlarr.search [CLIENT] parent=request req-approved→grab status=UNSET *(optional)*
  - `grab` radarr.grab [CLIENT] parent=request grab→import status=OK
  - `download` download.transfer [CLIENT] parent=request dl-queued→dl-done status=OK
  - `import` radarr.import [INTERNAL] parent=request dl-done→import status=OK

Invariants:
- Exactly one trace. Every span shares its trace ID and has its expected parent, with no orphans.
- Span start and end timestamps come from the events' `at` (source time), not from wall-clock time during replay.
- The root has status OK and closes on req-available, not on import.
- The download span is correlated by download id (SABnzbd nzo_id) and not by title.
- Restart (control event): every span is in the SAME trace as before the restart. The root is emitted exactly once, with the trace and span ID that pre-restart children point at (bug D8#1).
- download.transfer starts at dl-queued's time, not at the restart time or at dl-done. It is not zero-length (bug D8#2).
- No event delivered before the restart produces a duplicate span after it.
- The test must restart the process for real (new process, or new engine instance on the same on-disk state). Re-creating only the in-memory structures doesn't count.

Allowed variations (say which one you chose in RESULTS.md):
- The grab span can end at dl-done or import. Alternatively, it can be a short span (grab->grab) followed by the download and import spans.
- download and import can be children of grab instead of request.
- Long-span strategies can emit the root early, as a placeholder or segment, and add a final or closing span later. Describe the strategy in RESULTS.md.
