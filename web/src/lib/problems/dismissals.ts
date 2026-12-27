/**
 * The rules for what an operator's dismissals still cover, kept apart from the
 * store that holds them because they are plain enough to test in Node and
 * because the store has three places that must agree on them: what hides a
 * problem, what a sweep may forget, and what is worth sending to the server.
 */
import type { Problem, ProblemDismissal, Severity } from '../api/types';
import { problemKey, problemTypeKey } from './identity';

/** Worst first. The panel, the badge and the summary all read this order. */
export const SEVERITY_ORDER: readonly Severity[] = ['error', 'warning', 'info'];

/** What one of each is called in a sentence an operator reads. */
export const SEVERITY_NOUN: Record<Severity, string> = {
  error: 'error',
  warning: 'warning',
  info: 'note',
};

export function severityOf(problem: Problem): Severity {
  return problem.severity ?? 'info';
}

export function rank(value: Severity): number {
  const i = SEVERITY_ORDER.indexOf(value);
  return i < 0 ? SEVERITY_ORDER.length : i;
}

export interface Dismissal {
  /** The severity that was read. Anything worse comes back. */
  severity: Severity;
  /** When it was dismissed, so the drawer can say how old the decision is. */
  at: string;
  /** Set on a snooze: the moment it expires and the problem becomes active
   * again on its own. Absent on a plain "dismiss until resolved". */
  until?: string;
  /** Which time round it was: the problem's `raised_at`. Absent on a snooze, and
   * on a dismissal from before problems carried one. */
  raisedAt?: string;
  /** What the problem was called, to name a snooze once its problem has cleared. */
  title?: string;
}

export type Dismissals = Record<string, Dismissal>;

export function expired(record: Dismissal, now: number): boolean {
  return record.until !== undefined && new Date(record.until).getTime() <= now;
}

/** Whether two stamps are the same moment. The controller and the browser do not
 * write a time the same way. */
function sameTime(a: string, b: string): boolean {
  return Date.parse(a) === Date.parse(b);
}

/** Whether this decision still hides a problem of the given severity. */
export function covers(record: Dismissal | undefined, problem: Problem, now: number): boolean {
  if (!record || expired(record, now)) return false;
  // The same fault come back after it had cleared was never read. A snooze is for a
  // while, however often its problem comes and goes in it.
  if (
    record.until === undefined &&
    record.raisedAt &&
    problem.raised_at &&
    !sameTime(record.raisedAt, problem.raised_at)
  )
    return false;
  // A warning that has since become an error was never read as an error.
  return rank(severityOf(problem)) >= rank(record.severity);
}

/** What the controller adds to a list it could not finish. */
const PARTIAL_CODE = 'controller.problems_partial';

/**
 * Every key the controller is reporting with when each was raised, or null when it
 * could not check everything. What is missing from such a list may only be unread, and
 * forgetting it brought back everything an operator had put away because one
 * read had failed.
 */
export function reportedKeys(
  problems: readonly Problem[],
): ReadonlyMap<string, string | undefined> | null {
  if (problems.some((p) => p.code === PARTIAL_CODE)) return null;
  return new Map([
    ...problems.map((p) => [problemTypeKey(p), undefined] as const),
    ...problems.map((p) => [problemKey(p), p.raised_at] as const),
  ]);
}

/**
 * The keys a sweep may forget.
 *
 * A plain dismissal is spent when its problem is raised again: the controller
 * watches with every browser closed, so it is what says that a fault cleared and
 * came back. A problem merely missing from a list has not been judged over yet,
 * and the controller forgets the account's dismissal itself when it has.
 *
 * One with no stamp is from before there were any, and is spent the old way, by
 * its problem not being reported. Not on an account, where the controller stamps
 * it and moves it to the name its problem has now.
 *
 * A snooze is never spent by its problem clearing: the operator chose how long,
 * and a queue that drains and refills, or a host that blips, is the very thing a
 * 24 hour snooze is for. It ends when its clock does, and not before.
 *
 * `reported` is `reportedKeys`: null forgets nothing but an expired snooze.
 */
