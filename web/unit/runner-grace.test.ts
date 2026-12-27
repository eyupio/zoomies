import { test } from 'node:test';
import assert from 'node:assert/strict';
import { deletionConsequences } from '../src/lib/pools/consequences.ts';
import { AFTER_GRACE, EACH_JOB_GRACE, FORCE_HELP, JOB_GRACE } from '../src/lib/runners/grace.ts';

// The Delete dialog said "Nothing is interrupted" and the controller stopped the
// job when the grace ran out, so somebody lost a build they had been told was safe.
test('every sentence about a drained job says it can still be stopped', () => {
  for (const line of [JOB_GRACE, EACH_JOB_GRACE]) {
    assert.match(line, /drain grace \(five minutes by default\)/);
    assert.match(line, /is stopped, and GitHub marks|is stopped and GitHub marks/);
    assert.match(line, /stopped at once/);
  }
  assert.match(FORCE_HELP, /drain grace/);
  assert.match(AFTER_GRACE, /or sooner if the drain grace runs out/);
});

test('deleting a busy pool says what its running jobs are given', () => {
  const [, two] = deletionConsequences({ live: 3, busy: 2 }, false);
  assert.equal(two, `2 jobs are running right now. ${EACH_JOB_GRACE}`);
  const [, one] = deletionConsequences({ live: 1, busy: 1 }, false);
  assert.ok(one?.startsWith('1 job is running right now.'));
  const [, forced] = deletionConsequences({ live: 3, busy: 2 }, true);
  assert.equal(forced, '2 jobs running right now will be interrupted.');
});
