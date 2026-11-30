# Naming: replacing "tracearr"

Date checked: 2026-11-30. Goal: short, pronounceable, lowercase-binary-safe name for a generic engine that turns webhooks, polled APIs and proxied HTTP events into correlated, causal OTel traces of long-running workflows. "tracearr" is taken and *arr-specific.

## Method and limits

- GitHub: `gh api search/repositories` (name match, by stars). Direct `users/<name>` lookups are blocked in this sandbox, so org/user squatting was not checked.
- npm (`registry.npmjs.org`) and PyPI (`pypi.org/pypi/<n>/json`): HTTP 200 = name taken, 404 = free.
- Domains: HTTP GET to `<name>.dev/.io/.com`. 200 or 403 = site live. "no response" = no connection from the sandbox; probably unregistered or parked, but not confirmed. Verify with a registrar before committing.
- Docker Hub and pkg.go.dev: the Docker namespace API returned 405 and the pkg.go.dev search always returns 200, so neither check is conclusive. Check manually (`docker pull <name>`, `pkg.go.dev/github.com/<owner>/<name>`). Go module paths include the owner, so collisions there matter less.
- Web search found no observability product under any candidate name, except where noted. Not a trademark search; run USPTO/EUIPO class 9/42 before adopting.
- Avoided on purpose: names clashing with Grafana (tempo, loki, mimir, beyla, alloy, faro, pyroscope), OTel (weaver, collector, otelcol), Honeycomb, Datadog, Jaeger, Zipkin, SigNoz, Uptrace, Dash0 product names.

## Candidates

| Name | Theme | Meaning | Conflicts found | Verdict |
|---|---|---|---|---|
| `longspan` | Tracing/OTel | A span that lasts hours to days, the core problem here | Only unrelated GitHub repos (CRISPR tool, a card game, 0-1 stars). npm and PyPI free. longspan.com live; .dev/.io no response. Obvious "span" overlap with OTel vocabulary, but no product named that | Good |
| `hookspan` | Events/webhooks | Webhook in, span out | Zero GitHub repo matches. npm and PyPI free. hookspan.com live; .dev/.io no response | Good, cleanest. Slightly webhook-biased though polling and proxy are in scope |
| `hooktrace` | Events/webhooks | Webhook plus trace | Direct conflict: [hooktracehq/hooktrace](https://github.com/hooktracehq/hooktrace) ("programmable webhook infrastructure") and [hooktrace-io/hooktrace](https://github.com/hooktrace-io/hooktrace) ("observability layer for webhooks"). hooktrace.com live. npm and PyPI free | Avoid, same product space |
| `spanr` | Tracing/OTel | "span" with an -r tool suffix | [Diggsey/spanr](https://github.com/Diggsey/spanr) (Rust span visualiser, 38 stars). spanr.dev and spanr.com live. npm and PyPI free | Poor, domains gone and looks like a typo of "spanner" |
| `tracery` | Tracery/OTel | Delicate stone lattice; trace + -ery | [galaxykate/tracery](https://github.com/galaxykate/tracery) (2.2k stars, well-known story-grammar library). npm and PyPI taken. tracery.dev/.io/.com all live | Avoid |
| `weft` | Correlation | Threads running across the warp, stitching events together | Crowded: [WeaveMindAI/weft](https://github.com/WeaveMindAI/weft) (2k stars, AI orchestration language), jonesphillip/weft, [stevekinney/weft](https://github.com/stevekinney/weft) (workflow engine with its own observability module), trace-weft (Rust agent-tracing toolkit, [docs.rs](https://docs.rs/crate/trace-weft/0.3.4)). npm and PyPI taken. weft.io live | Avoid, too many workflow/trace namesakes |
| `skein` | Correlation | A loosely wound bundle of threads | [jcrist/skein](https://github.com/jcrist/skein) (YARN deployment tool, 144 stars), the Skein hash function. npm and PyPI taken. skein.dev and skein.io live | Poor |
| `plait` | Correlation | To braid strands together | [worktile/plait](https://github.com/worktile/plait) (whiteboard framework, 700 stars), plait-board/drawnix (15k stars), plaitpy. npm and PyPI taken. plait.dev/.io/.com all live | Avoid |
| `threadline` | Correlation | The single line of causality through scattered events | Only small repos: Threadlines/threadlines (AI coding tool, 52 stars), a few 0-19 star repos. npm taken, PyPI free. .dev/.io/.com no response. Plain-English word, so some SEO noise | Good |
| `seam` | Correlation | Where separate pieces are joined | Very crowded name search (12k results). npm and PyPI taken. seam.io live, seam.com live | Avoid, too generic to find or own |
| `orrery` | Abstract | A mechanical model of moving bodies over time | Several repos, none observability: [arvelvale/orrery](https://github.com/arvelvale/orrery) (Rust, AI coding-agent cockpit, 46 stars), rath/orrery, tjyank/orrery-tui. npm and PyPI taken. orrery.dev/.io no response; orrery.com live | Acceptable, but npm/PyPI taken and a "dashboard of agents" namesake exists |
| `tarn` | Abstract | A small mountain lake; short and calm | Vincit/tarn.js (resource pool, 521 stars, known in Node). npm and PyPI taken. tarn.dev/.io no response | Poor, clashes in the Node ecosystem |
| `velm` | Abstract | Coined word, no meaning | Small repos only (velma, VELM paper code). npm and PyPI taken. velm.dev and velm.com live | Poor, domains and registries gone |
| `lodestar` | Abstract | A guiding star | [ChainSafe/lodestar](https://github.com/ChainSafe/lodestar) (Ethereum consensus client), chipfighter/lodestar. npm and PyPI taken. lodestar.dev/.com live | Avoid |
| `nexil` | Abstract | Coined from "nexus" | Only tiny, unrelated repos. PyPI taken, npm free. nexil.dev, .io and .com all live | Poor, domains gone |

## Shortlist

1. **hookspan**: no collisions anywhere checked (zero GitHub matches, npm/PyPI free, .dev/.io unresolved). Reads as "webhook becomes a span", which is the product's headline. Weakness: leans on webhooks when polling and proxy capture are also in scope.
2. **longspan**: describes the differentiator (spans lasting hours to days), pairs with D5's long-lived span strategies, and has no real collisions (npm/PyPI free, .dev/.io unresolved). Weakness: .com is in use by someone else.
3. **threadline**: evokes the correlated causal thread through a workflow, which suits the correlation model (D4). Only small namesakes, PyPI free, domains unresolved. Weakness: npm taken and a plain English word, so search results are noisy.
4. **orrery**: abstract and brandable, and the metaphor fits (a model of many parts moving over time). Pronounceable and CLI-friendly. Weakness: npm and PyPI taken, and an unrelated AI-agent tool uses it; only worth it if the owner values a brand over a descriptive name.
5. **hooktrace**: kept only as a fallback if the owner insists on "trace" in the name. It has two direct webhook-observability namesakes, so it is the weakest of the five. If the owner dislikes it, the next-best by clearance is `nexil` (coined, but domains are taken).

Note: no candidate cleared Docker Hub, pkg.go.dev or .dev/.io by a positive check. Before choosing, verify the top pick by registering the domain, the GitHub org, and `docker pull <name>`.
