# Package boundaries and invariants

Moved word for word from the root [AGENTS.md](../../AGENTS.md), which sends
every change to a package under `internal/` or `cmd/` here first.

## Package boundaries

These are load-bearing. Code that crosses them is the main thing to catch in
review.

| Package | Rule |
| --- | --- |
| `internal/store` | The **only** place SQL is written. Domain types, embedded migrations, every query. No other package imports `database/sql`. |
| `internal/scheduler` | **Pure.** `Decide` takes a snapshot and returns a `Plan`. No clock reads, no database, no network; that is what makes scaling behaviour testable, and it is where every decision's operator-facing *reason string* comes from. |
| `internal/updates` | **Pure.** `Choose` takes a list of releases, the mode, the soak and the instant, and picks the release the mode would take and says why. It imports the standard library and `internal/version` and reads no clock; `purity_test.go` enforces both. `Decide`, the planner for automatic updates, has joined it: it takes a snapshot and returns the actions and the sentence the status shows, under the same rules. |
| `internal/updates/channel` | The impure half of `internal/updates`: finds the update folder, writes a request into it and reads what the helper left. It is the only place the service touches that folder, and it never creates it (the installer does, with the service account's ownership). |
| `internal/api` | Transport only. A handler reads a request, asks the controller / auth / store, and renders the shape `api/openapi.yaml` promises. It has no opinions about the fleet. The resource views themselves (`HostView`, `PoolView`, …) are `internal/controller/views.go` types the handlers alias, because the event stream renders the same JSON and is fed from the controller. |
| `internal/provider` | The infrastructure-provider contract, a fake that obeys it, and `RunContractTests`, the conformance suite every provider passes. It may import `internal/store`'s domain types and `config.Finding` and **nothing else**; two tests enforce that, and that it names nothing provider-specific. Renting a machine is not placing a runner: this is separate from `internal/backend` on purpose. |
| `internal/cacheservice` | **Stdlib only.** The host-local Actions cache protocol (`actions/cache`) and nothing about the fleet: no store, no config, no controller, no clock of its own. The agent decides where and when it runs. `purity_test.go` enforces the imports. Every failure it cannot answer is a miss, never a failed build. |
| `internal/registrymirror` | **Stdlib only.** The read side of the container registry protocol as a pull-through mirror for one registry's public images, and nothing about the fleet: no store, no config, no controller. Upstream is always anonymous, so a private image cannot be kept, and every failure it cannot answer is something `dockerd` falls back from. `purity_test.go` enforces the imports. Not wired into the agent yet (ZF-246, slice 2). It is not `internal/registry`, which only reads what a tag points at. |
| `internal/provider/proxmox` | The first provider. The Proxmox VE API is hand-rolled `net/http` for the same reason the Docker one is. |
| `internal/controller` | Wiring: the reconcile loop, the machine loop, webhook ingest, the agent task queue, the log relay, and every payload the event stream carries (`views.go`, `derived.go`). The machine loop is **not** part of `Reconcile`: a clone takes minutes and `reconcileMu` is held for a whole scheduling pass. |
| `internal/config` | `zoomies.yaml` + `ZOOMIES_*` overrides, and the validator. |
| `internal/github` | App auth, JIT configs, webhook validation, the fallback poller, and `fake.go`, a fake GitHub used by tests. |
| `internal/backend` | Docker, Podman, bare process. The Docker API is hand-rolled `net/http` against the Engine API on purpose (see below). |
| `internal/agent` | The runner-executing half and its outbound transport. |
| `internal/mcp` | The MCP tools and both transports (stdio for `zoomies mcp`, Streamable HTTP for `/mcp`). A tool calls the REST API through the `mcp.API` interface and nothing else (no store, no controller), so it can never do what the caller's token could not. |

The rules that can be stated as an import are held by a test, not by review
alone: `internal/scheduler`, `internal/updates` and `internal/provider` each have
a purity or boundary test, `internal/mcp` may import only what its test lists,
and a test in `internal/store` fails if any other package's shipped code imports
`database/sql` or the SQLite driver. A test that fails on one of these names the
rule; when the import is a pure helper that belongs, add it to that test's
allowlist with a reason rather than loosening the rule.

Other invariants worth knowing before you edit:

* **The controller never dials an agent.** Agents connect outbound only (long-poll
  for tasks, POST results), so a host behind NAT needs no inbound rule. That is
  why log streaming is inverted: the controller queues a `stream_logs` task and
  the agent opens a chunked POST that gets relayed to the browser's SSE stream.
* **Webhook deliveries are at-least-once and can arrive out of order.** The jobs
  upsert refuses to move a job backwards through its lifecycle. Keep it that way.
* **Every `*.updated` event is the resource's `GET` shape.** The UI drops a frame
  straight into its cache, so a `host.updated` carrying a bare store row (no
  `healthy`, no `free`) repaints the host wrong. Publish through the
  controller's `publish*`/`Publish*` helpers, which render the view; never put a
  store row on the bus. `stats`, `problems.updated` and each host's view are
  computed by the pass and the housekeeping tick and sent only when they change,
  so a new kind of problem (or a host whose slots or heartbeat moved with no row
  written) needs no publish call of its own. They are paced (`publishDerivedPaced`
  leaves them alone for five seconds at least, longer when they are dear, and a
  pass it turns away sets a timer that nudges the scheduler when the gap is over)
  and each is worked out only if some subscriber asked for its kind
  (`Bus.Wants`); what an operator just did calls `publishDerived`, which is
  neither, or nudges with `NudgeOperator` (as every handler that edits something
  does, and `UpdateConfig`), which skips the pacing once. A handler that edits
  something and calls plain `Nudge` leaves the problems bell and the tiles
  standing still for the rest of the gap.
