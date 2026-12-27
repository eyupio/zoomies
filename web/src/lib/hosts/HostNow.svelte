<!--
  Whether one host is taking work, and why not: every reason it holds back, its
  slots, and the three figures that decide them.

  Shared by the host's card and its own page, so the page an alert opens cannot
  know less than the card it came from. Three siblings and no wrapper: on a card
  each is a row of the grid the cards in a row share (HostCard says which).
-->
<script lang="ts">
  import type { Snippet } from 'svelte';
  import { Gauge } from '@lucide/svelte';
  import type { Host, Machine } from '$lib/api/types';
  import { formatNumber, onClockTick, toMillis } from '$lib/format';
  import { startsAtOnce } from '$lib/insights/hostSeries';
  import { cpuLabel, memoryLabel } from '$lib/pools/sizing';
  import { fleet } from '$lib/state/fleet.svelte';
  import { throttled } from '$lib/status';
  import Button from '$lib/components/Button.svelte';
  import RelativeTime from '$lib/components/RelativeTime.svelte';
  import UtilisationBar from '$lib/components/UtilisationBar.svelte';
  import { committedNotice, committedRows } from './committed';
  import { diskProblemFor } from './disk';
  import HostCacheStorage from './HostCacheStorage.svelte';
  import HostVitals from './HostVitals.svelte';
  import { slotsOf } from './slots';
  import { hostVitals } from './vitals';

  interface Props {
    host: Host;
    /** The machine this host is, when Zoomies rented it. */
    machine?: Machine | null;
    /** Offers Adjust beside the slots. Left out, there is no button. */
    oncapacity?: (host: Host) => void;
    /** A further reason of the caller's own, under the others. */
    children?: Snippet;
  }
  let { host, machine = null, oncapacity, children }: Props = $props();

  const diskProblem = $derived(diskProblemFor(host, fleet.problems));
  // Whether the controller has stepped this host down. The slots line, the
  // bar and the menu all follow it; the sentence itself is the controller's.
  const isThrottled = $derived(throttled(host.throttle));

  // The runtime cooldown and the last image that would not pull, as the
  // controller stored them. Both carry their times rather than a sentence
  // with the times written in, so the retry counts down and the report's age
  // grows against this page's clock, and nothing here is shown as current
  // without saying how old it is.
  const recovering = $derived(host.runtime_recovering ?? null);
  const pullFailed = $derived(host.image_pull_failed ?? null);
  let now = $state(Date.now());
  $effect(() => onClockTick((t) => (now = t)));
  // Past the retry time the hold is over, but nothing has yet said the
  // runtime works; "retrying 5s ago" would read as a mistake.
  const retryDue = $derived(recovering !== null && (toMillis(recovering.retry_at) ?? 0) <= now);
  // The standard this host itself was given, in words: the figure its slots are
  // counted from. The fleet's default stands in for a field the host leaves
  // out, but it does not set slots, so it is not part of this sentence.
  const ownStandard = $derived.by(() => {
    const std = host.runner_profile?.standard;
    return [
      (std?.cpus ?? 0) > 0 ? cpuLabel(std?.cpus ?? 0) : '',
      (std?.memory_mb ?? 0) > 0 ? memoryLabel(std?.memory_mb ?? 0) : '',
    ]
      .filter(Boolean)
      .join(' and ');
  });
  // The host's own count, not one derived from the cached runner list: the cache
  // holds a page of runners, so counting it would undercount a busy host.
  const active = $derived(host.active_runners ?? 0);
  // The slots the host takes before any throttle. For a host with a standard
  // runner size that is what its machine holds of it, which is why this is not
  // the capacity: the capacity is the operator's ceiling, and a card that
  // counted against it would say seven free on a host that takes three.
  const capacity = $derived(slotsOf(host));
  // What the host takes right now: its slots stepped down by the throttle,
  // and its slots when there is none. Free is measured against it by the
  // controller, so the card never promises a slot the next pass would refuse.
  const effective = $derived(isThrottled ? (host.effective_capacity ?? capacity) : capacity);
  // Why the slots are the number they are, where a standard size made them so.
  // Said only when the operator could do something about it: raising a capacity
  // that is the limit, or resizing a host whose machine is.
  const slotsNote = $derived.by(() => {
    switch (host.slots_limited_by) {
      case 'cpu':
        return `its cores limit it, at ${ownStandard} a runner`;
      case 'memory':
        return `its memory limits it, at ${ownStandard} a runner`;
      case 'capacity':
        return `capped by its capacity of ${formatNumber(host.capacity ?? 0)}, below what its machine holds at ${ownStandard} a runner`;
      default:
        return '';
    }
  });
  const free = $derived(host.free ?? Math.max(0, effective - active));
  // What the Committed bars explain: a free slot that a nearly promised host
  // cannot fill is a reason, and a reason is never behind a fold.
  const committedNote = $derived(committedNotice(committedRows(host), free));
  // The figures the capacity map works out, so the chart and this cannot disagree.
  const vitals = $derived(hostVitals(host, now, diskProblem));
