# 04 — Plugin definition model: DSLs, scripting, and WASM

Status: research only. Nothing is decided here; options, evidence and open questions for the owner.
Date: 2026-11-29. Spike code (throwaway, not in repo): `/tmp/claude-0/spike-dsl/`.

Goal: let users add a new webhook/event source, map its events to spans, and define how events correlate into traces, **without recompiling tracearr**.

---

## 1. What the current code actually needs

Taken from `internal/source/*`, `internal/receiver/*`, `internal/correlate/*` and `internal/spans/*`. Any definition model must cover these, or leave them explicitly in Go.

### 1.1 Ingress and auth (`receiver/handlers.go`, `receiver/auth.go`)
- A fixed route per source (`POST /webhook/<name>`, `/script/<name>`), with a 1 MiB body cap applied before auth.
- Two auth schemes, each constant-time:
  - **Bearer**: `Authorization: Bearer <secret>`. Used by Overseerr/Jellyseerr and the NZBGet/SAB scripts. Skipped when the secret is empty.
  - **HMAC-SHA256** over the raw body, sent in `X-Webhook-Signature` as hex with an optional `sha256=` prefix. Used by Sonarr/Radarr. Skipped when the secret is empty.
- Secrets come only from env (`*_env`). Inline values are rejected.
- A per-source enable flag. Result labels (`ok|dropped|unauthorized|bad_payload`) feed `CountWebhook`.
- Response semantics: 401 on auth failure, 400 on a malformed payload, 200 for "ignored" (e.g. `Test`, unknown types), 200 after processing.

### 1.2 Extraction and classification (`source/*.go`)
- JSON decode into a sparse struct.
- Type coercion: Overseerr sends numeric IDs as strings (`atoi`).
- Classification: a vendor event type (`eventType`, `notification_type`, `event`) maps to one of 8 `Phase`s. Some map many-to-one (`MEDIA_PENDING|MEDIA_AUTO_APPROVED` → `request.opened`). Some also set `Outcome` and `ErrorReason` (`MEDIA_DECLINED` → closed/declined/`overseerr.declined`).
- **Fan-out (1 → N)**: one Sonarr delivery yields one Event per episode, with a different key and EventID per episode.
- Branching on payload shape: an empty `episodes` array means movie, otherwise TV. Radarr titles are built as `"Title (Year)"`.
- Derived fields:
  - Lookup tables (`arrProtocol`: client type → `usenet|torrent`).
  - Fallbacks (`path || relativePath`).
  - A status-string predicate (`isFailure`).
  - Timestamp parsing with fallback (`ts` RFC3339 → now).
- Validation that produces 400: missing `eventType`, missing `download_id`, or Overseerr with neither TMDB nor TVDB.
- Dedup ID templates (`<downloadId>:grab:<s>:<e>`, `<requestId>:<notification_type>`).

### 1.3 Correlation (`correlate/engine.go`, `store.go`)
This is the hard part. It is a stateful, hand-written state machine, not a set of stateless mapping rules.
- **Primary key**: `MediaKey{type,tmdb,tvdb,season,episode}`.
- **Fallback lookup**: for TV, the series key (season/episode zeroed).
- **Secondary index**: `DownloadID` → trace. A grab registers it; download start/done resolve through it.
- **Fuzzy join**: Prowlarr search query ↔ in-flight trace title, normalised substring match.
- **Out-of-order buffer**: a download start that arrives before its Grab is parked by DownloadID, kept for a TTL, and replayed when the Grab arrives.
- **Dedup**: `SeenEvent(source, eventID)` with a TTL.
- **Root lifecycle**:
  - Opened by `request.opened`, or by an "orphan" `arr.grab` when no request exists.
  - Closed by `request.closed`, or by `arr.import` when the root was opened by Sonarr/Radarr.
  - Force-closed by `Sweep` with `tracearr.timeout`.
- **Attempts and links**: `RecallClosed(key)` gives `attempt = prior+1`, plus a span link to the prior trace with `media.upgrade_reason`. The reason is derived from the prior outcome and `IsUpgrade`.
- **Child spans**:
  - Real open/close: grab, download.
  - Synthetic, with start/end derived from state:
    - `prowlarr.search`: SearchStart → grab.
    - `*.import`: last UpdatedAt → now.
    - `download.transfer` when the start was missed.
  - Superseding: a re-grab closes the previous grab with an error (`arr.grab_superseded`).
  - Defensive closes on root close.
- **Span events**: `request.approved`, `manual_interaction_required`, `queue.stalled`.
- **Restart semantics**: state is persisted to bbolt. Resumed traces switch to synthetic spans under a reconstructed parent SpanContext.
- **Derived metrics**: phase-to-phase durations and in-flight gauges.
- **Pull sources** (`poller/`): Prowlarr history and the *arr queue, polled with an API key and a cursor. These are not webhooks.

### 1.4 Span naming, attributes and status (`spans/schema.go`, `builder.go`)
- Names are partly source-derived (`sonarr.grab` vs `radarr.grab`).
- Kind per span (SERVER, CLIENT, INTERNAL).
- Typed attrs (string, int, int64), omitted when zero-valued. Multi-episode grabs carry `media.episodes` JSON.
- Status: `Ok`, or `Error` plus an `error.type` attribute.

**Takeaway.** Sections 1.1, 1.2 and 1.4 are stateless functions over one request, which a DSL handles well. Section 1.3 is a stateful protocol with time, persistence and ordering. Peers do not express that well in user DSLs (see §4). The main design question is how much of 1.3 becomes configurable and how much stays as engine primitives that config only parameterises.

---

## 2. Option catalogue

Versions are those resolved by `go get @latest` in the spike on 2026-11-29.

### 2.1 Expression languages (embedded in declarative YAML)

