<!--
  One line on the Overview: how many things need a person, and the way in.

  This used to be the full list, and on a fleet with two settled configuration
  warnings it pushed the pools, the scaling feed and the running jobs below the
  fold -- so the page that exists to show what the fleet is doing spent its best
  space on decisions somebody had already made. The trade this makes is that the
  count and the worst severity stay on the page, in the position the list had,
  and the detail is one click away in the drawer.

  When nothing is wrong it is still one quiet line and never a green banner:
  an operator who glances at this fifty times a day should be told "nothing" in
  the smallest way that can still be read from across the room.
-->
<script lang="ts">
  import { pluralise } from '$lib/format';
  import { countErrors, needsSomeone } from '$lib/problems/attention';
  import { severityStatus } from '$lib/status';
  import { notifications, SEVERITY_NOUN } from '$lib/state/notifications.svelte';
  import { session } from '$lib/state/session.svelte';
  import Skeleton from '$lib/components/Skeleton.svelte';
  import StatusDot from '$lib/components/StatusDot.svelte';

  interface Props {
    loading?: boolean;
    /**
     * True while the first-run checklist above is on screen. The all-clear line
     * is then suppressed: two things competing to explain the same emptiness is
     * worse than one, and only one of them is right.
     */
    setupPending?: boolean;
    class?: string;
  }

  let { loading = false, setupPending = false, class: className = '' }: Props = $props();

  const needed = $derived(notifications.active.filter(needsSomeone));
  const notes = $derived(notifications.active.length - needed.length);
  const dismissed = $derived(notifications.dismissed);
  const worst = $derived(needed.length > 0 ? notifications.worst : null);
  const status = $derived(severityStatus(worst ?? 'info'));

  /** "1 error and 2 warnings", worst first. */
  const counts = $derived(
    notifications.groups
      .filter(needsSomeone)
      .map((g) => pluralise(g.items.length, SEVERITY_NOUN[g.severity])),
  );

  /** What the drawer holds that is not asking for anybody. */
  const aside = $derived(
    [
      notes > 0 ? `${pluralise(notes, 'note')} to read` : '',
      dismissed.length > 0 ? `${pluralise(dismissed.length, 'problem')} dismissed` : '',
    ]
      .filter(Boolean)
      .join(', '),
  );

  /**
   * Say nothing at all while the first-run checklist is on screen with nothing
   * else wrong. "Nothing needs your attention" is true of a working fleet and
   * false of a controller that cannot register a runner: the problems endpoint
   * is deliberately quiet on an unconfigured instance -- one with no
   * installation is not misconfigured, it is unfinished -- so the line stands
   * down and lets the checklist be the message.
   */
  const silent = $derived(!loading && needed.length === 0 && setupPending);

  function open(): void {
    notifications.open = true;
  }
</script>

{#if !silent}
  <div class="summary {className}" data-severity={worst ?? 'none'}>
    {#if loading}
      <Skeleton width="14rem" height="var(--z-text-base)" />
    {:else if needed.length > 0}
      <StatusDot {status} size="sm" />
      <p class="line">
        {#each counts as count, i (count)}{i > 0 ? ' and ' : ''}<strong>{count}</strong>{/each}
        {#if session.visitor}{needed.length === 1 ? 'is' : 'are'} open{:else}{needed.length === 1
            ? 'needs'
            : 'need'} your attention{/if}{notes > 0 ? `, plus ${pluralise(notes, 'note')}` : ''}.
      </p>
      <button type="button" class="review" onclick={open}>Review</button>
    {:else}
      <p class="line quiet">
        No {countErrors(dismissed) > 0 ? 'new ' : ''}fleet problems {session.visitor
          ? 'are open'
          : 'need your attention'}.
        {#if aside}
          <button type="button" class="review" onclick={open}>{aside}</button>
        {/if}
      </p>
    {/if}
  </div>
{/if}

<style>
  .summary {
    display: flex;
    align-items: center;
    gap: var(--z-space-2);
    min-height: var(--z-space-6);
    padding: var(--z-space-2) var(--z-space-3);
    border: var(--z-border-width) solid var(--z-border);
    border-left-width: var(--z-border-width-rail);
    border-radius: var(--z-radius-xl);
    background: var(--z-surface);
  }
  /* Nothing wrong is not a card: it is a line of text where the card was. */
  .summary[data-severity='none'] {
    padding: 0;
    border: 0;
    background: none;
  }
  .summary[data-severity='error'] {
    border-left-color: var(--z-danger);
    background: var(--z-danger-subtle);
  }
  .summary[data-severity='warning'] {
    border-left-color: var(--z-pending);
  }
  .line {
    margin: 0;
    min-width: 0;
    font-size: var(--z-text-sm);
    line-height: var(--z-leading-sm);
    color: var(--z-text);
    overflow-wrap: anywhere;
  }
  .line strong {
    font-weight: var(--z-weight-semibold);
  }
  .quiet {
    color: var(--z-text-muted);
  }
  .review {
    margin-left: auto;
    padding: 0 var(--z-space-1);
    border: 0;
    background: none;
    color: var(--z-accent);
    font: inherit;
    font-size: var(--z-text-sm);
    font-weight: var(--z-weight-medium);
    cursor: pointer;
  }
  .quiet .review {
    margin-left: 0;
    color: var(--z-text-subtle);
  }
  .review:hover {
    text-decoration: underline;
  }
  @media (max-width: 768px) {
    .review {
      min-height: var(--z-control-touch);
    }
  }
</style>
