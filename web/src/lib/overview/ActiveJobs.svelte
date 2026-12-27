<!--
  What is running right now.

  Jobs arrive here the moment a runner picks one up: one fetch when the page
  opens, then `job.updated` frames from the stream. A job that leaves
  `in_progress` leaves the list, so this is always the present tense.

  It shows this fleet's own work by default. GitHub reports every job in the
  repositories an installation covers, so an organisation that also uses
  hosted, vendor or another self-hosted provider's runners would otherwise
  find this panel headed "what the fleet is running" listing a job on a
  machine Zoomies has never seen. The switch widens it to everything GitHub
  reports, and every row it adds says whose runner has it.
-->
<script lang="ts">
  import Tooltip from '$lib/components/Tooltip.svelte';
  import { readableJobText } from '$lib/jobs/name';
  import { CircleSlash, ExternalLink, Workflow } from '@lucide/svelte';
  import { listJobs } from '$lib/api/client';
  import { events } from '$lib/api/sse';
  import { FrameLayer } from '$lib/frame-layer';
  import type { Job } from '$lib/api/types';
  import { fleet } from '$lib/state/fleet.svelte';
  import { prefs } from '$lib/state/prefs.svelte';
  import { formatNumber, toMillis } from '$lib/format';
  import { ELSEWHERE, managedJob, ranHere } from '$lib/status';
  import Badge from '$lib/components/Badge.svelte';
  import Duration from '$lib/components/Duration.svelte';
  import EmptyState from '$lib/components/EmptyState.svelte';
  import ErrorState from '$lib/components/ErrorState.svelte';
  import Skeleton from '$lib/components/Skeleton.svelte';
  import Panel from '$lib/components/Panel.svelte';

  interface Props {
    class?: string;
  }

  let { class: className = '' }: Props = $props();

  /**
   * A glimpse, not the whole fleet: the Overview should say what is running
   * without becoming a second Jobs page, and every row here sets the height
   * of the events card beside it. The Jobs page is for the rest.
   */
  const SHOWN = 6;
  const FETCH = 50;

  let jobs = $state.raw<Job[]>([]);
  /** Whether more were running than were fetched, so every count here is a floor. */
  let cut = $state(false);
  let loading = $state(true);
  let error = $state<unknown>(null);

  function startedAt(job: Job): number {
    return toMillis(job.started_at) ?? toMillis(job.queued_at) ?? 0;
  }

  /** Newest first, and stable: a job's start time does not change under you. */
  function order(rows: Job[]): Job[] {
    return rows.sort((a, b) => startedAt(b) - startedAt(a));
  }

  /** Whether the panel is showing jobs this fleet had no hand in. */
  const others = $derived(prefs.otherRunners);

  /** What belongs on the page, in the mode it is in. */
  function belongs(job: Job): boolean {
    return others || managedJob(job);
  }

  /** Frames that arrive while a read is out, so a late answer does not undo them. */
  const layer = new FrameLayer<Job>();

  /** The same test the fetch applies, so a frame and a read agree on what belongs. */
  const running = (job: Job): boolean =>
    job.state === 'in_progress' && !job.cancel_requested_at && belongs(job);

  async function load(all: boolean, signal?: AbortSignal): Promise<void> {
    const mark = layer.begin();
    let settled = false;
    try {
      const page = await listJobs(
        {
          state: ['in_progress'],
          // A job whose run has been cancelled has had its runner taken away
          // already; GitHub's completion delivery is all that is outstanding.
          // The tile above this panel stopped counting it at the moment of the
          // cancellation, so the list has to as well.
          cancelling: false,
          // The filter is the server's, not a slice of a page: on a busy
          // organisation a page of fifty running jobs can be somebody else's
          // fifty, and filtering here would leave the panel empty and wrong.
          managed: all ? undefined : true,
          limit: FETCH,
          sort: 'started_at',
          order: 'desc',
        },
        signal,
      );
      settled = true;
      cut = (page.total ?? 0) > FETCH;
      jobs = order(
        layer.settle(
          mark,
          (page.items ?? []).filter((row) => Boolean(row.id)),
          running,
        ),
      );
      error = null;
    } catch (cause) {
      if (signal?.aborted) return;
      error = cause;
    } finally {
      if (!settled) layer.end(mark);
      if (!signal?.aborted) loading = false;
    }
  }

  $effect(() => {
    const all = others;
    const controller = new AbortController();
    void load(all, controller.signal);
    return () => controller.abort();
  });

  // One reconciling fetch after a gap in the stream, for the same reason the
  // fleet cache does one: the replay buffer is finite.
  let previous: string | null = null;
  $effect(() => {
    const status = fleet.connection;
    if (previous !== null && previous !== 'live' && status === 'live') void load(others);
    previous = status;
  });

  $effect(() =>
    events.subscribe('job.updated', (job) => {
      if (!job.id) return;
      layer.note(job);
      const next = jobs.filter((row) => row.id !== job.id);
      // The same test the fetch applies, so a cancellation arriving over the
      // stream takes the job off the panel rather than waiting for a reload.
      if (running(job)) next.push(job);
      jobs = order(next);
    }),
  );

  const shown = $derived(jobs.slice(0, SHOWN));
  const overflow = $derived(Math.max(0, jobs.length - SHOWN));

  function runnerName(job: Job): string {
    return job.runner_name ?? fleet.runner(job.runner_id)?.name ?? 'Unassigned';
  }
</script>

<Panel
  title="Active jobs"
  icon={Workflow}
  description={others ? 'Wherever it is running.' : undefined}
  class={className}
  flush
