<!--
  Draining and removing runners, from the grid and from the detail page.

  Both pages ask the same question, so they ask it in the same words. The two
  distinctions that matter to an operator are stated every time, with the count
  in front of them:

    * draining stops a runner taking new work and gives the job it is on the
      drain grace (scheduler.drain_grace, five minutes by default) to finish,
      after which the runner is stopped and GitHub marks that job failed;
    * removing does the same, in the same words, unless "destroy immediately"
      is ticked, which interrupts the job now.

  Typing the name is required only for the destructive combination, which is
  the one that cannot be taken back.
-->
<script lang="ts">
  import { bulkRunners, deleteRunner, drainRunner } from '$lib/api/client';
  import type { Runner } from '$lib/api/types';
  import { pluralise } from '$lib/format';
  import { fleet } from '$lib/state/fleet.svelte';
  import { toasts } from '$lib/state/toasts.svelte';
  import Checkbox from '$lib/components/Checkbox.svelte';
  import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';
  import { AFTER_GRACE, EACH_JOB_GRACE, FORCE_HELP, JOB_GRACE } from './grace';

  interface Props {
    open?: boolean;
    action: 'drain' | 'delete';
    /** One runner for a row action, several for a bulk one. */
    targets: readonly Runner[];
    /** Called once the controller has accepted the request. */
    ondone?: () => void;
    oncancel?: () => void;
  }

  let { open = $bindable(false), action, targets, ondone, oncancel }: Props = $props();

  let force = $state(false);

  // Every time the dialog opens it opens with the safe option chosen.
  $effect(() => {
    if (open) force = false;
  });

  const count = $derived(targets.length);
  const single = $derived(count === 1);
  const first = $derived(targets[0]);
  const name = $derived(single ? (first?.name ?? '') : '');
  // A draining runner may still have its job, and removing it stops that job too.
  const busy = $derived(
    targets.filter(
      (runner) =>
        runner.state === 'busy' || (runner.state === 'draining' && Boolean(runner.current_job_id)),
    ).length,
  );
  const finished = $derived(
    targets.filter((runner) => runner.state === 'removed' || runner.state === 'failed').length,
  );

  const title = $derived(
    action === 'drain'
      ? single
        ? 'Drain runner'
        : 'Drain runners'
      : single
        ? 'Remove runner'
        : 'Remove runners',
  );

  const description = $derived.by(() => {
    if (action === 'drain') {
      return single
        ? `${name || 'This runner'} is given time to finish its job, then exits.`
        : `${pluralise(count, 'runner')} are given time to finish their jobs, then exit.`;
    }
    return single
      ? `Removing ${name || 'this runner'} takes it out of the fleet and deregisters it from GitHub.`
      : `Removing ${pluralise(count, 'runner')} takes them out of the fleet and deregisters them from GitHub.`;
  });

  const busyNow = $derived(`${busy} of them ${busy === 1 ? 'is' : 'are'} running a job now.`);

  const consequences = $derived.by(() => {
    const lines: string[] = [];
    if (action === 'drain') {
      lines.push(
        busy > 0
          ? single
            ? JOB_GRACE
            : `${busyNow} ${EACH_JOB_GRACE}`
          : single
            ? 'It is not running a job, so it will exit shortly.'
            : 'None of them is running a job, so they will exit shortly.',
      );
      lines.push(
        single
          ? 'No new jobs are sent to it while it drains.'
          : 'No new jobs are sent to them while they drain.',
      );
    } else if (force) {
      lines.push(
        busy > 0
          ? single
            ? 'The job it is running now is interrupted, and GitHub will mark that job failed.'
            : `${pluralise(busy, 'job')} running right now will be interrupted, and GitHub will mark ${busy === 1 ? 'it' : 'them'} failed.`
          : single
            ? 'It is destroyed immediately.'
            : 'They are destroyed immediately.',
      );
    } else {
      lines.push(
        busy > 0
          ? single
            ? JOB_GRACE
            : `${busyNow} ${EACH_JOB_GRACE}`
          : single
            ? 'It is not running a job, so it is removed now.'
            : 'None of them is running a job, so they are removed now.',
      );
    }
    if (finished > 0) {
      lines.push(
        single
          ? 'It has already finished, so the controller may refuse.'
          : `${finished} of them have already finished and will be skipped.`,
      );
    }
    if (action === 'delete') {
      lines.push('If its pool is still short of runners, the scheduler makes a replacement.');
    }
    return lines;
  });

  const confirmLabel = $derived(
    action === 'drain'
      ? single
        ? 'Drain runner'
        : `Drain ${pluralise(count, 'runner')}`
      : single
        ? 'Remove runner'
        : `Remove ${pluralise(count, 'runner')}`,
  );

  /** Typing is asked for only when work in progress is about to be interrupted. */
  const typedName = $derived(action === 'delete' && force ? (single ? name : 'remove') : undefined);

  async function runSingle(runner: Runner): Promise<boolean> {
    const id = runner.id ?? '';
    if (id === '') return false;
    if (action === 'drain') {
      // The badge flips to draining straight away and rolls back with the
      // server's own words if the controller refuses.
      const result = await fleet.optimistic(
        id,
        { state: 'draining' },
        () => drainRunner(id, { confirm: true }),
        'That runner was not drained',
      );
      if (result === undefined) return false;
      toasts.success(
        `Draining ${runner.name ?? 'the runner'}`,
        busy > 0 ? `It takes no new work. ${AFTER_GRACE}` : 'It takes no new work and exits now.',
      );
      return true;
    }
    try {
      await deleteRunner(id, { force, confirm: true });
      toasts.success(
        `Removing ${runner.name ?? 'the runner'}`,
        force || busy === 0 ? 'It is being removed now.' : AFTER_GRACE,
      );
      return true;
    } catch (cause) {
      toasts.fromError(cause, 'That runner was not removed');
      return false;
    }
  }

  async function runBulk(ids: string[]): Promise<boolean> {
    try {
      const response = await bulkRunners({
        action,
        ids,
        confirm: true,
        ...(action === 'delete' ? { force } : {}),
      });
      const results = response.results ?? [];
      const failed = results.filter((result) => result.ok === false);
      const verb = action === 'drain' ? 'draining' : 'removing';
      if (failed.length === 0) {
        toasts.success(`${pluralise(ids.length, 'runner')} ${verb}`);
      } else {
        const reason = failed[0]?.error;
        toasts.error(
          `${failed.length} of ${pluralise(ids.length, 'runner')} could not be ${action === 'drain' ? 'drained' : 'removed'}`,
          reason
            ? `The first failure said: ${reason}. The rest went through.`
            : 'The rest went through. Open one that did not change to see what the controller said.',
        );
      }
      return true;
    } catch (cause) {
      toasts.fromError(
        cause,
        action === 'drain' ? 'Those runners were not drained' : 'Those runners were not removed',
      );
      return false;
    }
  }

  async function confirm(): Promise<boolean> {
    const ids = targets.map((runner) => runner.id ?? '').filter((id) => id !== '');
    if (ids.length === 0) return false;
    const ok = single && first ? await runSingle(first) : await runBulk(ids);
    void fleet.reconcile();
    // A failed request stays retryable. The grid's pending bulk action is
    // settled only when the operator succeeds or actually cancels.
    if (ok) ondone?.();
    return ok;
  }
</script>

<ConfirmDialog
  bind:open
  {title}
  name={typedName}
  {description}
  {consequences}
  {confirmLabel}
  requireName={typedName !== undefined}
  tone={action === 'delete' ? 'danger' : 'default'}
  onconfirm={confirm}
  {oncancel}
>
  {#if action === 'delete'}
    <Checkbox
      bind:checked={force}
      label={single ? 'Destroy it immediately' : 'Destroy them immediately'}
      description={FORCE_HELP}
    />
  {/if}
</ConfirmDialog>
