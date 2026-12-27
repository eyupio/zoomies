package controller

import (
	"context"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"

	"github.com/eyupio/zoomies/internal/scheduler"
	"github.com/eyupio/zoomies/internal/store"
	"github.com/eyupio/zoomies/internal/version"
)

// collectTimeout bounds the database work one scrape may do. Prometheus
// scrapes on a schedule and does not wait patiently; a slow query must fail
// the scrape rather than pile requests up.
const collectTimeout = 5 * time.Second

// metrics holds the collectors the API serves at /metrics.
//
// The counters and histograms are updated where the events happen. The gauges
// are not stored at all: they are read from the database at scrape time by
// fleetCollector, so they cannot drift from the fleet the way a cached counter
// would after a restart.
type metrics struct {
	reg *prometheus.Registry

	jobsTotal                        *prometheus.CounterVec
	jobsRunnerLost                   *prometheus.CounterVec
	jobReruns                        *prometheus.CounterVec
	jobFailures                      *prometheus.CounterVec
	jobsSized, jobsRan, jobsRerouted *prometheus.CounterVec
	runnerStartFailures              *prometheus.CounterVec
	queueWait                        prometheus.Histogram
	jobDuration                      prometheus.Histogram
	// jobCPUThrottled is how often a finished job's runner was held back by
	// its CPU quota. It is the figure that tells a job that wanted more CPU
	// from one that was merely busy, and it is why a high host load with a low
	// CPU figure is not automatically a disk problem.
	jobCPUThrottled                                                                              *prometheus.HistogramVec
	startupWait, dindReady                                                                       *prometheus.HistogramVec
	queuedToCreate, createToContainer, containerToRegistered, registeredToReady, queuedToStarted *prometheus.HistogramVec
	scalingEvents                                                                                *prometheus.CounterVec
	registrationsDeferred                                                                        *prometheus.CounterVec
	webhookDeliveries                                                                            *prometheus.CounterVec
	githubRequests                                                                               *prometheus.CounterVec
	kennelRequests, kennelOpened, kennelClosed, kennelWaived                                     *prometheus.CounterVec
	kennelHolds                                                                                  prometheus.Counter
	reconcileDuration                                                                            prometheus.Histogram
	// loopStep is where a loop's time goes, by loop and step. reconcileDuration
	// says a pass was slow; this says which part of it was.
	loopStep *prometheus.HistogramVec
	// reconcilePasses and nudges together say whether the control loop is
	// keeping its own pace or being driven by the fleet, and how many wake-ups
	// the single-token channel folded into each pass.
	reconcilePasses *prometheus.CounterVec
	nudges          prometheus.Counter
	// derivedSkipped counts the times the computed views were not worked out
	// because nobody was watching, and derivedPaced the times they were left
	// alone because they had been worked out a moment before.
	derivedSkipped prometheus.Counter
	derivedPaced   prometheus.Counter
	// apiRequests and apiDuration are the controller's own API as it is used,
	// by route group. They exist because the access log is debug only.
	apiRequests                                    *prometheus.CounterVec
	apiDuration                                    *prometheus.HistogramVec
	storeWriteWait                                 prometheus.Histogram
	storeWriteHeld                                 prometheus.Histogram
	reconcileErrors                                prometheus.Counter
	cleanups                                       *prometheus.CounterVec
	schedulingLatency, cleanupDuration             *prometheus.HistogramVec
	pollsShed                                      prometheus.Counter
	agentLimited                                   *prometheus.CounterVec
	logRelayDropped                                prometheus.Counter
	buildInfo                                      *prometheus.GaugeVec
	providerOperations                             *prometheus.CounterVec
	providerOperationSeconds                       *prometheus.HistogramVec
	runtimeFailures                                *prometheus.CounterVec
	imagePullFailures                              *prometheus.CounterVec
	imagePrewarms                                  *prometheus.CounterVec
	toolCacheFills                                 *prometheus.CounterVec
	imagePrewarmDuration                           *prometheus.HistogramVec
	elasticCPUDecisions                            *prometheus.CounterVec
	elasticCPUJobHistory                           *prometheus.CounterVec
	elasticCPUJobActions                           *prometheus.CounterVec
	elasticCPUFactor                               *prometheus.HistogramVec
	elasticMemoryDecisions, elasticMemoryNearLimit *prometheus.CounterVec
	updateAttempts                                 *prometheus.CounterVec
}

// UnmatchedPool is the `pool` label for work no pool here claims.
//
// A literal rather than an empty string, because Prometheus has no notion of an
// absent label value and a blank one is indistinguishable from a bug. A real
// pool named `unmatched` would merge with it; that is a price worth naming in
// the docs rather than designing around.
const UnmatchedPool = "unmatched"

// poolLabel is the `pool` label value for a pool id, and it is the only place
// that decides what one looks like.
//
// Names, not ids. Every other pool-labelled metric uses the name, and
// zoomies_jobs_total used the id -- so a PromQL query joining a pool's job
// count against its runner count on `pool` silently matched nothing, which is
// the worst kind of wrong for a dashboard.
func (c *Controller) poolLabel(id string) string {
	if id == "" {
		return UnmatchedPool
	}
	if p, err := c.st.GetPool(context.Background(), id); err == nil && p.Name != "" {
		return p.Name
	}
	// A pool deleted between the job finishing and this call still has to be
	// counted somewhere, and its id is the only name left.
	return id
}