| Option | What it is | License | Notes |
|---|---|---|---|
| **CEL** (`cel.dev/cel-go` v0.33.4) | Google's Common Expression Language. Non-Turing-complete, gradually typed, with static cost estimation. | Apache-2.0 | Used by Kubernetes (ValidatingAdmissionPolicy, CRD validation) and Tekton Triggers (CEL interceptors over webhooks). **The module path has moved** from `github.com/google/cel-go` to `cel.dev/cel-go`: `go get github.com/google/cel-go/cel@latest` now fails with a path mismatch. Has macros (`map`, `filter`, `exists`) and an optional `ext` library (strings, encoders, math, lists). <https://github.com/google/cel-go> · <https://cel.dev> · <https://kubernetes.io/docs/reference/using-api/cel/> · <https://tekton.dev/docs/triggers/interceptors/> |
| **expr** (`github.com/expr-lang/expr` v1.18.1) | Go-centric expression language that compiles to bytecode for a small VM. Guaranteed termination (no loops, only builtins like `map`/`filter`). Has a memory budget and a max-node limit. | MIT | Used by Argo Workflows/Events, Grafana k6, CrowdSec and others. Syntax is friendlier than CEL (`#` for the current element, `??` nil-coalescing, pipes). Gotcha seen in the spike: a map literal directly inside `map(xs, {...})` is parsed as a predicate block and needs parentheses: `map(xs, ({...}))`. <https://expr-lang.org> · <https://github.com/expr-lang/expr> · <https://argoproj.github.io/argo-events/sensors/filters/expr/> |
| **OTTL** (`collector-contrib/pkg/ottl`) | OpenTelemetry Transformation Language: `set(...) where ...` statements over pdata contexts. | Apache-2.0 | **Reached v1 (stable for traces, metrics and logs) in contrib v0.164.0.** The 1.x language reference is frozen and the Go API is promised compatible. Experimental functions live in the `xottl` module behind a feature gate. The parser is generic over a "context" (path parser), so a custom non-pdata context is possible but sparsely documented. It is a *mutation* language over one record: no first-class fan-out (1 → N). <https://opentelemetry.io/blog/2026/ottl-v1/> · <https://github.com/open-telemetry/opentelemetry-collector-contrib/blob/main/pkg/ottl/LANGUAGE.md> · <https://pkg.go.dev/github.com/open-telemetry/opentelemetry-collector-contrib/pkg/ottl> |
| **gval** | Customisable expression evaluator with a pluggable grammar. | BSD-3 | Flexible but low activity. It is a toolkit more than a language users already know. <https://github.com/PaesslerAG/gval> |
| **GJSON / JSONPath / JMESPath** | Path query languages. | MIT / various / Apache-2.0 | Good for extraction only (`episodes.#.seasonNumber`). No conditionals worth using, no string building, no arithmetic. GJSON is fastest by far (it extracts without a full decode). Options: JMESPath (`jmespath/go-jmespath` is quiet; community fork `jmespath-community/go-jmespath`), RFC 9535 JSONPath (`ohler55/ojg`), or k8s JSONPath. Best used as a field-addressing *sublanguage*, not the whole DSL. <https://github.com/tidwall/gjson> · <https://jmespath.org> · <https://www.rfc-editor.org/rfc/rfc9535> |
| **jq** (`github.com/itchyny/gojq` v0.12.20) | Pure-Go jq. | MIT | Very expressive JSON → JSON, with native fan-out (`.episodes[] \| {...}`) and string interpolation. Many homelab users already know some jq. It is Turing-complete (`def f: f; f`), so it needs a context timeout (`RunWithContext`). There is no static cost bound. <https://github.com/itchyny/gojq> |
| **CUE** | Constraint and data language with unification. | Apache-2.0 | Excellent for *schema/validation* of the plugin YAML and for templated config. Awkward as a per-event runtime transform: it is slow to evaluate and its mental model (lattices) is unfamiliar. Plausible as a schema layer, not the runtime. <https://cuelang.org> |
| **Rego** (OPA) | Datalog-style policy language. | Apache-2.0 | Strong for "allow/deny" and classification rules. Heavy dependency, unusual for data shaping, and unfamiliar to the target audience. Overkill unless policy is a goal. <https://www.openpolicyagent.org/docs/policy-language> |

### 2.2 Embedded scripting

| Option | License | Sandbox controls | Notes |
|---|---|---|---|
| **Starlark** (`go.starlark.net`) | BSD-3 | `Thread.SetMaxExecutionSteps`, cancel via `Thread.Cancel`. No I/O unless the host injects it. Deterministic. Recursion and `while` are off by default. | Python-like and familiar. Used by Bazel, Tilt, Drone, Grafana's Tanka/… Ships a `json` module (`starlarkjson`). Values are frozen across threads, so it is safe to share compiled modules. Memory is not directly bounded (steps bound it indirectly). <https://github.com/google/starlark-go> · <https://github.com/google/starlark-go/blob/master/doc/spec.md> |
| **Lua** (`github.com/yuin/gopher-lua` v1.1.2) | MIT | `SetContext` for cancellation, call-stack and registry size options, can open only selected libs. No memory cap. | Lua 5.1 semantics. Fluent Bit's Lua filter is the precedent. The stdlib has no JSON, so the host must convert Go↔Lua tables, which costs time (see §5). An `LState` is not goroutine-safe, so a pool is needed. <https://github.com/yuin/gopher-lua> · <https://docs.fluentbit.io/manual/data-pipeline/filters/lua> |
| **JavaScript** (`github.com/dop251/goja`) | MIT | `Runtime.Interrupt` for timeouts. No memory cap. One runtime per goroutine. | ES5.1+ with most of ES6+. The current HEAD needs Go ≥ 1.26, which is fine (tracearr is on 1.27). This is n8n's model (JS expressions plus Code nodes), so it is familiar to "automation" users. It is the largest binary cost after CEL (see §5). <https://github.com/dop251/goja> · <https://docs.n8n.io/data/expressions-for-transformation> |
| **Risor** | Apache-2.0 | Host controls which modules are exposed. | Go-flavoured scripting on a bytecode VM. v1.8.0 is on pkg.go.dev and a v2 is in progress, with an API that is not yet stable. There is a canonical-repo ambiguity (`risor-io/risor` vs `deepnoodle-ai/risor`). Smaller community, so the maturity risk is higher. <https://github.com/risor-io/risor> · <https://risor.io> |

### 2.3 Out-of-process / binary plugins

