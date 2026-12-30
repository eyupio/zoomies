/**
 * The window over when jobs were running, as a link into it and as the words
 * its chip says. Its two bounds are whole instants in the address, seconds and
 * all: a point on the capacity chart can be ten seconds wide.
 */
import { toMillis } from '../format';

/** The jobs on a host during a span, or without one, the jobs running there now. */
export function hostJobsHref(hostId: string, span: { from: number; to: number } | null): string {
  const query = new URLSearchParams({ host_id: hostId });
  if (span) {
    query.set('running_since', new Date(span.from).toISOString());
    query.set('running_until', new Date(span.to).toISOString());
  } else {
    query.set('state', 'in_progress');
  }
  return `/jobs?${query}`;
}

/** "3:24 to 3:39 PM", with the day when it is not today; '' when neither bound can be read. */
export function runningWords(since: string, until: string, now: number = Date.now()): string {
  const from = toMillis(since);
  const to = toMillis(until);
  const bounds = [from, to].filter((at) => at !== null);
  if (bounds.length === 0) return '';
  const today = new Date(now).toDateString();
  const clock = new Intl.DateTimeFormat(undefined, {
    hour: '2-digit',
    minute: '2-digit',
    ...(bounds.some((at) => at % 60_000 !== 0) ? { second: '2-digit' } : {}),
    ...(bounds.some((at) => new Date(at).toDateString() !== today)
      ? { day: 'numeric', month: 'short' }
      : {}),
  });
  if (from === null) return `before ${clock.format(to!)}`;
  if (to === null) return `since ${clock.format(from)}`;
  return clock.formatRange(from, to).replace(/\s*–\s*/, ' to ');
}

/** A bound as the API takes it, read exactly as `runningWords` reads it. */
export function runningBound(value: string): string | undefined {
  const at = toMillis(value);
  return at === null ? undefined : new Date(at).toISOString();
}