func newMetrics(c *Controller) *metrics {
	m := &metrics{
		reg: prometheus.NewRegistry(),
		jobsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_jobs_total",
			Help: "Workflow jobs Zoomies has seen complete, by pool and conclusion.",
		}, []string{"pool", "conclusion"}),
		// A runner the scheduler had already chosen a host for, and did not
		// create, because the installation was at its credential-minting
		// limit. It counts work deferred rather than work failed: the demand
		// stands and a later pass takes it. Without it the limit is invisible
		// -- the pool reports jobs waiting, an operator adds hosts, and the
		// hosts do not help, because hosts were never what ran out.
		registrationsDeferred: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_registrations_deferred_total",
			Help: "Runner creations held back by scheduler.registration_concurrency, by installation. Demand is retained and retried on a later pass.",
		}, []string{"installation"}),
		jobsRunnerLost: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_jobs_runner_lost_total",
			Help: "Jobs whose runner stopped before GitHub reported the job over, by pool. These are the fleet's failures rather than the workflows'.",
		}, []string{"pool"}),
		// Who asked, not whether it worked: a re-run this fleet decided on is
		// spending somebody's GitHub minutes, and an operator turning the
		// setting on wants to see how often it fires before they trust it.
		jobReruns: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_job_reruns_total",
			Help: "Re-runs Zoomies has asked GitHub for, by pool and who asked. trigger is operator for the button on a job and fleet_fault for scheduler.auto_rerun.",
		}, []string{"pool", "trigger"}),
		// The same failures as jobs_runner_lost, split by category, and kept
		// beside it rather than replacing it: an operator whose alert fires on
		// the old series should not have it disappear under them on an
		// upgrade. Sum this one by pool and the two agree.
		jobFailures: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_job_failures_total",
			Help: "Job failures by whose they are and why. domain is fleet or workflow; fault is the category, and is empty for a workflow's own failure. Alert on the fleet domain -- a rise there is this deployment, not somebody's tests.",
		}, []string{"pool", "domain", "fault"}),
		// How size routing is doing, in three counters. The first says what the
		// controller classed jobs as and how it decided; the second says where
		// they ran, which is what an operator reads the rate of "classed
		// medium, ran large" off to decide whether to turn routing on; the
		// third says how often the wait for room ran out. None of them is
		// emitted while size routing is off.
		jobsSized: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_jobs_sized_total",
			Help: "Jobs put in a size class when they were queued, by how the class was decided (explicit, pin, history or default), the class, and the size routing mode.",
		}, []string{"basis", "class", "mode"}),
		jobsRan: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_jobs_ran_by_class_total",
			Help: "Classed jobs by the class they were put in and the class of the host that took them. Where the two differ the job ran somewhere other than where it was classed, which for a job that only asked for the base label is GitHub choosing a runner and not a fault.",
		}, []string{"class", "ran_class", "mode"}),
		jobsRerouted: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_jobs_rerouted_total",
			Help: "Queued jobs sent to another size class because their own had no pool, or no room for as long as scheduler.size_fallback_wait.",
		}, []string{"from", "to"}),
		// Runner starts that failed, which reach no job at all: the job they
		// were meant for stays queued. A pool climbing here with a queue that
		// never moves is the fleet failing without a single failed job to show
		// for it, which is the blind spot this exists to cover.
		runnerStartFailures: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_runner_start_failures_total",
			Help: "Runners that failed before they could take a job, by pool and category.",
		}, []string{"pool", "fault"}),
		queueWait: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name: "zoomies_job_queue_wait_seconds",
			Help: "How long jobs waited between being queued and a runner picking them up.",
			// From "a runner was already idle" to "somebody should look at
			// this": one second to an hour.
			Buckets: []float64{1, 5, 10, 30, 60, 120, 300, 600, 1800, 3600},
		}),
		jobDuration: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "zoomies_job_duration_seconds",
			Help:    "How long jobs took to run once they started.",
			Buckets: []float64{10, 30, 60, 300, 600, 1800, 3600, 7200, 21600},
		}),
		jobCPUThrottled: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "zoomies_job_cpu_throttled_share",
			Help: "Share of CPU enforcement periods a finished job's runner was held back in, by pool. Near 1 means the job was limited by its CPU quota; near 0 means it was not CPU-bound. Absent for jobs whose CPU counters the agent did not report.",
			// The buckets separate a job that briefly touched its quota from
			// one that spent most of its periods waiting on it.
			Buckets: []float64{0, 0.05, 0.1, 0.25, 0.5, 0.75, 0.9, 1},
		}, []string{"pool"}),
		queuedToCreate:        startupHistogram("zoomies_runner_queued_to_create_seconds", "Time from a queued job to runner creation."),
		schedulingLatency:     startupHistogram("zoomies_runner_eligible_to_create_task_seconds", "Time from observed job eligibility to its runner's first create task delivery. Excludes prewarmed runners and unobserved timestamps."),
		cleanupDuration:       startupHistogram("zoomies_runner_cleanup_duration_seconds", "Time from runner finish to confirmed host and GitHub removal, including retention. Excludes missing confirmations."),
		startupWait:           startupHistogram("zoomies_runner_startup_queue_seconds", "Time waiting for the host startup admission slot."),
		dindReady:             startupHistogram("zoomies_runner_dind_ready_seconds", "Time creating and awaiting a healthy Docker sidecar, excluding its image pull."),
		createToContainer:     startupHistogram("zoomies_runner_create_to_container_started_seconds", "Time from runner creation to its container starting."),
		containerToRegistered: startupHistogram("zoomies_runner_container_started_to_registered_seconds", "Time from container start to GitHub registration."),
		registeredToReady:     startupHistogram("zoomies_runner_registered_to_ready_seconds", "Time from registration to the runner becoming idle or busy."),
		queuedToStarted:       startupHistogram("zoomies_runner_queued_to_job_started_seconds", "Total time from queueing to job start."),
		scalingEvents: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_scaling_events_total",
			Help: "Scheduler decisions that changed a pool's size, by direction.",
		}, []string{"pool", "direction"}),
		webhookDeliveries: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_webhook_deliveries_total",
			Help: "Inbound webhook deliveries by outcome; a rising rejected count means a secret mismatch or a prober.",
		}, []string{"status"}),
		githubRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_github_api_requests_total",
			Help: "GitHub API calls by installation and outcome.",
		}, []string{"installation", "result"}),
		// Kennel Club's share of the line above, kept apart so that what it spends
		// can be read against the installation's limit without subtracting what the
		// poller and the scheduler spend. It is the number to watch before anybody
		// raises kennel.api_budget_percent.
		kennelRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_kennel_github_requests_total",
			Help: "GitHub API calls made for Kennel Club, by outcome. Read it against the installation's hourly limit before raising kennel.api_budget_percent.",
		}, []string{"result"}),
		// Opened and closed are what makes "is this check useful" answerable from an
		// operator's own Prometheus: a check whose findings are mostly closed by a
		// change is doing its job, and one whose findings are mostly waived is wrong
		// for this fleet.
		kennelOpened: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_kennel_findings_opened_total",
			Help: "Findings Kennel Club has raised, by check code. A finding that comes back after being waived is not counted again.",
		}, []string{"code"}),
		kennelClosed: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_kennel_findings_closed_total",
			Help: "Findings that stopped being reported, by check code: fixed, or gone with the repository's jobs. Waived findings are counted apart.",
		}, []string{"code"}),
		kennelWaived: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_kennel_findings_waived_total",
			Help: "Open findings that a waiver now covers, by check code. A high share of a check's findings waived means the check is wrong for this fleet.",
		}, []string{"code"}),
		kennelHolds: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "zoomies_kennel_rate_limit_holds_total",
			Help: "Rate-limit holds that began because a Kennel Club read was refused. The target is zero: any is a defect in the budget.",
		}),
		// The single database writer is the design, and the queue behind it is
		// where a busy instance slows down first: every heartbeat, webhook,
		// scheduling pass and API write waits its turn there. The two halves
		// are kept apart because they point at different fixes -- a long wait
		// says too much is writing, a long hold says one write is too slow --
		// and the buckets reach the ten seconds SQLite's busy timeout allows,
		// which is also how long GitHub waits for a webhook to be answered.
		storeWriteWait: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "zoomies_store_write_wait_seconds",
			Help:    "How long a database write waited for the single writer before it could start.",
			Buckets: []float64{.0005, .001, .005, .01, .05, .1, .5, 1, 2.5, 5, 10},
		}),
		storeWriteHeld: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "zoomies_store_write_held_seconds",
			Help:    "How long a database write then held the single writer, every other write waiting behind it.",
			Buckets: []float64{.0005, .001, .005, .01, .05, .1, .5, 1, 2.5, 5, 10},
		}),
		reconcileDuration: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "zoomies_reconcile_duration_seconds",
			Help:    "How long one reconcile pass took, including the GitHub calls it made.",
			Buckets: []float64{.01, .05, .1, .25, .5, 1, 2.5, 5, 10, 30},
		}),
		// A pass that failed observes no duration, so the histogram's count is
		// the number of passes that *worked* and this is the rest. Without it a
		// controller whose every pass fails looks like one that is simply not
		// busy: the duration series goes quiet either way.
		reconcileErrors: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "zoomies_reconcile_errors_total",
			Help: "Reconcile passes that failed. The loop carries on, so a rising count is a fleet deciding nothing while looking idle.",
		}),
		// The buckets start at a millisecond because most steps are a handful
		// of queries, and the interesting ones are the few that are not.
		loopStep: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "zoomies_loop_step_seconds",
			Help:    "How long one step of a controller loop took, by loop and step: the scheduling pass in its phases, the housekeeping tick in its jobs, and the views worked out for the event stream. Read it beside zoomies_reconcile_duration_seconds to see which part of a slow pass was slow.",
			Buckets: []float64{.001, .005, .025, .1, .5, 2.5, 10, 30},
		}, []string{"loop", "step"}),
		reconcilePasses: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_reconcile_passes_total",
			Help: "Scheduling passes started, by what started them: startup, timer, nudge or request. Against zoomies_reconcile_nudges_total it shows how many wake-ups each pass absorbed.",
		}, []string{"trigger"}),
		nudges: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "zoomies_reconcile_nudges_total",
			Help: "Times something asked the scheduler to look again: a heartbeat, a webhook, an API write. A burst of them costs one pass, so this runs ahead of the nudge passes by the amount that was folded together.",
		}),
		derivedSkipped: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "zoomies_derived_skipped_total",
			Help: "Times the statistics, problems and host views for the event stream were not worked out because nothing connected to it asked for them. While this stays flat and zoomies_event_subscribers is above zero, those views are being worked out whenever the pacing allows.",
		}),
		derivedPaced: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "zoomies_derived_paced_total",
			Help: "Times a scheduling pass or housekeeping tick left the statistics, problems and host views for the event stream alone because they had been worked out less than a few seconds before. The gap is five seconds at least and grows with what the work costs, so that it uses about a tenth of the controller's time. What an operator did skips it once, and a pass it turns away is followed by one when it ends.",
		}),
		apiRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_api_requests_total",
			Help: "Requests the controller served, by route group (the first part of the API path, or ui, health, webhook, metrics, mcp) and status class. Long-lived routes (the event stream, a log tail, an agent's task poll) are counted here and left out of the timings.",
		}, []string{"group", "status"}),
		apiDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "zoomies_api_request_seconds",
			Help:    "How long a request took to answer, by route group. A route that holds a connection open for its purpose is not in it.",
			Buckets: []float64{.005, .025, .1, .5, 2.5, 10, 30},
		}, []string{"group"}),
		// Taking a runner away is the half of the lifecycle that leaves
		// something behind when it goes wrong, and it goes wrong on the host
		// rather than in the fleet -- so it is invisible in every other series
		// here, which count what the fleet decided rather than what the host
		// managed.
		cleanups: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_runner_cleanups_total",
			Help: "Attempts to take a runner off its host, by outcome: succeeded, or failed and recorded on the row.",
		}, []string{"outcome"}),
		// A shed poll is the only sign the controller is holding more agent
		// connections than it wants to: the fleet keeps working, each host
		// just hears about its tasks a little later, so nothing else here
		// moves.
		pollsShed: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "zoomies_agent_polls_shed_total",
			Help: "Task polls answered with a backoff because the controller was holding too many at once.",
		}),
		// One series per limit rather than per host: a host id is unbounded
		// cardinality, and the log line that goes with each refusal names it.
		agentLimited: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_agent_requests_limited_total",
			Help: "Agent requests refused or cut short by a per-host limit, by which limit.",
		}, []string{"limit"}),
		logRelayDropped: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "zoomies_log_relay_dropped_bytes_total",
			Help: "Relayed runner output dropped because a stream went over its byte budget.",
		}),
		buildInfo: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "zoomies_build_info",
			Help: "Always 1; the version and commit are in the labels.",
		}, []string{"version", "commit"}),
		// An ambiguous outcome is its own label value rather than a failure,
		// because it is the one that means something different: a create that
		// failed costs nothing and a create whose answer was lost may already
		// be a machine somebody is paying for.
		providerOperations: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_provider_operations_total",
			Help: "Provider operations by kind and outcome: ok, ambiguous, quota, unreachable or refused.",
		}, []string{"kind", "outcome"}),
		providerOperationSeconds: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "zoomies_provider_operation_seconds",
			Help: "How long one provider request took. It measures the request, not the clone it starts.",
			// From "a cached answer" to "this hypervisor has stopped
			// answering": a tenth of a second to five minutes.
			Buckets: []float64{.1, .5, 1, 2.5, 5, 10, 30, 60, 120, 300},
		}, []string{"kind"}),
		runtimeFailures: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_host_runtime_failures_total",
			Help: "Container-runtime failures agents reported, each one opening or extending a cooldown on new starts, by kind: unavailable or timeout.",
		}, []string{"kind"}),
		imagePullFailures: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_image_pull_failures_total",
			Help: "Runner starts and prewarms that failed because the pool's image could not be made ready on the host, by pool and kind: start or prewarm.",
		}, []string{"pool", "kind"}),
		imagePrewarms: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_image_prewarms_total",
			Help: "Background image preparations by pool, backend and outcome: prepared, cache_hit, failed or unknown for a successful older agent.",
		}, []string{"pool", "backend", "outcome"}),
		// Counted here, as each fill's answer arrives, and not taken from an
		// agent's totals: a fill is a task the controller sent and hears the
		// result of, so there is nothing for a restart to reset.
		toolCacheFills: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_tool_cache_fills_total",
			Help: "Toolchain versions a tool cache fill was asked for, by pool and outcome: installed, present (already there), skipped (not one a fill can serve), failed, or unknown for an outcome this controller does not recognise.",
		}, []string{"pool", "outcome"}),
		imagePrewarmDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "zoomies_image_prewarm_duration_seconds",
			Help:    "Time an agent spent satisfying background image preparation, including local metadata cache hits.",
			Buckets: []float64{.001, .01, .1, .5, 1, 2.5, 5, 10, 30, 60, 120, 300, 600, 900},
		}, []string{"pool", "backend", "outcome"}),
		elasticCPUDecisions: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_elastic_cpu_decisions_total",
			Help: "Elastic CPU decisions by pool, policy mode and outcome. Observe mode records the same plan without changing quotas.",
		}, []string{"pool", "mode", "outcome"}),
		elasticCPUJobHistory: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_elastic_cpu_job_history_total",
			Help: "What a job's recent runs said about its CPU when its runner first took it, by pool, mode and verdict: unknown (too few measured runs), scales (held back by its quota often enough to have something to gain from a loan) or capped (never, so a ceiling applies). One per job, not per heartbeat.",
		}, []string{"pool", "mode", "verdict"}),
		elasticCPUJobActions: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_elastic_cpu_job_actions_total",
			Help: "What a job's history changed in an elastic CPU plan, by pool, mode and action: ceiling (a capped job's ceiling was lowered), early (a job known to scale was lent CPU on less use than an unknown one) or weighted (a job known to scale was given a larger share of what was spare). In shadow mode the plan is worked out without it and the action is what it would have done. Counted per heartbeat plan, like the decisions counter.",
		}, []string{"pool", "mode", "action"}),
		elasticCPUFactor: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "zoomies_elastic_cpu_target_factor",
			Help:    "Planned CPU target divided by the runner's guaranteed CPU, by pool and policy mode.",
			Buckets: []float64{1, 1.25, 1.5, 2, 3, 4, 6, 8},
		}, []string{"pool", "mode"}),
		elasticMemoryDecisions: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_elastic_memory_decisions_total",
			Help: "What the memory valve reported of each runner it watches, once per heartbeat, by pool, policy mode and outcome: healthy, raised, spilled, at_ceiling, pool_empty, host_floor, unmeasured, unsupported, failed, or unreported for a runner not heard from. Observe mode counts what the valve would have done.",
		}, []string{"pool", "mode", "outcome"}),
		elasticMemoryNearLimit: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_elastic_memory_near_limit_total",
			Help: "Runners that came within a tenth of a memory limit, by pool and policy mode, counted once per runner: the evidence of whether a pool's jobs would use the valve at all.",
		}, []string{"pool", "mode"}),
		// Counted as an attempt ends and not as it starts, so that the rate of
		// failures is a rate of answers: an attempt in flight is in GET /updates.
		updateAttempts: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zoomies_update_attempts_total",
			Help: "Update attempts that have ended, by what was updated (controller or host) and how: succeeded, failed or timed_out.",
		}, []string{"kind", "result"}),
	}
	m.buildInfo.WithLabelValues(version.Version, version.Commit).Set(1)

	// Read at scrape time, like the fleet gauges: the stream's own count is
	// the truth, and a copy kept here could only drift from it.
	subscribers := prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Name: "zoomies_event_subscribers",
		Help: "Clients connected to the live event stream: open browser tabs, MCP clients, anything following changes. While it is zero the controller skips the views it would otherwise work out for them.",
	}, func() float64 {
		if c.bus == nil {
			return 0
		}
		return float64(c.bus.Subscribers())
	})

	m.reg.MustRegister(
		m.loopStep, m.reconcilePasses, m.nudges, m.derivedSkipped, m.derivedPaced, m.apiRequests, m.apiDuration, subscribers,
		m.jobsTotal, m.jobsRunnerLost, m.jobReruns, m.jobFailures, m.jobsSized, m.jobsRan, m.jobsRerouted, m.runnerStartFailures, m.queueWait, m.jobDuration, m.jobCPUThrottled, m.scalingEvents,
		m.registrationsDeferred,
		m.webhookDeliveries, m.githubRequests, m.kennelRequests, m.kennelOpened, m.kennelClosed, m.kennelWaived, m.kennelHolds, m.reconcileDuration, m.storeWriteWait, m.storeWriteHeld, m.reconcileErrors, m.cleanups, m.pollsShed, m.agentLimited, m.logRelayDropped, m.buildInfo,
		m.providerOperations, m.providerOperationSeconds,
		m.imagePrewarms, m.toolCacheFills, m.imagePrewarmDuration, m.runtimeFailures, m.imagePullFailures,
		m.elasticCPUDecisions, m.elasticCPUJobHistory, m.elasticCPUJobActions, m.elasticCPUFactor,
		m.elasticMemoryDecisions, m.elasticMemoryNearLimit,
		m.updateAttempts,
		m.startupWait, m.dindReady, m.queuedToCreate, m.createToContainer, m.containerToRegistered, m.registeredToReady, m.queuedToStarted,
		m.schedulingLatency, m.cleanupDuration,
		&fleetCollector{c: c},
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)
	return m
}