| Option | License | Notes |
|---|---|---|
| **wazero** (v1.12.0) | Apache-2.0 | Pure-Go WASM runtime with no cgo. Memory limits per module, and context-done closes the module (`WithCloseOnContextDone`). Strong isolation. This is the substrate for the two options below. <https://wazero.io> |
| **Extism** (`github.com/extism/go-sdk`) | BSD-3 | Plugin framework on wazero. PDKs exist for Rust, Go (TinyGo/wasip1), JS, Python, Zig and others. Host functions live in `extism:host/user`. Optional HTTP allowlist and manifest-level config. The latest Go SDK tag found was v1.7.1 (Mar 2025); check for a newer one. <https://extism.org> · <https://github.com/extism/go-sdk> |
| **knqyf263/go-plugin** | MIT | Protobuf-defined plugin interfaces with generated host and guest code ("gRPC-style over WASM"), on wazero. Typed contracts. Authors write Go (wasip1/TinyGo). Plugin panics are contained. No sockets in WASI. <https://github.com/knqyf263/go-plugin> |
| **HashiCorp go-plugin** | MPL-2.0 | Subprocess plus gRPC over a local socket. This is the Terraform/Vault/Packer model. Process isolation, any language, versioned handshake. Users must ship and run binaries per platform, and plugins inherit full host privileges (there is no sandbox, just a process boundary). <https://github.com/hashicorp/go-plugin> |
| **Go `plugin` package** | BSD | `.so` loaded in-process. Linux, macOS and FreeBSD only. Requires the *exact* same toolchain and dependency versions, needs cgo, and plugins cannot be unloaded. This is a non-starter for a distributed single binary and Docker image. <https://pkg.go.dev/plugin> |

### 2.4 How peers do it

| Peer | Definition model | Relevance |
|---|---|---|
| **Benthos / Redpanda Connect — Bloblang** | A purpose-built mapping language (`root.x = this.y`, `match`, `map_each`, `meta`, `branch`) inside YAML pipelines. Fan-out uses `unarchive`/`split`. | Closest in spirit to "YAML plus a mapping language". Licensing is mixed: the old Benthos `public/bloblang` was MIT. Redpanda Connect is Apache-2.0 for "certified" components, with enterprise parts under RCL. Check the LICENSE at the exact tag before embedding. Its YAML/mapping split is good prior art for UX. <https://docs.redpanda.com/connect/guides/bloblang/about/> · <https://www.redpanda.com/blog/redpanda-connect> |
| **Vector — VRL** | A Rust expression language with compile-time type and error checking. It forces handling of fallible functions (`!` / `err`). | It is a Rust crate (MPL-2.0), so it is not embeddable in Go without WASM. Its UX idea (load-time type checking, mandatory error handling, a `vector vrl` REPL and `vector test` unit tests) is worth copying. <https://vector.dev/docs/reference/vrl/> · <https://github.com/vectordotdev/vrl> |
| **Fluent Bit** | YAML pipeline, built-in processors (`content_modifier` can set `span_status` and `span_attributes`), and a Lua filter as the escape hatch. | Shows the "declarative first, Lua escape hatch" pattern. Processors are YAML-only. <https://docs.fluentbit.io/manual/data-pipeline/processors/content-modifier> · <https://docs.fluentbit.io/manual/data-pipeline/filters/lua> |
| **OTel Collector** | `transformprocessor` runs OTTL over span, spanevent, resource and scope contexts. `webhookeventreceiver` turns arbitrary POSTs into **logs only**. `githubreceiver` turns GitHub `workflow_run`/`workflow_job` webhooks into **traces**, but in hard-coded Go (alpha). | Confirms that (a) the collector has no generic "webhook → correlated trace" capability today, and (b) the one webhook→trace receiver is hand-coded, like tracearr. Correlation across sources is absent from the collector's DSL story. <https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/processor/transformprocessor> · <https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/receiver/webhookeventreceiver> · <https://pkg.go.dev/github.com/open-telemetry/opentelemetry-collector-contrib/receiver/githubreceiver> |
| **Grafana Alloy** | Alloy syntax (HCL-like, formerly River): components wired by expressions. `declare` blocks define reusable custom components, which can be imported from files or git. `otelcol.processor.transform` embeds OTTL. | The prior art for *packaging and sharing* user definitions (modules, `import.git`). Expressions are config-time, not per-event. <https://grafana.com/docs/alloy/latest/get-started/configuration-syntax/> · <https://grafana.com/docs/alloy/latest/get-started/custom_components/> · <https://grafana.com/docs/alloy/latest/reference/components/otelcol/otelcol.processor.transform/> |
| **n8n** | Visual nodes, `{{ JS }}` expressions (`$json.body.x`), Code nodes (JS/Python). The webhook node has built-in auth presets (header, basic, JWT). | Shows that non-developers will write small JS. Auth is a *preset*, not user code. Community reports show limits when auth needs dynamic logic, where people fall back to a Code node. <https://docs.n8n.io/data/expressions-for-transformation> |
| **Tekton Triggers / Argo Events** | Webhook → action, with built-in interceptors (GitHub HMAC, GitLab token) plus CEL (Tekton) or expr (Argo) filters. Argo Sensors express *dependencies across event sources* with boolean conditions. | The best precedent for the tracearr split: **auth as typed presets, classification and extraction as expressions, cross-source joins as declarative dependency rules.** <https://tekton.dev/docs/triggers/interceptors/> · <https://argoproj.github.io/argo-events/sensors/filters/expr/> |

### 2.5 The wider auth landscape (sets the bar for "any webhook app")

These schemes go beyond today's two:
- **GitHub**: `X-Hub-Signature-256: sha256=<hex>`. <https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries>
- **Stripe**: `Stripe-Signature: t=<ts>,v1=<hex>`. The signed content is `"{t}.{body}"`, with timestamp tolerance. <https://docs.stripe.com/webhooks#verify-events>
- **Standard Webhooks (Svix)**:
  - Headers: `webhook-id`, `webhook-timestamp`, `webhook-signature: v1,<base64>`, with multiple space-separated signatures allowed for key rotation.
  - Signed content: `id.ts.body`. Secret format: `whsec_<base64>`.
  - Replay tolerance: 300 s recommended.
  - <https://github.com/standard-webhooks/standard-webhooks/blob/main/spec/standard-webhooks.md>
- **Others**: basic auth, query-string tokens, IP allowlists, and mTLS (out of scope for a DSL).

So HMAC needs to be parameterised by: header name, prefix/format parser, encoding (hex/base64), algorithm (sha1/sha256/sha512), a signed-content template, timestamp extraction plus tolerance, multi-signature handling, and secret decoding.

---

## 3. Evaluation against the four needs

Scale: ✅ natural · 🟡 possible with host-provided functions or awkwardness · ❌ not realistic.

