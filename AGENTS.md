# Agent guidance

Shared guidance for coding agents working in this repository.

## What this is

Zoomies is a self-hosted GitHub Actions runner fleet controller: one Go binary
that watches for queued jobs, starts an ephemeral runner container per job, and
destroys it when the job finishes. SQLite for state, a Svelte 5 UI embedded with
`go:embed`, no Kubernetes and no database server.

`cmd/zoomies` is the only binary. It is the controller (`zoomies controller`),
the agent (`zoomies agent`), the installer (`zoomies init`) and the CLI, chosen
by subcommand. On a single VM the controller runs an agent inside itself, so the
whole system is one process and one SQLite file.

Read [docs/architecture.md](docs/architecture.md) before changing anything
structural; it explains the shape and the reasons for it.

## Commands

```sh
make build-nogui   # build without rebuilding the UI (the fast inner loop)
make build         # build the UI and embed it (needs npm)
make test          # go test -race -count=1 ./...
make bench         # the benchmarks, six runs each; compare two runs with benchstat (BENCH, BENCH_PKGS, BENCH_COUNT narrow it)
make lint          # go vet, gofmt check, staticcheck if present, UI lint
make fmt           # gofmt + prettier
make dev           # controller with auth off, on :8080, for UI work
make ui-dev        # Vite dev server proxying /api to that controller
make test-unit     # the UI's unit tests: no browser, a few seconds
make test-ui       # Playwright against a real built binary
make openapi       # regenerate both copies of api/openapi.yaml: the embedded Go source and the UI's TypeScript client
make screenshots   # recapture docs/screenshots from the real UI, both themes (needs Pillow)
```

`go build ./...` fails on a clean checkout: `internal/api` embeds
`internal/api/webdist`, which is a build product. Run `make build-nogui` once,
it writes a placeholder, before any plain Go command (`go build`, `go vet`,
`go test`) that compiles that package. The `make` targets that run Go (`test`,
`test-short`, `bench`, `cover`, `lint`, `generate`) write the placeholder
themselves, and never over a real UI build. CI does the same thing as its first
step.

Go 1.27.5 or later (`go.mod` sets the floor; CI builds with 1.27.5), Node 22 or
later. Node is a build-time dependency only; the shipped binary is
self-contained and static (`CGO_ENABLED=0`, pure-Go SQLite).

Run a single test with `go test -run TestName ./internal/pkg/`. `make test-e2e`
needs real GitHub credentials and skips itself without them.

A change made for speed is held to a number: run `make bench` before and after
(on an otherwise idle machine, once per package, `tee`d to files) and put the
`benchstat` comparison in the commit message. `CONTRIBUTING.md` has the
commands. A benchmark checks that its scenario is the one its name describes
before it times anything; keep that when adding one.

## Read before working in

This file holds only the rules every change needs. The rest loads when the work
reaches it: a scoped `AGENTS.md` beside the code (its `CLAUDE.md` imports it, so
Claude Code loads it on entering the folder), or a file under `docs/agents/`
that is read on demand.

| Working in | Read first |
| --- | --- |
| any package under `internal/` or `cmd/` | [`docs/agents/package-boundaries.md`](docs/agents/package-boundaries.md): the import rules and the tests that hold them, and the invariants (agents dial out, webhooks arrive out of order, every `*.updated` event is the `GET` shape) |
| a new top-level directory or `internal/` package | [`docs/agents/layout.md`](docs/agents/layout.md): the contributor's map, which a test holds to the tree |
| `internal/store` | [`internal/store/AGENTS.md`](internal/store/AGENTS.md): one writer, the runner state machine, sentinel errors, IDs. |
| `internal/config` | [`internal/config/AGENTS.md`](internal/config/AGENTS.md): configuration: settings live in the database. |
| `web/` | [`web/AGENTS.md`](web/AGENTS.md): the UI: tokens, status colours, no new libraries. |
| `internal/hosttune`, host health | [`internal/hosttune/AGENTS.md`](internal/hosttune/AGENTS.md): host health and tuning: consent, never tune from an upgrade, never restart Docker under work. |
| `.github/` | [`.github/AGENTS.md`](.github/AGENTS.md): "Things CI will fail you on": the files CI diffs against their sources. |

## Dependencies

