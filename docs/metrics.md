---
icon: material/chart-line
title: Prometheus metrics for your runner fleet
description: >-
  Every Prometheus metric Zoomies exposes, what it measures and what to alert
  on: fleet gauges, job counters and startup histograms.
---

# Metrics

The controller exposes Prometheus metrics at `/metrics`. They are the same
numbers the Overview draws, without the browser, and they are how you keep a
history of everything that moves minute to minute: Zoomies stores enough of
those to answer "what is happening now" and leaves their past to whatever you
already scrape with. What it does keep is the usage ledger, every finished
runner's session for a year (`retention.runner_sessions`) and a daily roll-up
of runner-hours and cost per pool, host and installation that is never pruned,
so the [usage report](api-surface.md) answers "how many runner-hours did we use
last month, and what did they cost" however short `retention.runners` is. Job
counts, execution time and queue waits still come from job rows and go with
`retention.jobs`.

**The agent exposes nothing.** Everything below is the controller's. Agent-side
work still reaches Prometheus, because the agent reports what it did and the
controller observes the result; the runner-startup histograms are all measured
this way.

## Reaching the endpoint

| Setting | Default | What it does |
| --- | --- | --- |
| `metrics.enabled` | `true` | When false the route is never registered, so the path 404s rather than 403s. |
| `metrics.path` | `/metrics` | Mounted at the root, not under `/api/v1`. A leading slash is added if you leave it off, and a path that collides with another mount is refused at startup. |
| `metrics.public` | `false` | Serves without authentication. Raises the `metrics.public` warning, because anyone who can reach it learns the shape of the fleet. |

Authenticated is the default: a scraper needs a token with the `metrics:read`
scope, which the viewer role already carries.

```sh
zoomies tokens create --name prometheus --role viewer --scope metrics:read
```

A session cookie works too, which is what makes the endpoint readable in a
browser while you are signed in. Sending `Accept: application/openmetrics-text`
gets OpenMetrics rather than the classic text format.

The Go runtime's `go_*` and `process_*` families are exposed alongside these.

## The fleet, right now

These five are read from the database on every scrape rather than kept in
memory, so they are always current and never drift.