| | (a) Auth (bearer / HMAC) | (b) Extraction and classification | (c) Correlation keys and joins | (d) Span name, attrs, status |
|---|---|---|---|---|
| **CEL** | 🟡 Needs custom `hmac()` / `hex()` / constant-time compare functions (ext has base64 only). Better as presets. | ✅ Typed, `map`/`filter`, ternaries. Fan-out via `map`. Load-time type errors when a schema is declared. | 🟡 Key *derivation* ✅. Joins and state must be engine primitives. CEL can express a predicate over `event` + `trace` if the host exposes them. | ✅ |
| **expr** | 🟡 Same as CEL. Easy to register Go funcs. | ✅ Friendlier syntax, `??`, pipes, `map`/`filter`. Fan-out via `map`. | 🟡 Same as CEL. Argo Events precedent for cross-source boolean conditions. | ✅ |
| **OTTL** | ❌ No request or headers context. | 🟡 `set()`/`where` per field. **No fan-out**. Would need a custom context over JSON. | ❌ No notion of other records or state. | ✅ Natural if spans exist. This is exactly what it is for, *after* span creation. |
| **GJSON / JMESPath** | ❌ | 🟡 Extraction ✅, classification weak. | 🟡 Key extraction only. | 🟡 Values only. |
| **jq (gojq)** | 🟡 Custom funcs possible. | ✅ Best-in-class reshaping and fan-out. | 🟡 Key derivation ✅. No state. | ✅ (build attr object) |
| **CUE** | ❌ | 🟡 | ❌ | 🟡 (schema) |
| **Rego** | 🟡 Has `crypto.hmac.*` builtins and policy semantics. | ✅ Rules are good for classification. | 🟡 Joins over *provided* data are natural Datalog. Event-time state is not. | 🟡 |
| **Starlark** | ✅ If the host exposes `hmac` and `compare_digest`. Users could implement Stripe or Standard Webhooks themselves. | ✅ Full control, readable. | 🟡→✅ Could own correlation if the host exposes a store API. That is powerful but pushes persistence and restart correctness onto users. | ✅ |
| **Lua / JS / Risor** | ✅ (same caveat) | ✅ | 🟡→✅ (same caveat) | ✅ |
| **WASM (Extism / go-plugin)** | ✅ Any language, any crypto. | ✅ | ✅ If the plugin ABI includes state callbacks. | ✅ |
| **hashicorp go-plugin** | ✅ | ✅ | ✅ | ✅ |

### Non-functional comparison

| | Perf (spike, §5) | Sandboxing / termination | Go integration | Collector-compat | UX / learnability | Maturity |
|---|---|---|---|---|---|---|
| CEL | ~17 µs/event | ✅ Non-Turing-complete, static cost limit | Good. Protobuf-flavoured API, verbose setup. **+7.1 MB binary** over an OTLP baseline. | 🟡 Different from OTTL. Familiar to k8s users. | Medium. `has()` and typing surprise people. | Very high (k8s) |
| expr | ~9 µs | ✅ Terminates, memory budget | Excellent. Plain Go maps and structs, tiny API. +1.8 MB | 🟡 | High. Reads like JS/Go. | High |
| OTTL | n/a (not spiked) | ✅ | Pulls collector-contrib modules and pdata. Custom context is under-documented. | ✅ Native | Medium. Familiar to collector users only. | v1 stable (2026) |
| gojq | ~18 µs | 🟡 Needs a context timeout | Good. +1.7 MB | ❌ | Medium. jq is famously write-only. | High |
| Starlark | ~20 µs *including* JSON decode | ✅ Step limit, no I/O | Good. Explicit value conversion. +1.2 MB | ❌ | High (Python-ish) | High |
| gopher-lua | ~44 µs incl. Go→Lua conversion | 🟡 Cancel only, no memory cap | OK. Manual table marshalling, needs a state pool. +0.85 MB | ❌ (Fluent Bit precedent) | Medium | High (Lua 5.1 only) |
| goja | ~20 µs | 🟡 Interrupt only, no memory cap | Good. +8.7 MB | ❌ (n8n precedent) | Very high | High |
| Risor | not spiked | 🟡 | Go-native | ❌ | High for Go users | Medium (v2 churn) |
| WASM | not spiked. Expect µs–ms plus instantiation; compiled modules can be cached. | ✅ Best: memory caps, no ambient authority | wazero is pure Go. +3.3 MB | ❌ | Low for end users (toolchains). High for devs. | wazero high. Extism medium. |
| go-plugin (gRPC) | IPC per event (~100 µs-class) | 🟡 Process boundary only | Good | ❌ | Low for end users | Very high |

**Perf is not a differentiator.** Webhook rates in this domain are events per minute, and every option costs tens of microseconds. Choose on safety, UX and expressiveness.

---

## 4. Observations that shape the design

1. **Nobody exposes stateful correlation as free-form user code.** Collector, Vector, Fluent Bit and Alloy all transform one record at a time. Argo Events is the closest to cross-source joins, and it does them declaratively: named dependencies plus boolean conditions. The githubreceiver hard-codes its trace assembly. This argues for a **declarative correlation model whose primitives are implemented in Go**: keys, fallback keys, secondary indexes, park-and-replay, dedup, attempts, timeouts. Config chooses and parameterises them, and expressions fill in the leaves.
2. **Auth should be presets, not expressions.** Constant-time compare, raw-body access, secret decoding and replay windows are easy to get subtly wrong. Tekton, n8n and Argo all ship typed auth presets. An "hmac" preset with parameters for header, format, encoding, signed-content template and tolerance covers GitHub, Stripe, Standard Webhooks and today's *arr. An escape hatch can come later.
3. **Fan-out is a must-have** (Sonarr multi-episode). It eliminates OTTL as the *primary* source DSL. OTTL may still fit as a post-span `transform:` step for users who know the collector.
4. **The span schema is a contract** (`spans/schema.go` doubles as dashboard documentation). User-defined sources either map onto existing span kinds and attrs ("a new download client that produces `download.transfer`"), or define brand-new span types, which means the README and dashboard contract become dynamic.
5. **The current engine is media-domain-specific**: `MediaKey`, `SeriesKey` fallback, `upgrade_reason`, and Sonarr/Radarr-only orphan roots. "Any webhook app" implies generalising the key to an arbitrary tuple and the lifecycle to a declared graph. That is the same refactor regardless of which DSL is chosen.
6. **Restart and persistence**: any user-declared state (indexes, parked events, timing anchors) must be serialisable into bbolt. A declarative model makes that tractable. User-script-owned state makes it the user's problem.

---