Every dependency carries a one-line justification in
[docs/dependencies.md](docs/dependencies.md), and that is enforced by review.
Before adding one: could the standard library or fifty lines of our own do it?
Is it maintained? What does it pull in transitively? What does it cost against
the shell budget if it ships to the browser? Then add the row, in the same
voice, *why*, not *what*.

Some omissions are deliberate and documented there, notably
`github.com/docker/docker` (the hand-rolled Engine API client in
`internal/backend/dockerapi.go` is a few hundred lines and gets Podman almost
free, because `podman.sock` speaks the same protocol).

## Testing

Table-driven and standard-library `testing` throughout; no assertion framework.
Tests use `:memory:` SQLite stores, injected clocks (`store.Options.Now`), and
the fake GitHub in `internal/github/fake.go` rather than network calls. Helper
constructors take `t` and call `t.Helper()` / `t.Cleanup`. Coverage is broad
(roughly one test file for every source file) so a new behaviour is expected to
arrive with one.

Test names are sentences about the behaviour, not the method
(`TestOpenCreatesTheDatabaseDirectory`), and a test often carries a comment
explaining *why the behaviour matters*, not what the code does.

## Voice

The prose in this repository (comments, docs, error messages, commit messages)
has a consistent voice, and matching it is part of a change looking finished.

* **British spelling** in prose: *behaviour*, *authorisation*, *organisation*,
  *utilisation*, *licence*. (JSON field names mirroring GitHub's API stay
  American: `organization` in a webhook payload is correct as-is.)
* **Comments explain why, not what.** The interesting ones name the failure mode
  being designed out, or the trade-off taken. Follow that; do not narrate code.
* **Error and warning messages are written for a person to act on.** An operator
  who gets a 403 should be told which role they are missing. Findings say what
  to change; API errors carry a human message and a stable code.
* **No em dashes.** Do not write `—` anywhere in this repository: prose,
  docs, comments, error messages, UI strings, commit messages or pull request
  text. Use a comma, a colon, a semicolon or parentheses, or split the sentence.
  Do not use `--` as a stand-in either. `internal/docs/no_em_dash_test.go`
  fails the build on a spaced em dash, and `internal/docs/double_hyphen_test.go`
  on a file that gains a spaced `--`. Older code comments still carry about six
  thousand of the latter, and they go as their lines are rewritten, not in one
  sweep that would bury every file's history. The one exception is the UI's
  placeholder for an absent value, which is two hyphens: write it as `NO_VALUE`
  from `web/src/lib/format.ts`, never as a dash of your own;
  `web/unit/absent-value.test.ts` guards it.
* **Diagrams are Mermaid**, in a `mermaid` fenced block beside the prose they
  explain, never ASCII art. The site renders them (`mkdocs.yml` registers the
  fence) and so does GitHub, so a diagram lives in the Markdown it belongs to and
  there is no exported image to go stale. Do not colour one by hand: Material
  themes it for light and dark, and a hard-coded fill is wrong in one of them.
* **Commit messages are imperative sentences in plain prose**, sentence case, no
  Conventional Commits prefix: *"Say why a pool has no host, and let a host say
  it can run again"*, *"Make both halves of 'no capacity' something an operator
  can do"*.

## Instruction hierarchy

`AGENTS.md` contains shared engineering guidance. Claude imports it through
`CLAUDE.md`. Scoped `AGENTS.md` files add detail beside the code; their Claude
wrappers import the same rules. Fix contradictions rather than relying on load
order. Keep entry points concise and put retrieval detail in the context guide.


<!-- zoomies-ai-context:start -->

## Zoomies AI Context

Before using prepared repository context, read `.zoomies/AI_CONTEXT.md`. It explains available access routes, revision checks and selective retrieval.

<!-- zoomies-ai-context:end -->

## Agent skills

### Eli Repair implementation

Before changing Eli PR repairs, read
[`roadmap/eli-repair-implementation-handoff.md`](roadmap/eli-repair-implementation-handoff.md).
Every PR for this work must update that file in the same PR: record the actual
scope, implementation status, validation results, PR link and next unfinished
step. Keep planned capabilities distinct from shipped ones. A new session must
be able to continue from the file without the chat history.

### Issue tracker

Issues live in GitHub Issues for eyupio/zoomies, driven by the `gh` CLI. See `docs/agents/issue-tracker.md`.

### Domain docs

Single-context: one `GLOSSARY.md` at the repo root, and the numbered decision records in `roadmap/decisions/`. See `docs/agents/domain.md`.
