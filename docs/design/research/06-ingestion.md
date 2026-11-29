# 06 — Generic ingestion input types

Status: research only. Nothing here is decided, and no code was changed.
Scope: what input kinds a generic "any webhook/event app → correlated OTel traces" sidecar or OTel Collector component would need, beyond tracearr's current app-specific handlers.
Date: 2026-11-29

---

## 0. TL;DR

- Today tracearr has three ingestion shapes: **push webhooks** with hard-coded parsers (`internal/source/*`), **script callbacks** (`scripts/*` posting a fixed JSON schema), and **REST pollers** that synthesise events (`internal/poller`). All three end in one internal type, `correlate.Event`, with an optional `EventID` used for dedup. That type is a good seam for generalisation. It is currently media-specific (`MediaKey`, `Release`, `ImportPath`…).
- A generic product needs roughly **five input families**: (1) generic HTTP webhook, (2) generic REST poller with diff detection, (3) a CLI/exec helper (the "otel-cli for events" model), (4) message-bus consumers (MQTT first for homelab, then NATS, Kafka, Redis Streams, AMQP), and (5) log tailing, which is the weakest of the five.
- Every family can be reduced to one **normalised envelope shaped like CloudEvents** (`id`, `source`, `type`, `time`, `subject`, plus extracted *correlation keys*, plus optional `traceparent`). Per-app knowledge then moves out of Go code into **declarative mapping profiles** (auth scheme, id/time/type extraction, key extraction, phase mapping).
- In the OTel Collector, **`webhookeventreceiver`** (beta, logs) already does generic HTTP ingest with header-secret and HMAC-SHA256-hex auth. **`filelog`, `journald`, `kafka`, `nats` (development) and `otlpjsonfile`** receivers can also feed a hypothetical *correlator connector* (logs → traces). There is **no MQTT receiver, no consuming AMQP or Redis Streams receiver, and no generic REST/JSON poller** in contrib. `githubreceiver` and `gitlabreceiver` are direct prior art for "webhooks → traces with deterministic IDs".
- Auth in the wild falls into about eight distinct schemes. Supporting **bearer/static header, basic, HMAC (configurable algo/encoding/prefix/signed-string template), Standard Webhooks, and "secret in URL path"** covers most of the surveyed apps.

---

## 1. Current state in this repo (what to generalise)

| Input | Code | Auth | Identity / dedup | Notes relevant to generalisation |
|---|---|---|---|---|
| Overseerr/Jellyseerr webhook | `internal/receiver/handlers.go` `handleOverseerr`, `internal/source/overseerr.go` | `Authorization: Bearer` (constant-time compare) | `EventID` from payload | The sender lets the user template the JSON body, so a generic receiver must expect user-defined shapes |
| Sonarr/Radarr webhook | `handleArr`, `source/sonarr.go`, `source/radarr.go` | Optional HMAC-SHA256 hex in `X-Webhook-Signature` (raw or `sha256=`) | per-parser | Upstream *arr apps natively offer **Basic auth** (username/password fields), not HMAC, so the HMAC path presumably needs a proxy or custom sender. Worth confirming with the owner |
| NZBGet/SABnzbd scripts | `handleScript`, `source/download.go`, `scripts/*/tracearr.py` | Bearer token | `EventID = download_id + ":" + event` (deterministic) | This is the "exec hook → HTTP" model. The script never fails the host pipeline (`return 0` on misconfig, fire-and-forget POST with a 5s timeout, no retry) |
| Prowlarr history poller | `internal/poller/prowlarr.go` | `X-Api-Key` | time cursor | Cursor anchored at startup, so **events during downtime are lost**. `!r.Date.After(prev)` drops ties that share a timestamp. A single page (`pageSize=100`, no pagination) truncates bursts. The cursor is in memory only |
| *arr queue poller | `internal/poller/queue.go` | `X-Api-Key` | in-memory `seen[downloadID]=status` | This is **diff detection**: it emits on a state transition into `warning/failed/delay` and forgets items that leave the queue. Single page (`pageSize=200`) |
| Common | `payloadCap` 1 MiB; `readBody`; per-source metrics | — | `store.SeenEvent(source, eventID, occurredAt)` with a TTL (memory or bolt) | Dedup is already source-scoped, which is a good fit for generic `(source, id)` CloudEvents semantics |

Observations:
1. The handler pipeline is the same in every case: *enabled? → auth → read body → parse → 0..n events → engine.Process → 200*. A generic receiver is mostly this pipeline with the parse step swapped for a declarative mapper.
2. Auth runs before the read for bearer, and after the read for HMAC (it needs the body). A generic design must keep **raw bytes** until verification finishes.
3. Processing is synchronous inside the request. That is fine at homelab volume, but at-least-once senders with short timeouts (Shopify gives 5s total, GitHub 10s) argue for ack-then-queue (see §2.5).
4. The pollers already fall into two generic patterns, *append-only log with a cursor* (Prowlarr) and *state snapshot diff* (queue). Both should become reusable, config-driven poller kinds.

---

## 2. Generic webhook receiver

### 2.1 Auth schemes in the wild