| Metric | Type | Labels | What it is |
| --- | --- | --- | --- |
| `zoomies_runners` | gauge | `pool`, `state` | Runners by pool and state. The main shape-of-the-fleet series. |
| `zoomies_jobs_queued` | gauge | `pool` | Jobs waiting for a runner, under the pool that claimed them. This is the backlog worth alerting on. Work an operator removed from the queue is not waiting for anything and is not counted, nor is a job whose workflow run has been cancelled, from the moment GitHub accepts the cancellation rather than when it reports the job over. Paused work is still waiting and is still counted. |
| `zoomies_hosts` | gauge | `state` | Agent hosts, by `healthy`, `unhealthy` or `cordoned`. |
| `zoomies_host_capacity` | gauge | - | Runner slots across healthy, uncordoned, compatible hosts: what their operators set, or (on a host given a standard runner size) what its machine holds of that size, up to the capacity set. A host whose agent speaks a protocol this controller does not is left out, though `zoomies_hosts` still counts it as healthy. |
| `zoomies_host_effective_capacity` | gauge | - | The same slots as the hosts' throttles leave them. Equal to the previous while no host is throttled; the gap between the two is the throttle. |
| `zoomies_host_capacity_used` | gauge | - | Slots occupied on healthy, uncordoned, compatible hosts; the same hosts the two capacity figures count, so dividing by the effective figure gives utilisation. Runners still finishing on a cordoned or silent host are not in it; `zoomies_runners` counts every live runner. |
| `zoomies_host_cpu_usage_percent` | gauge | `host` | Recent whole-host CPU occupied, including I/O wait and steal. Missing when stale or unmeasured. |
| `zoomies_host_io_wait_percent` | gauge | `host` | Recent whole-host share of CPU time spent idle with work waiting on disk. `cpu_usage_percent` counts that time as busy, so a build stalled on a saturated disk reads as a host hard at work without this. Missing when stale or unmeasured. |
| `zoomies_host_steal_percent` | gauge | `host` | Recent whole-host share of CPU time the hypervisor kept from this virtual machine. `cpu_usage_percent` counts that time as busy, so a host that is being starved by its provider reads as one hard at work without this: a host at 70% busy with 40% of it steal is doing about 30% of its own work. Missing when stale or unmeasured, and on a kernel that does not report it, which is not a machine that was never starved. Nothing the scheduler decides is judged on it. |
| `zoomies_host_disk_total_bytes` | gauge | `host` | Size of the filesystem holding the agent's work directory. Missing when the host has not measured it, which is not a full disk. |
| `zoomies_host_disk_free_bytes` | gauge | `host` | Space a runner may still write to on that filesystem, which is less than the space unused by the reserve the filesystem keeps for root. Missing when the host has not measured it. |
| `zoomies_host_disk_bound` | gauge | `host` | 1 while the host has been waiting on its disk for at least ten minutes with I/O wait above 20%, 0 otherwise. Reported for every host, so a threshold rule keeps matching when nothing is wrong; `zoomies_host_usage_fresh` says whether a zero has a recent measurement behind it. The same condition drives the `pool.tmpfs_suggested` advice. |
| `zoomies_host_memory_available_bytes` | gauge | `host` | Recent available memory including reclaimable cache. Missing when stale or unmeasured. |
| `zoomies_host_memory_pool_bytes` | gauge | `host` | Memory the host can still [lend to running jobs](elastic-memory.md): what no runner's guarantee needs and the host measured as free, less the floor it keeps for itself. Missing for a host with no runner on a pool that has the memory valve on. |
| `zoomies_host_memory_lent_bytes` | gauge | `host` | Memory the host's runners hold beyond what they were created with. A loan is not taken back, so it falls only as the runners that hold it go. Missing for a host with no runner on a pool that has the memory valve on. |
| `zoomies_host_admission_held` | gauge | `host` | 1 while measured CPU or memory pressure holds new starts; running jobs continue. |
| `zoomies_host_usage_fresh` | gauge | `host` | 1 when usage is less than 90 seconds old; 0 when placement falls back to reservations. |
| `zoomies_host_load_average_1m` | gauge | `host` | Recent whole-host one-minute load average. Missing when stale or unmeasured. Past twice the host's CPUs while the CPU is at least 85% busy it is what throttles the host; on its own it is not a pressure signal, because it also counts tasks blocked on I/O. |
| `zoomies_host_runtime_recovering` | gauge | `host` | 1 while the host's agent reports its container runtime in a recovery cooldown (new starts held until one recovery attempt) and 0 otherwise. Reported for every host. The drawer's `host.runtime_recovering` says which failure it is and when the attempt is due. |
| `zoomies_host_throttle_level` | gauge | `host` | The rung of the throttle ladder the host is on after sustained pressure, 0 to 3. Reported for every host, throttled or not, so a threshold rule keeps matching when nothing is wrong. |
| `zoomies_host_os_checks` | gauge | `host`, `state` | The checks on a host's latest [OS report](host-health.md) that need attention, by `warning`, `error`, `skipped`, `suggestion` or `accepted`. The first three count only what `zoomies doctor` counts by default (the safe tier, without optional checks) and are the numbers the host page and the `host.os_health` problem use; a pending reboot is not one of the warnings, because `zoomies_host_reboot_pending` says it. `suggestion` is a warning that is only a choice, from another tier or optional. `accepted` is a counted warning an operator has accepted as deliberate: it is no longer in `warning`, so a rule on `warning` keeps meaning unaccepted checks, and the host page and `zoomies doctor --host --verbose` show who accepted it and why, and `zoomies hosts list` shows how many. All five are reported for every host with a report, zeroes included, so a threshold rule keeps matching when nothing is wrong; there is no `ok` state, so the five do not add up to the number of checks. Missing for a host that is offline, has sent no report or sent only a container's partial one. Counts only, never the name of a check. |
| `zoomies_host_reboot_pending` | gauge | `host` | 1 while the host's latest OS report says an update is waiting for a reboot, 0 otherwise. Missing in the same cases as the series above. The drawer's `host.reboot_pending` is an info note, so this is for finding hosts that are overdue for one rather than for paging. |
| `zoomies_host_health_report_age_seconds` | gauge | `host` | How old the host's latest OS report is, by the host's own clock, and never below zero. It is the freshness signal: on a native agent, a host whose collector has stopped is still reported and its age climbs, so a value above 600 is the same ten minutes as `host.health_stale`. On a Docker or Compose installation a stopped `zoomies-host-health.service` makes the series disappear instead, because the container's own partial report takes over; alert on its absence too (see [what it cannot see](host-health.md#what-it-cannot-see)). Missing in the same cases as the series above. |
| `zoomies_host_allocatable_cpus` | gauge | - | CPUs across healthy, uncordoned, compatible hosts, less each host's reserve. |
| `zoomies_host_allocatable_memory_bytes` | gauge | - | The same for memory. |
| `zoomies_host_reserved_cpus` | gauge | - | What the live runners have promised away, as of the last scheduling pass. |
| `zoomies_host_reserved_memory_bytes` | gauge | - | The same for memory. Divide by the allocatable pair for "how full are the machines", which is a different question from how full the slots are. |
| `zoomies_job_queue_age_seconds` | gauge | `pool` | How long the oldest job still waiting has been waiting. Zero when the pool has nothing queued, and counted over the same jobs as the depth; an item removed from the queue would otherwise climb here for ever. |
| `zoomies_github_paused` | gauge | `installation` | 1 while that installation is inside its GitHub rate-limit backoff and every background sweep is standing down from it. |
| `zoomies_provider_machines` | gauge | `provider`, `state` | Machines a provider is renting, by state. Every state is reported including the zeroes, so a provider that has stopped buying is visible rather than absent. |
| `zoomies_provider_machines_quarantined` | gauge | - | Machines whose ownership could not be proved. Nothing will move one until a person does, so this is a queue of work rather than a shape, alert on any sustained non-zero value. |
| `zoomies_update_available` | gauge | - | 1 while the release `updates.mode` would take is newer than the build this controller is running, and 0 otherwise. A release still waiting out `updates.soak` counts: this says a newer one exists, and `GET /updates` says when `auto` will take it. It is 0 while `updates.mode` is `off`, until the release list has been read, and for a build that is not from a release, and it is reported at 0 as well as 1 so a rule on how long a release has been waiting has a series to match before there is one. The `controller.update_available` notice is separate: it still follows GitHub's latest release while the mode is `off`. |

**Configured and effective slots are kept apart rather than one replacing the
other.** The effective figure is the utilisation denominator while a throttle
stands (it is what `free` is measured against, on the Hosts page and in the
scheduler) and the configured one is what the operator set, so an alert on
"the fleet shrank" can tell a host somebody resized from a host the controller
stepped down. `zoomies_host_throttle_level` names which.

**Slots and resources answer different questions too.** `zoomies_host_capacity`
counts what the fleet will *take*; the allocatable and reserved pairs say
whether the machines can carry it. A fleet with slots free and no memory left is
the case the slot gauges cannot describe, and it is the one somebody is looking
for when the queue will not drain. Disk is deliberately not in the reserved
pair: free disk already contains what the runners there have written.

**Queue depth and queue age answer different questions.** Ten jobs queued for
four seconds is a fleet working; one job queued for forty minutes is a fleet
that has stopped, and `zoomies_jobs_queued` reads lower for the second. Alert on
the age, and use the depth for capacity planning.

