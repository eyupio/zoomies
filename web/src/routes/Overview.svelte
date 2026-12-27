<!-- Current work keeps the same place in both styles; supporting detail stays live when closed. -->
<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { ChevronDown, Clock, Gauge, HardDrive } from '@lucide/svelte';
  import ErrorState from '$lib/components/ErrorState.svelte';
  import PageHeader from '$lib/components/PageHeader.svelte';
  import Button from '$lib/components/Button.svelte';
  import Select from '$lib/components/Select.svelte';
  import HostCapacityMap from '$lib/insights/HostCapacityMap.svelte';
  import { ApiError } from '$lib/api/client';
  import { navigate } from '$lib/router';
  import { fleet } from '$lib/state/fleet.svelte';
  import { formatDuration } from '$lib/format';
  import { prefs } from '$lib/state/prefs.svelte';
  import ActiveJobs from '$lib/overview/ActiveJobs.svelte';
  import FirstRun from '$lib/overview/FirstRun.svelte';
  import FleetStatus from '$lib/overview/FleetStatus.svelte';
  import FleetActivity from '$lib/overview/FleetActivity.svelte';
  import PoolUtilisation from '$lib/overview/PoolUtilisation.svelte';
  import NeedsAttention from '$lib/overview/NeedsAttention.svelte';
  import RecentFailures from '$lib/overview/RecentFailures.svelte';
  import EventsFeed from '$lib/overview/EventsFeed.svelte';
  import OverviewDisclosure from '$lib/overview/OverviewDisclosure.svelte';
  import StartupTimings from '$lib/overview/StartupTimings.svelte';
  import ArrangeBar from '$lib/overview/ArrangeBar.svelte';
  import ArrangeControls from '$lib/overview/ArrangeControls.svelte';
  import HiddenPanel from '$lib/overview/HiddenPanel.svelte';
  import {
    OVERVIEW_PANELS,
    isDefaultLayout,
    movePanel,
    panelRows,
    placePanel,
    setHidden,
    type OverviewPanelId,
  } from '$lib/overview/panels';
  import { startSlotDrag } from '$lib/actions/columnGesture';

  let setupPending = $state(false);
  let failures = $state<RecentFailures | null>(null);
  let activity = $state<FleetActivity | null>(null);
  let status = $state<FleetStatus | null>(null);
  let historySummary = $state('Loading history');
  let active = $state('now');
  let moreOpen = $state(false);
  let pageNav = $state<HTMLElement>();
  let jumped: { id: string; y: number } | null = null;
  const loading = $derived(!fleet.loaded);
  /**
   * The server's sentence for a failed fleet read says the same thing as the
   * page's title. When it does, replace it with the part only the page knows:
   * what the operator can do about it.
   */
  function fleetFailure(error: unknown): string | undefined {
    if (
      error instanceof ApiError &&
      /^the fleet could not be read\.?$/i.test(error.message.trim())
    ) {
      return 'The controller did not answer with the fleet. Check that it is running and reachable, then try again.';
    }
    return undefined;
  }
  // The body under the band: the registry in this person's order, less what
  // they hid and what this fleet state leaves out.
  const layout = $derived(prefs.panelLayout('overview'));
  // The body is drawn from the rows in one pass, so a hidden panel's Show row
  // stands where its card would; a move steps over the rows the eye sees.
  const rows = $derived(panelRows(OVERVIEW_PANELS, layout, { setupPending }));
  const drawn = $derived(rows.map((row) => row.panel.id));
  const hiddenCount = $derived(rows.filter((row) => row.hidden).length);
  // Arranging is for this visit, not remembered: the arrangement is, which is
  // what somebody opened the mode for.
  let arranging = $state(false);
  let body = $state<HTMLElement>();
  let arrangeButton = $state<HTMLElement>();
  let dragged = $state<OverviewPanelId | ''>('');
  // Where a drop would land: before a panel, or after the last ('end'). It is
  // remembered while the finger is over nothing, as the grid's column drag
  // does, so a drop on the bar, a Show row or the gap between two cards is
  // the last place the card was carried over and not a fall to the bottom.
  let dropTarget = $state<OverviewPanelId | 'end' | ''>('');

  function save(next: ReturnType<typeof movePanel>): void {
    prefs.setPanelLayout('overview', next);
  }

  /** The Arrange control with this name, once the page has redrawn. */
  async function focusControl(label: string): Promise<void> {
    await tick();
    body?.querySelector<HTMLElement>(`button[aria-label="${label}"]`)?.focus();
  }

  /**
   * Move a panel one place, keeping focus on the control that did it: the
   * slot is moved in the document, which drops focus, so the same control
   * (a Move button or the grip under the arrow keys) takes it back.
   */
  async function move(id: OverviewPanelId, title: string, delta: -1 | 1): Promise<void> {
    const active = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    save(movePanel(layout, id, delta, drawn));
    await tick();
    if (active?.isConnected && body?.contains(active)) active.focus();
    else await focusControl(`Move ${title} ${delta < 0 ? 'up' : 'down'}`);
  }

  /** Hide a panel and put focus on the way back; show one and put it on the way out. */
  async function hide(id: OverviewPanelId, title: string, hidden: boolean): Promise<void> {
    save(setHidden(layout, id, hidden));
    await focusControl(hidden ? `Show ${title}` : `Hide ${title}`);
  }

  /** On a phone the panels start below the screen, so what the button opened is
   * brought to whoever pressed it. Nothing moves where it is already in sight. */
  async function arrange(): Promise<void> {
    arranging = !arranging;
    await tick();
    if (arranging) body?.firstElementChild?.scrollIntoView({ block: 'nearest' });
  }

  function done(): void {
    arranging = false;
    arrangeButton?.querySelector<HTMLElement>('button')?.focus();
  }

  function drag(event: PointerEvent, id: OverviewPanelId): void {
    if (!body) return;
    startSlotDrag(event, body, 'panel', {
      over: (target) => {
        dragged = id;
        if (target) dropTarget = target === id ? '' : (target as OverviewPanelId | 'end');
      },
      drop: (target) => {
        const at = (target || dropTarget) as OverviewPanelId | 'end' | '';
        if (at && at !== id) save(placePanel(layout, id, at === 'end' ? null : at));
        dragged = '';
        dropTarget = '';
      },
      cancel: () => {
        dragged = '';
        dropTarget = '';
      },
    });
  }
  const failed = $derived(!fleet.loaded && fleet.error !== null);
  const others = $derived(prefs.otherRunners);
  const capacity = $derived(fleet.stats?.hosts);
  const capacitySummary = $derived(
    !fleet.loaded
      ? 'Loading capacity'
      : !capacity
        ? 'Capacity unavailable'
        : `${capacity.used ?? 0} of ${capacity.capacity ?? 0} usable slots in use`,
  );
  const timingSummary = $derived(
    !fleet.loaded
      ? 'Loading timings'
      : `p50 startup ${formatDuration(fleet.stats?.p50_startup_ms || undefined)} · registration ${formatDuration(fleet.stats?.p50_registration_ms || undefined)}`,
  );
  const links = [
    { id: 'now', label: 'Now' },
    { id: 'pools', label: 'Pools' },
    { id: 'jobs', label: 'Jobs' },
    { id: 'history', label: 'History' },
    { id: 'diagnostics', label: 'Diagnostics' },
  ];

  async function reveal(id: string, focus = true): Promise<void> {
    moreOpen = false;
    const target = document.getElementById(id);
    if (!target) return;
    if (target instanceof HTMLDetailsElement && !target.open) {
      // A section can build what is in it only once it is open, and that is what makes
      // the page long enough to bring it to the top.
      const opened = new Promise((resolve) =>
        target.addEventListener('toggle', resolve, { once: true }),
      );
      target.open = true;
      await opened;
    }
    for (let parent = target.parentElement; parent; parent = parent.parentElement) {
      if (parent instanceof HTMLDetailsElement) parent.open = true;
    }
    await tick();
    target.scrollIntoView({ block: 'start' });
    jumped = { id: id === 'capacity' || id === 'startup' ? 'diagnostics' : id, y: window.scrollY };
    if (focus) {
      const heading =
        target instanceof HTMLDetailsElement ? target.querySelector('summary') : target;
      heading?.focus({ preventScroll: true });
    }
    active = id === 'capacity' || id === 'startup' ? 'diagnostics' : id;
  }

  /** An hour chosen on the band's punch card: History opens on it, selected. */
  function pick(at: Date): void {
    if (location.hash !== '#history') history.pushState(null, '', '#history');
    activity?.select(at);
    void reveal('history', false);
  }

  function jump(event: MouseEvent, id: string): void {
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey)
      return;
    event.preventDefault();
    if (location.hash !== `#${id}`) history.pushState(null, '', `#${id}`);
    void reveal(id);
  }

  onMount(() => {
    let frame = 0;
    function update(): void {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => {
        if (!pageNav) return;
        // A destination near the foot cannot reach the sticky bar. Keep its
        // jump indication until the operator actually scrolls elsewhere.
        if (jumped && Math.abs(window.scrollY - jumped.y) < 1) {
          active = jumped.id;
          return;
        }
        jumped = null;
        const edge =
          pageNav.getBoundingClientRect().bottom +
          parseFloat(getComputedStyle(pageNav).marginBottom) +
          1;
        let current = 'now';
        for (const { id } of [...links.slice(0, 3), { id: 'events' }, ...links.slice(3)]) {
          if (id === 'events' && window.matchMedia('(min-width: 1181px)').matches) continue;
          const node = document.getElementById(id);
          if (node && node.getBoundingClientRect().top <= edge) current = id;
        }
        if (
          window.scrollY > 0 &&
          window.innerHeight + window.scrollY >= document.documentElement.scrollHeight - 1
        )
          current = 'diagnostics';
        active = current;
      });
    }
    const fragment = () => void reveal(location.hash.slice(1), false);
    function escape(event: KeyboardEvent): void {
      if (event.key === 'Escape' && moreOpen) {
        moreOpen = false;
        pageNav?.querySelector('button')?.focus();
      }
    }
    window.addEventListener('keydown', escape);
    window.addEventListener('scroll', update, { passive: true });
    window.addEventListener('resize', update);
    window.addEventListener('hashchange', fragment);
    update();
    return () => {
      cancelAnimationFrame(frame);
      window.removeEventListener('keydown', escape);
      window.removeEventListener('scroll', update);
      window.removeEventListener('resize', update);
      window.removeEventListener('hashchange', fragment);
    };
  });
  // Native fragment scrolling happens before the asynchronous route is ready.
  $effect(() => {
    if (fleet.loaded && !setupPending && location.hash)
      void tick().then(() => reveal(location.hash.slice(1), false));
  });
