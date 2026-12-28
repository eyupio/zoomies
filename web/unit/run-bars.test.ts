import { test } from 'node:test';
import assert from 'node:assert/strict';
import type { Job } from '../src/lib/api/types.ts';
import { runBars, type RunBar } from '../src/lib/workflows/run-bars.ts';

const START = Date.UTC(2026, 11, 27, 12, 0, 0);
const at = (minutes: number) => new Date(START + minutes * 60_000).toISOString();
const NOW = START + 14 * 60_000;

function job(id: string, fields: Partial<Job>): Job {
  return { id, job_name: id, run_attempt: 1, matched: true, queued_at: at(0), ...fields };
}
const ran = (id: string, queued: number, started: number, done: number, more: Partial<Job> = {}) =>
  job(id, {
    state: 'completed',
    conclusion: 'success',
    queued_at: at(queued),
    eligible_at: at(queued),
    started_at: at(started),
    completed_at: at(done),
    ...more,
  });
const waiting = (id: string, queued: number, more: Partial<Job> = {}) =>
  job(id, { state: 'queued', queued_at: at(queued), eligible_at: at(queued), ...more });

const said = (bar: RunBar) =>
  bar.words.map(({ figure, text }) => (figure ? `${figure} ${text}` : text)).join(', ');

test('every bar is drawn from the moment the first job of the run was queued', () => {
  const { span, bars } = runBars([ran('test', 5, 7, 10), ran('build', 0, 1, 5)], NOW);
  assert.equal(span, 10 * 60_000);
  assert.deepEqual(
    bars.map((bar) => bar.job.id),
    ['build', 'test'],
  );
  assert.deepEqual(
    bars[1]!.parts.map(({ kind, from, to }) => [kind, from / 60_000, to / 60_000]),
    [
      ['wait', 5, 7],
      ['run', 7, 10],
    ],
  );
  assert.equal(said(bars[1]!), '2m 00s waiting, 3m 00s running');
});

test('a job still going is drawn up to now, and says so far', () => {
  const { span, bars } = runBars(
    [
      ran('lint', 0, 1, 2),
      waiting('test', 4),
      job('build', { state: 'in_progress', started_at: at(1) }),
    ],
    NOW,
  );
  assert.equal(span, 14 * 60_000);
  assert.equal(said(bars.find((bar) => bar.job.id === 'test')!), '10m 00s waiting so far');
  assert.equal(
    said(bars.find((bar) => bar.job.id === 'build')!),
    '1m 00s waiting, 13m 00s running so far',
  );
  // Only the figure still counting is drawn as one.
  assert.deepEqual(
    bars.find((bar) => bar.job.id === 'build')!.words.map((word) => word.live),
    [false, true],
  );
  assert.equal(runBars([ran('lint', 0, 1, 2)], NOW).live, false);
  assert.equal(runBars([waiting('test', 4)], NOW).live, true);
});

// The colour for waiting accuses the fleet, so it is kept from every wait that was not the fleet's.
test('runners are not blamed for a wait that was not for one of them', () => {
  const told = (fields: Partial<Job>) => {
    const bar = runBars([waiting('job', 4, fields)], NOW).bars[0]!;
    return [bar.parts.map((part) => part.kind).join(), said(bar)];
  };
  assert.deepEqual(told({ provisioning: 'paused' }), ['other', '10m 00s paused by an operator']);
  assert.deepEqual(told({ provisioning: 'deleted' }), ['other', '10m 00s removed from the queue']);
  assert.deepEqual(told({ matched: false, eligible_at: undefined }), [
    'other',
    '10m 00s with no pool to run it',
  ]);
  assert.deepEqual(told({ matched: false, hosted: true, eligible_at: undefined }), [
    'other',
    '10m 00s waiting for a hosted runner',
  ]);
  assert.deepEqual(told({ state: 'waiting', eligible_at: undefined }), [
    'other',
    '10m 00s held by GitHub',
  ]);
});

