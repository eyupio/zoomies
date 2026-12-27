<!--
  Busy against live, with the pool's floor and ceiling marked, so a pool pinned
  at its maximum is obvious without reading any numbers.
-->
<script lang="ts">
  import { formatNumber } from '../format';

  interface Props {
    busy: number;
    live: number;
    /** The pool's `min_runners`, drawn as a tick. */
    min?: number;
    /** The pool's `max_runners`. Also the scale, when it is set. */
    max?: number;
    label?: string;
    /**
     * Where the figures lead, for the caller that has somewhere for them to go:
     * a pool's "three of eight busy" is the way into those eight runners. The
     * bar stays plain, so the whole cell is not one large target that behaves
     * differently from the row around it.
     */
    href?: string;
    /** Show the "3 busy · 4 of 8 live" line under the bar. */
    showText?: boolean;
    /**
     * What the filled part means.
     *
     * `busy` is runners executing a job, and takes the status colour operators
     * have learnt for exactly that. `capacity` is slots occupied on a host,
     * which is a different fact -- a slot holds an idle runner just as much as
     * a working one -- so it takes a neutral fill. Spending the busy hue on
     * both put two different meanings in the same colour on one screen.
     */
    tone?: 'busy' | 'capacity';
    height?: number;
    class?: string;
  }

  let {
    busy,
    live,
    min,
    max,
    label = 'Utilisation',
    href,
    showText = true,
    tone = 'busy',
    height = 8,
    class: className = '',
  }: Props = $props();

  const scale = $derived(Math.max(max ?? 0, live, 1));
  const busyPct = $derived(Math.min(100, (busy / scale) * 100));
  const livePct = $derived(Math.min(100, (live / scale) * 100));
  const minPct = $derived(min === undefined ? null : Math.min(100, (min / scale) * 100));
  const maxPct = $derived(max === undefined ? null : Math.min(100, (max / scale) * 100));
  const atCeiling = $derived(max !== undefined && max > 0 && live >= max);

  const summary = $derived(
    `${label}: ${formatNumber(busy)} of ${formatNumber(live)}` +
      // A slot in use may hold an idle runner, so a host's bar does not say busy.
      (tone === 'capacity' ? '' : ' runners busy') +
      (max !== undefined
        ? `, ceiling ${formatNumber(max)}${atCeiling ? ', at the ceiling' : ''}`
        : '') +
      (min !== undefined ? `, floor ${formatNumber(min)}` : ''),
  );
</script>

<div class="bar-wrap {className}" class:capacity={tone === 'capacity'}>
  <div class="track" style="height: {height}px" role="img" aria-label={summary}>
    <span class="live" style="width: {livePct}%"></span>
    <span class="busy" style="width: {busyPct}%"></span>
    {#if minPct !== null}
      <span class="tick min" style="left: {minPct}%"></span>
    {/if}
    {#if maxPct !== null}
      <span class="tick max" class:reached={atCeiling} style="left: {maxPct}%"></span>
    {/if}
  </div>
  {#if showText}
    <p class="text tabular">
      {#if href}
        <a {href} onclick={(event) => event.stopPropagation()}>{@render figures()}</a>
      {:else}
        {@render figures()}
      {/if}
    </p>
  {/if}
</div>

{#snippet figures()}
  {#if max !== undefined}
    <span class="part"><strong>{formatNumber(busy)}</strong> busy ·</span>
    <span class="part" class:ceiling={atCeiling}
      >{formatNumber(live)} of {formatNumber(max)} live</span
    >
  {:else}
    <strong>{formatNumber(busy)}</strong> of {formatNumber(live)} busy
  {/if}
{/snippet}

<style>
  .bar-wrap {
    display: flex;
    flex-direction: column;
    gap: var(--z-space-1);
    min-width: 0;
  }
  .track {
    position: relative;
    width: 100%;
    border-radius: var(--z-radius-full);
    background: var(--z-surface-sunken);
    overflow: hidden;
  }
  .live,
  .busy {
    position: absolute;
    inset-block: 0;
    left: 0;
    border-radius: var(--z-radius-full);
  }
  .live {
    background: var(--z-idle-subtle);
    border: var(--z-border-width) solid var(--z-idle-border);
  }
  .busy {
    background: var(--z-busy);
  }
  .capacity .busy {
    background: var(--z-neutral);
  }
  .tick {
    position: absolute;
    inset-block: -2px;
    width: var(--z-nudge-2);
    background: var(--z-text-subtle);
    transform: translateX(-1px);
  }
  .tick.max {
    background: var(--z-border-strong);
  }
  .tick.max.reached {
    background: var(--z-pending);
    width: var(--z-nudge-3);
  }
  .text {
    margin: 0;
    font-size: var(--z-text-xs);
    color: var(--z-text-muted);
    font-variant-numeric: tabular-nums;
    /* In a narrow table cell a maximum of 120 was cut to 12: the line breaks between
       its two figures instead. */
    white-space: normal;
  }
  .part {
    white-space: nowrap;
  }
  .text strong {
    color: var(--z-text);
    font-weight: var(--z-weight-semibold);
  }
  /* The figures read as the line they are in until they are pointed at: the
     underline is the whole affordance, and it appears on hover and on focus. */
  .text a {
    color: inherit;
    text-decoration: none;
  }
  .text a:hover,
  .text a:focus-visible {
    color: var(--z-accent);
    text-decoration: underline;
  }
  .muted {
    color: var(--z-text-subtle);
  }
  .ceiling {
    color: var(--z-pending);
  }
  /* Windows high contrast replaces every background with the page's own, which
     leaves the busy part the colour of its track and the bar not there. The
     system's Highlight keeps the picture; the live part already keeps its border. */
  @media (forced-colors: active) {
    .track {
      border: var(--z-border-width) solid CanvasText;
    }
    .live {
      background: transparent;
    }
    .busy,
    .capacity .busy {
      background: Highlight;
    }
  }
</style>
