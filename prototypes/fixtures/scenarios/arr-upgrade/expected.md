# (c) arr-upgrade: Radarr-only movie import (no Overseerr), then a quality-upgrade grab and import 5 days later over torrent

Re-runs and attempts. A movie that was added straight to Radarr is grabbed, downloaded and imported
(attempt 1). Five days later an RSS sync finds a 2160p remux. Radarr grabs it over torrent from
qBittorrent and imports it, replacing the 1080p file.

Things to notice:
- No Overseerr event appears anywhere, so the trace root has to be opened by Radarr.
- No download-client events exist for the torrent.
- The upgrade shows only on Download (`isUpgrade`, `deletedFiles`). The Grab payload doesn't mark it.

## Events (delivery order)

| # | id | at (source time) | source | kind |
|---|---|---|---|---|
| 0 | `grab-1` | 2026-11-08T09:15:00Z | radarr | webhook |
| 1 | `dl-queued-1` | 2026-11-08T09:15:03Z | sabnzbd | script |
| 2 | `dl-done-1` | 2026-11-08T09:26:43Z | sabnzbd | script |
| 3 | `import-1` | 2026-11-08T09:27:45Z | radarr | webhook |
| 4 | `grab-2` | 2026-11-13T16:00:54Z | radarr | webhook |
| 5 | `import-2` | 2026-11-13T18:48:25Z | radarr | webhook |

## Expected spans

Machine-readable form: `expected.json`. Summary:

- **T1** (attempt 1 (orphan: opened by Radarr, no Overseerr request))
  - `request` media.request [SERVER] parent=(root) grab-1→import-1 status=OK
  - `grab` radarr.grab [CLIENT] parent=request grab-1→import-1 status=OK
  - `download` download.transfer [CLIENT] parent=request dl-queued-1→dl-done-1 status=OK
  - `import` radarr.import [INTERNAL] parent=request dl-done-1→import-1 status=OK
- **T2** (attempt 2: a separate trace that links to T1)
  - `request` media.request [SERVER] parent=(root) grab-2→import-2 status=OK
  - `grab` radarr.grab [CLIENT] parent=request grab-2→import-2 status=OK
  - `download` download.transfer [CLIENT] parent=request grab-2→import-2 status=UNSET *(optional)*
  - `import` radarr.import [INTERNAL] parent=request grab-2→import-2 status=OK

Links:
- T2.request → T1.request {"media.upgrade_reason": "quality_upgrade"}

Invariants:
- Two traces with different trace IDs. T2's root links to T1's root.
- Upgrade detection does not depend on isUpgrade in the Grab payload, because that field is absent.
- If IDs are deterministic, attempt 2 must not collide with attempt 1. The attempt or download id is part of the hash input.
- Within T2, the torrent protocol is detected from downloadClientType=QBittorrent.

Allowed variations (say which one you chose in RESULTS.md):
- The link can be added to the T2 root, or to a T2 'upgrade' span event plus a link. The link must be present in both backends' API output.
- T1 may stay 'open' until T2 starts if your model treats an attempt as ending only at the next one. Explain this.
