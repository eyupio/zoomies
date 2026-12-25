# Repository layout

Moved word for word from the root [AGENTS.md](../../AGENTS.md). This is the
contributor's map of the repository: `internal/docs/codes_test.go` fails when
it names a path that is not there or leaves out a top-level directory or a
package under `internal/`, so a new directory or package gets its line here.

## Layout

```text
cmd/zoomies         the binary: controller, agent, gateway, init, CLI
internal/store      domain model, SQLite schema, every query
internal/config     zoomies.yaml + env, and the validator that warns
internal/scheduler  pure scaling decisions and label matching
internal/updates    which release an update mode would take, and why; pure
internal/updates/channel  the update folder: the service's side of the helper's files
internal/github     App auth, JIT configs, webhooks, the fallback poller
internal/backend    Docker, Podman and bare-process runner backends
internal/auth       identity, RBAC, tokens, audit, OIDC
internal/api        REST, SSE, metrics, and the embedded UI
internal/provider   the infrastructure-provider contract, its fake, and Proxmox
internal/cacheservice the Actions cache protocol, served from a host's own disk
internal/registrymirror a read-only pull-through mirror for a registry's public images, kept on a host's own disk
internal/registry   what a container registry says a tag points at, for the digest-pinning generators
internal/controller the reconcile loop, the machine loop and the agent task queue
internal/agent      the runner-executing half
internal/gateway    zoomies gateway: a private provider's end of the tunnel
internal/installer  zoomies init / uninstall / agent join, and the unit,
                    compose and env templates they write
internal/backup     one copy of the database: taking, listing, verifying, archiving,
                    encrypting, shipping it to an S3-compatible remote and restoring it,
                    shared by the CLI, the scheduler and the API
internal/cryptox    AES-256-GCM at rest, argon2id, token hashing
internal/events     in-process pub/sub that the SSE endpoint fans out
internal/migrate    rewriting workflows' runs-on lines
internal/mcp        the fleet over MCP: tools, stdio and Streamable HTTP
internal/aicontext  commit-pinned repository context, independent of the fleet
internal/agentguidance  inspects a repository's agent instruction files without running them
internal/analysis   evidence-backed findings computed from explicit snapshots
internal/assistant  the model-provider contract behind the assistant, and its adapters
internal/catalog    the one machine-readable list of problem codes and Kennel Club checks
internal/cliconfig  ~/.config/zoomies/cli.yaml: where the CLI finds its controller
internal/conflictresolve  checks a merge worker's answer against the commits it merged, and asks a model to resolve the text conflicts left; edits only those files
internal/docs       tests that hold the documentation to the code it describes; no source of its own
internal/hosttune   host health and tuning: detection that never writes, and approved changes
internal/kennel     pure evaluation of what is wrong with a repository's workflows
internal/logging    the process-wide structured logger
internal/machine    which host this process runs on: distribution, release, capacity
internal/naming     the grammar for pool, host and runner names
internal/optimisation  reviewable proposals computed from evidence handed in; reads no source and calls no model
internal/provenance keeps third-party names out of the tree
internal/proxmoxsetup  connecting a Proxmox host: its own principal, binary, service and state
internal/prrepair   bounds what the model may edit when it proposes a pull request
internal/gitmerge   the bounded, isolated three-way merge for Eli conflict repair
internal/gitbare    a bare repository built from a commit's archive, so a controller without Git can hand the worker one
internal/gitfetch   the three pinned commits fetched into that repository, with the tree check and the cleanup
internal/qr         the smallest QR encoder that serves the two-step verification picture
internal/redact     strips credentials and commit emails from text bound for a model
internal/releasekey the release signing key: Ed25519 verification of a release's checksums
internal/toolscan   reads workflows for the toolchains their jobs install
internal/terminalui terminal presentation: the CLI home, paw indicator and command progress
internal/version    build metadata stamped in at link time
internal/wsl        keeps an agent alive inside a WSL2 distro
web/                the Svelte 5 UI
test/e2e            the Docker end-to-end test, behind the `e2e` build tag
api/openapi.yaml    the API contract both clients are generated from
deploy/             the controller and runner images, and the runner entrypoint
design/             the Mission Control style review: concept images and their validation
docker-compose.yml  the compose deployment, at the root so it is the one people find
docs/               the zoomies.sh site, built by mkdocs.yml
overrides/          the site's theme overrides: sharing tags, structured data, sitemap,
                    the header's repository facts
hooks/              the site's build-time metadata: git dates, llms.txt, and the
                    latest release and star count the header shows
site-worker/        the edge that serves zoomies.sh: the built site as the
                    worker's static assets, content negotiation for agents,
                    the discovery mirrors and every response header the
                    assets pipeline cannot set
weekly-seo/         the weekly search check for zoomies.sh: its config, notes and
                    the report and memory files the .claude/agents/weekly-seo.md
                    agent writes
ROADMAP.md          the follow-on roadmap, and the decisions it asks the owner to take
roadmap/            what supports it: the work-package record, decision records,
                    gate evidence, dated plans, the model guidance, the source
                    document and an archive of finished ones; its README says which
                    document answers which question
skills/             what a coding agent installs: the zoomies skill, with a command
                    reference generated from the binary
plans/              the improve advisor's output: prioritised, self-contained
                    implementation plans and their index, each stamped with the
                    commit it was written against; executors update the status
                    table in plans/README.md
install.sh          the one-line installer, served from the site root
nixpacks.toml       the build a Nixpacks-based PaaS runs; see docs/paas.md
```
