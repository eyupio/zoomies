/**
 * An opened run as time: one bar per job, waiting then running, on one axis.
 *
 * It answers whether the fleet or the workflow was slow, so the mark for
 * waiting is kept from every wait that was not for one of this fleet's runners.
 *
 * shortcut: a pause that was lifted leaves nothing on the job, so its minutes
 * count as waiting; record the pause on the job if people are misled by it.
 */
import type { Job } from '$lib/api/types';
import { NO_VALUE, formatDuration, toMillis } from '$lib/format';

export interface BarPart {
  kind: 'other' | 'wait' | 'run';
  /** Milliseconds from the start of the axis. */
  from: number;
  to: number;
}

export interface RunBar {
  job: Job;
  parts: BarPart[];
  /** The figures beside the bar, which say all that the bar does. */
  words: string;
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
function otherWait(job: Job): string {
  if (job.state === 'waiting') return 'held by GitHub';
  if (job.state === 'queued' && job.provisioning === 'paused') return 'paused by an operator';
  if (job.state === 'queued' && job.provisioning === 'deleted') return 'removed from the queue';
  if (job.matched !== false) return '';
  if (job.hosted) return 'waiting for a hosted runner';
  return job.state === 'queued' ? 'with no pool to run it' : 'waiting for a runner elsewhere';
}

function barOf(job: Job, now: number): RunBar {
  const started = toMillis(job.started_at);
  const queued = toMillis(job.queued_at) ?? started;
  if (queued === null || job.conclusion === 'skipped')
    return { job, parts: [], words: job.conclusion === 'skipped' ? 'Skipped' : NO_VALUE };

  const parts: BarPart[] = [];
  const words: string[] = [];
  const add = (kind: BarPart['kind'], from: number, to: number, what: string) => {
    if (to > from) parts.push({ kind, from, to });
    words.push(`${formatDuration(to - from)} ${what}`);
  };

  const done = toMillis(job.completed_at) ?? now;
  const waitEnd = Math.max(queued, started ?? done);
  const waiting = started === null && job.state !== 'completed';
  const reason = otherWait(job);
  const eligible = toMillis(job.eligible_at);
  if (reason) {
    add('other', queued, waitEnd, reason);
  } else {
    let from = queued;
    if (eligible !== null && eligible - queued >= DELIVERY_MS && eligible < waitEnd) {
      add('other', queued, eligible, 'before a pool could take it');
      from = eligible;
    }
    add('wait', from, waitEnd, waiting ? 'waiting so far' : 'waiting');
  }
  if (started !== null) {
    const running = job.state !== 'completed';
    add('run', waitEnd, Math.max(waitEnd, done), running ? 'running so far' : 'running');
  } else if (!waiting) {
    words.push('never started');
  }
  return { job, parts, words: words.join(', ') };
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
