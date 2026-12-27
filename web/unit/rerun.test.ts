import { test } from 'node:test';
import assert from 'node:assert/strict';
import { rerunLabel } from '../src/lib/jobs/rerun.ts';

// The Workflows page promised a re-run of every failed job in the run, and the
// server asked GitHub for the one.
test('a re-run is named for the jobs GitHub will really run again', () => {
  assert.equal(rerunLabel({ github_job_id: 41 }), 'Run this job again');
  assert.equal(rerunLabel({ github_job_id: 0 }), "Re-run workflow's failed jobs");
  assert.equal(rerunLabel({}), "Re-run workflow's failed jobs");
});
