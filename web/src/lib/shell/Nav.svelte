<!--
  The persistent navigation: a left sidebar on a desktop, a bar along the
  bottom edge on a phone.

  The order is fixed and matches docs/ui-guidelines.md, because muscle memory is
  the whole point of a persistent nav. On a desktop the twelve entries are
  listed under four headings -- what the fleet is doing, where it runs, how it
  is joined to GitHub, who looks after it -- so an entry is found by its
  neighbourhood rather than read for from the top; the last group is pinned to
  the foot, beside the collapse control, so Settings is always in the same
  place however tall the window. Collapsed, the headings become hairlines and
  the neighbourhoods stay where they were. The `g` shortcut letter is shown
  beside each entry so the keyboard route is discoverable rather than folklore.

  Expanded, the foot also says which controller build the page is talking to --
  the release tag, or the commit for a build from main -- because a bug report
  needs it and this is the one piece of chrome that never scrolls away.
  Collapsed, it stays in the toggle's tooltip rather than being dropped.

  Expanded, the foot also carries the same two outbound links AppFooter.svelte
  puts below the page -- documentation and source -- because that footer
  scrolls out of view with a tall page and this is the one piece of chrome
  that never does. Collapsed, they fold away: there is no room for a second
  row of icons beside the toggle at 56px wide.

  A phone gets a different component rather than the same one squeezed. Ten
  icon-only targets across a 412px screen were 40px apart and told apart only by
  a glyph, so the bar carries the four sections a fleet is watched with, each
  under its own word, and a "More" button opens a sheet holding all twelve.
  That is also why the collapsed state is a desktop idea only: a bar along the
  bottom has nothing to collapse, and the pref leaking into it was what made the
  bar 56px wide with every entry piled into the corner.
-->
<script lang="ts">
  import { BookOpen, Menu, PanelLeftClose, PanelLeftOpen } from '@lucide/svelte';
  import { DOCS_URL, REPO_URL } from '../links';
  import { router } from '../router';
  import { prefs } from '../state/prefs.svelte';
  import { viewport } from '../state/viewport.svelte';
  import GithubMark from '../icons/GithubMark.svelte';
  import IconButton from '../components/IconButton.svelte';
  import Logo from '../components/Logo.svelte';
  import Tooltip from '../components/Tooltip.svelte';
  import { isCurrentSection, navGroupsFor, sectionsFor } from './sections';
  import { buildLabel } from './build';
  import { session } from '../state/session.svelte';
  import BuildTag from './BuildTag.svelte';
  import type { NavItem } from './sections';

  interface Props {
    /** Whether the phone's menu is open, for the More button's state. */
    menuOpen?: boolean;
    onmore?: () => void;
  }

  let { menuOpen = false, onmore }: Props = $props();

  const phone = $derived(viewport.phone);
  const collapsed = $derived(prefs.navCollapsed && !phone);
  const primary = $derived(sectionsFor(session.visitor).filter((item) => item.primary));
  const groups = $derived(navGroupsFor(session.visitor));
  const build = $derived(buildLabel(session.meta));

  function isCurrent(path: string): boolean {
    return isCurrentSection(path, router.pathname);
  }

  /**
   * Whether the page being looked at is one of the eight the bar does not
   * carry. The bar would otherwise show nothing marked at all on those pages,
   * and a navigation that cannot say where you are is not doing its job.
   */
  const inMenu = $derived(phone && !primary.some((item) => isCurrent(item.path)));

  /**
   * Bring the entry for this page out from under the pinned group on a short window.
   * Only the column's own scroll: scrollIntoView would move the page as well.
   */
  let column = $state<HTMLElement>();
  $effect(() => {
    void router.pathname;
    void collapsed;
    const link = column?.querySelector<HTMLElement>('.group:not(.pinned) a.current');
    if (!column || !link) return;
    const pinned = column.querySelector('.pinned')?.getBoundingClientRect().height ?? 0;
    const box = column.getBoundingClientRect();
    const at = link.getBoundingClientRect();
    if (at.top < box.top) column.scrollTop += at.top - box.top;
    else column.scrollTop += Math.max(0, at.bottom - (box.bottom - pinned));
  });
