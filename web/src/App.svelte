<!--
  The application shell.

  Boot order: ask the server what it is, then who we are, then render one of
  three things -- the first-run form, the login form, or the product. The SSE
  connection is opened only once there is somebody to show it to.
-->
<script lang="ts">
  import { onMount, tick, untrack } from 'svelte';
  import { Lock } from '@lucide/svelte';
  import { onUnauthorized } from '$lib/api/client';
  import { isHidden } from '$lib/api/sight';
  import { installShortcuts, focusSearch } from '$lib/keys';
  import { router } from '$lib/router';
  import { feed } from '$lib/state/feed.svelte';
  import { fleet } from '$lib/state/fleet.svelte';
  import { notifications } from '$lib/state/notifications.svelte';
  import { refresh } from '$lib/state/refresh.svelte';
  import { session } from '$lib/state/session.svelte';
  import Button from '$lib/components/Button.svelte';
  import EmptyState from '$lib/components/EmptyState.svelte';
  import ErrorState from '$lib/components/ErrorState.svelte';
  import PageHeader from '$lib/components/PageHeader.svelte';
  import Skeleton from '$lib/components/Skeleton.svelte';
  import Toaster from '$lib/components/Toaster.svelte';
  import Logo from '$lib/components/Logo.svelte';
  import AppFooter from '$lib/shell/AppFooter.svelte';
  import CommandPalette from '$lib/shell/CommandPalette.svelte';
  import Nav from '$lib/shell/Nav.svelte';
  import NavMenu from '$lib/shell/NavMenu.svelte';
  import { hiddenFromVisitors } from '$lib/shell/sections';
  import { eli } from '$lib/assistant/eli.svelte';
  import ProblemsDrawer from '$lib/problems/ProblemsDrawer.svelte';
  import ShortcutSheet from '$lib/shell/ShortcutSheet.svelte';
  import { signIn } from '$lib/shell/signout';
  import TopBar from '$lib/shell/TopBar.svelte';
  import VisitorNotice from '$lib/shell/VisitorNotice.svelte';
  import Bootstrap from './routes/Bootstrap.svelte';
  import Login from './routes/Login.svelte';
  import EliWidget from '$lib/assistant/EliWidget.svelte';
  import InstanceNotice from '$lib/shell/InstanceNotice.svelte';
  import { upgrade } from '$lib/state/upgrade.svelte';
  import { fullscreen } from '$lib/command/fullscreen.svelte';
  import FocusBar from '$lib/shell/FocusBar.svelte';
  import { tableFocus } from '$lib/state/table-focus.svelte';
  import { focusAddress, focusedGrid } from '$lib/table-focus';

  let paletteOpen = $state(false);
  let navMenuOpen = $state(false);
  let shortcutsOpen = $state(false);
  let announcement = $state('');

  const Page = $derived(router.component);
  const authenticated = $derived(session.phase === 'ready');
  /*
    A table has the page to itself (`?focus=<grid id>`, claimed by the grid
    once it is there). The page stays mounted exactly where it was, so
    everything it holds carries across; only the chrome around it changes.
  */
  /*
    A focus address that was pasted or reloaded: the chrome stays away from
    the first paint rather than showing until the table has mounted and
    claimed the page. Read before anything renders, and let go once a table
    has claimed or the page has loaded without the one the address names, so
    a `?focus=` naming no table still shows the ordinary page.
  */
  let pendingFocus = $state(focusedGrid(location.search) !== null);
  const focusing = $derived(tableFocus.active !== null || pendingFocus);

  $effect(() => {
    if (!pendingFocus) return;
    if (tableFocus.active) {
      pendingFocus = false;
      return;
    }
    if (!authenticated || router.loading || !Page) return;
    // The page is mounted; a table on it claims in its first effects, which
    // run before the next frame.
    const frame = requestAnimationFrame(() => {
      if (!tableFocus.active) pendingFocus = false;
    });
    return () => cancelAnimationFrame(frame);
  });

  /** `f`: show only the page's table, or come back from it. Whether it did. */
  function toggleTableFocus(): boolean {
    if (tableFocus.active) {
      void fullscreen.exit();
      router.navigate(focusAddress(location.pathname, location.search, null, location.hash));
      return true;
    }
    // The table the keyboard is in, when it is in one; otherwise the page's first.
    const within = (document.activeElement as HTMLElement | null)
      ?.closest?.('[data-grid-id]')
      ?.getAttribute('data-grid-id');
    const id = within && tableFocus.grids.includes(within) ? within : tableFocus.grids[0];
    if (!id) return false;
    router.navigate(focusAddress(location.pathname, location.search, id, location.hash));
    return true;
  }

  onMount(() => {
    // A session that has lapsed shows the sign-in form in place: the shell
    // renders Login whenever nobody is signed in, and leaving the address
    // alone is what lets Login read it and send the operator back to the
    // runner they were looking at once they have signed in again. Navigating
    // to /login here threw that away and landed everyone on the Overview.
    onUnauthorized(() => {
      session.expire();
      fleet.stop();
      feed.stop();
    });
    router.start();
    const withdrawFocus = tableFocus.provide();
    void session.boot();
    const stopWatchingForUpgrades = upgrade.listen();

    const teardown = installShortcuts({
      palette: () => (paletteOpen = true),
      help: () => (shortcutsOpen = true),
      search: () => {
        // A page with no search of its own falls back to the palette, which can
        // search everything.
        if (!focusSearch()) paletteOpen = true;
      },
      refresh: () => void refresh.run(),
      eli: () => eli.toggle(),
      focus: toggleTableFocus,
      // The `g` keys skip what the sidebar hides from a visitor, rather than
      // opening a page whose only content is "sign in to see this".
      go: (path) => {
        if (!(session.visitor && hiddenFromVisitors(path))) router.navigate(path);
      },
    });
    return () => {
      withdrawFocus();
      stopWatchingForUpgrades();
      teardown();
    };
  });

  // The build this tab is running, taken from the meta the boot already
  // fetched rather than a request of its own.
  $effect(() => {
    const version = session.meta?.version;
    if (version) upgrade.note(version);
  });

  // Connect the live stream exactly once, and only for somebody signed in.
  // The feed listens to the same stream and is started with it, so a tab left
  // on the Runners page all morning still has the morning's events in it when
  // the Overview is opened.
  $effect(() => {
    if (!authenticated) return;
    fleet.start();
    feed.start();
  });

  // The errors this person has not put away, in front of the page's name: the
  // tab is all of Zoomies that can be seen while they are looking at another.
  $effect(() => {
    const page = router.title === 'Overview' ? 'Zoomies' : `${router.title} · Zoomies`;
    const errors = notifications.errorCount;
    document.title = errors > 0 ? `(${errors}) ${page}` : page;
  });

  // A tab nobody can see lets its stream go, so that count would stand at
  // whatever it was when they left. One short read a minute keeps it true and
  // holds no connection open.
  $effect(() => {
    if (!authenticated) return;
    let timer: ReturnType<typeof setInterval> | undefined;
    const check = () => {
      clearInterval(timer);
      if (isHidden()) timer = setInterval(() => void fleet.glanceAtProblems(), 60_000);
    };
    check();
    document.addEventListener('visibilitychange', check);
    return () => {
      clearInterval(timer);
      document.removeEventListener('visibilitychange', check);
    };
  });

  // `connecting` and `slow` are a stream on its way back, not a fault.
  const stale = $derived(
    fleet.loaded &&
      (fleet.connection === 'reconnecting' || fleet.connection === 'offline' || !!fleet.error),
  );

  // Each account's provider list is private. Signing out forgets the conversation, so the next person on
  // this tab does not start in the last one's.
  $effect(() => {
    if (authenticated) void eli.refresh();
    else eli.reset();
  });

  /**
   * Route change: move focus to the page heading so a keyboard user lands on
   * the content rather than at the top of the navigation, and announce the page
   * name politely for anyone who cannot see that it changed.
   *
   * `focused` is what makes this a *route* change rather than any change. The
   * router's reactivity is one subscriber for the whole module, so a filter
   * writing itself into the query string re-runs this effect even though the
   * navigation count has not moved -- and it used to take the keyboard with it.
   * Typing into any page's search box therefore gave up focus after the first
   * character and swallowed the second: a runner name became `z`.
   */
  let focused = 0;
  /** The address without its focus parameter, and the table that was in focus. */
  let lastPlace = '';
  let lastFocus: string | null = null;
  $effect(() => {
    const count = router.navigation;
    // The title is read untracked: a detail page renaming itself once it knows
    // what it is looking at must not steal focus back to the heading.
    const title = untrack(() => router.title);
    if (!authenticated || count === 0 || count === focused) return;
    focused = count;

    /*
      Only the focus parameter moved: the same page, shown differently. It is
      not a page load, and saying "Page loaded" or reaching for the page's
      heading (hidden in focus) would describe something that did not happen.
      Into focus the claim below moves the keyboard to the bar's heading; out
      of it, the keyboard goes back to the Focus link it left from.
    */
    const place = focusAddress(location.pathname, location.search, null);
    const now = focusedGrid(location.search);
    const was = lastFocus;
    const toggled = place === lastPlace && now !== was;
    lastPlace = place;
    lastFocus = now;
    if (toggled) {
      announcement = now ? `${title} table, focus view` : `${title}, whole page`;
      if (!now && was) {
        // A frame on: the link is drawn again once the table lets the page go.
        void tick().then(() =>
          requestAnimationFrame(() =>
            document
              .querySelector<HTMLElement>(`[data-grid-id="${CSS.escape(was)}"] .tools a[href]`)
              ?.focus(),
          ),
        );
      }
      return;
    }

    void tick().then(() => {
      // A link from another page's band names the list it counts, and that
      // destination is where the reader asked to be. The heading is right only
      // when there is nowhere focusable to land.
      const hash = location.hash.slice(1);
      const candidate = hash ? document.getElementById(hash) : null;
      const destination = candidate?.matches(
        'a[href], button, input, select, textarea, summary, [tabindex]',
      )
        ? candidate
        : null;
      const heading =
        destination ?? document.getElementById('page-heading') ?? document.getElementById('main');
      heading?.focus();
      announcement = `${title}. Page loaded.`;
    });
  });

  // Into focus, the keyboard lands on the bar's name for the page, since the
  // page's own heading is hidden with its header. Run on the claim rather than
  // the navigation, because the bar exists only once the table has claimed.
  $effect(() => {
    if (!tableFocus.active) return;
    void tick().then(() => document.getElementById('focus-heading')?.focus());
  });
