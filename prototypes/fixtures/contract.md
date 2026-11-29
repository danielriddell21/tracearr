# Normalised event contract: PROPOSAL

Status: **proposal for the prototype round only.** Nothing here is decided (see D4/D6 in
`docs/design/decisions.md`). The Go form is in `contract.go` (package `fixtures`). Prototypes can
import it through a `replace` directive, as shown in the package doc, or copy the file.

## Why

D6 compares four source-definition styles, and D4 compares two correlation models. To compare them
fairly, each half needs a shared seam:

```
raw delivery ──► [source definition: YAML+CEL | layered | Starlark | OTTL-style] ──► Event ──► [correlator: A state machine | C hashed IDs] ──► spans
```

A definition prototype is judged on whether it produces the `Event`s below from the fixtures. A
correlation prototype can consume hand-written or definition-produced `Event`s. This keeps the two
halves swappable.

## Shape

```go
type Event struct {
    Source string          // configured source instance: "radarr", "sabnzbd", "github"
    Type   string          // namespaced type: "radarr.grab", "sabnzbd.download.done", "github.workflow_run.completed"
    Time   time.Time       // source time (fixture `at`), or receive time if the source has none
    ID     string          // dedup identity: delivery id if the source has one, else derived from content; "" = no dedup
    Keys   []Key           // correlation keys; a name may repeat (multi-valued)
    Attrs  map[string]any  // allow-listed, redacted span-attribute candidates
    Raw    json.RawMessage // original payload, for debug and replay only; never exported
}
type Key struct{ Name, Value string }
```

Rules:
- **One delivery can produce 0..N Events.** A Test or ping event produces 0. Fan-out is the
  definition's choice: a season-pack Grab can produce one Event with 10 `media.episode` keys, or 10
  Events. Both are allowed, but say which in RESULTS.md, because it moves complexity between the two
  halves.
- **Keys are strings** in `namespace.name` form. Recommended names: `media.tmdb`, `media.tvdb`,
  `media.imdb`, `media.episode` (`S02E05`), `request.id`, `download.id`, `vcs.repo`, `vcs.change`,
  `vcs.sha`, `cicd.run`, `deployment.id`. Values are normalised: ids as decimal strings, SHAs in
  lowercase. Torrent hashes stay as the app sends them, which for Radarr is uppercase.
- **Attrs** use the OTel attribute names the span should carry (`media.*` from
  `internal/spans/schema.go`, or semconv `vcs.*` / `cicd.*`). Secrets such as API keys and
  `Authorization` must be stripped by the definition, never by the correlator.
- **Type** is lifecycle-neutral. Whether `radarr.grab` opens or closes something is the correlator's
  configuration, not the event's. This differs from today's `correlate.Phase`.
- **Status and errors.** Put them in Attrs, as `error.type` and the source's own status field (for
  example `download.status`). The correlator decides span status.

## Deliberately left out (argue for them in RESULTS.md if you need them)

- `Role` (start/end/point), from research 06 §10: it bakes trace semantics into the definition.
- `Parent` / `traceparent`: no fixture source sends trace context.
- `Subject`, CloudEvents `specversion`/`datacontenttype`: easy to add later for CloudEvents export.
- Typed key schemas (int vs string) and key confidence for title-based matches (bug D8#8).

## Example (fixture a, event `grab`)

```json
{"source":"radarr","type":"radarr.grab","time":"2026-11-02T18:11:52Z",
 "id":"radarr:grab:SABnzbd_nzo_x3k9q2vd",
 "keys":[{"name":"media.tmdb","value":"693134"},{"name":"media.imdb","value":"tt15239678"},
         {"name":"download.id","value":"SABnzbd_nzo_x3k9q2vd"}],
 "attrs":{"media.title":"Dune: Part Two (2024)","media.indexer":"NZBgeek (Prowlarr)",
          "media.release_title":"Dune.Part.Two.2024.1080p.AMZN.WEB-DL.DDP5.1.Atmos.H.264-FLUX",
          "media.quality":"WEBDL-1080p","media.size_bytes":11874329600,"media.protocol":"usenet",
          "media.download_client":"SABnzbd","media.download_client_id":"SABnzbd_nzo_x3k9q2vd"}}
```