func startupHistogram(name, help string) *prometheus.HistogramVec {
	return prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: name, Help: help,
		Buckets: []float64{.1, .5, 1, 2.5, 5, 10, 30, 60, 120, 300, 600, 1800}}, []string{"pool", "backend"})
}

func observeDuration(h *prometheus.HistogramVec, pool, backend string, from, to time.Time) bool {
	if from.IsZero() || to.IsZero() || to.Before(from) {
		return false
	}
	h.WithLabelValues(pool, backend).Observe(to.Sub(from).Seconds())
	return true
}

// Registry returns the Prometheus registry the API serves at the configured
// metrics path.
func (c *Controller) Registry() *prometheus.Registry { return c.metrics.reg }

// Metric descriptors for the fleet gauges. They are package-level because a
// collector must return the same descriptors on every Describe call.
var (
	descRunners = prometheus.NewDesc("zoomies_runners",
		"Runners by pool and state.", []string{"pool", "state"}, nil)
	descJobsQueued = prometheus.NewDesc("zoomies_jobs_queued",
		"Jobs waiting for a runner, by the pool that claimed them.", []string{"pool"}, nil)
	descHosts = prometheus.NewDesc("zoomies_hosts",
		"Agent hosts by state.", []string{"state"}, nil)
	descHostCapacity = prometheus.NewDesc("zoomies_host_capacity",
		"Total configured runner slots across healthy, uncordoned, compatible hosts.", nil, nil)
	// Configured and effective are kept apart rather than one replacing the
	// other: the gap between them is the throttle, and an operator alerting
	// on "the fleet shrank" needs to tell a host somebody resized from a host
	// the controller stepped down.
	descHostEffectiveCapacity = prometheus.NewDesc("zoomies_host_effective_capacity",
		"Runner slots across healthy, uncordoned, compatible hosts as their throttles leave them; equals zoomies_host_capacity while no host is throttled.", nil, nil)
	descHostCapacityUsed = prometheus.NewDesc("zoomies_host_capacity_used",
		"Runner slots currently occupied on healthy, uncordoned, compatible hosts: the same hosts zoomies_host_capacity counts, so the ratio of the two is utilisation.", nil, nil)
	// Slots say how many runners a fleet will take; these say whether the
	// machines can carry them. A fleet with slots free and no memory left is
	// the case the slot gauges cannot describe, and it is the one an operator
	// is looking for when the queue is not draining.
	descAllocatableCPUs = prometheus.NewDesc("zoomies_host_allocatable_cpus",
		"CPUs across healthy, uncordoned, compatible hosts, less each host's reserve.", nil, nil)
	descAllocatableMemory = prometheus.NewDesc("zoomies_host_allocatable_memory_bytes",
		"Memory across healthy, uncordoned, compatible hosts, less each host's reserve.", nil, nil)
	descReservedCPUs = prometheus.NewDesc("zoomies_host_reserved_cpus",
		"CPUs the live runners on those hosts have promised away, as of the last scheduling pass.", nil, nil)
	descReservedMemory = prometheus.NewDesc("zoomies_host_reserved_memory_bytes",
		"Memory the live runners on those hosts have promised away, as of the last scheduling pass.", nil, nil)
	// The backlog's depth and its age answer different questions: ten jobs
	// queued for four seconds is a fleet working, and one job queued for forty
	// minutes is a fleet that has stopped, and `zoomies_jobs_queued` cannot
	// tell them apart. This is the one an alert should use.
	descQueueAge = prometheus.NewDesc("zoomies_job_queue_age_seconds",
		"How long the oldest job still waiting has been waiting, by pool. Zero when nothing is waiting.",
		[]string{"pool"}, nil)
	// Rate-limit backoff is per installation and always has been, so this
	// carries the installation rather than being the fleet-wide flag the plan
	// described. A fleet with two installations, one of them held, is a fleet
	// half working -- and the fleet-wide version could not say which half.
	descGitHubPaused = prometheus.NewDesc("zoomies_github_paused",
		"1 while an installation is inside its GitHub rate-limit backoff and every background sweep is standing down from it, 0 otherwise.",
		[]string{"installation"}, nil)
	descHostCPUUsage = prometheus.NewDesc("zoomies_host_cpu_usage_percent",
		"Recent whole-host CPU occupied, including I/O wait and steal. Absent when stale or unmeasured.", []string{"host"}, nil)
	descHostIOWait = prometheus.NewDesc("zoomies_host_io_wait_percent",
		"Recent whole-host share of CPU time spent idle with work waiting on disk. cpu_usage_percent counts this as busy. Absent when stale or unmeasured.", []string{"host"}, nil)
	descHostSteal = prometheus.NewDesc("zoomies_host_steal_percent",
		"Recent whole-host share of CPU time the hypervisor kept from this virtual machine. cpu_usage_percent counts this as busy. Absent when stale or unmeasured, and on a kernel that does not report it.", []string{"host"}, nil)
	descHostDiskTotal = prometheus.NewDesc("zoomies_host_disk_total_bytes",
		"Size of the filesystem holding the agent's work directory. Absent when the host has not measured it.", []string{"host"}, nil)
	descHostDiskFree = prometheus.NewDesc("zoomies_host_disk_free_bytes",
		"Space a runner may still write to on the filesystem holding the agent's work directory, which is less than the space unused by the reserve the filesystem keeps for root. Absent when the host has not measured it.", []string{"host"}, nil)
	descHostDiskBound = prometheus.NewDesc("zoomies_host_disk_bound",
		"1 while the host has been waiting on its disk for at least ten minutes with I/O wait above 20%, 0 otherwise. Reported for every host; zoomies_host_usage_fresh says whether there is a recent measurement behind a zero.", []string{"host"}, nil)
	descHostMemoryPool = prometheus.NewDesc("zoomies_host_memory_pool_bytes",
		"Memory the host can still lend to runners of pools that have the memory valve on, which is what no guarantee needs and the host measured as free. Absent for a host with no such runner.", []string{"host"}, nil)
	descHostMemoryLent = prometheus.NewDesc("zoomies_host_memory_lent_bytes",
		"Memory the host's runners hold beyond what they were created with, lent by the memory valve. It is not taken back until the runner that holds it is gone. Absent for a host with no such runner.", []string{"host"}, nil)
	descHostMemoryAvailable = prometheus.NewDesc("zoomies_host_memory_available_bytes",
		"Recent whole-host memory available, including reclaimable cache. Absent when stale or unmeasured.", []string{"host"}, nil)
	descHostAdmissionHeld = prometheus.NewDesc("zoomies_host_admission_held",
		"1 while measured host pressure holds new starts, 0 otherwise. Does not describe operator cordons.", []string{"host"}, nil)
	descHostUsageFresh = prometheus.NewDesc("zoomies_host_usage_fresh",
		"1 when a host usage measurement is recent enough for placement, 0 otherwise.", []string{"host"}, nil)
	// The machines a fleet is renting, by provider and state. Read at scrape
	// time like every other fleet gauge, so it cannot drift from the rows the
	// way a counter kept in memory would across a restart -- and a restart is
	// exactly when somebody is looking at it.
	descProviderMachines = prometheus.NewDesc("zoomies_provider_machines",
		"Machines by provider and state.", []string{"provider", "state"}, nil)
	// Quarantined machines are separated from the state series because they
	// are the one state nothing will move on its own: the number is a queue of
	// work for a person, and an alert on it is an alert on somebody being
	// needed rather than on the fleet's shape.
	descProviderQuarantined = prometheus.NewDesc("zoomies_provider_machines_quarantined",
		"Machines whose ownership could not be proved, which nothing will act on until a person does.", nil, nil)
	descHostLoadAverage = prometheus.NewDesc("zoomies_host_load_average_1m",
		"Recent whole-host one-minute load average. Absent when stale or unmeasured.", []string{"host"}, nil)
	descHostRuntimeRecovering = prometheus.NewDesc("zoomies_host_runtime_recovering",
		"1 while a host's agent reports its container runtime is in a recovery cooldown, 0 otherwise.", []string{"host"}, nil)
	descHostThrottleLevel = prometheus.NewDesc("zoomies_host_throttle_level",
		"The throttle rung a host is on after sustained pressure, 0 to 3; 0 while it is not throttled.", []string{"host"}, nil)
	// What a host's OS report says, as counts and never as names. The failure
	// these are shaped to avoid is an alert that disagrees with the drawer: they
	// read the same count the problems do and are gated by the same function, so
	// a host the drawer says nothing about cannot page somebody from here. They
	// carry no check label, because a metrics endpoint can be public and a check
	// id such as docker.logs would tell anyone who can reach it which setting a
	// host has not changed.
	descHostOSChecks = prometheus.NewDesc("zoomies_host_os_checks",
		"The checks on a host's latest OS report that need attention, by state: warning and error are the ones that count towards its health, skipped is a counted check that could not be assessed, and suggestion is a warning that is only a choice, and accepted is a counted warning an operator has accepted as deliberate, which is in none of the others. Every state is reported for a host with a report; absent for a host that is offline, has sent no report, or sent only the container's partial one.",
		[]string{"host", "state"}, nil)
	descHostRebootPending = prometheus.NewDesc("zoomies_host_reboot_pending",
		"1 while a host's latest OS report says an update is waiting for a reboot, 0 otherwise. Absent when the host is offline, has sent no report, or sent only the container's partial one.",
		[]string{"host"}, nil)
	descHostHealthReportAge = prometheus.NewDesc("zoomies_host_health_report_age_seconds",
		"How old a host's latest OS report is, by the host's own clock; never negative. This is the freshness signal: on a native agent a host whose collector has stopped is still reported and its age climbs, but on a Docker or Compose installation the container's partial report takes over and the series is absent. Absent when the host is offline, has sent no report, or sent only the container's partial one.",
		[]string{"host"}, nil)
	// Reported at 0 as well as 1, for the reason the paused gauge is: a rule such
	// as "a newer release has been waiting for a week" needs a series to match from
	// the first day, before any release is waiting. It reads the update status
	// rather than the rule beneath it, so it cannot say that something is waiting
	// when the page does not.
	descUpdateAvailable = prometheus.NewDesc("zoomies_update_available",
		"1 while the release updates.mode would take is newer than the build this controller is running, whether or not it may be taken yet, 0 otherwise. Always 0 while updates.mode is off, until the release list has been read, and for a build that is not from a release.",
		nil, nil)
	// What a host's cache services have done, from the totals each agent sends on
	// its heartbeat. They are counters the agent keeps, not ones this process
	// increments, so they are written as constant metrics at scrape time and carry
	// the host: an agent restart starts its totals again, and only a series of its
	// own lets rate() read that as a reset.
	descCacheRestores = prometheus.NewDesc("zoomies_cache_restores_total",
		"Cache restore lookups the host's cache services answered, by pool, host and result: hit (an exact key or a restore-key prefix matched) or miss. Totals for the agent process; a restart starts them again.",
		[]string{"pool", "host", "result"}, nil)
	descCachePuts = prometheus.NewDesc("zoomies_cache_puts_total",
		"Cache saves by pool, host and outcome: started (a reservation was taken), finalised (it became an entry), duplicate (the key was already stored or being saved) and failed (an upload that was lost, the wrong size, or never finished). Totals for the agent process.",
		[]string{"pool", "host", "outcome"}, nil)
	descCacheEvictions = prometheus.NewDesc("zoomies_cache_evictions_total",
		"Cache entries removed to keep a pool's cache service under its size limit, by pool and host. Totals for the agent process.",
		[]string{"pool", "host"}, nil)
	descCacheStoredBytes = prometheus.NewDesc("zoomies_cache_stored_bytes",
		"Bytes of finished entries a host's cache services hold for a pool, as the agent last reported them.",
		[]string{"pool", "host"}, nil)
	// What a host's registry mirror has done, written the same way and for the
	// same reason as the cache's: the agent keeps the totals and a restart starts
	// them again, so each carries the host. Only a host whose agent says its mirror
	// is on has any.
	descMirrorLookups = prometheus.NewDesc("zoomies_registry_mirror_lookups_total",
		"Manifest and blob requests the host's registry mirror answered, by host and result: hit (served from the host's disk) or miss (fetched from Docker Hub). A HEAD request for a tag is neither. Totals for the agent process; a restart starts them again.",
		[]string{"host", "result"}, nil)
	descMirrorServedBytes = prometheus.NewDesc("zoomies_registry_mirror_served_bytes_total",
		"Bytes the host's registry mirror sent to the docker-in-docker sidecars that asked. Totals for the agent process.",
		[]string{"host"}, nil)
	descMirrorFetchedBytes = prometheus.NewDesc("zoomies_registry_mirror_fetched_bytes_total",
		"Bytes the host's registry mirror fetched from Docker Hub, which are the bytes it saved the host from fetching again when set against the bytes served. Totals for the agent process.",
		[]string{"host"}, nil)
	descMirrorUpstreamErrors = prometheus.NewDesc("zoomies_registry_mirror_upstream_errors_total",
		"Requests the host's registry mirror could not satisfy because Docker Hub failed it: a rate limit, a server error, an unreachable registry, a transfer that stalled, or a manifest or blob that did not hash to its digest. A sidecar pulls from Docker Hub itself when this happens. Totals for the agent process.",
		[]string{"host"}, nil)
	descMirrorEvictions = prometheus.NewDesc("zoomies_registry_mirror_evictions_total",
		"Objects removed to keep the host's registry mirror under agent.registry_mirror.max_bytes. Evictions keeping pace with misses say the mirror is too small for what the sidecars pull. Totals for the agent process.",
		[]string{"host"}, nil)
	descMirrorStoredBytes = prometheus.NewDesc("zoomies_registry_mirror_stored_bytes",
		"Bytes the host's registry mirror holds on disk, as the agent last reported them.",
		[]string{"host"}, nil)
	descMirrorUpstreamFailing = prometheus.NewDesc("zoomies_registry_mirror_upstream_failing_seconds",
		"How long Docker Hub has failed the host's registry mirror without a break, as the agent last reported it; 0 while the last thing it asked came back. The agent says so as a problem after five minutes.",
		[]string{"host"}, nil)
)

