# (f) arr-multi-day: Request pending for a day, a failed first download, a re-grab two days later, AVAILABLE on day 4

The long-trace test for backends. The events cover about 3 days 21 hours.
- The request waits a day for approval.
- The first download fails. A Radarr queue **poll** (kind `poll`) shows the failure reason, which no webhook carries.
- A second release is grabbed 2.5 days later and succeeds.
- Overseerr marks the request AVAILABLE in the nightly scan.

Use this fixture to check how Tempo and Jaeger handle a trace whose spans are emitted days apart, or
are emitted retroactively with old timestamps. See `backends/QUERY.md` for the Tempo search caveat.

## Events (delivery order)

| # | id | at (source time) | source | kind |
|---|---|---|---|---|
| 0 | `req-pending` | 2026-11-14T06:12:09Z | overseerr | webhook |
| 1 | `req-approved` | 2026-11-15T08:30:51Z | overseerr | webhook |
| 2 | `grab-1` | 2026-11-15T08:31:35Z | radarr | webhook |
| 3 | `dl-queued-1` | 2026-11-15T08:31:37Z | sabnzbd | script |
| 4 | `dl-failed-1` | 2026-11-15T08:54:54Z | sabnzbd | script |
| 5 | `queue-poll` | 2026-11-15T08:56:01Z | radarr | poll |
| 6 | `grab-2` | 2026-11-17T21:47:30Z | radarr | webhook |
| 7 | `dl-queued-2` | 2026-11-17T21:47:32Z | sabnzbd | script |
| 8 | `dl-done-2` | 2026-11-17T22:19:27Z | sabnzbd | script |
| 9 | `import` | 2026-11-17T22:20:58Z | radarr | webhook |
| 10 | `req-available` | 2026-11-18T03:00:14Z | overseerr | webhook |

## Expected spans

Machine-readable form: `expected.json`. Summary:

- **T1** (a single logical workflow spanning ~93 h (the long-span strategy decides the physical shape))
  - `request` media.request [SERVER] parent=(root) req-pending→req-available status=OK
  - `grab-1` radarr.grab [CLIENT] parent=request grab-1→dl-failed-1 status=ERROR
  - `download-1` download.transfer [CLIENT] parent=request dl-queued-1→dl-failed-1 status=ERROR
  - `grab-2` radarr.grab [CLIENT] parent=request grab-2→import status=OK
  - `download-2` download.transfer [CLIENT] parent=request dl-queued-2→dl-done-2 status=OK
  - `import` radarr.import [INTERNAL] parent=request dl-done-2→import status=OK

Invariants:
- The two grabs are siblings in the same attempt (media.attempt=1). The failure is not a new attempt or trace, unless your strategy segments by phase, in which case link the segments.
- The root's start is req-pending (day 0) and its end is req-available (day 4). Record the duration each backend reports.
- Whatever the long-span strategy, one query from the root trace ID must reach every span, either directly or by following links.
- The queue-poll failure reason appears on grab-1 or download-1 as a span event or an attribute.

Allowed variations (say which one you chose in RESULTS.md):
- Segmented traces, one per phase or per day, linked to a root or anchor span. State the segmentation rule.
- A root placeholder or 'heartbeat' emitted early, with the final root emitted at the end.
- grab-1 can end with arr.grab_superseded at grab-2 instead of download.failed at dl-failed-1.
