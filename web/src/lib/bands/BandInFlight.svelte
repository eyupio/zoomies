<!--
  The Workflows band's picture: the work in flight by repository, a square per
  job, running solid and waiting half-shade, the repository with the most
  first. The sentence says nine jobs are in flight; this says whose.

  It asks for the runs with work in hand itself, rather than reading the grid's
  page: the grid shows whatever view and filters the operator chose, and a
  picture of "running" runs alone would say fewer waiting than the sentence
  beside it. Every page of them, which is one request in all but a very large
  fleet, repeated when the fleet's own queued or running count moves and after
  a reconnect, so the rows follow the figures. A failed fetch draws nothing, as
  every picture on a stage does.
-->
<script lang="ts">
  import Tooltip from '$lib/components/Tooltip.svelte';
  import { listWorkflowRuns } from '$lib/api/client';
  import type { WorkflowRun } from '$lib/api/types';
  import { fleet } from '$lib/state/fleet.svelte';
  import { href } from '$lib/router';
  import Skeleton from '$lib/components/Skeleton.svelte';
  import { distinctRuns, inFlight, MAX_FLIGHT_SQUARES, readAllPages, RUNS_PAGE } from './in-flight';

  /** The page's switch for everybody's jobs, which the sentence follows too. */
  let { all = false }: { all?: boolean } = $props();

  let runs = $state.raw<WorkflowRun[]>([]);
  let failed = $state(false);
  let loading = $state(true);
  let pending: AbortController | null = null;

  export async function reload(): Promise<void> {
    pending?.abort();
    const controller = new AbortController();
    pending = controller;
    try {
      const pages = await readAllPages((offset) =>
        listWorkflowRuns(
          {
            state: ['waiting', 'queued', 'in_progress'],
            managed: all ? undefined : true,
            cancelling: false,
            limit: RUNS_PAGE,
            offset,
          },
          controller.signal,
        ),
      );
      if (controller.signal.aborted || pending !== controller) return;
      runs = distinctRuns(pages);
      failed = false;
    } catch {
      if (controller.signal.aborted || pending !== controller) return;
      failed = true;
    } finally {
      if (!controller.signal.aborted && pending === controller) loading = false;
    }
  }

  // The fleet's own counts are the sentence; when they move, the rows under
  // them are asked again, a moment later so a burst of frames is one request.
  const key = $derived(
    `${fleet.stats?.fleet?.running_jobs ?? fleet.stats?.running_jobs ?? 0}:${fleet.stats?.fleet?.queued_jobs ?? fleet.stats?.queued_jobs ?? 0}:${fleet.connection === 'live'}:${all}`,
  );
  $effect(() => {
    void key;
    const timer = setTimeout(() => void reload(), 400);
    return () => {
      clearTimeout(timer);
      pending?.abort();
    };
  });

  const data = $derived(inFlight(runs, all));
</script>

