# (h) network-arr-grab: Raw HTTP pairs seen by a reverse-proxy tap: Overseerr->Sonarr add series, Sonarr->SABnzbd addfile/queue/history

For the network-capture spike (D7). There are no webhooks here. Each event is one HTTP request and
response pair, as a reverse-proxy tap or an eBPF probe would observe it. `body.request.body` and
`body.response.body` are the raw bytes as strings: a JSON text, a multipart text, or an empty string.
The `at` of an event is the request start, and `body.response.at` is the response end.

The flow is as follows:
1. Overseerr looks up and adds the series in Sonarr. The response carries Sonarr series id 27.
2. Sonarr sends the NZB to SAB with `mode=addfile`. The API key is in the query string, and the
   response carries `nzo_ids`.
3. SAB queue and history polls show progress and completion.
4. Overseerr's queue sync binds seriesId to downloadId.

Noise: an idle queue poll, and an unrelated Prowlarr `addurl` grab.

## Events (delivery order)

| # | id | at (source time) | source | kind |
|---|---|---|---|---|
| 0 | `ov-lookup` | 2026-11-22T19:40:02Z | net-tap | network |
| 1 | `ov-add-series` | 2026-11-22T19:40:02Z | net-tap | network |
| 2 | `sab-queue-poll-idle` | 2026-11-22T19:40:30Z | net-tap | network |
| 3 | `sab-addfile` | 2026-11-22T19:40:50Z | net-tap | network |
| 4 | `sab-addurl-unrelated` | 2026-11-22T19:40:52Z | net-tap | network |
| 5 | `sab-queue-poll` | 2026-11-22T19:46:53Z | net-tap | network |
| 6 | `ov-sonarr-queue` | 2026-11-22T19:47:05Z | net-tap | network |
| 7 | `sab-history` | 2026-11-22T19:53:38Z | net-tap | network |

## Expected spans

Machine-readable form: `expected.json`. Summary:

- **T1** (inferred purely from network captures (no webhooks))
  - `series-add` sonarr.series.add [SERVER] parent=(root) ov-add-series→ov-add-series status=OK
  - `grab` sonarr.grab [CLIENT] parent=series-add sab-addfile→sab-addfile status=OK
  - `download` download.transfer [CLIENT] parent=series-add sab-addfile→sab-history status=OK
- **T2** (the unrelated Prowlarr addurl grab (optional; may be dropped as noise))
  - `other-grab` sabnzbd.addurl [CLIENT] parent=(root) sab-addurl-unrelated→sab-addurl-unrelated status=OK *(optional)*

Invariants:
- The SAB API key (5ab0f1c2d3e4f5a6b7c8d9e0f1a2b3c4) and the Sonarr API key (50a7700a1b2c3d4e5f60718293a4b5c6) do NOT appear in any exported span name, attribute, event or log.
- Series-add, grab and download join through these keys: tvdbId -> Sonarr seriesId (POST response) -> downloadId/nzo_id (Sonarr queue poll, or the addfile response in time order). They are never joined by matching titles.
- The unrelated addurl nzo_id does not join T1.
- Response bodies are needed for nzo_ids and series id. Record whether your capture method can see them (07-network-capture.md: open question for eBPF).

Allowed variations (say which one you chose in RESULTS.md):
- Joining grab to series-add can use time proximity plus the Sonarr queue poll ('ov-sonarr-queue'). State the rule used and its failure modes.
- The output may be events in the contract format (fixtures/contract.go) and not spans, if the prototype is the capture half only.
