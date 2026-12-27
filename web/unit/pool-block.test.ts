import { test } from 'node:test';
import assert from 'node:assert/strict';
import { blockSummary, isBlocked, poolBlock } from '../src/lib/pools/block.ts';
import { splitRunnerName } from '../src/lib/runners/name.ts';

const problem = (code: string, severity: 'error' | 'warning', target = 'pool_a') => ({
  code,
  severity,
  title: `pool a: ${code}`,
  detail: 'why',
  audience: 'fleet' as const,
  target_kind: 'pool',
  target_id: target,
});

test('a pool is blocked by its own problem, and the one that stops its work comes first', () => {
  const problems = [
    problem('pool.max_above_room', 'warning'),
    problem('pool.no_capacity', 'error', 'pool_b'),
    problem('pool.github_rate_limited', 'warning'),
    problem('pool.runners_failing', 'error'),
  ];
  assert.equal(poolBlock('pool_a', problems)?.code, 'pool.runners_failing');
  assert.equal(poolBlock('pool_b', problems)?.code, 'pool.no_capacity');
  assert.equal(poolBlock('pool_c', problems), undefined);
  assert.equal(poolBlock(undefined, problems), undefined);
});

/*
 * A fleet that is merely full clears on its own as jobs finish, and the
 * controller says so with a warning. Calling that pool blocked would turn the
 * page red on every busy afternoon.
 */
test('a full fleet is said, and is not a blocked pool', () => {
  const full = problem('pool.no_capacity', 'warning');
  const stuck = problem('pool.no_capacity', 'error');
  assert.equal(isBlocked(full), false);
  assert.equal(isBlocked(stuck), true);
  assert.equal(isBlocked(undefined), false);
  assert.equal(blockSummary(full), 'No host can take it now');
  assert.equal(blockSummary(stuck), 'No host can run it');
  assert.equal(
    blockSummary(problem('pool.runners_failing', 'error')),
    'Runners are failing to start',
  );
  assert.equal(
    blockSummary(problem('pool.github_rate_limited', 'warning')),
    "Waiting on GitHub's rate limit",
  );
});

// One arm64 job no host can serve turned every x64 job of the pool red while
// their runners were starting.
test('a pool with a runner idle or on its way is not blocked, whatever else it cannot start', () => {
  const problems = [problem('pool.no_capacity', 'error')];
  const blocked = (live: number, busy: number) =>
    isBlocked(poolBlock('pool_a', problems, [{ pool_id: 'pool_a', live, busy }]));
  assert.equal(blocked(0, 0), true);
  assert.equal(blocked(2, 2), true);
  assert.equal(blocked(2, 1), false);
  // The reason is still there to be read.
  const eased = poolBlock('pool_a', problems, [{ pool_id: 'pool_a', live: 1, busy: 0 }]);
  assert.equal(eased?.detail, 'why');
});

test('a runner name is cut before the two parts that tell it from its neighbours', () => {
  assert.deepEqual(splitRunnerName('zoomies-2vcpu-4gb-ubuntu-2404-banjo-demo00'), [
    'zoomies-2vcpu-4gb-ubuntu-2404',
    '-banjo-demo00',
  ]);
  // Nothing to keep back: a name this short has no middle to cut.
  assert.deepEqual(splitRunnerName('banjo-demo00'), ['banjo-demo00', '']);
  assert.deepEqual(splitRunnerName('runner'), ['runner', '']);
  assert.deepEqual(splitRunnerName(''), ['', '']);
  // The longest a host's name can be in one, in a single word.
  assert.deepEqual(splitRunnerName('zoomies-2vcpu-buildserver-example1-k3f9abcd'), [
    'zoomies-2vcpu-buildserver',
    '-example1-k3f9abcd',
  ]);
  assert.deepEqual(splitRunnerName('zoomies-2vcpu-buildserverexample12-k3f9abcd'), [
    'zoomies-2vcpu',
    '-buildserverexample12-k3f9abcd',
  ]);
  // A part longer than the runner's own words is somebody's text, not a discriminator.
  const long = `a-${'b'.repeat(40)}-c`;
  assert.deepEqual(splitRunnerName(long), [long, '']);
});
