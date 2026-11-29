# RESULTS: `netcap`

- **Decision area:** D7 network capture
- **Approach in one sentence:** A Go HTTP tap (reverse, forward/HTTP_PROXY, or transparent mode) tees request and response bodies off the request path, scrubs secrets, and turns allow-listed fields into normalised contract Events through declarative match rules. A second spike tried to run Beyla/OBI eBPF privileged on this host.
- **Commit/date, Go version, OS:** uncommitted, 2026-11-29, go 1.27.1, Linux 6.18.44-fc-v880 (Firecracker VM), Docker compose project `proto-netcap`.
- **How to run:** `cd prototypes/netcap && go test ./...` (no Docker). Live: `CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/ ./cmd/... && docker compose -p proto-netcap -f deploy/docker-compose.yaml up -d --build`, then `docker compose -p proto-netcap exec client-direct loadgen -targets sabnzbd=http://tap-sab:8081,sonarr=http://tap-sonarr:8082`. eBPF: `sh ebpf/run.sh`. Tear down with `docker compose -p proto-netcap -f deploy/docker-compose.yaml down -v`.

## Verdicts

| Question | Verdict |
|---|---|
| Reverse-proxy tap can capture req+resp, scrub, and derive grab / series-add events from the *arr stack | **Possible** (fixture h passes; also run live in Docker) |
| Forward proxy (`HTTP_PROXY`) | **Possible for plain HTTP only**; HTTPS via CONNECT is opaque (only host:port and duration) |
| `network_mode: service:x` sidecar | **Possible** as a forward proxy in the client's netns, but source identity is lost (all peers are `localhost`). Transparent REDIRECT variant **unverified**: no iptables in the images and apk has no network here |
| eBPF (OBI/Beyla) body capture of `nzo_id` / request body / query on THIS host | **Not possible here: both images fail at startup** because the kernel has `CONFIG_KPROBES` unset, so there is no `kprobe_events`. Body capture itself is **unverified** |
| Tap as a full replacement for webhooks | **No**: fine for grab and add, but it loses source-side semantics (see section "What is lost") |

## 1. Fixtures

| # | Scenario | Pass? | Test name | Notes |
|---|---|---|---|---|
| a-g | arr-*, github | n/a | | Capture-only prototype: it does not build spans from webhooks |
| h | network-arr-grab | y | `TestFixtureH_NetworkArrGrab` | Events go through `Join`, a tiny key-join stand-in for the correlator (D4) |

Automated for h: span count (3 in T1 + optional T2), names, same-trace membership, parents (with `parent_alternatives`), start/end from `at`, required attrs, span events, dropped events produce nothing, the unrelated addurl does not join T1, and secrets absent from events and from the scrubbed evidence dump. The taint counter must stay 0.

Allowed variations chosen:
- Join uses keys only, never titles: `tvdbId -> sonarr.series (POST response) -> download.id (Sonarr queue poll binding) -> grab/progress/done`.
- Download end is `history.completed` from the body (19:53:34), not the capture time of the poll (19:53:38).

Failure modes of the join:
- If nobody polls `GET /api/v3/queue` (Overseerr or the UI), there is no binding and the grab is orphaned.
- The binding arrives about 6 minutes after the grab, so a streaming correlator must re-parent late.
- NZBGet `append` was never in fixture h. The rule is built from NzbgetProxy.cs and covered only by a **synthetic** test (`TestLiveTap_NZBGetAppend_Synthetic`), so it is not verified against real traffic.

Other tests: `TestLiveTap_ReverseAndForward_MatchOffline` (live tap over httptest gives the same events as offline), `TestLiveTap_Gzip`, `TestRuleFragility`, `TestScrubURL`, `TestScrubHeadersAndBodies`, `TestTaintCatchesSloppyRule`, and `TestFixtureH_RestartReemitsHistory`.

Restart: poll-diff state (`State`) is in memory. After a restart the next history poll re-emits completions. This is documented and not fixed; the state would need persisting.

## 2. Size of the definition

| What | LOC | Files | Notes |
|---|---|---|---|
| Match rules (SAB addurl/addfile/queue/history, NZBGet append, arr add series/movie, arr queue binding) | 496 | `rules.go` | Go code, declarative `Rule{Method, Path regex, Query}` plus an `Extract` func. Not user-editable without Go |
| Scrubber | 239 | `scrub.go` | |
| Proxy (reverse/forward/transparent) | 287 + 41 | `proxy.go`, `origdst_linux.go` | |
| Join stand-in | 118 | `join.go` | |
| Go code total, excluding tests | 1377 (+ ~180 in `cmd/`) | | `wc -l` |

## 3. Correctness properties

