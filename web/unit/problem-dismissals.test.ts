import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  adopted,
  carriedOver,
  covers,
  fromServer,
  reportedKeys,
  spentKeys,
  standingSnoozes,
  toServer,
  type Dismissals,
} from '../src/lib/problems/dismissals.ts';
import type { Problem } from '../src/lib/api/types.ts';

const NOW = Date.parse('2026-10-05T12:00:00Z');
const iso = (offsetMs: number) => new Date(NOW + offsetMs).toISOString();
const HOUR = 60 * 60_000;
const reported = (...keys: string[]) => new Map(keys.map((k) => [k, undefined]));

const problem = (over: Partial<Problem> = {}): Problem => ({
  code: 'pool.no_capacity',
  severity: 'warning',
  title: 'pool zoomies-linux-x64 has 6 jobs waiting for a host with room',
  target_kind: 'pool',
  target_id: 'pool_x64',
  audience: 'fleet',
  ...over,
});

// The bug this guards: a queue drains for one reconciliation pass, the
// controller stops reporting pool.no_capacity, and the sweep treated that as
// "resolved" and forgot a 24 hour snooze. The fault came back and so did the
// banner, hours early.
test('a snooze outlives the problem clearing for a pass', () => {
  const held: Dismissals = {
    'pool.no_capacity|pool|pool_x64||': { severity: 'warning', at: iso(0), until: iso(24 * HOUR) },
    'type:pool.no_capacity': { severity: 'warning', at: iso(0), until: iso(24 * HOUR) },
  };
  assert.deepEqual(spentKeys(held, reported(), NOW + HOUR), []);
});

test('a snooze of a whole kind survives with no problem of that kind reported', () => {
  const held: Dismissals = {
    'type:pool.no_capacity': { severity: 'warning', at: iso(0), until: iso(4 * HOUR) },
  };
  assert.deepEqual(spentKeys(held, reported('host.unhealthy|host|h1||'), NOW + HOUR), []);
});

test('a snooze is spent when its own clock runs out, and not before', () => {
  const held: Dismissals = {
    a: { severity: 'info', at: iso(0), until: iso(HOUR) },
  };
  assert.deepEqual(spentKeys(held, reported('a'), NOW + HOUR - 1), []);
  assert.deepEqual(spentKeys(held, reported('a'), NOW + HOUR), ['a']);
});

test('a dismissal nothing has stamped is forgotten once the problem stops being reported', () => {
  const held: Dismissals = {
    a: { severity: 'info', at: iso(0) },
    b: { severity: 'info', at: iso(0) },
  };
  assert.deepEqual(spentKeys(held, reported('a'), NOW), ['b']);
  // On an account the controller is about to stamp it, or move it to the name the
  // problem has now, so a browser that swept it first would undo the upgrade.
  assert.deepEqual(spentKeys(held, reported('a'), NOW, true), []);
});

// A dismissal is of the fault somebody read. With every tab closed nobody saw it
// clear, and the same fault weeks later stayed hidden behind "nothing needs you".
test('a dismissal covers the time it was read and not the same fault coming back', () => {
  const read = { severity: 'warning' as const, at: iso(0), raisedAt: iso(-HOUR) };
  assert.equal(covers(read, problem({ raised_at: iso(-HOUR) }), NOW), true);
  // The same moment, written without the fraction the browser adds.
  assert.equal(covers(read, problem({ raised_at: '2026-10-05T11:00:00Z' }), NOW), true);
  assert.equal(covers(read, problem({ raised_at: iso(HOUR) }), NOW), false);
  // A controller that could not say when leaves the decision standing.
  assert.equal(covers(read, problem(), NOW), true);
  // A snooze is for a while, however often the problem comes and goes in it.
  const snooze = { ...read, until: iso(4 * HOUR) };
  assert.equal(covers(snooze, problem({ raised_at: iso(HOUR) }), NOW), true);
});

test('a stamped dismissal is spent by the fault coming back, not by a gap in it', () => {
  const held: Dismissals = { a: { severity: 'info', at: iso(0), raisedAt: iso(-HOUR) } };
  assert.deepEqual(spentKeys(held, reported(), NOW), []);
  assert.deepEqual(spentKeys(held, new Map([['a', iso(-HOUR)]]), NOW), []);
  assert.deepEqual(spentKeys(held, new Map([['a', iso(HOUR)]]), NOW), ['a']);
});

// What a browser put away before problems were stamped is still put away.
test('a dismissal from before the stamps takes the stamp of the problem it is about', () => {
  const p = problem({ key: 'k', raised_at: iso(-HOUR) });
  const held: Dismissals = {
    k: { severity: 'warning', at: iso(0) },
    snoozed: { severity: 'warning', at: iso(0), until: iso(HOUR) },
  };
  assert.deepEqual(adopted(held, [p, problem({ key: 'snoozed', raised_at: iso(0) })]), {
    k: { severity: 'warning', at: iso(0), raisedAt: iso(-HOUR) },
  });
  assert.deepEqual(adopted({ k: { ...held.k!, raisedAt: iso(-HOUR) } }, [p]), {});
});