</script>

<a class="skip-link" href="#main">Skip to the main content</a>

{#if session.phase === 'booting'}
  <div class="boot" aria-busy="true">
    <Logo variant="lockup" size={96} label="" />
    <span class="sr-only">Loading Zoomies</span>
  </div>
{:else if session.phase === 'failed'}
  <main id="main" class="centred">
    <div class="brand"><Logo variant="lockup" size={80} label="" /></div>
    <ErrorState
      error={session.error}
      title="Cannot reach the Zoomies controller"
      description={session.error?.message ??
        'The controller did not answer. Check that the process is running and that this address is right.'}
      onretry={() => void session.boot()}
    />
  </main>
{:else if session.phase === 'bootstrap'}
  <!-- A page of its own, on the shared public frame, as sign-in is. -->
  <main id="main"><Bootstrap /></main>
{:else if (!authenticated || router.pathname === '/login') && !(router.route.bare && router.query.has('error'))}
  <!-- Not centred: the sign-in page is a layout of its own, the stage beside
       the form on the public frame, and it fills the window. -->
  <main id="main"><InstanceNotice showFence={false} /><Login /></main>
{:else if router.route.bare}
  <!-- A page that stands alone: the MCP consent screen. A refusal it shows
       needs nobody signed in, because the client's request was the problem,
       not the person reading it. -->
  <main id="main" class:centred={router.error || router.loading || !Page} tabindex="-1">
    {#if router.error}
      <ErrorState
        error={router.error}
        title="That page could not be loaded"
        description="The page's code did not download, and retrying did not help. Check your connection, then try again."
        onretry={() => location.reload()}
      />
    {:else if router.loading || !Page}
      <div class="bare-skeleton" aria-busy="true"><Skeleton height="320px" /></div>
    {:else}
      <Page />
    {/if}
  </main>
{:else if router.route.immersive}
  <!-- A page that is its own chrome: the command centre, watched from across a
       room. No navigation, top bar or footer, but the palette, the problems
       drawer and the shortcut sheet stay, and so do the shortcuts. Eli steps
       aside while it is full screen, since a wall has nobody to answer. -->
  <main id="main" tabindex="-1">
    {#if router.error}
      <div class="page">
        <ErrorState
          error={router.error}
          title="That page could not be loaded"
          description="The page's code did not download, and retrying did not help. Check your connection, then try again."
          onretry={() => location.reload()}
        />
      </div>
    {:else if router.loading || !Page}
      <div class="page" aria-busy="true">
        <Skeleton width="220px" height="1.75rem" />
        <Skeleton height="240px" />
      </div>
    {:else}
      <Page />
    {/if}
  </main>

  <CommandPalette bind:open={paletteOpen} />
  <ProblemsDrawer />
  {#if session.can('viewer') && !fullscreen.active}<EliWidget />{/if}
  <ShortcutSheet bind:open={shortcutsOpen} />
{:else}
  <!-- In a table's focus view the navigation, the top bar and the footer give
       way to the focus bar; the page under <main> is the same instance either
       way, and hides everything but its table (see app.css). -->
  <div class="app" class:focus={focusing} data-fullscreen={fullscreen.active}>
    {#if !focusing}<Nav menuOpen={navMenuOpen} onmore={() => (navMenuOpen = !navMenuOpen)} />{/if}
    <div class="column">
      <InstanceNotice />
      {#if focusing}
        <FocusBar />
      {:else}
        <TopBar onpalette={() => (paletteOpen = true)} onshortcuts={() => (shortcutsOpen = true)} />
      {/if}
      {#if session.visitor && router.pathname !== '/login' && !focusing}<VisitorNotice />{/if}
      <!-- The rows go on looking current while nothing arrives, on every page.
           The command centre says it itself. -->
      {#if stale}
        <p class="stale" role="status">
          {fleet.error ? 'The last refresh failed.' : 'Live updates are interrupted.'} What is shown may
          be out of date.
        </p>
      {/if}
      <main id="main" tabindex="-1">
        {#if session.visitor && hiddenFromVisitors(router.pathname)}
          <!-- No link leads here, but an address can be typed or kept, and the
               page would speak to a visitor as one of the people who run it. -->
          <div class="page">
            <PageHeader title={router.route.title} />
            <EmptyState
              icon={Lock}
              title="This is a public, read-only view"
              description="Sign in to open this page."
            >
              <Button onclick={signIn}>Sign in</Button>
            </EmptyState>
          </div>
        {:else if router.error}
          <div class="page">
            <ErrorState
              error={router.error}
              title="That page could not be loaded"
              description="The page's code did not download, and retrying did not help. Check your connection, then try again."
              onretry={() => location.reload()}
            />
          </div>
        {:else if router.loading || !Page}
          <div class="page" aria-busy="true">
            <Skeleton width="220px" height="1.75rem" />
            <div class="page-skeleton">
              <Skeleton height="88px" />
              <Skeleton height="88px" />
              <Skeleton height="88px" />
              <Skeleton height="88px" />
            </div>
            <Skeleton height="240px" />
          </div>
        {:else}
          <div class="page">
            <Page />
          </div>
        {/if}
      </main>
      {#if !focusing}<AppFooter />{/if}
    </div>
  </div>

  <NavMenu bind:open={navMenuOpen} />
  <CommandPalette bind:open={paletteOpen} />
  <ProblemsDrawer />
  <!-- As on the command centre: a table filling a wall has nobody to answer. -->
  {#if session.can('viewer') && !(focusing && fullscreen.active)}<EliWidget />{/if}
  <ShortcutSheet bind:open={shortcutsOpen} />
{/if}

<output id="route-announcer" class="sr-only" aria-live="polite">{announcement}</output>
<Toaster />

<style>
  .boot,
  .centred {
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: var(--z-space-3);
    min-height: 100vh;
    padding: var(--z-space-6);
  }
  /*
    The boot screen is usually gone within a frame or two, and a logo that
    flashes on and then straight off again is worse than no logo at all. So it
    waits out a third of a second and fades in only for the boots that are
    actually slow enough to be worth reassuring somebody about. Under
    reduced motion the durations collapse to 1ms with the rest of the tokens,
    which shows it immediately -- correct, and one less rule to keep in step.
  */
  .boot :global(.logo) {
    opacity: 0;
    animation: reveal var(--z-motion-slow) var(--z-ease) var(--z-motion-slow) forwards;
  }
  @keyframes reveal {
    to {
      opacity: 1;
    }
  }
  .bare-skeleton {
    width: 100%;
    max-width: var(--z-width-dialog-md);
  }
  .brand {
    margin-bottom: var(--z-space-2);
    color: var(--z-text);
  }
  .app {
    display: flex;
    align-items: flex-start;
    min-height: 100vh;
  }
  .column {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    min-height: 100vh;
  }
  .stale {
    margin: 0;
    padding: var(--z-space-2) var(--z-space-4);
    border-bottom: var(--z-border-width) solid var(--z-pending-border);
    background: var(--z-pending-subtle);
    color: var(--z-text);
    font-size: var(--z-text-sm);
  }
  main {
    flex: 1;
    min-width: 0;
  }
  main:focus {
    outline: none;
  }
  .page {
    max-width: var(--z-content-max);
    margin: 0 auto;
    padding: var(--z-space-6);
  }
  /*
    Focus: the window and never more. The bar keeps its height at the top and
    <main> takes the rest, so the table's frame can fill it and scroll inside
    itself while the bar and the pagination stay where they are.
  */
  .app.focus,
  .app.focus .column {
    height: 100dvh;
    min-height: 0;
  }
  .app.focus main {
    display: flex;
    flex-direction: column;
    min-height: 0;
    /* Only when the card's head leaves the rows too little room (a phone, a
       short window): otherwise the table's own frame is what scrolls. */
    overflow-y: auto;
    padding: var(--z-space-3) var(--z-space-4);
  }
  /* Full screen puts the assistant away, so its corner is free again. */
  .app.focus[data-fullscreen='true'] main {
    padding-bottom: var(--z-space-3);
  }
  .page-skeleton {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
    gap: var(--z-space-4);
    margin: var(--z-space-6) 0;
  }
  @media (max-width: 768px) {
    .app {
      flex-direction: column;
      /*
        The row becomes a column here, so `align-items: flex-start` stops
        meaning "the sidebar keeps its width" and starts meaning "the content
        column is as wide as its widest child". A 1150px grid, or a top-bar
        label a few pixels too long, then sizes the whole document and the
        phone scrolls sideways -- which the browser answers by zooming out
        until the toolbar and the row actions are too small to press.
      */
      align-items: stretch;
    }
    .page {
      /* The clearance for the fixed bottom navigation is the footer's job
         below this, so the page itself does not also reserve it and leave a
         hole between the content and the footer. */
      padding: var(--z-space-4) var(--z-space-3) var(--z-space-2);
    }
    .app.focus main {
      padding: var(--z-space-2);
    }
  }
</style>
