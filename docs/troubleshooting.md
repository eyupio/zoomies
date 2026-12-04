---
icon: material/alert-circle-outline
title: "Troubleshoot Zoomies and failed GitHub Actions jobs"
description: >-
  Diagnose fleet problems and failed or slow workflow jobs with Eli, MCP and
  the CLI. Follow the evidence into fixes, PR repairs and measured optimisation.
---

# Troubleshooting

Use this page for both **Zoomies itself** and **the GitHub Actions jobs it
runs**. A healthy controller can still run a failing test or a slow build; the
useful next step depends on which part failed.

| What you see | Start here |
| --- | --- |
| The controller will not start, sign-in fails or setup is incomplete | [When setup goes wrong](#when-setup-goes-wrong) and the local checks below |
| A job is waiting for a runner | [Queued-job checks](queued-job.md) or ask Eli about the job and its pool |
| A test, build or workflow step failed | [Investigate jobs with Eli and MCP](#investigate-jobs-with-eli-and-mcp) |
| Jobs run, but take too long or use the wrong runner size | [Find a measured optimisation](#find-a-measured-optimisation) |
| A failed PR needs a code change | [From diagnosis to a PR repair](#from-diagnosis-to-a-pr-repair) |

Zoomies is built so that most of what goes wrong says so itself. The problems
drawer (the count in the UI's top bar opens it) `GET /api/v1/problems` and
`zoomies status` all render the same list, each entry with what is true, why it
matters and what to change. Every one carries a code, and
[Problem codes](problem-codes.md) is the full list.

Start in the UI's problems drawer or with `zoomies status`. The CLI needs a
[configured controller connection and token](cli.md#talking-to-a-controller):

```sh
zoomies status          # the Overview, in a terminal
zoomies hosts list
zoomies jobs list --state queued --since 24h
```

If you operate the controller host, `zoomies config check` validates the
configuration locally. For a native systemd deployment, read its service log
with `journalctl -u zoomies -n 50`; for Compose, use `docker compose logs --tail
50 zoomies`. A fleet user without host access can share the problem code and
request ID with the instance operator.

If the controller is unavailable, Eli and MCP cannot read its live diagnostics.
Use the local checks to get it serving first. Once it is reachable, the
assistant paths below help investigate fleet faults and workflow failures.

## When setup goes wrong

Six things go wrong on a first run more often than anything else, and each has
a way back.

**Locked out of your own controller.** There is no password reset over the
network, deliberately. On the host: stop the service, put
`security: {disable_auth: true}` in `zoomies.yaml` *while the listener is still
on loopback*, start it, create a replacement administrator under
Settings → Users, take the setting out again, and restart. Anyone who can reach
the listener while that is set is an administrator, which is why the loopback
bind is not optional here.

**The encryption key is gone.** Pools, runners, jobs and the audit log are not
encrypted, so the fleet's state survives, but the GitHub App's private key and
every webhook secret were sealed with that key and cannot be recovered. Generate
a new private key on the App's settings page on GitHub, then
Installations → Connect GitHub → **Existing App**, and paste the
new PEM and a fresh webhook secret. A new key is written on the next start; back
that one up.

**The App handshake did not come back.** The App and its private key are
recorded the moment GitHub hands them over, before you are asked to install it,
so a browser that wandered off has cost you nothing. Open
Installations → Connect GitHub again: the flow resumes where it stopped and asks
only for the installation ID, and it takes the whole URL GitHub left you on if
that is what you have to hand.

**A half-finished install.** Running `zoomies init` again is safe: it notices
that setup did not finish and carries on from where it stopped, keeping your
encryption key and database. To start over instead, `zoomies uninstall` (or
`sh install.sh --uninstall`) stops the service, removes the unit, the service
account and the data directory, and offers to deregister your runners from
GitHub first.

**The installer cannot download the release.** GitHub serves a release's files
from two places, `github.com/.../releases/download` and its API, and the first
has answered 504 at its edge while the second was working. `install.sh` asks the
download host first. When that fails with anything but a 404, it fetches the
same files through the API instead and says so: "did not answer, so
`zoomies_linux_amd64` came through the release API". The checksum and the
release signature are checked exactly as they would have been, wherever the file
came from. If both fail you are shown what the download host said; try again in
a few minutes, or pass `--version` with an earlier tag. A 404 is not retried this
way, because it means the release has no such file: a mistyped `--version`, or
binaries that are still uploading, which `latest` waits for. The API allows an
address sixty unauthenticated requests an hour, and an install that goes round
the host uses one of them. A mirror set with `ZOOMIES_BASE_URL` is never sent to
GitHub's API.

**No Docker or Podman on the host.** The native install works regardless, only
the compose and docker *deployments* need a runtime. For running jobs, the
process backend executes workflow steps directly on the host as the agent's
user, with no container isolation and nothing cleaned up between jobs beyond the
work directory. It is a reasonable choice for a machine that runs your own
trusted workflows and a bad one for anything else; see
[Security](security.md#agentbackend-process).

## Investigate jobs with Eli and MCP

### Start with the job's evidence

1. Open **Jobs**, choose the job and read its **Why** section. It separates
   workflow failures from runner and host faults, with the evidence, confidence
   and next steps. In a terminal, `zoomies why <job>` gives the same explanation.
2. Press **Ask Eli** beside that explanation to carry the displayed job context
   into the conversation. Add a personal provider under **Settings → Eli AI
   Assistant** and enable **Let Eli read this fleet through this provider** if
   you want it to inspect more history, host state or available logs.
3. Ask for the cause, the evidence and one next step. Follow the tool results
   shown under Eli's answer; if a log is no longer available or the evidence
   is incomplete, check the failed step and its log in GitHub Actions too.

For example:

> “Was this job a failing test, an out-of-memory kill or a runner fault? Show
> the evidence and tell me what to check next.”

Eli chat can explain the fleet and jobs with your permissions. It does not
change settings, edit repository files or run tests. Use a model permitted to
process the job names, context and logs you give it. [Eli's setup and data
access](eli.md#what-eli-can-see) explains what the fleet-read switch enables.

Prefer an assistant you already use? [Connect it through MCP](mcp.md). Ask
it to inspect the job with `get_job`, read its problem code with `get_catalog`
and request `get_runner_log` if the runner's log still exists. The MCP prompt
`why_did_job_fail` provides this investigation order. Start with a viewer
connection for diagnosis; operator access is needed for fleet actions such as
re-running a job or adjusting a pool.

### Find a measured optimisation

Separate queue wait, runner startup and execution time before changing
resources. A job that spends its time waiting needs a different remedy from
a compile that starts promptly and runs out of memory.

| Question to ask Eli or your MCP assistant | Evidence to compare | Where to make a change |
| --- | --- | --- |
| “Is this workflow slow before or after it starts?” | Queue, startup and execution times from `job_stats`, for the same workflow and period | [Capacity and placement](hosts-and-pools.md) or [startup stability](runner-startup-stability.md) |
| “Does this job need more memory or a smaller runner?” | `label_advice` and measured CPU and memory peaks, compared by runner size | [Runner sizing](hosts-and-pools.md#sizing-from-job-history) and [size classes](auto-pools.md) |
| “Would spare CPU help this build?” | CPU demand, quota throttling and host headroom under representative load | [Elastic CPU](elastic-cpu.md), observing before automatic boosts |
| “Are repeated downloads or builds wasting time?” | The step timings and comparable cold and warm runs | [Persistent caches](persistent-caches.md), using the recipe for your tools |

These questions guide an investigation, not a guarantee of a faster build.
Record a baseline, change one thing and compare representative runs. If there
are too few measurements, collect more runs before acting on a size recommendation.
[Advanced operations](advanced.md#1-establish-a-baseline) gives the full order.

To inspect the workflow or implementation as well as the fleet, grant your
MCP connection [AI Context source access](connect-claude.md#verified-repository-source).
Then ask it to read the relevant files at a stated commit and relate them to
the failed step or slow stage. Eli's ordinary chat does not have those source
tools; a code repair uses the separate workflow below.

### From diagnosis to a PR repair

For a failed job on an existing PR, choose **Fix with Eli** beside the job, or
choose **Fix a failed check** on **Eli repairs** and pick a recent failure (or
paste the PR URL). The repair page shows the failure first, then whether Eli can
act on it: the model, who pays and the remaining attempt budget are on it, and
nothing is spent until you choose **Fix with Eli** there. Repair settings, GitHub
App permissions and requester consent must be in place;
[set up PR repairs](eli.md#set-up-pr-repairs) covers them.

A linked maintainer can also request a repair in a new PR comment:

```text
/eli fix the failing test
```

Eli reads bounded source and failed-job evidence, can publish a fix to the
PR branch, and watches the resulting GitHub checks. It does not execute your
code or run local tests, and it never merges the PR. Workflow-file edits need
a separate opt-in; an infrastructure fault may need a fleet remedy rather
than a code change. Review the diff and CI results before merging.

Use this path for supported PR repairs. For broader workflow optimisation,
use the diagnosis and source-reading paths to prepare a change for review;
an MCP connection alone is not a general repository editing tool.

## A job that sits in the queue

For a check in order, from GitHub routing through host capacity to registration,
use [GitHub Actions job stuck queued on a self-hosted runner](queued-job.md).
The explanations below cover Zoomies's backend and startup remedies in depth.

Three different faults look the same from GitHub, and the problems drawer tells
them apart:

```mermaid
flowchart TB
    j["a job sits in the queue"] --> p{"does an enabled pool<br/>claim its labels?"}
    p -->|"no"| unm["unmatched: if the job is meant for this fleet,<br/>fix the workflow's labels or the pool's;<br/>another provider's job starts there"]
    p -->|"yes"| h{"can a host run that pool?"}
    h -->|"nothing offers its backend"| b["fix the socket on that host, or point the<br/>pool at a backend your hosts already offer"]
    h -->|"nothing matches its host selector"| sel["relax the selector,<br/>or label a host to match"]
    h -->|"every host that could is full"| full["not a fault: the next<br/>finished job starts this one"]
    h -->|"a runner was created for it"| s{"did its container<br/>start?"}
    s -->|"no"| hostside["the agent or the image:<br/>read the agent log on that host"]
    s -->|"yes, and it never registered"| runnerside["the runner process:<br/>read that runner's own logs"]
```

* **No pool claims the job.** Its `runs-on` labels match no enabled pool. Change
  the workflow's labels, or the pool's.
* **No host can run the pool.** A pool is claiming the job and nothing in the
  fleet offers its backend, matches its host selector, or has room left. The
  panel names which, and repeats what the host's own agent said -- an
  unreadable `docker.sock` is the usual answer, and it is fixed on the host
  rather than in the pool.

  A pool blocked on its backend has two ways out, and both are named where the
  problem is. On the host, the agent's sentence about a socket it cannot open
  identifies **its own account**, not `$USER`: an agent installed as a service
  runs as `zoomies`, so a `usermod` copied from a shell adds the wrong user and
  changes nothing. When that account is already in the group, the agent says so
  and asks to be restarted instead, because a running process cannot gain a
  group it did not start with. When the agent is itself a container -- the
  compose and `docker run` deployments -- it says so and gives the container's
  fix instead, because its account exists only inside the image and a `usermod`
  on the host answers `user 'nonroot' does not exist`. A container is given
  its groups when it is created, so the sentence names the group the
  container actually holds against the one that owns the socket -- "holds
  999, socket is 987" -- and gives the two steps: with compose, change
  `DOCKER_GID` in `.env` and run `docker compose up -d`, which recreates the
  container (no `down` first, and never `down -v`, which deletes the volume
  with the database in it); with `docker run`, recreate it with
  `--group-add <gid>`. Setup checks the same thing before it starts one, and
  the repository's compose file refuses to start without a `DOCKER_GID` at
  all. In the controller, if your hosts offer a backend
  this pool is not using, the problem names it and the pool's own page offers
  the change as a button -- the runners it already has finish their jobs first.
  Wherever one of these sentences carries a command, the UI shows it as a
  command with a copy button rather than as prose to retype.

  The pool editor will not make this pool in the first place: choosing a backend no
  connected host offers stops it, says which backends they do offer and how many
  hosts each, and switches the pool to one of them in a click. It gives way only
  when there is nothing better to insist on -- no hosts yet, or no host offering
  anything -- which is how the first pool gets created before the first agent
  joins.

* **A runner was created and never arrived.** The pool claimed the job, a host
  took it, and the runner has been starting up ever since. `runners.not_progressing`
  is raised once that has gone on for half the provision timeout -- while there
  is still time to look, rather than only when the fleet gives up and fails
  them -- and it splits the two shapes, because they are not fixed in the same
  place:

    * **No container has started.** Nothing has reported the workload running,
      so the fault is between the agent and the backend: read the agent log on
      that host, and check the pool's image exists and can be pulled. A first
      pull of a large image can legitimately take minutes, which is why the
      threshold follows `provision_timeout` -- raise that and this waits longer
      too.
    * **The container started and the runner never registered.** The workload
      is up on the host and the runner process inside it has not reached
      GitHub. Read that runner's own logs, from its page. The usual causes are
      a host that cannot reach `github.com` and a JIT configuration GitHub has
      already consumed.

    Zoomies moves a runner out of `registering` on one signal: the agent
    observing its workload running. So a runner that stays there is one whose
    workload the agent is not seeing -- which is what the two branches above
    are asking about.

    **The runner's own page answers which branch it is**, without going
    anywhere else. Its facts panel carries **Container started** and
    **Registered with GitHub** separately: the first present and the second
    missing is the second branch, and neither present is the first. Beside them
    is **Host last seen**, because a runner that is not progressing is often a
    host whose agent has gone quiet, and that is the cheapest thing to rule out
    first. The timeline names the same stages in order rather than showing two
    rows that both say "Registering".

A host whose Docker daemon was not up when the agent started re-probes as it
runs, so it starts taking work within a heartbeat of the daemon appearing. What
each host can currently run, and why it cannot run the rest, is on the Hosts
page.

## The agent is connected but new runners are held

Read the host card's reason before changing a pool. Every sentence that says why
a host takes no work is on the closed card. Under its **Details**, **Committed**
CPU and memory are reservations; **CPU usage** and **memory available** are
recent measurements of the whole host, including work outside Zoomies. A host
with a slot free whose committed CPU or memory is 90% or more says so on the
closed card, because that is what keeps a free slot empty.

A host can be under pressure while the room **held back for the machine** looks
generous, and the two do not contradict each other. The reserve is what the
scheduler will not promise away rather than a fence around the machine (the
room is kept free by placing less there, and nothing stops a job that runs away
from taking it) and the memory reserve is itself the line pressure is judged
against: a host counts as overwhelmed when available memory falls *to* it, so
holding more back means being throttled sooner rather than later. When the
reason names the **load average** as well, the CPU behind it is at least 85%
busy, so look for work no quota binds: the load keeps counting what is queued
behind the cores after CPU occupancy has pinned. A load average past twice the
cores with the CPU under that bar is tasks asleep in an uninterruptible wait
on a disk or a network filesystem, not CPU pressure; it does not throttle the
host, and `host_pressure` and the host's **I/O wait** are where to see it.
`docker_mode: dind` is the usual multiplier, since each of its slots is two
containers; a typed pool gives both the same limits, and a pool sized by its
host still splits one slot between them. Either way a slot too thin to give
both a comfortable share (or, for a pool with a minimum, the minimum each) is
refused the host outright, before it can produce this symptom at all;
[`host.overprovisioned`](problem-codes.md) is the warning for a host that is
still too finely sliced even where it is not.

At 85% CPU usage, the scheduler places at most as many runners at once as
`scheduler.starts_under_pressure` allows (one by default). Sustained usage of at
least 95% holds new starts until it falls below 85%. A host at its memory
reserve holds starts too, and a pool waits when its next runner would not fit.
Reduce competing work or add a compatible host; the next fresh measurements
allow placement to recover. A manual cordon remains in place. The full
[pressure rules](hosts-and-pools.md#current-usage-and-automatic-holds) explain
sample freshness and the fallback when usage cannot be measured.

A host card that says **Throttled** is a different thing from a hold, and
waiting is only half the answer. A hold is one bad sample and releases on the
next good one; a throttle means the host has been overwhelmed for long enough
that the controller has stepped it down a rung (to three quarters, half or a
quarter of its slots) and lowered the CPU quota of every runner on it that has
one, never below half. The card's sentence, and `zoomies hosts list`, say which
measurement did it: CPU pinned at 95% with a runner no limit binds, a load
average past twice the host's CPUs while its CPU is at least 85% busy, or
memory at the reserve. Running jobs
continue, slower; nothing is failed. It lifts itself one rung after five
minutes of calm, and a host that keeps climbing back up has too many slots
for its machine or pools whose limits let a job take more than a slot's worth
of it, `host.overprovisioned` says which, and the fix is the host's capacity
or the pool's `cpus` and `memory_mb`, not the throttle. Once the cause is
fixed, **Lift the throttle** on the card, or
`POST /api/v1/hosts/{id}/throttle/clear`, gives the slots back without waiting
out the recovery; a clear that was premature is put back on the first rung by
the next heartbeat. A `PATCH` that changes the capacity or a reserve clears it
too. If the jobs on a throttled host are not slowing down, check the agent's
log: `throttling N runners to P% of their CPU allocation` is the quota being
lowered; `the controller throttled this host, but no runner here has a CPU
limit to reduce; running jobs continue at full speed, and only the host's
smaller effective capacity applies` means no runner there carries a recorded
allocation; the pool set no limits and defaults are off or unsupported on
that host, the runners were created before allocations were recorded and are
replaced by their pool's next ones, or the pool runs on the `process` backend,
which has no container to hold a quota; and `could not change a runner's CPU
quota` is the daemon refusing the update, retried on the next heartbeat. The
[ladder](hosts-and-pools.md#current-usage-and-automatic-holds) has the
thresholds and what ends a throttle.

If Docker is timing out while the agent still heartbeats, the heartbeat only
proves the agent can reach the controller. Widespread health-check exec and
container-operation timeouts warrant checking Docker, containerd and host
resource pressure. They do not establish an out-of-memory or disk fault by
themselves. Pressure admission can reduce overload, but does not detect every
runtime stall or restart the daemon.

Use **Cordon** on the host card, or `zoomies hosts cordon <host-id>`, to stop
new placement while investigating. Existing runners remain registered and may
still receive work from GitHub. Save `zoomies diagnostics` and the Docker,
containerd and kernel logs for the same time window before a restart or
cleanup removes evidence. The
[host metrics](metrics.md) report measurement freshness and admission holds;
an unavailable reading is not evidence that the host is idle.

## "CI is flaky": is it, or is it us?

GitHub records a job whose runner died exactly as it records a job whose tests
failed: `failure`. From GitHub's side the two are indistinguishable, which is
how a fleet that is quietly killing jobs gets blamed on the workflows, or the
other way round, and the two need completely different people.

Zoomies knows which it was, and says so in three places.

**On the Jobs page**, the **Our failures** view is the half this deployment
caused: a runner that stopped under a job, or one that never started for it.
Everything left in **Failed** is the workflows' own. The "Failed at" column
carries the category rather than a repeated "Runner lost", so a column read
downwards says what is actually happening, six rows of `Out of memory` is a
memory limit to raise.

**On a job**, the outcome panel leads with the category, carries the runner's
own last words, and names the fix. Where the failure was the fleet's, it also
offers **Run it again**: nothing about the workflow has changed, so re-running
is the ordinary remedy. GitHub re-runs the job together with any job that
names it in `needs`, and they arrive as a new run attempt. For a job recorded
before this fleet kept GitHub's job ID, it falls back to re-running every
failed job in the run, and the panel says so before you press it.

[`scheduler.auto_rerun`](configuration.md#schedulerauto_rerun-and-schedulerauto_rerun_limit)
does the same thing without waiting for a person, for the fleet's own
failures only and bounded by `scheduler.auto_rerun_limit`. It is off by
default, because it spends the installation's GitHub minutes without asking.
When it fires, the job's timeline says so, marked *via recovery*.

None of that answers the other half of the question, which is whether anybody
has read the failure. The Overview's **Recent failures** lists what failed in
the last week that nobody has marked as known and no later attempt has
replaced, with the whole count in its header; the Jobs page's **Needs
attention** view is the same list with room for the rest. A failure also leaves
once its branch has moved to another commit, because it then describes code
that is no longer the branch's: a workflow that a path filter kept from running
again is still broken if nothing fixed it, so look in **Failed** when a branch
moved on before you had read its failures. Marking a failure as
known takes it off that list without changing anything about it, a re-run that
passes settles it, and either decision can be taken back.

**On the Overview**, the failure badge reads "11 failed, 9 ours" rather than
"11 failed", and links straight to whichever half is worth opening.

The categories, and what each one means you should change:

| Category | What happened | What to do |
| --- | --- | --- |
| `out_of_memory` | The runner was killed for exceeding its memory limit. | Raise the pool's memory limit, or move the pool to a host with more memory. The runner's page names the limit it was given. |
| `out_of_disk` | The host ran out of room. | Free space or give the host a larger disk. Runner images and workflow caches are the usual weight. |
| `host_lost` | The host stopped answering while the job ran; the runner went with the machine. | Check the host is up and its agent can still reach the controller. |
| `removed` | Somebody removed the runner with force while it was working. | Nothing, unless that was a mistake. |
| `image` | The runner image could not be pulled or would not start. | Check the pool's image tag, and that the host can reach the registry. |
| `registration` | GitHub would not register the runner, so it had nothing to attach to. | Check the App is still installed on the repository and still holds its runner permissions. |
| `backend` | The container backend refused the work or did not answer. This is "cannot start the runner container". | Check the daemon on the host, and the socket the agent names on the host's page. |
| `container_conflict` | The runner's container name is held by a container Zoomies would not touch (one whose ownership could not be verified, an active runner, a sidecar whose parent runner still exists, or another workload's altogether) or was taken again after Zoomies removed its own, or is reserved to nothing the daemon can show with no create of ours on record. | Read the message: it says which. Then check the container's managed, runner, pool and role labels, its parent workload and duplicate agents sharing the daemon. Active or unrelated containers are retained; do not remove them blindly. |
| `backend_busy` | The daemon is there and did not answer in time; the host is carrying more work than it can keep up with, not a backend that is broken. | Lower the host's capacity or the pool's maximum runners, or give the pool CPU and memory limits so the daemon keeps a share of the machine. The host's throttle steps it down on its own while the pressure lasts. |
| `config` | The runner refused a setting it was given. | Read the runner's log for the setting it named. Every runner in that pool will do the same until it is changed. |
| `runner_exited` | The runner stopped and nothing could narrow it further. | Read the runner's last output on its page. |

A `backend_busy` create is not failed on the first timeout. The agent gives
the daemon a few more tries first, waiting longer between each, stability
over performance for the one fault a retry can actually fix, because the
daemon is there and only momentarily busier than it can answer, not down or
refusing the work. Before the agent retries at all, the backend asks the daemon
what became of the create it stopped waiting on (a daemon does not abandon a
create because its client did) waits for it, and adopts the container if it
turns out to be ours and never started; a create the daemon still has not
finished after that window fails as `backend_busy` too, never as a name
conflict, so the same retries and the same steering apply
([Container names already in use](#container-names-already-in-use) has the
detail). If every try is still busy, the runner fails as before, and the
pool's next create for the job steers away from that host toward any other
eligible one, rather than sending every retry back to the same daemon; it uses
that host again only when the fleet has nowhere else to place it. Every other
category fails on the first attempt, because nothing about trying again or
trying elsewhere would change the answer.

### The failure with no failed job behind it

A runner that dies before it registers never reaches a job at all. The job
stays queued, waits for the next runner, and waits again, so nothing is marked
failed, every count reads as a fleet that is merely busy, and a queue that has
not moved in an hour looks exactly like a queue that is keeping up.

That is why a queued job's own page says when its pool keeps failing to start
runners, the problems drawer raises `pool.runners_failing` with the category's
remedy rather than a list of possibilities, and
`zoomies_runner_start_failures_total` is a metric of its own. Alert on it
separately from the job-failure rate: it is the only signal a fleet in this
state produces.

## The controller itself is busy

Most of what is slow is the fleet: a queue, a host that is full, a runner that
will not start, and the sections above are for those. This is for the other
case, where the controller process is using a lot of CPU, or answers slowly,
and the fleet is not the reason. The numbers are all on `/metrics`
([the controller's own time](metrics.md#where-the-controllers-own-time-goes))
and each step below rules something in or out, so go in order.

**Is it the controller, or the machine it is on?** `process_cpu_seconds_total`
is the controller's own CPU, so `rate(process_cpu_seconds_total[5m])` is the
number of cores it is using. Set it against the machine's own CPU from whatever
you already watch it with. If the machine is busy and the controller is not,
something else is on the machine. On a virtual machine, look for *steal* as
well: it is CPU the hypervisor took away from the machine, so a total that counts
it reads as busy when nothing on the machine did the work. A controller that is
slow on a machine reporting steal is being starved, and nothing in the
controller changes that. Move it to a machine with dedicated CPUs, or ask the
provider whether the machine's CPU is shared or capped.

Without a metrics scraper, `GET /api/v1/controller/load` (or the
`controller_load` tool over MCP, which any viewer may call) answers the same
question from the controller itself. Its `machine.usage` sets
`process_cpu_percent`, the share of the machine's CPU the controller used, beside
`cpu_percent` and `steal_percent` from the same interval, so what is left of the
busy figure once the controller's share and the steal are taken away is
something else on the machine. Below that it lists the loops' steps and the
route groups by the time they took since the controller started. Those are
elapsed time and not CPU, so they name the loop and the CPU share says how much
there is; the profile below says what it is doing.

**What starts the work?** `zoomies_reconcile_passes_total` splits the
scheduling passes by what started them. Passes that are nearly all `timer` are
the controller keeping its own pace, which `scheduler.interval` sets. Passes that
are nearly all `nudge` are the fleet driving it: a heartbeat, a webhook or an API
write each asks for one. `zoomies_reconcile_nudges_total` runs ahead of them by
the number it folded together, so a burst of webhooks costs one pass and not a
hundred.

**Which part of a pass?** `zoomies_loop_step_seconds` times the pass in its
phases and the housekeeping tick in its jobs. The steps that add up to the most
time are where to look:

```promql
topk(5, sum by (loop, step) (rate(zoomies_loop_step_seconds_sum[5m])))
```

A large `snapshot` is the database. A large `decide` is the size of the fleet,
since that step reads no clock and no database. A large `apply` is GitHub or a
host being slow to answer, and `prune` is the hourly retention pass, which holds
the one database writer for as long as it takes (read it beside
`zoomies_store_write_held_seconds`). The tick that runs every thirty seconds
shares its second with the other loops that tick at the same rate, so a burst
that recurs at the same seconds of every minute is worth matching against it.

**Is anybody watching?** While something is connected to the live event stream
and has asked for them, the scheduling pass and the housekeeping tick work out
the statistics, the problems list and the host views for it, no more often than
every few seconds: the gap is five seconds at least and nine times as long as
the work took, to at most thirty, which keeps it to about a tenth of the
controller's time. What an operator does, such as saving a setting or editing a
pool or a host, skips the gap once, so the page they are looking at shows it at
once; anything else that lands inside the gap is shown when it ends, because a
pass the gap turns away sets a timer for the end of it. `zoomies_event_subscribers` is
how many are connected: open browser tabs, MCP clients, anything following
changes. A stream that named
kinds of event (`?kinds=`) is charged only for those, but the web UI's names
none and is owed all of them. `zoomies_derived_skipped_total` counts the times
that work was skipped because nobody had asked for it, and
`zoomies_derived_paced_total` the times it was left alone because it had just
been done. If the `derived` steps are still a large share of the time, close the
tabs and see whether the CPU falls, which is the cheapest test there is.

**Who is asking?** `zoomies_api_requests_total` and
`zoomies_api_request_seconds` are the API by route group. A group that is
suddenly large is a client polling something it should not, and the group says
which part of the API it is.

**What is it doing, to the function?** When the metrics say which loop and not
what inside it, take a profile. It needs an administrator token, samples for as
long as `seconds` says (one to thirty, ten if left out) and returns the file
`go tool pprof` reads:

```sh
curl -sS -H "Authorization: Bearer $ZOOMIES_TOKEN" \
  "https://zoomies.example.com/api/v1/diagnostics/cpu-profile?seconds=30" -o cpu.pprof
go tool pprof -top cpu.pprof
go tool pprof -top -tagfocus=loop=housekeeping cpu.pprof
```

Every loop's goroutines carry a `loop` label, so the last line shows only what
that loop was doing: the loops share the database and the views, and without the
label a profile can only say that the database was busy, not who asked. Take the
profile while the CPU is high, which for a burst that recurs means starting it a
second or two before the burst. Sampling costs the controller a little CPU of
its own, so it is taken when asked for and never left running, only one can be
taken at a time, and a client that hangs up ends it. Each one is recorded in the
audit log.

## Reporting a bug

`zoomies diagnostics` writes a support bundle: this instance's build and
process, its effective configuration and the validator's findings, everything
currently wrong, the fleet's installations, pools, hosts and runners, the work
in flight with the controller's own explanation for each of it, and the recent
scheduler decisions, one JSON file to attach to an issue.

Two things about it are worth knowing before you attach one.

It carries no secret. Every section is a rendering the API already serves, and
the configuration in it is the same key-by-key rendering the settings page
uses, where a secret is absent rather than blanked. A pool's environment is
the one thing you can read that it does not carry in full: the bundle lists
the variable names and leaves every value empty, because a pool's environment
is where a registry password ends up.

It carries no workflow log. There is no redaction pass for log bodies and there
cannot be a reliable one, because a log holds whatever a workflow printed, so
the bundle names the runners whose logs are likely to matter and the route that
fetches each one, and you attach the ones you have read.

A section the controller could not gather lands in the document's `errors`
array rather than taking the whole document with it, and the terminal summary
says which. That is deliberate: the moment a bundle is worth taking is the
moment a query is most likely to fail, and a bundle short one section is worth
more than no bundle at all.

## What Zoomies cleans up, and what it leaves

Most of the time cleanup is invisible, which is the point. What follows is what
it actually does, so that the one time something is left behind you know
whether it is yours to deal with.

**What Zoomies removes by itself:**

* **The runner's workload.** The agent deletes a finished runner's container
  once the controller has heard how it ended and the window an operator gets to
  read its output (`agent.finished_retention`, default `0s`) has passed. A
  docker-in-docker sidecar and its anonymous volumes go with it. GitHub job
  completion, including cancellation and failure, also triggers ephemeral
  runner removal. The controller recovers pending removals after a restart
  and retries them until the host confirms success.
* **Unused Docker builder cache.** Every five minutes the agent asks the host
  Docker daemon to reduce unused cache toward `agent.docker_build_cache_mb`
  (disabled by default; set a positive target to opt in). Active cache is protected; this is a target, not a quota.
  Set `0` to disable it. Separate Buildx container builders are not covered.
* **Superseded runner images.** A moving tag such as `:dev` can leave an
  untagged image behind. The agent removes eligible images left by its own
  pulls. See [what the agent owns](security.md#what-the-agent-owns-on-a-host).
* **Container logs.** New Docker runner and sidecar containers rotate their
  logs at 10 MiB with three files retained.
* **Untracked workloads on a host.** Anything carrying Zoomies' own labels that
  no runner claims is removed, but only after a successful poll and a
  two-minute grace, and only when the controller has said it does not know it.
  The agent never decides on its own that something is litter.
* **GitHub runner registrations.** Removing a runner deletes its registration.
  A deletion that fails is retried by a sweep every ten minutes, which also
  clears registrations for runners this fleet has finished with.
* **History.** Jobs, deliveries, audit rows and samples are pruned on their own
  retention settings.

* **Automatic Docker image housekeeping.** Set
  `agent.docker_image_housekeeping: true` and restart the agent on a host with a
  local Docker daemon. The agent checks hourly, with another attempt on the next
  maintenance tick if it could not run. It covers stock Zoomies runner,
  runner-docker and runner-full release repositories. Before deleting anything
  it confirms which images the controller's pools use. It retains those images,
  the two newest releases per variant, images created within seven days and
  images used by containers.

**Items that need an operator:**

* **Run image housekeeping now.** An administrator can open a connected Docker
  host in the web UI and select **Run image housekeeping**. The host's agent
  uses the same release policy as automatic housekeeping and reports how many
  images it removed. This works with the automatic schedule turned off.

* **Old tagged Docker images.** The agent leaves these on the host. Use
  `zoomies housekeeping` on a Docker runner host to review the old releases in
  one repository. It recognises release tags such as `v1.4.2` and
  `ubuntu-2404-v1.4.2`. It retains the two newest releases per image variant
  by default and considers images created more than seven days ago.

    ```sh
    zoomies housekeeping --repository ghcr.io/eyupio/zoomies-runner-docker
    ```

    Check the preview against your pool images. Use `--protect <image>` for each
    older image pin, by tag, repository digest or image ID. Drain the host and
    repeat the command with `--apply` to remove eligible images. Moving tags,
    images with multiple tags, images without a registry digest and images
    referenced by running or stopped containers are retained. Use `--docker-host`
    to select a particular local Docker socket. The seven-day threshold
    measures image creation time. Use `--older-than` to change it and `--keep`
    to retain more releases.
* **A job that is running.** No maximum job duration exists by design; a
  workflow's own `timeout-minutes` is the right place for that, and it is the
  one GitHub reports honestly.

**When cleanup fails**, the runner's row says so rather than only the log. The
Runners page and the runner's own page show what went wrong, how many times it
has been tried, and the `runners.cleanup_failed` problem names it in the
problems panel. Common causes:

* **A container Zoomies could not remove.** It is still on its host, holding
  its writable layer. Zoomies keeps retrying; if it does not clear, remove it
  on the host with `docker rm -f`, and look at why the daemon refused.
* **A container Docker is still removing.** A `409` that says *removal of
  container … is already in progress* is Docker carrying out an earlier
  removal it has not finished (a docker-in-docker sidecar can take minutes on
  a busy host) and Docker finishes a removal it has started whether or not
  anyone is waiting. It is not a failure, and Zoomies no longer reports it as
  one: it waits for the removal for as long as the removal is allowed, asks
  again on later passes, and confirms it once the container has gone. Only a
  removal still under way after ten minutes is raised here, because by then
  the daemon has stopped making progress on it. `docker rm -f` gets the same
  `409` until then; restarting the daemon clears one that is stuck.
* **A runner tool cache reports `unlinkat ... permission denied`.** Setup
  actions can create nested directories as the container's runner user or
  root, while the agent service runs as `zoomies`. Making the top-level folder
  `777` does not change permissions inside it. Zoomies stops the runner and,
  when ordinary deletion is denied, uses a short-lived cleanup container with
  only that runner's disposable tool cache mounted. It does not mount the
  pool's kept cache or follow links into it. Upgrade the agent on the affected
  host; existing failed cleanups use this recovery on their next retry. No
  reinstall, service-user change or recursive `chmod` is required. If recovery
  itself fails, the error names the failing step and the runner's cleanup
  information is retained for another attempt.
* **A registration GitHub still calls busy.** GitHub's own bookkeeping can lag
  a few seconds behind the `workflow_job` webhook that told Zoomies the job
  was done, and the first delete attempt loses that race. This is not a
  permission problem and needs nothing done about it: Zoomies rechecks every
  ten minutes and the row clears itself as soon as GitHub agrees the runner is
  idle. GitHub refuses to delete a runner it believes is running a job with no
  override, so if it stays this way well past a few rechecks, waiting will not
  fix it: cancel the workflow run on GitHub, or remove the runner on the
  target's runner settings page.
  When the same runner also has a container left on its host, the problem's fix
  is about the container: that is the part that needs you, and GitHub's side
  is rechecked within a minute of the container going.
* **A registration GitHub would not delete for another reason.** It is still on
  the organisation's runner list, offline and doing nothing, and this is
  usually a permission the App has lost. Check the App's installation, or
  delete the entry on the target's runner settings page.

These clear themselves when a retry succeeds. The attempt count is kept
afterwards, because how many tries it took is the difference between a blip and
a host worth looking at. It counts attempts that failed. A registration GitHub
still calls busy is a wait, not an attempt, and so is a removal Docker still
has under way for its first ten minutes; past that the removal is stuck, and
every retry that finds it so is counted like any other failure. A failure
reported after the host has already confirmed the container gone is ignored
rather than re-opening the cleanup.

A runner's **Cleaned up** time is when nothing of it was left, on the host or
on GitHub. A finished runner without one still has something outstanding.

### Container names already in use

A daemon does not stop creating a container because the client stopped waiting
for it. On a host slow enough that a create outlives the agent's ninety-second
wait for a reply, the name has been reserved and the container is still being
built, so the next create under that name is answered with HTTP 409 even though
nothing could be found to clean up. Zoomies treats the timeout as a question
rather than a failure: it records the name as a create it gave up waiting on
and asks the daemon once more. The daemon's own reply says what became of the
first; a fresh container if it never landed, or a 409 naming the one it did
create.

A 409 whose occupant the daemon cannot yet show (an inspect by the ID the 409
named, or by the name, finds nothing) is a create the daemon has not finished
registering. When it is a create Zoomies itself gave up waiting on, it waits
for it with backoff for up to three minutes, counted from the moment it stopped
waiting rather than from each attempt, so the agent's own retries share one
window instead of each opening another; a name nobody can inspect with no such
create on record gets the twenty-second release wait described below. The
wait also ends at the runner's provision deadline and its credential's expiry,
because a runner that arrives after either cannot be started. An inspect the
daemon is too slow to answer is the same slowness, waited on under the same
deadline rather than treated as a conflict.

Once the occupant can be inspected, its labels decide. Only a container whose
managed, runner, pool, role and name labels match the request is Zoomies' to
act on, and removal always uses the inspected container ID, never a name that
another container could acquire. A container that is ours, was never started
and matches what this create would have built (the same image, and for a
runner the same sidecar binding) is adopted and started as though the create
had succeeded first time; the agent's log says so. One that is ours but does
not match (a different image, a runner bound to a sidecar that has since gone,
a runner that has already exited) is removed and the create tried again under
the same name. Removing a container does not free its name at once: the daemon
releases it only when the container's last layer has gone, seconds rather than
milliseconds for a privileged DinD sidecar on a busy host, so creation is
retried with backoff for up to twenty seconds. Three removals of our own
container that each find the name taken again stop recovery, because something
else is creating containers with this runner's name.

A container Zoomies would not touch (one whose ownership could not be
verified, a runner that may still be active, a sidecar whose parent runner
still exists, or another workload's altogether) stops recovery at once with a
**Container name conflict** finding, because waiting on somebody else's
workload only delays what an operator has to act on. When it is the budget that
runs out, whose create it was decides the kind. A name still reserved to a
create of ours that the daemon never finished fails as `backend_busy`, with the
daemon's own words in the message and no mention of a duplicate agent: the
agent retries it, the scheduler steers the replacement away from the host, and
if the daemon finishes the container after all it is an untracked orphan the
agent's sweep removes. A name taken again after Zoomies removed its own, or a
name nobody can inspect with no create of ours on record, is a conflict finding
too, and the message says which. The daemon has answered, so socket repair is
not the advice; check for duplicate agents connected to the same runtime. A
conflict is never raised for a daemon that did not answer, and a name a daemon
has leaked costs one runner row rather than the job, because a replacement
runner always gets a fresh name. Recovery never reruns registration inside an
existing runner container.

### GitHub says a runner is still running a job during cleanup

A busy registration is a deferred cleanup, not evidence that the GitHub App has
lost permission. Zoomies leaves busy registrations alone and rechecks them every
ten minutes. When an idle listing races with a newly busy response to deletion,
cleanup is deferred in the same way. Waiting observations do not increment the
failed-delete count or reset the age of an existing warning.

Housekeeping also compares terminal rows with the complete, successful GitHub
listing. If GitHub has already removed a registration, Zoomies clears that side
of the cleanup record, including warnings left by earlier releases. A failed or
incomplete listing cannot prove absence. GitHub confirmation never clears a
separate host/container cleanup failure.

If GitHub still reports a runner busy after hours, inspect the workflow run's
actual status. Allow real work to finish; Zoomies does not cancel workflows or
force-delete busy registrations to clear a warning. A persistently stale GitHub
busy flag needs investigation on GitHub. Existing warnings containing the older
“currently running a job” message now get this advice too.

### Starts delayed behind other runners

Runner starts keep the scheduler's priority and round-robin allocation order
through registration admission. The default `scheduler.registration_concurrency`
of one bounds concurrent credential requests per installation; increasing it
is not required to give another pool its turn.

A queued create carries the fleet's `scheduler.provision_timeout`, or the pool's
provision timeout override, as an absolute start deadline. An agent refuses to
start a new workload after that deadline or a known GitHub token expiry, including
before a backend-busy retry. It reports a registration failure so normal cleanup,
start backoff and reconciliation can replace the attempt with fresh credentials.
An existing workload is still adopted on redelivery, even after the deadline;
expiry never authorises removing a runner that may be working. A zero provision
timeout disables that queue deadline, but does not extend GitHub token validity.
These checks require an updated agent and synchronised controller/host clocks.
They bound waiting before creation, not the registration time of an already
started workload; the existing provision timeout still supervises registration.

### Runner exits with code 7

GitHub's runner uses exit code 7 when its version is outdated. Zoomies reports
this as a configuration failure with update guidance, and uses the existing
start-failure backoff to avoid a rapid replacement loop. Update the pool's runner
image or process runner version and check its pull policy. Zoomies does not
silently replace an explicitly pinned image or version.
