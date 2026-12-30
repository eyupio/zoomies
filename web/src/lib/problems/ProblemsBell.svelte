<!--
  The top bar's standing answer to "is anything wrong?".

  It is the one thing on screen that follows an operator from page to page, so
  it carries the counts and nothing else: the colour of the worst severity, a
  number for the errors and one for the warnings, because one number for both
  made two errors and seven warnings a red nine, and the whole list one click
  away. A fleet with nothing wrong, the common case, gets a quiet outline and no
  badge, because a bell that is always red is a bell nobody looks at.

  This is also the only place the count is announced, so moving between pages
  does not read the same sentence again.
-->
<script lang="ts">
  import Tooltip from '$lib/components/Tooltip.svelte';
  import { Bell } from '@lucide/svelte';
  import { notifications } from '$lib/state/notifications.svelte';
  import { countErrors, needsSomeone } from './attention';

  const groups = $derived(notifications.groups.filter(needsSomeone));
  // While an error is dismissed the bell keeps a number, in no colour: it has
  // been read and not mended, and a bare bell would say it was gone.
  const dismissedErrors = $derived(countErrors(notifications.dismissed));
  const severity = $derived(
    groups.length > 0 ? notifications.worst : dismissedErrors > 0 ? 'dismissed' : 'none',
  );
  const sentence = $derived(notifications.sentence);
</script>

<!-- The bell shows no name, so "Problems" is the heading; its name already carries the sentence. -->
<Tooltip bare title="Problems" text={sentence} placement="bottom">
  <button
    type="button"
    class="bell"
    data-severity={severity}
    aria-label="Problems. {sentence}"
    aria-haspopup="dialog"
    aria-expanded={notifications.open}
    onclick={() => (notifications.open = true)}
  >
    <Bell size={15} aria-hidden="true" />
    {#each groups as group (group.severity)}
      <span class="count" data-severity={group.severity} aria-hidden="true"
        >{group.items.length}</span
      >
    {:else}
      {#if dismissedErrors > 0}
        <span class="count" aria-hidden="true">{dismissedErrors}</span>
      {/if}
    {/each}
  </button>
</Tooltip>

<output class="sr-only" aria-live="polite">{sentence}</output>

<style>
  .bell {
    display: inline-flex;
    align-items: center;
    gap: var(--z-space-1);
    height: var(--z-space-6);
    padding: 0 var(--z-space-2);
    border: var(--z-border-width) solid transparent;
    border-radius: var(--z-radius-md);
    background: none;
    color: var(--z-text-muted);
    font-family: inherit;
    font-size: var(--z-text-xs);
    font-weight: var(--z-weight-medium);
    cursor: pointer;
  }
  .bell:hover {
    border-color: var(--z-border);
    background: var(--z-surface);
    color: var(--z-text);
  }
  .count {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-width: var(--z-space-4);
    padding: 0 var(--z-space-1);
    border-radius: var(--z-radius-sm);
    font-variant-numeric: tabular-nums;
  }
  /* Colour is never the only carrier: the number is the count, and the label
     spells out how many of each severity there are. */
  .bell[data-severity='error'] {
    color: var(--z-danger);
  }
  .count[data-severity='error'] {
    background: var(--z-danger-subtle);
  }
  .bell[data-severity='warning'] {
    color: var(--z-pending);
  }
  .count[data-severity='warning'] {
    color: var(--z-pending);
    background: var(--z-pending-subtle);
  }
  .bell[data-severity='dismissed'] .count {
    background: var(--z-surface-sunken);
  }
  @media (max-width: 768px) {
    .bell {
      justify-content: center;
      padding-inline: var(--z-space-1);
      min-width: var(--z-control-touch);
      height: var(--z-control-touch);
    }
  }
</style>