| Scheme | Who uses it | Mechanics | Replay protection |
|---|---|---|---|
| Static bearer / custom header token | Overseerr, Alertmanager, Grafana contact points, GitLab legacy `X-Gitlab-Token` (plain text), Argo CD notifications (headers templated) | Constant-time compare of a header value | None |
| HTTP Basic | Sonarr/Radarr/Lidarr Webhook connection, Alertmanager `basic_auth`, Argo CD `basicAuth` | `Authorization: Basic` | None |
| Secret in URL | Home Assistant `/api/webhook/<webhook_id>`, Discord/Slack *incoming* webhooks, many "paste this URL" apps | Path or query token | None. Leaks into proxy logs |
| HMAC-SHA256 hex over body, prefixed | GitHub `X-Hub-Signature-256: sha256=<hex>`; Jira Cloud `X-Hub-Signature: sha256=<hex>` (WebSub style, only when a secret is set); Gitea/Forgejo `X-Gitea-Signature` (hex, no prefix); Sentry `Sentry-Hook-Signature` | HMAC(secret, raw body) | None. Pair with a delivery-ID dedup |
| HMAC-SHA256 **base64** over body | Shopify `X-Shopify-Hmac-Sha256` | base64(HMAC(secret, raw body)) | Dedup via `X-Shopify-Webhook-Id` |
| HMAC over **timestamp + body** | Stripe `Stripe-Signature: t=…,v1=…` (signs `"{t}.{body}"`, default tolerance 300s); Slack `X-Slack-Signature: v0=…` + `X-Slack-Request-Timestamp` (signs `"v0:{ts}:{body}"`, recommended window 5 min); PagerDuty v3 `X-PagerDuty-Signature: v1=…` (multiple sigs, comma-separated, for rotation) | Timestamp-bound HMAC | **Yes**. Reject if `abs(now - t) > tolerance` |
| Standard Webhooks | Svix-powered senders, GitLab signing tokens (newer), others adopting it | `webhook-id`, `webhook-timestamp`, `webhook-signature: v1,<b64>` (space-separated list); signs `"{id}.{ts}.{body}"`; secret `whsec_<b64>`; asymmetric `v1a` is deprecated in favour of `v2a` (ed25519) | **Yes** (timestamp) + idempotency via `webhook-id` |
| HMAC-SHA1 over URL + sorted params (form) | Twilio `X-Twilio-Signature` | Base64 HMAC-SHA1 of the full URL plus POST params | None. The URL must match exactly, so proxies and rewrites break it |
| Asymmetric (Ed25519 / RSA / JWT) | Discord interactions (`X-Signature-Ed25519` + timestamp), Standard Webhooks `v2a`, some cloud providers' JWT-signed push (e.g. Google Pub/Sub push OIDC token) | Public-key verify | Timestamp or JWT `exp` |
| mTLS / IP allow-list | GitHub publishes hook IPs (`/meta`); enterprise senders | Transport level | n/a |
| None | Plex webhooks, Docker Hub webhooks, Jellyfin plugin (user can add headers), Uptime Kuma, many homelab apps | — | — |

**Implication:** one parameterised **"HMAC verifier"** covers about 80% of signed senders. Its parameters are `{algo: sha1|sha256|sha512, encoding: hex|base64, header, prefix, signed_template: "{body}" | "{ts}.{body}" | "v0:{ts}:{body}" | "{id}.{ts}.{body}", ts_header|ts_from_sig_field, tolerance, multi_sig_separator}`. Standard Webhooks, Stripe and Slack become named presets. Twilio (URL-dependent) and asymmetric schemes need dedicated verifiers. Static header, basic and URL-secret are trivial. Every verifier needs **secret rotation** (accept N secrets), and the raw body must stay unmodified.

### 2.2 Replay protection

- Timestamp-window schemes (Stripe, Slack, Standard Webhooks) give replay protection only if the timestamp is inside the MAC. A tolerance of about 5 min is the norm. Clock skew in homelabs (no NTP on NAS boxes) makes this window a real support burden. It should be configurable and include a "skew observed" metric.
- Schemes without a timestamp (GitHub, Shopify, Jira, Gitea) are replayable. Delivery-ID dedup (`X-GitHub-Delivery`, `X-Shopify-Webhook-Id`, `X-Atlassian-Webhook-Identifier`) is both the replay mitigation and the idempotency mechanism. tracearr's `SeenEvent` TTL store already provides this. The TTL must exceed the sender's retry horizon: Stripe retries for up to 3 days, Standard Webhooks suggests multi-day schedules, Shopify 4h.
- Unsigned senders cannot be protected against replay. The only options are network isolation and a URL secret.

### 2.3 Payload formats

| Format | Examples | Handling |
|---|---|---|
| JSON (overwhelming majority) | GitHub, GitLab, Stripe, *arr, Overseerr, Jellyfin plugin (Handlebars-templated, so arbitrary), Alertmanager, Grafana, Argo | Path extraction (JSONPath / gjson / JMESPath / CEL / OTTL) |
| `multipart/form-data` with a JSON part | **Plex** (`payload` field holds JSON; `thumb` image on some events) | Extract the named part, then treat it as JSON. Drop or ignore binaries |
| `application/x-www-form-urlencoded` | Twilio, Slack slash commands/interactivity (`payload=` JSON-in-form), legacy apps | Decode to map; optional "JSON in field X" |
| XML | Legacy enterprise, SOAP-ish callbacks, some RSS/Atom-based "events" | XML→map (xpath). Low priority |
| NDJSON / batched arrays | Alertmanager (`alerts[]`), Sonarr multi-episode, batch senders, CloudEvents batch mode (`application/cloudevents-batch+json`) | Split into N events, as `webhookeventreceiver` does with `split_logs_at_json_boundary` / `split_logs_at_newline` |
| CloudEvents binary mode | Knative, Argo Events, Azure Event Grid (CE schema), Dapr | Attributes in `ce-*` headers, body is data |
| CloudEvents structured mode | Same | `application/cloudevents+json` envelope |

CloudEvents' HTTP webhook spec also defines an **abuse-protection handshake**: `OPTIONS` with `WebHook-Request-Origin` must be answered with `WebHook-Allowed-Origin`. Azure Event Grid uses a similar validation handshake, and so do Slack's `url_verification` and Microsoft Graph's `validationToken`. A generic receiver needs pluggable **"challenge responders"**, or these senders will never activate the subscription.

### 2.4 Retries and at-least-once

