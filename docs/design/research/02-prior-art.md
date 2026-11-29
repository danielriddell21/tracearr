# 02 — Prior art and competitive landscape

Status: research input, not a decision. Compiled 2026-11-29.
Scope: tools and specs that turn webhooks or events into OpenTelemetry (OTel) traces, plus tools that correlate long-running async workflows. The question is whether tracearr can be generalised from the *arr stack to "any webhook or event app → correlated traces", shipped as a standalone sidecar, an OTel Collector component, or both.

Method and confidence. These findings come from web search and fetched docs, READMEs and blog posts. Each entry is tagged with how it was checked:
- **[V]**: verified against the project's own docs or README page.
- **[S]**: taken from secondary sources (vendor blogs, tutorials, search summaries).

Where it matters, check claims marked [S] against source code before relying on them. Star counts and versions change quickly.

---

## 0. What tracearr does today (baseline for comparison)

- **Form factor:** a single Go binary that receives per-app HTTP webhooks and script callbacks (Overseerr/Jellyseerr, Sonarr/Radarr, NZBGet/SABnzbd) and exports traces over OTLP.
- **Correlation:** stateful. `internal/correlate` holds a correlation engine and a persistent store backed by bbolt (`store_bolt.go`). The store keys on a media identity and records trace IDs, span-ID pointers, attempts, and recently closed traces, and it survives restarts (`restart_test.go`).
- **Event timing:** spans are built after the fact from events that arrive hours or days apart, including synthetic spans such as `prowlarr.search` that cover the gap between two events.
- **Semantics:** domain-specific attributes (`media.*`, `download.*`, `prowlarr.*`) and a fixed causal tree.

The generalisation question is really this: **which parts are generic?** Candidates are the ingest, the correlation-key extraction, the state machine or tree template, durable state, synthetic gap spans, and retry and attempt handling. **Which parts are plugins?** Candidates are the per-app payload mapping and the semantic attributes.

---

## 1. Taxonomy of approaches found

| # | Approach | Correlation model | Examples |
|---|---|---|---|
| A | Webhook → trace, **stateless, deterministic IDs** hashed from IDs in the event | No state. Every event independently computes trace and span IDs from a run ID, attempt or job ID. Usually waits for a "completed" event that carries both start and end times. | OTel `githubreceiver`, `gitlabreceiver`, Liatrio `githubactionsreceiver`, `actions-metrics-converter`, Svix Stream `otel_trace` sink |
| B | **Post-hoc API reconstruction** after a run finishes | Polls or reads the system's API once the run is done and emits the whole trace at once | `otel-cicd-action` (Dash0/inception-health), `paper2/github-actions-opentelemetry`, buildevents `watch` |
| C | **Caller-supplied IDs** (CLI or wrapper) | The user passes the trace and parent IDs, usually taken from CI environment variables | Honeycomb `buildevents`, `otel-cli`, `krzko/setup-telemetry` |
| D | **Native in-engine instrumentation** | The engine knows the parent context because it runs the workflow | Jenkins OTel plugin, n8n, Airflow, Argo Workflows, Tekton, Temporal, Keptn, Workato |
| E | **Stateful event correlation into traces** | Keeps in-memory or durable state, joins events by keys or causality, and handles out-of-order arrival | **kspan** (archived), **tracearr** |
| F | Webhook → **logs** (generic) | No traces at all. Raw events become log records. | OTel `webhookeventreceiver`, Splunk/Honeycomb guides, Fluent Bit, Vector |
| G | **Vendor correlation products** (non-OTel data model) | A correlation-ID attribute is joined at query time, or a proprietary event schema is used | Datadog CI Visibility, Dynatrace Business Events/Flow, Celonis |
| H | **Process mining** (object-centric) | An offline event-log model in which events relate to many objects. Not traces at all. | OCEL 2.0, PM4Py, Celonis OCPM |

Key observation: **A** is crowded, but almost entirely limited to CI/CD. **E** is nearly empty. Its only notable occupant, kspan, is archived.

---

## 2. Entries

### 2.1 OpenTelemetry Collector contrib components

#### `webhookeventreceiver` [V]
- **What it does:** a generic push receiver for any webhook-style source. It ingests payloads as **logs only**, at beta stability. You are expected to post-process them with the transform processor or OTTL. Release 0.121 added `split_logs_at_newline`.
- **Form factor:** a Collector receiver (contrib). Apache-2.0.
- **Correlation:** none. There are no traces and no state.
- **Gap vs goal:** it handles the ingest half of the problem and nothing else. Today a user would have to build "webhook → logs → ???". No contrib connector turns correlated logs into spans; the only related Grafana Alloy connector, `spanlogs`, goes the other way, traces → logs.
- **Overlap risk:** high for ingest. A tracearr Collector component would likely sit next to this receiver, or consume its output, rather than compete with it.
- **Sources:**
  - https://explorer.opentelemetry.io/collector/components/contrib/webhookeventreceiver
  - https://www.honeycomb.io/blog/unleash-saas-data-webhookevent-receiver
  - https://grafana.com/docs/alloy/latest/reference/components/otelcol.connector.spanlogs

#### `githubreceiver` (CI/CD tracing) [V]
- **What it does:** receives `workflow_run` and `workflow_job` webhooks and builds traces. The run is the root span, with job, step and queue spans beneath it. A scraper mode also produces VCS metrics. Traces and metrics are both alpha.
- **Correlation:** **stateless and deterministic**, so no state is needed:
  - Trace ID = sha256(run_id + run_attempt + "t"), truncated.
  - Root span ID is hashed from the same inputs with a different suffix.
  - Job, step and queue span IDs are hashed from `check_run_id`, behind the `UseCheckRunID` feature gate. Step IDs also include the step name.
