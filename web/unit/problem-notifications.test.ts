import { afterEach, beforeEach, test } from 'node:test';
import assert from 'node:assert/strict';
import type { Problem, ProblemDismissal } from '../src/lib/api/types.ts';

// The store is a Svelte runes class. Outside the compiler a rune is its value and an
// effect runs when it is told to, which is enough to drive it: each test loads its own
// copy of the page, with its own idea of what the browser and the controller hold.
const runes = globalThis as unknown as Record<string, unknown>;
let effects: (() => void)[] = [];
runes.$state = Object.assign(<T>(v: T) => v, { raw: <T>(v: T) => v });
runes.$derived = <T>(v: T) => v;
runes.$effect = Object.assign((fn: () => void) => void effects.push(fn), {
  root: (fn: () => void) => fn(),
});
const { fleet } = await import('../src/lib/state/fleet.svelte.ts');

const COPY = 'zoomies.problems.dismissals';
const PREVIOUS_COPY = 'zoomies.problems.dismissed';
const HOUR = 60 * 60_000;
const ago = (ms: number) => new Date(Date.now() - ms).toISOString();

const browser = new Map<string, string>();
let problems: Problem[] = [];
let account: ProblemDismissal[] = [];
let patches: { url: string; set: ProblemDismissal[]; remove: string[] }[] = [];

const original = { fetch: globalThis.fetch, localStorage: globalThis.localStorage };
beforeEach(() => {
  browser.clear();
  [problems, account, patches] = [[], [], []];
  Object.defineProperty(fleet, 'loaded', { configurable: true, get: () => true });
  Object.defineProperty(fleet, 'problems', { configurable: true, get: () => problems });
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    value: {
      getItem: (k: string) => browser.get(k) ?? null,
      setItem: (k: string, v: string) => void browser.set(k, v),
    },
  });
  globalThis.fetch = async (input, init) => {
    if (init?.method === 'PATCH') {
      patches.push({ url: String(input), ...JSON.parse(String(init.body)) });
    }
    return Response.json({ stored: true, items: account });
  };
});
afterEach(() => {
  globalThis.fetch = original.fetch;
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    value: original.localStorage,
  });
});

let tabs = 0;
/** Opens the page in a new tab. `look` is what a new list or the clock does to it. */
async function openTab() {
  effects = [];
  const path = '../src/lib/state/notifications.svelte.ts';
  const { notifications } = (await import(`${path}?tab=${++tabs}`)) as {
    notifications: (typeof import('../src/lib/state/notifications.svelte.ts'))['notifications'];
  };
  const mine = effects;
  return { notifications, look: () => mine.forEach((run) => run()) };
}

const problem = (id: string, over: Partial<Problem> = {}): Problem => ({
  code: 'host.unhealthy',
  severity: 'error',
  title: `host ${id} is silent`,
  target_kind: 'host',
  target_id: id,
  key: `host.unhealthy|host|${id}||`,
  raised_at: ago(HOUR),
  audience: 'fleet',
  ...over,
});
const settled = () => new Promise((resolve) => setTimeout(resolve, 5));

// The fleet is healthy and three snoozes are running. Ending the first shut the
// drawer, and it had to be found and opened again for each of the others.
test('the drawer stays open when a snooze is ended with nothing else active', async () => {
  problems = [problem('a'), problem('b')];
  const { notifications, look } = await openTab();
  for (const p of problems) notifications.snooze(p, HOUR);
  problems = [];
  look();
  notifications.open = true;
  notifications.lift(notifications.standing[0]!);
  assert.equal(notifications.standing.length, 1);
  assert.equal(notifications.open, true);
  // Nor does one that runs out while the drawer is being read.
  const [key] = Object.keys(JSON.parse(browser.get(COPY)!));
  browser.set(
    COPY,
    JSON.stringify({ [key!]: { severity: 'error', at: ago(2 * HOUR), until: ago(HOUR) } }),
  );
  look();
  assert.equal(notifications.standing.length, 0);
  assert.equal(notifications.open, true);
});

test('dismissing the last problem still closes the drawer', async () => {
  problems = [problem('a')];
  const { notifications } = await openTab();
  notifications.open = true;
  notifications.dismiss(problems[0]!);
  assert.equal(notifications.open, false);
});

