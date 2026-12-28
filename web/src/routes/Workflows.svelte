<!--
  Workflows: what GitHub's Actions tab lists, in this fleet's terms.

  One row per workflow run -- the "#1009" beside a workflow's name on GitHub --
  with the jobs GitHub reported under it summed up, and each row opens in
  place to those jobs and how every one of them is getting on. It is the page
  an operator arrives at from a pull request: they know the run, and the
  question is what this fleet did with it. The Jobs page is the same history
  one step down, every job on a row of its own, for the questions that name a
  job -- which pool claimed it, why it waited -- and every link that names one
  still lands there.

  The filters and the status views are the Jobs page's own, read at the run's
  level: a status names the run's, and anything else keeps a run whenever any
  job of it matches. So the two pages share one address bar, and a link
  carrying `?failed=true` means the same on either.

  The page shows the runs this fleet has a hand in by default, for the reason
  the Jobs page does: GitHub reports every job in an installed repository,
  most of which ran somewhere else, and "Include other runners" widens it.
-->
<script lang="ts">
  import PageBand from '$lib/bands/PageBand.svelte';
  import BandInFlight from '$lib/bands/BandInFlight.svelte';
  import { workflowsLine } from '$lib/bands/lines';
  import Tooltip from '$lib/components/Tooltip.svelte';
  import { CircleX, Workflow } from '@lucide/svelte';
  import {
    cancelWorkflowRun,
    controlWorkflowRunProvisioning,
    getJobFacets,
    listWorkflowRuns,
  } from '$lib/api/client';
  import type { Job, WorkflowRun } from '$lib/api/types';
  import { events } from '$lib/api/sse';
  import { NO_VALUE, formatDuration, formatNumber, pluralise } from '$lib/format';
  import { session } from '$lib/state/session.svelte';
  import { fleet } from '$lib/state/fleet.svelte';
  import { toasts } from '$lib/state/toasts.svelte';
  import { HOSTED, QUEUE_EXPEDITED, QUEUE_PAUSED, RUNNER_LOST, UNMATCHED } from '$lib/status';
  import Badge from '$lib/components/Badge.svelte';
  import Button from '$lib/components/Button.svelte';
  import Checkbox from '$lib/components/Checkbox.svelte';
  import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';
  import DataGrid from '$lib/components/DataGrid.svelte';
  import type { GridColumn, GridPage, GridQuery } from '$lib/components/DataGrid.svelte';
  import Duration from '$lib/components/Duration.svelte';
  import PageHeader from '$lib/components/PageHeader.svelte';
  import RelativeTime from '$lib/components/RelativeTime.svelte';
  import RowActions from '$lib/components/RowActions.svelte';
  import type { RowAction } from '$lib/components/RowActions.svelte';
  import ActivityStatus from '$lib/jobs/ActivityStatus.svelte';
  import { workflowActivity } from '$lib/jobs/activity-status';
  import { prefs } from '$lib/state/prefs.svelte';
  import { viewport } from '$lib/state/viewport.svelte';
  import { endOfDay, endOfMoment, startOfDay, startOfMoment } from '$lib/jobs/DateRange.svelte';
  import { jobFilterState } from '$lib/jobs/filter-state.svelte';
  import { runningBound } from '$lib/jobs/running-window';
  import GitHubLink from '$lib/jobs/GitHubLink.svelte';
  import JobDrawer from '$lib/jobs/JobDrawer.svelte';
  import JobFilters from '$lib/jobs/JobFilters.svelte';
  import FilterChips from '$lib/components/FilterChips.svelte';
  import Panel from '$lib/components/Panel.svelte';
  import { jobViewChips, pickView, viewSaid, viewSelection } from '$lib/jobs/view-chips';
  import LevelSwitch from '$lib/workflows/LevelSwitch.svelte';
  import RunJobs from '$lib/workflows/RunJobs.svelte';
  import {
    provisioningActionLabel,
    provisioningDescription,
    RUN_PROVISIONING_ACTIONS,
  } from '$lib/jobs/provisioning';
  import type { RunProvisioningAction } from '$lib/jobs/provisioning';

  /* -- filter state, held in the URL and shared with the Jobs page -------- */

  const filterState = jobFilterState();
  const filters = $derived(filterState.filters);
  const view = $derived(filterState.view);
  const inHand = $derived(filterState.inHand);
  const narrowed = $derived(filterState.narrowed);
  const { patch, clearFilters, setView } = filterState;
  // The search stays in view and the rest of the filters fold behind a summary,
  // as on Jobs: on a phone the controls otherwise filled the screen and the
  // runs themselves were entirely below the fold. The viewport decides, not the
  // visual style: Classic has the same small screen.
  const compact = $derived(viewport.phone);

  /* -- facets and live rows -------------------------------------------------- */

  let facets = $state<{
    repos?: string[];
    workflows?: string[];
    branches?: string[];
    conclusions?: string[];
  }>({});
  let liveKey = $state(0);

  async function loadFacets(signal: AbortSignal): Promise<void> {
    try {
      facets = await getJobFacets(signal);
    } catch {
      // The menus fall back to what is on the page; the grid itself will
      // have reported the outage.
    }
  }

  $effect(() => {
    const controller = new AbortController();
    void loadFacets(controller.signal);
    return () => controller.abort();
  });

  // A job changing state anywhere may move its run, so the page refetches,
  // debounced by the grid. The job open in the drawer is replaced outright,
  // as on the Jobs page: the frame is its GET shape.
  $effect(() =>
    events.subscribe('job.updated', (job) => {
      liveKey += 1;
      if (selected && job.id === selected.id) selected = job;
    }),
  );
  $effect(() => events.subscribe('resync', () => (liveKey += 1)));

  async function refreshPage(): Promise<void> {
    liveKey += 1;
    await loadFacets(new AbortController().signal);
  }

  /** Labels worth offering in the filter: what the pools answer to. */
  const labelOptions = $derived.by(() => {
    const seen: Record<string, true> = {};
    for (const pool of fleet.pools) for (const label of pool.labels ?? []) seen[label] = true;
    return Object.keys(seen).sort((a, b) => a.localeCompare(b));
  });

  /* -- the empty state ------------------------------------------------------ */

  const emptyTitle = $derived(
    narrowed
      ? 'No runs match these filters'
      : filters.unmatched
        ? 'No run is stuck'
        : filters.attention
          ? `No run is waiting ${session.visitor ? 'to be looked at' : 'on you'}`
          : filters.faulted
            ? 'This fleet has broken nothing'
            : filters.failed
              ? 'No failed runs'
              : view === 'running'
                ? 'Nothing is running right now'
                : view === 'queued'
                  ? 'Nothing is queued'
                  : view === 'finished'
                    ? 'Nothing has finished yet'
                    : filters.all
                      ? 'No workflow runs recorded yet'
                      : 'No runs have touched this fleet',
  );

  const emptyDescription = $derived(
    narrowed
      ? 'Nothing fits the search and filters above. Clear filters returns to what is running now, and All shows every status.'
      : filters.unmatched
        ? 'No run has a job queued with labels no pool claims, which is how it should be.'
        : filters.attention
          ? 'No run has a failure from the last week that nobody has acknowledged and no later attempt has replaced. The Failed view keeps every failure in history, and a re-run that passes settles one.'
          : filters.faulted
            ? "No runner here stopped under a job or failed to start one within these filters. Any failures in this period are the workflows' own. Widen the dates to look further back."
            : filters.failed
              ? 'No run has a job GitHub reported as failed or timed out, and no runner here has stopped under one. Widen the dates to look further back.'
              : view === 'running'
                ? 'No run has a job on a runner here at this moment, which on a quiet fleet is the ordinary state. Queued shows what is waiting for one, and All shows every run this fleet has been asked for.'
                : view === 'queued'
                  ? 'No run is waiting for a runner, so the fleet is keeping up with what GitHub is asking of it. Running shows what is being worked on now.'
                  : view === 'finished'
                    ? 'No run has ended within these filters. Running and Queued show the work still in hand, and All shows every status at once.'
                    : filters.all
                      ? 'Zoomies records a run the first time GitHub tells it about one of its jobs, over a webhook delivery. If workflows are running and nothing appears here, the delivery is not arriving.'
                      : 'This view shows runs with a job a pool claims or a runner here ran. Include other runners to see everything GitHub has reported, hosted runners included.',
  );

  /* -- the grid ---------------------------------------------------------------- */

  async function fetchRuns(query: GridQuery, signal: AbortSignal): Promise<GridPage<WorkflowRun>> {
    const page = await listWorkflowRuns(
      {
        q: filters.q || undefined,
        repo: filters.repo,
        workflow: filters.workflow,
        branch: filters.branch,
        pool_id: filters.pool_id,
        host_id: filters.host_id,
        label: filters.label,
        conclusion: filters.conclusion,
        state: filters.state,
        provisioning: filters.provisioning,
        cancelling: inHand ? false : undefined,
        since: startOfDay(filters.since),
        until: endOfDay(filters.until),
        completed_since: startOfMoment(filters.completed_since),
        completed_until: endOfMoment(filters.completed_until),
        running_since: runningBound(filters.running_since),
        running_until: runningBound(filters.running_until),
        unmatched: filters.unmatched ? true : undefined,
        hosted: filters.hosted === 'false' ? false : undefined,
        failed: filters.failed ? true : undefined,
        faulted: filters.faulted ? true : undefined,
        attention: filters.attention ? true : undefined,
        managed: filters.all ? undefined : true,
        limit: query.limit,
        offset: query.offset,
        sort: query.sort,
        order: query.order,
      },
      signal,
    );
    if (!signal.aborted) total = page.total;
    return { items: page.items ?? [], total: page.total };
  }
  // How many runs the view and the filters leave, from the page the grid last
  // fetched, for the card's eyebrow; absent until the first page has said, and
  // cleared over an error, where a figure would be the last filter's.
  let total = $state<number | undefined>();
  async function fetchCounted(
    query: GridQuery,
    signal: AbortSignal,
  ): Promise<GridPage<WorkflowRun>> {
    try {
      return await fetchRuns(query, signal);
    } catch (error) {
      if (!signal.aborted) total = undefined;
      throw error;
    }
  }

  let selected = $state<Job | null>(null);
  let drawerOpen = $state(false);

  function open(job: Job): void {
    selected = job;
    drawerOpen = true;
  }

  // A run has no ID of its own: the repository and GitHub's run ID together
  // are what a run is, since run IDs key a run only within its repository.
  function rowId(run: WorkflowRun): string {
    return `${run.repo ?? ''}#${run.github_run_id ?? 0}`;
  }

  /* -- the run's own controls: its queued jobs' demand, and cancelling it -- */

  // Shaping demand needs the operator role and nothing else; cancelling a run
  // asks GitHub to do something, and is behind the opt-in setting besides.
  const canOperate = $derived(session.can('operator'));
  const canCancel = $derived(canOperate && session.meta?.workflow_cancellation_enabled === true);

  /** The run a provisioning action is waiting to be confirmed on, and which. */
  let pending = $state<{ action: RunProvisioningAction; run: WorkflowRun } | null>(null);
  let provisioningOpen = $state(false);

  function askProvisioning(action: RunProvisioningAction, run: WorkflowRun): void {
    pending = { action, run };
    provisioningOpen = true;
  }

  /** "run #77 of ci in acme/widgets": the run, named the way its row names it. */
  function runName(run: WorkflowRun | undefined): string {
    if (!run) return 'this run';
    return `${run.workflow || 'workflow'} #${run.run_number || run.github_run_id} in ${run.repo ?? 'GitHub'}`;
  }

  async function confirmProvisioning(): Promise<boolean> {
    const ask = pending;
    if (!ask?.run.repo || !ask.run.github_run_id) return false;
    const label = provisioningActionLabel(ask.action);
    try {
      const result = await controlWorkflowRunProvisioning({
        repo: ask.run.repo,
        run_id: ask.run.github_run_id,
        action: ask.action,
      });
      const changed = result.results.filter((r) => r.ok).length;
      const skipped = result.results.length - changed;
      toasts.success(
        `${label}: ${changed} queued ${changed === 1 ? 'job' : 'jobs'} updated`,
        skipped
          ? `${skipped} of the run's jobs started or finished first and ${skipped === 1 ? 'was' : 'were'} left as ${skipped === 1 ? 'it is' : 'they are'}.`
          : `Every queued job of ${runName(ask.run)}. GitHub's view of the run is unchanged.`,
      );
      liveKey += 1;
      return true;
    } catch (cause) {
      toasts.fromError(cause, `Could not ${label.toLowerCase()} the run's queued jobs`);
      return false;
    }
  }

  /**
   * Why a run-level action is refused, or nothing when it can be taken.
   *
   * The counts on the row are what decide it: a run whose every queued job
   * is already paused has nothing left for Pause to do, and the refusal
   * says so rather than opening a confirmation for a no-op. A job removed
   * from the queue is not the run's to hurry -- it was stood down on purpose
   * and comes back from the Queue page's Removed view -- so it is left out
   * of the reckoning here the way the API leaves it out of the action.
   */
  function runProvisioningReason(
    run: WorkflowRun,
    action: RunProvisioningAction,
  ): string | undefined {
    const jobs = run.jobs;
    if (run.cancelling)
      return 'This run is being cancelled; the fleet has already stood its jobs down.';
    if (run.state === 'completed') return 'This run has already finished.';
    if (run.hosted && !run.managed)
      return 'This run is on somebody else\u2019s runners, so there is no demand here to shape.';
    const controllable = (jobs?.queued ?? 0) - (jobs?.removed ?? 0);
    if (controllable <= 0)
      return (jobs?.removed ?? 0) > 0
        ? 'Every queued job of this run was removed from the queue. Restore it from the Queue page.'
        : 'No job of this run is waiting for a runner here.';
    const paused = jobs?.paused ?? 0;
    const expedited = jobs?.expedited ?? 0;
    switch (action) {
      case 'pause':
        return paused === controllable
          ? 'Every queued job of this run is already paused.'
          : undefined;
      case 'run_now':
        return expedited === controllable
          ? 'Every queued job of this run is already prioritised to run now.'
          : undefined;
      default:
        return paused + expedited === 0
          ? 'Every queued job of this run is already in the queue as normal, with nothing to restore.'
          : undefined;
    }
  }

  let cancelTarget = $state<WorkflowRun | null>(null);
  let cancelOpen = $state(false);
  let forceCancel = $state(false);

  function askCancel(run: WorkflowRun): void {
    cancelTarget = run;
    forceCancel = false;
    cancelOpen = true;
  }

  async function confirmCancel(): Promise<boolean> {
    const run = cancelTarget;
    if (!run?.repo || !run.github_run_id) return false;
    try {
      await cancelWorkflowRun({ repo: run.repo, run_id: run.github_run_id, force: forceCancel });
      toasts.success(
        forceCancel ? 'Force cancellation requested' : 'Cancellation requested',
        'Zoomies is waiting for GitHub to confirm the workflow run has ended.',
      );
      liveKey += 1;
      return true;
    } catch (cause) {
      toasts.fromError(cause, 'GitHub did not accept the cancellation');
      return false;
    }
  }

  /**
   * The run's row actions, following the row-actions pattern the Queue page
   * uses: Run now, Pause and Resume for every queued job of the run at once,
   * in the Queue page's own words, and then Cancel where the deployment
   * allows it. Removal is not offered on a run -- taking work out of the
   * queue is a decision about one job, made on the Queue page where the
   * Removed view can undo it.
   */
  function rowActions(run: WorkflowRun): RowAction[] {
    const out: RowAction[] = RUN_PROVISIONING_ACTIONS.map((a) => {
      const reason = runProvisioningReason(run, a.id as RunProvisioningAction);
      return {
        id: a.id,
        label: a.label,
        icon: a.icon,
        disabled: Boolean(reason),
        reason,
        onSelect: () => askProvisioning(a.id as RunProvisioningAction, run),
      };
    });
    if (!canCancel) return out;
    const done = run.state === 'completed';
    out.push({
      id: 'cancel',
      label: 'Cancel',
      icon: CircleX,
      danger: true,
      disabled: done || run.cancelling,
      reason: run.cancelling
        ? 'Already waiting for GitHub to confirm the cancellation.'
        : done
          ? 'This run has already finished.'
          : undefined,
      onSelect: () => askCancel(run),
    });
    return out;
  }

  /**
   * How the run's jobs are getting on, in one phrase: what is still to do
   * while the run is in hand, and how they ended once it is not. Read down a
   * column, "3 succeeded · 1 failed" says which run to open.
   */
  function jobsSummary(run: WorkflowRun): string {
    const jobs = run.jobs;
    if (!jobs) return '';
    const parts: string[] = [];
    if (jobs.in_progress) parts.push(`${jobs.in_progress} running`);
    if (jobs.queued) parts.push(`${jobs.queued} queued`);
    if (jobs.waiting) parts.push(`${jobs.waiting} waiting`);
    if (jobs.succeeded) parts.push(`${jobs.succeeded} succeeded`);
    if (jobs.failed) parts.push(`${jobs.failed} failed`);
    if (jobs.cancelled) parts.push(`${jobs.cancelled} cancelled`);
    if (jobs.skipped) parts.push(`${jobs.skipped} skipped`);
    return parts.join(' · ');
  }

  // The sortable ids are the columns the store understands: queued_at,
  // started_at, completed_at, repo, workflow, run_number, state, jobs,
  // duration and queue_wait.
  const columns = $derived<GridColumn<WorkflowRun>[]>([
    {
      id: 'state',
      header: 'State',
      sortable: true,
      // The widths are shares of the table. The state's words and the run's number,
      // which cannot be cut and still be read, have the larger ones.
      width: '11rem',
      hideable: false,
      value: (run) => workflowActivity(run, false).status.label,
      cell: stateCell,
    },
    {
      id: 'run_number',
      header: 'Run',
      sortable: true,
      width: '8rem',
      hideable: false,
      value: (run) => (run.run_number ? `#${run.run_number}` : String(run.github_run_id ?? '')),
      cell: runCell,
    },
    {
      id: 'repo',
      header: 'Repository',
      sortable: true,
      sorts: 'text',
      width: '8rem',
      value: (run) => run.repo ?? '',
      cell: repoCell,
    },
    {
      id: 'workflow',
      header: 'Workflow',
      sortable: true,
      sorts: 'text',
      width: '7rem',
      value: (run) => run.workflow ?? '',
    },
    {
      id: 'branch',
      header: 'Branch',
      priority: 'wide',
      hiddenByDefault: true,
      value: (run) => run.head_branch ?? '',
      cell: branchCell,
    },
    {
      // A tablet has no room for this and for the state's own words, and the
      // state is what the list is read for; the run lists its jobs when opened.
      id: 'jobs',
      header: 'Jobs',
      priority: 'wide',
      sortable: true,
      width: '10.5rem',
      value: (run) => `${formatNumber(run.jobs?.total ?? 0)}: ${jobsSummary(run)}`,
      cell: jobsCell,
    },
    {
      // A run's queue wait is its first job's wait, and the band already says
      // how many jobs are waiting; the per-job figure lives on Jobs and in the
      // run's own detail.
      id: 'queue_wait',
      header: 'Queue wait',
      sortable: true,
      align: 'end',
      width: '8rem',
      hiddenByDefault: true,
      value: (run) => formatDuration(run.queue_wait_ms),
      cell: queueWaitCell,
    },
    {
      id: 'duration',
      header: 'Duration',
      priority: 'wide',
      help: 'From the first job starting to the last one finishing.',
      sortable: true,
      align: 'end',
      width: '8rem',
      value: (run) => formatDuration(run.duration_ms),
      cell: durationCell,
    },
    {
      id: 'queued_at',
      header: 'Queued',
      sortable: true,
      width: '7rem',
      value: (run) => run.queued_at ?? '',
      cell: queuedCell,
    },
    ...(canOperate
      ? [
          {
            id: 'actions',
            header: 'Actions',
            fixed: true,
            hideable: false,
            // Three or four buttons, the gaps between them and the cell's own padding.
            width: compact ? '13rem' : canCancel ? '9rem' : '7.5rem',
            align: 'end' as const,
            cell: actionCell,
          },
        ]
      : []),
  ]);

  const bandStats = $derived(filters.all ? fleet.stats : (fleet.stats?.fleet ?? fleet.stats));
  const bandLine = $derived(
    bandStats
      ? workflowsLine({
          running: bandStats.running_jobs ?? 0,
          queued: bandStats.queued_jobs ?? 0,
        })
      : null,
  );
