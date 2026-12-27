<script lang="ts">
  import { tick } from 'svelte';
  import { SvelteMap } from 'svelte/reactivity';
  import { Check, CircleCheck } from '@lucide/svelte';
  import { acknowledgeJob, listJobs, reopenJobAttention } from '$lib/api/client';
  import { events } from '$lib/api/sse';
  import type { Job } from '$lib/api/types';
  import { formatNumber } from '$lib/format';
  import { readableJobText } from '$lib/jobs/name';
  import { fleet } from '$lib/state/fleet.svelte';
  import { prefs } from '$lib/state/prefs.svelte';
  import { session } from '$lib/state/session.svelte';
  import { toasts } from '$lib/state/toasts.svelte';
  import ErrorState from '$lib/components/ErrorState.svelte';
  import IconButton from '$lib/components/IconButton.svelte';
  import JobDrawer from '$lib/jobs/JobDrawer.svelte';
  import OverviewDisclosure from './OverviewDisclosure.svelte';
  import RelativeTime from '$lib/components/RelativeTime.svelte';
  import Skeleton from '$lib/components/Skeleton.svelte';
  import { eliCanRepairRun } from '$lib/repairs/workspace';
  import RunReview from '$lib/repairs/RunReview.svelte';

  interface Props {
    class?: string;
  }

  let { class: className = '' }: Props = $props();

  /**
   * A glance with the count, not the list: the Jobs page's view is for the whole
   * of it. Kept short on purpose, because the panel sits above the pools and
   * the Overview's own rule is that nothing needing a person pushes the fleet
   * below the fold of a 1440x900 laptop.
   */
  const SHOWN = 2;

  let jobs = $state.raw<Job[]>([]);
  const runs = $derived.by(() => {
    const groups = new SvelteMap<string, Job[]>();
    for (const job of jobs) {
      const key =
        job.repo && job.github_run_id ? `${job.repo}:${job.github_run_id}` : `job:${job.id}`;
      const group = groups.get(key);
      if (group) group.push(job);
      else groups.set(key, [job]);
    }
    return [...groups.values()].slice(0, SHOWN);
  });
  let total = $state(0);
  let loading = $state(true);
  let error = $state<unknown>(null);
  let loadRevision = 0;
  /** The job whose acknowledgement is in flight, so its button cannot be pressed twice. */
  let acking = $state<string | null>(null);
  let selected = $state<Job | null>(null);
  let drawerOpen = $state(false);
  let list = $state<HTMLUListElement | null>(null);

  const others = $derived(prefs.otherRunners);
  // The Jobs page lists this fleet's own jobs unless it is told otherwise, so the
  // link to the rest has to carry the scope the count above it was made in.
  const restHref = $derived(`/jobs?attention=true${others ? '&all=true' : ''}`);
  // The same goes for the line shown when nothing is owed: it says "wherever they
  // ran" only when the switch is on, so its link to the history has to as well.
  const failedHref = $derived(`/jobs?failed=true${others ? '&all=true' : ''}`);
  // Marking a failure as known is the fleet's, not one reader's, so it takes
  // the operator role the API asks for and nobody below it.
  const canAcknowledge = $derived(session.can('operator'));

  export async function reload(): Promise<void> {
    await load(others);
  }

  async function load(all: boolean, signal?: AbortSignal): Promise<void> {
    const revision = ++loadRevision;
    try {
      const page = await listJobs(
        {
          attention: true,
          managed: all ? undefined : true,
          limit: 50,
        },
        signal,
      );
      if (signal?.aborted || revision !== loadRevision) return;
      jobs = page.items ?? [];
      total = page.total ?? jobs.length;
      error = null;
    } catch (cause) {
      if (signal?.aborted || revision !== loadRevision) return;
      error = cause;
    } finally {
      if (!signal?.aborted && revision === loadRevision) loading = false;
    }
  }

  $effect(() => {
    const all = others;
    const controller = new AbortController();
    void load(all, controller.signal);
    return () => controller.abort();
  });

  // The stream says a job changed; whether that adds, settles or removes a
  // failure is the server's composite question, so the panel asks again --
  // at most once a second, because a busy fleet completes jobs in bursts and
  // every one of them is a frame.
  let pending: ReturnType<typeof setTimeout> | null = null;
  function schedule(): void {
    if (pending !== null) return;
    pending = setTimeout(() => {
      pending = null;
      void load(others);
    }, 1000);
  }

  $effect(() =>
    events.subscribe('job.updated', (job) => {
      if (selected && job.id === selected.id) selected = job;
      schedule();
    }),
  );
  $effect(() => () => {
    if (pending !== null) clearTimeout(pending);
  });

  // PR closures and check results can change on GitHub without a job event.
  $effect(() => {
    const timer = setInterval(() => void load(others), 30000);
    return () => clearInterval(timer);
  });

  // One reconciling fetch after a gap in the stream, as the panels around it
  // do: the replay buffer is finite.
  let previous: string | null = null;
  $effect(() => {
    const status = fleet.connection;
    if (previous !== null && previous !== 'live' && status === 'live') void load(others);
    previous = status;
  });

  /**
   * Mark one failure as known. The row leaves at once, because the answer is
   * certain, and comes back with the list as it really is if the request is
   * refused: a triage list that lagged a second behind the button would be
   * pressed twice.
   */
  async function acknowledge(job: Job): Promise<void> {
    if (!job.id || acking !== null) return;
    const before = jobs;
    const beforeTotal = total;
    // The press is on the row that is about to leave, and focus leaves with it.
    const held = list?.contains(document.activeElement) ?? false;
    const at = jobs.findIndex((row) => row.id === job.id);
    acking = job.id;
    ++loadRevision;
    jobs = jobs.filter((row) => row.id !== job.id);
    total = Math.max(0, beforeTotal - 1);
    if (held) void settleFocus(at);
    try {
      await acknowledgeJob(job.id);
      toasts.success(
        'Marked as known',
        'Off the attention list for everybody. The failure stays in the failed view; a re-run that passes is what settles it.',
        { label: 'Undo', run: () => void reopen(job) },
      );
    } catch (cause) {
      jobs = before;
      total = beforeTotal;
      toasts.fromError(cause, 'Could not mark the failure as known');
    } finally {
      acking = null;
    }
  }

  /**
   * Put focus on the failure that took the place of the one that left, or on the
   * page when none is left, so the keyboard carries on down the list instead of
   * starting again from the top of the document.
   */
  async function settleFocus(at: number): Promise<void> {
    await tick();
    const rows = list ? Array.from(list.querySelectorAll<HTMLElement>('.what')) : [];
    const next = rows[Math.min(at, rows.length - 1)] ?? document.getElementById('page-heading');
    next?.focus();
  }

  async function reopen(job: Job): Promise<void> {
    if (!job.id) return;
    try {
      await reopenJobAttention(job.id);
      await load(others);
    } catch (cause) {
      toasts.fromError(cause, 'Could not put the failure back');
    }
  }

  function open(job: Job): void {
    selected = job;
    drawerOpen = true;
  }