- **Inside the run:** steps can compute a matching `TRACEPARENT` from built-in GitHub context, so tools running inside the job join the same trace. This is the strongest existing pattern for "external events and in-process spans in one trace."
- **Retries:** each attempt is keyed into a separate trace. Span links to the previous attempt are not documented for contrib (Liatrio's variant links them).
- **Limitations:** step names must be unique, or span IDs collide. Optionally the raw payload is attached as a span event, 5–50 KB. GitHub cannot send custom auth headers.
- **Form factor:** Collector receiver. Apache-2.0. Driven by Liatrio and the CI/CD SIG.
- **Gap vs goal:** deterministic IDs only work because GitHub puts every needed ID in every payload and sends a terminal event with both timestamps. The *arr stack and most SaaS webhooks don't do this. Sonarr's grab event doesn't carry the Overseerr request ID, for example, so stateless hashing can't join them.
- **Sources:**
  - https://pkg.go.dev/github.com/open-telemetry/opentelemetry-collector-contrib/receiver/githubreceiver
  - https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/receiver/githubreceiver
  - https://www.cncf.io/blog/2026/09/08/distributed-tracing-for-ci-pipelines-without-touching-a-single-workflow-file/
  - https://bex.co/blog/2026/10/02/zero-instrumentation-ci-tracing-otel-githubreceiver

#### `gitlabreceiver` [V]
- **What it does:** turns pipeline webhooks into pipeline and job spans. Traces are alpha. Requires contrib v0.123 or later.
- **Correlation:** deterministic IDs from the pipeline or job ID plus `finished_at`. Consequences:
  - **In-progress pipelines are dropped** (the receiver returns HTTP 204), so it is completion-only.
  - Manual spans inside jobs can't join the trace, because `finished_at` isn't known while the job runs.
  - **Parent/child and multi-project pipelines are not linked**, so each becomes a separate trace.
- **Gap vs goal:** this shows the limit of stateless design. Anything that needs cross-entity causality (pipeline → child pipeline) is unsolved. That kind of causality is exactly what tracearr's correlation does.
- **Sources:**
  - https://pkg.go.dev/github.com/open-telemetry/opentelemetry-collector-contrib/receiver/gitlabreceiver
  - https://signoz.io/docs/cicd/gitlab/gitlab-traces

#### Liatrio `githubactionsreceiver` / distribution [S]
- **What it does:** a predecessor and variant of the above, in the Liatrio OTel distribution. Trace ID = hash(run ID, attempt, "t").
- **Retries:** for attempt > 1, it **links the root span to the previous attempt's trace ID**. That is a useful precedent for tracearr's retry and re-request handling.
- **Status:** development.
- **Sources:**
  - https://beta.pkg.go.dev/github.com/liatrio/liatrio-otel-collector/receiver/githubactionsreceiver
  - https://github.com/liatrio/liatrio-otel-collector

#### Other contrib
- I found no Azure DevOps, Bitbucket, Jira, Stripe or generic "events → traces" receiver or connector in contrib [S]. Tail sampling is relevant as a **risk**:
  - `decision_wait` defaults to 30s.
  - Late spans after a decision are dropped or start a new pending trace.
  - All spans of a trace must reach the same Collector instance.
- Multi-day traces are effectively incompatible with tail sampling unless sampling is keyed on something other than trace completeness.
- **Source:** https://pkg.go.dev/github.com/open-telemetry/opentelemetry-collector-contrib/processor/tailsamplingprocessor

### 2.2 OTel CI/CD SIG and semantic conventions [V]
- **Origin:** the CI/CD SIG launched in 2024–2025, led largely by Liatrio and others. The first `cicd.*` attributes appeared in semconv v1.27.0.
- **Span conventions** (status: Release Candidate):

  | Span | Kind | Name | Required attributes |
  |---|---|---|---|
  | `cicd.pipeline.run` | SERVER | `{action} {pipeline}` | `cicd.pipeline.result` (success, failure, error, timeout, cancellation, skip) |
  | `cicd.pipeline.task.run` | INTERNAL | (no pattern given) | `cicd.pipeline.task.name`, `.run.id`, `.run.result`, `.run.url.full` |

- **Other parts:** metrics are mixed stability. CI/CD and VCS resource and entity conventions exist.
- **Not covered:** long-running, async or reconstructed spans, and multi-entity workflows. Nothing in semconv addresses "business workflow" or "durable workflow" spans in general. The 2026 Dapr post suggests that broader discussion of async span kinds and links is still at an early stage.
- **Relevance:** the closest existing vocabulary for a generic "pipeline of stages" model. The *arr lifecycle maps loosely onto pipeline run → task runs. The SIG is also the natural home for any proposal tracearr makes upstream.
- **Sources:**
  - https://opentelemetry.io/docs/specs/semconv/cicd/cicd-spans/
  - https://opentelemetry.io/docs/specs/semconv/cicd/
  - https://opentelemetry.io/blog/2025/otel-cicd-sig/
  - https://opentelemetry.io/blog/2026/dapr-workflow-observability/

### 2.3 CLI and wrapper tools (caller-supplied IDs)

#### Honeycomb `buildevents` [V]
- **What it does:** a small Go binary with `build`, `step`, `cmd` and `watch` modes. Trace ID = a CI build ID you supply, such as `GITHUB_RUN_ID` or `CIRCLE_WORKFLOW_ID`. Step IDs are a hash of the step name.
- **Statefulness:** stateless, because every call carries its IDs and start times.
- **Origins:** pre-OTel, and Honeycomb-centric (Libhoney). Licensed Apache-2.0 [S].
- **Gap:** there is no ingest. It assumes you can run commands inside the workflow. The `watch` mode, which polls CircleCI until the workflow finishes, is a form of post-hoc reconstruction.
- **Sources:**
  - https://pkg.go.dev/github.com/honeycombio/buildevents@v0.4.4
  - https://docs.honeycomb.io/integrations/build-pipelines.md

#### `otel-cli` (equinix-labs) [V]
- **What it does:**
  - Lets you set `--force-trace-id`, `--force-span-id`, `--force-parent-span-id`, `--start` and `--end`. Spans can therefore be fabricated after the fact with explicit timing, which is exactly the primitive tracearr needs.
  - `span background` holds a span open in a process and closes it via a socket.
  - Carrier files persist a `traceparent` between commands.
- **Status:** Apache-2.0, "experimental", with a single maintainer.
- **Gap:** a toolkit primitive, not a correlator. Users could already script "webhook → otel-cli" with shell glue, which is the low-end DIY competitor.
- **Sources:**
  - https://github.com/equinix-labs/otel-cli
  - https://opentelemetry.io/blog/2026/environment-variable-context-propagation/ (env-var propagation is being standardised)

#### GitHub Actions exporters [V/S]
- **`otel-cicd-action`:** now maintained by Dash0 (`dash0hq/otel-cicd-action`), with a fork at `corentinmusard/otel-cicd-action`. It descends from `inception-health/otel-export-trace-action`. It reads the run from the GitHub API after completion and emits the trace in one go. MIT, about 92 stars.
- **Others:**
  - `paper2/github-actions-opentelemetry`
  - `krzko/setup-telemetry`, `run-with-telemetry` and `export-job-telemetry`, which derive deterministic IDs from run ID and attempt and are meant to pair with the Collector receiver
  - Coralogix's own action
- **`0x4a5700/actions-metrics-converter`:** a standalone Go webhook → spans service with queue and exec spans, trace ID from the run ID. AGPL-3.0, 0 stars. Proof that the "standalone sidecar" form factor gets reinvented ad hoc.
- **Sources:**
  - https://github.com/corentinmusard/otel-cicd-action
  - https://dash0.com/guides/github-actions-observability-opentelemetry-tracing
  - https://github.com/paper2/github-actions-opentelemetry
  - https://github.com/krzko/setup-telemetry
  - https://github.com/0x4a5700/actions-metrics-converter

#### Jenkins OpenTelemetry plugin [V]
- **What it does:** in-process. It models jobs and pipelines as traces over OTLP and exports OTel env vars so Maven, Ansible and pytest can join the trace.
- **Status:** Apache-2.0, actively released (3.16xx series), installed on about 0.9% of controllers. One past security advisory, about credential capture.
- **Unclear:** behaviour across controller restarts is not documented.
- **Gap:** engine-native, so not a competitor for a webhook correlator. Useful as a model for exposing context to downstream tools.
- **Source:** https://plugins.jenkins.io/opentelemetry

### 2.4 Backends — Grafana Tempo (and peers) [S]
- **Role:** Tempo stores traces and does no correlation itself. That role matters here because the backend decides whether multi-day traces are usable at all.
- **Behaviour relevant to multi-day traces:**
  - Ingesters hold roughly the last 15 minutes of data.
  - Trace-by-ID without time bounds scans all blocks. With time bounds, it can return **partial traces** if spans fall outside the window.
  - Search ranges are capped by `max_duration`; one report cites 168h.
  - Spans of one trace written days apart land in different blocks and are combined at query time.
- **Jaeger** has no support for "in-flight" or partial spans. Upstream PRs were abandoned, and users are told to emit short start and finish spans instead.
- **Implication:** tracearr's "emit spans only when complete" approach is the backend-friendly one. A generic product must document backend caveats for traces that span days. Search windows, TraceQL duration filters and the absence of a root span until it closes all affect usability.
- **Sources:**
  - https://grafana.com/docs/tempo/latest/api_docs/
  - https://github.com/orgs/jaegertracing/discussions/3628
  - https://thenewstack.io/opentelemetry-challenges-handling-long-running-spans/
  - https://github.com/open-telemetry/opentelemetry-specification/discussions/3732

### 2.5 Generic pipeline and ETL tools

#### Benthos / Redpanda Connect [V/S]
- **What it does:** its tracers (`open_telemetry_collector`, `jaeger`, `redpanda`) trace **messages moving through the Connect pipeline itself**: one root span per message, with optional extraction of an upstream `traceparent` from HTTP or Kafka headers. It also has an `otlp_http` input.
- **What it doesn't do:** I found no feature that builds business-level traces from message *content* by correlating several messages.
- **License:** community components are Apache-2.0. Enterprise connectors need a commercial licence (RCL / Enterprise Edition), and the licensing has shifted over time.
- **Gap:** a capable ingest and transform layer with no correlation or state-machine semantics for traces. It could be a front end that feeds tracearr.
- **Sources:**
  - https://docs.redpanda.com/connect/components/tracers/about/
  - https://docs.redpanda.com/connect/components/tracers/open_telemetry_collector/
  - https://docs.redpanda.com/connect/get-started/licensing/

#### Vector (Datadog) [S]
- **What it does:** has an OpenTelemetry source with full OTLP decoding, and an OpenTelemetry sink, which is beta and **OTLP/HTTP only**, accepting logs, metrics and traces. A 2026 `otlp` codec does bidirectional conversion.
- **Transforms:** VRL can reshape events, and the `reduce` transform can merge events by key within a time window. That is the closest thing to stateful correlation in these tools, but its windows are in-memory and short-lived.
- **License:** MPL-2.0.
- **Gap:** no durable multi-day correlation and no span-tree templates.
- **Sources:**
  - https://vector.dev/docs/reference/configuration/sinks/opentelemetry/
  - https://vector.dev/highlights/2025-09-23-otlp-support/
  - https://vector.dev/blog/highlights-july-2026/

#### Fluent Bit [S]
- **What it does:** processors (content_modifier, OTel envelope) can modify spans and logs. I found **no logs → traces conversion**.
- **License:** Apache-2.0.
- **Gap:** same as Vector, with even less state.
- **Source:** https://docs.fluentbit.io/manual/data-pipeline/processors/content-modifier

#### Svix Stream `otel_trace` sink (webhook platform) [V]
- **What it does:** **the closest conceptual match to "any event → correlated trace".** A JavaScript handler maps each event to spans, with:
  - `traceIdKey`: events sharing a key share a trace
  - `spanIdKey` and `parentSpanIdKey`: parent/child linking by key
  - payload-derived start and end times
- **Correlation:** key-based. It appears stateless, presumably by hashing keys. The docs don't say whether matching reaches beyond a batch. No stage templates, no synthetic gap spans, no durable "open trace" state, no retry or attempt semantics.
- **Licensing:** commercial SaaS; Svix's core webhook server is MIT-licensed, but Stream is a hosted product. Svix also emits OTel traces of its own webhook *delivery* (message_attempt → http_attempt), on the Enterprise tier.
- **Overlap risk:** moderate. It validates demand, and a webhook vendor could extend it toward tracearr's space.
- **Sources:**
  - https://docs.svix.com/stream/sinks/otel_trace
  - https://docs.svix.com/opentelemetry-streaming
  - https://www.svix.com/blog/svix-otel-capabilities/

#### Hookdeck [S]
- **What it does:** Outpost (outbound delivery) has OTel traces, metrics and logs on all tiers, including self-hosted. The Event Gateway (inbound) has visual tracing, with OTel export on Enterprise.
- **Scope:** it traces delivery, not business workflow.
- **Source:** https://hookdeck.com/webhooks/platforms/hookdeck-outpost-vs-svix-dispatch-webhook-sending-comparison

### 2.6 Automation and iPaaS platforms

#### n8n [V/S]
- **What it does:** native OTel tracing (preview, n8n ≥ 2.19). It emits a `workflow.execute` span with `node.execute` children, and agent spans from 2.33. It supports W3C context on inbound webhooks and outbound HTTP.
- **License:** Sustainable Use License, which is fair-code rather than OSI.
- **Gap:** traces a single execution. It doesn't correlate *separate* executions or external events that form a multi-day business process, such as webhook A today and webhook B tomorrow.
- **Sources:**
  - https://docs.n8n.io/deploy/host-n8n/keep-n8n-running/trace-executions-with-opentelemetry
  - https://blog.n8n.io/trace-n8n-workflow-and-node-executions-with-opentelemetry/

#### Zapier [S]
- **What it does:** I found no native OTel export of zap runs. Third-party guides only instrument the *calling* side.
- **Gap:** a whitespace for "trace my zaps." It would require polling Zapier's API or webhooks.
- **Source:** https://openobserve.ai/docs/integration/ai/tools/zapier/

#### Workato [V]
- **What it does:** OTel trace streaming of recipe jobs over OTLP/HTTP, Enterprise plans only. It is not retroactive, and dropped spans aren't resent.
- **Source:** https://docs.workato.com/en/features/opentelemetry

### 2.7 Workflow engines (native tracing)

#### Temporal [V/S]
- **What it does:** SDK interceptors propagate context through workflows and activities. The OpenTelemetry v2 integration (Go) and Python `create_tracer_provider()` give **replay-safe, deterministic span IDs** derived from workflow state, and skip spans that already completed during replay.
- **Explicit limitation:** "no way to create a long-running span" that wraps a workflow (Python docs). The pattern is short spans per step.
- **License:** MIT.
- **Relevance:** proof that even purpose-built durable engines avoid long open spans and use deterministic IDs. That matches tracearr's design choice.
- **Sources:**
  - https://docs.temporal.io/develop/go/integrations/opentelemetry-v2
  - https://python.temporal.io/temporalio.contrib.opentelemetry.workflow.html
  - https://community.temporal.io/t/open-telemetry-context-propagation/6797

#### Argo Workflows [V]
- **What it does:** tracing is **beta and "likely to change incompatibly"**. Spans come from the workflow-controller and argoexec.
- **License:** Apache-2.0.
- **Sources:**
  - https://argo-workflows.readthedocs.io/en/latest/tracing/
  - https://argo-cd.readthedocs.io/en/stable/operator-manual/observability/ (Argo CD has native OTLP tracing)

#### Argo CD notifications → spans [S]
- Many 2026 tutorials build a **DIY webhook → span bridge**, for example a Flask service fed by Argo CD Notifications on sync-running, sync-succeeded and sync-failed. Datadog CD Visibility uses the same notification-webhook pattern.
- **Evidence of repeated demand** for a generic tool.
- **Source:** https://oneuptime.com/blog/post/2026-02-06-monitor-argocd-deployments-opentelemetry/view

#### Tekton, Airflow, Dapr, Keptn [S]
- **Tekton:** context passes from PipelineRun to TaskRun through the `tekton.dev/pipelinerunSpanContext` / `taskrunSpanContext` annotations. Pipelines-as-Code nests reconciler spans under its own.
  - https://issues.redhat.com/browse/SRVKP-8344
  - https://tekton.dev/blog/2026/02/27/tekton-pipelines-v1.10.0-observability-evolved/
- **Airflow:** has core OTel traces with a DAG run span and task spans. Retries **reuse persisted trace context**, so all attempts land in one trace, distinguished by try_number. That is a different retry policy from GitHub's one trace per attempt.
  - https://airflow.apache.org/docs/apache-airflow/3.4.0/administration-and-deployment/logging-monitoring/traces.html
- **Dapr workflows:** fixing broken hierarchy by embedding `traceparent` in activity messages. Span links and span kinds for async work are still exploratory.
  - https://opentelemetry.io/blog/2026/dapr-workflow-observability/
- **Keptn Lifecycle Toolkit:** one OTel trace per Kubernetes deployment, with pre and post phases as spans. Incubating.
  - https://keptn.sh/stable/docs/getting-started/observability/

### 2.8 Stateful event → trace correlators (closest to tracearr)

#### kspan (Weaveworks, then Honeycomb) [V]
- **What it does:** turns Kubernetes Events into spans and **joins them by causality**: it walks ownerRefs (Pod → ReplicaSet → Deployment) and attaches an event to a "recent" event on an owner.
- **Out-of-order events:** it **delays out-of-order events** until their parent arrives.
- **Trace IDs:** hashed from the root object's UID and generation.
- **State:** in-memory.
- **Status:** **archived** and read-only, with the README telling users not to use it. Apache-2.0.
- **Relevance:** the only real precedent for type E. It shows the concept is valued, the hard parts (out-of-order arrival, "recent" windows, attribution heuristics), and that a single-domain tool without durable state wasn't sustained.
- **Sources:**
  - https://github.com/honeycombio/kspan
  - https://pkg.go.dev/github.com/weaveworks-experiments/kspan
  - https://www.cncf.io/blog/2023/07/27/kelemetry-global-tracing-for-kubernetes-control-plane/ (Kelemetry, from ByteDance, does similar work for the Kubernetes control plane)

#### Application-level correlation-ID designs [S]
- Various repos and articles, such as barakoCMS PR #1097, Synapse issue #1515 and DEV.to posts, persist `traceparent` and a correlation ID on stored records and rebuild traces later. These are patterns inside the app, not tools.
- **Source:** https://dev.to/muhammadalimughal/observability-for-async-work-correlation-ids-job-traces-16f3

#### Standards for context in events [V/S]
- The **CloudEvents Distributed Tracing extension** carries `traceparent` and `tracestate` as event attributes. JSON libraries sometimes strip the fields.
- **CDEvents** (CD Foundation) defines CI/CD event types on CloudEvents. I didn't find trace-construction tooling for it.
- **Relevance:** an "emitter-cooperative" fast path. If a source app can echo a `traceparent`, correlation becomes trivial; tracearr needs a fallback for apps that can't.
- **Sources:**
  - https://pkg.go.dev/github.com/cloudevents/sdk-go/v2/extensions
  - https://oneuptime.com/blog/post/2026-02-06-propagate-trace-context-cloudevents/view

### 2.9 Vendor event-correlation products

#### Datadog CI Visibility [V/S]
- **What it does:** pipelines are modeled **like APM traces**. A custom-provider HTTP API (`POST /api/v2/ci/pipeline`) and a webhook intake support GitLab, CircleCI and AWS CodePipeline.
- **Data model, which is richer than OTel semconv:**
  - `running` and `blocked` statuses for in-flight and manual-gate pipelines
  - `partial_retry`, `previous_attempt` and `is_resumed` for retries and resumes
  - unique IDs per attempt
- **Gap:** proprietary and Datadog-only, limited to CI/CD.
- **Relevance:** **its blocked, resumed and partial-retry concepts map closely onto *arr realities**: manual interaction required, re-search, and re-grab after a failed download. A useful vocabulary reference.
- **Sources:**
  - https://docs.datadoghq.com/continuous_integration/guides/pipeline_data_model/
  - https://docs.datadoghq.com/continuous_integration/pipelines/custom/
  - https://docs.datadoghq.com/api/latest/ci-visibility-pipelines/send-pipeline-event/

#### Dynatrace Business Events / Business Flow / OpenPipeline [S]
- **What it does:** business events are ingested via API (`/api/v2/bizevents/ingest`) or extracted from logs and spans through OpenPipeline. **Business Flow** correlates steps by a **shared correlation-ID attribute**, such as order_id, at query time, then shows step timings and drop-offs.
- **Caveat:** biz events are reportedly **not** correlated with distributed traces, even when they carry trace and span IDs.
- **Gap:** proprietary, and an event analytics model rather than OTel traces. Conceptually it is the commercial version of "any events → correlated workflow view."
- **Overlap risk:** medium in messaging ("business process observability"), low in OSS terms.
- **Sources:**
  - https://docs.dynatrace.com/docs/observe/business-observability/bo-event-processing/bo-processing-openpipeline
  - https://docs.dynatrace.com/docs/observe/business-observability/bo-events-capturing/bo-events-capturing-logs-and-spans
  - https://www.dynatrace.com/news/blog/practical-business-process-monitoring-for-real-time-business-observability/

### 2.10 Process mining

#### OCEL 2.0 / PM4Py / Celonis [V/S]
- **OCEL 2.0** (RWTH Aachen, 2023–24): a standard for **object-centric event logs**, in which events relate to many objects (request, series, episode, download) with qualified relations. Formats are XML, JSON and SQLite.
- **PM4Py:** supports OCEL 2.0 discovery and conformance checking. **AGPL-3.0** (older versions GPL), with commercial licensing available.
- **Celonis:** commercial object-centric data model, mostly batch extraction. Message-based streaming integration was only an R&D prototype at Celosphere 2025.
- **Bridge to OTel:** I found **no tool converting OTel traces to OCEL** or the reverse.
- **Relevance:**
  1. The *arr domain is object-centric by nature. One request fans out to several episodes and downloads, and one download can satisfy several requests (season packs). Traces force a single tree, which is a known modeling mismatch that OCEL handles natively.
  2. An optional OCEL export from the same correlation state could be a differentiator for analytics such as conformance ("where do requests stall?").
- **Sources:**
  - https://arxiv.org/abs/2403.01975
  - https://www.ocel-standard.org (via https://arxiv.org/pdf/2403.01982)
  - https://github.com/process-intelligence-solutions/pm4py
  - https://docs.celonis.com/en/object-centric-process-mining.html
  - https://celosphere25.celonis.com/celosphere/session/3510750/simplify-celonis-data-integration

---

## 3. Comparison matrix

| Tool | Form factor | Ingest | Stateful? | Trace ID strategy | Multi-day | Cross-entity causality | Retries/attempts | License | Maturity |
|---|---|---|---|---|---|---|---|---|---|
| OTel webhookevent | Collector rcv | any webhook | no | n/a (logs) | n/a | no | no | Apache-2.0 | beta (logs) |
| OTel githubreceiver | Collector rcv | GitHub webhooks | no | hash(run, attempt) | n/a (CI) | within run only | trace per attempt | Apache-2.0 | alpha |
| OTel gitlabreceiver | Collector rcv | GitLab webhooks | no | hash(id, finished_at) | completion-only | **no** (child pipelines unlinked) | — | Apache-2.0 | alpha |
| Liatrio GHA rcv | Collector rcv | GitHub | no | hash(run, attempt) | n/a | within run | **link to prev attempt** | Apache-2.0 | dev |
| otel-cicd-action | GH Action | GitHub API | no | post-hoc | n/a | within run | — | MIT | active |
| buildevents | CLI | none | no | caller-supplied | n/a | caller-managed | — | Apache-2.0 [S] | stable, old |
| otel-cli | CLI | none | carrier file | caller-supplied/forced | manual | manual | — | Apache-2.0 | experimental |
| Jenkins/n8n/Airflow/Argo/Tekton/Temporal | in-engine | n/a | engine | engine | per engine | within engine | varies | various | varies |
| Svix Stream otel_trace | SaaS sink | Svix sources | no? | key-based | ? | key-based parent | no | commercial | GA? [S] |
| Redpanda Connect / Vector / Fluent Bit | pipeline | many | short windows (Vector reduce) | pipeline-internal | no | no | no | Apache/MPL | mature |
| kspan | k8s controller | k8s Events | in-memory | hash(root UID, gen) | limited | **yes** (ownerRefs) | no | Apache-2.0 | **archived** |
| Datadog CI Vis | SaaS | webhooks/API | vendor | vendor | yes | pipeline/job | **rich** | proprietary | GA |
| Dynatrace Biz Flow | SaaS | API/OpenPipeline | vendor | correlation attr at query | yes | single corr. ID | — | proprietary | GA |
| OCEL/PM4Py | library/std | files | offline | n/a | yes | **object-centric** | n/a | AGPL / CC-BY spec | mature (academic) |
| **tracearr** | sidecar binary | *arr webhooks/scripts | **durable (bbolt)** | engine-assigned, persisted | **yes** | **yes** (request→grab→download→import) | attempts + closed-trace memory | MIT | early |

---

## 4. Gap analysis — what nobody does well

1. **Durable, stateful correlation of events from *different* systems into one causal trace across hours or days.** Everything in contrib is stateless and depends on one system putting all the IDs in every payload (GitHub, GitLab). The one cross-entity correlator, kspan, was in-memory, Kubernetes-only and is archived. gitlabreceiver can't even link parent and child pipelines.
2. **A declarative, generic "correlation spec":**
   - which fields are join keys per source
   - how keys chain (A's `requestId` ↔ B's `tmdbId` ↔ C's `downloadId`)
   - stage templates
   - span kinds and names
   - synthetic gap spans
   - timeouts that close or abandon a trace

   Svix comes closest, with key-based trace, span and parent mapping, but it is SaaS-only and has no stage, state or timeout semantics. Vector's `reduce` is short-window and has no span output.
3. **Handling incompleteness:** events that never arrive, out-of-order arrival, duplicate or replayed webhooks, restarts mid-workflow, and "abandoned" outcomes. Stateless receivers either drop in-progress data (GitLab returns 204) or don't model it. Datadog has the richest model (`running`, `blocked`, `is_resumed`, `partial_retry`), but it is proprietary.
4. **Retry and attempt semantics with span links.** Three different policies exist and none is standard:
   - a new trace per attempt (GitHub)
   - the same trace across attempts (Airflow)
   - a link to the previous attempt (Liatrio, Datadog)

   No semconv guidance exists.
5. **Domain-neutral semconv for async business workflows.** CI/CD semconv is the only "pipeline" vocabulary. Workflow and durable-execution conventions are only being discussed (Dapr post). This is a vacuum tracearr could help fill, or be blocked by.
6. **Many-to-many relationships.** One download can satisfy N requests (season packs), and one request can fan out to N episodes. Trees can't represent this well; span links can, partially. Process mining (OCEL) handles it natively but has no bridge to OTel.
7. **Self-hosted and homelab SaaS-webhook tracing:** *arr, Home Assistant, Gitea or Forgejo, Paperless, Immich, Zapier. Nobody serves this segment. Every Argo CD notifications or Zapier "trace bridge" today is a DIY Flask script.
8. **Backend ergonomics for multi-day traces** (Tempo search windows, tail sampling, root-span-late): undocumented almost everywhere.

---

## 5. Positioning options (for the owner to weigh — not decided)

| Option | Description | Pros | Cons / risks |
|---|---|---|---|
| **P1. Standalone sidecar, generic engine + source "packs"** | Keep the binary; extract a generic correlation engine. Sources (*arr, Argo CD, Gitea, Home Assistant…) become declarative mappings or plugins. | Matches current code; durable state is easy (bbolt); serves homelab and self-hosted users who don't run a Collector; MIT. | You build ingest, auth and HMAC yourself, duplicating the Collector; one maintainer has to curate many packs. |
| **P2. OTel Collector component(s)** | (a) a receiver per source, or (b) a generic **connector**, logs → traces, that consumes `webhookeventreceiver` output and applies a correlation spec, with state through the Collector storage extension. | Reuses Collector ingest, auth, batching, exporters and storage; discoverable in contrib and the registry; aligns with the CI/CD SIG. | Contrib acceptance bar (sponsor, code owners, stability policy); stateful components are unusual and break horizontal scaling (needs sharding by key, like tail sampling); Go module and version churn; a homelab user must run a Collector. |
| **P3. Library core + both form factors** | A Go module (`correlate` engine + spec), wrapped as a sidecar binary **and** a custom Collector component distributed via OCB, out of contrib at first. | Hedges both audiences; contrib upstreaming later is optional. | Double the packaging and test surface; API stability burden. |
| **P4. Spec-first / standards play** | Publish the correlation-spec format and semconv proposals (workflow, attempt and link conventions) to the CI/CD SIG; tracearr is the reference implementation. | Fills gap 5; credibility. | Slow; the SIG may prefer its own shapes; distraction from shipping. |
| **P5. Stay niche (*arr) and excel** | Don't generalise; deepen the *arr experience (dashboards, Jellyfin/Plex playback, Prowlarr). | Lowest risk; clear audience; no overlap. | Caps the ceiling; generic demand (Argo CD and Zapier bridges) goes unserved. |
| **P6. Add OCEL export** (orthogonal) | Same correlation state, exported as OCEL 2.0 for process-mining analysis. | Unique differentiator; handles many-to-many relationships. | Niche audience; PM4Py's AGPL needs care if bundled (exporting files is fine). |

---

## 6. Overlap and competitive risks

- **Upstream contrib expansion (high likelihood, medium impact):** the CI/CD SIG keeps adding receivers (GitHub, GitLab; Azure DevOps or Jenkins likely next). If someone proposes a generic "events → traces" connector in contrib, a standalone tracearr loses mindshare among Collector users. *Mitigation:* engage the SIG early, or be that proposal.
- **The stateless deterministic-ID pattern is "good enough" for many sources.** If a source carries a stable workflow ID in every event, a stateless OTTL-plus-hash approach with no state may be all users need. tracearr's value is concentrated where **keys chain across systems**, or where events lack end times. Positioning should say so.
- **Webhook-platform vendors (Svix, Hookdeck)** already map events to traces by key. They could add state and templates. They're commercial and SaaS, so overlap is lower for self-hosters.
- **Engine-native tracing is growing** (n8n, Workato, Airflow, Argo, Tekton). As apps add native OTel with W3C propagation, the need for external correlation falls *for those apps*. tracearr becomes most valuable for apps that will never instrument themselves, such as *arr and small SaaS webhooks.
- **Vendor products** (Datadog CI/CD Visibility, Dynatrace Business Flow) own the enterprise "business process observability" story. Competing there is unrealistic; complementing them through OTLP export is fine.
- **Semconv drift:** if a workflow or business-process semconv appears later with different shapes, an early generic tracearr schema may need breaking migrations. Mapping to `cicd.*` where it fits reduces that risk.
- **Backend limitations** (Tempo partial traces and search windows, tail sampling) could make "multi-day traces" look broken to users regardless of tracearr's correctness. That is a support-burden and reputation risk.
- **Precedent of abandonment:** kspan, the closest analogue, was archived. Stateful correlation heuristics are hard to keep correct across many sources, which argues for a small, declarative, well-tested core.

---

## 7. Open questions for the owner

1. **Audience:** primarily homelab and self-hosters (no Collector, single binary), platform teams (Collector-centric), or both? This drives P1 vs P2 vs P3.
2. **Contrib ambition:** is upstreaming to `opentelemetry-collector-contrib` a goal? It means sponsors, code owners, the stability policy and Apache-2.0. tracearr is MIT, so is relicensing or dual-licensing acceptable?
3. **Statefulness in a Collector:** would you accept single-replica or sharded-by-key deployment (like tail sampling's load-balancing exporter) to keep durable state, or should the generic engine try a stateless deterministic-ID mode when the source allows it?
4. **Correlation spec:** declarative (YAML/CEL/OTTL) vs code plugins (Go interfaces, WASM)? How expressive: key chains, many-to-many, timeouts, synthetic gap spans?
5. **Retry policy:** new trace per attempt with span links (GitHub/Liatrio style), or one trace with repeated child spans (Airflow style)? Should it be configurable per source?
6. **Many-to-many relationships** (season packs, multi-request downloads): span links, duplicated subtrees, or out of scope? Is OCEL export (P6) interesting?
7. **Semconv:** map onto `cicd.pipeline.run` / `cicd.pipeline.task.run` where it fits, keep domain namespaces (`media.*`), or propose a new workflow namespace upstream (P4)?
8. **Emitter cooperation:** should tracearr expose a "traceparent callback" (like githubreceiver's step TRACEPARENT, or the CloudEvents tracing extension) so cooperative apps and scripts (NZBGet, SAB helpers) can join directly?
9. **Which second domain** proves generality? Candidates: Argo CD notifications, Gitea/Forgejo Actions, Home Assistant automations, Paperless/Immich pipelines, Zapier/n8n cross-execution correlation.
10. **In-flight visibility:** should open workflows be visible before completion (partial or "running" spans, metrics, a status API), given that backends handle partial spans poorly?
11. **Backend support stance:** which backends to test and document officially (Tempo, Jaeger, SigNoz, Honeycomb), including guidance on search windows and tail sampling for multi-day traces?
12. **Scope creep guard:** where does tracearr stop? Does it stay a correlator only, or also own ingest, auth, replay or dead-letter handling, or rely on webhookevent, Redpanda Connect or Svix in front?

---

## 8. Source index (primary)

- OTel contrib webhookevent: https://explorer.opentelemetry.io/collector/components/contrib/webhookeventreceiver
- OTel githubreceiver: https://pkg.go.dev/github.com/open-telemetry/opentelemetry-collector-contrib/receiver/githubreceiver ; https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/receiver/githubreceiver
- OTel gitlabreceiver: https://pkg.go.dev/github.com/open-telemetry/opentelemetry-collector-contrib/receiver/gitlabreceiver
- Tail sampling: https://pkg.go.dev/github.com/open-telemetry/opentelemetry-collector-contrib/processor/tailsamplingprocessor
- CI/CD semconv: https://opentelemetry.io/docs/specs/semconv/cicd/cicd-spans/ ; SIG blog https://opentelemetry.io/blog/2025/otel-cicd-sig/
- Dapr async workflow post: https://opentelemetry.io/blog/2026/dapr-workflow-observability/
- Long-running spans: https://thenewstack.io/opentelemetry-challenges-handling-long-running-spans/ ; https://github.com/open-telemetry/opentelemetry-specification/discussions/3732 ; https://github.com/orgs/jaegertracing/discussions/3628
- Honeycomb trace shapes: https://www.honeycomb.io/blog/exotic-trace-shapes
- buildevents: https://pkg.go.dev/github.com/honeycombio/buildevents@v0.4.4
- otel-cli: https://github.com/equinix-labs/otel-cli
- otel-cicd-action: https://github.com/corentinmusard/otel-cicd-action
- actions-metrics-converter: https://github.com/0x4a5700/actions-metrics-converter
- Liatrio: https://github.com/liatrio/liatrio-otel-collector
- Jenkins plugin: https://plugins.jenkins.io/opentelemetry
- Tempo API: https://grafana.com/docs/tempo/latest/api_docs/
- Redpanda Connect tracers: https://docs.redpanda.com/connect/components/tracers/about/
- Vector OTel sink: https://vector.dev/docs/reference/configuration/sinks/opentelemetry/
- Fluent Bit processors: https://docs.fluentbit.io/manual/data-pipeline/processors/content-modifier
- Svix otel_trace sink: https://docs.svix.com/stream/sinks/otel_trace
- n8n: https://docs.n8n.io/deploy/host-n8n/keep-n8n-running/trace-executions-with-opentelemetry
- Workato: https://docs.workato.com/en/features/opentelemetry
- Temporal: https://docs.temporal.io/develop/go/integrations/opentelemetry-v2
- Argo Workflows: https://argo-workflows.readthedocs.io/en/latest/tracing/
- Airflow: https://airflow.apache.org/docs/apache-airflow/3.4.0/administration-and-deployment/logging-monitoring/traces.html
- kspan: https://github.com/honeycombio/kspan
- Datadog pipeline data model: https://docs.datadoghq.com/continuous_integration/guides/pipeline_data_model/
- Dynatrace business events: https://docs.dynatrace.com/docs/observe/business-observability/bo-event-processing/bo-processing-openpipeline
- OCEL 2.0: https://arxiv.org/abs/2403.01975 ; PM4Py: https://github.com/process-intelligence-solutions/pm4py
- Celonis OCPM: https://docs.celonis.com/en/object-centric-process-mining.html