// fleetCollector reads the fleet's shape from the database on each scrape.
type fleetCollector struct{ c *Controller }

func (f *fleetCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- descRunners
	ch <- descJobsQueued
	ch <- descHosts
	ch <- descHostCapacity
	ch <- descHostCapacityUsed
	ch <- descQueueAge
	ch <- descGitHubPaused
	ch <- descAllocatableCPUs
	ch <- descAllocatableMemory
	ch <- descReservedCPUs
	ch <- descReservedMemory
	ch <- descHostCPUUsage
	ch <- descHostMemoryAvailable
	ch <- descHostMemoryPool
	ch <- descHostMemoryLent
	ch <- descHostAdmissionHeld
	ch <- descHostUsageFresh
	ch <- descProviderMachines
	ch <- descProviderQuarantined
	ch <- descHostLoadAverage
	ch <- descHostIOWait
	ch <- descHostSteal
	ch <- descHostDiskTotal
	ch <- descHostDiskFree
	ch <- descHostDiskBound
	ch <- descHostThrottleLevel
	ch <- descHostRuntimeRecovering
	ch <- descHostEffectiveCapacity
	ch <- descHostOSChecks
	ch <- descHostRebootPending
	ch <- descHostHealthReportAge
	ch <- descUpdateAvailable
	ch <- descCacheRestores
	ch <- descCachePuts
	ch <- descCacheEvictions
	ch <- descCacheStoredBytes
	ch <- descMirrorLookups
	ch <- descMirrorServedBytes
	ch <- descMirrorFetchedBytes
	ch <- descMirrorUpstreamErrors
	ch <- descMirrorEvictions
	ch <- descMirrorStoredBytes
	ch <- descMirrorUpstreamFailing
}

