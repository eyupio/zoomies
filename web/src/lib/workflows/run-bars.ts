/**
 * An opened run as time: one bar per job, waiting then running, on one axis.
 *
 * It answers whether the fleet or the workflow was slow, so the mark for
 * waiting is kept from every wait that was not for one of this fleet's runners.
 *
 * shortcut: a pause lifted, or ended by a cancellation, is not told apart, so its minutes
 * count as waiting; record the pause on the job if people are misled by it.
 */
import type { Job } from '$lib/api/types';
import { NO_VALUE, formatDuration, toMillis } from '$lib/format';
import { neverRan } from '$lib/jobs/never-ran';

export interface BarPart {
  kind: 'other' | 'wait' | 'run';
  /** Milliseconds from the start of the axis. */
  from: number;
  to: number;
}

/** One figure of a bar and what it counts. A wait that was nobody's here is text alone. */
export interface BarWord {
  figure?: string;
  text: string;
  /** Still counting. */
  live?: boolean;
}

export interface RunBar {
  job: Job;
  parts: BarPart[];
  /** The figures beside the bar, which say all that the bar does. */
  words: BarWord[];
}

export interface RunBars {
  bars: RunBar[];
  /** The length of the axis in milliseconds. */
  span: number;
  /** Whether a bar still grows. */
  live: boolean;
  /** How many jobs belong to attempts before the latest, and are not drawn. */
  earlier: number;
}

/** Less than this between GitHub queueing a job and a pool claiming it is the delivery on its way. */
const DELIVERY_MS = 10_000;

/** Why a job is not waiting for one of this fleet's runners, or '' when it is. */
function otherWait(job: Job, started: number | null): string {
  if (job.state === 'waiting') return 'held by GitHub';
  // Cancelling a run pauses its queued jobs too, and nobody paused those.
  if (job.provisioning === 'paused' && !job.cancel_requested_at) return 'paused by an operator';
  if (job.provisioning === 'deleted') return 'removed from the queue';
  if (job.matched !== false) return '';
  if (job.hosted) return 'waiting for a hosted runner';
  return started === null ? 'with no pool to run it' : 'waiting for a runner elsewhere';
}

function barOf(job: Job, now: number): RunBar {
  const started = neverRan(job) ? null : toMillis(job.started_at);
  const queued = toMillis(job.queued_at) ?? started;
  if (queued === null || job.conclusion === 'skipped')
    return {
      job,
      parts: [],
      words: [{ text: job.conclusion === 'skipped' ? 'Skipped' : NO_VALUE }],
    };

  const parts: BarPart[] = [];
  const words: BarWord[] = [];
  const add = (kind: BarPart['kind'], from: number, to: number, what: string, live = false) => {
    if (to > from) parts.push({ kind, from, to });
    const figure = formatDuration(to - from);
    if (kind === 'other') words.push({ text: `${figure} ${what}` });
    else words.push({ figure, text: live ? `${what} so far` : what, live });
  };

  const done = toMillis(job.completed_at) ?? now;
  const waitEnd = Math.max(queued, started ?? done);
  const waiting = started === null && job.state !== 'completed';
  // Over before it entered the queue, as one refused in its deployment review is.
  if (started === null && !waiting && done <= queued)
    return { job, parts, words: [{ text: 'never started' }] };
  const reason = otherWait(job, started);
  if (reason) {
    add('other', queued, waitEnd, reason);
  } else {
    // Kept inside the wait: a refused deployment is only claimed as it ends.
    const eligible = Math.min(toMillis(job.eligible_at) ?? queued, waitEnd);
    const late = eligible - queued >= DELIVERY_MS;
    const from = late ? eligible : queued;
    const until = Math.max(from, Math.min(toMillis(job.cancel_requested_at) ?? waitEnd, waitEnd));
    if (late) add('other', queued, from, 'before a pool could take it');
    if (until > from || !late) add('wait', from, until, 'waiting', waiting && until === waitEnd);
    if (until < waitEnd) add('other', until, waitEnd, 'being cancelled');
  }
  if (started !== null) {
    add('run', waitEnd, Math.max(waitEnd, done), 'running', job.state !== 'completed');
  } else if (!waiting) {
    words.push({ text: 'never started' });
  }
  return { job, parts, words };
}

/** The latest attempt of a run's jobs, in the order they were queued. */
export function runBars(jobs: readonly Job[], now: number): RunBars {
  const latest = jobs.reduce((most, job) => Math.max(most, job.run_attempt ?? 1), 1);
  const drawn = jobs.filter((job) => (job.run_attempt ?? 1) === latest);
  const bars = drawn
    .map((job) => barOf(job, now))
    .sort((a, b) => (a.parts[0]?.from ?? Infinity) - (b.parts[0]?.from ?? Infinity) || 0);
  const parts = bars.flatMap((bar) => bar.parts);
  const start = parts.reduce((first, part) => Math.min(first, part.from), Infinity);
  let span = 0;
  for (const part of parts) {
    part.from -= start;
    part.to -= start;
    span = Math.max(span, part.to);
  }
  return {
    bars,
    span,
    live: drawn.some((job) => job.state !== 'completed'),
    earlier: jobs.length - drawn.length,
  };
}
