<!--
  What needs a person, as rows: the worst three with the fix the controller
  suggests beside each, a way to the thing each is about, and a way to put each
  one down. Problems alike share a row, so one fault over many hosts cannot take
  all three and hide a different one.

  The card is shut by default and its header says what it holds (how many of
  each severity, and the worst problem by name), so the page says what is
  wrong before anything is opened and the pools stay on the first screen
  whatever the fleet is carrying; a reader who wants the fix opens it, and the
  choice is remembered like the other sections'. Everything past three is
  still the drawer's. With nothing wrong,
  or only notes to read, there is no card at all, only the quiet line the summary has always been, so
  a working fleet is never announced with a banner.

  Each row carries the drawer's own dismiss menu (snooze for a while, snooze
  every problem of this kind, or dismiss until resolved) so a decision made
  here means exactly what it means there, and is listed there as dismissed. A
  public view's visitor has no menu: they answer for nothing here.
-->
<script lang="ts">
  import { tick } from 'svelte';
  import { TriangleAlert, X } from '@lucide/svelte';
  import type { Problem } from '$lib/api/types';
  import { formatNumber } from '$lib/format';
  import { giveFocusBack } from '$lib/keys';
  import { severityStatus } from '$lib/status';
  import { notifications } from '$lib/state/notifications.svelte';
  import { session } from '$lib/state/session.svelte';
  import { needsSomeone } from '$lib/problems/attention';
  import { foldLike, rowKeys } from '$lib/problems/identity';
  import { dismissMenuItems } from '$lib/problems/dismiss-menu';
  import { problemTarget } from '$lib/problems/targets';
  import Badge from '$lib/components/Badge.svelte';
  import Button from '$lib/components/Button.svelte';
  import DropdownMenu from '$lib/components/DropdownMenu.svelte';
  import RemedyText from '$lib/components/RemedyText.svelte';
  import BulkDismiss from '$lib/problems/BulkDismiss.svelte';
  import OverviewDisclosure from './OverviewDisclosure.svelte';
  import ProblemsSummary from './ProblemsSummary.svelte';
  import { attentionSummary } from './attention';
  import { ATTENTION_SHOWN } from './panels';

  interface Props {
    loading?: boolean;
    /** The first-run checklist is on screen: the summary stands down with it. */
    setupPending?: boolean;
    class?: string;
  }
  let { loading = false, setupPending = false, class: className = '' }: Props = $props();

  // The groups are already worst first, so flattening them is the order the
  // drawer shows and the one the cap cuts.
  const ordered = $derived(notifications.groups.flatMap((group) => group.items));
  const shown = $derived(foldLike(ordered).slice(0, ATTENTION_SHOWN));
  const keys = $derived(rowKeys(shown.flatMap((fold) => fold.slice(0, 1))));
  const worst = $derived(notifications.worst ?? 'info');
  const summary = $derived(attentionSummary(notifications.groups));

  let card = $state<HTMLElement>();
  /**
   * The button pressed goes with its row, so the keyboard moves on to the row that took its
   * place, or to the page's heading once the card has gone.
   */
  async function andMoveOn(act: () => void, at: number): Promise<void> {
    const node = card;
    act();
    await tick();
    const left = [...(card?.querySelectorAll<HTMLElement>('.actions button') ?? [])];
    if (node) giveFocusBack(left[at] ?? left.at(-1) ?? null, node);
  }
  const handlers = (at: number) => ({
    ondismiss: (p: Problem) => void andMoveOn(() => notifications.dismiss(p), at),
    onsnooze: (p: Problem, ms: number) => void andMoveOn(() => notifications.snooze(p, ms), at),
    onsnoozetype: (p: Problem, ms: number) =>
      void andMoveOn(() => notifications.snoozeType(p, ms), at),
  });

  function open(): void {
    notifications.open = true;
  }
</script>

