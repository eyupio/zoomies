import type { Job } from '../api/types';

/**
 * Whether running this job again runs it and what needs it, or every failed job
 * in its run. GitHub's job-level re-run is what the server asks for when it has
 * a job ID; only a job recorded without one falls back to the run's failures.
 */
export function rerunsAlone(job: Pick<Job, 'github_job_id'> | null): boolean {
  return (job?.github_job_id ?? 0) > 0;
}

export function rerunLabel(job: Pick<Job, 'github_job_id'>): string {
  return rerunsAlone(job) ? 'Run this job again' : "Re-run workflow's failed jobs";
}
