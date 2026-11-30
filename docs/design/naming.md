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

---

# Round 2

Round 1's shortlist (hookspan, longspan, threadline, orrery, hooktrace) was rejected by the owner. These 20 candidates are all new. Same method and caveats as above. Additionally, Docker Hub `library/<name>` returned 404 for every candidate (no official image of that name); that says nothing about user namespaces. "No response" on a domain means the sandbox could not connect, so it is probably unregistered but unconfirmed. Two web searches (one for the compounds, one for the metaphor words) found no observability product under any of these names.

## Style 1: coined/invented words

| Name | Meaning | Conflicts found | Verdict |
|---|---|---|---|
| `orvyn` | Invented, two syllables | [halsten-dev/orvyn](https://github.com/halsten-dev/orvyn) (Go, BubbleTea component toolkit, 3 stars), OrvynAI (21 stars). npm taken, PyPI free. orvyn.com live; .dev/.io no response | Acceptable, but a Go namesake exists |
| `kuvia` | Invented | kuvia/drive_rss (15 stars), jpallari/kuvia. npm taken, PyPI free. kuvia.dev and .com live, .io redirects | Poor, domains gone ("kuvia" is also Finnish for "pictures") |
| `tessaro` | Invented, from tessera (tile) | Only tiny repos (tessaro-os, a Rust kiosk OS, 1 star; surname repos). npm and PyPI free. tessaro.com live; .dev returns 525 (host exists), .io no response | Good, but .dev is held and it is a surname |
| `brivo` | Invented | Brivo is an established access-control company (brivo.com, with SDK repos). npm and PyPI free; .dev/.io/.com all live | Avoid, existing trademark |
| `nuvex` | Invented | nuvexport, nuvex-ui (small). npm taken, PyPI free. nuvex.io and .com live | Poor |
| `vyrne` | Invented, from "wyrd"/"vyrn" | Only 0-1 star lookalikes (vyrnexa, vyrnex). npm and PyPI free. .dev/.io no response; vyrne.com live | Good, cleanest coined name |
| `spoolr` | Spool (thread) + -r | Small unrelated repos (spoolr, a Raspberry Pi vending framework, 1 star). npm and PyPI free. spoolr.dev live, .io returns 503; .com no response | Acceptable, but "spooler" misreads |

## Style 2: real-word metaphors

| Name | Metaphor | Conflicts found | Verdict |
|---|---|---|---|
| `astrolabe` | Astronomy/navigation instrument for locating position in time | [dcf21/astrolabe](https://github.com/dcf21/astrolabe) (73 stars), stuplum/astrolabe, ML repo (157 stars). npm and PyPI taken. .dev/.io no response; .com live | Acceptable, long to type |
| `tideline` | Nautical: the line events leave behind as the tide moves | [tidepool-org/tideline](https://github.com/tidepool-org/tideline) (41 stars, data viz), Qua-Drant/Tideline, an AI-memory repo (42 stars). npm and PyPI taken. .dev/.io no response; .com live | Acceptable |
| `bobbin` | Weaving: spool holding the thread | [bobbin-rs/bobbin-cli](https://github.com/bobbin-rs/bobbin-cli) (115 stars), radiatoryang/bobbin (194 stars). npm and PyPI taken. .dev/.io/.com no response | Poor, taken on registries and dev-tool namesakes |
| `sleuth` | Detective | Crowded: sleuthkit (3.2k stars, forensics), tpope/vim-sleuth (2k stars), and Spring Cloud Sleuth, a distributed-tracing library, which is a direct clash in this space. npm and PyPI taken | Avoid |
| `ostinato` | Music: a phrase repeated persistently across a piece | [pstavirs/ostinato](https://github.com/pstavirs/ostinato) (773 stars, packet/traffic generator; a network tool, so adjacent). Others tiny. npm and PyPI free. .dev/.io no response; .com live | Good, but the packet generator is a notable namesake |
| `wayfinder` | Cartography/navigation | [laravel/wayfinder](https://github.com/laravel/wayfinder) (1.9k stars), others. npm and PyPI taken. wayfinder.io and .com live | Avoid |
| `cadence` | Music: rhythm of events | [cadence-workflow/cadence](https://github.com/cadence-workflow/cadence) (9.6k stars, Uber's workflow engine, same space), onflow/cadence. npm taken | Avoid, direct workflow-engine clash |

## Style 3: short compound/descriptive

| Name | Meaning | Conflicts found | Verdict |
|---|---|---|---|
| `causeway` | A raised road of causal links across a gap | [apache/causeway](https://github.com/apache/causeway) (910 stars, Java framework). npm and PyPI taken. causeway.com live; .dev/.io no response | Poor, Apache project namesake |
| `spanloom` | A loom that weaves spans | Zero GitHub results. npm and PyPI free. .dev/.io/.com all no response | Good, cleanest overall |
| `tracewright` | One who builds traces | [TenKeyLabs/tracewright](https://github.com/TenKeyLabs/tracewright) (Playwright test agent, 32 stars), smigolsmigol/tracewright. PyPI taken. .io and .com live | Poor, tracing-adjacent namesakes |
| `hookloom` | Weaves hooks into traces | Mearman/hookloom (Claude Code/Codex hook registry, 0 stars). npm and PyPI free. All three domains no response | Acceptable, "hook" also collides with Claude Code hooks vocabulary |
| `stitchspan` | Stitches events into spans | One repo, a knitting planner (0 stars). npm and PyPI free. All three domains no response | Good |
| `eventspan` | Event to span | Only tiny unrelated repos ("eventsPanel"). npm and PyPI free. .com live; .dev/.io no response | Acceptable, generic and easily misread as "events panel" |

## Round 2 shortlist (2 per style)

Coined:
1. **vyrne**: no notable namesakes (0-1 star lookalikes), npm and PyPI free, .dev/.io unresolved; only .com is in use. Short, five letters, pronounceable ("vurn"), and says nothing about *arr or webhooks.
2. **tessaro**: npm and PyPI free and only tiny GitHub namesakes. Reads as a nod to tessera (many pieces forming a picture). Weakness: tessaro.dev returns 525 so it is held, and it is also a surname.

Metaphor:
3. **ostinato**: a persistently repeated phrase maps neatly to long-running recurring workflows; npm and PyPI free, .dev/.io unresolved. Key conflict: pstavirs/ostinato (773 stars) is a network packet generator, adjacent to the proxy-tap use case.
4. **tideline**: nautical, with the trace as the line left as the tide of events moves. Only small namesakes, and .dev/.io unresolved. Key conflict: npm and PyPI are both taken, and tidepool-org/tideline (41 stars) is a data-viz library.

Compound:
5. **spanloom**: weaves spans from events. Zero collisions on every check: no GitHub results, npm and PyPI free, all three domains unresolved. 
6. **stitchspan**: explicit about correlation (stitching) and spans. Only a 0-star knitting planner as a namesake; npm and PyPI free; all domains unresolved. Weakness: longer and a bit literal.

Before choosing, register the domain and GitHub org and run `docker pull <name>`, then do a trademark search; none of these has had a positive availability check.