</script>

<!-- Everything that says why this host is not taking work, in one row of the
     card, so that a row of cards leaves the same space for it whether or not
     any card has something to say. -->
<div class="alerts">
  {#if diskProblem}
    <p class="health bad" data-testid="host-disk-blocked">
      {diskProblem.detail}
      <a href="/hosts/{host.id}#disk-admission">Disk requirements and next steps</a>
    </p>
  {/if}
  {#if host.healthy === false}
    <p class="health bad">
      No heartbeat since <RelativeTime value={host.last_heartbeat} plain />. The agent is not
      reporting, so no runner will be placed here until it does.
    </p>
  {/if}

  {#if host.incompatible}
    <!-- The controller's own sentence, which already names both protocol
       versions and what happens to the work here. Appending one of our own
       produced a run-on paragraph saying the same thing twice. -->
    <p class="cordoned">
      {host.incompatible_reason ||
        'This agent speaks a protocol the controller does not, so no new runner is placed here. Its running work finishes and is drained as normal.'}
    </p>
  {:else if machine?.state === 'draining' || machine?.state === 'deleting'}
    <!-- Before the plain cordon sentence, because this host is cordoned and
       saying only that would leave an operator waiting for it to come back.
       It is not coming back: the machine under it is on its way out. -->
    <p class="cordoned">
      This host is a machine Zoomies created. It is draining because the pools it serves have had no
      queued work for long enough to stop paying for it; the machine is deleted when the last runner
      finishes.
      <a href="/machines/{machine.id}">Open the machine</a>
    </p>
  {:else if host.cordoned}
    <p class="cordoned">
      Cordoned. Its running work finishes; no new runner is placed here until it is uncordoned.
    </p>
  {:else if isThrottled && host.throttle_reason}
    <!-- The controller's sentence, whole: it already says what was taken,
       why, what the running jobs are doing and how it ends. It takes the
       pending colour because a throttle is the fleet attending to
       something, not the operator having stopped it. -->
    <p class="cordoned throttled">{host.throttle_reason}</p>
  {:else if host.admission_reason}
    <p class="cordoned">{host.admission_reason}. Running jobs continue.</p>
  {:else if vitals.items.find((item) => item.key === 'cpu')?.tight}
    <p class="cordoned">
      CPU is busy. The scheduler places {startsAtOnce(host)} here while pressure clears.
    </p>
  {/if}

  {#if recovering}
    <!-- Outside the chain above: a cordoned or throttled host's runtime can
       fail too, and the operator needs both facts. Pending, like the
       throttle, because the agent is attending to it and it clears itself. -->
    <p class="cordoned throttled" data-testid="host-runtime-recovering">
      {host.runtime_reason}
      {#if retryDue}
        The recovery attempt is due now.
      {:else}
        Retrying <RelativeTime value={recovering.retry_at} plain />.
      {/if}
      <span class="muted">Reported <RelativeTime value={recovering.observed_at} plain />.</span>
    </p>
  {/if}
  {#if pullFailed}
    <p class="cordoned failing" data-testid="host-image-pull-failed">
      Cannot pull pool {pullFailed.pool}'s image from
      <span class="mono">{pullFailed.registry}</span>: the last {pullFailed.source === 'prewarm'
        ? 'prewarm'
        : 'runner start'} here failed because the image could not be made ready. Every runner that pool
      places here fails the same way until it can.
      <span class="muted">Failed <RelativeTime value={pullFailed.observed_at} plain />.</span>
    </p>
  {/if}
  {#if committedNote}
    <!-- Pending, like the throttle: the fleet's own reservations, which clear
       as the runners holding them finish. Only a host with a free slot says
       it, so a full host does not carry it for being full. -->
    <p class="cordoned throttled" data-testid="host-committed-note">{committedNote}</p>
  {/if}

  <!-- Out of the card's fold for as long as it is true, and in the same place
       whether the card is open or not, so opening it moves nothing that was
       already there. -->
  {@render children?.()}
</div>

<div class="capacity">
  <UtilisationBar
    busy={active}
    live={effective}
    tone="capacity"
    label="Runner slots in use on {host.name || host.id}"
    showText={false}
  />
  <div class="capacity-line">
    <p class="capacity-text tabular">
      <!--
        The count is the way into the runners it counts: "three of eight in
        use" is the start of "which three, and what are they doing", and the
        Runners page already takes a `host_id`. The link stops the row's own
        click, as a grid's cell link does, so the card still opens.
      -->
      {#if isThrottled}
        <a
          class="count"
          href={`/runners?host_id=${host.id ?? ''}`}
          onclick={(event) => event.stopPropagation()}
        >
          <strong>{formatNumber(active)}</strong> of {formatNumber(effective)} slots in use
        </a>
        <span class="muted">· throttled from {formatNumber(capacity)}</span>
      {:else}
        <a
          class="count"
          href={`/runners?host_id=${host.id ?? ''}`}
          onclick={(event) => event.stopPropagation()}
        >
          <strong>{formatNumber(active)}</strong> of {formatNumber(capacity)} slots in use
        </a>
        <span class="muted">· {formatNumber(free)} free</span>
      {/if}
    </p>
    {#if oncapacity}
      <Button size="sm" variant="ghost" icon={Gauge} onclick={() => oncapacity(host)}>Adjust</Button
      >
    {/if}
  </div>
  {#if slotsNote && !isThrottled}
    <!-- Why the slots are the number they are, under the bar that counts them
       and not behind Details: a cap the operator set, or a machine too small
       for more, is the answer to "why is this host full at three". -->
    <p class="note" data-testid="host-slots-note">Slot count: {slotsNote}</p>
  {/if}
</div>

<div class="vitals-slot">
  <HostVitals {vitals} name={host.name || host.id || ''} />
  <HostCacheStorage {host} />
</div>

<style>
  /* Nothing in this row means no height at all: the first alert brings the
     space above it, so a row of cards with nothing to say takes none. */
  .alerts {
    grid-row: 3;
    display: flex;
    flex-direction: column;
    gap: var(--z-space-3);
    min-width: 0;
  }
  .alerts > :global(:first-child) {
    margin-top: var(--z-space-3);
  }
  /* Opening a panel rather than sitting under a card's head: the panel's own
     padding is the space above it. */
  .alerts:first-child > :global(:first-child),
  .alerts:first-child:empty + .capacity {
    margin-top: 0;
  }
  .vitals-slot {
    grid-row: 5;
    margin-top: var(--z-space-3);
    min-width: 0;
  }
  .capacity {
    grid-row: 4;
    display: flex;
    flex-direction: column;
    gap: var(--z-space-1);
    margin-top: var(--z-space-3);
  }
  .capacity-line {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--z-space-3);
  }
  .capacity-text {
    margin: 0;
    font-size: var(--z-text-xs);
    color: var(--z-text-muted);
  }
  /* The count reads as the line it is in, and its underline appears only when
     it is pointed at: a card is mostly text, and a permanent underline in the
     middle of a sentence makes every figure look like a control. */
  .capacity-text .count {
    color: inherit;
    text-decoration: none;
  }
  .capacity-text .count:hover,
  .capacity-text .count:focus-visible {
    color: var(--z-accent);
    text-decoration: underline;
  }
  .capacity-text strong {
    color: var(--z-text);
    font-weight: var(--z-weight-semibold);
  }
  .health,
  .note {
    margin: 0;
    font-size: var(--z-text-xs);
    line-height: var(--z-leading-xs);
    color: var(--z-text-muted);
  }
  .health.bad {
    color: var(--z-danger);
  }
  .cordoned {
    margin: 0;
    padding: var(--z-space-2) var(--z-space-3);
    border: var(--z-border-width) solid var(--z-draining-border);
    border-radius: var(--z-radius-sm);
    background: var(--z-draining-subtle);
    font-size: var(--z-text-xs);
    line-height: var(--z-leading-xs);
    color: var(--z-text-muted);
  }
  /* A throttle is the fleet's doing and lifts itself, so it takes the
     pending tone the badge uses rather than the draining one a cordon has. */
  .cordoned.throttled {
    border-color: var(--z-pending-border);
    background: var(--z-pending-subtle);
  }
  /* An image that will not pull fails every runner the pool places here, so
     it takes the danger tone a failed runner has. */
  .cordoned.failing {
    border-color: var(--z-danger-border);
    background: var(--z-danger-subtle);
  }
  .muted {
    color: var(--z-text-subtle);
  }
  @media (max-width: 768px) {
    .capacity,
    .vitals-slot {
      margin-top: var(--z-space-2);
    }
    .alerts {
      gap: var(--z-space-2);
    }
    .alerts > :global(:first-child) {
      margin-top: var(--z-space-2);
    }
  }
</style>