// A snoozed warning that became an error is listed again with its snooze still held.
// Undoing "dismiss all" by restoring the problem would have lost that snooze.
test('undoing a bulk dismissal puts back exactly what was held before it', async () => {
  const a = problem('a', { severity: 'warning' });
  problems = [a, problem('b'), problem('c')];
  const { notifications } = await openTab();
  notifications.snooze(a, HOUR);
  notifications.dismiss(problems[2]!);
  const before = browser.get(COPY);
  problems = [{ ...a, severity: 'error' }, problems[1]!, problems[2]!];
  for (const putAway of [() => notifications.dismissAll(), () => notifications.snoozeAll(HOUR)]) {
    const undo = putAway();
    assert.equal(notifications.active.length, 0);
    undo();
    assert.deepEqual(JSON.parse(browser.get(COPY)!), JSON.parse(before!));
  }
  assert.deepEqual(
    notifications.active.map((p) => p.target_id),
    ['a', 'b'],
  );
});

// A tab's list and its dismissals arrive separately, and either can be the older.
test('only what a person does in a tab is sent to the account', async () => {
  const here = problem('a');
  problems = [here, problem('b')];
  account = [
    { key: here.key!, severity: 'error', at: ago(0), raised_at: ago(-HOUR) },
    { key: 'host.unhealthy|host|gone||', severity: 'error', at: ago(HOUR) },
  ];
  const { notifications, look } = await openTab();
  await notifications.syncAccount('usr_a');
  look();
  await settled();
  assert.equal(patches.length, 0);

  notifications.dismiss(problems[1]!);
  notifications.restore(problems[1]!);
  await settled();
  assert.deepEqual(
    patches.map(({ set, remove }) => [set.map((d) => d.key), remove]),
    [
      [[problems[1]!.key], []],
      [[], [problems[1]!.key]],
    ],
  );
  // Which the controller has to be told, or it takes this for a tab that sweeps.
  for (const { url } of patches) assert.match(url, /\?controller_settles=true$/);
});

// With no account every tab writes the whole of the browser's copy.
test('two tabs with no account keep what each of them puts away', async () => {
  problems = [problem('a'), problem('b'), problem('c')];
  const first = await openTab();
  const second = await openTab();
  second.notifications.dismiss(problems[0]!);
  first.notifications.dismiss(problems[1]!);
  // A sweep writes too.
  problems = [problems[0]!, problem('b', { raised_at: ago(0) }), problems[2]!];
  second.look();
  const third = await openTab();
  assert.deepEqual(
    third.notifications.active.map((p) => p.target_id),
    ['b', 'c'],
  );
});

test('a tab of the previous UI cannot undo what this one put away in the browser', async () => {
  const old = { severity: 'error', at: ago(HOUR) };
  problems = [problem('a'), problem('b'), problem('c')];
  browser.set(PREVIOUS_COPY, JSON.stringify({ [problems[0]!.key!]: old }));
  const { notifications, look } = await openTab();
  look();
  assert.deepEqual(notifications.active, problems.slice(1));
  notifications.dismiss(problems[1]!);
  notifications.restore(problems[0]!);
  await settled();

  // It dismisses c, and writes all it has in memory: a, and nothing of b.
  browser.set(
    PREVIOUS_COPY,
    JSON.stringify({
      [problems[0]!.key!]: old,
      [problems[2]!.key!]: { severity: 'error', at: ago(0) },
    }),
  );
  const next = await openTab();
  assert.deepEqual(next.notifications.active, [problems[0]]);
});

// Left behind under its old name, it was brought over again and hid the problem that
// had just been restored.
test('restoring a problem lifts what was kept under its old name as well', async () => {
  const p = problem('r1', { code: 'runners.failed', key: 'runners.failed|about|fault image||' });
  const snooze = { severity: 'error', at: ago(0), until: ago(-HOUR) };
  problems = [p];
  browser.set(COPY, JSON.stringify({ [p.key!]: snooze, 'runners.failed|host|r1||': snooze }));
  const { notifications, look } = await openTab();
  look();
  notifications.restore(p);
  look();
  assert.deepEqual(notifications.active, [p]);
});

// Private windows and full disks keep nothing and do not say so.
test('a browser that keeps nothing still remembers for as long as the page is open', async () => {
  globalThis.localStorage.setItem = () => {
    throw new Error('quota');
  };
  browser.set(COPY, '{}');
  problems = [problem('a')];
  const { notifications, look } = await openTab();
  notifications.dismiss(problems[0]!);
  look();
  assert.deepEqual(notifications.active, []);
});
