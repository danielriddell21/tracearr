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

---

# Round 3

Owner feedback: vyrne and tessaro are contenders, and a `.dev` primary domain is acceptable. This round (1) deep-checks those two and (2) proposes 16 new soft, pronounceable coined words (5-8 letters).

## Extra methods

- `.dev` status: queried the Google Registry RDAP service (`pubapi.registry.google/rdap/domain/<name>.dev`). HTTP 404 means not registered; 200 means registered (and gives registrar and dates). This is much stronger evidence than the HTTP checks in earlier rounds, though a registered-but-held name is still possible only if the registry shows it, and RDAP says 200 for those too. `.io` was checked the same way via Identity Digital RDAP (less reliable).
- GitHub: `gh api search/users` (exact-login match) and `search/repositories`. Direct profile pages and `users/<name>` are blocked here; a user/org found in search could have zero public repos.
- Docker Hub: `hub.docker.com/v2/users/<name>/` and `/orgs/<name>/`. A 200 on either (308 on the other) means the namespace exists; 404 on both means free.
- npm, PyPI and crates.io existence by registry API (404 = free).
- Web search for companies and trademarks is shallow (Justia and general search); it is not a legal clearance search.

## Deep check: vyrne and tessaro

| Check | vyrne | tessaro |
|---|---|---|
| `.dev` | **Not registered** (RDAP 404), no DNS, no HTTP response | **Registered 2026-10-24** via Porkbun, expires 2031, behind Cloudflare, serving HTTP 525 (origin not working). Recent 5-year registration; either someone building something or a speculator. Not available |
| `.io` | Not registered (RDAP 404) | Registered |
| `.com` | Registered; redirects to a `/lander` parking page (domain-for-sale style) | Registered and serving a real site (Google Analytics present) |
| GitHub | An Organization named `vyrne` already exists (found by login search; no public repos visible to search, so it is probably empty/squatted). Other repos are lookalikes: Vyrnexa (AI assistant, 1 star), vyrnex, vyrnexis user | A user `tessaro` exists, plus tessaroto. Repos are surname-based (PedroTessaro profile, AspNetCoreStore, 1-2 stars) and [alhafoudh/tessaro-os](https://github.com/alhafoudh/tessaro-os) (Rust kiosk OS, 1 star) |
| Docker Hub | Free (user and org 404) | Namespace taken (a user `tessaro` exists) |
| npm / PyPI / crates.io | All free | All free |
| Companies/trademarks | Web search found no company or product called exactly "Vyrne". Near misses only: VARYN (Varyn Inc, online games), VYVYRSE (game software), WYRN (itch.io RPG), Myrne (RPG developer). Games-sector marks, no observability overlap seen | No company found by exact name in this search; nearest marks are TESORA (Tesora, Inc., database software, a different spelling, but software class and similar sound), TESSELLA, TESSERON. Tessaro is an Italian (Veneto) surname with real people and small businesses |
| Pronunciation/meaning | "VURN" or "VEER-nay"; ambiguous. No meaning in English. Looks like "Vyrnwy" (Welsh lake) and resembles Old English/Norse-flavoured words ("wyrn", "vyrn"). Not known to be rude or negative in other major languages, but unverified by a native speaker | "tess-AH-ro"; very close to Italian/Spanish/Portuguese "tesoro" (treasure), so it sounds like "treasure" to Romance-language speakers (positive, but a loose association with hoarding, not tracing). Italian surname, so personal-name collisions are certain |
| CLI ergonomics | `vyrne`: 5 letters, no shell-special characters, unambiguous. Unusual `y` makes typing from memory slightly error-prone | `tessaro`: 7 letters, easy to type, but easy to misspell as "tesaro"/"tessero" |

Verdicts:
- **vyrne**: the stronger of the two. The only real blockers are the existing (apparently empty) `vyrne` GitHub organization and the parked .com; .dev, .io, Docker, npm, PyPI and crates are all free. The GitHub org would have to be contacted or an alternative org name used (e.g. `vyrne-dev`).
- **tessaro**: weaker. Its `.dev` was registered a month ago by someone else, the Docker namespace and the GitHub user are taken, and the sound-alike TESORA software trademark is a risk in the same class. Only worth pursuing if the owner is willing to use another TLD or buy the domain.

## New coined candidates

"Free" in the .dev column means RDAP reported not registered. "Docker" is whether the namespace is free.

| Name | .dev | Docker | npm/PyPI/crates | GitHub and other conflicts | Verdict |
|---|---|---|---|---|---|
| `merivo` | Free | Free | Free/free/free | No exact user; only lookalikes (Merivoin, "Merivo landing" repos, 0 stars). 11 repo-name hits. .io registered | Best overall: all primary handles free |
| `caldra` | Free | Free | Free/free/free | User `caldra` exists (small account); 2 public repos found. Repos are 0-2 stars (caldracor, caldrazgames). .io also free. Close to "caldera" (volcano crater, and Caldera Linux vendor) | Good |
| `nolvia` | Free | Taken (user exists) | Free/free/free | User `nolvia` exists, 1 repo, 1 star. Only 3 repo-name hits, so very low noise. .io also free | Good, but Docker and GitHub names need a variant |
| `esvane` | Free | Taken (user exists) | Free/free/free | User `esvane` exists. Few hits (esvane-g2, a Binance companion, 0 stars). Resembles Spanish "esvane" (to fade/vanish, from desvanecer), nice meaning but Spanish speakers may read it as a verb form | Acceptable |
| `taluna` | Free | Taken | Free/free/free | User `taluna` exists; 13 small repos (0 stars). Spanish "talud"/"luna" association | Acceptable |
| `verlyn` | Free | Taken | Free/free/free | User `Verlyn` exists; 97 repo-name hits, mostly a person's repos. It is also a given name | Poor, personal name |
| `tavira` | Free | Taken | Free/free/free | Tavira is a town in Portugal and the name of a financial services firm; 63 repo hits | Poor, real place and company |
| `velune` | Registered, live site | Taken | npm taken | .dev has a live site; 119 repo hits | Avoid |
| `solvane` | Registered, live site | Free | Free/free/free | .dev is live (AWS-hosted). 45 repo hits | Avoid, .dev gone |
| `mirelo` | Registered | Free | Free/free/free | .dev registered (no HTTP). 47 repo hits | Poor |
| `kelvane` | Registered | Free | npm taken | .dev registered. Only 6 repo hits | Poor, .dev gone |
| `aurevo` | Registered | Taken | Free/free/free | 219 repo hits (and a bank/brand name feel) | Avoid |
| `lumora` | Registered | Taken | npm and crates taken | 2.9k repo hits | Avoid |
| `ondrel` | Registered, live site | Free | Free/free/free | .dev live (Cloudflare). 9 repo hits | Poor, .dev gone |
| `aldryn` | Registered | Taken (org) | Free/free/free | Aldryn is an existing Django CMS hosting product (Divio); 160 repo hits | Avoid |
| `oriven` | Registered, live site | Taken | Free/free/free | .dev live. 18 repo hits | Poor |

## Round 3 picks (best 4 new)

1. **merivo**: the only name with .dev, Docker, npm, PyPI, crates and an exact GitHub login all free. Soft, four sounds, easy to say. .io is already registered, and the meaning is neutral.
2. **caldra**: .dev, Docker, npm, PyPI, crates and .io all free. The `caldra` GitHub user exists but is minor. It echoes "caldera"/"cauldron", which gives a brewing/melding image. Slight risk of reading as a misspelling of "caldera".
3. **nolvia**: .dev, .io, npm, PyPI, crates free and almost no repo noise (3 hits). The Docker namespace and the `nolvia` GitHub user are taken, so it would need a variant org name.
4. **esvane**: .dev and registries free, and the "fade/vanish" meaning is poetic for traces that accumulate then disappear. Docker and GitHub names are taken, and the Spanish verb link may confuse.

Next step before choosing: register the .dev domain and a GitHub org for the front-runners, then do a proper trademark search (USPTO/EUIPO classes 9 and 42).

---

# Round 4

Owner feedback: no made-up words. The name must be a real word or real-word compound clearly related to telemetry/tracing. Rejected so far: everything in rounds 1-3. Method is the same as round 3 (Google Registry RDAP for `.dev`, Identity Digital RDAP for `.io`, npm/PyPI/crates.io APIs, Docker Hub users/orgs, `gh api search` for exact GitHub login and repos, web search for product clashes). "Free" means the check returned 404/not found. "Taken" on Docker means a user or org of that name exists.

## Finding: single real words are essentially all gone

Every plain word I tried is taken on the registries, and nearly all have a registered `.dev` domain: waypoint, breadcrumb, contrail, footprint, ledger, beacon, wake, logbook, plumbline, cairn, sextant, spoor, vestige, slipstream, fathom, waybill, trailmark, backtrace. Each has hundreds to tens of thousands of GitHub repo-name hits and a GitHub user or org of that exact name, and npm and PyPI are taken for all of them. The only single words with `.dev` free are `theodolite` and `tracklog` (a compound). Real compounds are the realistic route; the table lists the 20 candidates, with the single words grouped first.

## Table

| Name | Meaning | `.dev` / `.io` | npm / PyPI / crates | Docker | GitHub (exact login, repos) | Other conflicts | Verdict |
|---|---|---|---|---|---|---|---|
| `waypoint` | Navigation: a recorded point on a route | Taken / taken | Taken x3 | Free | User exists; 5.7k repos | HashiCorp Waypoint (deployment tool, widely known), so a direct dev-tools clash | Avoid |
| `breadcrumb` | Trail of visited points | Taken / taken | npm, PyPI taken; crates free | Taken | User exists; 4k repos | Common UI term; Sentry "breadcrumbs" feature | Avoid |
| `contrail` | Trail left behind an aircraft | Taken / taken | Taken x3 | Taken | User exists; 1k repos | Juniper Contrail (SDN) | Avoid |
| `footprint` | Trace left behind | Taken / taken | Taken x3 | Taken | User exists; 14k repos | Generic | Avoid |
| `ledger` | Immutable record of events | Taken / taken | Taken x3 | Free | Org exists; 70k repos | Ledger (crypto hardware), Hyperledger | Avoid |
| `beacon` | Signal that marks a location | Taken / taken | Taken x3 | Taken | Org exists; 23k repos | Elastic Beats and others | Avoid |
| `wake` | Trail behind a ship | Taken / taken | Taken x3 | Free | User exists; 19k repos | Generic | Avoid |
| `logbook` | Ship/flight record | Taken / taken | Taken x3 | Free | User exists; 8k repos | Generic | Avoid |
| `plumbline` | Surveyor's vertical reference | Taken / taken | Taken x3 | Taken | Org exists; 274 repos | | Avoid |
| `cairn` | Stacked stones marking a trail | Taken / taken | Taken x3 | Free | Org exists; 2.7k repos | Many dev-tool projects already use the name (not individually checked) | Avoid |
| `sextant` | Navigation instrument | Taken / taken | Taken x3 | Taken | User exists; 592 repos | | Avoid |
| `spoor` | Animal track/trail | Taken / taken | Taken x3 | Taken | User exists; 1.5k repos | | Avoid |
| `vestige` | Trace remaining of something | Taken / taken | Taken x3 | Taken | User exists; 589 repos | | Avoid |
| `slipstream` | Wake behind a moving body | Taken / taken | Taken x3 | Taken | Org exists; 990 repos | | Avoid |
| `fathom` | Depth measurement | Taken / taken | Taken x3 | Taken | User exists; 2k repos | Fathom Analytics (web analytics product) | Avoid |
| `waybill` | Shipment tracking document | Taken / taken | Taken x3 | Free | User exists; 502 repos | | Avoid |
| `backtrace` | Stack trace | Taken / taken | Taken x3 | Taken | User exists; 569 repos | Backtrace.io (error-reporting vendor, observability product) | Avoid |
| `theodolite` | Surveying instrument that measures angles precisely | **Free** / taken | npm and crates taken; PyPI free | Taken (org) | Org `Theodolite` exists; 61 repos | [cau-se/theodolite](https://github.com/cau-se/theodolite) (60 stars, Kiel University scalability-benchmarking framework in the Kieker/OpenTelemetry research ecosystem, per the [MooBench/Theodolite papers](https://arxiv.org/pdf/2009.00304)); TheodoliteGroup/Theodolite (Swift, 72 stars) | Acceptable meaning, but 3 syllables-plus, and a namesake in the same field |
| `tracklog` | GPS track log (a recorded path) | **Free** / free | Free x3 | Free | User `tracklog` exists; 147 repos | [thcyron/tracklog](https://github.com/thcyron/tracklog) (GPX app, 25 stars); tracklog.com live | Good |
| `spanbook` | Span plus logbook: a book of spans | **Free** / free | Free x3 | Free | No user; 0 repos | spanbook.com no response | Good, zero collisions |
| `spanwake` | The wake a span leaves behind | **Free** / free | Free x3 | Free | No user; 0 repos | spanwake.com no response | Good, zero collisions |
| `causelog` | Log of causes (causal chain) | **Free** / free | Free x3 | Free | No user; 3 repos ([Causelog](https://github.com/DavidNeurieder/Causelog), product-decision memory, Rust, 0 stars) | causelog.com live | Good |
| `trailbook` | Book of trails | **Free** / free | Free x3 | Free | Org `trailbook` and `trailbooks` exist; 35 repos (hiking apps, 1 star) | trailbook.com no response | Acceptable |
| `tracetrail` | Trace plus trail | **Free** / free | npm taken; PyPI and crates free | Free | Org `TraceTrail` exists; 7 repos (a 51-star Python repo) | | Poor, redundant words |
| `afterwake` | What follows in the wake | **Free** / free | Free x3 | Free | User `AFTERWAKE` exists (IRC bot repos, 15 stars) | afterwake.com live | Acceptable, but the sound suggests "hangover" |
| `wayledger` | Ledger of waypoints | **Free** / taken | Free x3 | Free | No user; 3 repos | A mileage-tracker iPhone app and a group by that name | Poor, a mileage app |
| `wakelog` | Wake plus log | Taken / free | Free x3 | Free | Org exists; 16 repos | | Poor, .dev gone |
| `tracewake` | Trace plus wake | Taken / taken | Free x3 | Free | No user; 3 repos | | Poor, .dev gone |
| `signalbook` | Signal plus book | Taken / taken | npm taken | Free | No user; 10 repos | | Poor |
| `deadreckon` | Navigation by computing position from past movement; fits inferring state with no direct signal | Taken / taken | Free x3 | Free | User exists; 134 repos | | Poor, .dev gone |

No observability product, company or tracing library by any of the six finalists' names turned up in web search. That search was shallow, so run a proper trademark search before committing.

## Round 4 shortlist (best 6)

1. **spanbook**: "span" plus "book" (as in logbook): a book of spans. .dev, .io, npm, PyPI, crates, Docker and GitHub login are all free, with zero repo hits. Key conflict: none found; the name is a compound that sounds slightly like a notebook product.
2. **spanwake**: the wake a span leaves behind; evokes causal trails. Every check came back free, with zero repo hits. Key conflict: none found, but "wake" is ambiguous (wake up vs wake behind a ship) and it is a hard consonant cluster to say.
3. **causelog**: a log of causes, which is exactly the product's value (causal chains). .dev and .io free and all registries free. Key conflict: a 0-star Rust "Causelog" product-memory repo exists, and causelog.com is live.
4. **tracklog**: a GPS track log, i.e. a recorded path of positions over time. .dev, .io, registries and Docker all free. Key conflicts: `tracklog` GitHub user exists, thcyron/tracklog (GPX app, 25 stars) and tracklog.com is live. Closest to the "recorded path" idea but sounds like GPS software.
5. **theodolite**: real surveying instrument, a good measurement and "instrumentation" metaphor. .dev free and PyPI free. Key conflict: cau-se/theodolite (60 stars) is a benchmarking framework used in Kieker/OpenTelemetry research, plus a Swift view framework, and npm, crates and `.io` are taken. Long for a CLI.
6. **trailbook**: a book of trails. .dev, .io and registries free. Key conflict: GitHub orgs `trailbook` and `trailbooks` exist (hiking-app repos), and the name is generic.

Before choosing: register the `.dev`, create the GitHub org, and run a trademark search.

Note: product clashes named in the single-word rows (HashiCorp Waypoint, Juniper Contrail, Sentry breadcrumbs, Fathom Analytics, Backtrace.io, Ledger) are from general knowledge and were not individually re-verified; the registry, domain and GitHub results above were all queried live.

---

# Round 5

Owner feedback: likes `theodolite`. This round (1) deep-checks it, (2) proposes more real surveying/measurement/navigation-instrument words. Same methods as round 4. "Free" = 404 / not found.

## Deep check: theodolite

| Check | Finding |
|---|---|
| cau-se/theodolite | [cau-se/theodolite](https://github.com/cau-se/theodolite): Kiel University Software Engineering Group scalability-benchmarking framework (Kubernetes operator, Helm install, Apache 2.0). 60 stars, 11 forks, last pushed 2026-09-17 so still maintained. Listed as a SPEC Research Group tool; site theodolite.rocks; many papers and a dissertation ([arXiv 2009.00304](https://arxiv.org/pdf/2009.00304)). Same wider field (monitoring and benchmarking of cloud-native systems, with a MooBench variant that measures OpenTelemetry/Kieker overhead), but it is a load-testing/benchmark tool, not a tracer. Confusion risk is real among researchers and Kubernetes operators searching for "theodolite", less so for generic users |
| Docker Hub | **Taken**: org `theodolite` (Kiel University) with 9 image repos (benchmark apps, tens of thousands of pulls in total). A different namespace would be needed, e.g. `theodolitedev/...` or GHCR only |
| GitHub | Org `Theodolite` exists; other orgs `TheodoliteGroup`, `Theodoliteshop`. Repos: TheodoliteGroup/Theodolite (Swift view framework, 72 stars, dormant since 2019) |
| Other 2026 projects using the exact name | Several new ones: npm `theodolite` 0.2.0 (a code-ownership map tool, [joshuafitzmorris/theodolite](https://github.com/joshuafitzmorris/theodolite), created Oct 2026); crates.io `theodolite` (an LSP-bridge MCP server, [qompassai/theodolite](https://github.com/qompassai/theodolite), created Oct 2026); whp199/theodolite (40 stars, Python, an LLM neuron atlas). PyPI is free |
| `.dev` / `.io` / `.com` | `.dev` **not registered** (RDAP 404). `.io` registered 2026-02-27 (renewed to 2028) and **serving a live product**: "Theodolite - Who can reach what matters", a cloud-access/sensitive-data security product (AWS, Azure, SharePoint). `.com` redirects to swisstek.com. theodolite.org/.rocks used by the Kiel project |
| Trademarks/companies | THEODOLITE is a registered mark of Hunter Research and Technology, LLC for navigation/surveying/measurement mobile software ([serial 85237387](https://trademark.justia.com/852/37/theodolite-85237387.html), plus a 2021 filing); that is the well-known "Theodolite" phone app, in the software class. Also a security product on theodolite.io. Real trademark exposure and a crowded name |
| Meaning/pronunciation | "the-OD-oh-lite" (4 syllables, 10 letters); the instrument measures horizontal and vertical angles for triangulation, a fair metaphor for locating events precisely in a workflow. Meaning understood in English and most European languages |
| CLI ergonomics | 10 characters is long to type. A short binary alias is plausible (`theo` or `tdl`) but not checked against existing packages; `theo` is a common first name |

Verdict (2 lines):
- Not recommended as the primary name: although `.dev` is free, the name is already used by an active research benchmark tool in the same observability niche (cau-se/theodolite, owns the Docker org), a live `.io` security product, new npm/crates projects, and a THEODOLITE software trademark in the navigation/measurement class.
- If the owner still wants it: use `.dev`, GHCR instead of Docker Hub, and have a lawyer check the Hunter Research mark.

## New instrument-word candidates

Same format as before. `.dev` and `.io` columns come from RDAP.

| Name | Meaning | `.dev` / `.io` | npm / PyPI / crates | Docker | GitHub exact login, repos | Conflicts | Verdict |
|---|---|---|---|---|---|---|---|
| `planimeter` | Instrument that measures an area by tracing its boundary with a pointer; "tracing" is literal | **Free** / taken | Free x3 | Free | Org `Planimeter` exists; 72 repos ([Planimeter game engine](https://github.com/Planimeter/game-engine-2d), 751 stars, dormant since 2022) | planimeter.com live | Good |
| `hodometer` | Ancient instrument counting wheel turns to measure distance travelled (odometer's ancestor) | **Free** / free | Free x3 | Free | No user; 3 repos ([gary23w/Hodometer](https://github.com/gary23w/Hodometer), 23 stars, a Windows tray app) | hodometer.com live | Good, but hard to pronounce ("ho-DOM-eter") |
| `clinometer` | Measures slope/inclination | **Free** / free | Free x3 | Free | No user; 56 repos (BasicAirData/Clinometer, an Android app, 47 stars) | clinometer.com no response | Good on availability, weak on meaning for tracing |
| `inclinometer` | Same instrument, alternate name | **Free** / free | Free x3 | Free | No user; 199 repos | | Acceptable, long |
| `tachymeter` | Measures rate/speed (also a watch bezel scale) | **Free** / free | npm and crates free; PyPI taken | Taken | User exists; 15 repos including [jamiealquiza/tachymeter](https://github.com/jamiealquiza/tachymeter) (140 stars, active Go timing library, same perf-measurement space) | tachymeter.com live | Acceptable, but the Go library clashes |
| `graticule` | Reticle/grid of lines used to measure positions on a map or scope | **Free** / taken | npm and crates taken; PyPI free | Taken | User exists; 154 repos (a geocoding Ruby gem 298 stars; Leaflet graticule plugins) | graticule.com live | Poor, registries taken |
| `collimator` | Instrument that aligns rays into parallel beams | **Free** / taken | npm and PyPI taken; crates free | Taken | User exists; 80 repos | Also the name of a simulation software company (unverified) | Poor |
| `telemetron` | Telemeter-like coinage | **Free** / taken | npm and PyPI free; crates taken | Taken | User exists; 23 repos | Borderline coinage, not a standard word | Avoid (rule: real words only) |
| `alidade` | Sighting rule for plane tables | Taken / taken | Taken x3 | Free | User exists; 38 repos | | Avoid |
| `gnomon` | Sundial pointer | Taken / taken | Taken x3 | Taken | User exists; 246 repos | | Avoid |
| `chronograph` | Time-measuring instrument | Taken / taken | Taken x3 | Free | Org exists; 389 repos | | Avoid |
| `odometer` | Counts distance travelled | Taken / taken | Taken x3 | Free | User exists; 969 repos | | Avoid |
| `heliograph` | Signalling mirror | Taken / taken | npm, crates taken; PyPI free | Taken | User exists; 63 repos | | Avoid |
| `pelorus` | Ship's compass-bearing card | Taken / taken | Taken x3 | Taken | Org exists; 75 repos | | Avoid |
| `azimuth` | Compass bearing angle | Taken / taken | Taken x3 | Taken | Org exists; 1k repos | | Avoid |
| `kymograph` | Records motion/pressure on a rotating drum, i.e. a trace over time | Taken / taken | Free x3 | Free | User exists; 70 repos | `.dev` already registered | Avoid, .dev gone |
| `fiducial` | Reference mark used for measurement | Taken / taken | npm free; PyPI, crates taken | Taken | User exists; 368 repos | | Avoid |
| `ephemeris` | Table of positions over time | Taken / taken | Taken x3 | Taken | User exists; 747 repos | | Avoid |
| `dioptra` | Ancient Greek sighting instrument | Taken / taken | npm, PyPI taken; crates free | Taken | Org exists; 101 repos | [usnistgov/dioptra](https://github.com/usnistgov/dioptra) (AI testing, 304 stars, active) | Avoid |
| `groma` | Roman surveying cross | Taken / taken | npm and crates free; PyPI taken | Taken | User exists; 1.7k repos | | Avoid |
| `telemeter` | Remote measuring device | Taken / taken | npm and crates free; PyPI taken | Taken | Org exists; 371 repos | | Avoid |
| `stadia`, `heliotrope`, `rangefinder` | Surveying terms | Taken / taken | Mostly taken | Taken | Exist | Stadia is also Google's gaming service | Avoid |
| `transit`, `plumb` | Surveying instruments | Taken / taken | Taken x3 | Taken | 55k and 16k repos | | Avoid |

No observability product or company by the names of the top five turned up in web searches, which were shallow. Run a real trademark search before choosing.

## Round 5 picks (best 5 new)

1. **planimeter**: the instrument works by tracing a boundary, so the metaphor is literal and apt. `.dev`, npm, PyPI, crates and Docker free. Key conflict: GitHub org `Planimeter` (a dormant Lua game engine, 751 stars) and `.io` taken.
2. **hodometer**: distance-travelled counter, a good fit for tracking progress across long workflows. Everything free including `.dev`, `.io`, Docker and GitHub login. Key conflict: gary23w/Hodometer (Windows app, 23 stars) and it is awkward to say.
3. **clinometer**: everything free, `.dev` included. Key conflict: BasicAirData/Clinometer (Android app, 47 stars); the slope-measuring meaning is weakly tied to tracing.
4. **inclinometer**: same as clinometer but longer; everything free. Key conflict: none beyond generality; 199 repo hits.
5. **tachymeter**: measures rate; `.dev`, `.io`, npm and crates free. Key conflict: jamiealquiza/tachymeter (140-star, active Go timing library), PyPI taken, and Docker and GitHub names taken.

---

# Round 6

Owner feedback: none of round 5 (theodolite out too). Brief: real words or real-word compounds that are a lateral, metaphorical crossover with telemetry/tracing (mythology, archives, biology, forensics, film, cartography, signalling, textiles, astronomy, crafts, Latin/Greek), excluding rounds 1-5. Same checks as round 5: Google Registry RDAP for `.dev`, Identity Digital RDAP for `.io`, npm/PyPI/crates.io, Docker Hub users/orgs, `gh api search` for exact GitHub login and repos, and web search for product clashes. "Free" = 404 / not found. `.com` was probed by HTTP only (200/403 = live, so registered).

## Finding

Of ~60 words probed, the great majority (anansi, mnemosyne, huginn, palimpsest, colophon, marginalia, daybook, stigmergy, mycelium, portolan, rhumb, balise, semaphore, selvedge, parallax, scrivener, periplus, anamnesis, tapestry, tally, fermata, cartouche, errata, quipu, khipu, clew, engram, sillage, pharos, auspex, harbinger, vedette, and so on) have a registered `.dev` and taken npm and PyPI names, so they are out regardless of how well they fit. The genuinely rare, obscure real words are the only ones still free.

## Candidates

All rows below have `.dev` free unless noted. Columns: `.io`, npm/PyPI/crates, Docker, GitHub exact login (and repo-name hits), then clashes.

| Name | Domain | Metaphor | `.io` | npm / PyPI / crates | Docker | GitHub | Clashes | Verdict |
|---|---|---|---|---|---|---|---|---|
| `ichnite` | Biology/paleontology | A fossil footprint: a track that survives long after the animal passed | Free | Free x3 | Free | No exact org (user exists, personal); 9 repos | [senny/ichnite](https://github.com/senny/ichnite) (Ruby structured-logging library, 1 star, 2022), a 1-star Solana explorer; ichnite.com registered | Good; the Ruby logging gem is a small but same-space namesake |
| `ichnology` | Biology | The study of tracks and traces | Free | Free x3 | Free | No exact login; 2 repos (academic) | ichnology.com registered | Good on availability; "ik-NOL-uh-jee" is a hard spell for a CLI |
| `occultation` | Astronomy | One body passing in front of another so you infer what is hidden from what dims; inferring events from gaps | Free | Free x3 | Taken (user) | User exists; 93 repos (astronomy tools) | Occult (astronomy software); occultation.com live | Good meaning, but long (11 letters) |
| `hodograph` | Physics/meteorology | The curve traced by a moving vector: a path of change over time | Free | npm, PyPI free; crates taken | Taken | User exists; 48 repos (weather plotting) | hodograph.com registered | Good, but a crates.io squat and weather-tool namesakes |
| `pursuivant` | Heraldry/folklore | A junior herald: a messenger and record-keeper who follows (pursues) a lord | Free | npm taken; PyPI, crates free | Free | User exists (small); 1 repo | pursuivant.com registered | Good, pronounceable ("PUR-swi-vant"); long |
| `stylograph` | Old crafts | A pen that writes by drawing a trace; an instrument that records by tracing | Free | Free x3 | Free | User exists; 9 repos | stylograph.com live | Good |
| `cyclograph` | Old instruments | Instrument that traces circular arcs | Free | Free x3 | Free | No exact login; 5 repos | cyclograph.com live | Acceptable, meaning weaker |
| `oscillograph` | Instruments | Records waveforms over time as a trace | Free | Free x3 | Free | User exists; 64 repos | | Acceptable, long (12 letters) |
| `phonautograph` | Instruments | The first device to record sound, tracing waves on soot-covered paper: literally a trace recorder | Free | Free x3 | Free | No exact login; 2 repos | | Acceptable on availability but 13 letters |
| `ichnograph` | Drafting | A ground-plan drawing; also footprint tracing | Free | npm taken; PyPI, crates free | Free | User exists; 8 repos | [longicorn/ichnograph](https://github.com/longicorn/ichnograph) (Go, "Trace-driven Software Dependency Graph", new in Nov 2026, 0 stars), kVadrum/ichnograph | Poor, a tracing-adjacent namesake appeared this month |
| `loxodrome` | Cartography | A rhumb line: course of constant bearing that spirals toward a pole | Taken | npm, crates free; PyPI taken | Taken | User exists; 16 repos | 0intro/loxodrome (flight planning app); loxodrome.com live | Acceptable, but the `.io` and PyPI are gone |
| `ostraca` | Archives | Potsherds used for notes, ballots and receipts: durable cheap records | Taken | npm taken; PyPI, crates free | Taken | Org exists; 28 repos | | Poor, plural and registries taken |
| `geoglyph` | Archaeology | Large figures drawn on the ground, visible only from far away (the Nazca lines): a trace seen only at scale | Taken | npm taken; PyPI, crates free | Taken | User exists; 32 repos | | Poor |
| `spraint` | Tracking animals | Otter droppings, used by trackers as evidence | Free | Free x3 | Taken | User exists; 26 repos | | Avoid, off-putting meaning |
| `estafette` | Relays | A mounted relay courier | Taken | npm taken | Taken (org) | Org exists; 117 repos | [estafette](https://github.com/estafette) (Go Kubernetes tooling, 448 stars, CI/CD) in the DevOps space | Avoid |
| `trackway` | Paleontology | A sequence of fossil footprints | Taken | npm taken | Free | User exists | `.dev` taken | Avoid |
| `anabasis`, `annals`, `tessitura`, `kinescope`, `petroglyph`, `palinode`, `hypomnema` | Literature/film/music | Various | Mostly taken | Mixed | Mixed | Exist | `.dev` already registered | Avoid, `.dev` gone |
| Everything in the "Finding" paragraph | Various | | Taken | Taken | Taken | Exist | `.dev` registered | Avoid |

## Round 6 picks (best 8)

Every pick has `.dev` free. No observability product or vendor by these names turned up in a web search (results were astronomy software for "occultation" and nothing for the rest), but that search was shallow; run a real trademark search.

1. **ichnite**: a fossil footprint, a trace that outlives the creature that made it. `.dev`, `.io`, npm, PyPI, crates and Docker all free. Key conflict: senny/ichnite, a 1-star Ruby structured-logging gem from 2022.
2. **pursuivant**: a herald's messenger and record-keeper, one who follows and reports. `.dev`, `.io`, PyPI, crates and Docker free. Key conflict: npm name taken, pursuivant.com registered, and it is long for a CLI.
3. **occultation**: inferring a hidden event from what dims in front of it, which is the stitching-from-gaps idea. `.dev`, `.io` and all three registries free. Key conflict: Docker and GitHub user names taken; 11 letters.
4. **hodograph**: the curve traced by a moving vector, a path of change over time. `.dev`, `.io`, npm and PyPI free. Key conflict: crates.io, Docker and GitHub names taken and weather-plotting repos use the word.
5. **stylograph**: an instrument that records by tracing a line. Everything free (`.dev`, `.io`, npm, PyPI, crates, Docker). Key conflict: stylograph.com is live, and a GitHub user with the name exists (9 repos).
6. **ichnology**: the study of tracks and traces. Everything free including Docker and GitHub login. Key conflict: only academic repos use it, but it is hard to spell and say.
7. **oscillograph**: an instrument that records waveforms as a trace. Everything free. Key conflict: 12 letters and 64 repo hits (electronics).
8. **cyclograph**: a tracing instrument for arcs. Everything free. Key conflict: cyclograph.com is live, and the meaning ties only loosely to tracing.

Honorable mention: `occultation` has the best concept but is the longest; `ichnograph` would be strong except for a brand-new Go "trace-driven dependency graph" repo of the same name.

---

# Round 7

New direction from the owner: blended names (portmanteau or compound) built from real words or word-parts, where the whole is not itself a dictionary word. Meaning should relate, literally or loosely, to tracing, trails, stitching events into a story, causality or signals. No "graph". 32 candidates, none of which appear in rounds 1-6.

## Method and caveats

- `.dev`: Google Registry RDAP (`pubapi.registry.google/rdap/domain/<n>.dev`), 404 = free. `.io`: Identity Digital RDAP, 404 = free. Both are registry lookups, so "Free" here is stronger than the "no response" in earlier rounds, but a name can still be a premium or reserved name at the registrar.
- npm, PyPI, crates.io: HTTP 404 = free. Docker Hub: `hub.docker.com/v2/users/<n>/` 404 = free.
- GitHub: `gh api search/users?q=<n>+in:login` for an exact login (user or org), and `search/repositories?q=<n>+in:name` for the repo-name hit count. Search is fuzzy, so the repo count includes near matches.
- Web search was shallow (two queries over the likely picks): no observability product found under any of them. Closest hits were `traceweave`, `TraceWeave` and `traceweaver` (separate tracing tools), which matter for `weavetrace` and any "trace"+"weave" name. This is not a trademark search; run USPTO/EUIPO class 9/42 before adopting.
- Nothing was committed or registered. Domain and registry availability can change between this check and registration.

## Candidates

| Name | Blend / meaning | Letters | `.dev` | `.io` | npm / PyPI / crates | Docker | GitHub login | Repo hits |
|---|---|---|---|---|---|---|---|---|
| `trailtale` | trail + tale: the followed path as a story | 9 | Free | Free | Free / Free / Free | Free | user | 57 |
| `spansaga` | span + saga: a long multi-step story (also the saga workflow pattern) | 8 | Free | Free | Free / Free / Free | Free | none | 0 |
| `wakeweave` | wake + weave: weave the wakes (trails) events leave behind | 9 | Free | Free | Free / Free / Free | Free | none | 0 |
| `tracetale` | trace + tale | 9 | Free | Free | Free / Free / Free | Free | none | 4 |
| `threadtale` | thread + tale: one thread through scattered events as a story | 10 | Free | Free | Free / Free / Free | Free | none | 14 |
| `causeweave` | cause + weave: weaving causes into a fabric | 10 | Free | Free | Free / Free / Free | Free | none | 1 |
| `hookweave` | hook + weave: webhooks woven together | 9 | Free | Free | Free / Free / Free | Free | none | 1 |
| `spanyarn` | span + yarn: a long tale spun from spans | 8 | Free | Free | Free / Free / Free | Free | none | 0 |
| `yarnspan` | yarn + span | 8 | Free | Free | Free / Free / Free | Free | none | 0 |
| `weavetrace` | weave + trace | 10 | Free | Free | Free / Free / Free | Free | none | 1 |
| `wayweave` | way + weave | 8 | Free | Taken | Free / Free / Free | Free | none | 4 |
| `spanweave` | span + weave | 9 | Free | Free | Free / Taken / Free | Free | none | 5 |
| `sagaspan` | saga + span | 8 | Free | Free | Free / Free / Free | Free | none | 0 |
| `pathtale` | path + tale | 8 | Free | Free | Free / Free / Free | Free | none | 3 |
| `talewake` | tale + wake | 8 | Free | Free | Free / Free / Free | Free | none | 0 |
| `causeline` | cause + line | 9 | Taken | Free | Free / Taken / Free | Free | org | 3 |
| `tracecraft` | trace + craft | 10 | Taken | Taken | Free / Taken / Free | Taken | user | 40 |
| `telltrail` | tell(tale) + trail: a trail that tells | 9 | Free | Free | Free / Free / Free | Free | org | 2 |
| `trailogue` | trail + dialogue/epilogue | 9 | Free | Free | Free / Free / Free | Free | user | 4 |
| `spanlore` | span + lore: the accumulated story of spans | 8 | Free | Free | Free / Free / Free | Free | none | 0 |
| `tracelore` | trace + lore | 9 | Free | Free | Free / Free / Free | Free | org | 5 |
| `trailore` | trail + lore | 8 | Free | Free | Free / Free / Free | Free | none | 0 |
| `echotrail` | echo + trail | 9 | Free | Taken | Free / Taken / Free | Free | org | 24 |
| `beaconweave` | beacon + weave | 11 | Free | Free | Free / Free / Free | Free | none | 1 |
| `trailstitch` | trail + stitch | 11 | Free | Free | Free / Free / Free | Free | none | 1 |
| `stitchtale` | stitch + tale: stitching events into a tale | 10 | Free | Free | Free / Free / Free | Free | none | 3 |
| `spoortale` | spoor + tale | 9 | Free | Free | Free / Free / Free | Free | none | 0 |
| `wefttrace` | weft + trace | 9 | Free | Free | Free / Free / Free | Free | none | 0 |
| `eventale` | event + tale | 8 | Free | Free | Free / Free / Free | Free | org | 31 |
| `sigtrail` | signal + trail | 8 | Taken | Free | Free / Free / Free | Free | user | 2 |
| `warpspan` | warp + span | 8 | Free | Free | Free / Free / Free | Free | none | 2 |
| `leadtrail` | lead + trail | 9 | Free | Taken | Free / Free / Free | Free | none | 4 |

Notes on specific rows:

- `trailtale`: GitHub user `TrailTale` and org `TrailTales` exist; repo hits are small travel-journal apps (1-3 stars).
- `tracelore`: GitHub org `tracelore` exists with a repo `wherefore`, an "AI-powered causal analysis layer for data diffing". Same space, so avoid.
- `telltrail`: GitHub org `TellTrail` exists (manifesto/docs repo, 0 stars).
- `weavetrace`: free everywhere, but `traceweave`/`TraceWeave`/`traceweaver` (replayable tracing, an MCP debugger, a trace correlator) are one transposition away. Avoid.
- `causeline`, `tracecraft`, `sigtrail`, `echotrail`, `wayweave`, `leadtrail`, `spanweave`: at least one of `.dev`, `.io` or PyPI is taken.
- `trailogue`: a GitHub user and a small iOS app of that name exist.

## Round 7 picks (best 8)

All eight have `.dev`, `.io`, npm, PyPI, crates and Docker free, and no exact GitHub login unless noted.

1. **spansaga** (8): span + saga, a long story told in spans; "saga" is also the long-running-workflow pattern. Zero repo hits. Key conflict: none found; "saga" is generic distributed-systems vocabulary.
2. **wakeweave** (9): wake + weave, weaving the wakes (trails) events leave behind into one fabric. Zero repo hits. Key conflict: none found; the "weave" family of tracing tools (W&B Weave, traceweave) is adjacent.
3. **spanlore** (8): span + lore, the accumulated story of spans. Zero repo hits. Key conflict: none found; reads less obviously as "tracing" than the others.
4. **trailtale** (9): trail + tale, the followed path as a story; reads easily. Key conflict: GitHub user `TrailTale` and org `TrailTales` exist, and several travel-journal apps use the name.
5. **causeweave** (10): cause + weave, causality stitched into a fabric. One unrelated bio repo ("causeweaver"). Key conflict: none found; longest of the eight.
6. **trailore** (8): trail + lore. Zero repo hits. Key conflict: could be misread as "trail ore".
7. **stitchtale** (10): stitch + tale, stitching scattered events into a story. 3 tiny repos (0 stars). Key conflict: sounds like a sewing or craft product.
8. **threadtale** (10): thread + tale, one thread through scattered events as a story. 14 tiny repo hits (1 star at most). Key conflict: close to a Round 1 rejected `threadline`; sounds like a social or e-commerce app.

Runners-up: `sagaspan`, `talewake`, `spoortale`, `trailstitch` (all free everywhere, zero or near-zero repos, but clunkier). Still worth doing before adopting any pick: register the `.dev`, create the GitHub org, and run a trademark search.

---

# Round 8 (relaxed criteria)

## Criteria (supersede earlier ones)

- **Hard filters**: `<name>.dev` unregistered (Google Registry RDAP `pubapi.registry.google/rdap/domain/<name>.dev`, 404 = free) AND Docker Hub namespace free (`hub.docker.com/v2/users/<name>/` and `/orgs/<name>/` both 404). No clash with an existing devtools/observability product.
- **Soft** (reported, not blockers): same-name GitHub repos (prominence matters), npm. Not considered: GitHub user/org existence, PyPI, crates, non-tech products.
- **Style**: real words or blends of real words, nothing purely invented, no "graph". Wanted all at once: short, says what it does, evocative metaphor with a story, playful. Loose crossovers OK.
- Everything named in rounds 1-7 is excluded.

## Method

About 330 candidates were run through the two hard filters plus npm (script, checked 2026-11-30). GitHub repo-name search (`gh api search/repositories`) and two shallow web searches were run on the finalists. Neither web search found an observability or devtools product under any finalist name (results were generic tracing-tool listicles); this is not a trademark search.

## Finding: revisiting earlier real words

Every strong real word previously rejected on npm/PyPI/GitHub-login grounds now fails the hard filters because `.dev` is registered: ostinato, tideline, threadline, astrolabe, orrery, causeway, seam, skein, plait, weft, tracery, tarn, spoor (and bobbin, cairn, waypoint etc. from earlier). Only Docker was free for threadline and tideline, but `.dev` is gone.

Real words from rounds 4-6 that pass both hard filters: `planimeter`, `hodometer`, `clinometer`, `ichnite`, `ichnology`, `stylograph`, `oscillograph`, `cyclograph`, `tracklog` (all free on `.dev` and Docker), and `pursuivant` (npm taken only). `hodograph`, `occultation`, `theodolite` and `tachymeter` fail on Docker. Those are all obscure instrument words, so they are weak on "short, playful, obviously tracing".

Fresh single words also fail: about 60 probed (hansel, gretel, bloodhound, whodunit, stakeout, gumshoe, domino, ripple, relay, pebble, crumb, tattle, snitch, sniffer, grapevine, odyssey, cliffhanger, serial, plotline, storyline and others) all have `.dev` registered and/or Docker taken. Exceptions that pass the hard filters: `distaff` (npm taken) and `dateline` (npm taken). So the realistic path is short two-word blends with a story.

## Candidates passing both hard filters

All rows: `.dev` free, Docker user and org free. "Repos" = GitHub repo-name search hits (top hit and stars).

| Name | Story | Says what it does | npm | Repos | Notes |
|---|---|---|---|---|---|
| `cluestring` | Detective's corkboard: red string joins scattered clues into one case | Correlation, strongly | Free | 2 (1 star, 0) | Best fit overall |
| `harehound` | Hare and hounds: a paper chase where hounds follow a trail laid by the hare | Following a trail across hours/days | Free | 7 (0 stars) | Playful, hare = event, hound = engine |
| `crumbtrace` | Hansel and Gretel breadcrumbs plus trace | Tracing, literally | Free | 0 | Clean |
| `crumbthread` | Breadcrumb plus thread | Correlation | Free | 0 | Clean, less crisp |
| `crumbline` | Breadcrumb plus line | Trail | Free | 7 (0 stars) | Weaker than crumbtrace |
| `crumbtale` | Breadcrumb plus tale | Story | Free | 0 | Soft, less technical |
| `snailtrace` | A snail is slow (long-running) and leaves a slime trail | Long-running traces | Free | 3 (snailtracer 106 stars, an Ethereum benchmark, one letter off) | Playful, slight near-clash |
| `threadhound` | Bloodhound that follows one thread through everything | Correlation | Free | 3 (0 stars) | Pairs with `harehound` idea |
| `yarnhound` | Hound plus yarn: follows the yarn | Correlation | Free | 0 | Odd but clean |
| `cluethread` | Clue plus thread (Ariadne's clew) | Correlation | Free | 0 | Clean |
| `cluechase` | Clue plus chase | Following | Free | 2 (0 stars) | Reads as a game |
| `hareline` | Hare plus line (the trail the hare lays) | Trail | Free | 6 (0 stars) | Looks like a typo of "hairline" |
| `whisperchain` | Telephone game: a message mutates as it is relayed | Correlation across relays | Free | 38 (chrischoy/WhisperChain, 332 stars) | Prominent repo, avoid |
| `tattlethread` | A tattletale that follows one thread | Correlation | Free | 0 | Playful but long |
| `tattlespan` | Tattletale plus span | Tracing | Free | 0 | Playful |
| `snitchthread` | As above | Correlation | Free | 0 | Long |
| `dominotrail` | Domino chain: one event knocks over the next | Causality | Free | 0 | Clean |
| `rubechain` | Rube Goldberg machine: absurdly long causal chain | Causality | Free | 0 | "chain" suggests blockchain |
| `pigeontrail` | Carrier pigeon relay | Message path | Free | 1 (0 stars) | Odd |
| `pigeonspan` | Pigeon plus span | Tracing | Free | 0 | Odd |
| `bottlepost` | Message in a bottle: events drift for days | Long-running | Free | 4 (0 stars) | Weak on tracing |
| `scenttrail` | Tracker follows a scent | Trail | Free | 2 (0 stars) | Clean |
| `pebblepath` | Hansel's pebbles | Trail | Free | 6 (0 stars) | Looks like Pebble watch |
| `snailspan` | Snail plus span | Tracing | Free | 0 | Clean |
| `slowfuse` | A lit fuse burning slowly toward the end | Long-running | Free | not run | Weak on tracing |
| `relaytale` | Relay race plus tale | Handoffs | Free | 0 | Clean |
| `taptrail` / `wiretrail` | Wiretap plus trail (proxy capture) | Proxy tracing | Free | not run | Sounds like surveillance |
| `distaff` | Real word: the stick holding raw fibre before it is spun into thread; events in, thread out | Weak on first read | Taken | 28 (GuildOfWeavers/distaff, 247 stars, a STARK VM) | Single real word; also an archaic "female side" sense |
| `dateline` | Real word: the place and date line that opens a news story | Time/place correlation | Taken | 81 (D3-dateline, 37 stars) | Also NBC's "Dateline" (non-tech) |
| `hodometer` | Ancient wheel counter for distance travelled | Progress of long journeys | Free | 3 (gary23w/Hodometer, 23 stars) | Hard to say |
| `planimeter` | Instrument that measures an area by tracing its boundary | Literally tracing | Free | 72 (Planimeter game engine, 751 stars, dormant) | 10 letters |
| `pursuivant` | Herald's follower and record-keeper | Following | Taken | few | Long |
| `stylograph`, `ichnite`, `ichnology`, `tracklog` | See rounds 4 and 6 | | Free | See rounds 4 and 6 | `ichnite` has a 1-star Ruby logging gem; `tracklog` has a 25-star GPX app |

Failed a hard filter (examples): `shadow`, `hansel`, `bloodhound`, `gumshoe`, `whodunit`, `stakeout`, `hound`, `scent`, `sniffer`, `glowworm`, `blaze`, `gretel` (all have `.dev` registered), `dominoes`, `tailing`, `hodograph`, `occultation` (Docker taken).

## Round 8 best 8

1. **cluestring**: the detective's red string linking scattered clues into one case; correlation is the product. `.dev` and Docker free, npm free. Soft: 2 tiny repos (1 star).
2. **harehound**: hare and hounds, the paper chase; the engine follows a trail laid across days. Playful, memorable. `.dev`, Docker, npm free. Soft: 7 repos, all 0 stars. Says "tracing" less directly than cluestring.
3. **crumbtrace**: Hansel and Gretel's breadcrumbs plus trace; the most literal. All free. Soft: zero repos. Slightly less playful.
4. **snailtrace**: slow things that leave a trail, a joke on "long-running" traces. All free. Soft: `snailtracer` (106 stars, Ethereum benchmark) is one letter away.
5. **threadhound**: a bloodhound that follows one thread through everything. All free. Soft: 3 repos, 0 stars. Close in feel to the rejected `threadline`.
6. **distaff**: the only single real word. `.dev` and Docker free. Soft: npm taken; GuildOfWeavers/distaff (247 stars, STARK virtual machine, not observability); metaphor is subtle.
7. **hodometer**: the oldest "distance travelled" counter; fits hours-to-days workflows. All free. Soft: gary23w/Hodometer (23 stars); awkward to pronounce.
8. **dominotrail**: one event tips the next; causal chain. All free, zero repos. Longest of the eight and least playful.

Before adopting any of these, register the `.dev`, check the GitHub org name, and run a trademark search (USPTO/EUIPO classes 9 and 42).

---

# Round 9 (themes: Hansel & Gretel, snail, dominoes)

Criteria and method exactly as Round 8: hard = `<name>.dev` free (Google RDAP 404) + Docker Hub user and org free (404) + no devtools/observability product clash; soft = GitHub repo-name hits (`gh api search/repositories`, name match, by stars), npm. About 370 candidates were probed (single real words first, then blends); every row below passed both hard filters. Names from rounds 1-8 (e.g. `crumbtrace`, `crumbtale`, `snailspan`, `dominotrail`, `pebblepath`) are excluded. Two shallow web searches on the finalists found no devtools/observability product under any of them (not a trademark search). Checked 2026-11-30.

Single real words in these themes almost all fail again (`.dev` registered and/or Docker taken): breadcrumb, pebble, gingerbread, woodcutter, theseus, ariadne, snail, slug, slime, shell, spiral, nautilus, escargot, domino, tumble, topple, cascade, ripple, knock-on. Real-word survivors are noted per theme. Note for the domino theme: Domino Data Lab is an ML/data platform and HCL Domino is an app server, so `domino*` names carry a mild product-adjacency risk that `tumble*`/`topple*` do not.

## Theme 1: Hansel & Gretel (breadcrumbs, pebbles, thread home)

Story angle: breadcrumbs were eaten by birds (unreliable trail); the white pebbles survived and led the children home (a trail you can replay). Ariadne's clew/thread and Tom Thumb's pebbles are cousins.

| Name | Story | npm | Repos | Notes |
|---|---|---|---|---|
| `pebbletrace` | White pebbles that led them home, plus trace | Free | 0 | Cleanest; reliability story |
| `whitepebbles` | Same, plural: the stones that did not get eaten | Free | 0 | Less tool-like, two words glued |
| `crumbwake` | Crumb trail plus wake (what a moving thing leaves behind) | Free | 0 | Playful, slight "wake" ambiguity |
| `pebbletrail` | Pebbles plus trail | Free | 2 (3 stars) | Near-clash with Pebble watch vibe |
| `pebbleway` | Pebbles plus way | Free | 0 | Bland |
| `pebbleline` | Pebbles plus line | Free | 0 | Bland |
| `pebblewise` | Pebble plus -wise (path-wise) | Free | 1 (0) | Reads oddly |
| `crumbway` | Crumb plus way | Free | 0 | Weak |
| `crumbspan` | Crumb plus OTel span | Free | 0 | Clunky |
| `crumbhome` | The trail home | Free | 0 | Soft |
| `breadtrail` | Bread trail | Free | 2 (2) | Sounds like a bakery |
| `clewline` | Ariadne's clew (ball of thread) plus line | Free | 2 (0, Clewline org) | Obscure word |
| `clewspan` | Clew plus span | Free | 0 | Obscure |
| `waythread` | Ariadne's thread, way to get out | Free | 1 (0) | Clean |
| `hearthward` | Real word-ish: toward the hearth, i.e. home | Free | 17 (1 star) | Pretty, but doesn't say tracing |
| `homestones` | Pebbles that lead home | Free | 1 (0) | Reads like a real-estate term |
| `oventrail` | The witch's oven at the end of the trail | Free | 0 | Dark joke |
| `threadhome` | Thread leads home | Free | 40 (0) | Noisy |
| `gingertrace` | Gingerbread plus trace | Free | 1 (0) | Reads as the spice |

## Theme 2: Snail (slow journeys that leave a trail)

| Name | Story | npm | Repos | Notes |
|---|---|---|---|---|
| `slimetrace` | The slime trail a snail leaves behind plus trace | Free | 0 | Punchy, playful, no namesakes |
| `snailtracks` | Snail plus tracks; plural | Free | 0 | Clear; plural slightly awkward as a CLI |
| `dawdletrace` | To dawdle (take hours or days) plus trace | Free | 0 | Playful, 11 letters |
| `slugtrace` | Slug trail plus trace | Free | 0 | Short, slightly unpleasant |
| `slowtrace` | Slow plus trace | Free | 7 (0) | Obvious; tiny namesakes |
| `slowtrail` | Slow plus trail | Free | 2 (0) | Clean |
| `slowspan` | Slow plus span | Free | 2 (0) | Clean |
| `slowwake` | Slow plus wake | Free | 2 (0) | Soft |
| `snailwake` | Snail plus wake | Free | 0 | Soft |
| `snailpath` | Snail plus path | Free | 5 (3) | Fine |
| `slimespan` | Slime plus span | Free | 3 (0, SlimeSpan org) | Minor org namesake |
| `shellspan` | Shell plus span | Free | 2 (1) | Reads as "shell script" |
| `spiraltrail` | Nautilus spiral plus trail | Free | 2 (0) | Bland |
| `crawltrace` | Crawl plus trace | Free | 0 | Suggests web crawling |
| `whorled` | Real word: spiral-shaped, as a snail shell | Free | 3 (0) | Doesn't say tracing; sounds like "world" |
| `dawdling` | Real word: moving slowly | Free | 9 (1) | Doesn't say tracing |
| `operculum` | Real word: the door a snail closes on its shell | Taken | 2 (0) | Obscure |

## Theme 3: Dominoes (causal chains)

| Name | Story | npm | Repos | Notes |
|---|---|---|---|---|
| `tumbletrace` | One thing tumbles into the next, plus trace | Free | 0 | Clean, playful |
| `toppletrace` | Topple plus trace | Free | 0 | Clean |
| `toppling` | Real word: the act of falling over in sequence | Free | 1361 (15 stars, robotics toys) | Single word, but noisy search |
| `tumbletrail` | Tumble plus trail | Free | 0 | Clean |
| `tumblethread` | Tumble plus thread | Free | 0 | Long |
| `tumblespan` | Tumble plus span | Free | 0 | Clean |
| `knockontrace` | Knock-on effect plus trace | Free | 0 | Awkward to say |
| `cascadetrace` | Cascade plus trace | Free | 2 (0) | Generic |
| `rippletrace` | Ripple plus trace | Free | 8 (1) | Generic |
| `dominotrace` | Domino plus trace | Free | 13 (0, DominoTrace org) | Domino Data Lab adjacency |
| `dominospan` | Domino plus span | Free | 0 | Domino Data Lab adjacency |
| `dominowake` | Domino plus wake | Free | 0 | Domino Data Lab adjacency |
| `firstdomino` | The first domino to fall | Free | 2 (3) | Domino Data Lab adjacency |
| `rubetrace` | Rube Goldberg plus trace | Free | 0 | Cryptic |
| `clacktrace` | The clack of falling tiles plus trace | Free | 0 | Cute, odd |
| `tiptrace` | Tipping point plus trace | Free | 7 (1) | Reads as "tip" |
| `slowripple` | Slow ripple | Free | 1 (43 stars) | Prominent repo, avoid |

## Round 9 best 9

Hansel & Gretel
1. **pebbletrace**: white pebbles that led the children home, plus trace. All hard filters pass, npm free, 0 repos.
2. **whitepebbles**: same story, plural. All pass, npm free, 0 repos; less tool-like.
3. **crumbwake**: breadcrumb trail plus wake. All pass, npm free, 0 repos; "wake" slightly ambiguous.

Snail
1. **slimetrace**: the slime trail left by a slow traveller. All pass, npm free, 0 repos.
2. **snailtracks**: snail tracks; all pass, npm free, 0 repos; plural.
3. **dawdletrace**: dawdling (hours to days) plus trace. All pass, npm free, 0 repos; longer.

Dominoes
1. **tumbletrace**: each event tumbles into the next. All pass, npm free, 0 repos.
2. **toppletrace**: same idea. All pass, npm free, 0 repos.
3. **toppling**: single real word. All pass, npm free; noisy repo search (1361 hits, top 15 stars, unrelated).

Before adopting any of these, register the `.dev`, check the GitHub org name, and run a trademark search (USPTO/EUIPO classes 9 and 42).

---

# Round 10 (classical compounds)

Owner direction: no "-trace" suffix and no English mashups. The name should be a Latin/Greek-style compound: two classical roots fused with a linking vowel (-o-/-i-), like tele+metron = telemetry. It should read like a real word and its etymology should describe the job: following a trail or thread of causes over time. `graph*` is banned. Hansel and Gretel, snail trail and dominoes are flavour only.

Method as Round 8: hard = `<name>.dev` free (Google RDAP 404) + Docker Hub user and org free (404) + no devtools/observability product clash; soft = GitHub repo-name hits (`gh api search/repositories`, name match; count, top hit, stars) and npm. Checked 2026-11-30. About 75 compounds were probed; 53 are listed. Not a trademark search; product-clash judgement rests on zero or trivial repo hits plus the names being unused coinages (no web search run on each). All rows below are free on `.dev`, Docker user and Docker org, and npm unless marked. Roots: ichnos = track, hodos = way, nema = thread, aitia = cause, chronos = time, dromos = course/running, mitos = warp thread, stibos = trodden path, poros = passage, phoros = bearer, vestigium = footprint, iter = journey, causa = cause, filum = thread, nexus = binding, -fer = bearer, -duct = leading.

## Candidates passing the hard filters

| Name | Etymology (literal meaning) | Real word? | Repos |
|---|---|---|---|
| `ichnonema` | ichnos + nema = track-thread | no, but plausible (cf. nematode) | 0 |
| `hodonema` | hodos + nema = way-thread | no | 0 |
| `aitionema` | aitia + nema = cause-thread | no | 0 |
| `mitonema` | mitos + nema = thread-thread (Ariadne's mitos) | no (mitonema is near "mitoneme") | 0 |
| `stibonema` | stibos + nema = trodden-path thread | no | 0 |
| `poronema` | poros + nema = passage-thread | no | 0 |
| `ichnodrome` | ichnos + dromos = track-course (cf. hippodrome) | no | 0 |
| `aitiodrome` | aitia + dromos = course of causes | no | 0 |
| `mitodrome` | mitos + dromos = the thread's course (labyrinth) | no | 0 |
| `chronodrome` | chronos + dromos = time-course | no | 3 (0 stars) |
| `hododuct` | hodos + duct = way-leading | no | 0 |
| `ichnoduct` | ichnos + duct = track-leading | no | 0 |
| `nexiduct` | nexus + duct = binding-leader | no | 0 |
| `causiduct` | causa + duct = cause-conduit | no | 0 |
| `tempoduct` | tempus + duct = time-conduit | no | 0 |
| `iterduct` | iter + duct = journey-conduit | no | 0 |
| `causiter` | causa + iter = journey of causes | no | 0 |
| `chronoiter` | chronos + iter = time-journey (Greek/Latin hybrid) | no | 0 |
| `aitiochron` | aitia + chronos = cause-time | no | 0 |
| `chronohodos` | chronos + hodos = time-way (11 letters) | no | 0 |
| `chronoichnos` | chronos + ichnos = time-track (12 letters) | no | 0 |
| `chronomitos` | chronos + mitos = time-thread (11) | no | 0 |
| `hodochron` | hodos + chronos = way-through-time | near `hodochrone` (seismology term) | 1 (0 stars, seismic) |
| `chronema` | chronos + nema = time-thread | no | 1 (0) |
| `causanema` | causa + nema = cause-thread | no | 0 |
| `aitioplex` | aitia + plex = cause-braid | no | 0 |
| `filiplex` | filum + plex = thread-braid | no | 0 |
| `filohodos` | filum + hodos = thread-way | no | 0 |
| `hodomitos` | hodos + mitos = way-thread | no | 0 |
| `nexomitos` | nexus + mitos = binding-thread | no | 0 |
| `ichnophore` | ichnos + phoros = track-bearer | no | 0 |
| `hodophore` | hodos + phoros = way-bearer | no | 0 |
| `nemophore` | nema + phoros = thread-bearer | no | 1 (0) |
| `aitiophore` | aitia + phoros = cause-bearer | no | 0 |
| `chronophore` | chronos + phoros = time-bearer | no | 0 |
| `vestigifer` | vestigium + fer = footprint-bearer | no | 0 |
| `vestigiductor` | vestigium + ductor = footprint-leader (13) | no | 0 |
| `itinerifer` | iter/itiner- + fer = journey-bearer (10) | no | 0 |
| `semitifer` | semita + fer = path-bearer | no | 0 |
| `nexifer` | nexus + fer = binding-bearer | no | 1 (0) |
| `tempifer` | tempus + fer = time-bearer | no | 0 |
| `vestigator` | vestigium + -ator = footprint-seeker (cf. investigator) | yes, obscure | 6 (1 star, skin-vestigator) |
| `ichnometer` | ichnos + metron = track-measurer | no | 0 |
| `ichnoscope` | ichnos + skopein = track-viewer | no | 1 (0) |
| `ichnotome` | ichnos + tome = track-cut | no | 0 |
| `ichnotaxis` | ichnos + taxis = track-ordering | no | 0 |
| `hodotaxis` | hodos + taxis = way-ordering | no | 0 |
| `aitiotaxis` | aitia + taxis = cause-ordering | no | 0 |
| `hodotrope` | hodos + tropos = way-turning | no | 0 |
| `aitiotrope` | aitia + tropos = cause-turning | no | 0 |
| `ichnogony` | ichnos + gonia = track-origin | no | 0 |
| `aitiogeny` | aitia + -geny = cause-origin | no | 0 |
| `nematropy` | nema + tropos = thread-turning | no | 0 |
| `hodonomy` / `ichnonomy` / `aitionomy` | hodos/ichnos/aitia + nomos = law/rule of the way/track/cause | no | 0 |
| `hodonym` | hodos + onyma = way-name (street name) | yes, obscure linguistics term | 0 |
| `ichnarch` | ichnos + arche = track-origin/ruler | no | 0 |
| `ichnolith` | ichnos + lithos = track-stone (fossil footprint) | yes-ish, rare | 1 (0) |
| `ichnotempo` | ichnos + tempus (hybrid) | no | 0 |
| `semitar` | semita (path) | near-word, noise | 10 repos (0) |
| `vestigodrome` | vestigium + dromos (hybrid) | no | 0 |
| `filonexus`, `causinexus` | filum/causa + nexus | no | 0 |
| `syndromos`, `synhodos`, `synichnos` | syn- + dromos/hodos/ichnos = together-course/way/track (synhodos ~ "synod") | syndromos obscure | 0-1 (0) |

Failed a hard filter: `chronoplex` and `filometer` and `sequiter` (Docker user taken), `hodochrone` (Docker org), `aitia`, `nemos` (also excluded earlier), `itinera` (.dev and Docker taken), `vestigium` (.dev registered).

## Round 10 best 8

1. **ichnonema**: ichnos (track) + nema (thread) = "track-thread": the trail you can follow as a single thread. Reads like a real biological term. All hard filters pass, npm free, 0 repos. 9 letters; slightly heavy "ich-" start.
2. **hodonema**: hodos (way) + nema (thread) = "way-thread", Ariadne's thread through the labyrinth of a workflow. Shorter and easier to say than ichnonema. All pass, 0 repos.
3. **aitionema**: aitia (cause) + nema (thread) = "cause-thread": the thread of causes that connects events. Says correlation and causality most precisely; domino flavour. All pass, 0 repos. Slightly harder to pronounce (ay-tee-o-NEE-ma).
4. **ichnodrome**: ichnos + dromos = "track-course", patterned on hippodrome/aerodrome, so it reads as a real word and sounds good as a CLI. All pass, 0 repos. 10 letters. Less thread/correlation meaning, more "the place where trails run".
5. **hodochron**: hodos + chronos = "way through time", directly about long-running journeys. All pass. Soft: close to the seismology term `hodochrone` (one 0-star repo) which blocks only its own Docker org, not this name.
6. **causiter**: causa + iter = "journey of causes" (Latin both sides, 8 letters, easy to type). All pass, 0 repos. Reads somewhat like "caustic/causeway", which is both a risk and a mnemonic.
7. **vestigifer**: vestigium + fer = "footprint-bearer": the thing that carries the footprints. Latin throughout; Hansel and Gretel trail flavour. All pass, 0 repos. 10 letters.
8. **aitiodrome**: aitia + dromos = "course of causes", the domino chain as a track. All pass, 0 repos. 10 letters, harder to spell than ichnodrome.

Runners-up: `ichnophore` (track-bearer), `mitodrome` (the thread's course), `stibonema` (trodden-path thread), `aitiochron` (cause-time), `hodonym` (a real, obscure word).

---

# Round 11 (Anglo/Norse compounds)

Owner direction: one fused word built from two Old English / Old Norse / Middle English roots (or anglicised forms), the way wayfarer, wheelwright or kenning-compounds are made. No "-trace", no modern English mashups. It should read like a plausible old word and evoke following a trail or thread of causes over time. Roots: wyrd (what comes to pass, fate), spor/spur (track), last (footprint), stig/sith (path/journey), fare, wend, thread, tide (time), spell (tale), -wright (maker), -ward, -ling, -fold, -stead, -mark, -ren (run). Everything from rounds 1-10 is excluded.

Method as Round 8: hard = `<name>.dev` free (Google RDAP 404) + Docker Hub user and org free (404); soft = GitHub repo-name hits (count, top hit, stars) and npm. Checked 2026-11-30. about 64 compounds probed; all but four listed (the four failures are below). Two shallow web searches on finalists found no devtools/observability product under any finalist name (only generic tracing listicles and unrelated "wyrd" games/calendar tools); not a trademark search. Roots: wyrd = fate/events that come to pass, spor/spur = track, last = footprint/track, stig = path (ON stigr), sith = journey (OE sith), leid = way (ON leid), ferd = journey (ON ferd), fare = go/journey, wend = go/turn, tide = time, spell = tale.

## Candidates passing all three hard filters (`.dev`, Docker user, Docker org free; npm free unless noted)

| Name | Roots / meaning | Repos |
|---|---|---|
| `wyrdwend` | wyrd + wend = the going of fate; events unfolding | 0 |
| `wyrdspor` | wyrd + spor = track of what comes to pass | 0 |
| `wyrdstead` | wyrd + stead = place where fate is recorded | 0 |
| `wyrdsith` | wyrd + sith = the journey of fate | 0 |
| `wyrdren` | wyrd + ren = fate's run | 0 |
| `wyrdmark` | wyrd + mark = fate-mark | 0 |
| `wyrdfold` | wyrd + fold | 1 (0 stars) |
| `wyrdling` | wyrd + ling = child of fate | 2 (0) |
| `wyrdwright` | wyrd + wright = fate-maker | 1 (0) |
| `wyrdway` | wyrd + way | 1 (etomarat/wyrdway, 2 stars) |
| `lastwyrd` | last (footprint) + wyrd = footprint-fate | 0 |
| `sporwyrd` | spor + wyrd | 0 |
| `tidewyrd` | tide + wyrd = fate over time | 0 |
| `spurfare` | spur + fare = track-journey (cf. wayfarer) | 0 |
| `spurwend` | spur + wend = go along the track | 0 |
| `spurward` | spur + ward = track-guardian / toward the track | 0 |
| `spurwright` | spur + wright = track-maker (cf. wheelwright) | 0 |
| `spurren` | spur + ren = track-run | 0 |
| `spurling` | spur + ling | 9 (0, noise: surname) |
| `lastfare` | last + fare = footprint-journey | 1 (0) |
| `laststead` | last + stead = footprint-place | 0 |
| `lastwright` | last + wright = footprint-maker (a "last" is also a cobbler's form) | 0 |
| `lastling` | last + ling | 1 (0) |
| `lastmark` | last + mark | 19 (0, noise) |
| `lastspell` | last + spell | 5 (0) |
| `lastward` | last + ward | 6 (0) |
| `stigfare` | stig (ON path) + fare = path-journey | 0 |
| `stigwend` | stig + wend | 0 |
| `stigspell` | stig + spell = path-tale | 0 |
| `leidwend` | leid (ON way) + wend | 0 |
| `ferdwend` | ferd (ON journey) + wend | 0 |
| `ferdspell` | ferd + spell = journey-tale | 0 |
| `sithspell` | sith (journey) + spell = journey-tale (cf. gospel/godspell) | 0 |
| `sithling` | sith + ling | 0 |
| `sithfold` | sith + fold | 0 |
| `tidesith` | tide + sith = time-journey | 0 |
| `tidespor` | tide + spor = time-track | 0 |
| `tidefare` | tide + fare = time-journey | 1 (0; tidefarer-codex) |
| `tidewend` | tide + wend = going with the tide/time | 0 |
| `tidewyrd` | see above | 0 |
| `tidling` | tide + ling | 0 |
| `tidefold` | tide + fold | 2 (0) |
| `tidespell` | tide + spell = time-tale | 1 (0) |
| `tidewick` | tide + wick (settlement) | 5 (0) |
| `slothwend` | sloth (ON slod, trail; cf. sleuth) + wend | 0 |
| `slodspell` | slod + spell = trail-tale | 0 |
| `slothmark` | sloth + mark | 4 (Slothmarks, 2 stars); "sloth" misreads as the animal |
| `spellwend` | spell + wend = the tale goes on | 0 |
| `spellfare` | spell + fare = tale-journey | 0 |
| `spellstead` | spell + stead = tale-place | 0 |
| `spellfold` | spell + fold | 2 (0) |
| `sporspell` | spor + spell = track-tale | 0 |
| `wendspell` | wend + spell | 0 |
| `wayspell` | way + spell = way-tale | 0 |
| `threadwend` | thread + wend = thread-going | 0 |
| `threadling` | thread + ling | 7 (Florob/threadlings, 5 stars) |
| `threadren` | thread + ren | 6 (0, noise) |
| `wendwright` | wend + wright = journey-maker | 0 |
| `stigspell` | see above | 0 |

Failed a hard filter: `spellwright`, `tidewright` (.dev registered; tidewright also has a 79-star repo), `wendling` (.dev registered), `lastren` (Docker user and org taken).

## Round 11 best 8

1. **spurfare**: spur (track) + fare (journey), shaped like wayfarer/seafarer: one who travels the track. 8 letters, easy to say and type. All hard filters pass, npm free, 0 repos. Closest to "reads like a real old word".
2. **wyrdwend**: wyrd (what comes to pass) + wend (go): events as they come to pass, one after another; also echoes "weird" and "wend your way". 8 letters. All pass, npm free, 0 repos.
3. **sithspell**: sith (journey) + spell (tale), patterned on godspell/gospel: the tale of a journey, the stitched story of a workflow. 9 letters. All pass, 0 repos. Slight "Sith" read in modern ears.
4. **spurwright**: spur (track) + wright (maker), like wheelwright/playwright: the maker of tracks. 10 letters. All pass, 0 repos.
5. **tidespor**: tide (time) + spor (track): the track left over time, which fits hours-to-days workflows. 8 letters, playful. All pass, 0 repos. Spor is the Scandinavian "spoor" cognate.
6. **stigfare**: ON stig (path) + fare: path-faring; short and CLI-friendly. All pass, 0 repos. Slight "stig/stigma" read.
7. **wyrdspor**: wyrd + spor: the track of what comes to pass, causality as a footprint trail. 8 letters. All pass, 0 repos.
8. **spellwend**: spell (tale) + wend (go): the tale wends on; storytelling flavour for stitching events into a tale. 9 letters. All pass, 0 repos.

Runners-up: `wayspell`, `lastwright`, `threadwend`, `tidefare`, `slodspell`. No finalist has any repo hit with stars; none has an npm package.

Before adopting any, register the `.dev`, check the GitHub org name, and run a trademark search (USPTO/EUIPO classes 9 and 42).

---

# Round 12 (modern Latinate & English)

Owner direction: modern-feeling names. No archaic Old English/Norse, no obscure Greek compounds, no "-trace" mashups, no "graph". Four styles, 12 candidates each. Method as Round 8: hard = `<name>.dev` free (Google RDAP 404) + Docker Hub user and org free (404) + no devtools/observability product clash; soft = GitHub repo-name hits (`gh api search/repositories`, name match; count, top hit, stars) and npm. Checked 2026-11-30. About 540 names were probed (about 400 failed the hard filters, mostly `.dev` registered or Docker taken: nexus, iter, cause, consequence, cascade, lineage, provenance, trajectory, sequence, annal, follower, pervade, sequela, seriatim, cascadia, domino-style words, etc.). Names from rounds 1-11 are excluded. Web searches (one per finalist group) found no devtools/observability product under any finalist name (results were generic observability listicles or unrelated near-names); not a trademark search. Every row passes both hard filters. npm is free unless marked.

Style note: real-word survivors are rare, so styles 1 and 3 lean on inflected or rarely-used forms (`ensues`, `lineally`, `causeways`) and are weaker brands than styles 2 and 4. Meaning guide: sequor = follow, causa = cause, via/pervius = way/passable, cursus = course, gradus = step, tractus = drawing out, peregrinus = traveller, ambulare = walk, postea = afterwards.

## Style 1: Latin word used as English

| Name | Meaning | Repos |
|---|---|---|
| `ensues` | English verb from Latin sequi: "follows as a result"; the product's job in one word | 40 (Ensues.Security, 2 stars) |
| `ambulant` | Walking about, moving from place to place (medical/legal English) | 208 (cwi-dis/ambulant 4 stars; mostly Spanish-language "ambulante") |
| `peregrinus` | Pilgrim, wanderer: a long journey over days | 69 (0 to 2 stars) |
| `postea` | "Afterwards": what happened next | 169 (Postea/CppRaytracer 2 stars; postease noise) |
| `viatic` | Of the road/journey (cf. viaticum, provisions for the road) | 509 (Spanish "viaticos" noise, 2 stars) |
| `exinde` | "From there, thence": cause to effect | not probed, low |
| `subinde` | "Repeatedly, one after another" | not probed, low |
| `consequens` | "Following, consequent" | not probed, low |
| `secutus` | "Having followed" (cf. sequitur) | not probed, low |
| `trahere` | "To draw, drag along" (root of trace/tract) | not probed, low |
| `indagator` | "Tracker, one who hunts a trail" (cf. indagate) | not probed, low |
| `currens` | "Running, flowing" | not probed, low |

## Style 2: Modern Latinate brand coinage

| Name | Roots / meaning | Repos |
|---|---|---|
| `causera` | causa + -era: the cause-er, maker of causal chains | 17 (railskipl/causera 1 star) |
| `pervia` | pervius, "passable, open way through" | 8 (PerViamInvenire 15 stars, a Minecraft mod, different spelling) |
| `sequo` | sequor, "I follow" | 1,539 but all "Sequoia" prefix hits (Sequoia-X 8.9k stars); the exact name is clear, though confusable with Sequoia |
| `causent` | causa + -ent (cf. sequent, agent) | 13 (causent 1 star; causentra 3 stars) |
| `cursera` | cursus + -era: course-er | 630, but "Coursera"/curseradio noise (curseradio 203 stars); near-clash with Coursera, avoid |
| `gradera` | gradus + -era: step by step | not probed |
| `tractio` | tractio, "drawing along" | not probed |
| `causio` | causa + -io | not probed |
| `chronera` | chronos + -era: time-er (Greek root, familiar) | not probed |
| `semitera` | semita, "footpath" + -era | not probed |
| `causara` | causa + -ara, variant of causera | not probed |
| `viatis` | via, "road" + -is | not probed |

## Style 3: Modern English word with Latin root (or light variant)

Plain words (consequence, trajectory, provenance, lineage, cascade, sequence, succession, nexus, aftermath) all fail: `.dev` registered and/or Docker taken. Only variants survive.

| Name | Meaning | npm | Repos |
|---|---|---|---|
| `itinerate` | Verb form of itinerary: to travel a route | Free | 25 (Itinerate 2 stars) |
| `causeways` | Raised paths across wet ground: connecting causes to effects | Free | 11 (nestauk/mapping-career-causeways 27 stars) |
| `lineally` | In direct line of descent (lineage, adverb) | Free | 1 (0 stars) |
| `throughlines` | The one narrative line through a story | Free | 11 (0 stars) |
| `procession` | Things following in order | Taken | 187 (4 stars, noise) |
| `successions` | One event after another | Free | 28 (1 star) |
| `journeyed` | A journey completed | Free | not probed |
| `sequels` | Each event a sequel to the last | Free | not probed |
| `trajectoria` | Trajectory with a brand ending | Free | not probed |
| `provenancer` | One who tracks provenance | Free | not probed |
| `thenceforward` | From that point onward | Free | not probed; 13 letters |
| `throughway` | Way through | Free | not probed |

## Style 4: Fused modern English words

| Name | Idea | npm | Repos |
|---|---|---|---|
| `pathfold` | A path folded into one view; stitched story | Free | 9 (kiharalab/PathFold 13 stars, protein folding) |
| `storythread` | One story threaded through events | Free | 10 (StorythreadStudio 9 stars) |
| `crumbfold` | Breadcrumbs gathered into one fold | Free | 0 |
| `causefold` | Cause chains folded into a single story | Free | 0 |
| `cluefold` | Clues folded together (cf. cluestring) | Free | 0 |
| `pathweave` | Paths woven together | Free | 133 (PathWeaver 127 and 63 stars, FRC/SillyTavern tools); avoid |
| `chainfold` | A causal chain folded into one record | Free | not probed |
| `threadfold` | Thread folded (hard filters also clear) | Free | not probed |
| `stitchpath` | Stitching events along a path | Free | not probed |
| `hopchain` | Hop by hop chain | Free | not probed |
| `beadchain` | Beads on a string (cf. Hansel and Gretel pebbles) | Free | not probed |
| `slowfold` | Slow plus fold: long-running | Free | not probed |

## Round 12 best 8 (2 per style)

1. Style 1, **ensues**: Latin sequi through English: "what follows". `.dev`, Docker user and org free, npm free. Soft: 40 repos, top hit 2 stars. Reads as a verb, so sentences like "ensues run" are awkward; minor.
2. Style 1, **peregrinus**: the wanderer/pilgrim, a long journey. All free, npm free. Soft: 69 repos, 0 to 2 stars. Long (10) and a bit formal. (`ambulant` is the runner-up: all free, 208 repos, 4 stars; less ownable.)
3. Style 2, **causera**: Latin causa with -era; meaning guessable. All free, npm free. Soft: 17 repos, top 1 star. Web search: nothing under this name (only Causr/Causia/Causaly near-names, which are different products).
4. Style 2, **pervia**: Latin "passable, a way through". All free, npm free. Soft: 8 repos; PerViamInvenire (15 stars, a mod, different name). Web search: nothing.
5. Style 3, **itinerate**: modern English word with Latin root (iter = journey), verb "to travel a route". All free, npm free. Soft: 25 repos, 2 stars. Web search: only generic itinerary software.
6. Style 3, **causeways**: causes linked to effects by raised paths. All free, npm free. Soft: 11 repos, top 27 stars (nestauk research mapping, unrelated). Web search: CausewayOne traffic software (different spelling, unrelated sector). Plural is awkward as a CLI.
7. Style 4, **crumbfold**: Hansel and Gretel crumbs folded into one story. All free, npm free, zero repos. Web search: nothing.
8. Style 4, **causefold** (or **pathfold**): causes folded into one record. All free, npm free, zero repos; web search found nothing. `pathfold` is the plainer alternative (9 repos, top 13 stars, protein folding, unrelated). Foldkit devtools exists but is a different name.

Overall view: `causera` and `crumbfold` are the best mix of modern feel, meaning, and clean soft checks; `ensues` is the most distinctive single word. Before adopting any, register the `.dev`, check the GitHub org name, and run a trademark search (USPTO/EUIPO classes 9 and 42).

---

# Round 13 (journey)

Owner direction: explore the theme of JOURNEY (voyage, odyssey, passage, pilgrimage, trek, expedition, itinerary, waypoints, milestones, route, transit, travelogue, logbook, passport stamps, journal, wayfinding, departures/arrivals, layover, relay/baton, caravan, nomad, compass, map pins, footsteps, road trip, odometer, ticket stubs, postcards, souvenir, there and back again, homeward, hero's journey, plus Hansel and Gretel, snail and domino flavours). Modern feel; no archaic Old English/Norse, no obscure Greek compounds, no "-trace", no "graph". Styles: Latin as English, modern Latinate coinage, modern English words, fused everyday words.

## Method

Two phases. (1) A brainstorm of 209 names across the sub-themes, probed without pre-filtering (names already in rounds 1-12 were dropped first: hearthward, itinera, logbook, odometer, trailbook, trailtale, wayfinder, wayledger, waypoint, and others). (2) Hard filters as Round 8: `<name>.dev` free (Google Registry RDAP 404), Docker Hub user AND org free (both 404; a 200 or 308 on either counts as taken), no devtools/observability product clash (web search on finalists). Soft: GitHub repo-name hits via `gh api search/repositories` (count, top hit, stars; run on every name that passed the hard filters and on the five Docker/.dev-only near-misses) and npm (registry 404 = free). Checked 2026-11-30. Web searches (4 grouped queries over the finalists) found no observability or devtools product under any of the finalist names; the only same-name items were consumer travel apps (TripStamp iOS app, Transita expat workspace, Odysya/Odys/Odessia travel or startup products). Not a trademark search.

Note: many single real words (voyage, odyssey, milestone, journal, souvenir, passport, postcard, wander, roundtrip, layover and more) are taken on `.dev` and/or Docker. Survivors are mostly fused or lightly coined forms. Repo counts are noisy for short or common-substring names (journa matches GitJournal, departa matches Spanish repos).

## Full brainstorm with filter status

| Name | Sub-theme | Status | .dev | Docker | npm | GitHub repos (soft) |
|---|---|---|---|---|---|---|
| `caminar` | walk (Spanish/Latin camino) | PASS | free | free | free | 207 (XxpichoclesxX/caminar-herido, 2 stars) |
| `caravanly` | caravan | PASS | free | free | free | 0 |
| `cardpost` | postcards | PASS | free | free | free | 18 (Luminousail/CardPoster, 2 stars) |
| `compasa` | compass | PASS | free | free | free | 29 (CompaSat/CompaSat, 1 stars) |
| `departa` | departures | PASS | free | free | free | 3006 (mgaitan/departamentos_argentina, 64 stars) |
| `farebook` | ticket stubs | PASS | free | free | free | 16 (roglau/faREbook, 0 stars) |
| `farestub` | ticket stubs | PASS | free | free | free | 0 |
| `footlog` | footsteps+log | PASS | free | free | free | 23 (Daron976/Footlog, 2 stars) |
| `footsteps` | footsteps | PASS | free | free | free | 461 (Wattenberger/footsteps-vscode, 301 stars) |
| `heroway` | hero's journey | PASS | free | free | free | 119 (herowaybrasil/heroway-js4gamers, 11 stars) |
| `homewards` | homeward | PASS | free | free | free | 11 (homewards/homewards.github.io, 0 stars) |
| `hopbook` | hops | PASS | free | free | free | 4 (e-luck/hopbook-chapter7-sample, 1 stars) |
| `hopmark` | hops | PASS | free | free | free | 5 (Renaaa189/Hopmark, 1 stars) |
| `journa` | journal | PASS | free | free | free | 123269 (GitJournal/GitJournal, 4253 stars) |
| `journeo` | journey | PASS | free | free | free | 56 (PetrVorlos35/Journeo, 2 stars) |
| `journeyline` | journey | PASS | free | free | free | 7 (collins100/journeyline, 0 stars) |
| `journeywise` | journey | PASS | free | free | free | 18 (cherryontech/JourneyWise, 1 stars) |
| `lapbook` | journey words | PASS | free | free | free | 72 (MorningAppLabs/LapBook, 2 stars) |
| `laybook` | layover | PASS | free | free | free | 1 (Harshiniinturii-u/Ansible-pLaybooks, 0 stars) |
| `layby` | layover | PASS | free | free | free | 38 (gonnabeafreeman/Layby, 75 stars) |
| `laymark` | layover | PASS | free | free | free | 3 (lucent-mc/laymark, 0 stars) |
| `legline` | footsteps | PASS | free | free | free | 0 |
| `leglog` | footsteps+log | PASS | free | free | free | 3 (legnoh/leglog, 1 stars) |
| `logleaf` | journey words | PASS | free | free | free | 5 (txoxu/LogLeaf, 0 stars) |
| `logtrek` | trek | PASS | free | free | taken | 1 (TenforwardAB/logtrek, 1 stars) |
| `milemark` | milestones | PASS | free | free | free | 66 (anon-public/MileMark, 1 stars) |
| `mileposts` | milestones | PASS | free | free | free | 5 (taoeffect/mileposts, 11 stars) |
| `milestamp` | milestones+stamp | PASS | free | free | free | 3 (vramprasad/milestamp, 0 stars) |
| `odomo` | odometer | PASS | free | free | free | 71 (enzo-mourany/Odomo, 2 stars) |
| `odyssa` | odyssey (coinage) | PASS | free | free | free | 25 (Jyok1m/odyssai-core, 1 stars) |
| `odyssy` | odyssey | PASS | free | free | free | 61 (odyssy-automaton/pocket-moloch, 22 stars) |
| `passagen` | passage | PASS | free | free | free | 1032 (GabrielRF/PromoPassagens, 5 stars) |
| `passagio` | passage (Italian) | PASS | free | free | free | 5 (silviaarnoldi/passagio, 0 stars) |
| `passtamp` | passport stamps | PASS | free | free | free | 0 |
| `pathbook` | path+book | PASS | free | free | free | 20 (ha0924/PathBook, 3 stars) |
| `pathlog` | path+log | PASS | free | free | free | 54 (eugenpirogoff/pathlogger, 59 stars) |
| `pathstamp` | passport stamps | PASS | free | free | free | 0 |
| `paxtrip` | road trip | PASS | free | free | free | 3 (paxtrip/financial_advisor, 0 stars) |
| `pinpath` | map pins | PASS | free | free | free | 17 (SyNUM-lab/PinPath, 9 stars) |
| `postcarda` | postcards | PASS | free | free | free | 149 (thaliproject/postcardapp, 22 stars) |
| `postmarks` | postcards | PASS | free | free | free | 18 (ckolderup/postmarks, 547 stars) |
| `slowpost` | snail | PASS | free | free | taken | 21 (robennals/slowpost, 3 stars) |
| `sojourna` | sojourn | PASS | free | free | free | 9 (sojournalists/sojournal, 0 stars) |
| `stampbook` | passport stamps | PASS | free | free | free | 32 (ducdat0507/stampbook-ext, 5 stars) |
| `stampcard` | passport stamps | PASS | free | free | free | 62 (AbmMultimedia/BA-StampCard, 1 stars) |
| `stampline` | passport stamps | PASS | free | free | free | 1 (Technaturally/stamplines, 0 stars) |
| `stopby` | layover | PASS | free | free | free | 19 (rmredder/StopBy, 2 stars) |
| `stubbook` | ticket stubs | PASS | free | free | free | 2 (brandon-lai/stubbook, 0 stars) |
| `stubtrail` | ticket stubs | PASS | free | free | free | 0 |
| `thereback` | there and back | PASS | free | free | free | 0 |
| `ticketstub` | ticket stubs | PASS | free | free | free | 6 (drkwjhnsn/TicketStub, 0 stars) |
| `trailog` | journey words | PASS | free | free | free | 19 (YingCeci/Trailogy, 3 stars) |
| `transita` | transit | PASS | free | free | free | 463 (Katalyst6/CSL.TransitAddonMod, 41 stars) |
| `transitly` | transit | PASS | free | free | free | 15 (neels22/Transitly, 1 stars) |
| `trekfile` | trek | PASS | free | free | free | 1 (johnoneill-tech/TrekFiles, 0 stars) |
| `trekr` | trek | PASS | free | free | free | 208 (twostraws/Trekr, 58 stars) |
| `trekthread` | trek | PASS | free | free | free | 0 |
| `trekway` | trek | PASS | free | free | free | 5 (ghorela3ishan/trekway, 0 stars) |
| `tripcard` | road trip | PASS | free | free | free | 42 (Sijie-Yang/TripCard, 72 stars) |
| `tripkeep` | road trip | PASS | free | free | free | 15 (zgfpeter/tripkeep, 1 stars) |
| `tripledger` | road trip | PASS | free | free | free | 77 (sahilwaradkar/tripledger, 1 stars) |
| `tripmeter` | odometer | PASS | free | free | free | 31 (WouterDX/TripMeter, 1 stars) |
| `tripnote` | road trip | PASS | free | free | free | 83 (chirag412vijayvergiya/TRIPNOTE, 4 stars) |
| `tripsheet` | road trip | PASS | free | free | free | 47 (ranjithstar256/Tripsheet, 1 stars) |
| `tripstamp` | passport stamps | PASS | free | free | free | 5 (96-chu/tripstamp, 0 stars) |
| `tripthread` | road trip | PASS | free | free | free | 10 (matthewkada/TripThread, 0 stars) |
| `tripwell` | road trip | PASS | free | free | free | 20 (OzodbekShodiboyev/TripWell, 2 stars) |
| `tripwork` | road trip | PASS | free | free | free | 15 (helping-ai-workflow/tripwork, 4 stars) |
| `viatik` | Latin traveller | PASS | free | free | free | 41 (JoseaSosa24/viatikgu, 1 stars) |
| `viatora` | Latin traveller | PASS | free | free | free | 16 (axtrough/Viatora, 1 stars) |
| `voyagelog` | voyage+log | PASS | free | free | free | 15 (ronitbhatia/voyagelog, 0 stars) |
| `vyaj` | voyage (coinage) | PASS | free | free | free | 23 (anima-regem/Vyajan, 4 stars) |
| `wayly` | wayfinding | PASS | free | free | free | 34 (waylyrics/waylyrics, 274 stars) |
| `waynote` | wayfinding | PASS | free | free | free | 16 (mryll/waynote, 20 stars) |
| `wayposts` | waypoints | PASS | free | free | free | 1 (marcioecom/wayposts, 0 stars) |
| `waystamp` | passport stamps | PASS | free | free | free |  |
| `wayticket` | tickets | PASS | free | free | free | 1 (tatanaerko927-commits/WayTicket, 0 stars) |
| `batonpass` | relay | FAIL .dev only | taken | free | free | 15 (wuest/batonpass, 4 stars) |
| `footfall` | footsteps | FAIL .dev only | taken | free | taken |  |
| `journo` | journal | FAIL .dev only | taken | free | taken |  |
| `milepost` | milestones | FAIL .dev only | taken | free | taken |  |
| `odysse` | odyssey | FAIL .dev only | taken | free | free |  |
| `passmark` | passport stamps | FAIL .dev only | taken | free | taken |  |
| `pinroute` | map pins | FAIL .dev only | taken | free | taken |  |
| `polaris` | compass | FAIL .dev only | taken | free | taken |  |
| `postmark` | postcards | FAIL .dev only | taken | free | taken |  |
| `questbook` | hero's journey | FAIL .dev only | taken | free | taken |  |
| `relaya` | relay | FAIL .dev only | taken | free | free |  |
| `snailpost` | snail | FAIL .dev only | taken | free | free | 2 (cyzeng29/snailpost, 0 stars) |
| `stepbook` | journey words | FAIL .dev only | taken | free | free |  |
| `stopover` | layover | FAIL .dev only | taken | free | free |  |
| `tollgate` | journey words | FAIL .dev only | taken | free | taken |  |
| `trailmark` | journey words | FAIL .dev only | taken | free | taken |  |
| `tramp` | wander | FAIL .dev only | taken | free | taken |  |
| `travelog` | travelogue | FAIL .dev only | taken | free | taken |  |
| `traversa` | route | FAIL .dev only | taken | free | free |  |
| `trekly` | trek | FAIL .dev only | taken | free | free |  |
| `voyage` | voyage | FAIL .dev only | taken | free | taken |  |
| `voyagr` | voyage | FAIL .dev only | taken | free | free |  |
| `voyara` | voyage (coinage) | FAIL .dev only | taken | free | free |  |
| `wayfile` | wayfinding | FAIL .dev only | taken | free | taken |  |
| `wayfold` | wayfinding | FAIL .dev only | taken | free | free |  |
| `ambula` | wander (Latin) | FAIL Docker only | free | taken | taken |  |
| `backhome` | homeward | FAIL Docker only | free | taken | free |  |
| `caravan` | caravan | FAIL Docker only | free | taken | taken |  |
| `expedita` | expedition | FAIL Docker only | free | taken | free |  |
| `footpath` | footsteps | FAIL Docker only | free | taken | free |  |
| `footprints` | footsteps | FAIL Docker only | free | taken | taken |  |
| `homebound` | homeward | FAIL Docker only | free | taken | free |  |
| `iteris` | itinerary (Latin iter) | FAIL Docker only | free | taken | free |  |
| `journeyer` | journey | FAIL Docker only | free | taken | free |  |
| `mappin` | map pins | FAIL Docker only | free | taken | free |  |
| `mileage` | odometer | FAIL Docker only | free | taken | taken |  |
| `passagier` | passage | FAIL Docker only | free | taken | free |  |
| `passaje` | passage | FAIL Docker only | free | taken | free |  |
| `peregra` | pilgrimage | FAIL Docker only | free | taken | free |  |
| `pilgrima` | pilgrimage | FAIL Docker only | free | taken | free |  |
| `redita` | return | FAIL Docker only | free | taken | free |  |
| `reditus` | return (Latin) | FAIL Docker only | free | taken | free |  |
| `souvenir` | souvenir | FAIL Docker only | free | taken | taken | 1777 (GuerillaStudio/souvenir, 21 stars) |
| `tourist` | travel | FAIL Docker only | free | taken | taken |  |
| `transito` | transit | FAIL Docker only | free | taken | taken |  |
| `trekka` | trek | FAIL Docker only | free | taken | free |  |
| `trekmark` | trek | FAIL Docker only | free | taken | free |  |
| `tripwise` | road trip | FAIL Docker only | free | taken | free |  |
| `vyage` | voyage (coinage) | FAIL Docker only | free | taken | free | 6 (Quantumben/vyage, 0 stars) |
| `wayhome` | homeward | FAIL Docker only | free | taken | free | 133 (wayhome25 site, 55 stars) |
| `ambit` | wander | FAIL both | taken | taken | taken |  |
| `arrival` | arrivals | FAIL both | taken | taken | taken |  |
| `arrivo` | arrivals | FAIL both | taken | taken | free |  |
| `baton` | relay | FAIL both | taken | taken | taken |  |
| `batona` | relay | FAIL both | taken | taken | free |  |
| `camino` | pilgrimage | FAIL both | taken | taken | taken |  |
| `caravana` | caravan | FAIL both | taken | taken | free |  |
| `caravela` | caravan | FAIL both | taken | taken | free |  |
| `compas` | compass | FAIL both | taken | taken | taken |  |
| `compasso` | compass | FAIL both | taken | taken | taken |  |
| `epos` | journey words | FAIL both | taken | taken | taken |  |
| `expedia` | expedition | FAIL both | taken | taken | taken |  |
| `gadabout` | wander | FAIL both | taken | taken | free |  |
| `handoff` | relay | FAIL both | taken | taken | taken |  |
| `handover` | relay | FAIL both | taken | taken | taken |  |
| `homeward` | homeward | FAIL both | taken | taken | taken |  |
| `homeway` | homeward | FAIL both | taken | taken | free |  |
| `itera` | itinerary | FAIL both | taken | taken | taken |  |
| `itero` | itinerary | FAIL both | taken | taken | taken |  |
| `iterum` | itinerary (Latin) | FAIL both | taken | taken | taken |  |
| `itinerant` | itinerary | FAIL both | taken | taken | taken |  |
| `journal` | journal | FAIL both | taken | taken | taken |  |
| `journeyman` | journey | FAIL both | taken | taken | taken |  |
| `journi` | journey | FAIL both | taken | taken | taken |  |
| `lading` | journey words | FAIL both | taken | taken | taken |  |
| `layover` | layover | FAIL both | taken | taken | taken |  |
| `longhaul` | journey words | FAIL both | taken | taken | free |  |
| `manifesto` | journey words | FAIL both | taken | taken | taken |  |
| `meander` | wander | FAIL both | taken | taken | taken |  |
| `milestone` | milestones | FAIL both | taken | taken | taken |  |
| `monomyth` | hero's journey | FAIL both | taken | taken | free |  |
| `nomada` | nomad | FAIL both | taken | taken | taken |  |
| `nomadic` | nomad | FAIL both | taken | taken | taken |  |
| `nostos` | journey words | FAIL both | taken | taken | taken |  |
| `passport` | passport stamps | FAIL both | taken | taken | taken |  |
| `pathfinder` | wayfinding | FAIL both | taken | taken | taken |  |
| `peregrin` | journey words | FAIL both | taken | taken | free |  |
| `peregrine` | pilgrimage | FAIL both | taken | taken | taken |  |
| `postcard` | postcards | FAIL both | taken | taken | taken |  |
| `questline` | hero's journey | FAIL both | taken | taken | taken |  |
| `questlog` | hero's journey | FAIL both | taken | taken | free |  |
| `ramble` | wander | FAIL both | taken | taken | taken |  |
| `rambler` | wander | FAIL both | taken | taken | taken |  |
| `redux` | journey words | FAIL both | taken | taken | taken |  |
| `roadtrip` | road trip | FAIL both | taken | taken | taken |  |
| `roamer` | wander | FAIL both | taken | taken | taken |  |
| `roamly` | wander | FAIL both | taken | taken | taken |  |
| `roundtrip` | road trip | FAIL both | taken | taken | taken |  |
| `routa` | route | FAIL both | taken | taken | taken |  |
| `routine` | route | FAIL both | taken | taken | taken |  |
| `safar` | journey (Arabic) | FAIL both | taken | taken | free |  |
| `safara` | journey (Arabic) | FAIL both | taken | taken | free |  |
| `saunter` | wander | FAIL both | taken | taken | taken |  |
| `sherpa` | trek | FAIL both | taken | taken | taken |  |
| `snailmail` | snail | FAIL both | taken | taken | taken |  |
| `sojourn` | sojourn | FAIL both | taken | taken | taken |  |
| `stepwise` | journey words | FAIL both | taken | taken | taken |  |
| `trailhead` | journey words | FAIL both | taken | taken | taken |  |
| `travelogue` | travelogue | FAIL both | taken | taken | taken |  |
| `traverse` | route | FAIL both | taken | taken | taken |  |
| `tripa` | road trip | FAIL both | taken | taken | taken |  |
| `tripline` | road trip | FAIL both | taken | taken | taken |  |
| `tripster` | road trip | FAIL both | taken | taken | free |  |
| `vagabond` | wander | FAIL both | taken | taken | taken |  |
| `viae` | Latin way | FAIL both | taken | taken | taken |  |
| `viator` | Latin traveller | FAIL both | taken | taken | taken |  |
| `voyager` | voyage | FAIL both | taken | taken | taken |  |
| `voyant` | voyage | FAIL both | taken | taken | taken |  |
| `voyo` | journey words | FAIL both | taken | taken | taken |  |
| `wander` | wander | FAIL both | taken | taken | taken |  |
| `wanderly` | wander | FAIL both | taken | taken | free |  |
| `wayfare` | wayfinding | FAIL both | taken | taken | taken |  |
| `wayfarer` | wayfinding | FAIL both | taken | taken | taken |  |
| `wayline` | wayfinding | FAIL both | taken | taken | taken |  |
| `waylog` | journey words | FAIL both | taken | taken | free |  |
| `waymark` | waypoints | FAIL both | taken | taken | taken |  |
| `wayo` | wayfinding | FAIL both | taken | taken | taken |  |
| `wayra` | wayfinding | FAIL both | taken | taken | free |  |
| `waystation` | layover | FAIL both | taken | taken | free |  |
| `waystone` | waypoints | FAIL both | taken | taken | taken |  |
| `wayward` | wayfinding | FAIL both | taken | taken | taken |  |
| `yatra` | journey (Sanskrit) | FAIL both | taken | taken | taken |  |

Status key: PASS = `.dev` free and Docker user and org free. "FAIL .dev only" = Docker free but `.dev` registered. "FAIL Docker only" = `.dev` free but a Docker user or org exists. GitHub column is blank for names that failed a hard filter unless shown in the near-miss list below, and for `waystamp` (passed late, not searched; npm free).

## Round 13 best 8 (all pass both hard filters; npm free for all)

1. **odyssa**: coined from odyssey (Vercel/Prisma shape, 6 letters): the long way home, every run an odyssey. Soft: 25 repos, top 1 star (odyssai-core). Web search: nothing under this name (Odysya, Odys, Odessia are different products).
2. **passagio**: Italian "passage" used as a brand: a request passing through many places. 8 letters, easy to say. Soft: 5 repos, top 0 stars. Web search: no software product found.
3. **caminar**: Spanish "to walk" (Latin camino/caminus): the walk, the Camino pilgrimage. 7 letters. Soft: 207 repos but all Spanish-language noise, top 2 stars. Web search: nothing.
4. **tripmeter**: the resettable trip counter on a dashboard (odometer family); each trace starts, counts, ends. Fused everyday words, 9 letters. Soft: 31 repos, top 1 star (TripMeter). Web search: nothing.
5. **pathstamp**: the passport stamp at every waypoint along one request's path. 9 letters. Soft: zero repos. Web search: nothing under this name (TripStamp, a travel iOS app, is a near-name; `tripstamp` itself also passes hard filters).
6. **hopmark**: a mark at each hop of the journey. 7 letters, short and punchy. Soft: 5 repos, top 1 star. Web search: nothing.
7. **layby**: the road-side pull-in where a long journey pauses, which is what a workflow waiting days does. 5 letters, real English word. Soft: 38 repos, top 75 stars (gonnabeafreeman/Layby, unrelated); "layby" is also a UK/AU retail term for layaway. Web search: nothing devtools-related.
8. **stampbook**: the passport you collect stamps in; a trace is the stamped book of one journey. 9 letters. Soft: 32 repos, top 5 stars (ducdat0507/stampbook-ext). Web search: travel and stamp-collecting apps only.

Runners-up that also pass: `transita` (transit, 7; 463 repos, top 41 stars, a mod), `compasa`, `viatora` (Latin traveller), `sojourna`, `farestub`, `ticketstub`, `tripnote`, `waynote` (top 20 stars), `pinpath` (9 stars), `homewards`, `journeo`, `milestamp` (0 repos), `stubtrail` (0 repos), `trekthread` (0 repos).

Weak despite passing: `journa` (GitJournal, 4k stars, noise), `footsteps` (a 301-star VS Code extension), `postmarks` (547-star Glitch app), `wayly` (waylyrics, 274 stars).

## Best 5 that fail only `.dev` or Docker (worth a variant?)

| Name | Story | Fails | Soft |
|---|---|---|---|
| `snailpost` | Snail mail: the slow letter that arrives days later, the long-running workflow | `.dev` taken (Docker free, npm free) | 2 repos, 0 stars; nicest story, playful |
| `batonpass` | Relay baton handed from system to system | `.dev` taken (Docker free, npm free) | 15 repos, top 4 stars |
| `vyage` | Voyage, Vercel-style respelling (5 letters) | Docker taken (`.dev` free, npm free) | 6 repos, 0 stars; a variant like `vyage.app` or a Docker org `getvyage` would be needed |
| `souvenir` | The keepsake of a journey: the trace you take home | Docker user and org taken (`.dev` free; npm taken) | 1,777 repos, top 21 stars; real word, may be a dormant Docker account worth checking |
| `wayhome` | Hansel and Gretel's way home | Docker taken (`.dev` free, npm free) | 133 repos, top 55 stars (a personal site) |

Other near-misses: Docker free but `.dev` taken: `voyage` (also Voyage AI is a real devtools-adjacent company, so avoid), `voyara`, `voyagr`, `relaya`, `stopover`, `travelog`, `polaris` (Shopify Polaris clash), `postmark` (email API clash), `questbook`, `tollgate`, `wayfold`, `stepbook`. `.dev` free but Docker taken: `mileage`, `footpath`, `journeyer`, `iteris`, `passaje`, `tripwise`, `trekmark`, `expedita`, `tourist`.

Before adopting any, register the `.dev`, check the GitHub org name, and run a trademark search (USPTO/EUIPO classes 9 and 42).
