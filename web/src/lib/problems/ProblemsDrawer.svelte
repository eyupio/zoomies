<!--
  Everything that needs a person, in one place that is not the middle of a
  page.

  The Overview used to carry this list at full height, above the panels an
  operator actually watches. Two settled warnings were enough to push the pools
  and the running jobs off the first screen, which is the wrong trade: a
  configuration choice made deliberately last month should not cost the fleet
  its visibility every day. So the list moved here, one click from the top bar
  and one click from the Overview's summary line, and what is on the page is a
  sentence saying how many there are.

  Nothing is hidden by moving it: the drawer holds the same four sentences per
  problem, worst first, and what an operator has put away is still listed at the
  bottom, with the date the decision was made. A run of problems alike is the
  first of them and a way to open the rest, so it cannot bury a different one.
-->
<script lang="ts">
  import { tick } from 'svelte';
  import { formatNumber, pluralise } from '$lib/format';
  import { severityStatus } from '$lib/status';
  import { foldLike, problemKey, problemTypeKey, rowKeys } from './identity';
  import type { Problem } from '$lib/api/types';
  import { notifications, SEVERITY_NOUN } from '$lib/state/notifications.svelte';
  import { session } from '$lib/state/session.svelte';
  import Button from '$lib/components/Button.svelte';
  import { Undo2 } from '@lucide/svelte';
  import Drawer from '$lib/components/Drawer.svelte';
  import IconButton from '$lib/components/IconButton.svelte';
  import RelativeTime from '$lib/components/RelativeTime.svelte';
  import StatusDot from '$lib/components/StatusDot.svelte';
  import AutoApplied from './AutoApplied.svelte';
  import BulkDismiss from './BulkDismiss.svelte';
  import ProblemItem from './ProblemItem.svelte';

  const active = $derived(notifications.active);
  const dismissed = $derived(notifications.dismissed);
  const standing = $derived(notifications.standing);
  const groups = $derived(notifications.groups);
  const dismissedGroups = $derived(notifications.group(dismissed));

  // A public view's visitor answers for nothing here, so only reads. What this browser
  // put away before that was so can still be brought back.
  const canPutAway = $derived(!session.visitor);
  const description = $derived(
    active.length === 0
      ? undefined
      : `Worst first, with the fix the controller suggests.${canPutAway ? ' What you dismiss is hidden only for you.' : ''}`,
  );

  let lists = $state<HTMLElement>();
  /** Each list in the order it is drawn; the first puts a kind together. */
  const drawn = {
    active: () => groups.flatMap((group) => foldLike(group.items).flat()),
    dismissed: () => dismissedGroups.flatMap((group) => group.items),
  };
  /**
   * Put one away, or bring one back, then move on to the one that took its place: the
   * button pressed goes with its problem, and the drawer's trap would start again at the
   * top. The last in the list has only the one before it, and with the list gone the other
   * list has the way on.
   */
  async function andMoveOn(act: () => void, problem: Problem, kind: 'active' | 'dismissed') {
    const buttons = (within = '') => [
      ...(lists?.querySelectorAll<HTMLElement>(`${within} .action button`) ?? []),
    ];
    // Putting a whole kind away takes others with it, and one can take a fold apart, which
    // draws and orders its rows anew. So it is the problems that are looked for, not places.
    const order = drawn[kind]();
    const after = order.slice(order.indexOf(problem) + 1).map(problemKey);
    act();
    await tick();
    // The menu hands focus back to its own button first, which by now has gone.
    requestAnimationFrame(() => {
      const now = drawn[kind]().map(problemKey);
      const left = buttons(`[data-list='${kind}']`);
      // One in a shut fold is on the page and cannot be seen or focused.
      const seen = (button: HTMLElement) => !button.closest('details:not([open])');
      const next = after.flatMap((key) => left[now.indexOf(key)] ?? []);
      const landing = next.find(seen) ?? left.filter(seen).at(-1) ?? buttons()[0];
      // A visitor's list has no buttons, so there it is the drawer itself.
      (landing ?? lists?.closest<HTMLElement>('[role="dialog"]'))?.focus();
    });
  }
  const putAway = (problem: Problem, act: () => void): void =>
    void andMoveOn(act, problem, 'active');
</script>

<Drawer
  open={notifications.open}
  onclose={() => (notifications.open = false)}
  title="Problems"
  {description}
  width="lg"
  flush
