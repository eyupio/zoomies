import type { Job } from '../api/types';

/**
 * Whether a job was cancelled while it was still queued. GitHub gives such a job a
 * start too, the time it was queued, so only the missing runner and host say so.
 */
export function neverRan(job: Job): boolean {
  return job.conclusion === 'cancelled' && !job.runner_name && !job.runner_id && !job.host_id;
}