{#if loading || !ordered.some(needsSomeone)}
  <ProblemsSummary {loading} {setupPending} class={className} />
{:else}
  <!-- A phone draws no band and keeps the pools on its first screen, so it
       keeps the one-line summary; the card is for the screens with room. -->
  <div class="phone"><ProblemsSummary {loading} {setupPending} class={className} /></div>
  <div class="attention wide {className}" data-severity={worst} bind:this={card}>
    <OverviewDisclosure id="attention" title="Needs attention" icon={TriangleAlert} {summary}>
      {#snippet actions()}
        <!-- Everything on the card can be put away from its header, shut or
             open, with the drawer's own menu. A click on a control in the
             header is not a click on the header, so none of them toggles it. -->
        <span
          class="bulk"
          role="presentation"
          onclick={(event) => {
            event.preventDefault();
            event.stopPropagation();
          }}
        >
          {#if !session.visitor}<BulkDismiss
              ongone={() => card && giveFocusBack(null, card)}
            />{/if}
        </span>
        <!-- No count here: the summary beside it has the whole one, and a second
             made of what is not drawn reads as a count of something else. -->
        <button
          type="button"
          class="more"
          onclick={(event) => {
            event.preventDefault();
            event.stopPropagation();
            open();
          }}
        >
          Open the drawer
        </button>
      {/snippet}
      <section class="card" aria-label="Needs attention">
        <ul class="rows">
          {#each shown as fold, i (keys[i])}
            {@const problem = fold[0]!}
            {@const target = problemTarget(problem)}
            <li class="row">
              <Badge status={severityStatus(problem.severity)} size="sm" />
              <div class="words">
                <p class="title">{problem.title}</p>
                {#if fold.length > 1}
                  <p class="fix">and {formatNumber(fold.length - 1)} more like this</p>
                {/if}
                {#if problem.fix}<p class="fix"><RemedyText text={problem.fix} /></p>{/if}
              </div>
              <span class="actions">
                {#if target}
                  <Button
                    variant="secondary"
                    size="sm"
                    href={target.href}
                    ariaLabel="{target.label}: {problem.title}">Open</Button
                  >
                {/if}
                {#if !session.visitor}
                  <DropdownMenu
                    label="Dismiss or snooze: {problem.title}"
                    triggerIcon={X}
                    items={dismissMenuItems(problem, handlers(i))}
                    size="sm"
                  />
                {/if}
              </span>
            </li>
          {/each}
        </ul>
      </section>
    </OverviewDisclosure>
  </div>
{/if}

<style>
  /* The worst severity on the card's edge, as the summary line drew it. */
  .attention :global(details) {
    border-left-width: var(--z-border-width-rail);
  }
  .attention[data-severity='error'] :global(details) {
    border-left-color: var(--z-danger);
  }
  .attention[data-severity='warning'] :global(details) {
    border-left-color: var(--z-pending);
  }
  /* The rows run edge to edge under the header, as they did in the panel. */
  .attention :global(.overview-disclosure > .content) {
    padding: 0;
  }
  .actions {
    display: inline-flex;
    align-items: center;
    gap: var(--z-space-1);
  }
  .more {
    padding: 0 var(--z-space-1);
    border: 0;
    background: none;
    color: var(--z-accent);
    font: inherit;
    font-size: var(--z-text-sm);
    font-weight: var(--z-weight-medium);
    cursor: pointer;
  }
  .more:hover {
    text-decoration: underline;
  }
  .rows {
    margin: 0;
    padding: 0;
    list-style: none;
  }
  .row {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto;
    align-items: start;
    gap: var(--z-space-3);
    /* Three rows and the band still leave the pools on the first screen of a
       1440x900 laptop, which is the rule the summary line was cut down for. */
    padding: var(--z-space-2) var(--z-space-5);
    border-bottom: var(--z-border-width) solid var(--z-border);
  }
  .row:last-child {
    border-bottom: 0;
  }
  .words {
    min-width: 0;
  }
  .title {
    margin: 0;
    font-size: var(--z-text-sm);
    line-height: var(--z-leading-sm);
    font-weight: var(--z-weight-semibold);
    color: var(--z-text);
    overflow-wrap: anywhere;
  }
  .fix {
    margin: var(--z-space-1) 0 0;
    font-size: var(--z-text-sm);
    line-height: var(--z-leading-sm);
    color: var(--z-text-muted);
    overflow-wrap: anywhere;
  }
  .phone {
    display: none;
  }
  @media (max-width: 768px) {
    .phone {
      display: block;
    }
    .wide {
      display: none;
    }
  }
  @media (max-width: 480px) {
    /* A phone has no room for the button beside the words: it goes under them. */
    .row {
      grid-template-columns: auto minmax(0, 1fr);
    }
    .row > .actions {
      grid-column: 2;
      justify-self: start;
    }
  }
</style>
