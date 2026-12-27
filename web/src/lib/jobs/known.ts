/** Saying that a failure was marked as known, in the same words wherever it was marked. */
import type { Job } from '../api/types';
import { toasts } from '../state/toasts.svelte';
import { viewport } from '../state/viewport.svelte';
import { readableJobText } from './name';

/** The job as a sentence names it. */
export function subjectOf(job: Job): string {
  return `${job.repo ?? 'this repository'} / ${readableJobText(job.job_name) || 'this job'}`;
}

/** Room for a name on a phone without a line more than the message always had. */
const NAME_LIMIT = 32;

/** Both ends are kept: one says the repository, the other tells the jobs of a matrix apart. */
function clip(name: string): string {
  const chars = [...name];
  if (chars.length <= NAME_LIMIT) return name;
  const half = NAME_LIMIT / 2;
  return `${chars.slice(0, half).join('')}…${chars.slice(1 - half).join('')}`;
}

/** The message is the way back, so it names its job: several can be on screen at once. */
export function sayKnown(job: Job, undo: () => void): void {
  const name = subjectOf(job);
  toasts.success(
    'Marked as known for everybody',
    `${viewport.phone ? clip(name) : name} stays in the Failed view.`,
    { label: 'Undo', run: undo },
  );
}