func (f *fleetCollector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), collectTimeout)
	defer cancel()

	pools, err := f.c.st.ListPools(ctx)
	if err != nil {
		f.c.log.Warn("could not read pools for the metrics endpoint", "error", err)
		return
	}
	counts, err := f.c.st.CountRunnersByPool(ctx)
	if err != nil {
		f.c.log.Warn("could not count runners for the metrics endpoint", "error", err)
		return
	}
	queued, err := f.c.st.ListQueuedJobs(ctx)
	if err != nil {
		f.c.log.Warn("could not read queued jobs for the metrics endpoint", "error", err)
		return
	}
	hosts, err := f.c.st.ListHosts(ctx)
	if err != nil {
		f.c.log.Warn("could not read hosts for the metrics endpoint", "error", err)
		return
	}

	installations, err := f.c.st.ListInstallations(ctx)
	if err != nil {
		f.c.log.Warn("could not read installations for the metrics endpoint", "error", err)
		return
	}

	now := f.c.Now()
	queuedByPool := map[string]int{}
	// The oldest wait per pool, from the moment GitHub queued the job: that is
	// the wait somebody is actually sitting through, and it is the same clock
	// `zoomies_job_queue_wait_seconds` measures once the job finally starts.
	oldestByPool := map[string]float64{}
	for _, j := range queued {
		queuedByPool[j.PoolID]++
		if j.QueuedAt.IsZero() {
			continue
		}
		if age := now.Sub(j.QueuedAt).Seconds(); age > oldestByPool[j.PoolID] {
			oldestByPool[j.PoolID] = age
		}
	}

	gauge := func(d *prometheus.Desc, v float64, labels ...string) {
		ch <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, v, labels...)
	}

	counter := func(d *prometheus.Desc, v float64, labels ...string) {
		ch <- prometheus.MustNewConstMetric(d, prometheus.CounterValue, v, labels...)
	}

	for _, p := range pools {
		pc := counts[p.ID]
		// Every state is emitted, including the zeroes: a series that vanishes
		// when a pool empties makes rate() and alerting rules unreliable.
		for state, n := range map[store.RunnerState]int{
			store.RunnerProvisioning: pc.Provisioning,
			store.RunnerRegistering:  pc.Registering,
			store.RunnerIdle:         pc.Idle,
			store.RunnerBusy:         pc.Busy,
			store.RunnerDraining:     pc.Draining,
			store.RunnerFailed:       pc.Failed,
		} {
			gauge(descRunners, float64(n), p.Name, string(state))
		}
		gauge(descJobsQueued, float64(queuedByPool[p.ID]), p.Name)
		gauge(descQueueAge, oldestByPool[p.ID], p.Name)
	}
	// Jobs no pool claimed still have to be visible somewhere.
	gauge(descJobsQueued, float64(queuedByPool[""]), UnmatchedPool)
	gauge(descQueueAge, oldestByPool[""], UnmatchedPool)

	// Every installation reports, held or not: a series that only exists while
	// something is wrong cannot be alerted on with a threshold, and an operator
	// reading the endpoint by hand learns nothing from an absent line.
	held := f.c.heldInstallations(now)
	for _, inst := range installations {
		v := 0.0
		if _, ok := held[inst.ID]; ok {
			v = 1
		}
		gauge(descGitHubPaused, v, inst.ID)
	}

	// By the hosts there are, and the ones that are heard from: the figures are
	// a heartbeat old at best, and a host that was deleted or has fallen silent
	// would otherwise stand at the last pool it had for ever.
	for _, h := range hosts {
		s := f.c.memoryState(h.ID)
		if s.At.IsZero() || !h.Healthy(now) {
			continue
		}
		gauge(descHostMemoryPool, float64(s.Pool.PoolMB)*(1<<20), h.ID)
		gauge(descHostMemoryLent, float64(s.Pool.LentMB)*(1<<20), h.ID)
	}

	var healthy, unhealthy, cordoned, capacity, effective, used int
	for _, h := range hosts {
		fresh, held := 0.0, 0.0
		if h.Usage.Fresh(now) {
			fresh = 1
			if v := h.Usage.CPUPercent; v != nil {
				gauge(descHostCPUUsage, *v, h.ID)
			}
			if v := h.Usage.MemoryAvailableMB; v != nil {
				gauge(descHostMemoryAvailable, float64(*v)*(1<<20), h.ID)
			}
			if v := h.Usage.LoadAverage1; v != nil {
				gauge(descHostLoadAverage, *v, h.ID)
			}
			if v := h.Usage.IOWaitPercent; v != nil {
				gauge(descHostIOWait, *v, h.ID)
			}
			if v := h.Usage.StealPercent; v != nil {
				gauge(descHostSteal, *v, h.ID)
			}
		}
		// Disk is measured on the host rather than sampled from its heartbeat
		// history, so it is reported whenever the host has ever measured it.
		// Zero on both means it has not, which is not a full disk.
		if h.DiskTotalMB > 0 {
			gauge(descHostDiskTotal, float64(h.DiskTotalMB)*(1<<20), h.ID)
			gauge(descHostDiskFree, float64(h.DiskFreeMB)*(1<<20), h.ID)
		}
		// Reported for every host, not only a disk-bound one, so a threshold
		// rule has a series to match before the first incident does.
		diskBound := 0.0
		if h.Usage.DiskBound(now) {
			diskBound = 1
		}
		gauge(descHostDiskBound, diskBound, h.ID)
		if scheduler.HostAdmissionReason(h, now) != "" {
			held = 1
		}
		gauge(descHostUsageFresh, fresh, h.ID)
		gauge(descHostAdmissionHeld, held, h.ID)
		// Every host reports a level, throttled or not, for the same reason
		// the paused gauge does: a series that only exists while something
		// is wrong cannot be alerted on with a threshold.
		gauge(descHostThrottleLevel, float64(h.Throttle.Level), h.ID)
		recovering := 0.0
		if h.Incidents.Runtime != nil {
			recovering = 1
		}
		gauge(descHostRuntimeRecovering, recovering, h.ID)
		switch {
		case !h.Healthy(now):
			unhealthy++
		case h.Cordoned:
			cordoned++
		default:
			healthy++
		}
		if scheduler.HostPresent(h, now) {
			capacity += h.Slots()
			effective += h.EffectiveCapacity()
			// The same hosts as the capacity it is divided by; see Stats.
			used += h.ActiveRunners
		}
	}
	// Only the hosts that can actually take work, which is the same set
	// descHostCapacity counts: a cordoned host's memory is not the fleet's to
	// place into, and counting it would say the fleet has room it will not use.
	var allocCPUs, reservedCPUs float64
	var allocMemory, reservedMemory int64
	for _, h := range hosts {
		if !scheduler.HostPresent(h, now) {
			continue
		}
		a := h.Allocatable()
		allocCPUs += a.CPUs
		allocMemory += a.MemoryMB
		if r, ok := f.c.reservedOn(h.ID); ok {
			reservedCPUs += r.CPUs
			reservedMemory += r.MemoryMB
		}
	}
	const mb = 1 << 20
	gauge(descAllocatableCPUs, allocCPUs)
	gauge(descAllocatableMemory, float64(allocMemory)*mb)
	gauge(descReservedCPUs, reservedCPUs)
	gauge(descReservedMemory, float64(reservedMemory)*mb)

	f.collectMachines(ctx, gauge)
	f.collectHostHealth(hosts, now, gauge)
	f.collectUpdates(ctx, gauge)
	f.collectCaches(hosts, pools, gauge, counter)
	f.collectRegistryMirrors(hosts, gauge, counter)

	gauge(descHosts, float64(healthy), "healthy")
	gauge(descHosts, float64(unhealthy), "unhealthy")
	gauge(descHosts, float64(cordoned), "cordoned")
	gauge(descHostCapacity, float64(capacity))
	gauge(descHostEffectiveCapacity, float64(effective))
	gauge(descHostCapacityUsed, float64(used))
}