export function spentKeys(
  dismissals: Dismissals,
  reported: ReadonlyMap<string, string | undefined> | null,
  now: number,
  onAccount = false,
): string[] {
  const out: string[] = [];
  for (const [key, record] of Object.entries(dismissals)) {
    if (expired(record, now)) {
      out.push(key);
      continue;
    }
    if (record.until !== undefined || !reported) continue;
    const raised = reported.get(key);
    if (
      record.raisedAt
        ? raised && !sameTime(raised, record.raisedAt)
        : !onAccount && !reported.has(key)
    )
      out.push(key);
  }
  return out;
}

/** The dismissals from before problems were stamped, with the stamp of the problem
 * each is about: what was put away before the upgrade is still put away. */
export function adopted(dismissals: Dismissals, problems: readonly Problem[]): Dismissals {
  const out: Dismissals = {};
  for (const problem of problems) {
    const key = problemKey(problem);
    const record = dismissals[key];
    if (record && !record.until && !record.raisedAt && problem.raised_at)
      out[key] = { ...record, raisedAt: problem.raised_at };
  }
  return out;
}

export interface StandingSnooze {
  key: string;
  /** The problem's title, or the code for a snooze of a whole kind. */
  label: string;
  /** Whether it covers every problem of its kind. */
  kind: boolean;
  until: string;
}

/**
 * The snoozes that are hiding nothing just now, soonest to end first. One that is
 * hiding something is listed with the problem it hides; without this list the rest
 * were on no page at all, still deciding what the bell would say next.
 */
export function standingSnoozes(
  dismissals: Dismissals,
  problems: readonly Problem[],
  now: number,
): StandingSnooze[] {
  const used = new Set<string>();
  for (const problem of problems) {
    const key = [problemKey(problem), problemTypeKey(problem)].find((k) =>
      covers(dismissals[k], problem, now),
    );
    if (key) used.add(key);
  }
  return Object.entries(dismissals)
    .flatMap(([key, record]) => {
      if (record.until === undefined || expired(record, now) || used.has(key)) return [];
      const kind = key.startsWith('type:');
      const label = kind ? key.slice('type:'.length) : record.title || key.split('|')[0]!;
      return [{ key, label, kind, until: record.until }];
    })
    .sort((a, b) => Date.parse(a.until) - Date.parse(b.until));
}

/** What the server holds, in the shape the store keeps. Expired snoozes are
 * left out: the server drops them on read, but a clock that disagrees must not
 * resurrect one. */
export function fromServer(items: readonly ProblemDismissal[], now: number): Dismissals {
  const out: Dismissals = {};
  for (const item of items) {
    const record: Dismissal = {
      severity: item.severity,
      at: item.at ?? new Date(now).toISOString(),
      ...(item.until ? { until: item.until } : {}),
      ...(item.raised_at ? { raisedAt: item.raised_at } : {}),
      ...(item.title ? { title: item.title } : {}),
    };
    if (!expired(record, now)) out[item.key] = record;
  }
  return out;
}

export function toServer(key: string, record: Dismissal): ProblemDismissal {
  return {
    key,
    severity: record.severity,
    at: record.at,
    ...(record.until ? { until: record.until } : {}),
    ...(record.raisedAt ? { raised_at: record.raisedAt } : {}),
    ...(record.title ? { title: record.title } : {}),
  };
}

/**
 * What a browser's older, local-only dismissals add to an account's. Anything
 * the account already holds wins: it was made on purpose, more recently than a
 * copy that has been sitting in a browser, and uploading over it would undo it.
 */
export function carriedOver(
  local: Dismissals,
  remote: Dismissals,
  now: number,
): ProblemDismissal[] {
  return Object.entries(local)
    .filter(([key, record]) => !(key in remote) && !expired(record, now))
    .map(([key, record]) => toServer(key, record));
}
