<!--
  One runner, for the moment something has gone wrong with it.

  The order of the page is the order of the questions: what state is it in and
  who owns it, what is it running, how did it get here, what is it made of, and
  then the job's build output. Runner diagnostics have their own view, because
  worker debug messages do not explain a workflow's progress.

  Nothing here polls. The detail arrives once, and again if the stream says some
  updates were missed; after that the runner's own SSE updates are merged into
  it, so the badge, the job and the resource figures move on their own. The
  timeline is refetched when, and only when, the state actually changes.
-->
<script lang="ts">
  import AskEli from '$lib/assistant/AskEli.svelte';
  import { CircleSlash, ExternalLink, TriangleAlert, Trash2, Unplug } from '@lucide/svelte';
  import { formatAbsolute } from '$lib/format';
  import { ApiError, getRunner, getRunnerTimeline } from '$lib/api/client';
  import { events } from '$lib/api/sse';
  import type { Job, Runner, RunnerDetail, TimelineEntry } from '$lib/api/types';
  import { faultLabel } from '$lib/faults';
  import { router } from '$lib/router';
  import { fleet } from '$lib/state/fleet.svelte';
  import { session } from '$lib/state/session.svelte';
  import { viewport } from '$lib/state/viewport.svelte';
  import Button from '$lib/components/Button.svelte';
  import EmptyState from '$lib/components/EmptyState.svelte';
  import ErrorState from '$lib/components/ErrorState.svelte';
  import PageHeader from '$lib/components/PageHeader.svelte';
  import RelativeTime from '$lib/components/RelativeTime.svelte';
  import Skeleton from '$lib/components/Skeleton.svelte';
  import LogViewer from '$lib/logs/LogViewer.svelte';
  import JobSteps from '$lib/jobs/JobSteps.svelte';
  import RunnerConfirm from '$lib/runners/RunnerConfirm.svelte';
  import { AFTER_GRACE } from '$lib/runners/grace';
  import RunnerFacts from '$lib/runners/RunnerFacts.svelte';
  import MemoryBadgeCard from '$lib/runners/MemoryBadgeCard.svelte';
  import RunnerMemoryBadges from '$lib/runners/RunnerMemoryBadges.svelte';
  import { memoryBadges } from '$lib/runners/memory-badges';
  import RunnerJob from '$lib/runners/RunnerJob.svelte';
  import Panel from '$lib/components/Panel.svelte';
  import RunnerResources from '$lib/runners/RunnerResources.svelte';
  import RunnerTimeline from '$lib/runners/RunnerTimeline.svelte';
  import RunnerStatus from '$lib/runners/RunnerStatus.svelte';

  const id = $derived(router.params.id ?? '');
  const canOperate = $derived(session.can('operator'));

  /**
   * The output is what a phone opens this page for, so it comes first there. Moved
   * in the page rather than in CSS, so that Tab goes the same way, and it is the
   * facts that move: the log goes on being the one that is open and part read.
   */
  function outputFirstOnPhone(body: HTMLElement): void {
    const facts = body.querySelector(':scope > .layout')!;
    if (viewport.phone) body.append(facts);
    else body.prepend(facts);
  }

  let runner = $state<RunnerDetail | null>(null);
  let timeline = $state<TimelineEntry[]>([]);
  let loading = $state(true);
  let error = $state<unknown>(null);
  let gone = $state(false);
  let diagnosticsOpen = $state(false);
  /**
   * The log that has been put on the page. It stays until the page is left, or
   * the diagnostics are closed, whatever the controller says next: by then it
   * may be the only copy.
   */
  let shownLog = $state<'' | 'build' | 'diagnostics'>('');
  /** Which runner and state the timeline on screen belongs to. */
  let timelineFor = '';
  /** Which runner the page is showing, so moving to another one starts clean. */
  let showing = '';
  /** Ends every read for a runner once the page has moved on to another. */
  let page = new AbortController();

  /* -- loading --------------------------------------------------------------- */

  /** What the stream said while a read was in flight, which is newer than its answer. */
  let since: { row?: Runner; job?: Job } = {};

  /** A frame is the runner's whole view, and a view leaves out what a runner has
      none of: spreading it over the page's copy would keep a loan, or a list of
      folders, that the runner no longer has -- the card for a valve that was
      switched off would stay until the page was reloaded. */
  function overlay(detail: RunnerDetail, row: Runner): RunnerDetail {
    const { memory_resource: _memory, scratch: _scratch, ...kept } = detail;
    return { ...kept, ...row };
  }

  async function load(runnerId: string, signal: AbortSignal): Promise<void> {
    loading = true;
    since = {};
    try {
      let detail = await getRunner(runnerId, signal);
      if (signal.aborted) return;
      // From the answer and not the frame laid over it: the timeline is as old
      // as the answer, and is read again if the state has moved on.
      timelineFor = `${runnerId}:${detail.state ?? ''}`;
      if (since.row) detail = overlay(detail, since.row);
      if (since.job && since.job.id === detail.current_job_id) detail.current_job = since.job;
      runner = detail;
      timeline = detail.timeline ?? [];
      error = null;
    } catch (cause) {
      if (signal.aborted) return;
      // What is on the page may be the last copy of a finished runner's log, so
      // a later read that fails never takes the page away.
      if (!runner) error = cause;
      else if (cause instanceof ApiError && cause.isNotFound) gone = true;
    } finally {
      if (!signal.aborted) loading = false;
    }
  }

  $effect(() => {
    const runnerId = id;
    if (runnerId === '') return;
    // Moving from one runner to another must not leave the previous one's
    // details on screen while the next request is in flight.
    if (showing !== runnerId) {
      showing = runnerId;
      runner = null;
      timeline = [];
      diagnosticsOpen = false;
      shownLog = '';
    }
    const controller = new AbortController();
    page = controller;
    gone = false;
    void load(runnerId, controller.signal);
    return () => controller.abort();
  });

  // Live updates for this runner alone. The fleet cache has them too, but the
  // detail response carries the host, the pool and the timeline with it, so the
  // page merges rather than replaces.
  $effect(() => {
    const runnerId = id;
    if (runnerId === '') return;
    const stop = [
      events.subscribe(['runner.created', 'runner.updated'], (row) => {
        if (row.id !== runnerId || !runner) return;
        since.row = row;
        runner = overlay(runner, row);
      }),
      events.subscribe('runner.deleted', (payload) => {
        if (payload.id === runnerId) gone = true;
      }),
      // Step updates need not change the runner's state, so they also arrive
      // through the job's own events.
      events.subscribe('job.updated', (job) => {
        if (!runner || job.id !== runner.current_job_id) return;
        since.job = job;
        runner = { ...runner, current_job: job };
      }),
      events.subscribe('resync', () => void refreshPage()),
    ];
    return () => {
      for (const off of stop) off();
    };
  });

  // The timeline changes only when the state does, so that is what it watches.
  $effect(() => {
    const runnerId = id;
    const current = runner?.state;
    if (runnerId === '' || !current) return;
    const key = `${runnerId}:${current}`;
    if (key === timelineFor) return;
    timelineFor = key;
    const controller = new AbortController();
    void (async () => {
      try {
        const result = await getRunnerTimeline(runnerId, controller.signal);
        if (!controller.signal.aborted) timeline = result.items ?? [];
      } catch {
        // The timeline is context, not the point of the page. Keeping the last
        // one is better than replacing it with an error.
      }
    })();
    return () => controller.abort();
  });

  $effect(() => {
    if (runner?.name) router.setTitle(runner.name);
  });

  /* -- what the header shows -------------------------------------------------- */

  // The cached runner first: draining flips the badge before the request that
  // caused it has come back. (A local called `state` would collide with the
  // `$state` rune, hence the name.)
  const liveState = $derived(fleet.runner(id)?.state ?? runner?.state);
  const terminal = $derived(liveState === 'removed' || liveState === 'failed');
  const hasBuild = $derived(Boolean(runner?.current_job) || liveState === 'busy');
  const running = $derived(!runner?.finished_at);
  $effect(() => {
    const readable = runner !== null && runner.logs_available !== false;
    if (shownLog === 'build') return;
    if (hasBuild && readable) shownLog = 'build';
    else if (!diagnosticsOpen) shownLog = '';
    else if (readable) shownLog = 'diagnostics';
  });
  // A failed runner is tidied away after ten minutes and its page lives on, so
  // the reason is shown for as long as the row carries a fault, not for as long
  // as the state says Failed.
  const failureMessage = $derived(
    liveState === 'failed' || (liveState === 'removed' && runner?.fault_kind)
      ? (runner?.message ?? '')
      : '',
  );
  // What the memory valve has done and which folders are in memory, as the same
  // cards the badges open, so the page says what the tooltip says.
  const memoryCards = $derived(runner ? memoryBadges(runner, { quiet: true }) : []);

  const noJobDescription = $derived.by(() => {
    switch (liveState) {
      case 'provisioning':
        return 'The runner is starting. Job output will be available after GitHub assigns it a job.';
      case 'registering':
        return 'The runner is registering with GitHub. It has not accepted a job yet.';
      case 'idle':
        return 'The runner is waiting for GitHub to assign a job. There is no job output to show yet.';
      case 'busy':
        return 'The runner is busy, but GitHub has not reported its job details yet.';
      case 'draining':
        return 'The runner is draining and will not accept another job. No current job is reported.';
      default:
        return 'No current job is recorded for this runner. Check Workflows for previous jobs and their output.';
    }
  });

  const logsReason = $derived.by(() => {
    if (liveState === 'removed') {
      return 'This runner is gone, so there is no container left to read. Its output was not kept after it exited.';
    }
    const host = runner?.host?.name ?? runner?.host_name;
    if (host) {
      return `${host} has not checked in recently, so its agent cannot relay this runner's output. Check the agent on that host.`;
    }
    return "Zoomies reads a runner's output through the agent on its host, and that host is not reachable right now.";
  });

  /* -- actions ----------------------------------------------------------------- */

  let confirmOpen = $state(false);
  let confirmAction = $state<'drain' | 'delete'>('drain');

  function ask(action: 'drain' | 'delete'): void {
    confirmAction = action;
    confirmOpen = true;
  }

  const targets = $derived(runner ? [runner] : []);

  /**
   * Removing takes the runner away from under this page, so there is nothing
   * left here to look at -- back to wherever the operator came from, the
   * runners grid if this page was opened directly. Draining leaves the runner
   * in place, still working, so that stays on the page.
   */
  function onRunnerConfirmed(): void {
    if (confirmAction === 'delete') router.back('/runners');
  }

  /**
   * Fetch this runner again. The detail response carries the host, the pool and
   * the timeline with it, so one request answers for the whole page -- and for
   * a runner that has gone since, the page says it has been removed, which is
   * usually what somebody pressed it to find out.
   */
  function refreshPage(): Promise<void> {
    if (id === '') return Promise.resolve();
    return load(id, page.signal);
  }
