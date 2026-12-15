<script lang="ts">
  import type { Snippet } from 'svelte';
  import { getEliReadiness } from '$lib/api/client';
  import type { Job } from '$lib/api/types';
  import Button from '$lib/components/Button.svelte';
  import { session } from '$lib/state/session.svelte';
  import { eliCanRepairRun, targetHref, stageOf } from './workspace';

  let { job, children }: { job: Job; children?: Snippet<[number]> } = $props();
  let anchor: HTMLDivElement;
  let pull = $state(0);
  const repo = $derived(job.repo);
  const run = $derived(job.github_run_id);
  const eligible = $derived(
    session.can('operator') && !session.authDisabled && eliCanRepairRun(job),
  );

  // A collapsed Overview can stay mounted all day. Only check visible candidates.
  $effect(() => {
    pull = 0;
    if (!eligible || !repo || !run) return;
    const query = { repo, run_id: run };
    let visible = false;
    const observer = new IntersectionObserver(([entry]) => {
      visible = Boolean(entry?.isIntersecting);
      if (visible) void check();
    });
    let request: AbortController | undefined;
    async function check() {
      if (!visible || document.hidden) return;
      request?.abort();
      const current = new AbortController();
      request = current;
      const result = await getEliReadiness(query, current.signal).catch(() => null);
      if (!current.signal.aborted)
        pull = result && stageOf(result, false) === 'ready' ? result.pull_number : 0;
    }
    observer.observe(anchor);
    const timer = setInterval(check, 60000);
    document.addEventListener('visibilitychange', check);
    return () => {
      observer.disconnect();
      clearInterval(timer);
      document.removeEventListener('visibilitychange', check);
      request?.abort();
    };
  });
</script>

<div bind:this={anchor} class="review">
  {@render children?.(pull)}
  {#if eligible && pull && repo && run}
    <Button size="sm" href={targetHref({ repo, run, job: job.id })}>Review with Eli</Button>
  {/if}
</div>

<style>
  .review {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--z-space-2);
    min-width: 1px;
    min-height: 1px;
  }
</style>
