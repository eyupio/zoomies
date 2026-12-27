import { test } from 'node:test';
import assert from 'node:assert/strict';
import { attentionSentence, needsSomeone } from '../src/lib/problems/attention.ts';

const error = { severity: 'error' as const };
const warning = { severity: 'warning' as const };
const note = { severity: 'info' as const };

// A note's own fix says there is nothing to do, so counting it among the
// things that need a person is a sentence that is not true.
test('notes are mentioned, and never counted as needing anybody', () => {
  assert.equal(
    attentionSentence([error, warning, warning, note], []),
    '1 error and 2 warnings need your attention, plus 1 note.',
  );
  assert.equal(
    attentionSentence([note, note], []),
    'Nothing needs your attention. 2 notes to read.',
  );
  assert.deepEqual([error, note, warning].filter(needsSomeone), [error, warning]);
});

// Putting an error away does not mend it. The all-clear is for a fleet with no
// error in it, dismissed or not.
test('a dismissed error is never an all-clear', () => {
  assert.equal(
    attentionSentence([], [error, error, warning]),
    'Nothing new needs your attention. 3 problems are dismissed, 2 of them errors.',
  );
  assert.equal(
    attentionSentence([], [error]),
    'Nothing new needs your attention. 1 error is dismissed.',
  );
});

// One setting an operator chose on purpose and dismissed must not cost them
// the all-clear for as long as the setting stands.
test('a dismissed warning leaves the all-clear alone', () => {
  assert.equal(attentionSentence([], [warning]), 'Nothing needs your attention.');
  assert.equal(attentionSentence([], []), 'Nothing needs your attention.');
});

test('a visitor reads the same counts, without being asked for anything', () => {
  assert.equal(attentionSentence([error], [], true), '1 error is open.');
  assert.equal(
    attentionSentence([warning, warning, note], [], true),
    '2 warnings are open, plus 1 note.',
  );
  assert.equal(attentionSentence([note], [], true), 'No problems are open. 1 note to read.');
  assert.equal(
    attentionSentence([], [error], true),
    'No new problems are open. 1 error is dismissed.',
  );
});
