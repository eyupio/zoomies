<!--
  Wraps any identifier. Announces "copied" once, politely, then goes quiet.
-->
<script lang="ts">
  import { Check, Copy } from '@lucide/svelte';
  import { onDestroy } from 'svelte';
  import { toasts } from '../state/toasts.svelte';
  import Tooltip from './Tooltip.svelte';

  interface Props {
    value: string;
    /** What is being copied, for the accessible name: "Copy runner ID". */
    label?: string;
    size?: 'sm' | 'md';
    /** Show the value next to the button, monospaced. */
    showValue?: boolean;
    /**
     * Print the label on the button as well as naming it. The icon alone is
     * right beside an ID in a dense row; where copying is the whole point of
     * the screen -- a command to paste on another machine -- it needs words.
     */
    showLabel?: boolean;
    class?: string;
  }

  let {
    value,
    label = 'Copy',
    size = 'sm',
    showValue = false,
    showLabel = false,
    class: className = '',
  }: Props = $props();

  let copied = $state(false);
  let timer: ReturnType<typeof setTimeout> | null = null;

  onDestroy(() => {
    if (timer) clearTimeout(timer);
  });

  async function copy(): Promise<void> {
    if (timer) clearTimeout(timer);
    try {
      await navigator.clipboard.writeText(value);
      copied = true;
    } catch {
      copied = false;
      toasts.error(
        'Could not copy to the clipboard',
        window.isSecureContext
          ? 'Your browser did not allow clipboard access. Select the text and copy it manually.'
          : 'Copying needs HTTPS or localhost. Select the text and copy it manually.',
      );
    }
    timer = setTimeout(() => {
      copied = false;
    }, 2000);
  }
</script>

<span class="copy {className}">
  <!-- The whole value, for when the ellipsis has cut it short. -->
  {#if showValue}<Tooltip bare text={value}><code class="value">{value}</code></Tooltip>{/if}
  <!-- Labelled, the button already says what it does; an icon alone is named by the heading. -->
  <Tooltip bare title={showLabel ? undefined : label}>
    <button
      type="button"
      class="btn {size}"
      class:labelled={showLabel}
      aria-label={copied ? `${label}: copied` : label}
      onclick={copy}
    >
      {#if copied}
        <Check size={size === 'sm' ? 12 : 14} aria-hidden="true" />
      {:else}
        <Copy size={size === 'sm' ? 12 : 14} aria-hidden="true" />
      {/if}
      {#if showLabel}<span class="text">{copied ? 'Copied' : label}</span>{/if}
    </button>
  </Tooltip>
  <span class="sr-only" aria-live="polite">
    {#if copied}Copied to the clipboard{/if}
  </span>
</span>

<style>
  /*
    min-width: 0 on both, or the ellipsis below never fires. A flex item's floor
    is its content, and this one is a flex item of whatever row it sits in, so
    a long path made its own container as wide as the path -- and a phone,
    scroll sideways -- however carefully the row above it let itself shrink.
    The full text is in the tooltip for anybody the ellipsis cut short.
  */
  .copy {
    display: inline-flex;
    align-items: center;
    gap: var(--z-space-1);
    min-width: 0;
    max-width: 100%;
  }
  .value {
    min-width: 0;
    font-family: var(--z-font-mono);
    font-size: var(--z-text-xs);
    color: var(--z-text-muted);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    border: 0;
    /* Copy remains a control even when it sits inside a value. */
    border-radius: var(--z-radius-md);
    background: transparent;
    color: var(--z-text-subtle);
    cursor: pointer;
    transition: color var(--z-motion-fast) var(--z-ease);
  }
  .sm {
    width: var(--z-space-5);
    height: var(--z-space-5);
  }
  .md {
    width: var(--z-space-6);
    height: var(--z-space-6);
  }
  .btn:hover {
    color: var(--z-text);
    background: var(--z-surface-hover);
  }
  .labelled {
    width: auto;
    height: auto;
    gap: var(--z-space-2);
    padding: var(--z-space-2) var(--z-space-3);
    border: var(--z-border-width) solid var(--z-border-strong);
    background: var(--z-surface);
    color: var(--z-text);
    font-size: var(--z-text-sm);
    font-weight: var(--z-weight-medium);
    white-space: nowrap;
  }
  .labelled.sm {
    padding: var(--z-space-1) var(--z-space-2);
    font-size: var(--z-text-xs);
  }
  /* An icon beside a value stands in a line of words, so it keeps its size on a phone
     and takes a fingertip's room around it. */
  @media (max-width: 768px) {
    .btn {
      position: relative;
      flex: none;
    }
    .btn:not(.labelled)::after {
      content: '';
      position: absolute;
      top: 50%;
      left: 50%;
      width: var(--z-control-touch);
      height: var(--z-control-touch);
      transform: translate(-50%, -50%);
    }
    .labelled {
      height: var(--z-control-touch);
    }
  }
</style>