</script>

<div class="overview">
  <PageHeader
    title="Overview"
    subtitle="What the fleet is doing, and what needs you."
    onrefresh={() =>
      Promise.all([
        fleet.reconcile(),
        status?.reload(),
        activity?.reload(),
        failures?.reload(),
      ]).then(() => undefined)}
  >
    <!--
      The connection used to be said here as well as in the top bar's dot,
      which is 100px above it and says the same thing in the vocabulary every
      other page uses. One status, said once; the stale banner below is what
      raises its voice when it matters.
    -->
    <span bind:this={arrangeButton} class="arrange-toggle">
      <Button variant="secondary" pressed={arranging} onclick={() => void arrange()}>Arrange</Button
      >
    </span>
    <div class="scope">
      <Select
        ariaLabel="Overview scope"
        value={others ? 'all' : 'fleet'}
        options={[
          { value: 'fleet', label: 'This fleet' },
          { value: 'all', label: 'Include other runners' },
        ]}
        onchange={(value) => (prefs.otherRunners = value === 'all')}
      />
    </div>
  </PageHeader>
  {#if failed}
    <ErrorState
      error={fleet.error}
      title="The fleet could not be loaded"
      description={fleetFailure(fleet.error)}
      onretry={() => void fleet.reconcile()}
    />
  {:else}
    <nav class="page-nav" aria-label="Overview sections" bind:this={pageNav}>
      {#each links as link (link.id)}
        {#if link.id !== 'history' || !setupPending}
          <a
            href="#{link.id}"
            class:secondary={link.id === 'history' || link.id === 'diagnostics'}
            aria-current={active === link.id ? 'location' : undefined}
            onclick={(event) => jump(event, link.id)}>{link.label}</a
          >
        {/if}
      {/each}
      <div class="more">
        <button
          type="button"
          aria-label="More overview sections"
          aria-current={['events', 'history', 'diagnostics'].includes(active)
            ? 'location'
            : undefined}
          aria-expanded={moreOpen}
          aria-controls="overview-more"
          class:current={['events', 'history', 'diagnostics'].includes(active)}
          onclick={() => (moreOpen = !moreOpen)}
          onkeydown={(event) => {
            if (event.key === 'Escape') moreOpen = false;
          }}>More <ChevronDown size={14} aria-hidden="true" /></button
        >
        {#if moreOpen}
          <div
            id="overview-more"
            class="more-links"
            role="group"
            aria-label="More overview sections"
          >
            {#each [{ id: 'events', label: 'Events' }, ...links.slice(3)] as link (link.id)}
              {#if link.id !== 'history' || !setupPending}<a
                  href="#{link.id}"
                  aria-current={active === link.id ? 'location' : undefined}
                  onclick={(event) => jump(event, link.id)}>{link.label}</a
                >{/if}
            {/each}
          </div>
        {/if}
      </div>
    </nav>
    <FleetStatus bind:this={status} {setupPending} onpick={pick} />
    <div class="stack">
      <section id="now" tabindex="-1" aria-label="Fleet now" class="now">
        <FirstRun onpending={(pending) => (setupPending = pending)} />
        {#if fleet.loaded && ((fleet.connection !== 'live' && fleet.connection !== 'connecting') || fleet.error)}<p
            class="stale"
            role="status"
          >
            {fleet.error ? 'The last refresh failed.' : 'Live updates are interrupted.'} Showing the last
            known figures; they may be out of date.
          </p>{/if}
      </section>
      <!--
        One grid, drawn from the list: a full panel spans both columns, and a
        main panel with the side panel after it share a row, two thirds and one
        third. Nothing here decides the order; the list does.
      -->
      <div class="panels" class:arranging bind:this={body}>
        {#if arranging}
          <div class="slot full">
            <ArrangeBar
              hidden={hiddenCount}
              isDefault={isDefaultLayout(layout)}
              onreset={() => prefs.resetPanelLayout('overview')}
              ondone={done}
            />
          </div>
        {/if}
        {#each rows as { panel, hidden }, i (panel.id)}
          {#if hidden}
            {#if arranging}
              <div class="slot full" class:drop={dropTarget === panel.id} data-panel={panel.id}>
                <HiddenPanel
                  title={panel.title}
                  onshow={() => void hide(panel.id, panel.title, false)}
                />
              </div>
            {/if}
          {:else}
            <div
              class="slot {panel.place}"
              class:dragging={dragged === panel.id}
              class:drop={dropTarget === panel.id}
              data-panel={panel.id}
            >
              {#if arranging}
                <ArrangeControls
                  title={panel.title}
                  first={i === 0}
                  last={i === rows.length - 1}
                  onmove={(delta) => void move(panel.id, panel.title, delta)}
                  onhide={() => void hide(panel.id, panel.title, true)}
                  ondrag={(event) => drag(event, panel.id)}
                />
              {/if}
              {#if panel.id === 'attention'}
                <NeedsAttention {loading} {setupPending} />
              {:else if panel.id === 'pools'}
                <div id="pools" class="destination" tabindex="-1">
                  <PoolUtilisation {loading} />
                </div>
              {:else if panel.id === 'failures'}
                <RecentFailures bind:this={failures} />
              {:else if panel.id === 'jobs'}
                <div id="jobs" class="destination" tabindex="-1"><ActiveJobs /></div>
              {:else if panel.id === 'events'}
                <div id="events" class="destination" tabindex="-1"><EventsFeed {loading} /></div>
              {:else if panel.id === 'history'}
                <OverviewDisclosure
                  id="history"
                  title="History"
                  icon={Clock}
                  summary={historySummary}
                  ><FleetActivity
                    bind:this={activity}
                    onsummary={(value) => (historySummary = value)}
                  /></OverviewDisclosure
                >
              {:else if panel.id === 'diagnostics'}
                <section
                  id="diagnostics"
                  class="diagnostics destination"
                  tabindex="-1"
                  aria-label="Diagnostics"
                >
                  <OverviewDisclosure
                    id="capacity"
                    title="Host capacity"
                    icon={HardDrive}
                    summary={capacitySummary}
                    lazy
                    >{#if fleet.loaded}<HostCapacityMap
                        hosts={fleet.hosts}
                        page="overview"
                        onmanage={() => navigate('/hosts')}
                      />{/if}</OverviewDisclosure
                  >
                  <OverviewDisclosure
                    id="startup"
                    title="Startup and registration"
                    icon={Gauge}
                    summary={timingSummary}
                    class="performance"><StartupTimings {loading} /></OverviewDisclosure
                  >
                </section>
              {/if}
            </div>
          {/if}
        {/each}
        {#if dragged}
          <div class="slot full end" class:drop={dropTarget === 'end'} data-panel="end">
            Drop here to put it last
          </div>
        {/if}
      </div>
    </div>
  {/if}
</div>

<style>
  .overview :global(.page-header) {
    margin-bottom: var(--z-space-3);
  }
  /*
    On a phone the subtitle is what stands between the heading and the first
    pool. The spacing around the rule and the subtitle tightens, so the pools
    still begin on the first screen above the bottom navigation.
  */
  @media (max-width: 768px) {
    .overview :global(.page-header) {
      gap: var(--z-space-1);
      margin-bottom: var(--z-nudge-2);
    }
    .overview :global(.page-header .titles) {
      display: grid;
      grid-template-columns: auto 1fr;
      align-items: baseline;
      column-gap: var(--z-space-3);
    }
    .overview :global(.page-header .titles h1) {
      grid-column: 1;
      grid-row: 1;
    }
    .overview :global(.page-header .titles .rule) {
      grid-column: 1 / -1;
      grid-row: 2;
      margin-top: var(--z-nudge-2);
    }
    /* The tagline earns its line on a desk and costs the first live figure on
       a phone; the page's own panels say the same thing in more useful words. */
    .overview :global(.page-header .titles .subtitle) {
      display: none;
    }
    .overview :global(.page-header .titles .meta) {
      grid-column: 2;
      grid-row: 1;
      margin-top: 0;
    }
    .overview :global(.page-nav) {
      margin-bottom: var(--z-nudge-2);
    }
    .overview .now {
      gap: var(--z-space-2);
    }
  }
  .scope {
    max-width: 100%;
  }
  .page-nav {
    display: flex;
    align-items: center;
    position: sticky;
    top: var(--z-topbar-height);
    z-index: calc(var(--z-layer-sticky) - 1);
    min-height: var(--z-control-touch);
    margin-bottom: var(--z-space-3);
    border-bottom: var(--z-border-width) solid var(--z-border);
    background: var(--z-bg);
  }
  .page-nav a,
  .page-nav button {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: var(--z-space-1);
    min-height: var(--z-control-touch);
    padding: var(--z-space-2) var(--z-space-3);
    border: 0;
    border-bottom: var(--z-nudge-2) solid transparent;
    background: none;
    color: var(--z-text-muted);
    font: inherit;
    font-size: var(--z-text-sm);
    text-decoration: none;
    cursor: pointer;
  }
  .page-nav a:hover,
  .page-nav button:hover {
    color: var(--z-accent);
    background: var(--z-surface-hover);
  }
  .page-nav a[aria-current],
  .page-nav button.current {
    color: var(--z-accent);
    border-bottom-color: var(--z-accent);
  }
  .more {
    display: none;
    position: relative;
  }
  .more-links {
    position: absolute;
    top: 100%;
    right: 0;
    display: flex;
    flex-direction: column;
    min-width: 10rem;
    padding: var(--z-space-1);
    border: var(--z-border-width) solid var(--z-border-strong);
    border-radius: var(--z-radius-md);
    background: var(--z-surface);
    box-shadow: var(--z-shadow-md);
  }
  .more-links a {
    justify-content: flex-start;
  }
  .stack,
  .now,
  .diagnostics {
    display: flex;
    flex-direction: column;
    gap: var(--z-space-3);
    min-width: 0;
  }
  .now:empty {
    display: none;
  }
  .panels {
    display: grid;
    grid-template-columns: minmax(0, 2fr) minmax(0, 1fr);
    /* The side column is as tall as the main panel beside it, so the two end
       on one line instead of the shorter one trailing off. */
    align-items: stretch;
    gap: var(--z-space-3);
  }
  .slot {
    min-width: 0;
  }
  .slot.full {
    grid-column: 1 / -1;
  }
  /* While arranging, every card shows its edge, so a drop has somewhere to
     land; the one being carried fades and the one it will land before gets a
     line along its top. */
  .arranging .slot[data-panel] {
    padding: var(--z-space-2);
    border: var(--z-border-width) dashed var(--z-border-strong);
    border-radius: var(--z-radius-xl);
  }
  /* Clear of the bars a phone has at the top and the foot of its screen. */
  .arranging .slot:first-child {
    scroll-margin-block: calc(var(--z-topbar-height) + var(--z-space-8));
  }
  .arranging .slot.dragging {
    opacity: 0.6;
  }
  .arranging .slot.drop {
    border-top: var(--z-border-width-thick) solid var(--z-accent);
  }
  .arrange-toggle {
    display: contents;
  }
  .arranging .slot.end {
    padding: var(--z-space-3);
    border: var(--z-border-width) dashed var(--z-border);
    border-radius: var(--z-radius-xl);
    text-align: center;
    font-size: var(--z-text-sm);
    color: var(--z-text-muted);
  }
  .destination,
  .now {
    min-width: 0;
    scroll-margin-top: calc(var(--z-topbar-height) + var(--z-control-touch) + var(--z-space-3));
  }
  .stale {
    margin: 0;
    padding: var(--z-space-2) var(--z-space-3);
    border-left: var(--z-border-width-rail) solid var(--z-pending);
    color: var(--z-text-muted);
    font-size: var(--z-text-sm);
  }
  @media (pointer: coarse) {
    .scope :global(select) {
      min-height: var(--z-control-touch);
    }
  }
  /* The jump bar is for the screens that scroll to reach what is below: on a wide
     screen Now, Pools and Jobs are on one screen and History and Diagnostics are
     the next thing under them, so the bar is a row of tabs that go nowhere. */
  @media (min-width: 1181px) {
    .page-nav {
      display: none;
    }
  }
  /* The main and side panels that share a row both fill it, whichever is the
     taller, so the row ends on one line. */
  @media (min-width: 1181px) {
    /* A panel keeps its column whatever the order: a side panel placed before
       the main one stands alone in its column, and the two share a row only
       when the main comes first. */
    .slot.main {
      grid-column: 1;
    }
    .slot.side {
      grid-column: 2;
    }
    /*
      The events card takes the jobs card's height, never the other way round.
      Size containment keeps the feed's own length out of the row's height, so
      expanding it scrolls inside the card instead of stretching the Active
      jobs card beside it and leaving that one full of blank space.
    */
    .slot.main + .slot.side {
      contain: size;
      min-height: 0;
    }
    .slot.main,
    .slot.side,
    .slot.main > :global(*),
    .slot.side > :global(*) {
      display: flex;
      flex-direction: column;
    }
    .slot.main > :global(*),
    .slot.side > :global(*) {
      flex: 1;
      /* A flex child whose content is taller than the row would otherwise
         refuse to shrink, and the card would grow out of its bounded slot. */
      min-height: 0;
    }
    .slot.main :global(.panel),
    .slot.side :global(.panel) {
      flex: 1;
    }
    /* The toolbar above a card is a line, not a column: it keeps its own
       height and width while the card under it fills the row. */
    .slot.main > :global(.arrange),
    .slot.side > :global(.arrange) {
      flex: 0 0 auto;
      flex-direction: row;
      align-self: flex-start;
    }
  }
  @media (max-width: 1180px) {
    .panels {
      grid-template-columns: minmax(0, 1fr);
    }
  }
  @media (max-width: 768px) {
    .page-nav .secondary {
      display: none;
    }
    .more {
      display: block;
    }
    .overview :global(.page-header .row) {
      gap: var(--z-space-2);
    }
    /*
      Refresh, Arrange and the scope in one row: the scope used to wrap onto a
      line of its own and push the band under the first screen. It takes the
      room the two buttons leave, which is enough for "This fleet".
    */
    .overview :global(.page-header .actions) {
      width: 100%;
      flex-wrap: nowrap;
    }
    .overview .scope {
      flex: 1 1 0;
      min-width: 0;
      max-width: none;
    }
    .overview .scope :global(select) {
      width: 100%;
    }
  }
</style>
