# (a) arr-movie-happy: Overseerr movie request -> Radarr -> SABnzbd -> import

The baseline happy path. Overseerr creates the request and an admin approves it. Radarr searches and
grabs a usenet release and sends it to SABnzbd. The tracearr SAB helper script reports queue and
post-processing. Radarr imports the file, and Overseerr reports AVAILABLE once its media-server scan
picks the file up.

The SAB `nzo_id` is the only key shared by the Radarr and SAB events. The Overseerr events share only
`tmdbId` with Radarr.

## Events (delivery order)

| # | id | at (source time) | source | kind |
|---|---|---|---|---|
| 0 | `req-pending` | 2026-11-02T18:04:11Z | overseerr | webhook |
| 1 | `req-approved` | 2026-11-02T18:11:14Z | overseerr | webhook |
| 2 | `grab` | 2026-11-02T18:11:52Z | radarr | webhook |
| 3 | `dl-queued` | 2026-11-02T18:11:54Z | sabnzbd | script |
| 4 | `dl-done` | 2026-11-02T18:26:15Z | sabnzbd | script |
| 5 | `import` | 2026-11-02T18:27:35Z | radarr | webhook |
| 6 | `req-available` | 2026-11-02T18:31:37Z | overseerr | webhook |

## Expected spans

Machine-readable form: `expected.json`. Summary:

- **T1** (one trace per (movie, attempt))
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

Allowed variations (say which one you chose in RESULTS.md):
- The grab span can end at dl-done or import. Alternatively, it can be a short span (grab->grab) followed by the download and import spans.
- download and import can be children of grab instead of request.
- Long-span strategies can emit the root early, as a placeholder or segment, and add a final or closing span later. Describe the strategy in RESULTS.md.
