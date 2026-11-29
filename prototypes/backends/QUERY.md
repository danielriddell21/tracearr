# Prototype trace backends: ports and query recipes

```sh
docker compose -f prototypes/backends/docker-compose.yaml up -d
# ... run your prototype ...
docker compose -f prototypes/backends/docker-compose.yaml down -v   # -v wipes Tempo data
```

Images were already pulled: `grafana/tempo:latest` (v3.0.0, single binary) and
`jaegertracing/jaeger:latest` (v2 all-in-one, in-memory storage, so a restart wipes it).

| Backend | OTLP gRPC | OTLP HTTP | Query API / UI |
|---|---|---|---|
| Tempo  | `localhost:4317`  | `http://localhost:4318/v1/traces`  | `http://localhost:3200` (API only, no UI) |
| Jaeger | `localhost:14317` | `http://localhost:14318/v1/traces` | `http://localhost:16686` (UI + API) |

To check both backends, export to both: two OTLP exporters, or two `BatchSpanProcessor`s on one
`TracerProvider`. Use a unique `service.name` per prototype, for example `proto-<name>`, so the
results don't mix.

## Tempo

```sh
# Fetch a trace by ID (OTLP-JSON; IDs inside are base64).
curl -s localhost:3200/api/v2/traces/<32-hex-trace-id> | jq .
curl -s localhost:3200/api/traces/<id>          # v1 form, same data

# TraceQL search. Always pass start/end (unix seconds). Without them the Tempo v3 search
# returned nothing in the smoke test.
S=$(( $(date +%s) - 86400 )); E=$(date +%s)
curl -sG localhost:3200/api/search --data-urlencode 'q={resource.service.name="proto-foo"}' \
  -d start=$S -d end=$E -d limit=50 | jq '.traces[] | {traceID, rootTraceName, durationMs}'

# Spans of a given name, with attributes in the result:
curl -sG localhost:3200/api/search \
  --data-urlencode 'q={name="download.transfer"} | select(span.media.download_client_id)' \
  -d start=$S -d end=$E | jq .

# Traces whose root is missing (a sign of broken parenting):
curl -sG localhost:3200/api/search --data-urlencode 'q={rootName=nil}' -d start=$S -d end=$E

# Tag discovery
curl -s localhost:3200/api/v2/search/tags | jq .
```

Smoke-test observations (2026-11-29, Tempo v3.0.0). These are worth re-checking in your prototype.
- Trace-by-ID worked immediately after export, both for a "now" span and for a span whose
  timestamps were 6 days in the past.
- Search found the "now" trace about 10 s after ingest. It did **not** find the trace with
  6-day-old timestamps, either with a 7-day window or with a window around the span's own time.
  This matters for retroactive emission and the multi-day fixture `arr-multi-day`. Look at
  Tempo's ingestion slack and block time range (`ingestion_time_range_slack`) before you
  conclude anything, and record what you see in RESULTS.md.
- Tempo logs `BackendScheduler/Next ... no jobs found` warnings in single-binary mode. They are harmless.

## Jaeger (v2)

```sh
curl -s localhost:16686/api/traces/<32-hex-trace-id> | jq '.data[0].spans[] | {operationName, references, duration}'
curl -s localhost:16686/api/v3/services | jq .
curl -sG localhost:16686/api/v3/traces \
  -d query.service_name=proto-foo \
  -d query.start_time_min=2026-11-01T00:00:00Z -d query.start_time_max=2026-12-31T00:00:00Z | jq .
# The legacy /api/services path returns 404 in v2. Use /api/v3/services.
```

UI: <http://localhost:16686/trace/<id>>. To screenshot it for RESULTS.md, use a headless
browser if you have one. Otherwise paste the JSON excerpt from the API.

## What to record in RESULTS.md

- Whether each fixture's trace renders as one tree, a forest, or orphans, in each backend.
  Jaeger marks missing parents with a warning. In Tempo, root name/service show as
  `<root span not yet received>`.
- How links render. Jaeger shows `FOLLOWS_FROM` / link references. Tempo shows links in the
  span detail of Grafana, and in the API under `links`.
- The duration the backend reports for the multi-day fixture, and whether search finds it.