</script>

{#snippet entry(item: NavItem)}
  {@const current = isCurrent(item.path)}
  <li>
    <!--
      The bubble clears the rail rather than the entry, which is inset in it, and
      says the page's one-sentence purpose with the keys that go there. Collapsed
      the rail shows an icon and nothing else, so the page's name is the heading;
      expanded the name is already on show.
    -->
    <Tooltip
      bare
      title={collapsed ? item.label : undefined}
      text={item.hint}
      keys={phone ? undefined : ['g', item.key]}
      placement={phone ? 'top' : 'right'}
      edge=".nav"
    >
      <a href={item.path} aria-current={current ? 'page' : undefined} class:current>
        <item.icon size={phone ? 18 : 16} aria-hidden="true" />
        {#if collapsed}
          <span class="sr-only">{item.label}</span>
        {:else}
          <span class="label">{item.label}</span>
          {#if !phone}<kbd aria-hidden="true">g {item.key}</kbd>{/if}
        {/if}
      </a>
    </Tooltip>
  </li>
{/snippet}

<nav class="nav" class:collapsed class:phone aria-label="Sections">
  {#if phone}
    <ul>
      {#each primary as item (item.path)}
        {@render entry(item)}
      {/each}
      <li>
        <!--
          A button, not a link: it opens the menu over this page rather than
          going anywhere, and it says so to a screen reader.
        -->
        <button
          type="button"
          class="more"
          class:current={menuOpen || inMenu}
          aria-current={inMenu ? 'true' : undefined}
          aria-haspopup="dialog"
          aria-expanded={menuOpen}
          onclick={() => onmore?.()}
        >
          <Menu size={18} aria-hidden="true" />
          <span class="label">More</span>
        </button>
      </li>
    </ul>
  {:else}
    <div class="brand">
      <a href="/" class="mark" aria-label="Zoomies, go to the overview">
        <!-- The product's name is the artwork's own lettering, as on the public pages'
             header, and not set in Inter beside the mark. -->
        <Logo variant={collapsed ? 'mark' : 'full'} size={32} label="" />
      </a>
      {#if !collapsed}
        <p class="descriptor">Self-hosted Git runners</p>
      {/if}
    </div>

    <div class="groups" bind:this={column}>
      {#each groups as group, i (group.label ?? 'top')}
        <div class="group" class:pinned={group.label === 'Administration'}>
          {#if group.label}
            <!--
              The heading stays in the tree when the sidebar is collapsed, as
              the entries' own labels do, so a screen reader still hears which
              neighbourhood a link is in; sighted readers get the hairline.
            -->
            <p class="group-label" class:sr-only={collapsed} id="nav-group-{i}">{group.label}</p>
            {#if collapsed}<span class="rule" aria-hidden="true"></span>{/if}
          {/if}
          <ul aria-labelledby={group.label ? `nav-group-${i}` : undefined}>
            {#each group.items as item (item.path)}
              {@render entry(item)}
            {/each}
          </ul>
        </div>
      {/each}
    </div>

    {#if !collapsed}
      <div class="build"><BuildTag /></div>
    {/if}
    <div class="foot">
      {#if !collapsed}
        <div class="foot-links">
          <IconButton
            icon={BookOpen}
            label="Documentation"
            help="Open the Zoomies documentation in a new tab."
            size="sm"
            href={DOCS_URL}
            newTab
            placement="top"
          />
          <IconButton
            icon={GithubMark}
            label="Source on GitHub"
            help="Browse the Zoomies source code on GitHub, in a new tab."
            size="sm"
            href={REPO_URL}
            newTab
            placement="top"
          />
        </div>
      {/if}
      <!--
        The build is said here, not in the name, when collapsed: the rail has no
        room to show it, and a bug report needs it.
      -->
      <IconButton
        icon={collapsed ? PanelLeftOpen : PanelLeftClose}
        label={collapsed ? 'Expand the navigation' : 'Collapse the navigation'}
        help={collapsed
          ? `Show the page names again.${build ? ` Controller build: ${build.kind} ${build.name}.` : ''}`
          : 'Keep only the icons, to give the page more room.'}
        size="sm"
        placement={collapsed ? 'right' : 'top'}
        edge={collapsed ? '.nav' : undefined}
        onclick={() => prefs.toggleNav()}
      />
    </div>
  {/if}
</nav>

<style>
  .nav {
    position: sticky;
    top: 0;
    display: flex;
    flex-direction: column;
    width: var(--z-nav-width);
    height: 100vh;
    padding: var(--z-space-3);
    border-right: var(--z-border-width) solid var(--z-border);
    background: var(--z-surface-sunken);
    z-index: var(--z-layer-nav);
    transition: width var(--z-motion-base) var(--z-ease);
  }
  .nav.collapsed {
    width: var(--z-nav-width-collapsed);
    padding-inline: var(--z-space-2);
  }
  /*
    The masthead is too small for the detailed dog artwork to read cleanly, so
    it uses the paw/swish shorthand at 32px, with the artwork's own wordmark
    beside it when the sidebar is open.
  */
  .brand {
    padding: var(--z-space-2) var(--z-space-2) var(--z-space-3);
    margin-bottom: var(--z-space-2);
    border-bottom: var(--z-border-width) solid var(--z-border);
  }
  .collapsed .brand {
    display: flex;
    justify-content: center;
    padding-inline: 0;
  }
  .mark {
    display: inline-flex;
    align-items: center;
    color: var(--z-text);
    text-decoration: none;
    border-radius: var(--z-radius-md);
  }
  .mark:hover {
    /* The mark is fixed artwork; the text carries the hover state. */
    color: var(--z-accent);
  }
  /*
    Set in Inter, not taken from the artwork: the descriptor line inside the
    full logo is not separated or cropped for compact UI.
  */
  .descriptor {
    margin: var(--z-space-2) 0 0;
    font-size: var(--z-text-xs);
    line-height: 1.4;
    font-weight: var(--z-weight-medium);
    color: var(--z-text-subtle);
  }
  /*
    The groups take the height between the masthead and the foot, and the
    last of them stays at the bottom. A window too short for all of them
    scrolls this column rather than pushing the collapse control off screen,
    and the last group stays put over it: Settings and Audit are what somebody
    goes looking for, and on a common laptop they were below the fold of a
    column that does not look as though it scrolls.
  */
  .groups {
    flex: 1;
    display: flex;
    flex-direction: column;
    gap: var(--z-space-2);
    min-height: 0;
    overflow-y: auto;
    /* An entry reached with Tab stops above the pinned group, not under it. */
    scroll-padding-block-end: calc(var(--z-space-8) * 3 + var(--z-space-4));
  }
  .group.pinned {
    position: sticky;
    bottom: 0;
    margin-top: auto;
    background: var(--z-surface-sunken);
  }
  /* The entries scroll under it, and without an edge the last ones looked absent.
     Collapsed, the group's own hairline is that edge. */
  .nav:not(.collapsed) .group.pinned {
    border-top: var(--z-border-width) solid var(--z-border);
  }
  .group-label {
    margin: 0;
    padding: var(--z-space-3) var(--z-space-2) var(--z-space-1);
    font-size: var(--z-text-xs);
    line-height: var(--z-leading-xs);
    font-weight: var(--z-weight-medium);
    color: var(--z-text-subtle);
  }
  .rule {
    display: block;
    height: var(--z-border-width);
    margin: var(--z-space-2) var(--z-space-1);
    background: var(--z-border);
  }
  ul {
    display: flex;
    flex-direction: column;
    gap: var(--z-nudge-2);
    margin: 0;
    padding: 0;
    list-style: none;
  }
  a,
  .more {
    display: flex;
    align-items: center;
    gap: var(--z-space-3);
    width: 100%;
    height: var(--z-space-8);
    padding: 0 var(--z-space-2);
    border: 0;
    border-radius: var(--z-radius-md);
    background: none;
    color: var(--z-text-muted);
    text-decoration: none;
    font-family: inherit;
    font-size: var(--z-text-sm);
    font-weight: var(--z-weight-medium);
    cursor: pointer;
    transition:
      background-color var(--z-motion-fast) var(--z-ease),
      color var(--z-motion-fast) var(--z-ease);
  }
  .collapsed a {
    justify-content: center;
    padding: 0;
  }
  a:hover,
  .more:hover {
    background: var(--z-surface-hover);
    color: var(--z-text);
  }
  /* The page you are on is raised off the column and carries the brand's rail,
     and it is bold: the rail is for the eye, and the weight is for anyone it
     does not reach. */
  a.current,
  .more.current {
    background: var(--z-surface-raised);
    box-shadow:
      inset var(--z-border-width-thick) 0 0 var(--z-brand-runner-blue),
      var(--z-shadow-sm);
    color: var(--z-text);
    font-weight: var(--z-weight-semibold);
  }
  .label {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  kbd {
    font-family: var(--z-font-mono);
    font-size: var(--z-text-2xs);
    color: var(--z-text-subtle);
    opacity: 0;
    transition: opacity var(--z-motion-fast) var(--z-ease);
  }
  a:hover kbd,
  a:focus-visible kbd {
    opacity: 1;
  }
  .build {
    padding: var(--z-space-2) var(--z-space-2) 0;
  }
  .foot {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding-top: var(--z-space-2);
  }
  .collapsed .foot {
    justify-content: center;
  }
  .foot-links {
    display: flex;
    gap: var(--z-space-1);
  }
  /*
    The phone bar. Every selector here names `.phone` as well, so that a rule
    of the sidebar's that happens to be written against two classes cannot
    outrank the layout it is meant to replace -- a media query adds no
    specificity of its own, and that is exactly how `.nav.collapsed`'s 56px
    used to win here.
  */
  @media (max-width: 768px) {
    .nav.phone {
      position: fixed;
      inset-block: auto 0;
      inset-inline: 0 auto;
      flex-direction: row;
      align-items: center;
      /* The window, not the document: see --z-window-width. A page that
         overflows sideways used to spread these five entries across its whole
         width, leaving half the bar off the screen. */
      width: var(--z-window-width);
      height: auto;
      /* Keep the labels above iOS home indicators and Android gesture bars.
         Some Android browsers report a zero environment inset, so the shared
         token includes a small floor. */
      padding: var(--z-space-1) var(--z-space-1) calc(var(--z-space-1) + var(--z-safe-bottom));
      border-right: 0;
      border-top: var(--z-border-width) solid var(--z-border);
    }
    .phone ul {
      flex-direction: row;
      gap: var(--z-nudge-2);
      width: 100%;
    }
    /*
      Equal shares of the width, and no more: the entries are what an operator
      aims a thumb at, so they are the same size as each other whatever their
      word is, and a long one ellipses rather than stealing room from its
      neighbours.
    */
    .phone li {
      flex: 1 1 0;
      min-width: 0;
    }
    /*
      Centred, both ways. Without this the icon sat against the top edge of the
      highlight pill and the rest of the pill was empty space below it.
    */
    .phone a,
    .phone .more {
      flex-direction: column;
      justify-content: center;
      gap: var(--z-nudge-2);
      height: var(--z-space-12);
      padding: 0 var(--z-nudge-2);
    }
    /*
      The word under the icon, rather than the visually-hidden label the
      collapsed sidebar uses. Five entries fit their names across a phone,
      and a named target is one an operator can hit without learning a glyph.
    */
    /* A bar has no side to put a rail on: the rail goes along the top. */
    .phone a.current,
    .phone .more.current {
      box-shadow: inset 0 var(--z-border-width-thick) 0 var(--z-brand-runner-blue);
    }
    .phone .label {
      flex: none;
      max-width: 100%;
      font-size: var(--z-text-2xs);
      line-height: 1;
    }
  }
</style>