| Property | y/n | Evidence |
|---|---|---|
| Secrets never exported (h) | y | `TestFixtureH_NetworkArrGrab` (events + evidence); live: `grep -c` of both API keys over all four tap logs = 0; URLs print `apikey=REDACTED`, including the nested indexer `apikey` inside SAB's `name=` URL |
| Rules allow-list fields, never copy raw URL/headers/bodies | y | `Extract` reads named fields; a taint pass redacts leaks and counts them (`TestTaintCatchesSloppyRule`) |
| Request body, query and response body visible to the tap | y | multipart filename -> `media.release_title`; `nzo_ids` from the response -> `download.id`; series id from the POST /series response |
| Capture never fails or slows the request path | partly | Sink runs in a goroutine, bodies are capped (1 MiB) while streaming through. But the tap is **in the path**: if it dies, the app breaks (not fail-open) |

## 4. Backend render (Tempo + Jaeger)

n/a, this is the capture half and emits Events, not spans. Not exported to Tempo/Jaeger (**unverified**).

## 5. Cost

Latency, measured in Docker (alpine, bridge network, Go client, `loadgen -bench 3000`, POST `sab-addfile` with a 911-byte multipart body, 50 warm-ups; two runs, from `/tmp/claude-0/bench.txt`).

| Path | p50 | p95 | p99 |
|---|---|---|---|
| direct client -> stub | 148-171 us | 247-285 us | 341-532 us |
| reverse tap | 494-521 us | 799-955 us | 1.2-1.6 ms |
| forward tap (HTTP_PROXY) | 466-606 us | 767 us-1.7 ms | 1.2-3.2 ms |
| sidecar (netns-shared forward tap) | 435-489 us | 733 us-1.2 ms | 1.0-1.9 ms |

Overhead is about **+0.3 ms p50 and +0.5 to 1 ms at p95** per request on loopback-class links. The extra hop dominates, not the capture. It is negligible next to real *arr calls (ms to seconds) and against NZB uploads. These runs are noisy (VM, shared host); take them as order of magnitude. In-process `go test -bench`: direct 55 us vs tap 407 us (addfile). The rules plus scrub cost **135 us per exchange** (`BenchmarkEngineProcess_FixtureH`), off the request path.

| Metric | Value | How measured |
|---|---|---|
| Binary size | 7.5 MB `netcap` (static, stripped, CGO off) | `go build -trimpath -ldflags="-s -w"` |
| Added dependencies | 0 beyond the std lib and the fixtures module | `go list -deps` |
| State | in-memory poll-diff maps; nothing persisted | |

## 6. Fit

- **Collector-receiver compatibility (D3):** with changes. The proxy is a long-lived listener with goroutines, which is fine inside a receiver. The rules are Go code, not `confmap`-style config, so they would need a declarative form (or OTTL).
- **User learnability (1-5):** 2 / 5 for deployment, because the user must re-point apps at the tap or set the proxy in each app's UI (*arr apps take a proxy in Settings -> General, not usually the env var). 1 / 5 for writing a rule, which is Go regex over paths, queries and JSON.

## 7. Detail

### Modes, as run in Docker (all three produced the same 8 exchanges, and the same events)

| Mode | How wired | Result |
|---|---|---|
| Reverse | `tap-sab:8081 -> sab:8080`, `tap-sonarr:8082 -> sonarr:8989`; client re-pointed | Works; `src_app` from reverse DNS of the client IP (`proto-netcap-client-direct-1`); `dst_app` from config |
| Forward | `HTTP_PROXY=http://tap-fwd:3128`; client keeps `http://sab:8080` URLs | Works; `dst_app` is the host name; `src_app` from reverse DNS |
| Sidecar | `tap-side` with `network_mode: service:client-side`, listening on `127.0.0.1:3128`, `HTTP_PROXY=http://127.0.0.1:3128` | Works, but **`src_app=localhost` for everything**: the sidecar only knows its own client. Fine for "this app's outbound calls", useless for multi-client identity |
| Transparent (iptables REDIRECT + `SO_ORIGINAL_DST`) | code in `origdst_linux.go` | **Unverified**: no iptables userland in alpine and `apk add` failed (no network from the container) |

### Rule fragility (`TestRuleFragility`, baseline = Sonarr 4 `addfile`)

| Variation | Result |
|---|---|
| `/sabnzbd/api` url_base, `MODE=AddFile` case | still matches, key extracted |
| `output=xml` response | grab event but **no `download.id`** (`net.missing=response.nzo_ids`); rule parses JSON only |
| `mode` in the multipart body, not the query | **no event** (miss) |
| response body not captured (eBPF-like) | grab event but no `download.id` |
| response gzip | the live tap decodes it; the offline path doesn't |
| SAB `status:false` | `sabnzbd.grab.rejected` |
| HTTP 403 | no event |

The rules encode internal client-to-server API usage (NzbgetProxy has v12/v13/v16 branches), so they break when Sonarr or SAB change `mode` semantics. Webhooks are a documented, versioned contract.

### What is lost versus webhooks

- **Source-side semantics:** Sonarr's own "Grab" payload carries the release, indexer, quality, custom formats, `isUpgrade`, and `downloadId`. The tap only sees what is on the wire to the download client.
- **Import, upgrade and "imported" events** happen on disk and are never on the wire; only a later poll shows a changed queue or history.
- **Absence of TLS visibility**: HTTPS (CONNECT) gives host and duration only; the apps would need to be pointed at an HTTP tap, or the tap must terminate TLS with a trusted CA.
- **Time and edges:** polls give edges only by diffing, with a latency of the poll interval (history completion arrived minutes after the transfer finished).
- **Sampling of identity:** reverse DNS and sidecars give coarse source identity.
- **Gained:** works for apps with no webhook (SAB, NZBGet, Prowlarr), gives exact request latencies and status, and can detect failures (403, `status:false`).

