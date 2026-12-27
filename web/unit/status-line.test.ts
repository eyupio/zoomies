import { test } from 'node:test';
import assert from 'node:assert/strict';
import { statusLine } from '../src/lib/overview/status-line.ts';

const calm = {
  problems: [],
  dismissed: [],
  running: 4,
  slotsUsed: 9,
  slots: 22,
  setupPending: false,
};

test('a fleet with nothing wrong says everything is running, with the real numbers', () => {
  const line = statusLine(calm);
  assert.equal(line.headline, 'Everything is running.');
  assert.equal(line.accent, '4 jobs are running.');
  assert.match(line.lede, /^9 of 22 usable slots are in use/);
  assert.equal(line.needsYou, false);
});

test('problems are counted by severity, worst first, and never quoted', () => {
  const one = statusLine({ ...calm, problems: [{ severity: 'error' }] });
  assert.equal(one.headline, '1 thing needs you.');
  assert.equal(one.lede, '1 error needs your attention.');
  assert.equal(one.needsYou, true);
  const many = statusLine({
    ...calm,
    problems: [
      { severity: 'warning' },
      { severity: 'error' },
      { severity: 'warning' },
      { severity: 'info' },
    ],
  });
  // The note is mentioned and not counted: it asks for nothing.
  assert.equal(many.headline, '3 things need you.');
  assert.equal(many.lede, '1 error and 2 warnings need your attention, plus 1 note.');
});

test('a fleet with only notes is running, and says there is something to read', () => {
  const line = statusLine({ ...calm, problems: [{ severity: 'info' }, { severity: 'info' }] });
  assert.equal(line.headline, 'Everything is running.');
  assert.match(line.lede, /Nothing needs your attention\. 2 notes to read\.$/);
  assert.equal(line.needsYou, false);
});

// This page once read "Everything is running" directly above a pool marked
// "4 and nowhere to run", because everything wrong with it had been dismissed.
test('dismissing an error does not turn it into an all-clear', () => {
  const line = statusLine({
    ...calm,
    dismissed: [{ severity: 'error' }, { severity: 'error' }, { severity: 'warning' }],
  });
  assert.equal(line.headline, 'Nothing new needs you.');
  assert.equal(line.lede, '3 problems are dismissed, 2 of them errors.');
  assert.equal(line.needsYou, true);
});

test('dismissing a warning somebody chose keeps the all-clear', () => {
  const line = statusLine({ ...calm, dismissed: [{ severity: 'warning' }] });
  assert.equal(line.headline, 'Everything is running.');
});

test('a single running job is "job is", not "jobs are"', () => {
  assert.equal(statusLine({ ...calm, running: 1 }).accent, '1 job is running.');
  assert.equal(statusLine({ ...calm, running: 0 }).accent, '0 jobs are running.');
});

// It stands until the first job has run, so it is read with GitHub, a host and a pool
// all in place too: "your fleet is empty, three steps fill it" was wrong by then.
test('a fleet that has not run a job says setup is not finished, whatever is left of it', () => {
  const line = statusLine({ ...calm, problems: [{ severity: 'error' }], setupPending: true });
  assert.equal(line.headline, 'Setup is not finished.');
  assert.equal(line.needsYou, false);
  assert.doesNotMatch(Object.values(line).join(' '), /running|empty|\b(one|two|three)\b/i);
});

// "Everything is running" stood beside "0 of 0 usable slots". It is not a fault
// either: a fleet that rents its machines has none while it is at rest.
test('a fleet with no slot does not say that everything is running', () => {
  const line = statusLine({ ...calm, running: 0, slotsUsed: 0, slots: 0 });
  assert.equal(line.headline, 'No slots right now.');
  assert.equal(line.lede, 'No host has a usable slot, so a new job waits for one.');
  assert.equal(line.needsYou, false);
  // What needs a person still comes first.
  const wrong = statusLine({ ...calm, slots: 0, problems: [{ severity: 'error' }] });
  assert.equal(wrong.headline, '1 thing needs you.');
});

// A visitor to a public view runs nothing here, so nothing needs them.
test('a visitor is told what is open, and never that it needs them', () => {
  const error = { severity: 'error' as const };
  const line = (over: object) => statusLine({ ...calm, visitor: true, ...over });
  const open = line({ problems: [error, { severity: 'warning' }, { severity: 'info' }] });
  assert.equal(open.headline, '2 problems are open.');
  assert.equal(open.lede, '1 error and 1 warning are open, plus 1 note.');
  assert.equal(line({ problems: [error] }).headline, '1 problem is open.');
  assert.equal(line({ dismissed: [error] }).headline, 'No new problems are open.');
  assert.match(line({}).lede, /No problems are open\.$/);
});