>
  {#snippet actions()}
    {#if !loading && jobs.length > 0}
      <Badge
        tone="accent"
        label="{formatNumber(jobs.length)}{cut ? '+' : ''} running"
        dot={false}
      />
    {/if}
    <a class="view-all" href={'/jobs?state=in_progress' + (others ? '&all=true' : '')}>View all</a>
  {/snippet}

  {#if error}
    <div class="pad">
      <ErrorState
        {error}
        compact
        title="The running jobs could not be loaded"
        onretry={() => void load(others)}
      />
    </div>
  {:else if loading}
    <p class="sr-only">Loading running jobs.</p>
    <ul class="rows" aria-hidden="true">
      {#each [0, 1, 2] as row (row)}
        <li class="row">
          <div class="what"><Skeleton width="60%" height="var(--z-text-base)" /></div>
          <div class="who"><Skeleton width="8rem" height="var(--z-text-xs)" /></div>
          <div class="elapsed"><Skeleton width="3rem" height="var(--z-text-xs)" /></div>
        </li>
      {/each}
    </ul>
  {:else if jobs.length === 0}
    <EmptyState
      icon={CircleSlash}
      compact
      title="Nothing is running right now"
      description={others
        ? 'GitHub is running nothing for these repositories, here or anywhere else.'
        : 'A job appears here the moment a runner of this fleet picks it up. Include other runners above to see what GitHub is running elsewhere.'}
    />
  {:else}
    <ul class="rows">
      {#each shown as job (job.id)}
        <li class="row">
          <div class="what">
            {#if job.html_url}
              <Tooltip bare text="Open this run on GitHub">
                <a class="title" href={job.html_url} target="_blank" rel="noreferrer noopener">
                  <span class="repo mono">{job.repo ?? 'Unknown repository'}</span>
                  <span class="workflow">{job.workflow ?? 'Unknown workflow'}</span>
                  <ExternalLink size={12} aria-hidden="true" />
                  <span class="sr-only">Opens on GitHub in a new tab</span>
                </a>
              </Tooltip>
            {:else}
              <span class="title">
                <span class="repo mono">{job.repo ?? 'Unknown repository'}</span>
                <span class="workflow">{job.workflow ?? 'Unknown workflow'}</span>
              </span>
            {/if}
            {#if readableJobText(job.job_name)}<p class="job-name">
                {readableJobText(job.job_name)}
              </p>{/if}
          </div>
          <p class="who">
            <span class="sr-only">Runner </span>
            {#if job.runner_id}
              <a href="/runners/{job.runner_id}">{runnerName(job)}</a>
            {:else}
              <span class="muted">{runnerName(job)}</span>
            {/if}
            {#if !ranHere(job)}
              <Badge status={ELSEWHERE} size="sm" help={ELSEWHERE.hint} />
            {/if}
          </p>
          <p class="elapsed">
            <span class="sr-only">Running for </span>
            <Duration from={job.started_at} live />
          </p>
        </li>
      {/each}
    </ul>
    {#if overflow > 0}
      <p class="more">
        <a href={'/jobs?state=in_progress' + (others ? '&all=true' : '')}
          >and {formatNumber(overflow)}{cut ? '+' : ''} more on the jobs page</a
        >
      </p>
    {/if}
  {/if}
</Panel>

<style>
  .view-all {
    color: var(--z-accent);
    font-size: var(--z-text-xs);
  }
  .pad {
    padding: var(--z-space-4) var(--z-space-5);
  }
  .rows {
    margin: 0;
    padding: 0;
    list-style: none;
  }
  .row {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(6rem, 12rem) 5rem;
    align-items: center;
    gap: var(--z-space-4);
    padding: var(--z-space-3) var(--z-space-5);
    border-bottom: var(--z-border-width) solid var(--z-border);
  }
  .row:last-child {
    border-bottom: 0;
  }
  .what {
    min-width: 0;
  }
  .title {
    display: inline-flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: var(--z-space-1) var(--z-space-2);
    color: var(--z-text);
    text-decoration: none;
  }
  a.title:hover .workflow,
  a.title:hover .repo {
    color: var(--z-accent);
    text-decoration: underline;
  }
  .repo {
    font-size: var(--z-text-xs);
    color: var(--z-text-muted);
    overflow-wrap: anywhere;
  }
  .workflow {
    font-size: var(--z-text-base);
    font-weight: var(--z-weight-medium);
    overflow-wrap: anywhere;
  }
  .job-name {
    margin: var(--z-space-1) 0 0;
    font-size: var(--z-text-xs);
    color: var(--z-text-subtle);
    overflow-wrap: anywhere;
  }
  .who {
    margin: 0;
    min-width: 0;
    font-size: var(--z-text-xs);
    overflow-wrap: anywhere;
  }
  .who a {
    color: var(--z-accent);
    text-decoration: none;
  }
  .who a:hover {
    text-decoration: underline;
  }
  .muted {
    color: var(--z-text-subtle);
  }
  .elapsed {
    margin: 0;
    justify-self: end;
    font-size: var(--z-text-xs);
    color: var(--z-text-muted);
  }
  .more {
    margin: 0;
    padding: var(--z-space-3) var(--z-space-5);
    border-top: var(--z-border-width) solid var(--z-border);
    font-size: var(--z-text-xs);
  }
  .more a {
    color: var(--z-accent);
  }
  @media (max-width: 768px) {
    .row {
      grid-template-columns: minmax(0, 1fr) auto;
      gap: var(--z-space-1) var(--z-space-3);
    }
    .what {
      grid-column: 1 / -1;
    }
    .elapsed {
      justify-self: end;
    }
  }
</style>
