<!--
  The confirmation before GitHub is asked to run a job again, and the asking.

  A rerun spends this fleet's capacity, and where the job has no GitHub job ID it
  starts every failed job in the run, not only the one it was asked of. The job
  drawer and the Workflows page both offer it, so both ask it here: the page's own
  copy sent the request on the first press and named the wrong jobs.
-->
<script lang="ts">
  import { rerunJobWorkflow } from '$lib/api/client';
  import type { Job } from '$lib/api/types';
  import { toasts } from '$lib/state/toasts.svelte';
  import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';
  import { rerunsAlone } from './rerun';

  interface Props {
    open?: boolean;
    job: Job | null;
    /** True while GitHub is being asked. */
    busy?: boolean;
  }

  let { open = $bindable(false), job, busy = $bindable(false) }: Props = $props();

  const alone = $derived(rerunsAlone(job));
  // A job can arrive with neither a run number nor a run id, and the sentence
  // that names its run then read "Run  in acme/api will be re-run".
  const runLabel = $derived(
    job?.run_number
      ? `Run #${job.run_number}`
      : job?.github_run_id
        ? `Run ${job.github_run_id}`
        : 'This run',
  );

  async function rerun(): Promise<boolean> {
    if (!job?.id || busy) return false;
    busy = true;
    try {
      await rerunJobWorkflow(job.id);
      toasts.success(
        'Re-run requested',
        alone
          ? 'GitHub is running this job again, together with any job that needs it. They arrive as a new run attempt.'
          : 'GitHub is running the failed jobs in this run again. They arrive as a new run attempt.',
      );
      return true;
    } catch (cause) {
      toasts.fromError(cause, 'GitHub did not accept the re-run');
      return false;
    } finally {
      busy = false;
    }
  }
</script>

<ConfirmDialog
  bind:open
  title={alone ? 'Run this job again' : 'Run the failed jobs again'}
  description={alone
    ? 'GitHub runs this job again, together with any job that needs it, as a new run attempt.'
    : 'This job has no GitHub job ID recorded, so GitHub has no job-level re-run to offer. This starts every failed job in the run again as a new run attempt.'}
  consequences={alone
    ? [
        `${runLabel} in ${job?.repo ?? 'GitHub'} will run this job again.`,
        'The runner it starts comes from the same pool, so it spends capacity like a new run.',
      ]
    : [
        `${runLabel} in ${job?.repo ?? 'GitHub'} will be re-run.`,
        'The runners it starts come from the same pools, so it spends capacity like a new run.',
      ]}
  confirmLabel="Run again"
  tone="default"
  {busy}
  onconfirm={rerun}
/>