</script>

{#if !error && !loading && jobs.length === 0}
  <!-- Nothing is owed, so nothing needs a card: a line, like the problems summary. -->
  <section id="failures" class={['clear', className]} aria-label="Recent failures">
    <CircleCheck size={16} aria-hidden="true" />
    <p>
      No failure is waiting {session.visitor ? 'to be looked at' : 'on you'}.
      <a href={failedHref}>Failed view</a>
      keeps the history.
    </p>
  </section>
{:else}
  <div class="failure-attention">
    <OverviewDisclosure
      id="failures"
      title={loading
        ? 'Checking failures'
        : error
          ? 'Recent failures unavailable'
          : `Recent failures (${formatNumber(total)})`}
    >
      {#snippet actions()}<a class="review-failures" href={restHref}>View all</a>{/snippet}
      <section aria-label="Recent failures" class={className}>
        {#if error}
          <div class="pad">
            <ErrorState
              {error}
              compact
              title="The recent failures could not be loaded"
              onretry={() => void load(others)}
            />
          </div>
        {:else if loading}
          <p class="sr-only">Loading recent failures.</p>
          <ul class="rows" aria-hidden="true">
            {#each [0, 1, 2] as row (row)}
              <li class="row">
                <div class="what"><Skeleton width="60%" height="var(--z-text-base)" /></div>
                <div class="elapsed"><Skeleton width="3rem" height="var(--z-text-xs)" /></div>
              </li>
            {/each}
          </ul>
        {:else}
          <ul class="rows" bind:this={list}>
            {#each runs as group (group[0]!.id)}
              {@const job = group[0]!}
              <li class="row">
                <RunReview job={group.find(eliCanRepairRun) ?? job}>
                  {#snippet children(pull)}
                    <div class="info">
                      <strong
                        >{[job.repo || 'Unknown repository', pull ? `PR #${pull}` : job.head_branch]
                          .filter(Boolean)
                          .join(' · ')}</strong
                      >
                      <div>
                        {job.workflow || 'Workflow'}{job.run_number ? ` #${job.run_number}` : ''} · {group.length}{total >
                        jobs.length
                          ? '+'
                          : ''} failed {group.length === 1 ? 'job' : 'jobs'}
                      </div>
                      {#if job.run_event === 'push'}{job.head_branch
                          ? `Push to ${job.head_branch} · `
                          : 'Push · '}{/if}
                      <RelativeTime value={job.completed_at ?? job.queued_at} />
                    </div>
                    {#if group.length === 1}
                      {@render inspect(job, 'View details')}
                    {:else}
                      <details>
                        <summary>View details</summary>
                        {#each group as item (item.id)}
                          <div class="member">
                            {@render inspect(item, readableJobText(item.job_name) || 'Inspect job')}
                          </div>
                        {/each}
                      </details>
                    {/if}
                  {/snippet}
                </RunReview>
              </li>
            {/each}
          </ul>
        {/if}
      </section>
    </OverviewDisclosure>
  </div>
{/if}

{#snippet inspect(job: Job, label: string)}
  <button
    class="what"
    type="button"
    aria-label="Inspect {readableJobText(job.job_name) || 'this failure'}"
    onclick={() => open(job)}>{label}</button
  >
  {#if canAcknowledge}
    <IconButton
      icon={Check}
      label="Mark this failure as known"
      help="Takes it off the attention list for everybody, without changing the failure."
      size="sm"
      disabled={acking === job.id}
      onclick={() => void acknowledge(job)}
    />
  {/if}
{/snippet}

<JobDrawer bind:open={drawerOpen} bind:job={selected} onclose={() => (selected = null)} />

<style>
  .failure-attention :global(details#failures) {
    border-left: var(--z-border-width-rail) solid var(--z-danger);
  }
  .failure-attention :global(.context) {
    width: auto;
  }
  .failure-attention :global(#failures > summary) {
    padding-block: 0;
    gap: var(--z-space-2);
  }
  .review-failures {
    margin-left: auto;
    display: inline-flex;
    align-items: center;
    min-height: var(--z-control-touch);
    color: var(--z-accent);
    font-size: var(--z-text-sm);
  }

  .pad {
    padding: var(--z-space-4) var(--z-space-5);
  }
  /* Nothing owed is one row of a card, in the grammar the panels around it share. */
  .clear {
    display: flex;
    align-items: center;
    gap: var(--z-space-2);
    padding: var(--z-space-3) var(--z-space-5);
    border: var(--z-border-width) solid var(--z-border);
    border-radius: var(--z-radius-xl);
    background: var(--z-surface);
    font-size: var(--z-text-sm);
    color: var(--z-text-muted);
  }
  .clear p {
    margin: 0;
  }
  .clear a {
    color: var(--z-accent);
  }
  .rows {
    margin: 0;
    padding: 0;
    list-style: none;
  }
  .row {
    padding: var(--z-space-4);

    overflow-wrap: anywhere;
  }
  .row + .row {
    border-top: var(--z-border-width) solid var(--z-border);
  }
  .info {
    flex: 1 1 100%;
    color: var(--z-text-muted);
    line-height: 1.65;
  }
  strong {
    color: var(--z-text);
  }
  .member {
    display: flex;
    align-items: center;
    gap: var(--z-space-2);
  }
  .what,
  summary {
    color: var(--z-accent);
    cursor: pointer;
    min-height: var(--z-control-touch);
    line-height: var(--z-control-touch);
  }
  .what {
    background: none;
    border: 0;
    padding: 0;
    font: inherit;
    text-align: left;
  }
  .row details {
    min-width: 0;
    flex: 1;
  }
</style>
