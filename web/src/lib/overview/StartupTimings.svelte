<script lang="ts">
  import MetricGrid from '$lib/components/MetricGrid.svelte';
  import { fleet } from '$lib/state/fleet.svelte';
  import { describeWindow, formatDuration } from '$lib/format';

  const stats = $derived(fleet.stats);
  const tile = (label: string, p50?: number, p95?: number) => ({
    label,
    value: formatDuration(p50 || undefined),
    detail: `p95 ${formatDuration(p50 ? p95 : undefined)}`,
    href: '/runners',
  });
</script>

<div class="timings">
  <MetricGrid
    compact
    items={[
      tile('Runner startup p50', stats?.p50_startup_ms, stats?.p95_startup_ms),
      tile('Registration p50', stats?.p50_registration_ms, stats?.p95_registration_ms),
    ]}
  />
</div>
<p>Measured over the last {describeWindow(stats?.window) || 'hour'} for this fleet.</p>

<style>
  /* Inside the disclosure's card, so not the page's corner. */
  .timings :global(.metric) {
    border-radius: var(--z-radius-md);
  }
  p {
    margin: var(--z-space-2) 0 0;
    color: var(--z-text-muted);
    font-size: var(--z-text-xs);
  }
</style>
