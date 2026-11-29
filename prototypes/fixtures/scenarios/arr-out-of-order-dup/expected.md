# (e) arr-out-of-order-dup: Download-client callback delivered before the Radarr Grab, plus duplicated deliveries and a Test event

Robustness. Delivery order (file order) differs from source-time order (`at`). The SAB `queue_added`
callback is delivered before the Radarr Grab that caused it. Two deliveries are byte-identical
duplicates. A Radarr "Test" event arrives first. Overseerr sends only `MEDIA_AUTO_APPROVED`.

## Events (delivery order)

| # | id | at (source time) | source | kind |
|---|---|---|---|---|
| 0 | `radarr-test` | 2026-11-12T15:30:00Z | radarr | webhook |
| 1 | `req-auto` | 2026-11-12T16:00:00Z | overseerr | webhook |
| 2 | `dl-queued` | 2026-11-12T16:00:42Z | sabnzbd | script |
| 3 | `grab` | 2026-11-12T16:00:41Z | radarr | webhook |
| 4 | `grab-dup` | 2026-11-12T16:00:41Z | radarr | webhook |
| 5 | `dl-done` | 2026-11-12T16:09:53Z | sabnzbd | script |
| 6 | `dl-done-dup` | 2026-11-12T16:09:53Z | sabnzbd | script |
| 7 | `import` | 2026-11-12T16:10:51Z | radarr | webhook |
| 8 | `req-available` | 2026-11-12T16:13:21Z | overseerr | webhook |

## Expected spans

Machine-readable form: `expected.json`. Summary:

- **T1** (identical shape to (a) despite the delivery order)
  - `request` media.request [SERVER] parent=(root) req-auto→req-available status=OK
  - `grab` radarr.grab [CLIENT] parent=request grab→import status=OK
  - `download` download.transfer [CLIENT] parent=request dl-queued→dl-done status=OK
  - `import` radarr.import [INTERNAL] parent=request dl-done→import status=OK

Invariants:
- Exactly 4 spans (5 if an optional inferred wait span is emitted). The duplicates produce no extra spans, span events or attribute changes.
- The grab span starts at grab.at (16:00:41Z), which is earlier than dl-queued.at, even though grab was delivered later.
- The download span is a correctly parented member of T1. It is not an orphan, and not a separate trace.
- The Test event produces nothing (no trace, no orphan span).

Allowed variations (say which one you chose in RESULTS.md):
- Buffering early events (pending look-back) or deterministic IDs that make the order irrelevant are both fine. Say which one you used and how long the buffer lasts.
