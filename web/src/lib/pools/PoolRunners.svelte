<!--
  The pool's live runners, compact enough to sit beside everything else on the
  detail page. It reads straight from the fleet cache, so it follows the SSE
  stream without a request of its own.
-->
<script lang="ts">
  import { readableJobText } from '$lib/jobs/name';
  import { Cpu } from '@lucide/svelte';
  import type { Runner } from '$lib/api/types';
  import EmptyState from '$lib/components/EmptyState.svelte';
  import RelativeTime from '$lib/components/RelativeTime.svelte';
  import Skeleton from '$lib/components/Skeleton.svelte';
  import Tooltip from '$lib/components/Tooltip.svelte';
  import { pluralise } from '$lib/format';
  import RunnerName from '$lib/runners/RunnerName.svelte';
  import RunnerStatus from '$lib/runners/RunnerStatus.svelte';

  interface Props {
    runners: readonly Runner[];
    /** Jobs waiting on the pool, which make an empty list anything but normal. */
    queued?: number;
    loading?: boolean;
    /** How many to list before linking to the full grid. */
    max?: number;
    /** Where "see all" goes. */
    allHref?: string;
    class?: string;
  }

  let {
    runners,
    queued = 0,
    loading = false,
    max = 12,
    allHref,
    class: className = '',
  }: Props = $props();

  const shown = $derived(runners.slice(0, max));
  const hidden = $derived(Math.max(0, runners.length - shown.length));
</script>

<div class={className}>
  {#if loading && runners.length === 0}
    <ul class="list">
      {#each Array.from({ length: 3 }, (_, i) => i) as line (line)}
        <li class="row"><Skeleton width="60%" height="1rem" /></li>
      {/each}
    </ul>
  {:else if runners.length === 0}
    <EmptyState
      compact
      icon={Cpu}
      title="No runners right now"
      description={queued > 0
        ? `${pluralise(queued, 'job')} ${queued === 1 ? 'is' : 'are'} waiting for one.`
        : 'That is normal when nothing is queued, runners are created on demand.'}
    />
  {:else}
    <ul class="list">
      {#each shown as runner (runner.id)}
        <li class="row">
          <a class="name" href="/runners/{runner.id}" aria-label={runner.name ?? runner.id}>
            <Tooltip bare whenTruncated text={runner.name ?? runner.id ?? ''}>
              <span class="mono"><RunnerName name={runner.name ?? runner.id ?? ''} /></span>
            </Tooltip>
          </a>
          <span class="state"><RunnerStatus {runner} /></span>
          <span class="job">
            {#if runner.current_job}
              {runner.current_job.repo ?? ''}
              <span class="sep">·</span>
              {readableJobText(runner.current_job.job_name) ||
                runner.current_job.workflow ||
                'a job'}
            {:else if runner.host_name}
              on {runner.host_name}
            {/if}
          </span>
          <span class="when">
            <RelativeTime value={runner.started_at ?? runner.created_at} plain />
          </span>
        </li>
      {/each}
    </ul>
    {#if hidden > 0 && allHref}
      <p class="more"><a href={allHref}>See all {runners.length} runners in this pool</a></p>
    {/if}
  {/if}
</div>

<style>
  .list {
    display: flex;
    flex-direction: column;
    margin: 0;
    padding: 0;
    list-style: none;
  }
  .row {
    display: grid;
    /* The first is wide enough for the end of a name, which tells it from the rest. */
    grid-template-columns: minmax(14rem, 1.2fr) minmax(0, 14rem) minmax(0, 1.4fr) auto;
    align-items: center;
    gap: var(--z-space-3);
    padding: var(--z-space-2) 0;
    border-bottom: var(--z-border-width) solid var(--z-border);
    font-size: var(--z-text-sm);
  }
  .row:last-child {
    border-bottom: 0;
  }
  .name {
    display: inline-flex;
    align-items: center;
    gap: var(--z-space-2);
    min-width: 0;
    color: var(--z-accent);
    text-decoration: none;
  }
  .name:hover {
    text-decoration: underline;
  }
  .name .mono {
    font-family: var(--z-font-mono);
    font-size: var(--z-text-xs);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .state {
    font-size: var(--z-text-xs);
    color: var(--z-text-muted);
  }
  .job {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    color: var(--z-text-muted);
  }
  .sep {
    color: var(--z-text-subtle);
  }
  .when {
    font-size: var(--z-text-xs);
    color: var(--z-text-subtle);
    white-space: nowrap;
  }
  .more {
    margin: var(--z-space-3) 0 0;
    font-size: var(--z-text-xs);
  }
  .more a {
    color: var(--z-accent);
  }
  @media (max-width: 768px) {
    .row {
      grid-template-columns: minmax(0, 1fr) auto;
      row-gap: var(--z-space-1);
    }
    .job {
      display: none;
    }
    .name {
      grid-column: 1 / -1;
    }
  }
</style>