## 8. eBPF spike: Beyla / OBI

| Check | Value |
|---|---|
| Kernel | `6.18.44-fc-v880` (Firecracker guest) |
| `/sys/kernel/btf/vmlinux` | present, 5,520,359 bytes; `CONFIG_DEBUG_INFO_BTF=y`, `CONFIG_BPF_SYSCALL=y`, `CONFIG_UPROBE_EVENTS=y`, tracefs mounted at `/sys/kernel/tracing` |
| `CONFIG_KPROBES` | **`# CONFIG_KPROBES is not set`** (also `CONFIG_FPROBE` unset); `/sys/kernel/tracing` has `uprobe_events` but no `kprobe_events` |
| Images tried | `otel/ebpf-instrument:main` (OBI, built 2026-11-27) and `grafana/beyla:latest`, run `--privileged --pid=host` |
| Did it run? | **No.** First attempt: `Unable to load eBPF watcher for process events ... instrumenting function "sys_bind": setting kprobe: ... neither debugfs nor tracefs are mounted` (the container didn't see the host tracefs). After bind-mounting `/sys/kernel/tracing`: `... open /sys/kernel/tracing/kprobe_events: no such file or directory`. Beyla gives the identical error (it embeds OBI). The probe is logged as `Required:true`, so no degraded mode |
| Response bodies / `nzo_ids` / request body / query | **Unverified**: no probe could attach, so no spans were produced. Nothing was measured |

Root cause: this guest kernel is built without kprobes, and OBI's process-watcher requires a kprobe on `sys_bind`. BTF is not the problem. Documented requirements: Linux >= 5.8 with BTF and the listed capabilities ([Beyla requirements](https://grafana.com/docs/beyla/latest/requirements-and-security/requirements/)); kprobe support is implied by the probe list in the logs, and is not called out in the docs I read. (Log lines are in `ebpf/run.sh` output.)

What the docs say, **unverified on this host**, all from `docs/design/research/07-network-capture.md`:
- Payload extraction via `ebpf.payload_extraction.http.enrichment` with a non-zero `ebpf.buffer_sizes.http` ([attributes config](https://opentelemetry.io/docs/zero-code/obi/configure/metrics-traces-attributes/), [header-enrichment blog](https://opentelemetry.io/ja/blog/2026/obi-http-header-enrichment/)). The documented example is request-scoped, so whether **response** bodies work is the open question, and `nzo_ids` and the series id are only in responses.
- Docs recommend `--pid=host --privileged` ([OBI Docker setup](https://opentelemetry.io/docs/zero-code/obi/setup/docker/)).

Practical consequence for D7: even where eBPF runs, it cannot be the baseline capture path (Unraid kernels reportedly lack BTF; this very VM lacks kprobes). The tap works anywhere Docker runs. To finish the eBPF spike, rerun `ebpf/run.sh` and then the fixture h requests (`loadgen` against the stub, with `OTEL_EBPF_OPEN_PORT` set) on a host with `CONFIG_KPROBES=y`, e.g. a normal Ubuntu or Debian VM.

## 9. Verdict

- **Pros:** zero deps, 7.5 MB static, +0.3 ms p50, sees bodies (so `nzo_ids`), works for apps with no webhooks, secret scrubbing with allow-list extraction and a taint check, portable (no BTF or kernel floor), three deployment shapes work.
- **Cons:** in the request path (not fail-open on tap death); HTTPS is opaque unless TLS is terminated; apps must be re-pointed; rules are fragile and Go-only; join depends on a queue poll the tap doesn't control; poll-diff state is not persisted; sidecar loses source identity.
- **Surprises:** (1) the eBPF block was not BTF but missing `CONFIG_KPROBES`; (2) SAB's nested indexer `apikey` lives inside the `name=` query value, so URL scrubbing must recurse; (3) in the sidecar shape the peer is always `localhost`; (4) the fixture h join needs the Sonarr queue poll, not the SAB `addfile` response alone.
- **Open questions for the owner:** Is HTTP-only capture acceptable (apps' proxy settings, or a TLS-terminating tap)? Is "evidence spans only" (option 4 in the research doc) enough, so no inference correctness is required for the trace skeleton? Who runs the transparent mode, given it needs `NET_ADMIN`? Can someone run `ebpf/run.sh` on a kprobe-enabled kernel to answer the response-body question?
- **Would you build on this?** With changes, as a **supplementary** source and not the primary one. The reverse/forward tap is real and cheap, and it is the only portable way to see SAB/NZBGet traffic. But the rules need a declarative form, the join needs persisted state, and webhooks should stay the primary signal for *arr semantics. eBPF is not demonstrated here and shouldn't be assumed.