// collectMachines reports what each provider is renting.
//
// Every state of every configured provider is emitted, zeroes included, for the
// reason the runner gauges are: a series that vanishes when a provider empties
// makes an alerting rule unreliable, and "no machines" is exactly what somebody
// paging on a stuck fleet needs to be able to see.
func (f *fleetCollector) collectMachines(ctx context.Context, gauge func(*prometheus.Desc, float64, ...string)) {
	providers, err := f.c.st.ListProviders(ctx)
	if err != nil {
		f.c.log.Warn("could not read providers for the metrics endpoint", "error", err)
		return
	}
	if len(providers) == 0 {
		return
	}
	quarantined := 0
	for _, p := range providers {
		machines, err := f.c.st.ListMachinesForProvider(ctx, p.ID)
		if err != nil {
			f.c.log.Warn("could not read a provider's machines for the metrics endpoint",
				"provider", p.ID, "error", err)
			continue
		}
		counts := map[store.MachineState]int{}
		for _, m := range machines {
			counts[m.State]++
			if m.State == store.MachineQuarantined {
				quarantined++
			}
		}
		for _, state := range []store.MachineState{
			store.MachinePlanned, store.MachineCreating, store.MachineStarting,
			store.MachineBootstrapping, store.MachineEnrolling, store.MachineReady,
			store.MachineDraining, store.MachineDeleting, store.MachineFailed,
			store.MachineQuarantined,
		} {
			gauge(descProviderMachines, float64(counts[state]), p.Name, string(state))
		}
	}
	gauge(descProviderQuarantined, float64(quarantined))
}