The sender behaviours that matter:
- **GitHub**: 10s timeout, *no automatic redelivery*. Redelivery is manual or via API. Missed events are simply lost.
- **GitLab**: manual resend keeps `Idempotency-Key`/`webhook-id`. It auto-disables a hook after 4 consecutive failures (back-off from 1 min to 24h) and disables it permanently after 40. **A sidecar that 5xx's during a deploy can get itself disabled.**
- **Shopify**: 1s connect / 5s total timeout, 8 retries over 4h, then the subscription is deleted.
- **Stripe**: exponential retries for up to 3 days (live mode).
- **Jira Cloud**: retries on failure. Third-party sources give conflicting counts (≈5 attempts), so this is unverified against Atlassian docs.
- **Standard Webhooks** recommends exponential back-off with jitter over days, and suggests consumers use `webhook-id` with a short dedup window.
- **Homelab apps** (*arr, Overseerr, Plex, Jellyfin, HA): generally **fire-and-forget, no retries**. Losing tracearr for a minute means losing events. This argues for a reconciliation poller as backstop (§3).

Design consequences: return 2xx fast; treat duplicates as success (200, not 409); never return 4xx for "unknown event type" (log it and 200 it, otherwise GitLab/Shopify will disable the hook); return 5xx only when the event should be retried.

### 2.5 Backpressure

Options, in increasing complexity:
1. Synchronous processing (today). Simple. Correlation latency counts against the sender's timeout.
2. **Ack after durable enqueue**: a bounded in-process queue plus a WAL (bbolt is already a dependency) and a worker pool. Return 503 + `Retry-After` when the queue is full. Only retrying senders benefit, and homelab senders drop the event.
3. In the Collector, the exporter-helper queue / `memory_limiter` provide this. The receiver returns errors upstream when the pipeline refuses data (that is how `webhookeventreceiver` behaves).

Limits that need configuring: body cap (1 MiB today; GitHub can send up to 25 MB), header count, per-source rate limit, and concurrency.

### 2.6 Idempotency keys — where to find them

| Source | Delivery ID (changes per subscription) | Event ID (stable across subscriptions/retries) |
|---|---|---|
| GitHub | `X-GitHub-Delivery` (GUID; same on redelivery) | payload ids (e.g. `workflow_run.id`) |
| GitLab | `webhook-id` / `Idempotency-Key` | `X-Gitlab-Event-UUID` (shared by chained hooks) |
| Shopify | `X-Shopify-Webhook-Id` | `X-Shopify-Event-Id` (same merchant action across topics) |
| Stripe | — | `event.id` (`evt_…`) |
| Std Webhooks | `webhook-id` | — |
| Jira | `X-Atlassian-Webhook-Identifier` | `timestamp`+`webhookEvent`+issue id |
| CloudEvents | — | `source`+`id` (spec-mandated uniqueness) |
| Unsigned homelab apps | none | **synthesise**: hash(source, type, entity id, timestamp) — what `download.go` already does |

The generic mapper needs `id_from` (header or path) and a fallback `id_template` for deterministic synthesis. **Both** delivery-level and event-level IDs are useful. Delivery ID is for dedup, and event ID is for "same thing, multiple topics" correlation.

### 2.7 Mapping layer (the actual "generic" part)

Each source profile has to declare:
- `match`: route by path, and/or header (`X-GitHub-Event`), and/or a body field
- `auth`: one of the verifiers in §2.1
- `split`: how to turn one body into N events
- `id`, `time`, `type`, `subject`: expressions
- `correlation_keys`: named expressions (`media.tmdb_id`, `download.id`, `git.sha`, `order.id`, `ha.context_id`…)
- `phase`/`span_role`: start / end / point-event / attribute-update, keyed by `type`
- `attributes`: an allow-list of what gets copied into spans (PII control)

Expression-language candidates: **OTTL** (native to the Collector, already handles log bodies and attributes), **CEL** (used by Kubernetes, sandboxed and typed), **JMESPath/gjson** (simple path-only), **expr-lang/expr** (Go), **jq/gojq** (familiar to homelab users). Prior art for declarative webhook→event mapping includes Argo Events sensors (JSONPath-like `dataKey`, filters), adnanh/webhook (`pass-arguments-to-command` from payload/header/query, trigger rules), Benthos/Redpanda Connect `http_server` + Bloblang, and Vector `http_server` source + VRL remap.

---

## 3. Polling

### 3.1 Generic REST poller