## 5. Spike results (throwaway, `/tmp/claude-0/spike-dsl/`)

- **Task**: classify a Sonarr `Grab` with 2 episodes and fan out to 2 events. Each event has a phase, a TV key, an EventID template, a download_id join key, 4 attrs, and the protocol lookup.
- **Machine**: 4-vCPU Xeon @ 2.1 GHz, Go 1.26/1.27.
- **Input**: a pre-decoded `map[string]any` unless noted.

| Engine | ns/op | B/op | allocs | Note |
|---|---|---|---|---|
| `encoding/json` decode alone | 11,400 | 3,472 | 96 | baseline cost every option pays |
| expr | 8,800 | 3,753 | 76 | |
| CEL (+ `ext.Strings`) | 16,900 | 5,465 | 138 | cost limit enabled |
| gojq | 17,800 | 10,288 | 105 | |
| Starlark | 20,400 | 10,014 | 174 | **includes** `json.decode` inside Starlark |
| goja | 20,200 | 11,640 | 170 | |
| gopher-lua | 44,500 | 29,721 | 286 | includes Go→Lua table conversion |
| GJSON (extract 6 paths, no transform) | 3,300 | 1,514 | 5 | extraction only |

**Stripped binary size** (`-s -w`):
- Hello world with JSON: 1.98 MB.
- Standalone deltas: expr +1.8, gojq +1.7, Starlark +1.2, gopher-lua +0.85, wazero +3.3, goja +8.7, CEL +10.4 MB.
- CEL over a binary that already links the OTLP gRPC exporter (as tracearr does): 13.8 → 20.9 MB, so **+7.1 MB**.

**Practical gotchas found**:
- The CEL module path changed (`cel.dev/cel-go`).
- CEL `lowerAscii()` requires `ext.Strings()`.
- expr needs `({...})` for map literals inside `map()`.
- CEL turns JSON numbers into doubles, so `int()` casts are needed everywhere. Declaring a typed schema would remove that noise but add setup.

---

## 6. Candidate config shapes

All three re-express the same Sonarr and Overseerr behaviour. These are sketches of *shape*, not proposed syntax.

### Shape A — Declarative YAML, typed auth presets, expression leaves (CEL or expr), declarative trace model

Two document kinds:
- `Source`: ingress, auth, and event extraction. Stateless.
- `TraceModel`: keys, indexes, lifecycle, and span templates. Uses stateful engine primitives.

Expressions below use expr syntax. CEL would look nearly identical, plus `int()` casts and `has()`.

```yaml
# sources/sonarr.yaml
apiVersion: tracearr.dev/v1alpha1
kind: Source
metadata: { name: sonarr }
spec:
  ingress:
    path: /webhook/sonarr            # default: /webhook/<name>
    max_body: 1MiB
  auth:
    preset: hmac                     # bearer | hmac | basic | standard-webhooks | none
    header: X-Webhook-Signature
    format: "{prefix?sha256=}{hex}"  # parser for the header value
    algorithm: sha256
    signed_content: body             # stripe would be: "{t}.{body}"
    secret_env: SONARR_WEBHOOK_SECRET
    when_secret_empty: skip          # today's behaviour; alternative: reject
  decode: json
  reject_if:                         # → 400 bad_payload
    - expr: 'body.eventType == nil || body.eventType == ""'
      reason: missing eventType
  vars:                              # evaluated once per delivery
    is_tv:    'len(body.episodes ?? []) > 0'
    protocol: |
      lower(body.downloadClientType) in ["nzbget","sabnzbd","usenet","nzbvortex"] ? "usenet" :
      lower(body.downloadClientType) in ["qbittorrent","deluge","transmission","rtorrent","torrent"] ? "torrent" : ""
  events:                            # first match wins; no match → 200 dropped
    - match: 'body.eventType == "Test"'
      drop: true
    - match: 'body.eventType in ["Grab","Download","ManualInteractionRequired"]'
      for_each: 'vars.is_tv ? body.episodes : [nil]'   # 1→N fan-out
      as: ep
      phase: |
        {"Grab":"arr.grab","Download":"arr.import","ManualInteractionRequired":"arr.manual"}[body.eventType]
      key:                           # fields of TraceModel.entity
        type:    'vars.is_tv ? "tv" : "movie"'
        tmdb:    'body.series.tmdbId'
        tvdb:    'vars.is_tv ? body.series.tvdbId : 0'
        season:  'ep?.seasonNumber ?? 0'
        episode: 'ep?.episodeNumber ?? 0'
      event_id: |
        body.downloadId + ":" + lower(body.eventType) + (vars.is_tv ? ":" + string(ep.seasonNumber) + ":" + string(ep.episodeNumber) : "")
      title: 'body.series.title'
      join:  { download_id: 'body.downloadId' }
      attrs:                         # zero values omitted
        media.indexer:             'body.release?.indexer'
        media.release_title:       'body.release?.releaseTitle'
        media.release_group:       'body.release?.releaseGroup'
        media.quality:             'body.release?.quality'
        media.size_bytes:          { expr: 'body.release?.size', type: int64 }
        media.custom_format_score: { expr: 'body.release?.customFormatScore', type: int }
        media.download_client:     'body.downloadClient'
        media.download_client_id:  'body.downloadId'
        media.protocol:            'vars.protocol'
        media.import_path:         'body.episodeFile?.path ?? body.episodeFile?.relativePath'
        media.codec:               'body.episodeFile?.mediaInfo?.videoCodec'
        media.resolution:          'body.episodeFile?.mediaInfo?.resolution'
      flags:
        is_upgrade: 'body.isUpgrade ?? false'
---
# sources/overseerr.yaml
kind: Source
metadata: { name: overseerr }
spec:
  auth: { preset: bearer, secret_env: OVERSEERR_WEBHOOK_SECRET, when_secret_empty: skip }
  decode: json
  events:
    - match: 'body.notification_type in ["", "TEST_NOTIFICATION"]'
      drop: true
    - match: 'body.notification_type in ["MEDIA_PENDING","MEDIA_AUTO_APPROVED","MEDIA_APPROVED","MEDIA_AVAILABLE","MEDIA_FAILED","MEDIA_DECLINED"]'
      phase: |
        body.notification_type in ["MEDIA_PENDING","MEDIA_AUTO_APPROVED"] ? "request.opened" :
        body.notification_type == "MEDIA_APPROVED" ? "request.approved" : "request.closed"
      outcome: |
        {"MEDIA_AVAILABLE":"available","MEDIA_FAILED":"failed","MEDIA_DECLINED":"declined"}[body.notification_type]
      error_type: |
        {"MEDIA_FAILED":"overseerr.failed","MEDIA_DECLINED":"overseerr.declined"}[body.notification_type]
      key:
        type: 'body.media.media_type == "tv" ? "tv" : "movie"'
        tmdb: { expr: 'body.media.tmdbId', type: int, coerce: true }   # string→int
        tvdb: { expr: 'body.media.tvdbId', type: int, coerce: true }
      reject_if: [{ expr: 'key.tmdb == 0 && key.tvdb == 0', reason: missing ids }]
      event_id: 'body.request.request_id + ":" + body.notification_type'
      title: 'body.subject'
      attrs:
        media.request_id:   'body.request.request_id'
        media.requested_by: 'body.request.requestedBy_username'
---
# models/media.yaml — the correlation model; engine primitives, parameterised
kind: TraceModel
metadata: { name: media }
spec:
  entity:
    fields: { type: string, tmdb: int, tvdb: int, season: int, episode: int }
    valid: 'tmdb != 0 || tvdb != 0'
    lookup_fallbacks:                # resolveTrace(): exact, then series key
      - when: 'type == "tv"'
        zero: [season, episode]
  indexes:
    download_id: { ttl: 336h }       # GetByDownloadID
  dedup: { by: [source, event_id], ttl: 24h }
  attempts:
    recall_closed_for: 336h
    link_prior: true
    attr: media.upgrade_reason
    reason: |
      event.flags.is_upgrade ? "quality_upgrade" :
      prior.outcome in ["failed","timeout"] ? "failed_retry" :
      prior.outcome == "available" ? "quality_upgrade" : "manual"
  root:
    name: media.request
    kind: SERVER
    open_on:  [{ phase: request.opened }, { phase: arr.grab, if_absent: true }]  # orphan root
    close_on:
      - phase: request.closed
        status: 'event.outcome == "available" ? "ok" : "error"'
      - phase: arr.import
        if: 'trace.opened_by in ["sonarr","radarr"]'
    timeout: { after: 336h, error_type: tracearr.timeout }
  spans:
    - name: '"prowlarr.search"'
      kind: CLIENT
      synthetic: { start: trace.search_start, end: event.time }  # anchor from state
      on: { phase: arr.grab, if: 'trace.search_start < event.time' }
    - id: grab
      name: 'event.source + ".grab"'     # sonarr.grab | radarr.grab
      kind: CLIENT
      open_on:  { phase: arr.grab, register: { download_id: event.join.download_id } }
      supersede: { error_type: arr.grab_superseded }
      close_on: [{ phase: arr.import }, { root_close: true }]
    - id: download
      name: '"download.transfer"'
      kind: CLIENT
      parent: root
      resolve_by: download_id              # join via secondary index
      park_until_resolvable: 60s           # pendingDL look-back buffer
      open_on:  { phase: download.start }
      close_on: { phase: download.done, status: 'event.error_type == "" ? "ok" : "error"',
                  attrs: { download.bytes_downloaded: event.attrs["media.size_bytes"] } }
      if_never_opened: synthesize_instant
    - name: 'event.source + ".import"'
      kind: INTERNAL
      synthetic: { start: trace.updated_at, end: event.time }
      on: { phase: arr.import }
  events:
    - { on: request.approved, name: request.approved, target: root, set: { search_start: event.time } }
    - { on: arr.manual, name: manual_interaction_required, target: 'grab ?? root', set: { last_error: '"arr.manual_interaction_required"' } }
```