The pause gauge is **per installation**, because the backoff is: a fleet with
two installations, one of them rate-limited, is a fleet half working, and only
the label says which half. It reports 0 for every installation that is not held,
so a threshold rule keeps matching when nothing is wrong.

`zoomies_runners{state}` covers the live states only, `provisioning`,
`registering`, `idle`, `busy`, `draining` and `failed`. There is no `removed`
series, because a removed runner is not a runner.

**These five vanish rather than going to zero if the database cannot be read.**
The scrape logs a warning and returns what it has, so an alert on these should
use `absent()` as well as a threshold; a rule that only checks for a high value
will not fire when the numbers stop arriving altogether.

## What the fleet has done

| Metric | Type | Labels | What it is |
| --- | --- | --- | --- |
| `zoomies_jobs_total` | counter | `pool`, `conclusion` | Jobs seen to completion. The denominator for every other job rate. `conclusion` is GitHub's, or `unknown` when it sent none. |
| `zoomies_jobs_runner_lost_total` | counter | `pool` | Jobs whose runner died before GitHub reported the job over. These are the fleet's failures rather than the workflow's, and any sustained rate is worth waking up for. |
| `zoomies_job_reruns_total` | counter | `pool`, `trigger` | Re-runs Zoomies has asked GitHub for. `trigger` is `operator` for the button on a job and `fleet_fault` for [`scheduler.auto_rerun`](configuration.md#schedulerauto_rerun-and-schedulerauto_rerun_limit). A rising `fleet_fault` rate is the fleet breaking jobs and paying to run them again: read it beside `zoomies_jobs_runner_lost_total` rather than on its own. |
| `zoomies_jobs_sized_total` | counter | `basis`, `class`, `mode` | Jobs put in a size class when they were queued, by how the class was decided (`explicit` for a size label in `runs-on`, `pin`, `history` or `default`) the class, and the [`scheduler.size_routing`](configuration.md) mode. Counted once for each job, by the delivery that classed it, and only for a job a pool of this fleet answers: a job for GitHub's own runners is not classed. Absent while size routing is `off`. |
| `zoomies_jobs_ran_by_class_total` | counter | `class`, `ran_class`, `mode` | Classed jobs by the class they were put in and the class of the host that took them. Where the two differ the job ran somewhere other than where it was classed; for a job that only asked for the base label that is GitHub choosing the runner rather than a fault. Read the share of `class` ≠ `ran_class` under `shadow` before turning routing `on`. |
| `zoomies_jobs_rerouted_total` | counter | `from`, `to` | Queued jobs sent to another size class because their own had no pool, or no room for as long as `scheduler.size_fallback_wait`. |
| `zoomies_job_failures_total` | counter | `pool`, `domain`, `fault` | Job failures split by whose they are. `domain` is `fleet` or `workflow`; `fault` is the category (`out_of_memory`, `host_lost`, `image`, `registration`, `backend`, `backend_busy`, `container_conflict`, `config`, `out_of_disk`, `removed`, `runner_exited`) and is empty for a workflow's own failure. The fleet domain is the same set of jobs as `zoomies_jobs_runner_lost_total`, which is kept so an alert written against it does not disappear on upgrade. |
| `zoomies_runner_start_failures_total` | counter | `pool`, `fault` | Runners that failed before they could ever take a job, by category. These reach no job at all (the job they were meant for stays queued and waits for the next one) so a pool climbing here while its queue never moves is a fleet failing with nothing in the failed-jobs count to show for it. |
| `zoomies_registrations_deferred_total` | counter | `installation` | Runner creations held back because the installation was already at `scheduler.registration_concurrency` credential requests in flight. The scheduler had already chosen a host for each of them, so this counts work deferred rather than work refused: the demand is kept and a later pass takes it. A rising rate alongside a growing queue means runners are appearing slowly for a reason no number of extra hosts will change. |
| `zoomies_scaling_events_total` | counter | `pool`, `direction` | Scheduler decisions that changed a pool's size, `up` or `down`. Flapping shows up here first. |
| `zoomies_webhook_deliveries_total` | counter | `status` | Inbound deliveries by `accepted`, `rejected` or `error`. A rising `rejected` count is a signing-secret mismatch or somebody probing. |
| `zoomies_runner_cleanups_total` | counter | `outcome` | Attempts to take a runner off its host: `succeeded`, or `failed` and recorded on the runner's row. This is the half of a runner's life that goes wrong on the host rather than in the fleet, so it appears in no other series here. |
| `zoomies_reconcile_errors_total` | counter | - | Reconcile passes that failed. A pass that fails observes no duration, so without this a controller deciding nothing looks exactly like one with nothing to decide. |
| `zoomies_agent_polls_shed_total` | counter | - | Task polls answered with a backoff because the controller was holding too many at once. A fleet that keeps working while every host hears about its tasks a little later moves nothing else here, so this is the only place that pressure shows. |
| `zoomies_agent_requests_limited_total` | counter | `limit` | Agent requests refused or cut short by a per-host limit: `rate` (a heartbeat, result or report over the host's budget, answered 429), `poll` (a second task poll while the host already has one held, answered at once and empty) and `runners` (a heartbeat or report carrying more runners than any host runs, answered 413). A well-behaved agent never reaches any of them, so a non-zero rate is one misbehaving host; the controller's log names it. |
| `zoomies_log_relay_dropped_bytes_total` | counter | - | Relayed runner output dropped because one stream went over its byte budget of a megabyte a second. The relay drops rather than waits, so a flood shows here and as gaps in the viewer, never as a stalled agent. |
| `zoomies_github_api_requests_total` | counter | `installation`, `result` | GitHub API calls by outcome: `ok`, `rate_limited`, `forbidden`, `not_found`, `error`. Where rate-limiting and a broken installation become visible. |
| `zoomies_kennel_github_requests_total` | counter | `result` | The part of the line above that was made for Kennel Club, by the same outcomes. Read it against the installation's hourly limit before raising `kennel.api_budget_percent`: the budget is a share of that limit, and this is what it was spent on. |
| `zoomies_kennel_findings_opened_total` | counter | `code` | Findings Kennel Club has raised, by check. One that comes back after a waiver ended is not counted again. |
| `zoomies_kennel_findings_closed_total` | counter | `code` | Findings that stopped being reported, fixed, or gone with the repository's jobs. A check whose findings are mostly closed is earning its place. Waived ones are counted apart. |
| `zoomies_kennel_findings_waived_total` | counter | `code` | Open findings a waiver now covers. When most of one check's findings end up here, the check is wrong for this fleet and the severity, the wording or the check itself should change. |
| `zoomies_kennel_rate_limit_holds_total` | counter | - | Holds that began because a Kennel Club read was refused by GitHub. The target is zero; any is a defect in the budget, and the problems list says which installation is held. |
| `zoomies_provider_operations_total` | counter | `kind`, `outcome` | Provider operations by what was attempted (`create`, `start`, `stop`, `bootstrap`, `delete`) and how it went: `ok`, `ambiguous`, `quota`, `unreachable` or `refused`. `ambiguous` is separated from the failures because it means something different: a create that failed cost nothing, and a create whose answer was lost may already be a machine somebody is paying for. Any sustained rate of it is worth looking at. |
| `zoomies_host_runtime_failures_total` | counter | `kind` | Container-runtime failures agents have reported, each one opening or extending a cooldown on new starts: `unavailable` (the daemon could not be reached) or `timeout` (it did not answer in time). Counted when the controller hears of them, so failures during a controller outage arrive as one step. |
| `zoomies_image_pull_failures_total` | counter | `pool`, `kind` | Runner starts (`kind="start"`) and prewarms (`kind="prewarm"`) that failed because the pool's image could not be made ready on the host. The registry is on the host card and in `host.image_pull_failed` rather than a label, to keep the series bounded. |
| `zoomies_image_prewarms_total` | counter | `pool`, `backend`, `outcome` | Background image preparations by outcome: `prepared`, `cache_hit`, `failed`, or `unknown` for a successful older agent. The hit share says whether shared-image coalescing is saving runtime work. |
| `zoomies_elastic_cpu_decisions_total` | counter | `pool`, `mode`, `outcome` | Elastic CPU plans by pool. `outcome` is `burst`, `base`, `host_busy` (the host was held, throttled, or too busy on CPU or memory to lend anything) or `unsupported_agent`; observe mode records the same decisions without changing quotas. |
| `zoomies_elastic_cpu_job_history_total` | counter | `pool`, `mode`, `verdict` | What a running job's own history said about its CPU, once per job. `verdict` is `unknown` (too few measured runs to say), `scales` (it was held back by its quota often enough that more cores help) or `capped` (it was not, so more cores were idle). `mode` is `shadow` or `on`; only `on` acts on `capped`. See [Per-job ceilings](elastic-cpu.md#per-job-ceilings-from-history). |
| `zoomies_elastic_cpu_job_actions_total` | counter | `pool`, `mode`, `action` | What a job's history changed in an elastic CPU plan, per heartbeat plan like the decisions counter. `action` is `ceiling` (a capped job's ceiling was lowered), `early` (a job known to scale was lent CPU on less use than an unknown one) or `weighted` (it was given a larger share of what was spare). In `shadow` mode the plan is worked out without it and the count is what it would have done. See [Per-job ceilings](elastic-cpu.md#per-job-ceilings-from-history). |
| `zoomies_elastic_memory_decisions_total` | counter | `pool`, `mode`, `outcome` | What the [memory valve](elastic-memory.md) reported of each runner it watches, once per heartbeat. `outcome` is `healthy`, `raised`, `spilled`, `at_ceiling` (a runner held all it may, and wanted more), `pool_empty` or `host_floor` (the host had nothing it could lend), `unmeasured` (the host's memory could not be read, so nothing is lent), `unsupported` (the container runtime cannot raise a live limit), `failed`, or `unreported` for a runner that was not heard from. Observe mode counts what the valve would have done. |
| `zoomies_elastic_memory_near_limit_total` | counter | `pool`, `mode` | Runners that came within a tenth of a memory limit, counted once per runner. It is the evidence of whether a pool's jobs would use the valve at all: a pool that never moves it has no use for the valve. |
| `zoomies_update_attempts_total` | counter | `kind`, `result` | Update attempts that have ended, by what was updated (`controller`, or `host`) and how: `succeeded`, `failed` (the request could not be written to the update folder, the helper refused it, or the upgrade failed; `GET /updates` carries the sentence) or `timed_out` (no answer and no new version in 90 minutes). Counted as an attempt ends, so one in flight is not here; `GET /updates` names it. An attempt cancelled because its host was deleted is closed with the host and not counted. |
| `zoomies_cache_restores_total` | counter | `pool`, `host`, `result` | Cache restore lookups the host's [cache service](persistent-caches.md) answered, as `hit` (the key matched exactly, or a restore key matched as a prefix) or `miss`. Both results are reported for every pool and host that has a service, so a hit ratio needs no `or vector(0)`. Read `hit / (hit + miss)` by pool to see whether a cache is being used. |
| `zoomies_cache_puts_total` | counter | `pool`, `host`, `outcome` | Cache saves by outcome: `started` (the service agreed to take the save), `finalised` (it became an entry), `duplicate` (the same key and version was already stored or being saved, which is what a warm cache answers and is not a fault) and `failed` (the upload was lost, the archive was not the size the job said, or nobody finished the save before it expired). Each started save ends as exactly one of `finalised` or `failed`, so what is left of `started` is saves in flight. |
| `zoomies_cache_evictions_total` | counter | `pool`, `host` | Entries removed to keep the service under the pool's cache size limit. Evictions keeping pace with `finalised` saves say the pool's cache is too small for what it keeps. |
| `zoomies_cache_stored_bytes` | gauge | `pool`, `host` | Bytes of finished entries the host's cache services hold for the pool, as the agent last reported them. A pool with several repository-scoped caches is summed. |
| `zoomies_registry_mirror_lookups_total` | counter | `host`, `result` | Manifest and blob requests the host's [registry mirror](persistent-caches.md#keeping-the-images-a-docker-in-docker-job-pulls) answered, as `hit` (served from the host's disk) or `miss` (fetched from Docker Hub). Both results are reported for every host whose agent says its mirror is on, so a hit ratio needs no `or vector(0)`. A `HEAD` request for a tag is neither. Read `hit / (hit + miss)` by host to see whether the mirror is being used. |
| `zoomies_registry_mirror_served_bytes_total` | counter | `host` | Bytes the mirror sent to the docker-in-docker sidecars that asked. |
| `zoomies_registry_mirror_fetched_bytes_total` | counter | `host` | Bytes the mirror fetched from Docker Hub. Set against the bytes served, the difference is what the sidecars did not have to fetch again, which is the mirror's whole purpose. |
| `zoomies_registry_mirror_upstream_errors_total` | counter | `host` | Requests the mirror could not satisfy because Docker Hub failed it: a rate limit, a server error, an unreachable registry, a transfer that stalled, or a manifest or blob that did not hash to its digest. The sidecar pulls from Docker Hub itself when this happens, so nothing fails. |
| `zoomies_registry_mirror_evictions_total` | counter | `host` | Objects removed to keep the mirror under `agent.registry_mirror.max_bytes`. Evictions keeping pace with `miss` lookups say the mirror is too small for what the sidecars pull. |
| `zoomies_registry_mirror_stored_bytes` | gauge | `host` | Bytes the mirror holds on disk, as the agent last reported them. |
| `zoomies_registry_mirror_upstream_failing_seconds` | gauge | `host` | How long Docker Hub has failed the mirror without a break; `0` while the last thing it asked came back. The agent raises `host.registry_mirror_degraded` after five minutes of it. |
| `zoomies_tool_cache_fills_total` | counter | `pool`, `outcome` | Toolchain versions a [tool cache fill](persistent-caches.md) was asked for, by what became of each: `installed`, `present` (already in the cache), `skipped` (not one a fill can serve) or `failed`; `unknown` is an outcome this controller does not recognise, from a newer agent. A fill that fails as a whole counts every version it was sent as `failed`. Counted by the controller as each answer arrives, so it has no `host` label and a restart of an agent does not reset it. |

Every `pool` label is the pool's **name**, so a query can join these against
the gauges above on `pool`. Work no pool claims is counted under the literal
`unmatched`; a real pool of that name would merge with it, which is a reason
not to name one that.

Every `host` label is the host's **ID**, as `zoomies hosts list` prints it in
its `id` column, not its name, so a query can join the host series against one
another on `host`. The OS health series are counts and nothing else: no check's
name is ever a label or a value, because a check such as Docker log rotation
says which setting a host has not changed. With `metrics.public` on, these
counts are readable by anyone who can reach the endpoint.

The `zoomies_cache_` series are the totals each host's agent keeps for its cache
services and sends on its heartbeat, so they carry the host: an agent restart
starts its totals again at zero, and `rate()` and `increase()` read that as a
counter reset only because the series is the host's own. Sum over `host` after
taking the rate, never before. The controller holds the latest report in memory
for the scrape and nowhere else (it is not in the host's API view or the live
event stream, where it would change with every cache request), so a controller
restart leaves the series absent until each host's next heartbeat. A pool the
controller does not have, and a host that has been deleted, are not reported.

The `zoomies_registry_mirror_` series are the same kind of thing for a host's
registry mirror: the totals its agent keeps, sent on every heartbeat, so they carry
the host and `rate()` reads an agent restart as a counter reset. Only a host whose
agent says its mirror is on has any. They are kept in memory for the scrape and are
not in the host's API view or the live event stream, which carry only whether the
mirror is on and what is wrong with it, because the figures change with every pull.
A value an agent reports below zero is exported as zero.
Hosts whose pools do not use the cache service report none of these series.

`zoomies_image_prewarm_duration_seconds` is the matching histogram, with the
same `pool`, `backend` and `outcome` labels. It measures the complete agent-side
operation, including fast metadata cache hits; compare `prepared` p95 between
backends and watch `failed` rise before reducing refresh intervals.

## How long things take

| Metric | Type | What it is |
| --- | --- | --- |
| `zoomies_job_queue_wait_seconds` | histogram | Queued to picked up. The number that answers "is the fleet big enough?". |
| `zoomies_job_duration_seconds` | histogram | How long jobs ran once started. Capacity planning. |
| `zoomies_job_cpu_throttled_share` | histogram | Share of its CPU enforcement periods a finished job's runner was held back in, by `pool`. Near 1 means the job was limited by its quota and wanted more CPU; near 0 means it was not CPU-bound. This is how a high host load with a low CPU figure is told from a disk bottleneck. Absent for jobs whose agent did not report CPU counters, and while size routing is off, which is when the counters are not recorded. |
| `zoomies_store_write_wait_seconds` | histogram | How long a database write waited for the single writer before it could start. Zoomies has one writer by design, and every heartbeat, webhook, scheduling pass and API write queues for it, so this is where a busy instance slows down first. A p99 climbing into whole seconds means too much is writing at once; past ten, SQLite gives up on the write and GitHub has given up on the webhook it came from. |
| `zoomies_store_write_held_seconds` | histogram | How long each write then held the writer, with every other write waiting behind it. Read beside the wait: a long wait with short holds is a queue, and a long hold is one slow write. A backup holds the writer for its whole copy, so its interval shows here as a spike. |
| `zoomies_reconcile_duration_seconds` | histogram | One reconcile pass, including its GitHub calls. A rising p99 means the control loop is being held up by GitHub rather than by itself. |
| `zoomies_provider_operation_seconds` | histogram | One request to a provider, labelled `kind`. It measures the request, not the clone the request starts: a create that takes four minutes at the hypervisor appears here as the second it took to accept the job. |
| `zoomies_elastic_cpu_target_factor` | histogram | Planned CPU target divided by the runner's guaranteed CPU, labelled by `pool` and policy `mode`. A value of 2 means the planner found room to double the quota. |

## Where the controller's own time goes

The metrics above describe the fleet. These describe the controller: where a
scheduling pass spends its time, what starts one, who is connected to the live
event stream, and how the API is used. They are what to read when the
controller is busy or slow and the fleet is not the reason; the troubleshooting
page walks through them in
[the controller itself is busy](troubleshooting.md#the-controller-itself-is-busy).

| Metric | Type | Labels | What it is |
| --- | --- | --- | --- |
| `zoomies_loop_step_seconds` | histogram | `loop`, `step` | How long one step of a controller loop took. The scheduling pass is timed in its phases, the housekeeping tick in its jobs and the views worked out for the live stream one by one; the table below lists every `loop` and `step`. Read it beside `zoomies_reconcile_duration_seconds`, which is the whole pass: this says which part of a slow one was slow. |
| `zoomies_reconcile_passes_total` | counter | `trigger` | Scheduling passes started, by what started them: `startup`, `timer`, `nudge` or `request`. A controller whose passes are nearly all `timer` is keeping its own pace; one whose passes are nearly all `nudge` is being driven by the fleet. |
| `zoomies_reconcile_nudges_total` | counter | - | Times something asked the scheduler to look again: a heartbeat, a webhook, an API write, or the end of the gap the event stream's figures are paced by. A burst of them costs one pass, so this runs ahead of the `nudge` passes by the number it folded together. |
| `zoomies_event_subscribers` | gauge | - | Clients connected to the live event stream: open browser tabs, MCP clients, anything following changes. |
| `zoomies_derived_skipped_total` | counter | - | Times the statistics, problems and host views for the live stream were not worked out because nothing connected to it asked for them: nobody was connected, or everybody who was had named other kinds of event. While it stays flat and `zoomies_event_subscribers` is above zero, those views are being worked out whenever the pacing allows. |
| `zoomies_derived_paced_total` | counter | - | Times a scheduling pass or housekeeping tick left those views alone because they had been worked out a few seconds before. The gap is five seconds at least and nine times as long as the work took, to at most thirty, so that the work uses about a tenth of the controller's time however large the fleet is. What an operator did skips the gap once, and a pass the gap turns away sets a timer that nudges the scheduler when it ends. Against `zoomies_reconcile_passes_total` it says how many passes found the work done. |
| `zoomies_api_requests_total` | counter | `group`, `status` | Requests served, by route group and status class (`1xx` to `5xx`). The group is the first part of the API path (`hosts`, `jobs`, `agent`), or `ui`, `health`, `metrics` or `mcp`; an API path no route matched is `unmatched`. It is the route that matched that names the group and never the path that was asked for, so the labels do not grow with traffic. A stream (the event stream, a log tail, an agent's task poll) is counted when it ends. |
| `zoomies_api_request_seconds` | histogram | `group` | How long a request took to answer, by route group. A route that holds its connection open for its purpose is left out, because how long one lasted is how long its client stayed. |

The access log records the same requests one by one, and is off unless the log
level is `debug`; these are the version of it that is always on.

The loop and route timings can also be read back without a scraper:
`GET /api/v1/controller/load`, and the `controller_load` MCP tool, give them
since the controller started, longest first, with the machine's busy figure and
the share of it the controller process itself used. That answers "is the busy
machine Zoomies, and which loop", where a scraper's history answers "when".

### The loops and their steps

Every value `loop` and `step` take is listed here, and a step is only timed
where it is named.

| `loop` | `step` | What it covers |
| --- | --- | --- |
| `reconcile` | `host_cleanup`, `snapshot`, `decide`, `apply`, `fallbacks`, `drain` | The scheduling pass in the order it runs: finishing the cleanup of a host that was removed, reading the fleet, deciding (the part that reads no clock and no database), carrying the decision out, routing work no pool claimed, and finishing a transfer's drain. |
| `housekeeping` | `sweep_tasks`, `host_health`, `throttles`, `auto_adjust`, `expire_queued`, `expire_running`, `machine` | The jobs on the thirty-second tick that run every time. `machine` samples the machine the controller itself runs on (see `GET /api/v1/controller/machine`): three small reads of procfs, never a request to Docker or the database. |
| `housekeeping` | `sample`, `prune`, `image_refresh`, `update_check`, `toolchain_scan` | The jobs on that tick that fall due less often: the minute's fleet sample, the hourly retention pass (the one that holds the single writer longest, so read it beside `zoomies_store_write_held_seconds`), and the ones the settings put on an interval. |
| `derived` | `all`, `stats`, `problems`, `kennel`, `updates`, `transfer`, `hosts`, `machines`, `controller_machine` | The views worked out for the live event stream, which the scheduling pass and the housekeeping tick ask for. `all` is one whole run and the rest are its parts. A run is timed when it happens, which is not while nobody asked for any of it and not when the pacing left it alone (`zoomies_derived_paced_total`), and a part is timed only when some subscriber asked for the kind of event it makes. |
| `job_attention` | `refresh` | The thirty-second check of failed runs against GitHub. |
| `enrichment` | `claim`, `work` | The once-a-second look for GitHub lookups to make. `claim` is what the loop costs idle and `work` what it costs when it finds something. |

## Where a slow start actually goes

Five histograms, all labelled `pool` and `backend`, cutting the path from a
queued job to a running one into stages. The last is the whole path; the four
before it say which stage owns a regression.

| Metric | The stage |
| --- | --- |
| `zoomies_runner_queued_to_create_seconds` | Job queued → runner row created. A proxy for scheduler latency: it starts at GitHub's own queued time, so it includes webhook delivery and any configured scale-up delay, and the runner is attributed to the oldest queued job in the pool rather than the job it will run. |
| `zoomies_runner_create_to_container_started_seconds` | Runner created → container started. Where image pulls show up. |
| `zoomies_runner_startup_queue_seconds` | Host startup admission wait for successful creates. |
| `zoomies_runner_dind_ready_seconds` | Sidecar creation and health readiness after its image is available, for successful creates. |
| `zoomies_runner_container_started_to_registered_seconds` | Container started → registered with GitHub. |
| `zoomies_runner_registered_to_ready_seconds` | Registered → idle or busy. |
| `zoomies_runner_queued_to_job_started_seconds` | The whole path. Put this one on the dashboard. |

Two further histograms use the confirmed lifecycle timestamps, with the same
`pool` and `backend` labels:

| Metric | The interval |
| --- | --- |
| `zoomies_runner_eligible_to_create_task_seconds` | Job eligibility → first create task delivered to the job's actual runner host. Observed when the job is linked to its runner, once per job; retries and later stop/remove tasks do not move its end. Includes capacity waits and configured scaling delays after eligibility. GitHub deployment-review holds are excluded. |
| `zoomies_runner_cleanup_duration_seconds` | Runner finished → both host removal and GitHub registration absence confirmed. Includes the configured retention period; a process exit or successful stop alone does not complete it. Repeated confirmations do not add samples. |

Prewarmed runners, jobs whose eligibility was not observed, older runners with
no first-delivery timestamp, and cleanup with a missing confirmation do not
produce a sample. Missing is not zero. Demo installations are excluded. These
histograms describe observations since the controller started; they are not an
exact historical percentile or a count of every attempted job.

For exact historical intervals, the runner API exposes `create_task_issued_at`,
`host_removed_at`, `registration_deleted_at` and `cleaned_up_at`; join the job's
`runner_id` and `eligible_at`. The runner details show the separate timestamps.
Older cleanup timestamps are retained as `cleanup_estimated_at`, labelled as
estimates, and never used as confirmed completion. Compare scheduling figures
with the scheduler interval and available capacity; compare cleanup duration
with retention before interpreting either as a delay.

## Per-installation report

The histograms above are what the controller has seen since it started. The
per-installation report is the other kind of answer: an operator's own record,
over a month or any window up to a year, of how well each GitHub App
installation has been served, how long its jobs waited on the fleet, how many
the fleet broke, and whether the runners it started were cleaned up. It is
computed exactly from stored timestamps, not from histogram buckets, and it is
the section of the Usage page that opens on one installation, the
`GET /api/v1/installations/{id}/report` route, and, grouped by installation,
the extra columns of `/api/v1/usage.csv` ([API surface](api-surface.md)).

The window is moved back to the UTC midnight it begins in, so every day in it
is whole. A job belongs to the day it was first observed (`Job.QueuedAt`) and
a runner to the day it finished.

### Counts

| Figure | Exactly |
| --- | --- |
| **Observed** | Every job first observed in the window for the installation (`Job.InstallationID`), whatever became of it, including jobs no pool claimed and jobs held for a deployment review. |
| **Eligible** | Observed jobs with `Job.EligibleAt` set: a pool claimed the labels and GitHub was not holding the job for a review, so the fleet could act on it. |
| **Created for** | Eligible jobs that ran on a runner this fleet created, whose first create task (`Runner.CreateTaskIssuedAt`) was issued at or after the job became eligible. That is a runner started while the job was waiting, as opposed to one already there. |
| **Ran here** | Jobs that ran on any runner this fleet created (`Job.RunnerID` set), including one prewarmed or left idle by an earlier job. *Ran here* minus *created for* is the jobs an already-waiting runner took. |
| **Ran elsewhere** | Jobs GitHub gave to a runner this fleet did not create: GitHub reported a runner name that matches no runner here. A GitHub-hosted runner, or another fleet's. |
| **Fleet fault** | Jobs carrying a `fault_kind`; the `fleet` domain of `zoomies_job_failures_total`: the runner died under the job or never worked. A workflow's own failure is not one. |
| **Cleanup pending** | Runners of the installation's pools that finished in the window and whose cleanup has not been confirmed: the host has not confirmed removal, GitHub has not confirmed the registration is gone, or both. A runner pruned in that state stays pending for good. |
| **Cleanup converged** | Runners that finished in the window with `Runner.CleanedUpAt` set, both confirmations seen. |

### Timings

Each is an exact percentile of intervals with both ends recorded. A pair with
either end missing is left out rather than counted as zero, and the response
says how many samples each figure is from. A sample belongs to the window its
interval starts in.

| Figure | From | To |
| --- | --- | --- |
| **Eligible to first create task** | `Job.EligibleAt` | `Runner.CreateTaskIssuedAt` of the runner that ran it, for the jobs counted as *created for*. It includes capacity waits and any configured `scheduler.scale_up_delay` after eligibility. |
| **Create to registered** | `Runner.CreateTaskIssuedAt` | `Runner.RegisteredAt` |
| **Cleanup convergence** | `Runner.FinishedAt` | `Runner.CleanedUpAt`. It includes the configured runner retention before removal. |

The percentile method is **nearest rank**: the p-th percentile of *n* sorted
samples is the sample at 1-based rank ⌈p/100 × n⌉. It always answers with an
interval that was actually observed, never an interpolation between two. Worked
through for the sets the store's tests use:

| Samples (seconds) | p50 | p95 |
| --- | --- | --- |
| 2, 4, 10 (odd, *n* = 3) | rank ⌈1.5⌉ = 2 → **4** | rank ⌈2.85⌉ = 3 → **10** |
| 20, 30, 40, 50 (even, *n* = 4) | rank ⌈2⌉ = 2 → **30**, not the 35 an average would give | rank ⌈3.8⌉ = 4 → **50** |

With fewer than twenty samples the p95 is the largest, which is honest about
how little there is to go on.

### Where the figures come from, and where they stop

Job rows are pruned after `retention.jobs` and runner rows after
`retention.runners`, so a month read from the rows alone would be short. Two
records outlive them:

- **The counts** are rolled up by the prune loop into one row per installation
  per UTC day before the rows go. A day closes once every job observed on it
  has completed and every runner created on it has a session; a job that never
  completes stops holding its day when the jobs prune would delete it, and is
  counted as it stood. Days the roll-up has absorbed are read from it, later
  moments from the rows. Neither jobs nor runner sessions are pruned before the
  day they belong to has been counted.
- **The timings** are read from runner sessions (kept for
  `retention.runner_sessions`, a year by default) and from the rows still
  here. A percentile cannot be summed across days, so the roll-up keeps no
  timings at all rather than an approximation of them.

The response carries `counts_from` and `timings_from`. When either is later
than the window's start, that half of the report does not cover the part of the
window before it (the records were pruned before anything kept them, or
predate the build that started keeping them) and `unavailable` says so in
words. The figures are then for the rest of the window, never an estimate of
the whole. Sessions recorded before the timings columns existed have no create
task or eligibility on them and give no scheduling or registration sample.

## Machines a fleet is renting

Present only when a [provider](providers.md) is configured.

| Metric | Type | Labels | What it is |
| --- | --- | --- | --- |
| `zoomies_provider_machines` | gauge | `provider`, `state` | Machines by provider and lifecycle state, read from the rows at scrape time so it cannot drift across a restart. |
| `zoomies_provider_machines_quarantined` | gauge | - | Machines whose ownership could not be proved. Nothing will act on one until a person does, so this is a queue of work rather than a shape: **alert on it above zero**. |
| `zoomies_provider_operations_total` | counter | `kind`, `outcome` | Provider operations, by what was attempted and how it ended: `ok`, `ambiguous`, `quota`, `unreachable` or `refused`. `ambiguous` is its own value on purpose; a create that failed costs nothing, and a create whose answer was lost may already be a machine somebody is paying for. |
| `zoomies_provider_operation_seconds` | histogram | `kind` | How long one provider request took. It measures the request, not the clone the request starts. |

## Build information

`zoomies_build_info` is a gauge that is always 1, labelled `version` and
`commit`. It is there to be joined against: it tells you which build a series
came from, which matters while a fleet is mid-upgrade.

## A starting point for alerts

Four rules cover most of what goes wrong, and none of them is about a machine
being down:

* `zoomies_jobs_queued` above zero for longer than a job normally waits, which
  is the fleet failing at its one job.
* Any sustained `rate(zoomies_jobs_runner_lost_total[15m])`, because that is
  work being lost rather than failing. The same question with the reason
  attached is
  `sum by (fault) (rate(zoomies_job_failures_total{domain="fleet"}[15m]))`,
  which is the one to put on a dashboard: it says which of your problems this
  is, and the fix differs for every category.
* Any sustained `rate(zoomies_runner_start_failures_total[15m])`, which is the
  failure that shows up nowhere else. A pool that cannot start a container
  fails silently: the jobs stay queued, nothing is marked failed, and the fleet
  reads as busy. Alert on it separately from the line above.
* `zoomies_job_queue_age_seconds` above the longest wait you would accept,
  which is the same question as the first rule asked in the units somebody
  actually complains in.
* Any sustained `rate(zoomies_reconcile_errors_total[15m])`, or
  `zoomies_github_paused` stuck at 1: both are the control loop not running,
  which no gauge about the fleet's shape will show you.
* `zoomies_hosts{state="unhealthy"}` above zero.
* `zoomies_host_throttle_level` above zero for longer than a job takes, which
  is a host with too many slots for its machine rather than a host having a
  bad afternoon.
* `zoomies_host_disk_bound` at 1 for longer than a build takes, or
  `rate(zoomies_job_cpu_throttled_share_sum[30m]) / rate(zoomies_job_cpu_throttled_share_count[30m])`
  climbing, which are the two halves of "the host is slow because of its disk"
  and "the job wanted more CPU than its quota". The first is advice for a
  pool's scratch folders; the second is a reason to raise a runner's size.
* `zoomies_host_os_checks{state="error"} > 0` and
  `zoomies_host_health_report_age_seconds > 600` are the two worth a page: an
  error is a check that could not run, so nobody knows what that host is
  doing, and ten minutes without a report is a collector that has stopped:
  the same ten minutes after which the drawer raises `host.health_stale`. On a
  Docker or Compose installation that collector's stopping makes the series
  vanish rather than climb, so a rule there wants
  `absent(zoomies_host_health_report_age_seconds{host="host_example"})` as well.
* `sum(zoomies_host_os_checks{state="warning"})` is a ticket and never a
  page, because a stock host carries some warnings for ever. The useful
  question is whether a host got worse, which is
  `delta(zoomies_host_os_checks{state="warning"}[1d]) > 0`.
* Nothing on `state="suggestion"`. Those are choices the operator has not
  made, and the drawer raises nothing for them either.
* `absent(zoomies_runners)`, which catches the case above where the gauges stop
  being reported at all.

The [problems drawer](problem-codes.md) answers a different question; it says
what is wrong *now*, in sentences, with a fix. Metrics say what has been
happening. An operator wants both.