</script>

<PageHeader
  title={runner?.name ??
    (error instanceof ApiError && error.isNotFound ? 'Runner not found' : 'Runner')}
  breadcrumb={[{ label: 'Runners', href: '/runners' }, { label: runner?.name ?? 'Runner' }]}
  onrefresh={refreshPage}
>
  {#snippet meta()}
    {#if runner}
      <RunnerStatus runner={fleet.runner(id) ?? runner} />
      <!-- The page's own copy, which the runner's events are merged into: it is
           the freshest there is on first load, where the cache may hold a row
           from some time ago. -->
      <RunnerMemoryBadges {runner} quiet />
      {#if runner.pool_name}
        <span class="crumb">
          in <a href="/pools/{runner.pool_id}">{runner.pool_name}</a>
        </span>
      {/if}
      {#if runner.host_name}
        <span class="crumb">
          on <a href={runner.host_id ? `/hosts/${runner.host_id}` : '/hosts'}>{runner.host_name}</a>
        </span>
      {/if}
      <span class="crumb"><RelativeTime value={runner.created_at} prefix="created" /></span>
    {/if}
  {/snippet}

  {#if runner && canOperate}
    <Button
      variant="secondary"
      icon={CircleSlash}
      disabled={terminal || liveState === 'draining'}
      help="Take no new work and exit. A job it is running has the drain grace to finish first."
      reason={terminal
        ? 'This runner has already finished, so there is nothing to drain.'
        : liveState === 'draining'
          ? `This runner is already draining. ${AFTER_GRACE}`
          : undefined}
      onclick={() => ask('drain')}
    >
      Drain
    </Button>
    <Button variant="danger" icon={Trash2} onclick={() => ask('delete')}>Remove</Button>
  {/if}
  {#if runner}
    <AskEli
      context={{
        kind: 'runner',
        title: runner.name || runner.id || 'Runner',
        facts: {
          'Runner ID': runner.id,
          State: liveState,
          Pool: runner.pool_name,
          Host: runner.host_name,
          Failure: failureMessage || runner.message,
        },
        question:
          failureMessage !== ''
            ? 'Help me diagnose this runner failure and plan a safe recovery.'
            : 'Explain this runner state and what I should check next.',
      }}
    />
  {/if}
</PageHeader>

{#if gone}
  <p class="callout neutral">
    <TriangleAlert size={15} aria-hidden="true" />
    <span>
      This runner has been removed. What is on this page is the last thing the controller knew about
      it.
    </span>
  </p>
{/if}

{#if failureMessage}
  <!--
    A failed runner says what went wrong and, since the categories, what to do
    about it. A runner that never took a job is the case this matters most for:
    nothing else in the system says why a pool's containers will not start,
    because the jobs it was meant for are still queued and none of them is
    marked failed.
  -->
  <div class="callout danger stacked">
    <TriangleAlert size={15} aria-hidden="true" />
    <div class="callout-body">
      {#if runner?.fault_kind}
        <p class="callout-heading">{faultLabel(runner.fault_kind)}</p>
      {/if}
      <p>{failureMessage}</p>
      {#if runner?.fault_fix}
        <p class="callout-fix"><span class="callout-fix-label">Fix</span> {runner.fault_fix}</p>
      {/if}
    </div>
  </div>
{/if}

<!--
  A cleanup failure is a different thing from a failed runner, and it is shown
  even on a removed one -- especially on a removed one. A failed runner is a job
  that did not run; this is something still on a host or on somebody's
  organisation, and the row it belongs to is the only place it is written down.
  Zoomies keeps retrying, so the wording says that rather than asking for an
  action that may already be unnecessary.
-->
{#if runner?.cleanup_error}
  <p class="callout pending">
    <TriangleAlert size={15} aria-hidden="true" />
    <span>
      Zoomies could not finish taking this runner away{runner.cleanup_attempts
        ? ` after ${runner.cleanup_attempts} ${runner.cleanup_attempts === 1 ? 'attempt' : 'attempts'}`
        : ''}: {runner.cleanup_error}. Something is left behind, a container on its host, or a
      registration on GitHub. Zoomies keeps retrying, and this clears when it succeeds.
    </span>
  </p>
{/if}

{#snippet output()}
  {#if runner}
    <div class="output">
      <Panel title="Job output" description="Build output streamed live from this runner.">
        {#snippet actions()}
          {#if runner?.current_job?.html_url}
            <Button href={runner.current_job.html_url} newTab iconAfter={ExternalLink}
              >Open on GitHub</Button
            >
          {/if}
        {/snippet}
        <div class="job-output">
          {#if runner.current_job}
            {#if (runner.current_job.steps ?? []).length > 0}
              <details class="steps-summary">
                <summary>Step summary</summary>
                <JobSteps
                  steps={runner.current_job.steps ?? []}
                  failedStep={runner.current_job.failed_step ?? null}
                  running={runner.current_job.state === 'in_progress'}
                />
              </details>
            {:else}
              <p>GitHub has not reported any steps yet.</p>
            {/if}
            {#if !runner.current_job.html_url}<p>
                GitHub has not supplied an output link for this job yet.
              </p>{/if}
          {:else}
            <p>{noJobDescription}</p>
            {#if terminal}<div><Button href="/workflows">View workflows</Button></div>{/if}
          {/if}
          {#if hasBuild || shownLog === 'build'}
            {#if runner.logs_available === false && shownLog !== 'build'}
              <EmptyState
                icon={Unplug}
                title="Live output is unavailable"
                description={logsReason}
              />
            {:else}
              {#key id}<div class="log-frame">
                  <LogViewer runnerId={id} runnerName={runner.name} buildOutput />
                </div>{/key}
            {/if}
          {/if}
        </div>
      </Panel>
      {#if !hasBuild && shownLog !== 'build'}
        <details class="diagnostics" bind:open={diagnosticsOpen}>
          <summary>Runner diagnostics</summary>
          <p class="diagnostics-note">
            Raw startup, registration and worker messages for troubleshooting this runner. Workflow
            step output is available on GitHub.
          </p>
          {#if diagnosticsOpen && runner.logs_available === false && shownLog !== 'diagnostics'}
            <div class="unavailable">
              <EmptyState
                icon={Unplug}
                title="The log cannot be read right now"
                description={logsReason}
              >
                {#if liveState !== 'removed'}<Button variant="secondary" href="/hosts"
                    >Check the hosts</Button
                  >{/if}
              </EmptyState>
            </div>
          {:else if diagnosticsOpen}
            {#key id}<div class="log-frame">
                <LogViewer runnerId={id} runnerName={runner.name} />
              </div>{/key}
          {/if}
        </details>
      {/if}
    </div>
  {/if}
{/snippet}

{#if error}
  <ErrorState {error} title="That runner could not be loaded" onretry={() => void refreshPage()} />
{:else if loading && !runner}
  {#if viewport.phone}<div class="log-skeleton"><Skeleton height="24rem" /></div>{/if}
  <div class="layout" aria-busy="true">
    <div class="column">
      <Skeleton height="8rem" />
      <Skeleton height="14rem" />
      <Skeleton height="18rem" />
    </div>
    <div class="column">
      <Skeleton height="18rem" />
    </div>
  </div>
  {#if !viewport.phone}<div class="log-skeleton"><Skeleton height="24rem" /></div>{/if}
  <span class="sr-only">Loading this runner</span>
{:else if runner}
  <div {@attach outputFirstOnPhone}>
    {@render output()}
    <div class="layout">
      <div class="column">
        <Panel
          title="Current job"
          description="What this runner is working on right now, and the run it belongs to."
        >
          <RunnerJob job={runner.current_job} idle={liveState === 'idle' || liveState === 'busy'} />
        </Panel>

        <Panel
          title="Timeline"
          description="How long it spent in each state. This is a summary of the runner's life rather than an audit trail: a runner that went idle, busy and idle again shows only the most recent of those."
        >
          <RunnerTimeline entries={timeline} {running} />
        </Panel>

        <Panel title="Resource usage" description="As the host's agent last reported it.">
          {#if runner.cpu_resource}
            <p class="text-sm text-muted-foreground">
              CPU allocation: {runner.cpu_resource.current_cpus ?? 'Not reported'} current ·
              {runner.cpu_resource.guaranteed_cpus ?? 'Not reported'} guaranteed ·
              {runner.cpu_resource.ceiling_cpus ?? 'Not reported'} ceiling
            </p>
            {#if runner.cpu_resource.sized_for_cpus}
              <p class="text-sm text-muted-foreground">
                Builds sized for {runner.cpu_resource.sized_for_cpus} CPUs: Cargo, .NET and the JVM were
                started with workers for the ceiling, so a boost that arrives mid-job can be used.
              </p>
            {/if}
          {/if}
          {#if runner.resource_sample?.sampled_at}
            <p class="text-sm text-muted-foreground">
              Last successful sample: {formatAbsolute(runner.resource_sample.sampled_at)}. Values
              may be retained if sampling fails.
            </p>
          {:else}
            <p class="text-sm text-muted-foreground">Sample freshness is unknown.</p>
          {/if}
          {#if runner.resource_sample?.cpu_throttling}
            <p class="text-sm text-muted-foreground">
              CPU quota throttled {runner.resource_sample.cpu_throttling.throttled_periods ?? 0} of {runner
                .resource_sample.cpu_throttling.periods ?? 0} periods, totalling {(
                (runner.resource_sample.cpu_throttling.throttled_nanoseconds ?? 0) / 1e9
              ).toFixed(2)} seconds since this workload started.
            </p>
          {/if}
          <RunnerResources
            cpuPercent={runner.cpu_percent}
            memoryBytes={runner.memory_bytes}
            limits={runner.pool?.resources}
            allocatedCpus={runner.allocated_cpus}
            allocatedMemoryMb={runner.allocated_memory_mb}
            allocationSource={runner.allocation_source}
            hostThrottle={(fleet.host(runner.host_id) ?? runner.host)?.throttle}
            backend={(runner.pool ?? fleet.pool(runner.pool_id))?.backend}
            lentMemoryMb={runner.memory_resource?.lent_mb}
          />
        </Panel>
      </div>

      <div class="column">
        <Panel title="Details">
          <RunnerFacts {runner} />
        </Panel>

        {#if memoryCards.length > 0}
          <Panel
            title="Memory and folders"
            description="What the memory valve has done for this runner, and which of its folders are kept in memory."
          >
            <div class="memory-cards" data-testid="memory-cards">
              {#each memoryCards as badge (badge.key)}
                <div class="memory-card"><MemoryBadgeCard {badge} /></div>
              {/each}
            </div>
          </Panel>
        {/if}
      </div>
    </div>
  </div>
{/if}

<RunnerConfirm
  bind:open={confirmOpen}
  action={confirmAction}
  {targets}
  ondone={onRunnerConfirmed}
/>

<style>
  /* One card per thing there is to say, with a rule between them. */
  .memory-cards {
    display: grid;
    gap: var(--z-space-4);
  }
  .memory-card + .memory-card {
    padding-top: var(--z-space-4);
    border-top: var(--z-border-width) solid var(--z-border);
  }
  .stacked {
    align-items: flex-start;
  }
  .callout-body {
    display: flex;
    flex-direction: column;
    gap: var(--z-space-1);
    min-width: 0;
  }
  .callout-body p {
    margin: 0;
  }
  .callout-heading {
    font-weight: var(--z-weight-semibold);
  }
  .callout-fix-label {
    font-weight: var(--z-weight-semibold);
  }
  .crumb {
    font-size: var(--z-text-xs);
    color: var(--z-text-muted);
  }
  .crumb a {
    color: var(--z-accent);
    text-decoration: none;
  }
  .crumb a:hover {
    text-decoration: underline;
  }
  .callout {
    display: flex;
    align-items: flex-start;
    gap: var(--z-space-2);
    margin: 0 0 var(--z-space-4);
    padding: var(--z-space-3) var(--z-space-4);
    border: var(--z-border-width) solid var(--z-border);
    border-radius: var(--z-radius-md);
    font-size: var(--z-text-base);
    line-height: var(--z-leading-base);
  }
  .callout.danger {
    border-color: var(--z-danger-border);
    background: var(--z-danger-subtle);
    color: var(--z-danger);
  }
  .callout.neutral {
    border-color: var(--z-neutral-border);
    background: var(--z-neutral-subtle);
    color: var(--z-text-muted);
  }
  /* Pending rather than danger: something is left behind, but Zoomies is still
     retrying and it usually clears itself. Red here would compete with a real
     failure on the same page. */
  .callout.pending {
    border-color: var(--z-pending-border);
    background: var(--z-pending-subtle);
    color: var(--z-text);
  }
  .layout {
    display: grid;
    grid-template-columns: minmax(0, 3fr) minmax(0, 2fr);
    gap: var(--z-space-4);
    align-items: start;
  }
  .layout + :is(.output, .log-skeleton),
  :is(.output, .log-skeleton) + .layout {
    margin-top: var(--z-space-6);
  }
  .column {
    display: flex;
    flex-direction: column;
    gap: var(--z-space-4);
    min-width: 0;
  }
  .output {
    display: flex;
    flex-direction: column;
    gap: var(--z-space-3);
  }
  .job-output {
    display: flex;
    flex-direction: column;
    gap: var(--z-space-3);
    min-width: 0;
  }
  .job-output p,
  .diagnostics-note {
    margin: 0;
    font-size: var(--z-text-xs);
    line-height: var(--z-leading-xs);
    color: var(--z-text-muted);
  }
  .diagnostics summary,
  .steps-summary summary {
    cursor: pointer;
    font-size: var(--z-text-sm);
    font-weight: var(--z-weight-medium);
    color: var(--z-text-muted);
  }
  .steps-summary :global(.steps) {
    margin-top: var(--z-space-3);
  }
  .diagnostics-note {
    margin: var(--z-space-3) 0;
  }
  /* Tall enough to be worth reading, capped so the page never becomes one
     enormous terminal on a large monitor. */
  .log-frame {
    height: clamp(32rem, 65vh, 52rem);
    min-width: 0;
  }
  .unavailable {
    border: var(--z-border-width) solid var(--z-border);
    border-radius: var(--z-radius-xl);
    background: var(--z-surface);
  }
  @media (max-width: 1180px) {
    .layout {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