**Pros**:
- Statically validatable. CEL can be type-checked against the declared `entity` and attrs. A JSON Schema gives editor completion.
- Safe: no I/O and guaranteed termination.
- Restart and persistence semantics stay in Go.
- Familiar Tekton/Argo/Kubernetes style.

**Cons**:
- The `TraceModel` vocabulary (park, supersede, synthesize, fallbacks) is a bespoke mini-language that users must learn and that must be documented and versioned.
- Anything outside the vocabulary needs a release.
- It is verbose.

### Shape B — YAML skeleton, typed auth presets, Starlark handler per source; correlation stays declarative (Shape A `TraceModel`)

```yaml
# sources/sonarr.yaml
kind: Source
metadata: { name: sonarr }
spec:
  auth: { preset: hmac, header: X-Webhook-Signature, format: "{prefix?sha256=}{hex}", secret_env: SONARR_WEBHOOK_SECRET }
  handler: sonarr.star               # def handle(req) -> list[event] | drop() | reject(msg)
  limits: { max_steps: 100000 }
  model: media                       # uses models/media.yaml
```

```python
# sources/sonarr.star
PHASES = {"Grab": "arr.grab", "Download": "arr.import", "ManualInteractionRequired": "arr.manual"}
USENET = ("nzbget", "sabnzbd", "usenet", "nzbvortex")
TORRENT = ("qbittorrent", "deluge", "transmission", "rtorrent", "torrent")

def protocol(t):
    t = t.lower()
    return "usenet" if t in USENET else "torrent" if t in TORRENT else ""

def handle(req):
    b = json.decode(req.body)
    et = b.get("eventType", "")
    if not et:
        return reject("missing eventType")
    if et not in PHASES:
        return drop()
    eps = b.get("episodes") or [None]
    rel, f = b.get("release", {}), b.get("episodeFile", {})
    out = []
    for ep in eps:
        tv = ep != None
        suffix = ":%d:%d" % (ep["seasonNumber"], ep["episodeNumber"]) if tv else ""
        out.append(event(
            phase = PHASES[et],
            key = media_key(type = "tv" if tv else "movie",
                            tmdb = b["series"]["tmdbId"],
                            tvdb = b["series"]["tvdbId"] if tv else 0,
                            season = ep["seasonNumber"] if tv else 0,
                            episode = ep["episodeNumber"] if tv else 0),
            event_id = b["downloadId"] + ":" + et.lower() + suffix,
            title = b["series"]["title"],
            join = {"download_id": b["downloadId"]},
            flags = {"is_upgrade": b.get("isUpgrade", False)},
            attrs = {
                "media.indexer": rel.get("indexer"),
                "media.release_title": rel.get("releaseTitle"),
                "media.size_bytes": int64(rel.get("size", 0)),
                "media.protocol": protocol(b.get("downloadClientType", "")),
                "media.import_path": f.get("path") or f.get("relativePath"),
            },
        ))
    return out
```

