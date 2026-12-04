<script lang="ts">
  import { requestHostImageHousekeeping } from '$lib/api/client';
  import type { Host } from '$lib/api/types';
  import Button from '$lib/components/Button.svelte';
  import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';
  import Panel from '$lib/components/Panel.svelte';
  import { pluralise } from '$lib/format';
  import { fleet } from '$lib/state/fleet.svelte';
  import { toasts } from '$lib/state/toasts.svelte';

  let { host }: { host: Host } = $props();
  let open = $state(false);
  let sending = $state(false);
  const status = $derived(host.image_housekeeping);

  async function request(): Promise<boolean> {
    const id = host.id;
    if (!id) return false;
    sending = true;
    try {
      const updated = await requestHostImageHousekeeping(id);
      const current = fleet.hosts.find((h) => h.id === id)?.image_housekeeping;
      if (
        !current ||
        !updated.image_housekeeping ||
        current.requested_at < updated.image_housekeeping.requested_at ||
        (current.requested_at === updated.image_housekeeping.requested_at &&
          current.state === 'queued')
      ) {
        fleet.ingestHosts([updated]);
      }
      return true;
    } catch (cause) {
      toasts.fromError(cause, 'Could not request image housekeeping');
      return false;
    } finally {
      sending = false;
    }
  }
</script>

<Panel title="Docker images">
  <div class="housekeeping">
    <Button
      variant="secondary"
      onclick={() => (open = true)}
      disabled={!host.healthy || host.incompatible || sending || status?.state === 'queued'}
    >
      Run image housekeeping
    </Button>
    {#if status}
      <p role="status">
        {#if status.state === 'queued'}
          Waiting for the agent to finish.
        {:else if status.state === 'done'}
          Removed {pluralise(status.images_removed, 'image')}.
        {:else}
          Image housekeeping did not complete.
          {#if status.images_removed > 0}
            Removed {pluralise(status.images_removed, 'image')} before stopping.
          {/if}
          Check the agent log for details.
        {/if}
      </p>
    {:else if !host.healthy}
      <p>Reconnect the host to run housekeeping.</p>
    {/if}
  </div>
</Panel>

<ConfirmDialog
  bind:open
  title="Run image housekeeping"
  description={`Remove old unused Zoomies runner images from ${host.name || host.id}. Images used by pools or containers are kept, along with the two newest releases per variant.`}
  confirmLabel="Run housekeeping"
  tone="default"
  onconfirm={request}
/>

<style>
  .housekeeping {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--z-space-3);
  }
  p {
    margin: 0;
    color: var(--z-text-muted);
  }
</style>
