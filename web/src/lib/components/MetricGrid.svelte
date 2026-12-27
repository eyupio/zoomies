<script lang="ts">
  import Skeleton from './Skeleton.svelte';

  export interface Metric {
    label: string;
    value: string;
    detail: string;
    /** Neither line is known yet: each keeps its place, a line tall, and claims nothing. */
    loading?: boolean;
    href?: string;
    /**
     * Further places the figure can be opened, each its own link: the failures
     * behind a count, say. Set above the tile's own link, which covers the whole
     * tile, so that a click on one of these goes to it and not to the tile's.
     */
    links?: { text: string; href: string }[];
    progress?: number | null;
    tone?: 'neutral' | 'success' | 'danger' | 'warning' | 'accent' | 'busy';
  }
  /**
   * `strip` is the figures as one row of a single card, each a label, a number and one
   * line of detail (the whole of it in the title), for a page whose list is what it is
   * for and whose figures are context.
   */
  let {
    items,
    compact = false,
    strip = false,
  }: { items: Metric[]; compact?: boolean; strip?: boolean } = $props();
</script>

<dl class="metrics" class:compact class:strip>
  {#each items as item (item.label)}
    <div class="metric" data-tone={item.tone ?? 'neutral'}>
      <dt>
        {#if item.href}<a
            href={item.href}
            aria-label={item.loading
              ? `${item.label}: loading`
              : `${item.label}: ${item.value}. ${item.detail}`}
            >{item.label}<span aria-hidden="true">↗</span></a
          >{:else}{item.label}{/if}
      </dt>
      <dd class="value">
        {#if item.loading}<Skeleton width="4rem" height="1lh" />{:else}{item.value}{/if}
      </dd>
      <!-- A second description of the same term. Only dt and dd may sit in a
           definition list's groups: the detail used to be a bare paragraph and
           the meter a bare div, and a screen reader lost the pairing. -->
      <dd class="detail">
        {#if item.loading}<Skeleton width="6rem" height="1lh" />{:else}{item.detail}{/if}
        {#if item.links?.length}<ul class="links">
            {#each item.links as link (link.href)}<li>
                <a href={link.href}>{link.text}</a>
              </li>{/each}
          </ul>{/if}
        {#if item.progress != null}<div class="meter" aria-hidden="true">
            <span style:width={`${Math.min(100, Math.max(0, item.progress))}%`}></span>
          </div>{/if}
      </dd>
    </div>
  {/each}
</dl>

<style>
  .metrics {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(155px, 1fr));
    gap: var(--z-space-3);
    margin: 0 0 var(--z-space-5);
  }
  .metrics.compact {
    grid-template-columns: repeat(auto-fit, minmax(120px, 1fr));
    gap: var(--z-space-2);
    margin-bottom: 0;
  }
  .metrics.compact .metric {
    padding: var(--z-space-3);
  }
  .metrics.compact .value {
    margin: var(--z-space-1) 0;
    font-size: var(--z-text-xl);
  }
  .metrics.compact .detail {
    font-size: var(--z-text-2xs);
    line-height: var(--z-leading-2xs);
  }
  .metrics.strip {
    display: flex;
    flex-wrap: wrap;
    gap: 0;
    margin-bottom: var(--z-space-4);
    border: var(--z-border-width) solid var(--z-border);
    border-radius: var(--z-radius-xl);
    background: var(--z-surface);
    overflow: hidden;
  }
  .metrics.strip .metric {
    flex: 1 1 11rem;
    padding: var(--z-space-3) var(--z-space-4);
    border: 0;
    border-radius: 0;
    background: none;
    box-shadow: inset var(--z-border-width) 0 0 var(--z-border);
  }
  .metrics.strip .value {
    margin: var(--z-space-1) 0;
    font-size: var(--z-text-xl);
  }
  .metrics.strip .detail {
    font-size: var(--z-text-xs);
  }
  .metrics.strip .metric:has(a):hover {
    background: var(--z-surface-hover);
  }
  /* On a phone a figure of the strip is one line, its name and then the figure,
     two to a row, with a line between the rows: the strip is context for the
     list under it, and at full size six figures were half a screen of it. */
  @media (max-width: 768px) {
    .metrics.strip .metric {
      flex: 1 1 40%;
      display: flex;
      flex-wrap: wrap;
      align-items: center;
      justify-content: space-between;
      gap: 0 var(--z-space-2);
      padding: var(--z-space-2) var(--z-space-3);
      box-shadow:
        inset var(--z-border-width) 0 0 var(--z-border),
        inset 0 var(--z-border-width) 0 var(--z-border);
    }
    .metrics.strip dt {
      flex: 1 1 0;
      min-width: 0;
    }
    .metrics.strip .value {
      margin: 0;
      font-size: var(--z-text-base);
      white-space: nowrap;
    }
    .metrics.strip .detail {
      flex: 0 0 100%;
    }
    .metrics.strip dt a {
      justify-content: flex-start;
    }
  }
  .metric {
    position: relative;
    min-width: 0;
    padding: var(--z-space-4);
    border: var(--z-border-width) solid var(--z-border);
    border-radius: var(--z-radius-xl);
    background: var(--z-surface);
  }
  dt {
    font-size: var(--z-text-xs);
    color: var(--z-text-muted);
  }
  dd {
    margin: 0;
  }
  .value {
    margin: var(--z-space-2) 0;
    font-size: var(--z-text-2xl);
    font-weight: var(--z-weight-semibold);
    font-variant-numeric: tabular-nums;
    letter-spacing: var(--z-tracking-tight);
  }
  .detail {
    color: var(--z-text-muted);
    font-size: var(--z-text-xs);
  }
  [data-tone='success'] .value {
    color: var(--z-idle);
  }
  [data-tone='danger'] .value {
    color: var(--z-danger);
  }
  [data-tone='warning'] .value {
    color: var(--z-pending);
  }
  a {
    color: inherit;
    text-decoration: none;
    display: flex;
    justify-content: space-between;
    gap: var(--z-space-2);
  }
  a::after {
    content: '';
    position: absolute;
    inset: 0;
    border-radius: var(--z-radius-xl);
  }
  .links {
    margin: var(--z-space-2) 0 0;
    padding: 0;
    list-style: none;
  }
  /* Above the tile's stretched link, or the tile's own would take the click. */
  .links a {
    position: relative;
    display: inline;
    color: var(--z-accent);
    text-decoration: underline;
  }
  .links a::after {
    content: none;
  }
  .metric:has(a):hover {
    border-color: var(--z-accent-border);
    background: var(--z-surface-hover);
  }
  .metric:focus-within {
    outline: 2px solid var(--z-accent);
    outline-offset: 2px;
  }
  [data-tone='accent'] .value {
    color: var(--z-accent);
  }
  [data-tone='busy'] .value {
    color: var(--z-busy);
  }
  .meter {
    height: var(--z-space-1);
    background: var(--z-surface-sunken);
    border-radius: var(--z-radius-full);
    overflow: hidden;
    margin-top: var(--z-space-3);
  }
  .meter span {
    display: block;
    height: 100%;
    background: var(--z-accent);
  }
</style>