Overseerr is the same pattern: a dict from `notification_type` to `(phase, outcome, error_type)`, plus `int(b["media"]["tmdbId"] or "0")`.

Variant B′ gives scripts the auth decision too:

```python
def verify(req, secret):
    return compare_digest(hmac_sha256(secret, req.body).hex(), req.header("X-Webhook-Signature").removeprefix("sha256="))
```

This handles exotic auth schemes, but at the cost of user-written security code.

**Pros**:
- Real programming for messy payloads: loops, helpers, dict lookups, local variables.
- Readable to anyone who knows Python.
- Deterministic, with step limits.
- Unit-testable with golden payloads.

**Cons**:
- Less static checking: errors show up at runtime, per event.
- Two languages: YAML plus Starlark.
- If correlation is also scripted (variant B″), user state breaks restart and persistence guarantees.

### Shape C — Collector-flavoured: OTTL-style statements per source, plus a WASM escape hatch

Aimed at users who already think in collector configs. OTTL cannot fan out, so a `split` stage is required first, similar to Bloblang `unarchive` or Fluent Bit split.

```yaml
sources:
  sonarr:
    auth: { preset: hmac, header: X-Webhook-Signature, secret_env: SONARR_WEBHOOK_SECRET }
    pipeline:
      - drop:  'body["eventType"] == "Test"'
      - split: 'body["episodes"]'          # one record per element (empty → one record with ep=nil)
        as: ep
      - statements:                        # OTTL-like, over a custom "event" context
          - set(event.phase, "arr.grab")    where body["eventType"] == "Grab"
          - set(event.phase, "arr.import")  where body["eventType"] == "Download"
          - set(event.phase, "arr.manual")  where body["eventType"] == "ManualInteractionRequired"
          - set(event.key.type, "tv")       where ep != nil
          - set(event.key.type, "movie")    where ep == nil
          - set(event.key.tmdb, body["series"]["tmdbId"])
          - set(event.key.tvdb, body["series"]["tvdbId"]) where ep != nil
          - set(event.key.season, ep["seasonNumber"])     where ep != nil
          - set(event.key.episode, ep["episodeNumber"])   where ep != nil
          - set(event.event_id, Concat([body["downloadId"], ToLowerCase(body["eventType"]), ep["seasonNumber"], ep["episodeNumber"]], ":"))
          - set(event.join["download_id"], body["downloadId"])
          - set(event.attributes["media.indexer"], body["release"]["indexer"])
          - set(event.attributes["media.protocol"], "usenet") where IsMatch(ToLowerCase(body["downloadClientType"]), "^(nzbget|sabnzbd|usenet|nzbvortex)$")
    model: media
    # Post-span hook: real OTTL over the span context, collector-compatible semantics
    span_transform:
      - set(attributes["media.title"], Concat([attributes["media.title"], " [4K]"], "")) where resource.attributes["service.instance"] == "sonarr-4k"

  my-weird-app:
    auth: { preset: none }                 # plugin verifies itself
    wasm:
      module: plugins/weird.wasm           # Extism or go-plugin ABI: handle(Request) -> []Event
      sha256: "…"                          # pin
      limits: { memory: 16MiB, timeout: 50ms }
      allowed_hosts: []                    # no network
```

**Pros**:
- Reuses a now-stable, OTel-blessed language and the collector's mental model.
- `span_transform` is genuinely collector-compatible. Statements could later be copy-pasted into a `transformprocessor`.
- The WASM hatch covers everything else, in any language.

**Cons**:
- OTTL over a non-pdata "event/body" context means writing and maintaining a custom OTTL context. That context is under-documented and would not match what collector users get.
- Statement lists are verbose for classification.
- The WASM toolchain is a high bar for homelab users.
- Three mechanisms to document.

### Hybrid note (not a recommendation)
The shapes compose. A plausible layering:
- Auth presets everywhere.
- Shape A expressions for the common 90%.
- `handler:` (Shape B) or `wasm:` (Shape C) as escape hatches that emit the *same* normalised event struct.
- A single declarative `TraceModel` for correlation.

The normalised event struct is the stable ABI that every layer targets. That struct (a generalised `correlate.Event`) is the most important artefact to design whichever DSL is chosen.

---

## 7. Possible / not possible (with the declarative-correlation approach)

**Possible without recompiling (given the engine generalisations in §4.5):**
- New webhook sources with bearer, HMAC (any header, format, encoding, algorithm), basic auth, or Standard Webhooks auth.
- Arbitrary JSON extraction, type coercion, lookup tables, fallbacks, and 1 → N fan-out.
- Mapping vendor event types to phases, outcomes and error types. Dedup ID templates.
- New download clients or request apps that plug into *existing* span types (e.g. qBittorrent → `download.transfer` via a `download_id` join).
- New span types: name, kind and attributes, with status from an expression. Span events on root or child.
- Additional correlation keys and secondary indexes. Exact-match joins across sources. Fallback-key lookup.
- Out-of-order park-and-replay, timeouts, attempt counting and prior-trace links, if exposed as engine primitives.
- Per-instance config of one definition (e.g. `sonarr-hd` and `sonarr-4k` from one `sonarr` definition).
- Golden-file tests (`tracearr plugin test sources/sonarr.yaml fixtures/grab.json`) and a REPL. Vector's `vrl` REPL and unit tests are the model.

**Possible but with caveats:**
- Fuzzy joins (Prowlarr title ↔ query): needs a built-in `normalise_title` plus a `contains` join type. A generic "match any in-flight trace by predicate" is O(n) per event and risks cardinality problems.
- Synthetic spans with start times derived from trace state (`search_start`, `updated_at`): needs a stable, documented set of state fields that expressions can read.
- Exotic auth (Stripe-style timestamped signatures, multi-signature rotation): possible as presets. A truly custom scheme needs a script or WASM hook and security review.
- Derived metrics (phase durations): declarative `metrics:` on span close is possible. Arbitrary new histograms affect metric cardinality, so they need guard rails.
- Pull sources (Prowlarr history, *arr queue polling): a declarative `poll:` source (URL, API-key header, cursor field, interval, then the same event mapping) is possible. It adds outbound HTTP, which the script and WASM sandboxes would otherwise deny.