test('only the wait after the fleet could first act is a wait for a runner', () => {
  const { bars } = runBars([ran('test', 0, 6, 8, { eligible_at: at(5) })], NOW);
  assert.deepEqual(
    bars[0]!.parts.map(({ kind, from, to }) => [kind, from / 60_000, to / 60_000]),
    [
      ['other', 0, 5],
      ['wait', 5, 6],
      ['run', 6, 8],
    ],
  );
  assert.equal(
    said(bars[0]!),
    '5m 00s before a pool could take it, 1m 00s waiting, 2m 00s running',
  );
  // The seconds a delivery spends on its way are not worth a mark of their own.
  const soon = ran('test', 0, 6, 8, { eligible_at: new Date(START + 3_000).toISOString() });
  assert.equal(said(runBars([soon], NOW).bars[0]!), '6m 00s waiting, 2m 00s running');
});

test('a job that never ran says how it ended', () => {
  const cancelled = job('a', { state: 'completed', conclusion: 'cancelled', completed_at: at(3) });
  assert.equal(said(runBars([cancelled], NOW).bars[0]!), '3m 00s waiting, never started');
  const skipped = job('b', { state: 'completed', conclusion: 'skipped', completed_at: at(0) });
  const { bars } = runBars([skipped], NOW);
  assert.deepEqual([bars[0]!.parts, said(bars[0]!)], [[], 'Skipped']);
});

const ended = (more: Partial<Job>) =>
  runBars(
    [
      job('job', {
        state: 'completed',
        conclusion: 'cancelled',
        eligible_at: at(0),
        completed_at: at(9),
        ...more,
      }),
    ],
    NOW,
  ).bars[0]!;
const kinds = (more: Partial<Job>) => ended(more).parts.map((part) => part.kind);

// GitHub stamps started_at on such a job with the time it was queued, which drew the fleet's wait
// as the workflow's own slowness.
test('a job cancelled in the queue was waiting, whatever start GitHub gives it', () => {
  assert.equal(said(ended({ started_at: at(0) })), '9m 00s waiting, never started');
  // One cancelled in its deployment review was never in the queue at all.
  assert.equal(said(ended({ queued_at: at(9), eligible_at: at(9) })), 'never started');
  assert.equal(
    said(ended({ started_at: at(1), runner_name: 'one' })),
    '1m 00s waiting, 8m 00s running',
  );
});

// The API gives the same job a wait and a running time, and reads a host's stamp as proof it ran.
test('a job stamped with a host ran there, whether or not its runner was named', () => {
  assert.equal(
    said(ended({ started_at: at(1), host_id: 'one' })),
    '1m 00s waiting, 8m 00s running',
  );
});

test('runners are not blamed for a wait that ended before it could be theirs', () => {
  assert.deepEqual(kinds({ provisioning: 'paused' }), ['other']);
  assert.equal(
    said(ended({ provisioning: 'paused' })),
    '9m 00s paused by an operator, never started',
  );
  assert.equal(
    said(ended({ matched: false, eligible_at: undefined, started_at: at(0) })),
    '9m 00s with no pool to run it, never started',
  );
  // A held deployment that was refused is claimed only as it ends.
  assert.equal(
    said(ended({ eligible_at: at(9.1) })),
    '9m 00s before a pool could take it, never started',
  );
});

// Zoomies pauses what it cancels, so that pause is not one an operator made.
test('a job being cancelled is not called paused, and its wait stops at the cancellation', () => {
  const { bars } = runBars(
    [waiting('job', 4, { provisioning: 'paused', cancel_requested_at: at(12) })],
    NOW,
  );
  assert.equal(said(bars[0]!), '8m 00s waiting, 2m 00s being cancelled');
  assert.deepEqual(
    bars[0]!.parts.map((part) => part.kind),
    ['wait', 'other'],
  );
});

// An attempt from yesterday on the same axis would leave today's as a sliver.
test('only the latest attempt is drawn, and the earlier ones are counted', () => {
  const { bars, span, earlier } = runBars(
    [
      ran('build', 0, 1, 5),
      ran('test', 0, 1, 5),
      ran('test', 600, 601, 603, { id: 'again', run_attempt: 2 }),
    ],
    NOW,
  );
  assert.deepEqual(
    bars.map((bar) => bar.job.id),
    ['again'],
  );
  assert.equal(span, 3 * 60_000);
  assert.equal(earlier, 2);
});

test('clocks that disagree never draw a bar backwards', () => {
  const { bars } = runBars([ran('test', 5, 4, 3)], NOW);
  for (const part of bars[0]!.parts) assert.ok(part.to > part.from && part.from >= 0);
});