>
  <div class="lists" bind:this={lists}>
    {#if active.length > 0 && canPutAway}
      <div class="bulk">
        <BulkDismiss />
      </div>
    {/if}

    {#snippet listed(problem: Problem)}
      <ProblemItem
        {problem}
        onask={() => (notifications.open = false)}
        {...canPutAway
          ? {
              ondismiss: (p: Problem) => putAway(p, () => notifications.dismiss(p)),
              onsnooze: (p: Problem, ms: number) => putAway(p, () => notifications.snooze(p, ms)),
              onsnoozetype: (p: Problem, ms: number) =>
                putAway(p, () => notifications.snoozeType(p, ms)),
            }
          : {}}
      />
    {/snippet}

    {#each groups as group (group.severity)}
      {@const folds = foldLike(group.items)}
      {@const keys = rowKeys(folds.flatMap((fold) => fold.slice(0, 1)))}
      {@const status = severityStatus(group.severity)}
      <h3 class="group" data-severity={group.severity}>
        <StatusDot {status} size="sm" />
        {pluralise(group.items.length, SEVERITY_NOUN[group.severity])}
      </h3>
      <ul class="items" data-list="active">
        <!-- A fold goes by its kind, so it stays open when its first problem is put away. -->
        {#each folds as fold, i (fold.length > 1 ? problemTypeKey(fold[0]!) : keys[i])}
          {@const rows = rowKeys(fold)}
          {#key rows[0]}
            {@render listed(fold[0]!)}
          {/key}
          {#if fold.length > 1}
            <li>
              <details>
                <summary class="toggle">and {formatNumber(fold.length - 1)} more like this</summary>
                <ul class="items">
                  {#each fold.slice(1) as problem, j (rows[j + 1])}
                    {@render listed(problem)}
                  {/each}
                </ul>
              </details>
            </li>
          {/if}
        {/each}
      </ul>
    {/each}

    {#if active.length === 0}
      <!--
      An empty drawer is a result, not a blank: an operator who opened this
      deliberately is owed the same sentence the Overview gives them.
    -->
      <p class="clear">{notifications.sentence}</p>
    {/if}

    {#if dismissed.length > 0}
      <div class="dismissed">
        <button
          type="button"
          class="toggle"
          aria-expanded={notifications.showDismissed}
          onclick={() => (notifications.showDismissed = !notifications.showDismissed)}
        >
          {notifications.showDismissed ? 'Hide' : 'Show'}
          {pluralise(dismissed.length, 'dismissed problem')}
        </button>
        {#if notifications.showDismissed}
          <p class="note">
            A dismissal lasts until the problem has cleared for five minutes. If the same fault
            happens again after that it is listed again, even if no browser was open to see it
            clear. A snoozed one comes back on its own once its time is up.
          </p>
          {#each dismissedGroups as group (group.severity)}
            {@const keys = rowKeys(group.items)}
            <ul class="items" data-list="dismissed">
              {#each group.items as problem, i (keys[i])}
                <ProblemItem
                  {problem}
                  onask={() => (notifications.open = false)}
                  onrestore={(p) => void andMoveOn(() => notifications.restore(p), p, 'dismissed')}
                  dismissedAt={notifications.dismissedAt(problem)}
                  snoozedUntil={notifications.snoozedUntil(problem)}
                  snoozedByType={notifications.snoozedByType(problem)}
                />
              {/each}
            </ul>
          {/each}
          <div class="bulk">
            <Button size="sm" variant="ghost" onclick={() => notifications.restoreAll()}>
              Restore all
            </Button>
          </div>
        {/if}
      </div>
    {/if}

    <!--
    A snooze goes on deciding what the bell says after its problem has cleared, so it
    is listed for as long as it runs, not only while there is something behind it.
  -->
    {#if standing.length > 0}
      <section class="standing" aria-labelledby="standing-snoozes">
        <h3 id="standing-snoozes" class="group">
          {pluralise(standing.length, 'snooze')} still running
        </h3>
        <p class="note">Nothing is hidden by these now. The next problem they cover will be.</p>
        <ul class="items">
          {#each standing as snooze (snooze.key)}
            <li>
              <span class="what">
                {#if snooze.kind}Every <code>{snooze.label}</code> problem{:else}{snooze.label}{/if}
                <RelativeTime value={snooze.until} prefix="ends " />
              </span>
              <IconButton
                icon={Undo2}
                label="End the snooze: {snooze.label}"
                size="sm"
                onclick={() => notifications.lift(snooze)}
              />
            </li>
          {/each}
        </ul>
      </section>
    {/if}

    {#if notifications.open}
      <AutoApplied />
    {/if}
  </div>
</Drawer>

<style>
  .lists {
    display: contents;
  }
  .bulk {
    display: flex;
    justify-content: flex-end;
    padding: var(--z-space-2) var(--z-space-4);
  }
  .group {
    display: flex;
    align-items: center;
    gap: var(--z-space-2);
    margin: 0;
    padding: var(--z-space-2) var(--z-space-4);
    border-top: var(--z-border-width) solid var(--z-border);
    border-bottom: var(--z-border-width) solid var(--z-border);
    background: var(--z-surface-sunken);
    font-size: var(--z-text-xs);
    font-weight: var(--z-weight-semibold);
    color: var(--z-text-muted);
  }
  .items {
    margin: 0;
    padding: 0;
    list-style: none;
  }
  .clear {
    margin: 0;
    padding: var(--z-space-4);
    font-size: var(--z-text-base);
    line-height: var(--z-leading-base);
    color: var(--z-text-muted);
  }
  .dismissed {
    border-top: var(--z-border-width) solid var(--z-border);
  }
  .toggle {
    display: block;
    width: 100%;
    padding: var(--z-space-3) var(--z-space-4);
    border: 0;
    background: none;
    color: var(--z-text-muted);
    font: inherit;
    font-size: var(--z-text-sm);
    text-align: left;
    cursor: pointer;
  }
  summary.toggle {
    display: list-item;
    list-style-position: inside;
    border-bottom: var(--z-border-width) solid var(--z-border);
  }
  .toggle:hover {
    color: var(--z-text);
  }
  .standing .note {
    padding-top: var(--z-space-3);
  }
  .standing li {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--z-space-3);
    padding: var(--z-space-2) var(--z-space-4);
    border-top: var(--z-border-width) solid var(--z-border);
    font-size: var(--z-text-sm);
  }
  .what {
    display: flex;
    flex-wrap: wrap;
    gap: var(--z-space-1) var(--z-space-3);
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .note {
    margin: 0;
    padding: 0 var(--z-space-4) var(--z-space-3);
    max-width: 62ch;
    font-size: var(--z-text-xs);
    line-height: var(--z-leading-xs);
    color: var(--z-text-subtle);
  }
</style>