</script>

{#snippet stateCell(run: WorkflowRun)}
  <span class="state">
    <ActivityStatus
      activity={workflowActivity(run, prefs.quirkyStatus)}
      seed={`${run.repo}/${run.github_run_id}/${run.run_attempt ?? 1}`}
      pack
    />
    {#if run.jobs?.faulted}
      <Badge status={RUNNER_LOST} size="sm" help={RUNNER_LOST.hint} />
    {/if}
    <!-- What an operator has done to the run's queued jobs, said on the row
         the way a job's own row says it, so a Pause pressed here is seen to
         have landed without opening the run. A run being cancelled has had
         its queued jobs paused by the cancellation, and says that instead. -->
    {#if run.state !== 'completed' && !run.cancelling}
      {#if run.jobs?.paused}
        <Badge
          status={QUEUE_PAUSED}
          size="sm"
          label={run.jobs.paused === run.jobs.queued
            ? QUEUE_PAUSED.label
            : `${run.jobs.paused} ${QUEUE_PAUSED.label.toLowerCase()}`}
          help="{run.jobs.paused} of the run's {run.jobs.queued} queued jobs: {QUEUE_PAUSED.hint}"
        />
      {/if}
      {#if run.jobs?.expedited}
        <Badge
          status={QUEUE_EXPEDITED}
          size="sm"
          label={run.jobs.expedited === run.jobs.queued
            ? QUEUE_EXPEDITED.label
            : `${run.jobs.expedited} ${QUEUE_EXPEDITED.label.toLowerCase()}`}
          help="{run.jobs.expedited} of the run's {run.jobs
            .queued} queued jobs: {QUEUE_EXPEDITED.hint}"
        />
      {/if}
    {/if}
    {#if run.jobs?.unmatched}
      <Badge status={UNMATCHED} size="sm" help={UNMATCHED.hint} />
    {:else if run.hosted && !run.managed}
      <Badge status={HOSTED} size="sm" help={HOSTED.hint} />
    {/if}
  </span>
{/snippet}

{#snippet repoCell(run: WorkflowRun)}
  <!--
    A repository is a place a run came from, and the Jobs page already narrows
    to one: the run's own jobs, and everything else that repository has run,
    which is the question "has this repository gone wrong" rather than "what is
    this one run doing".
  -->
  {#if run.repo}
    <a
      href={`/jobs?repo=${encodeURIComponent(run.repo)}`}
      onclick={(event) => event.stopPropagation()}>{run.repo}</a
    >
  {:else}
    <span class="none">{NO_VALUE}</span>
  {/if}
{/snippet}

{#snippet runCell(run: WorkflowRun)}
  <span class="run">
    <GitHubLink
      href={run.html_url}
      runNumber={run.run_number || undefined}
      label="Open run {run.run_number || run.github_run_id} of {run.workflow ||
        'this workflow'} on GitHub, in a new tab"
      onclick={(event) => event.stopPropagation()}
    />
    {#if (run.run_attempt ?? 1) > 1}
      <Tooltip bare text="Re-run: this is attempt {run.run_attempt}">
        <span class="attempt">attempt {run.run_attempt}</span>
      </Tooltip>
    {/if}
  </span>
{/snippet}

{#snippet branchCell(run: WorkflowRun)}
  {#if run.head_branch}
    <span class="mono">{run.head_branch}</span>
  {:else}
    <span class="none">{NO_VALUE}</span>
  {/if}
{/snippet}

{#snippet jobsCell(run: WorkflowRun)}
  <!-- The summary is cut at its column's edge like every other value, so it
       keeps its whole text in a bubble even though the cell draws itself. -->
  <Tooltip bare whenTruncated text={jobsSummary(run)}>
    <span class="jobs">
      <strong>{formatNumber(run.jobs?.total ?? 0)}</strong>
      <span class="summary">{jobsSummary(run)}</span>
    </span>
  </Tooltip>
{/snippet}

{#snippet actionCell(run: WorkflowRun)}
  <RowActions
    actions={rowActions(run)}
    subject="{run.repo ?? 'this run'} · {run.workflow || 'workflow'} #{run.run_number ||
      run.github_run_id}"
  />
{/snippet}

{#snippet queueWaitCell(run: WorkflowRun)}
  {#if run.state === 'queued' && !run.started_at}
    <span class="waiting"><Duration from={run.queued_at} live /> so far</span>
  {:else}
    {formatDuration(run.queue_wait_ms)}
  {/if}
{/snippet}

{#snippet durationCell(run: WorkflowRun)}
  {#if run.state === 'in_progress' && run.started_at}
    <span class="waiting"><Duration from={run.started_at} live /> so far</span>
  {:else if run.duration_ms}
    {formatDuration(run.duration_ms)}
  {:else}
    <span class="none">{NO_VALUE}</span>
  {/if}
{/snippet}

{#snippet queuedCell(run: WorkflowRun)}
  <RelativeTime value={run.queued_at} />
{/snippet}

{#snippet runJobs(run: WorkflowRun)}
  <RunJobs {run} onopen={open} />
{/snippet}

<PageHeader title="Workflows" onrefresh={refreshPage} />
<PageBand page="workflows" line={bandLine}>
  <!-- The sentence counts the jobs in flight; the rows say whose they are. -->
  {#snippet aside()}
    {#if fleet.loaded}<BandInFlight all={filters.all} />{/if}
  {/snippet}
</PageBand>

{#snippet viewChips()}
  {@const pressed = viewSelection(view)}
  <FilterChips
    label="Filter jobs by status"
    options={jobViewChips(undefined, false)}
    selected={pressed.selected}
    none={pressed.none}
    onchange={(next) => setView(pickView(view, next))}
  />
{/snippet}

<div class="content">
  <JobFilters
    {compact}
    foldFacets
    stateFacet={view === ''}
    statusChips={view === ''}
    said={viewSaid(view, setView)}
    value={filters}
    {facets}
    pools={fleet.pools}
    hosts={fleet.hosts}
    {labelOptions}
    onchange={patch}
    onclear={clearFilters}
  />

  <!--
    The list card: the workflows' tile, how many runs the view leaves over the
    title, the level switch opposite, and the status views as chips where the
    row of buttons was, pressed one at a time. The chips carry no counts here:
    the band's figures count jobs and these rows are runs, so no figure the
    page has is true of them. The grid is bare inside, so the page shows one
    frame.
  -->
  <Panel
    title="All runs"
    icon={Workflow}
    eyebrow={total ? pluralise(total, 'run') : undefined}
    flush
    class="list-card"
  >
    {#snippet actions()}
      <LevelSwitch level="runs" />
    {/snippet}
    <DataGrid
      gridId="workflows"
      toolbar={viewChips}
      label="Workflow runs"
      {columns}
      fetcher={fetchCounted}
      {rowId}
      {filters}
      defaultSort="queued_at"
      defaultOrder="desc"
      noun="runs"
      bare
      {liveKey}
      expanded={runJobs}
      expandHeader="Jobs"
      {emptyTitle}
      {emptyDescription}
    >
      {#snippet emptyAction()}
        {#if narrowed}
          {#if view !== '' && view !== 'all'}
            <!-- Most jobs somebody looks up by ID or branch have finished, and
       the page opens on what is running. -->
            <Button onclick={() => setView('all')}>Search every status</Button>
          {/if}
          <Button variant="secondary" onclick={clearFilters}>Clear filters</Button>
        {:else if view !== '' && view !== 'all'}
          <Button variant="secondary" onclick={() => setView('all')}>Show every status</Button>
        {:else if !filters.unmatched}
          {#if filters.all}
            <Button variant="secondary" href="/installations">Check webhook delivery</Button>
          {:else}
            <Button variant="secondary" onclick={() => patch({ all: true })}>
              Include other runners
            </Button>
          {/if}
        {/if}
      {/snippet}
    </DataGrid>
  </Panel>
</div>

<JobDrawer bind:open={drawerOpen} bind:job={selected} onclose={() => (selected = null)} />

<ConfirmDialog
  bind:open={provisioningOpen}
  title="{provisioningActionLabel(pending?.action)}: every queued job of the run"
  name={runName(pending?.run)}
  description={`${runName(pending?.run)}. ${provisioningDescription(pending?.action)}`}
  consequences={[
    `${(pending?.run.jobs?.queued ?? 0) - (pending?.run.jobs?.removed ?? 0)} queued ${(pending?.run.jobs?.queued ?? 0) - (pending?.run.jobs?.removed ?? 0) === 1 ? 'job' : 'jobs'} of the run will change${pending?.run.jobs?.removed ? `. The ${pending.run.jobs.removed} removed from the queue ${pending.run.jobs.removed === 1 ? 'stays' : 'stay'} as ${pending.run.jobs.removed === 1 ? 'it is' : 'they are'}` : ''}. Jobs already running, finished, or on somebody else\u2019s runners are unaffected, and so is GitHub\u2019s view of the run.`,
    'A job that starts or finishes before this reaches the server is skipped and reported.',
  ]}
  confirmLabel={provisioningActionLabel(pending?.action)}
  onconfirm={confirmProvisioning}
  oncancel={() => (pending = null)}
/>

<ConfirmDialog
  bind:open={cancelOpen}
  title="Cancel workflow run"
  name={cancelTarget?.workflow || 'workflow run'}
  description="GitHub can only cancel the whole workflow run. Every queued or running job in this run will be stopped."
  consequences={[
    `Run ${cancelTarget?.run_number ? '#' + cancelTarget.run_number : (cancelTarget?.github_run_id ?? '')} in ${cancelTarget?.repo ?? 'GitHub'} will be cancelled.`,
  ]}
  confirmLabel={forceCancel ? 'Force cancel run' : 'Cancel run'}
  onconfirm={confirmCancel}
  oncancel={() => (forceCancel = false)}
>
  <Checkbox
    bind:checked={forceCancel}
    label="Force cancellation"
    description="Use this only if GitHub leaves an ordinary cancellation stuck. It bypasses conditions that would otherwise keep the run alive."
  />
</ConfirmDialog>

<style>
  .content {
    display: flex;
    flex-direction: column;
    gap: var(--z-space-4);
  }
  .state,
  .run {
    display: inline-flex;
    /* A second attempt goes under the number rather than off the cell's edge. */
    flex-wrap: wrap;
    align-items: center;
    gap: var(--z-space-1) var(--z-space-2);
    white-space: nowrap;
  }
  .state {
    flex-wrap: wrap;
    min-width: 0;
    max-width: 100%;
    white-space: normal;
  }
  .attempt {
    color: var(--z-text-subtle);
    font-size: var(--z-text-xs);
  }
  .jobs {
    display: inline-flex;
    align-items: baseline;
    gap: var(--z-space-2);
    min-width: 0;
    max-width: 100%;
  }
  .summary {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    color: var(--z-text-muted);
    font-size: var(--z-text-xs);
  }
  .none {
    color: var(--z-text-subtle);
  }
  .waiting {
    color: var(--z-pending);
    white-space: nowrap;
  }
</style>