Common cursor strategies:
| Strategy | Example | Pitfalls |
|---|---|---|
| `since`/`updated_after` timestamp | Prowlarr history (client-side filter), GitHub `?since=`, Jira JQL `updated >= -5m` | Equal-timestamp ties, clock skew between poller and API, timezone formatting. Mitigate with an overlap window plus dedup by id |
| Monotonic id / sequence | many "events" endpoints, Home Assistant logbook/history by time | Gaps if ids are not strictly ordered |
| Opaque cursor / `next` token | Stripe `starting_after`, Slack `cursor`, GraphQL connections | The cursor must be persisted. Expiry |
| RFC 8288 `Link: rel="next"` | GitHub, GitLab | — |
| Page/offset (`page`, `pageSize`) | *arr APIs (`page`, `pageSize`, `totalRecords`) | Items shift between pages during polling, so iterate by sort-desc until reaching the cursor |
| Conditional GET (`ETag`/`If-None-Match`, `Last-Modified`) | GitHub (304s don't count against the rate limit), many CDNs | Not universally supported. Detects change only, not *what* changed |

Rate limiting: honour `Retry-After`, `X-RateLimit-*`/`RateLimit-*` (IETF httpapi draft), and 429 with jittered exponential back-off. Use per-host token buckets. Make the poll interval adaptive (back off when nothing changes).

State: the cursor and the snapshot **must persist** (bbolt). Otherwise a restart either replays history or loses the gap. The current Prowlarr poller picks "lose the gap". A configurable `on_start: now | resume | lookback=1h` is worth exposing.

### 3.2 Diff detection → synthetic events

Two generic modes:
1. **Append-only feed**: each new record becomes one event (Prowlarr history, GitHub events API, Jira changelog, HA logbook).
2. **Snapshot diff**: fetch the collection, key by id, compare with the previous snapshot on selected fields, and emit `created`, `changed(field, old, new)` or `deleted`. This is what `queue.go` does in a hand-written form. Generic config needs `items_path`, `key`, `watch_fields`, `emit_on: [enter_state X, leave, change]` and a debounce/flap guard.

Pros: works for apps with no webhooks, recovers events missed while down, and the poll response can carry richer state than webhooks. Cons: latency equals the interval; transient states shorter than the interval are invisible; span timing is only as accurate as `poll_interval` unless the API exposes timestamps; it costs load and API keys; and it uses the API key (often an admin key in the *arr world).

**Reconciliation** is a hybrid use: webhook for latency, plus a periodic poll to fill gaps from fire-and-forget senders. It needs the dedup store to merge both paths. This is particularly valuable for homelab senders, which do not retry.

### 3.3 Collector status

Contrib has **no generic HTTP/JSON polling receiver**. `httpcheckreceiver` (alpha) emits only availability/latency **metrics**. `sqlqueryreceiver` can emit logs from SQL with a tracking column, which is a useful pattern to copy, and could poll an app's SQLite DB directly. That would be possible but fragile. A generic REST poller would be a **new receiver** either way.

---

## 4. Log tailing → events

Sources: files (*arr `logs/*.txt`, Plex `Plex Media Server.log`, NZBGet log), journald, `docker logs` (json-file driver files under `/var/lib/docker/containers/*/*-json.log`, or the Docker API).

| Pros | Cons |
|---|---|
| Zero config on the emitting app. Works for apps with no webhooks or API | Log formats are **unversioned, not a contract**. Any upgrade breaks regexes |
| Captures internal steps that webhooks hide (indexer retries, decisions, rejected releases) | Weak identifiers: titles, not ids, so correlation degrades to fuzzy title matching |
| Historic backfill is possible | Multiline, rotation, truncation, checkpointing, timezone parsing |
| Collector already has robust tailers (`filelog`: checkpointing, rotation, multiline, regex/json operators; `journald`; container parser) | Needs filesystem/socket access (volume mounts or the Docker socket, which is effectively root). Privacy: logs contain paths, user names, API keys in URLs |
| | High volume relative to the useful signal, so filtering cost lands before correlation |

Assessment: useful as an **optional enrichment** source (adds span events to traces already correlated by id), and poor as a primary trace driver. *arr apps emit structured-ish logs but no stable event ids. In the Collector, `filelog`/`journald` + OTTL/`transform` → correlator connector is feasible without new receivers.

---

## 5. Message buses

| Bus | Homelab relevance | Delivery semantics | Collector receiver today | CloudEvents binding |
|---|---|---|---|---|
| **MQTT** (Mosquitto, EMQX) | **High**: Home Assistant (MQTT integration, `mqtt_statestream`, `mqtt_eventstream`), Zigbee2MQTT, Frigate (`frigate/events` with `before/after` and event `id`), Tasmota, ESPHome | QoS 0/1/2. Persistent sessions. Retained messages (replay of last state on subscribe, which must be **ignored or treated as snapshot**) | **None in contrib** (no `mqttreceiver`). It would need a new receiver | MQTT binding: v5 user properties for binary mode, structured mode for v3.1.1 |
| **NATS** / JetStream | Medium (self-hosters, Synadia, some apps) | Core = at-most-once. JetStream = at-least-once with durable consumers | `natsreceiver` (**development**; OTLP encodings or encoding extensions; JetStream "not yet implemented" per README) | NATS binding (headers) |
| **Kafka** / Redpanda | Low in homelab, high in enterprise | At-least-once, offsets, consumer groups | `kafkareceiver` (beta logs/traces/metrics; `text`/`json`-ish raw encodings and encoding extensions) | Kafka binding (`ce_` headers, binary/structured) |
| **Redis Streams** | Medium (apps already ship Redis; e.g. Immich, Paperless, Authentik use Redis internally, though their streams are not a public contract) | XREADGROUP consumer groups, XACK, at-least-once | `redisreceiver` is **metrics only (INFO)**. No stream consumer | No official binding |
| **AMQP 0-9-1** (RabbitMQ) / AMQP 1.0 | Medium | Acks, DLQs | `rabbitmqreceiver` is **metrics only (management API)**. `solacereceiver` consumes AMQP 1.0 from Solace only | AMQP binding (application-properties `cloudEvents:` prefix) |
| Cloud (Pub/Sub, Event Hubs, SQS/S3) | Low for homelab | at-least-once | `googlecloudpubsub(push)receiver`, `azureeventhubreceiver`, `awss3receiver` exist | Various |

Notes:
- Buses are attractive because they **decouple availability** (the broker buffers while the correlator restarts, which fixes the fire-and-forget gap) and allow **fan-in from many apps** through one connection. Bridges already exist (Home Assistant automations → MQTT publish; Node-RED; Argo Events; Benthos), so a bus consumer can be the generic sink for things that cannot do HTTP.
- Payload on buses is usually **not CloudEvents**. Same mapping layer as §2.7, keyed by topic/subject instead of path.
- Home Assistant has a native **`context`** (`id`, `parent_id`, `user_id`) on every state change and event. Automations propagate `context.parent_id`, so HA already gives causal links. That is unusually good for correlation and is exposed via WebSocket `subscribe_events`, `mqtt_eventstream`, and webhooks/REST.

---

## 6. Script / CLI callback model

Today: per-app Python scripts that read app env vars (`NZBNA_*`, `NZBPP_*`, SAB argv) and POST a fixed schema.

Generic options:
1. **Generic helper binary** (`tracearr-emit` / "otel-cli for events"): `emit --source nzbget --type download.done --id $NZBPP_NZBID --key download.id=$NZBPP_NZBID --attr size=$NZBPP_FILESIZE`. It would be a static Go binary, so it can be dropped into containers that lack Python (SABnzbd's linuxserver image does have Python; others may not). Prior art: **otel-cli** (`otel-cli exec`, `span`, `span background`; it propagates `TRACEPARENT` via env and carrier files; it emits real spans over OTLP rather than events) — https://github.com/equinix-labs/otel-cli. Two design forks:
   - emit **events** to the correlator (correlator owns trace structure), or
   - emit **spans** with a deterministic or propagated `traceparent` (like otel-cli/githubreceiver). This only works if the script can derive the trace id, either from a shared key or because the trigger passed it in.
2. **Exec hooks inside the sidecar** (the reverse direction): the sidecar runs a command on a schedule or trigger and parses stdout as events (Telegraf `exec`/`execd` pattern; adnanh/webhook runs commands *on* incoming hooks). Useful for "poll anything with a shell one-liner" (`curl … | jq`). The security surface is large.
3. **Env-var → payload templates**: a profile maps `env.NZBPP_*` to event fields, so one helper binary serves NZBGet, SABnzbd, qBittorrent ("Run external program on torrent finished" with `%I` infohash, `%N` name, `%L` category), Transmission (`script-torrent-done-filename`, `TR_TORRENT_HASH`), Deluge Execute plugin, rTorrent `method.set_key = event.download.finished`, and the *arr "Custom Script" connection (`sonarr_eventtype`, `sonarr_download_id`, …).

Requirements carried over from the current scripts: never block or fail the host app; short timeout; optional local spool-and-retry (a file queue) because the sidecar may be down; exit codes that the host understands (NZBGet 93/94/95).

---

## 7. Reuse in the OTel Collector vs reimplementing

Hypothetical shape: `receivers (logs) → [transform/OTTL normalise] → correlatorconnector (logs→traces, stateful) → exporters (otlp)`.

| Component | Stability | Fit as correlator feed | Gaps |
|---|---|---|---|
| `webhookeventreceiver` | beta, logs | **Good generic HTTP ingest.** Body as raw string; `split_logs_at_newline` / `split_logs_at_json_boundary`; `required_header`; `hmac_signature` {secret, header, prefix} (hex SHA-256 only); headers→attributes via `convert_headers_to_attributes`/`header_attribute_regex` | No timestamped HMAC (Stripe/Slack/Std Webhooks), no base64 (Shopify), no basic auth beyond confighttp auth extensions, no multipart/form decoding (Plex), no challenge handshakes, a single path per receiver instance, no built-in dedup. Body must be parsed later with OTTL `ParseJSON` |
| `githubreceiver` | alpha, traces+metrics | **Prior art**: webhook `workflow_run`/`workflow_job` → spans with **deterministic trace/span IDs** derived from `run_id`/`check_run_id` (so in-job manual instrumentation can join the same trace) | GitHub-specific |
| `gitlabreceiver` | alpha, traces | Prior art. Deterministic IDs from pipeline id + `finished_at` | Because the id needs `finished_at`, **it cannot emit until completion** and cannot join in-flight spans, a documented limitation. The same trade-off tracearr faces |
| `filelogreceiver`, `journaldreceiver` (alpha), `otlpjsonfilereceiver` | beta / alpha | Log tailing (§4). `otlpjsonfile` lets scripts drop OTLP JSON files, a cheap "script callback" path | — |
| `kafkareceiver` | beta | Bus ingest with raw/text encodings | Encoding of arbitrary JSON is handled via encoding extensions |
| `natsreceiver` | development | Bus ingest | JetStream not implemented yet |
| MQTT, Redis Streams, AMQP-consume, generic REST poller | **absent** | — | Would need new receivers (or Benthos/Vector/Telegraf as a bridge into OTLP) |
| `httpcheckreceiver`, `rabbitmqreceiver`, `redisreceiver` | metrics only | Not event sources | — |
| Connectors present (`count`, `routing`, `servicegraph`, `spanmetrics`, `signaltometrics`, `otlpjson`, `failover`, `roundrobin`, `exceptions`, `sum`, `slowsql`, `metricsaslogs`, …) | — | `routing` can fan logs by source before correlating. `otlpjsonconnector` turns OTLP-JSON-in-log-body into real signals. **No existing stateful logs→traces correlator**; that would be the new component | Collector pipelines are stateless per batch; a correlator needs its own durable store and, for multi-replica, sticky routing by correlation key (cf. `loadbalancingexporter` routing by trace id or attributes) |

Trade-off summary:
- **Reuse** gives auth/TLS/confighttp/auth extensions, batching, queues, and the receivers above for free. Users already run Collectors. The cost is that correlation state lives in a connector (unusual), and some auth schemes plus all homelab-specific parsing still have to be written (OTTL or custom).
- **A standalone sidecar** (current tracearr model) gives full control over durability, dedup, reconciliation pollers and UX ("paste this URL"). The cost is reimplementing receivers. It also cannot benefit from the Collector receiver ecosystem unless it *also* accepts OTLP logs as an input, which is a cheap bridge worth noting: the sidecar could accept OTLP/HTTP logs so any Collector receiver can feed it.
- Possible hybrid: build the correlator as a Go library with two front-ends (sidecar binary + Collector connector), as several contrib components do.

---

## 8. Survey of webhook-emitting apps (correlation-relevant fields)

| App | Transport / format | Auth | Delivery / event id | Natural correlation identifiers | Retries |
|---|---|---|---|---|---|
| **GitHub** | HTTP JSON; `X-GitHub-Event` | HMAC-SHA256 hex `X-Hub-Signature-256` | `X-GitHub-Delivery` | `workflow_run.id`, `run_attempt`, `check_run_id`, `head_sha`, `pull_request.number`, `repository.full_name`, `deployment.id` | None automatic (manual redeliver) |
| **GitLab** | HTTP JSON; `X-Gitlab-Event` | plain `X-Gitlab-Token` or Standard-Webhooks signing token | `webhook-id`/`Idempotency-Key`, `X-Gitlab-Event-UUID` | `object_attributes.id` (pipeline), `builds[].id`, `sha`, `merge_request.iid`, `project.id` | manual. Auto-disable on failures |
| **Gitea / Forgejo** | HTTP JSON | HMAC-SHA256 hex `X-Gitea-Signature` (also `X-Hub-Signature-256` compat) | `X-Gitea-Delivery` | commit sha, PR number, Actions run id | Limited |
| **Jenkins** | No native outbound webhooks; Notification plugin / Outbound WebHook plugin JSON | plugin-specific (often none / token) | build `number` + job `full_name` | `build.number`, `build.scm.commit`, queue id; trace via Jenkins OpenTelemetry plugin (native spans) | plugin-specific |
| **Argo CD** | Notifications engine: user-templated HTTP webhook | basicAuth / custom headers | none (templatable) | `app.metadata.name`, `app.status.sync.revision`, `operationState.startedAt` | none |
| **Argo Workflows / Events** | K8s events; Argo Events EventSources emit **CloudEvents** internally | per EventSource | CE `id` | workflow `uid`, labels | bus-dependent |
| **Stripe** | HTTP JSON | timestamped HMAC `Stripe-Signature` | `evt_…` id | `data.object.id`, `payment_intent`, `customer`, `request.idempotency_key` | up to 3 days |
| **Shopify** | HTTP JSON | HMAC-SHA256 base64 | `X-Shopify-Webhook-Id`, `X-Shopify-Event-Id` | `order.id`, `checkout_token`, `admin_graphql_api_id` | 8 over 4h, then deleted |
| **Jira Cloud** | HTTP JSON; `webhookEvent` | HMAC-SHA256 `X-Hub-Signature` (when a secret is set) | `X-Atlassian-Webhook-Identifier` | `issue.key`/`issue.id`, `changelog.id`, `sprint.id` | yes (details unverified) |
| **Slack** (Events API) | HTTP JSON; `url_verification` challenge | timestamped HMAC `X-Slack-Signature` | `event_id`, `X-Slack-Retry-Num` | `channel`, `ts`/`thread_ts` (natural thread → trace) | 3 retries |
| **PagerDuty v3** | HTTP JSON | `X-PagerDuty-Signature v1=` (multi) | `event.id` | `incident.id`, `dedup_key` | yes |
| **Sentry** | HTTP JSON | HMAC `Sentry-Hook-Signature` | `Request-ID` | `issue.id`, event `trace` context (Sentry events often contain a trace id) | yes |
| **Prometheus Alertmanager** | HTTP JSON batched `alerts[]` | basic/bearer/TLS | `groupKey` + `alerts[].fingerprint` | `fingerprint`, `startsAt`/`endsAt` (firing→resolved = one span) | yes (re-notify) |
| **Grafana Alerting** | HTTP JSON (Alertmanager-like) | basic/bearer, optional HMAC in recent versions | `groupKey`, `fingerprint` | same as above | yes |
| **Home Assistant** | Inbound webhook trigger `/api/webhook/<id>`; outbound via `rest_command`, MQTT, WebSocket `subscribe_events` | URL secret (inbound); long-lived token (WS/REST) | `context.id` | **`context.id` / `context.parent_id`** (causal), `entity_id`, `automation` id | none |
| **Plex** | HTTP **multipart** with `payload` JSON (+`thumb`); Plex Pass required | none | none | `Metadata.ratingKey`, `Metadata.guid` (`plex://`, plus `Guid[]` with tmdb/tvdb/imdb), `Player.uuid`, `Account.id`, `event` (`media.play/pause/resume/stop/scrobble`, `library.new`) | none |
| **Jellyfin** (webhook plugin) | HTTP, Handlebars-templated body (any shape); also MQTT/Gotify/etc. destinations | user-added headers | none (template could add one) | `ItemId`, `Provider_tmdb`/`Provider_imdb`/`Provider_tvdb`, `NotificationType`, `UserId`, `DeviceId`, `PlaySessionId` | none |
| **Sonarr/Radarr/Lidarr** (Webhook) | HTTP JSON (`eventType`) | Basic auth | none (tracearr synthesises) | `downloadId`, `series.tvdbId`/`movie.tmdbId`, `episodes[].id`, `release.indexer` | none |
| **Overseerr/Jellyseerr** | HTTP templated JSON | Authorization header | request id in template | `request.request_id`, `media.tmdbId`/`tvdbId` | none |
| **Docker Hub** | HTTP JSON | none (callback URL) | none | `repository.repo_name`, `push_data.tag` | n/a |
| **Uptime Kuma** | HTTP JSON/form; also MQTT/ntfy | none / custom header | none | `monitor.id`, `heartbeat.time` (down→up = span) | none |
| **Frigate NVR** | MQTT `frigate/events` (`type: new/update/end`, `before`/`after`) | broker auth | `after.id` | event `id`, `camera`, `start_time`/`end_time` (begin/end semantics map directly to spans) | QoS-dependent |
| **Twilio** | HTTP form-encoded | HMAC-SHA1 over URL+params | `MessageSid`/`CallSid` | `CallSid`, `MessageStatus` transitions | yes |

Patterns:
1. **Start/end semantics are often explicit** (Alertmanager firing/resolved, Frigate new/end, Plex play/stop, GitHub `workflow_job` queued/in_progress/completed, Uptime Kuma down/up). A generic phase map `type → {start|end|event}` handles most of them.
2. **Cross-app correlation keys** are usually *external* ids (tmdb/tvdb/imdb, commit sha, order id, download hash) rather than the app's own ids. The mapper must normalise them into shared key namespaces (cf. `correlate.MediaKey`).
3. **Native causality** exists only rarely: HA `context.parent_id`, Sentry trace ids, GitHub `run_id`→`check_run_id`, Slack `thread_ts`, CloudEvents `traceparent` extension. Where it exists, a profile should be able to declare `parent_from`.
4. **Senders that let users template the payload** (Overseerr, Jellyfin, Argo CD, HA `rest_command`, Grafana) can be told to send CloudEvents or a tracearr-native envelope. A "recommended template" per app is cheaper than a parser.

---

## 9. Possible / not possible

**Possible**
- One generic HTTP endpoint (`/ingest/{profile}`) with declarative auth and mapping, covering every app surveyed except Twilio-style URL-signature quirks and handshake senders, which need extra small plugins.
- Accepting CloudEvents (binary, structured, batch) natively and treating it as the canonical internal envelope, including the `traceparent` distributed-tracing extension for upstream-provided context.
- Reusing `webhookeventreceiver`/`filelog`/`kafka`/`nats` as feeders into a new correlator connector, or accepting OTLP logs into the sidecar.
- A config-driven REST poller with both "append-only feed" and "snapshot diff" modes, persistent cursors, and webhook reconciliation.
- A single static helper binary replacing per-client Python scripts, driven by env-var templates.
- MQTT ingest for Home Assistant / Frigate / Zigbee2MQTT (new code; Go libs: eclipse/paho.golang, mochi-mqtt for an embedded broker).
- Deterministic trace/span IDs from correlation keys (githubreceiver precedent) so independent emitters (scripts, the poller, the app's own OTel SDK) can land in the same trace.

**Not possible / not reliable**
- **Exactly-once** from fire-and-forget homelab senders. A missed delivery while down is gone unless a poller can reconstruct it.
- Replay protection for unsigned or non-timestamped senders beyond dedup windows.
- Verifying Twilio-style signatures behind URL-rewriting proxies without configuring the external URL.
- Trustworthy correlation from log tailing alone (no stable ids, unversioned formats).
- Precise span durations from polling (bounded by the interval) for states shorter than the interval.
- Joining in-flight spans when the trace id depends on data known only at completion (the gitlabreceiver limitation). The id must derive from something known at the *first* event.
- Zero-code support for arbitrary apps. Someone still writes the profile (or an AI/heuristic suggests one); "generic" means declarative, not automatic.

---

## 10. Candidate input abstractions (not decided)

**A. Normalised envelope** (internal; CloudEvents-compatible superset)
```
Event {
  source, type, id, time, subject        // CloudEvents core
  delivery_id                            // transport-level dedup
  keys: map[namespace]value              // correlation keys (media.tmdb, download.id, git.sha …)
  role: start|end|point|update           // derived from type via profile
  parent: optional traceparent / parent-key
  attrs: map[string]any                  // allow-listed span attributes
  raw: optional (debug only)
}
```
`correlate.Event` would become a media-domain *profile output* rather than the core type.

**B. Input kinds** (each yields `Event`s via the same mapper):
1. `http` — path/header routing; verifier plugins; body decoders (json, form, multipart-part, xml, ndjson, cloudevents); challenge responders; ack mode (sync | enqueue).
2. `poll` — `feed` (cursor) and `snapshot` (diff) modes; pagination strategies; conditional GET; rate-limit handling; persistent state; `on_start` policy.
3. `bus` — mqtt | nats | kafka | redis-stream | amqp; topic→profile routing; retained-message policy; ack semantics.
4. `exec`/`cli` — helper binary (push) and optional sidecar-run commands (pull).
5. `tail` — files/journald/docker; regex/json extraction; enrichment-only by default.
6. `otlp` — accept OTLP logs (bridge from any Collector receiver) and possibly OTLP spans (for apps already instrumented, to be adopted into correlated traces).

**C. Profiles**: versioned YAML bundles (`auth`, `decode`, `split`, `extract`, `phase_map`, `keys`, `attrs`) shipped for known apps, with the current Go parsers as reference implementations and test fixtures.

**D. Deployment fronts**: standalone sidecar, OTel Collector connector (+ minimal new receivers: MQTT, REST poller), or both over a shared library.

---

## 11. Open questions for the owner

1. **Product shape**: standalone sidecar, Collector connector, or a shared library with both? Is "runs inside an existing Collector" a must-have for target users?
2. **Scope**: is the target still homelab/media-first with "generic" as an extension mechanism, or a domain-neutral product (CI/CD, commerce, alerting)? That determines whether `correlate.Event`'s media fields stay core.
3. **Mapping language**: OTTL (Collector-native), CEL, jq/gojq (user-familiar), or plain JSONPath? Must the same profile run in both the sidecar and the Collector?
4. **Durability**: should HTTP ingest ack only after a durable enqueue (bbolt WAL)? What is the acceptable loss budget during restarts?
5. **Reconciliation**: should every webhook source have an optional poller backstop, given that homelab senders do not retry?
6. **Poller start policy**: keep "anchor at now" (current Prowlarr behaviour, loses downtime events) or persist cursors and resume?
7. **Auth baseline**: which verifiers ship in v1 (bearer, basic, URL-secret, generic HMAC, Standard Webhooks, Stripe/Slack presets)? Is unauthenticated ingest allowed at all (Plex/Docker Hub cannot authenticate)?
8. **Sonarr/Radarr HMAC**: the receiver checks `X-Webhook-Signature` HMAC, but the upstream *arr webhook UI offers Basic auth. Is there a proxy in the intended setup, or should Basic be supported?
9. **MQTT priority**: is Home Assistant/Frigate in scope early? Embedded broker or client-only?
10. **Helper binary**: emit *events* to tracearr or *spans* directly (otel-cli style with deterministic IDs)? Is local spooling required?
11. **Log tailing**: in scope at all, or delegated entirely to Collector `filelog` → OTLP-logs input?
12. **Trace identity**: adopt deterministic trace IDs from correlation keys (githubreceiver-style), which lets third-party SDK spans join the trace, or keep IDs random and stored?
13. **PII**: default attribute allow-list vs deny-list for generic payloads (emails, IPs, Plex account names)?
14. **Multi-replica**: is horizontal scaling a goal? If so, a correlation-key-sticky routing layer is needed.

---

## References

Specs
- Standard Webhooks spec: https://github.com/standard-webhooks/standard-webhooks/blob/main/spec/standard-webhooks.md
- CloudEvents spec: https://github.com/cloudevents/spec/blob/main/cloudevents/spec.md
- CloudEvents HTTP binding: https://github.com/cloudevents/spec/blob/main/cloudevents/bindings/http-protocol-binding.md
- CloudEvents HTTP webhook (abuse protection): https://github.com/cloudevents/spec/blob/main/cloudevents/http-webhook.md
- CloudEvents MQTT / Kafka / AMQP / NATS bindings: https://github.com/cloudevents/spec/tree/main/cloudevents/bindings
- CloudEvents distributed tracing extension: https://github.com/cloudevents/spec/blob/main/cloudevents/extensions/distributed-tracing.md
- OTel semconv for CloudEvents: https://opentelemetry.io/docs/specs/semconv/cloudevents/
- W3C Trace Context: https://www.w3.org/TR/trace-context/
- RFC 8288 Web Linking: https://www.rfc-editor.org/rfc/rfc8288
- IETF RateLimit header fields draft: https://datatracker.ietf.org/doc/draft-ietf-httpapi-ratelimit-headers/

OTel Collector
- Contrib receivers index: https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/receiver
- webhookeventreceiver: https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/receiver/webhookeventreceiver
- githubreceiver: https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/receiver/githubreceiver
- gitlabreceiver: https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/receiver/gitlabreceiver
- filelogreceiver: https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/receiver/filelogreceiver
- journaldreceiver: https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/receiver/journaldreceiver
- kafkareceiver: https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/receiver/kafkareceiver
- natsreceiver: https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/receiver/natsreceiver
- otlpjsonfilereceiver: https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/receiver/otlpjsonfilereceiver
- httpcheckreceiver: https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/receiver/httpcheckreceiver
- sqlqueryreceiver: https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/receiver/sqlqueryreceiver
- Connectors index: https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/connector
- Component versions list: https://github.com/open-telemetry/opentelemetry-collector-contrib/blob/main/versions.yaml

Vendors
- GitHub webhook validation: https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries
- GitHub webhook best practices / redelivery: https://docs.github.com/en/webhooks/using-webhooks/best-practices-for-using-webhooks
- GitLab webhooks (headers, signing token, auto-disable): https://docs.gitlab.com/user/project/integrations/webhooks/
- Stripe signatures: https://docs.stripe.com/webhooks#verify-events
- Shopify HMAC: https://shopify.dev/docs/apps/build/webhooks/subscribe/https#step-2-validate-the-origin-of-your-webhook-to-ensure-its-coming-from-shopify
- Shopify duplicates / retry: https://shopify.dev/docs/apps/build/webhooks/ignore-duplicates
- Slack request signing: https://api.slack.com/authentication/verifying-requests-from-slack
- PagerDuty v3 signatures: https://developer.pagerduty.com/docs/webhooks/webhook-signatures/
- Twilio request validation: https://www.twilio.com/docs/usage/security#validating-requests
- Sentry integration webhooks: https://docs.sentry.io/organization/integrations/integration-platform/webhooks/
- Jira webhooks (Cloud): https://developer.atlassian.com/cloud/jira/platform/webhooks/
- Jira signing/dedup summary (third-party, unverified): https://hookdeck.com/webhooks/jira/verify
- Gitea webhooks: https://docs.gitea.com/usage/webhooks
- Discord interactions security: https://discord.com/developers/docs/interactions/overview#setting-up-an-endpoint-validating-security-request-headers
- Alertmanager webhook config: https://prometheus.io/docs/alerting/latest/configuration/#webhook_config
- Grafana webhook notifier: https://grafana.com/docs/grafana/latest/alerting/configure-notifications/manage-contact-points/integrations/webhook-notifier/
- Argo CD notifications webhook: https://argo-cd.readthedocs.io/en/stable/operator-manual/notifications/services/webhook/
- Argo Events: https://argoproj.github.io/argo-events/
- Jenkins OpenTelemetry plugin: https://plugins.jenkins.io/opentelemetry/
- Home Assistant webhook trigger: https://www.home-assistant.io/docs/automation/trigger/#webhook-trigger
- Home Assistant context: https://www.home-assistant.io/docs/configuration/events/ and WebSocket API https://developers.home-assistant.io/docs/api/websocket/
- Home Assistant MQTT eventstream / statestream: https://www.home-assistant.io/integrations/mqtt_eventstream/ , https://www.home-assistant.io/integrations/mqtt_statestream/
- Plex webhooks: https://support.plex.tv/articles/115002267687-webhooks/
- Jellyfin webhook plugin: https://github.com/jellyfin/jellyfin-plugin-webhook
- Frigate MQTT: https://docs.frigate.video/integrations/mqtt/
- Sonarr/Radarr custom script env vars: https://wiki.servarr.com/sonarr/custom-scripts
- qBittorrent external program params: https://github.com/qbittorrent/qBittorrent/wiki/External-programs-How-to
- Docker Hub webhooks: https://docs.docker.com/docker-hub/repos/manage/webhooks/

Prior art (tools)
- otel-cli: https://github.com/equinix-labs/otel-cli
- adnanh/webhook (exec hooks): https://github.com/adnanh/webhook
- Svix (Standard Webhooks reference impl): https://github.com/svix/svix-webhooks
- Hookdeck / Convoy (webhook gateways): https://hookdeck.com , https://github.com/frain-dev/convoy
- Redpanda Connect (Benthos) http_server: https://docs.redpanda.com/redpanda-connect/components/inputs/http_server/
- Vector http_server source: https://vector.dev/docs/reference/configuration/sources/http_server/
- Telegraf exec/execd inputs: https://github.com/influxdata/telegraf/tree/master/plugins/inputs/execd
- Eclipse Paho Go (MQTT v5): https://github.com/eclipse/paho.golang
