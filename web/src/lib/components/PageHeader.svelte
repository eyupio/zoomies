<!--
  The top of every page.

  It owns the `<h1>` that route navigation moves focus to, so a keyboard user
  lands on the page name rather than back at the top of the navigation.

  It also owns where refresh lives. A page that can be fetched again passes
  `onrefresh`, and the control appears in the same place on every one of them --
  first in the actions row, ahead of whatever this page's own actions are. That
  uniformity is the point: the gesture is worth nothing if it has to be found.

  A phone's first screen belongs to the rows, so there the header is one line
  where it can be: the name with its actions beside it, refresh as its icon, no
  section above the name (the top bar and the navigation both say where this
  is), and a description cut to a line that Read more opens.
-->
<script lang="ts">
  import type { Snippet } from 'svelte';
  import { ChevronRight } from '@lucide/svelte';
  import { router } from '../router';
  import { SECTIONS, isCurrentSection } from '../shell/sections';
  import type { RefreshHandler } from '../state/refresh.svelte';
  import RefreshButton from './RefreshButton.svelte';

  export interface Crumb {
    label: string;
    href?: string;
  }

  interface Props {
    title: string;
    subtitle?: string;
    breadcrumb?: readonly Crumb[];
    /** Status badges and counts, under the title. */
    meta?: Snippet;
    /**
     * What this page does when it is asked to refresh. Renders the refresh
     * button and becomes what the `R` shortcut does while the page is open.
     * Pages with nothing to fetch -- a wizard, the not-found page -- omit it
     * and get no button.
     */
    onrefresh?: RefreshHandler;
    /** The primary action, and any secondary ones beside it. */
    children?: Snippet;
    class?: string;
  }

  let {
    title,
    subtitle,
    breadcrumb,
    meta,
    onrefresh,
    children,
    class: className = '',
  }: Props = $props();

  /**
   * The sidebar's heading for the page this is, so a page says where it lives
   * above its own name as the portal's do. It is drawn from a data attribute and
   * not written into the page, so it is neither a second heading nor a string the
   * page's own text can collide with. The Overview stands alone and has none.
   */
  const section = $derived(SECTIONS.find((s) => isCurrentSection(s.path, router.pathname))?.group);

  /*
    A phone gives the description one line. Read more is offered only when that
    line does not hold all of it: a control that opens nothing is worse than none.
    It is not called More, which is the name of the phone's navigation button.
  */
  let about = $state<HTMLElement>();
  let clipped = $state(false);
  let whole = $state(false);
  $effect(() => {
    const line = about;
    if (!line) return;
    const watch = new ResizeObserver(() => (clipped = line.scrollWidth > line.clientWidth));
    watch.observe(line);
    return () => watch.disconnect();
  });
</script>

