# 07 — Network capture as an event source

Status: research only. No decision is made here. The questions for the owner are at the end.

## 0. Why this matters

Today tracearr gets its signals from what each app chooses to emit. Webhooks, post-processing scripts and API polling are all opt-in, and each one is shaped by that app. A network observer turns this around: it sees the API calls the apps already make to each other, and tracearr infers business events from those calls. That is attractive for a generic "any app → correlated traces" product, because no app has to support webhooks. The cost is that you must parse and interpret traffic you do not own, much of it may be encrypted, and the raw material is security-sensitive.

Concrete inter-app traffic in the *arr stack (verified against source where noted):

| Hop | Wire shape | Auth location | Business meaning |
|---|---|---|---|
| Overseerr/Jellyseerr → Sonarr | `POST /api/v3/series` JSON (`tvdbId`, `qualityProfileId`, `seasons[]`, `addOptions.searchForMissingEpisodes`), or `PUT /api/v3/series` + `POST /api/v3/command` for existing series | `X-Api-Key` header | request approved → series added → search kicked off |
| Overseerr → Radarr | `POST /api/v3/movie` JSON (`tmdbId`, `addOptions.searchForMovie`) | `X-Api-Key` header | same, for a movie |
| Sonarr/Radarr → Prowlarr (Torznab/Newznab proxy) | `GET /{indexerId}/api?t=tvsearch&tvdbid=..&season=..&ep=..&apikey=..` → RSS/XML; then `GET /{indexerId}/download?...&apikey=..` → NZB/torrent | **API key in query string** | search, plus the candidate release list; the chosen release is fetched |
| Prowlarr → real indexers | HTTPS to the public internet | indexer keys | almost always TLS, so it is invisible without interception |
| Sonarr → SABnzbd | `POST /api?mode=addfile&cat=..&priority=..&apikey=..&output=json`, multipart `name=<release>.nzb`, body is the NZB; the response holds `nzo_ids` ([SabnzbdProxy.cs](https://raw.githubusercontent.com/Sonarr/Sonarr/develop/src/NzbDrone.Core/Download/Clients/Sabnzbd/SabnzbdProxy.cs)) | **API key in query string** (or `ma_username`/`ma_password`) | **grab of release X**, plus the download id |
| Sonarr → NZBGet | JSON-RPC `POST /jsonrpc` method `append(title, nzbData, category, priority, …, ["drone", <droneId>])` ([NzbgetProxy.cs](https://raw.githubusercontent.com/Sonarr/Sonarr/develop/src/NzbDrone.Core/Download/Clients/Nzbget/NzbgetProxy.cs)) | HTTP Basic | **grab**, carrying a Sonarr-generated correlation id (`drone` PP-parameter) |
| Sonarr → SAB/NZBGet (polling) | `mode=queue` / `mode=history` / `listgroups` / `history` roughly every minute | as above | download progress and completion, inferred by diffing state |
| Overseerr → Sonarr/Radarr (polling) | `GET /api/v3/series`, `/queue`, `/movie` sync jobs | `X-Api-Key` | availability flips |
| Sonarr → Plex/Jellyfin/Emby (optional Connect) | library refresh call | token | strong hint that an import completed |
| **Import itself** | local filesystem move/hardlink | — | **not on the network at all** |

The last row is the main structural limit. Several key lifecycle steps (import, rename, a "manual interaction required" decision) happen inside one process or on disk, and show up on the network only indirectly, if at all.

## 1. eBPF-based observers

### 1.1 OpenTelemetry eBPF Instrumentation (OBI, formerly Grafana Beyla)

Beyla was donated to OpenTelemetry and became OBI. OBI reached v1.0 and Beyla is now a Grafana distribution of it. Docs: <https://opentelemetry.io/docs/zero-code/obi/>.

- **What it captures.** It produces RED metrics and spans for HTTP/1.x, HTTP/2, gRPC, SQL, Redis, Kafka and others, with method, route, status, peer and duration ([Beyla requirements](https://grafana.com/docs/beyla/latest/requirements-and-security/requirements/)). It makes spans only at protocol boundaries, not for internal functions.
- **Headers and bodies.** Since v0.7 it can enrich HTTP headers, and later it added body fields, via `ebpf.payload_extraction.http.enrichment`. The policy has default-exclude for headers and bodies, ordered include/obfuscate rules, `url_path_patterns`, `methods`, and JSONPath obfuscation (`obfuscation_json_paths`) ([attributes config](https://opentelemetry.io/docs/zero-code/obi/configure/metrics-traces-attributes/), [blog](https://opentelemetry.io/ja/blog/2026/obi-http-header-enrichment/)). Payload capture needs a non-zero `ebpf.buffer_sizes.http`, which is capped per direction (reported max 262144 bytes as of v0.10; the docs example uses 8192). It is off by default.
  - The documented example scopes body capture to the **request**. Whether **response** bodies can be extracted is unverified. That matters because the SABnzbd `nzo_ids` and the Sonarr series id come back in responses. This is an open question.
  - Non-JSON bodies (Torznab XML, multipart NZB uploads, form-encoded query strings) are not the case the JSONPath tooling is designed for. Query strings are part of the URL, so they are captured regardless (and that includes `apikey=`).
- **TLS.** OBI attaches uprobes to TLS libraries (OpenSSL `SSL_read`/`SSL_write`) and to Go `crypto/tls`, so it sees plaintext ([OBI overview](https://opentelemetry.io/docs/zero-code/obi/)). Caveats:
  - **.NET (Sonarr, Radarr, Prowlarr, Lidarr, Readarr).** On Linux, `SslStream` goes through the native shim `libSystem.Security.Cryptography.Native.OpenSsl.so`, which loads the system `libssl` at runtime. In principle, OpenSSL uprobes therefore cover .NET TLS. This is unverified against OBI's .NET path, so it needs a spike. Inside the stack, most *arr↔*arr traffic is plain HTTP on the Docker network anyway.
  - **Statically linked binaries / stripped OpenSSL.** Symbols may be absent and offsets must be found by other means. Go binaries are handled specially. uretprobes are unsafe on Go, so OBI uses entry-offset probes ([groundcover](https://www.groundcover.com/guides/ebpf-auto-instrumentation-explained)).
  - **Java JSSE** exposes no native symbols, so it needs an agent fallback (not relevant here).
  - **Python (SABnzbd, Bazarr).** Python uses the system OpenSSL via `_ssl`, so it is uprobe-friendly.
  - **Node (Overseerr/Jellyseerr).** Node bundles OpenSSL statically. Pixie and OBI support it with special handling ([Pixie OpenSSL tracing](https://blog.px.dev/ebpf-openssl-tracing)).
- **Context propagation.** It can inject `traceparent` into outgoing plaintext HTTP/1 and HTTP/2 headers ("network level", any language), or at TCP level via TC. For Go it can write headers in-process with `bpf_probe_write_user`. It honours an incoming `traceparent` if present ([distributed traces](https://opentelemetry.io/docs/zero-code/obi/distributed-traces/)). Limits:
  - It **cannot inject into HTTPS headers**, except for Go.
  - TCP-option propagation is understood only by other OBI-instrumented peers, and L7 proxies break it.
  - It needs kernel ≥5.17 (`bpf_loop`), plus `CAP_NET_ADMIN` and `/sys/fs/cgroup` mounted.
  - Go-level writes are blocked under kernel lockdown (Secure Boot).
  - Off by default (`OTEL_EBPF_BPF_CONTEXT_PROPAGATION`).
  - Most importantly, this only links *HTTP request → HTTP request* within a synchronous call chain. It does **not** link "Overseerr POST /series" to "Sonarr's SAB addfile 40 seconds later from a background job". Async causality is exactly tracearr's problem, and eBPF propagation does not solve it (see §5).
- **Kernel and privileges.** Linux ≥5.8 with BTF (`/sys/kernel/btf/vmlinux`), or RHEL 8's 4.18 backport. Capabilities: `CAP_BPF`, `CAP_PERFMON`, `CAP_SYS_PTRACE`, `CAP_DAC_READ_SEARCH`, `CAP_CHECKPOINT_RESTORE`, `CAP_NET_RAW`. Add `CAP_NET_ADMIN` for TC propagation, and `CAP_SYS_RESOURCE` before 5.11. `perf_event_paranoid` ≤2 or `CAP_SYS_ADMIN` ([requirements](https://grafana.com/docs/beyla/latest/requirements-and-security/requirements/)). The Docker deployment is `--pid=host --privileged` (or the capability list) ([OBI docker](https://opentelemetry.io/docs/zero-code/obi/setup/docker/)). Since v0.14 most probes no longer need `SYS_ADMIN`.
- **ARM.** Pre-built linux/arm64 binaries are published ([standalone](https://opentelemetry.io/docs/zero-code/obi/setup/standalone/)). The arm64 container image manifest is unverified (`docker manifest inspect otel/ebpf-instrument:<tag>`).
- **Output.** OTLP spans and metrics. These can feed an OTel Collector, and that matters for the hybrid design in §6.

### 1.2 Pixie

Pixie captures full request/response bodies for supported protocols, traces OpenSSL/BoringSSL and Go TLS, and has a bounded chunk count per event ([LPC paper](https://lpc.events/event/11/contributions/945/attachments/896/1750/Paper%20%28PDF%29.pdf), [EKS workshop](https://eksworkshop.com/intermediate/241_pixie/using_pixie/http_data/)). It is **Kubernetes-only**, with heavy per-node memory use (multiple GB for its in-memory store), and data lives in Pixie's table store, queried with PxL. It is useful as a design reference for protocol parsers, and it is a poor fit for Unraid or Synology Docker homelabs.

### 1.3 Odigos

Odigos is a k8s operator, plus a newer VM agent, that orchestrates OTel SDK and eBPF auto-instrumentation for Go, Java, Python, .NET and Node ([README](https://raw.githubusercontent.com/odigos-io/odigos/main/README.md)). Its eBPF mainly targets compiled languages, and I found no documented generic body capture. Its value is managing instrumentation, not capturing business payloads, so it is out of scope unless we target k8s.

### 1.4 Cilium Hubble

Hubble gives L7 HTTP visibility (method, path, status, headers with allow/deny redaction) by routing flows through Cilium's Envoy when an L7 policy applies. The annotation-based visibility is deprecated ([Cilium L7 visibility](https://docs.cilium.io/en/latest/observability/visibility/)). It requires Cilium as the CNI, so it is effectively k8s-only, and it does not capture bodies. Routing through Envoy can alter or sanitize headers ([hubble#588](https://www.github.com/cilium/hubble/issues/588)). It is not viable for plain Docker.

### 1.5 Kepler

Kepler is an eBPF-based *energy/power* exporter. It captures nothing at L7 and is irrelevant as an event source. It is mentioned only because the brief named it.

### 1.6 eBPF in homelab environments

| Platform | Outlook | Notes |
|---|---|---|
| Generic Linux (Debian/Ubuntu ≥22.04, Fedora) on Docker/Podman | Good | BTF on by default. Needs `--privileged --pid=host` or a capability list. Rootless Podman will not work. |
| k3s/k8s | Good | DaemonSet, standard path for OBI/Pixie/Odigos. |
| **Unraid** | **Poor/uncertain** | Stock kernel reportedly lacks `CONFIG_DEBUG_INFO_BTF` (6.12.24+). There is an open community request ([Unraid forum](https://forums.unraid.net/topic/195897-kernel-enable-config_debug_info_btfy-for-full-ebpfbtf-support/)). Without BTF, CO-RE tools fail unless they ship external BTF (BTFHub-style). |
| **Synology DSM 7.x** | **Likely not possible** | Many models run 4.4.x or 5.10 vendor kernels without BTF. Not verified per model. |
| Docker Desktop (macOS/Windows) | Partial | Runs inside the LinuxKit VM. Possible in principle but brittle, and not a target. |
| Raspberry Pi / ARM SBCs | Mixed | Raspberry Pi OS kernels historically lacked the needed configs ([archlinuxarm thread](https://archlinuxarm.org/forum/viewtopic.php?p=72331)). Recent 64-bit images are better, but it varies. |
| Secure Boot / lockdown | Partial | Blocks `bpf_probe_write_user`, so Go header injection is lost. Read-only probes still work. |

## 2. Proxy-based approaches

All proxy approaches have the same property: they see plaintext (they terminate the connection) and need no kernel features. The cost is that they sit in the data path, so a proxy failure breaks the stack.

### 2.1 Forward proxy (app-configured or `HTTP_PROXY`)

- **Sonarr/Radarr/Prowlarr** have a first-class proxy setting (HTTP/SOCKS4/SOCKS5, bypass list, "Bypass Proxy for Local Addresses", default **on**) ([Sonarr source `HttpProxySettingsProvider`/`ManagedWebProxyFactory`](https://github.com/Sonarr/Sonarr/tree/develop/src/NzbDrone.Core/Http), [Buildarr docs](https://buildarr.github.io/plugins/sonarr/configuration/general)). Caveats:
  - The default bypass means **inter-container calls skip the proxy** unless the user turns it off. Community reports say the bypass logic is inconsistent for download clients ([Sonarr forum](https://forums.sonarr.tv/t/proxy-for-indexer-but-not-for-download-client/32074)).
  - Users normally configure this proxy for VPN/indexer egress, so tracearr would conflict with that, or would have to chain to the user's upstream proxy.
  - Whether Sonarr's own `HttpClient` honours the `HTTP_PROXY` env var when the UI proxy is unset is unverified. .NET's `HttpClient.DefaultProxy` does read it ([MS docs](https://learn.microsoft.com/en-us/dotnet/api/system.net.http.httpclient.defaultproxy)), but Sonarr builds its own handler.
- **SABnzbd (Python)** has its own proxy settings. Whether `requests`/`urllib` honour env vars depends on the call site.
- **Overseerr/Jellyseerr (Node, axios)**: axios honours `http_proxy`/`https_proxy`. Jellyseerr also has proxy settings. Native `fetch` ignores env proxies unless `NODE_USE_ENV_PROXY` is set (Node ≥24).
- For HTTPS through a forward proxy, the proxy sees only `CONNECT host:443` unless it MITMs. MITM requires the proxy CA to be trusted inside each container (.NET reads the system store, Node needs `NODE_EXTRA_CA_CERTS`, Python `requests` needs `REQUESTS_CA_BUNDLE`/certifi).

### 2.2 Reverse proxy in front of each app ("API-sidecar")

Change each *client's* configured URL (for example Sonarr's SAB host becomes `tracearr-sab:8080`, which forwards to `sabnzbd:8080`). That is explicit and reliable, with no kernel or privilege needs, and it works on Unraid, Synology, Pi and Docker Desktop. The costs:
- One listener per upstream app, and the user must reconfigure every integration URL.
- tracearr becomes a single point of failure for the stack, so it needs fail-open/bypass guidance.
- It must handle multipart, gzip and chunked encoding faithfully.
- It is the best fit for tracearr's existing Go/HTTP skills (`httputil.ReverseProxy` with a `ModifyResponse` tap).

### 2.3 Existing reverse proxies (Traefik, Caddy, nginx, NPM, SWAG)

- These usually front only **user→app** UI traffic. App-to-app calls typically use container DNS names and bypass them, so they see the wrong traffic.
- Traefik access logs include method, path, status, duration and optionally selected headers, but no bodies ([Traefik access logs](https://doc.traefik.io/traefik/observability/access-logs/)). Traefik can emit OTel spans and propagate `traceparent` ([Traefik tracing](https://doc.traefik.io/traefik/observability/tracing/opentelemetry/)).
- Caddy's `log` directive is similar (no bodies). Body capture needs a custom module (Caddy, which is Go and fairly easy) or a plugin (Traefik Yaegi plugins, which are slower and limited).
- Verdict: useful as a cheap span source for the UI/request entry point (Overseerr request submission), weak for internal hops.

### 2.4 Envoy / service-mesh taps

The Envoy HTTP tap filter can stream full request/response bodies and headers to a sink, with match conditions ([Envoy tap](https://www.envoyproxy.io/docs/envoy/latest/configuration/http/http_filters/tap_filter)). Istio, Linkerd and Kuma give you sidecar Envoys (k8s) and `traceparent`/B3 header propagation *between proxies*. That still needs the app to forward headers, and the *arr apps do not (see §4). Envoy is powerful but heavyweight for a homelab, and a mesh is k8s-centric.

### 2.5 mitmproxy-style

mitmproxy supports regular, transparent, reverse, upstream, SOCKS and WireGuard modes, with Python addons over full flows ([modes](https://docs.mitmproxy.org/stable/concepts-modes/)). It is excellent for **prototyping matching rules** (record real flows, write an addon that emits business events) and for building a fixture corpus. It is too slow and fragile as an always-on production component, and its "WireGuard mode" is an interesting zero-reconfig capture option for a single container. Go equivalents: `elazarl/goproxy`, `google/martian`.

### 2.6 Network-namespace sidecar (`network_mode: service:sonarr`)

A sidecar sharing an app's netns sees that app's `eth0` and `lo`. Two ways to use it:
- **Passive.** Packet capture with `CAP_NET_RAW` scoped to one container, no host privileges. It works on Unraid and Synology too.
- **Active, transparent.** `CAP_NET_ADMIN` + `iptables -t nat -A OUTPUT -p tcp --dport 8080 -j REDIRECT` to a local proxy port, owner-match excluded (the Istio-init pattern).

Caveats:
- Compose sidecars tie lifecycles together: if the app is recreated, the sidecar must be recreated too.
- Unraid's template UI handles `--network=container:x` but it is clunky.
- On iptables-nft vs legacy hosts the rules can misbehave.
- One sidecar per observed app.

## 3. Packet capture on the Docker bridge (gopacket)

- **Mechanics.** Run with `network_mode: host` + `CAP_NET_RAW` (+ `CAP_NET_ADMIN` for promisc). Capture on `docker0` or the `br-<id>` of the user-defined network with a BPF filter on the app ports. Reassemble TCP with [`gopacket/tcpassembly`](https://pkg.go.dev/github.com/google/gopacket/tcpassembly) / `reassembly`, and parse HTTP/1.1 with `http.ReadRequest`/`ReadResponse` (see the [httpassembly example](https://github.com/google/gopacket/tree/master/examples/httpassembly)). Map IPs to containers via the Docker API (`/var/run/docker.sock`, which is itself high-privilege).
- **Plaintext only.** HTTPS is opaque. Most *arr inter-container traffic is plain HTTP on internal networks, but some users enable SSL on SAB/NZBGet or front apps with TLS.
- **Topology gaps.**
  - Containers on the same `macvlan`/`ipvlan` network (common on Unraid `br0` custom networks and Synology) talk through the macvlan driver and **never cross a host bridge you can sniff**.
  - Host-network containers use `lo` (capture there instead).
  - Calls via the host's LAN IP may hairpin through the NAT or userland proxy.
  - Containers on different hosts need capture on each host.
- **Parsing burdens.** You must handle out-of-order and lost segments under load, keep-alive, pipelining, chunked transfer-encoding, gzip/br decompression, multipart (NZB upload), HTTP/2 h2c (rare here), and dropped packets during bursts. Truncated captures mean partial bodies.
- **Performance.** Polling generates continuous small traffic (queue and history every ~60 s per client). That is cheap. NZB uploads are KB to low MB. The real volume is the **download traffic** itself (SAB↔Usenet over TLS, port 563), which must be filtered out in-kernel with a BPF filter, never in userspace.
- **Privileges/compat.** Less demanding than eBPF (no BTF and no kernel version floor), so it works on Unraid, Synology and ARM. It still needs host networking + `NET_RAW`.

## 4. W3C `traceparent` in the stack today

- **Sonarr/Radarr/Prowlarr.** A GitHub code search across `Sonarr/Sonarr`, `Radarr/Radarr` and `Prowlarr/Prowlarr` for `OpenTelemetry` and `traceparent` returned **no hits** (checked 2026-11). They neither emit nor forward trace context. The shared `NzbDrone.Common.Http.HttpClient` has an `IHttpRequestInterceptor` pipeline, so a contributed interceptor is technically feasible, but that would be an upstream change.
- **SABnzbd/NZBGet/Overseerr.** No known trace-context support. This was not exhaustively verified; it is an open question.
- **Can a proxy inject context?** Yes, it can add `traceparent` to outbound requests. But nothing downstream reads it. And even if Sonarr read it on `POST /series`, the later SAB `addfile` comes from a background command and scheduler thread, so the context would have to be carried through Sonarr's command queue. Proxy or eBPF injection gives you **synchronous hop linkage only**. For async workflows, causality must still be reconstructed from **business keys**: tvdbId/tmdbId → Sonarr series/episode ids → release title → download id (`nzo_id` or NZBGet `drone` id) → history. That is exactly what tracearr's correlator already does with webhook payloads.
- **A useful carrier.** NZBGet's `drone` PP-parameter and SAB's returned `nzo_id` are durable app-generated correlation ids, and they appear on the wire. A proxy *could* also stamp its own id into a free-form field (an SAB `nzbname`, an NZBGet PP-param), but rewriting payloads is invasive and risky.

## 5. Deriving business events from API calls

### 5.1 Rule shape

A generic engine would need declarative rules over (src service, dst service, method, path template, query/body/response predicates), each rule producing (event type, correlation keys, attributes):

```yaml
- name: sonarr.grab.sabnzbd
  match: { from: sonarr, to: sabnzbd, method: POST, path: /api, query: { mode: addfile } }
  extract:
    release_title: multipart.name | strip_suffix(".nzb")
    category: query.cat
    download_id: response.json.nzo_ids[0]
  emit: { event: download.grabbed, keys: [download_id, release_title] }
- name: sonarr.grab.nzbget
  match: { from: sonarr, to: nzbget, method: POST, path: /jsonrpc, json: { method: append } }
  extract: { release_title: json.params[0], drone_id: json.params[9][1], nzbget_id: response.json.result }
- name: overseerr.add.series
  match: { from: overseerr, to: sonarr, method: POST, path: /api/v3/series }
  extract: { tvdb_id: request.json.tvdbId, sonarr_series_id: response.json.id, search: request.json.addOptions.searchForMissingEpisodes }
- name: sab.completed (state diff)
  match: { from: "*", to: sabnzbd, query: { mode: history } }
  diff_on: response.json.history.slots[*] keyed by nzo_id, field status
```

The "from" field needs process or container identity, which eBPF and netns sidecars provide and a plain bridge capture gets only via IP→container lookup.

### 5.2 Fragility compared with webhooks

| Aspect | Webhooks | Network inference |
|---|---|---|
| Contract | Documented, versioned-ish payloads meant for consumers | Internal client↔server API usage. It changes when Sonarr refactors a download-client proxy or SAB changes `mode` semantics. It differs per app version (the NzbgetProxy already has v12/v13/v16 branches). |
| Semantics | "Grab" is stated explicitly, with series, episodes, release and download id | "Grab" is *inferred* from addfile. Episode mapping is missing from the wire (Sonarr knows it internally; it may be reconstructible from the Torznab query `season`/`ep`, but that is lossy). |
| Polling noise | None | Most traffic is periodic polling. Events need **stateful diffing** with dedupe, and restarts lose diff state. |
| Coverage | Only what the app chose to emit | Anything that crosses the wire, including apps with **no webhooks** (SAB/NZBGet natively, Bazarr, Tdarr, qBittorrent…). |
| Invisible steps | — | Import, rename and file ops are local. "Manual interaction required" is a UI state. Both need polling or a webhook. |
| Failure mode | A missing webhook config is obvious | Silent mis-parse after an upgrade means **wrong traces**, which is worse than missing ones. Needs contract tests per app version. |
| Per-app effort | Write a receiver | Write and maintain rules for *each pair* of apps (N×M), plus parsers for XML, multipart and JSON-RPC. |

## 6. Hybrid options (network + webhook)

1. **Webhooks primary, network as gap-filler.** Keep the current receivers, and add an optional capture source that emits only the events webhooks lack: SAB/NZBGet queue→complete transitions in place of the post-processing script, Prowlarr search timings, Overseerr→Sonarr add latency. Join on download id / tvdbId. This has the lowest risk.
2. **OBI as capture, tracearr as an OTel Collector connector/processor.** OBI (or Beyla) emits low-level HTTP spans with selected request (and hopefully response) body attributes. A tracearr connector rewrites and correlates them into business spans and re-parents them under the media workflow trace. tracearr then needs no packet code, but it inherits OBI's kernel/BTF limits (so no Unraid or Synology) and its body-capture limits.
3. **Reverse-proxy sidecar for chosen hops plus webhooks.** For example, proxy only Sonarr→SAB/NZBGet and Overseerr→Sonarr. It is explicit, portable, works everywhere, and the user opts in per hop.
4. **Network-observed spans as child "evidence" spans.** Business spans stay webhook-driven, and raw HTTP spans (eBPF or proxy) are attached as children or links for latency and debugging. No inference correctness is required for the trace skeleton.
5. **Pure network (no webhooks)** for apps that have none. This is the most generic option and also the most fragile.

## 7. Privacy, security and performance

- **Secrets on the wire.**
  - SAB `apikey` and Prowlarr/Torznab `apikey` travel in **URL query strings**. NZBGet uses Basic auth, and the *arr apps use `X-Api-Key`.
  - NZB bodies can embed archive passwords (`<meta type="password">`).
  - Overseerr bodies carry user ids and emails.
  - Any capture path must scrub at the source: query-param denylist, header redaction, JSONPath obfuscation (OBI supports these), and never export raw URLs as span names or attributes. Span *names* must use templated routes.
- **Privilege blast radius.**
  - eBPF with `--privileged --pid=host` can read memory from every process on the host.
  - Bridge capture with host networking sees all container traffic.
  - The Docker socket gives root.
  - That is a big ask for a "trace my downloads" tool, and many homelab users run third-party templates without scrutiny. A reverse-proxy sidecar or webhooks need **no** extra privilege.
- **Data in the path.** Proxies add latency and a failure point, and in a MITM setup they hold private CAs, which is an extra key to protect.
- **Legal/ethical.** Capturing indexer traffic (HTTPS to third parties) via MITM means intercepting credentials for external services. This should be explicitly out of scope.
- **Performance.**
  - eBPF HTTP tracing overhead is usually low single-digit percent CPU. Payload capture raises per-event copy cost and ring-buffer pressure.
  - pcap must filter out bulk Usenet and torrent traffic in-kernel.
  - Proxy overhead is negligible at *arr request rates (requests per minute, not per second).

## 8. Feasibility summary

**Possible**
- Observing plaintext HTTP between *arr containers via a reverse-proxy sidecar, a netns-sharing sidecar with pcap, or host bridge pcap (generic Linux, Unraid, Synology, ARM).
- Inferring "grab" (Sonarr/Radarr → SAB addfile / NZBGet append), "added + search requested" (Overseerr → POST /series or /movie), and "download completed" (history polling diff).
- Extracting durable correlation keys from the wire: `nzo_id`, NZBGet `drone` id, tvdbId/tmdbId, Sonarr series id, release title.
- eBPF HTTP RED spans via OBI/Beyla on modern BTF kernels (Debian/Ubuntu/Fedora, k8s), exported as OTLP.
- Proxy-injected `traceparent` for synchronous hops.

**Possible with caveats**
- **Body capture with OBI.** Request bodies work, response bodies are unverified, buffer-capped, and the tooling is JSON-centric. Multipart and XML handling is unclear.
- **TLS plaintext for .NET *arr apps** via OpenSSL uprobes. This is plausible because .NET loads system `libssl`, but unverified.
- **Forward proxy via app settings.** Requires disabling "bypass local addresses", may conflict with the user's VPN/indexer proxy, and `HTTP_PROXY` env behaviour varies per app.
- **Unraid eBPF.** Needs a BTF-enabled kernel or external BTF.
- **Bridge pcap with macvlan/ipvlan or multi-host setups.** Traffic is not visible on a host bridge.
- **Collector-connector design on top of OBI.** Requires OBI's span attributes to carry enough payload.
- **Network-level eBPF context propagation.** Needs kernel ≥5.17 and `CAP_NET_ADMIN`, and has no async linkage.

**Not possible (or not realistic)**
- Observing **import/rename/file operations** or "manual interaction required" from the network.
- **Async causal linkage purely from trace-context propagation.** The apps do not carry context through their job queues, so business-key correlation is still required.
- Seeing **HTTPS** with pcap without keys.
- Seeing indexer traffic (Prowlarr → internet) without MITM (and out of scope ethically).
- Pixie/Hubble/Odigos on plain Docker, Unraid or Synology (they are k8s/CNI-bound).
- eBPF on most Synology DSM kernels, or with rootless Podman.
- Kepler as an L7 source.

## 9. Open questions for the owner

1. **Target platforms.** Is Unraid/Synology support mandatory? If so, eBPF can be at most an optional source, and proxy or pcap must be the portable path.
2. **Privilege budget.** Is asking users for `--privileged --pid=host`, host networking or the Docker socket acceptable for this product, or must tracearr stay unprivileged?
3. **In the data path or not.** Is a reverse proxy (tracearr in the request path, so a failure can break the stack) acceptable, or must capture be strictly passive?
4. **Webhooks primary or network primary.** Which is authoritative when they disagree?
5. **Generic rule engine.** Should network inference be a declarative rule engine (YAML, community-contributed per app pair) or hard-coded Go per integration like today's receivers?
6. **Fit with OTel.** Build on OBI as the capture layer, with tracearr as a Collector connector, or own capture end to end?
7. **Secrets policy.** Is a default-deny scrubber with explicit allowlists acceptable, and should raw payloads ever leave the process (for debugging or fixture capture)?
8. **Version-drift tolerance.** How many app versions should rules support, and should tracearr detect unknown shapes and emit "unparsed" evidence spans rather than guess?
9. **Spike-worthy unknowns.**
   - (a) Can OBI extract **response** bodies, and multipart/XML ones?
   - (b) Does OBI's OpenSSL probe catch .NET `SslStream` in the linuxserver.io/hotio images?
   - (c) Does Sonarr honour `HTTP_PROXY` env when the UI proxy is unset?
   - (d) Is there an arm64 `otel/ebpf-instrument` image?
   - (e) Does stock Unraid 7.x have BTF?
10. **Upstream contribution.** Would the owner consider contributing an OTel/`traceparent` `IHttpRequestInterceptor` to Sonarr/Radarr? That is a different strategy from passive capture, and possibly cheaper long-term.
