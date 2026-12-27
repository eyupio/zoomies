<!--
  An opened run as time: a bar for each job of its latest attempt, waiting then
  running, on one axis from the moment the first was queued. The words beside
  each bar say everything the bar does, so the drawing is hidden from a screen
  reader and nothing here rests on a colour.
-->
<script lang="ts">
  import { tick } from 'svelte';
  import type { Job } from '$lib/api/types';
  import Button from '$lib/components/Button.svelte';
  import { formatDuration, onClockTick } from '$lib/format';
  import { readableJobName } from '$lib/jobs/name';
  import type { RunBars } from './run-bars';

  interface Props {
    chart: RunBars;
    label: string;
    /** Opens a job in the drawer. */
    onopen: (job: Job) => void;
    /** The time now, at each tick of the page's clock, while a job is still going. */
    ontick: (now: number) => void;
  }

  let { chart, label, onopen, ontick }: Props = $props();

  /** As many as a glance takes in. A wide matrix has hundreds. */
  const FEW = 12;
  let all = $state(false);
  let list = $state<HTMLOListElement>();
  const shown = $derived(all ? chart.bars : chart.bars.slice(0, FEW));

  $effect(() => {
    if (chart.live) return onClockTick(ontick);
  });

  async function showAll(): Promise<void> {
    all = true;
    await tick();
    list?.querySelectorAll('button')[FEW]?.focus();
  }

  const share = (ms: number) => `${chart.span ? (ms / chart.span) * 100 : 0}%`;
</script>

<div class="bars">
  <ol aria-label={label} bind:this={list}>
    {#each shown as bar (bar.job.id)}
      <li>
        <button type="button" onclick={() => onopen(bar.job)}>
          {readableJobName(bar.job.job_name)}
        </button>
        <span class="track" aria-hidden="true">
          {#each bar.parts as part (part.from)}
            <i
              class={part.kind}
              style:left={share(part.from)}
              style:width={share(part.to - part.from)}
            ></i>
          {/each}
        </span>
        <span class="words">
          {#each bar.words as word, i (i)}{i ? ', ' : ''}{#if word.figure}<strong
                class:live={word.live}>{word.figure}</strong
              >{/if}{word.figure ? ` ${word.text}` : word.text}{/each}
        </span>
      </li>
    {/each}
  </ol>
  <div class="foot">
    {#if chart.span > 0}
      <div class="axis" aria-hidden="true">
        <span>0s</span><span>{formatDuration(chart.span / 2)}</span><span
          >{formatDuration(chart.span)}</span
        >
      </div>
      <div class="key" aria-hidden="true">
        <span><i class="wait"></i>Waiting for a runner</span>
        <span><i class="run"></i>Running</span>
        <span><i class="other"></i>Not waiting for a runner</span>
      </div>
    {/if}
    {#if shown.length < chart.bars.length}
      <!-- A button has no box of its own for the grid to place. -->
      <div>
        <Button size="sm" onclick={showAll}>Show all {chart.bars.length} jobs</Button>
      </div>
    {/if}
  </div>
</div>

<style>
  .bars {
    padding: 0 var(--z-space-3) var(--z-space-4);
  }
  /* One grid for every row, so the bars start and end together whatever the names are. */
  .bars,
  ol,
  li {
    display: grid;
    grid-template-columns: fit-content(16rem) minmax(8rem, 1fr) fit-content(22rem);
    column-gap: var(--z-space-4);
  }
  ol,
  li,
  .foot {
    grid-column: 1 / -1;
  }
  ol,
  li {
    grid-template-columns: subgrid;
  }
  ol {
    margin: 0;
    padding: 0;
    row-gap: var(--z-space-2);
    list-style: none;
  }
  li {
    align-items: center;
  }
  button {
    border: 0;
    padding: 0;
    background: none;
    color: var(--z-accent);
    font: inherit;
    font-weight: var(--z-weight-medium);
    text-align: left;
    overflow-wrap: anywhere;
    cursor: pointer;
  }
  button:hover {
    text-decoration: underline;
  }
  .track {
    position: relative;
    height: var(--z-space-3);
    border: var(--z-border-width) solid var(--z-border);
    border-radius: var(--z-radius-sm);
    background: var(--z-surface-sunken);
    overflow: hidden;
  }
  .track i {
    position: absolute;
    inset-block: 0;
    min-width: 2px;
  }
  .wait {
    background: var(--z-pending);
  }
  .run {
    background: var(--z-busy);
  }
  .other {
    background: repeating-linear-gradient(135deg, var(--z-text-subtle) 0 2px, transparent 2px 5px);
  }
  .words {
    color: var(--z-text-muted);
    font-size: var(--z-text-xs);
    font-variant-numeric: tabular-nums;
  }
  .words strong {
    color: var(--z-text);
    font-weight: var(--z-weight-medium);
    white-space: nowrap;
  }
  .words strong.live {
    color: var(--z-pending);
  }
  .foot {
    display: grid;
    grid-template-columns: subgrid;
    margin-top: var(--z-space-1);
    color: var(--z-text-muted);
    font-size: var(--z-text-xs);
  }
  .foot > :global(*) {
    grid-column: 2;
    justify-self: start;
  }
  .foot > .axis {
    display: flex;
    justify-self: stretch;
    justify-content: space-between;
    font-variant-numeric: tabular-nums;
  }
  .key {
    display: flex;
    flex-wrap: wrap;
    gap: var(--z-space-1) var(--z-space-4);
    margin-block: var(--z-space-2);
  }
  .key span {
    display: inline-flex;
    align-items: center;
    gap: var(--z-space-2);
  }
  .key i {
    width: var(--z-space-3);
    height: var(--z-space-3);
    border-radius: var(--z-radius-sm);
  }
  /* The name and its figures share a line, and the bar has the next to itself: beside
     them a tablet leaves it an eighth of the panel. */
  @media (max-width: 1180px) {
    .bars {
      grid-template-columns: minmax(0, 1fr) fit-content(65%);
    }
    .track {
      grid-row: 2;
      grid-column: 1 / -1;
    }
    .words {
      text-align: right;
    }
    .foot > :global(*) {
      grid-column: 1 / -1;
    }
  }
  @media (max-width: 768px) {
    .bars {
      padding-inline: 0;
    }
  }
</style>