<header class="page-header {className}">
  {#if breadcrumb && breadcrumb.length > 0}
    <nav aria-label="Breadcrumb">
      <ol>
        {#each breadcrumb as crumb, i (crumb.label)}
          <li>
            {#if crumb.href}<a href={crumb.href}>{crumb.label}</a>{:else}<span>{crumb.label}</span
              >{/if}
            {#if i < breadcrumb.length - 1}
              <ChevronRight size={12} aria-hidden="true" />
            {/if}
          </li>
        {/each}
      </ol>
    </nav>
  {/if}
  <div class="row">
    <div class="titles" data-eyebrow={section}>
      <div class="name">
        <h1 id="page-heading" tabindex="-1">{title}</h1>
        <div class="rule" aria-hidden="true"></div>
      </div>
      {#if subtitle}
        <div class="about">
          <p class="subtitle" id="page-about" class:whole bind:this={about}>{subtitle}</p>
          {#if clipped || whole}
            <button
              type="button"
              class="more"
              aria-expanded={whole}
              aria-controls="page-about"
              onclick={() => (whole = !whole)}>{whole ? 'Read less' : 'Read more'}</button
            >
          {/if}
        </div>
      {/if}
      {#if meta}<div class="meta">{@render meta()}</div>{/if}
    </div>
    {#if onrefresh || children}
      <div class="actions">
        {#if onrefresh}<RefreshButton {onrefresh} class="refresh" />{/if}
        {#if children}{@render children()}{/if}
      </div>
    {/if}
  </div>
</header>

<style>
  .page-header {
    display: flex;
    flex-direction: column;
    gap: var(--z-space-2);
    margin-bottom: var(--z-space-6);
  }
  nav ol {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--z-space-1);
    margin: 0;
    padding: 0;
    list-style: none;
    font-size: var(--z-text-xs);
    color: var(--z-text-subtle);
  }
  /* A trail is made of names people chose (a repository, a pull request's number), and
     one with nowhere to break pushed a phone's whole page sideways. The labels wrap
     where they must, and the trail wraps between them. */
  nav li {
    display: inline-flex;
    align-items: center;
    gap: var(--z-space-1);
    min-width: 0;
    max-width: 100%;
    overflow-wrap: anywhere;
  }
  nav a {
    color: var(--z-text-muted);
    text-decoration: none;
  }
  nav a:hover {
    color: var(--z-accent);
    text-decoration: underline;
  }
  .row {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: var(--z-space-4);
    flex-wrap: wrap;
  }
  /* A width of its own to ask for, or a long description asks for the whole row and
     sends the buttons under it. */
  .titles {
    flex: 1 1 20rem;
    min-width: 0;
  }
  .titles[data-eyebrow]::before {
    content: attr(data-eyebrow);
    display: block;
    margin-bottom: var(--z-space-2);
    font-size: var(--z-text-xs);
    font-weight: var(--z-weight-medium);
    color: var(--z-text-muted);
  }
  h1 {
    margin: 0;
    font-size: var(--z-text-2xl);
    line-height: var(--z-leading-2xl);
    font-weight: var(--z-weight-medium);
    letter-spacing: var(--z-tracking-tight);
    color: var(--z-text);
    overflow-wrap: anywhere;
  }
  /* The brand's blue, short, under the name: the same mark the stage carries. */
  .rule {
    width: var(--z-space-10);
    height: var(--z-border-width-thick);
    margin-top: var(--z-space-2);
    background: var(--z-brand-runner-blue);
  }
  /*
    Route navigation moves focus here so a keyboard user lands on the page name
    rather than back at the top of the nav. That focus is programmatic, though,
    and drawing a ring around the title of every page the moment it loads reads
    as a rendering bug rather than as an affordance. :focus-visible would
    normally handle this, but a scripted .focus() on a tabindex="-1" element
    still matches it in Chromium, so the ring is suppressed explicitly. A
    keyboard user has not moved focus here themselves and is being told where
    they are by the live region instead.
  */
  h1:focus,
  h1:focus-visible {
    outline: none;
  }
  .subtitle {
    margin: var(--z-space-2) 0 0;
    max-width: var(--z-measure-prose);
    font-size: var(--z-text-base);
    line-height: var(--z-leading-base);
    color: var(--z-text-muted);
  }
  .meta {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: var(--z-space-2);
    margin-top: var(--z-space-3);
  }
  .actions {
    display: flex;
    align-items: center;
    /* Wraps rather than pushing the page out from under itself. The row above
       already drops this block onto its own line, but a button does not wrap
       its own label, so a detail page carrying five of them -- refresh,
       prewarm, disable, edit, delete -- asked for 538px inside a 412px phone
       and got it: the name was cut off mid-word, the cards were clipped on the
       left, and Delete sat off the right edge where it could not be pressed.
       The `width: 100%` below made the block wide without letting it wrap,
       which is why the breakpoint alone did not save it. */
    flex-wrap: wrap;
    gap: var(--z-space-2);
  }
  /* Only a phone cuts the description, so only a phone offers the rest of it. */
  .more {
    display: none;
  }
  @media (max-width: 768px) {
    .page-header {
      margin-bottom: var(--z-space-4);
    }
    /*
      The name and the actions share the first line when both fit, and the
      actions drop under the name when they do not: a detail page's five
      buttons, or a name somebody chose. The titles' own box is taken away so
      its children sit in the row with the actions, and are put in order here.
    */
    .row {
      align-items: center;
      gap: var(--z-space-2) var(--z-space-3);
    }
    .titles {
      display: contents;
    }
    .titles[data-eyebrow]::before {
      content: none;
    }
    .name {
      flex: 1 1 auto;
      min-width: 0;
    }
    .actions {
      order: 1;
      min-width: 0;
    }
    /* Refresh is its icon: the word is still its name, for whoever cannot see the icon. */
    .actions :global(.refresh .label) {
      position: absolute;
      width: 1px;
      height: 1px;
      overflow: hidden;
      clip-path: inset(50%);
      white-space: nowrap;
    }
    .about {
      order: 2;
      flex: 0 0 100%;
      display: flex;
      align-items: baseline;
      gap: var(--z-space-2);
      min-width: 0;
    }
    .subtitle {
      flex: 1 1 auto;
      min-width: 0;
      margin: 0;
    }
    .subtitle:not(.whole) {
      overflow: hidden;
      white-space: nowrap;
      text-overflow: ellipsis;
    }
    .more {
      display: block;
      flex: none;
      /* A fingertip's target without a taller line: the padding is taken back as margin. */
      margin: calc(var(--z-space-3) * -1) calc(var(--z-space-2) * -1);
      padding: var(--z-space-3) var(--z-space-2);
      border: 0;
      border-radius: var(--z-radius-sm);
      background: transparent;
      font: inherit;
      font-size: var(--z-text-base);
      font-weight: var(--z-weight-medium);
      color: var(--z-accent);
      cursor: pointer;
    }
    .more:focus-visible {
      outline: var(--z-focus-width) solid var(--z-focus-colour);
      outline-offset: calc(var(--z-space-2) * -1);
    }
    .meta {
      order: 3;
      flex: 0 0 100%;
      margin-top: 0;
    }
    h1 {
      font-size: var(--z-text-xl);
      line-height: var(--z-leading-xl);
    }
  }
</style>