**Not realistic, or a bad idea:**
- Users defining arbitrary *stateful* correlation logic in free-form script while tracearr keeps its restart and persistence guarantees. Either the store API becomes a public, versioned contract, or users own correctness.
- Go `plugin` (.so) for distributed binaries or Docker images.
- OTTL as the *sole* source DSL (no fan-out, no request or headers context).
- Pure path languages (GJSON/JMESPath) as the whole DSL (no classification logic).
- Hot-reloading definitions while in-flight traces depend on a changed `TraceModel`. Possible for `Source` mappings. For model changes it needs versioning or migration rules.
- Binary or non-JSON bodies (form-encoded, XML), unless decoders are added as presets (`decode: form|xml`). Not a DSL limitation, but it must be scoped.

---

## 8. Open questions for the owner

1. **Scope of "any app"**: media-adjacent apps only (Lidarr, Readarr, Bazarr, qBittorrent, Tdarr, Plex/Jellyfin playback), or truly generic (GitHub, Stripe, CI)? Generic implies replacing `MediaKey` with an arbitrary key tuple and the fixed lifecycle with a declared graph.
2. **Are the built-in sources re-expressed as definitions** (dogfooding, one code path) or kept in Go alongside user plugins? Dogfooding validates expressiveness but risks regressions in the most-used path. The existing `parse_test.go` and engine tests could become golden tests.
3. **Who is the user**: homelab YAML editors (who favour expr/CEL and presets) or developers comfortable with Starlark/JS/WASM? Is one escape hatch acceptable, and which?
4. **How much correlation is user-configurable**: only keys, joins and phase mappings over a fixed lifecycle, or the lifecycle itself (root open/close rules, child spans, synthetic spans)?
5. **Is the span schema contract open**: may user plugins mint new span names and attribute namespaces, or must they map onto `media.*`/`download.*`? What happens to the Grafana dashboard and README contract?
6. **Collector-compat priority**: is "statements portable to `transformprocessor`" or "tracearr could later ship as a collector receiver/connector" a goal? If so, it weighs toward OTTL for post-span transforms. Note: `webhookeventreceiver` is logs-only, so a logs→traces connector would be the collector-native path.
7. **CEL vs expr** if Shape A is chosen:
   - CEL: k8s familiarity, static typing and cost, but +7 MB and noisier numeric handling.
   - expr: smaller, friendlier and faster, with a smaller spec community.
8. **Auth policy**: keep "empty secret → skip auth" for new sources, or require auth by default? Is an unauthenticated plugin endpoint acceptable?
9. **Distribution and trust**: definitions from local files only, or a shared registry or git import (Alloy-style `import.git`)? Should definitions be pinned by hash? Any WASM signing?
10. **Hot reload**: required? If so, what happens to in-flight traces when a `TraceModel` changes?
11. **Pull sources**: should polling (Prowlarr/queue-style) be definable too, or stay Go-only for now? Allowing it means defining outbound-network permissions.
12. **Versioning**: `apiVersion` on definitions, and a policy for evolving the normalised event struct and `TraceModel` primitives.
13. **Licensing appetite**: is MPL-2.0 (HashiCorp go-plugin) acceptable next to MIT? Avoid copying Redpanda Connect Bloblang code unless the license at the exact tag is confirmed.

---

## 9. References

**Repo**: `internal/source/{sonarr,radarr,overseerr,download}.go`, `internal/receiver/{auth,handlers}.go`, `internal/correlate/{event,engine,store}.go`, `internal/spans/{schema,builder}.go`, `internal/poller/prowlarr.go`.

**Expression languages**:
- CEL: <https://github.com/google/cel-go>, <https://cel.dev>, <https://kubernetes.io/docs/reference/using-api/cel/>
- expr: <https://expr-lang.org>, <https://github.com/expr-lang/expr>
- OTTL:
  - <https://opentelemetry.io/blog/2026/ottl-v1/>
  - <https://github.com/open-telemetry/opentelemetry-collector-contrib/blob/main/pkg/ottl/LANGUAGE.md>
  - <https://pkg.go.dev/github.com/open-telemetry/opentelemetry-collector-contrib/pkg/ottl>
- gval: <https://github.com/PaesslerAG/gval>
- Path languages: <https://github.com/tidwall/gjson>, <https://jmespath.org>, <https://www.rfc-editor.org/rfc/rfc9535>
- jq: <https://github.com/itchyny/gojq>
- CUE: <https://cuelang.org>
- Rego: <https://www.openpolicyagent.org/docs/policy-language>

**Scripting**:
- Starlark: <https://github.com/google/starlark-go>
- Lua: <https://github.com/yuin/gopher-lua>
- JavaScript: <https://github.com/dop251/goja>
- Risor: <https://github.com/risor-io/risor>, <https://risor.io>

**Plugins**:
- wazero: <https://wazero.io>
- Extism: <https://extism.org>, <https://github.com/extism/go-sdk>
- <https://github.com/knqyf263/go-plugin>
- <https://github.com/hashicorp/go-plugin>
- Go plugin package: <https://pkg.go.dev/plugin>

**Peers**:
- Bloblang: <https://docs.redpanda.com/connect/guides/bloblang/about/>, <https://www.redpanda.com/blog/redpanda-connect>
- VRL: <https://vector.dev/docs/reference/vrl/>, <https://github.com/vectordotdev/vrl>
- Fluent Bit:
  - <https://docs.fluentbit.io/manual/data-pipeline/processors/content-modifier>
  - <https://docs.fluentbit.io/manual/data-pipeline/filters/lua>
- OTel Collector:
  - <https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/processor/transformprocessor>
  - <https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/receiver/webhookeventreceiver>
  - <https://pkg.go.dev/github.com/open-telemetry/opentelemetry-collector-contrib/receiver/githubreceiver>
- Grafana Alloy:
  - <https://grafana.com/docs/alloy/latest/get-started/configuration-syntax/>
  - <https://grafana.com/docs/alloy/latest/get-started/custom_components/>
- n8n: <https://docs.n8n.io/data/expressions-for-transformation>
- Tekton and Argo: <https://tekton.dev/docs/triggers/interceptors/>, <https://argoproj.github.io/argo-events/sensors/filters/expr/>

**Webhook auth**:
- GitHub: <https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries>
- Stripe: <https://docs.stripe.com/webhooks#verify-events>
- Standard Webhooks: <https://github.com/standard-webhooks/standard-webhooks/blob/main/spec/standard-webhooks.md>