<!-- While the first answer is on its way the picture holds its room with the
     shape it will have, so the page under the band does not move when it
     arrives; a hover that was over a row stays over it. -->
{#snippet legend()}
  <span class="legend" aria-hidden="true">
    <span><i class="sq" data-kind="running"></i>Running</span>
    <span><i class="sq" data-kind="waiting"></i>Waiting</span>
  </span>
{/snippet}

<!-- The same head, rows and legend as the loaded picture, so it is the same height
     for the usual few repositories and nothing under the band moves when the
     answer lands. -->
{#if loading && !failed}
  <div class="pic" aria-hidden="true">
    <div class="head">
      <span class="title">In flight, by repository</span>
      <span class="summary">&nbsp;</span>
    </div>
    <ul class="rows">
      {#each [0, 1, 2] as i (i)}
        <li class="row">
          <Skeleton width="5rem" height="var(--z-space-4)" />
          <Skeleton width="100%" height="var(--z-space-4)" />
          <span class="note">&nbsp;</span>
        </li>
      {/each}
    </ul>
    <div class="foot">{@render legend()}</div>
  </div>
{:else if !failed && data.rows.length > 0}
  <div class="pic" data-testid="band-in-flight">
    <div class="head">
      <span class="title">In flight, by repository</span>
      <span class="summary">{data.summary}</span>
    </div>
    <ul class="rows">
      {#each data.rows as row (row.repo)}
        <li class="row">
          <Tooltip bare whenTruncated text={row.repo}>
            <a
              class="name"
              href={href(`/jobs?repo=${encodeURIComponent(row.repo)}`)}
              aria-label={`${row.repo}: ${row.note}`}>{row.repo}</a
            >
          </Tooltip>
          <span class="squares" aria-hidden="true">
            {#each row.squares.slice(0, MAX_FLIGHT_SQUARES) as kind, i (i)}
              <i class="sq" data-kind={kind}></i>
            {/each}
            {#if row.squares.length > MAX_FLIGHT_SQUARES}<span class="extra"
                >+{row.squares.length - MAX_FLIGHT_SQUARES}</span
              >{/if}
          </span>
          <span class="note" aria-hidden="true">{row.note}</span>
        </li>
      {/each}
    </ul>
    <div class="foot">
      {@render legend()}
      {#if data.more > 0}<span class="more"
          >and {data.more} more {data.more === 1 ? 'repository' : 'repositories'}</span
        >{/if}
    </div>
  </div>
{/if}

<style>
  .pic {
    display: flex;
    flex-direction: column;
    gap: var(--z-space-2);
    min-width: 0;
    width: 100%;
    color: var(--z-panel-text-muted);
  }
  .head,
  .foot {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
    gap: var(--z-space-3);
    flex-wrap: wrap;
  }
  .title {
    font-size: var(--z-text-xs);
    font-weight: var(--z-weight-medium);
  }
  .summary,
  .more {
    font-size: var(--z-text-xs);
    color: var(--z-panel-text-subtle);
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .rows {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto;
    gap: var(--z-space-2) var(--z-space-3);
    align-items: center;
    margin: 0;
    padding: 0;
    list-style: none;
  }
  .row {
    display: contents;
  }
  .name {
    max-width: 12rem;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: var(--z-text-xs);
    font-weight: var(--z-weight-medium);
    color: var(--z-panel-text);
    text-decoration: none;
    border-radius: var(--z-radius-sm);
  }
  .name:hover {
    text-decoration: underline;
  }
  .name:focus-visible {
    outline: var(--z-focus-width) solid var(--z-brand-runner-blue);
    outline-offset: var(--z-focus-offset);
  }
  .squares {
    display: flex;
    align-items: center;
    gap: var(--z-nudge-3);
    min-width: 0;
    flex-wrap: wrap;
  }
  .extra {
    font-size: var(--z-text-2xs);
    color: var(--z-panel-text-subtle);
  }
  .note {
    font-size: var(--z-text-2xs);
    color: var(--z-panel-text-subtle);
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .sq {
    display: block;
    width: var(--z-space-4);
    height: var(--z-space-4);
    border-radius: var(--z-nudge-2);
  }
  .sq[data-kind='running'] {
    background: var(--z-brand-runner-blue);
  }
  .sq[data-kind='waiting'] {
    background: color-mix(in srgb, var(--z-brand-runner-blue) 52%, var(--z-panel-raised));
  }
  .legend {
    display: flex;
    flex-wrap: wrap;
    gap: var(--z-space-1) var(--z-space-3);
    font-size: var(--z-text-2xs);
    color: var(--z-panel-text-subtle);
    align-items: center;
  }
  .legend span {
    display: inline-flex;
    align-items: center;
    gap: var(--z-space-1);
  }
  .legend .sq {
    width: var(--z-space-2);
    height: var(--z-space-2);
  }
  /*
    A phone gives the picture the width of the band and no more, so a row cannot
    hold its name, its picture and its note on one line: the name and the note
    share the first line and the picture has the whole second one. Without this
    the name's column is squeezed to nothing and a row is a picture and a number
    with no one to say whose.
  */
  @media (max-width: 768px) {
    .rows {
      display: flex;
      flex-direction: column;
      align-items: stretch;
      gap: var(--z-space-2);
    }
    /* A size smaller, as the slot map's are, so the rows under the band are nearer. */
    .squares .sq {
      width: var(--z-space-3);
      height: var(--z-space-3);
    }
    .row {
      display: grid;
      grid-template-columns: minmax(0, 1fr) auto;
      align-items: center;
      gap: var(--z-space-1) var(--z-space-3);
    }
    .row .name {
      grid-column: 1;
      grid-row: 1;
      max-width: none;
    }
    .row .note {
      grid-column: 2;
      grid-row: 1;
    }
    .row .squares {
      grid-column: 1 / -1;
      grid-row: 2;
    }
  }
</style>