// collectUpdates reports whether the update status has a newer release to offer.
//
// A release waiting out the soak counts: the gauge says there is a newer one, and
// the status says when auto will take it.
func (f *fleetCollector) collectUpdates(ctx context.Context, gauge func(*prometheus.Desc, float64, ...string)) {
	status, err := f.c.UpdatesView(ctx)
	if err != nil {
		f.c.log.Warn("could not work out the update status for the metrics endpoint", "error", err)
		return
	}
	waiting := 0.0
	// A build that is not from a release is offered a replacement, which is not a
	// newer release and would hold an alert on it open for as long as it ran.
	if status.Target != nil && status.Target.Newer && status.Running.Release {
		waiting = 1
	}
	gauge(descUpdateAvailable, waiting)
}

// collectHostHealth reports what each host's OS report says, for the hosts it is
// fair to judge and for no others.
//
// It asks hostHealthReport, the function the problems ask, so a host the drawer
// says nothing about -- one that is offline, has sent no report or sent only the
// container's partial one -- has no series at all. Missing is deliberately not
// zero: a zero here would read as a clean bill of health for a machine nobody
// has looked at. A host whose report has gone stale is still reported, because
// the age is the signal that says so, and an alert on it agrees with
// host.health_stale.
//
// Every state is emitted for a host that reports, zeroes included, for the reason
// the runner gauges are: a threshold rule on the error count has to keep
// matching when there are none. Exactly one sample is written per host and state;
// a duplicate would fail the whole scrape.
func (f *fleetCollector) collectHostHealth(hosts []*store.Host, now time.Time, gauge func(*prometheus.Desc, float64, ...string)) {
	for _, h := range hosts {
		r := hostHealthReport(h, now)
		if r == nil {
			continue
		}
		s := r.Summary()
		for _, c := range []struct {
			state string
			n     int
		}{
			{"warning", s.Warnings},
			{"error", s.Errors},
			{"skipped", s.Skipped},
			{"suggestion", s.Suggestions},
			// A warning an operator accepted is in no other state, so its
			// silence stays countable; warning keeps meaning unaccepted ones, so
			// an existing alert rule means what it did.
			{"accepted", s.Accepted},
		} {
			gauge(descHostOSChecks, float64(c.n), h.ID, c.state)
		}
		pending := 0.0
		if r.RebootPending {
			pending = 1
		}
		gauge(descHostRebootPending, pending, h.ID)
		// A report is accepted up to a minute ahead of the controller's clock, so
		// the age can come out negative; a negative age would read as a report
		// from the future rather than as a fresh one.
		gauge(descHostHealthReportAge, max(now.Sub(r.CheckedAt).Seconds(), 0), h.ID)
	}
}
