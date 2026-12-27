import { test } from 'node:test';
import assert from 'node:assert/strict';
import { blockSummary, isBlocked, poolBlock } from '../src/lib/pools/block.ts';
import { poolFigures } from '../src/lib/pools/figures.ts';
import type { RunnerState } from '../src/lib/api/types.ts';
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
  const runner = (state: RunnerState, pool_id = 'pool_a') => ({ pool_id, state });
  const blocked = (...runners: ReturnType<typeof runner>[]) =>
    isBlocked(poolBlock('pool_a', problems, runners));
  assert.equal(blocked(), true);
  assert.equal(blocked(runner('busy'), runner('busy')), true);
  for (const state of ['provisioning', 'registering', 'idle'] as const) {
    assert.equal(blocked(runner('busy'), runner(state)), false, state);
  }
  // A draining runner takes no other job, however long the one it has runs, and
  // another pool's runner takes none of this one's.
  assert.equal(blocked(runner('draining')), true);
  assert.equal(blocked(runner('idle', 'pool_b')), true);
  // The reason is still there to be read.
  assert.equal(poolBlock('pool_a', problems, [runner('idle')])?.detail, 'why');
});

/*
 * A pool is sent again only when somebody changes it, so its own counts are as
 * old as that. One figure from it beside another from the live row had the page
 * say two runners busy and none live.
 */
test("a pool's figures all come from the live row, and from its own copy only without one", () => {
  const pool = { id: 'pool_a', counts: { live: 1, busy: 1 }, queued_jobs: 7 };
  const row = { pool_id: 'pool_a', live: 4, busy: 3, queued: 0 };
  assert.deepEqual(poolFigures(pool, [{ ...row, pool_id: 'pool_b' }, row]), {
    live: 4,
    busy: 3,
    queued: 0,
  });
  assert.deepEqual(poolFigures(pool, undefined), { live: 1, busy: 1, queued: 7 });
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
