import { test } from 'node:test';
import assert from 'node:assert/strict';
import { foldLike, problemKey, rowKeys } from '../src/lib/problems/identity.ts';
import type { Problem } from '../src/lib/api/types.ts';

const problem = (over: Partial<Problem> = {}): Problem => ({
  code: 'pool.no_capacity',
  severity: 'error',
  title: 'pool zoomies-linux-x64 has 21 jobs waiting and nowhere to run them',
  target_kind: 'pool',
  target_id: 'pool_x64',
  audience: 'fleet',
  ...over,
});

// The controller names each problem, so that every client agrees on what is the same
// fault. A pool's own warnings come without a name and are told apart by what they
// are about.
test("a problem goes by the controller's name for it", () => {
  assert.equal(
    problemKey(problem({ key: 'runners.failed|about|fault image||' })),
    'runners.failed|about|fault image||',
  );
  assert.equal(problemKey(problem()), 'pool.no_capacity|pool|pool_x64||');
});

test('two problems for different pools never collide regardless of code', () => {
  const first = problemKey(problem({ target_id: 'pool_x64' }));
  const second = problemKey(problem({ target_id: 'pool_arm64' }));
  assert.notEqual(first, second);
});

// A snooze of "all like this" has to cover a pool that runs short after the
// snooze was made, so its key is the code alone -- and it must never be
// mistaken for one problem's key, or restoring one would lift the other.
test('every problem of one code shares a type key that no problem key equals', async () => {
  const { problemTypeKey } = await import('../src/lib/problems/identity.ts');
  const a = problem({ target_id: 'pool_x64' });
  const b = problem({ target_id: 'pool_arm64', title: 'another title entirely' });
  assert.equal(problemTypeKey(a), problemTypeKey(b));
  assert.notEqual(problemTypeKey(a), problemTypeKey(problem({ code: 'host.unhealthy' })));
  assert.notEqual(problemTypeKey(a), problemKey(a));
});

test('a list is drawn whole even when two problems share an identity', () => {
  const keys = rowKeys([problem(), problem(), problem({ target_id: 'pool_arm64' })]);
  assert.equal(new Set(keys).size, 3);
  // The first keeps the plain key, so a row that was alone is not redrawn.
  assert.equal(keys[0], problemKey(problem()));
});

// A network fault over 57 hosts was 57 cards, and the one different thing wrong
// came after them. Two of a kind are not worth a press to read the second.
test('three or more of a kind are one entry, where the first of them stood', () => {
  const host = (id: string, over: Partial<Problem> = {}) =>
    problem({ code: 'host.unhealthy', target_kind: 'host', target_id: id, ...over });
  const [a, b, c] = [host('a'), host('b'), host('c')];
  const other = problem();
  assert.deepEqual(foldLike([a, other, b, c]), [[a, b, c], [other]]);
  assert.deepEqual(foldLike([a, other, b]), [[a], [other], [b]]);
  // A warning is not the thing the errors are.
  const milder = host('d', { severity: 'warning' });
  assert.deepEqual(foldLike([a, b, milder]), [[a], [b], [milder]]);
  assert.deepEqual(foldLike([]), []);
});