// A snooze whose problem had cleared was on no list, so nobody could see it or lift
// it, and it kept the next host that failed the same way off the bell.
test('a snooze that is hiding nothing just now is still listed', () => {
  const held: Dismissals = {
    'type:host.unhealthy': { severity: 'error', at: iso(0), until: iso(4 * HOUR) },
    cleared: { severity: 'warning', at: iso(0), until: iso(HOUR), title: 'pool a is short' },
    hiding: { severity: 'warning', at: iso(0), until: iso(HOUR) },
    'type:pool.no_capacity': { severity: 'warning', at: iso(0), until: iso(HOUR) },
    expired: { severity: 'warning', at: iso(-HOUR), until: iso(0) },
    plain: { severity: 'warning', at: iso(0) },
  };
  assert.deepEqual(standingSnoozes(held, [problem({ key: 'hiding' })], NOW), [
    { key: 'cleared', label: 'pool a is short', kind: false, until: iso(HOUR) },
    { key: 'type:pool.no_capacity', label: 'pool.no_capacity', kind: true, until: iso(HOUR) },
    { key: 'type:host.unhealthy', label: 'host.unhealthy', kind: true, until: iso(4 * HOUR) },
  ]);
  // Hiding this one by its kind, so it is already listed with the problem.
  const byKind = { 'type:pool.no_capacity': held['type:pool.no_capacity']! };
  assert.deepEqual(standingSnoozes(byKind, [problem({ key: 'other' })], NOW), []);
});

// One failed query on the controller shortens the list for a pass. Reading that
// as "resolved" once cost an account 14 of its 17 dismissals.
test('a list the controller could not finish forgets nothing but an expired snooze', () => {
  const held: Dismissals = {
    a: { severity: 'info', at: iso(0) },
    b: { severity: 'info', at: iso(0), until: iso(HOUR) },
  };
  assert.deepEqual(spentKeys(held, null, NOW), []);
  assert.deepEqual(spentKeys(held, null, NOW + HOUR), ['b']);
});

test('a list the controller says is incomplete reports no keys to sweep by', () => {
  const whole = reportedKeys([problem()]);
  assert.ok(whole?.has('pool.no_capacity|pool|pool_x64||'));
  assert.ok(whole?.has('type:pool.no_capacity'));
  assert.equal(reportedKeys([problem(), problem({ code: 'controller.problems_partial' })]), null);
});

test('a dismissal does not cover a problem that has become worse', () => {
  const record = { severity: 'warning' as const, at: iso(0), until: iso(HOUR) };
  assert.equal(covers(record, problem({ severity: 'warning' }), NOW), true);
  assert.equal(covers(record, problem({ severity: 'info' }), NOW), true);
  assert.equal(covers(record, problem({ severity: 'error' }), NOW), false);
});

test('an expired snooze covers nothing', () => {
  const record = { severity: 'warning' as const, at: iso(-2 * HOUR), until: iso(-HOUR) };
  assert.equal(covers(record, problem(), NOW), false);
});

test('what the server returns is adopted, and a snooze the clock says is over is not', () => {
  const got = fromServer(
    [
      { key: 'live', severity: 'warning', at: iso(0), until: iso(HOUR) },
      { key: 'stale', severity: 'warning', at: iso(-2 * HOUR), until: iso(-HOUR) },
      { key: 'plain', severity: 'info', at: iso(0), raised_at: iso(-HOUR), title: 'read' },
    ],
    NOW,
  );
  assert.deepEqual(Object.keys(got).sort(), ['live', 'plain']);
  assert.equal(got.plain?.until, undefined);
  assert.deepEqual(toServer('plain', got.plain!), {
    key: 'plain',
    severity: 'info',
    at: iso(0),
    raised_at: iso(-HOUR),
    title: 'read',
  });
});

// A decision already on the account was made on purpose and more recently than
// whatever has sat in a browser, so uploading the old copy over it would undo it.
test('carrying a browser copy up never overwrites what the account already holds', () => {
  const local: Dismissals = {
    held: { severity: 'info', at: iso(-HOUR) },
    fresh: { severity: 'warning', at: iso(-HOUR), until: iso(HOUR) },
    spent: { severity: 'warning', at: iso(-3 * HOUR), until: iso(-HOUR) },
  };
  const remote: Dismissals = { held: { severity: 'error', at: iso(0), until: iso(HOUR) } };
  assert.deepEqual(
    carriedOver(local, remote, NOW).map((d) => d.key),
    ['fresh'],
  );
});
