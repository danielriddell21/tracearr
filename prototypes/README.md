# Prototypes

These are throwaway prototypes for the open decisions in `docs/design/decisions.md`: D4 correlation
model, D5 long-span strategy, D6 source-definition DSL and D7 network capture. Several run in
parallel, and all are judged on the same fixtures and the same scorecard (D10).

```
prototypes/
  README.md            this file: the rules
  SCORECARD.md         template every RESULTS.md fills in
  fixtures/            shared scenarios a–h, plus the Go loader and the proposed Event contract (own module)
    scenarios/<name>/  events.json, expected.json, expected.md
    contract.md/.go    PROPOSED normalised event (definition → correlation seam)
    replay/            HTTP replayer (own module)
    gen/               generator for the fixtures (python3)
  backends/            docker compose: Tempo + Jaeger, and QUERY.md
  <name>/              one prototype per directory (own module)
```

## Rules

1. **Self-contained module.** Each prototype lives in `prototypes/<name>/` and has its own `go.mod`
   with `go 1.27.1`. Use a module path such as `github.com/danielriddell21/tracearr/prototypes/<name>`.
2. **No imports of the repo's `internal/` or `cmd/`.** Copy what you need, and say what you copied.
   Don't modify `internal/`, `cmd/` or the root `go.mod`.
3. **The shared fixtures are the only fixtures that count.** You may depend on `prototypes/fixtures`
   through a replace directive:
   ```
   require github.com/danielriddell21/tracearr/prototypes/fixtures v0.0.0
   replace github.com/danielriddell21/tracearr/prototypes/fixtures => ../fixtures
   ```
   You may also copy `contract.go` and `scenario.go`. **Don't edit the shared fixtures** to make
   your prototype pass. If a fixture is wrong, say so in RESULTS.md and tell the coordinator.
4. **`go test ./...` runs the fixtures.** In your prototype dir it must replay every applicable
   scenario (a–h) through your code and assert the result against `expected.json`: span count, names,
   parents, start/end from the events' `at`, required attrs, status, links and dropped events.
   Restart scenario (d) must restart for real, as a new engine instance on the same on-disk state.
   Use an in-memory span exporter (for example `tracetest.InMemoryExporter`) for assertions. Tests
   must not need Docker or the network.
5. **Backend checks are separate and manual or opt-in.** Docker is available, and the images
   `grafana/tempo:latest` and `jaegertracing/jaeger:latest` are already pulled. Start them with
   `docker compose -f prototypes/backends/docker-compose.yaml up -d`, export over OTLP (ports in
   `backends/QUERY.md`), record what both UIs/APIs show, then `down -v`. Gate any test that needs them
   behind an env var, for example `PROTO_BACKENDS=1`. Several prototypes share these containers, so
   use a distinct `service.name` (`proto-<name>`) and don't `down` them while another agent might be
   using them. When in doubt, run your own copy with `-p proto-<name>` and different host ports.
6. **Write `RESULTS.md`** from `SCORECARD.md`, with every section filled in. Anything you didn't
   verify is marked **unverified**.
7. **Code quality: throwaway, but honest.** Hacks, missing error handling and hard-coded paths are
   fine. Faked results are not. That includes skipped assertions passed off as passes, special-casing
   fixture IDs, and peeking at `expected.json` to generate output. If something only works for one
   fixture, say so.
8. **Time comes from the fixture.** Use each event's `at` as the event time by injecting a clock.
   Never use `time.Now()` for span timestamps in tests. Over HTTP, `fixtures/replay` sends the
   source time as `X-Fixture-At`.
9. Keep binaries and large artefacts out of git. Screenshots under `prototypes/<name>/img/` are fine.
   Don't commit; the coordinator does.

## Useful commands

```sh
cd prototypes/fixtures && go test ./...                        # validate fixtures (JSON, refs, HMACs)
cd prototypes/fixtures/replay && go run . -scenario arr-movie-happy -target http://localhost:8080 -speed 3600
go run . -scenario arr-restart-midflow -target http://localhost:8080 -on-control 'kill -TERM $(cat /tmp/proto.pid); ./start.sh'
python3 prototypes/fixtures/gen/gen_fixtures.py                # regenerate fixtures (coordinator only)
```

## Things the fixtures already revealed

See `fixtures/README.md`, "Divergences from today's code". Points 1–3 are likely real bugs in
`internal/source` and `scripts/nzbget`.
