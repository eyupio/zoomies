<!--
  The GitHub mark. Lucide dropped brand icons, so this is the octocat
  silhouette drawn as a filled glyph rather than Lucide's stroked style --
  the shape is not ours to redraw, only to size and colour like the icons
  beside it.
-->
<script lang="ts">
  import type { LucideProps } from '@lucide/svelte';

  // Named props rather than {...rest} keep /status out of Svelte's attribute-spread runtime.
  let { size = 24, class: className, 'aria-hidden': ariaHidden }: LucideProps = $props();
</script>

<svg
  width={size}
  height={size}
  class={className}
  aria-hidden={ariaHidden}
  viewBox="0 0 24 24"
  fill="currentColor"
>
  <path
    d="M12 .297c-6.63 0-12 5.373-12 12 0 5.303 3.438 9.8 8.205 11.385.6.113.82-.258.82-.577 0-.285-.01-1.04-.015-2.04-3.338.724-4.042-1.61-4.042-1.61-.546-1.385-1.333-1.755-1.333-1.755-1.089-.745.083-.729.083-.729 1.205.084 1.84 1.237 1.84 1.237 1.07 1.834 2.807 1.304 3.492.997.107-.775.418-1.305.762-1.605-2.665-.303-5.466-1.332-5.466-5.93 0-1.31.465-2.38 1.235-3.22-.135-.303-.54-1.523.105-3.176 0 0 1.005-.322 3.3 1.23.96-.267 1.98-.399 3-.405 1.02.006 2.04.138 3 .405 2.28-1.552 3.285-1.23 3.285-1.23.645 1.653.24 2.873.12 3.176.765.84 1.23 1.91 1.23 3.22 0 4.61-2.805 5.625-5.475 5.92.42.36.81 1.096.81 2.22 0 1.606-.015 2.896-.015 3.286 0 .315.21.69.825.57C20.565 22.092 24 17.592 24 12.297c0-6.627-5.373-12-12-12"
  />
</svg>
