/**
 * Which hosts the Hosts page's filter row holds, and how many there are in each.
 *
 * Route-only, and a module of its own rather than more of health.ts: that file
 * is in the app shell (the feed imports from it), so anything added there spends
 * shell bytes that only this page would use.
 *
 *  - "Need attention" is every host something is wrong with: the controller's
 *    problem list holds a warning or an error for it, it has stopped answering,
 *    its agent is incompatible, it is throttled, or its OS pill is amber or red (healthSummary, exactly as
 *    the card asks it). It used to be the pill alone, and stood at 0 over a
 *    throttled host and a host that had gone.
 *  - "Report stale" and "No report" are about the OS report and nothing else, so
 *    a host can be in one of them and need attention as well. An old report's
 *    amber or red does not count towards attention: it may no longer be true.
 *  - A clean host is in none, so the counts do not add up to All.
 *  - The page goes stale at three minutes, where the controller's own
 *    `host.health_stale` problem waits ten, so a count here can be higher than
 *    the problems list for a few minutes. The pill is what the card shows, and
 *    the count follows the card.
 */
import type { Host, Problem } from '$lib/api/types';
import { pluralise } from '../format';
import { healthSummary } from './health';
import { throttled } from '../status';

export const HEALTH_FILTERS = [
  { value: 'all', label: 'All', title: 'Every host.', note: '' },
  {
    value: 'attention',
    label: 'Need attention',
    title: 'A warning or an error, an OS setting below the recommendation, or a reboot pending.',
    note: 'a warning or an error, an OS setting below the recommendation, or a reboot pending.',
  },
  {
    value: 'stale',
    label: 'Report stale',
    title:
      'No OS report in the last three minutes, or the agent is not connected. What the host last reported may still be true.',
    note: 'no OS report in the last three minutes, or the agent is not connected.',
  },
  {
    value: 'no-report',
    label: 'No report',
    title: 'No OS report has arrived from this host’s agent yet.',
    note: 'no OS report has arrived from the agent yet.',
  },
] as const;

export type HealthFilter = (typeof HEALTH_FILTERS)[number]['value'];
export type HealthBucket = Exclude<HealthFilter, 'all'>;
export type HealthCounts = Record<HealthFilter, number>;

/** The host identity and OS report the card reads. */
type Judged = Pick<Host, 'doctor' | 'healthy'> &
  Partial<Pick<Host, 'id' | 'cordoned' | 'incompatible' | 'retired' | 'throttle'>>;

/**
 * The filter a query value names. Exact matches only: an address somebody
 * typed or an older bookmark that names nothing here shows every host, which is
 * what no filter means, rather than an empty page that looks like good news.
 */
export function healthFilterFrom(raw: string): HealthFilter {
  return HEALTH_FILTERS.find((option) => option.value === raw)?.value ?? 'all';
}

/** The OS pill as the filters read it; null where no report, or none that was counted, has come. */
function pillOf(host: Judged, now: number) {
  // "No report" or "Health unavailable": no report, or one that arrived without the
  // controller's count of it. Asked first, because healthSummary also calls a
  // missing report stale and would put it under the wrong filter.
  return host.doctor?.summary ? healthSummary(host.doctor, now, host.healthy) : null;
}

/** Whether something is wrong with this host that somebody should look at. */
export function needsAttention(
  host: Judged,
  now: number,
  problems: readonly Problem[] = [],
): boolean {
  // A retired record is kept for its history and never answers again, so nothing
  // anybody did would take it out of the count.
  if (host.retired) return false;
  if (host.healthy === false || host.incompatible) return true;
  // The controller files one problem for several throttled hosts and names no
  // target, so the host answers for itself. It says nothing of a cordoned one.
  if (throttled(host.throttle) && !host.cordoned) return true;
  if (
    problems.some(
      (problem) =>
        problem.target_kind === 'host' &&
        problem.target_id === host.id &&
        problem.severity !== 'info' &&
        // An old report has a filter of its own.
        problem.code !== 'host.health_stale',
    )
  )
    return true;
  const pill = pillOf(host, now);
  return pill !== null && !pill.stale && (pill.tone === 'danger' || pill.tone === 'pending');
}

/** Whether a filter holds this host. */
export function inFilter(
  host: Judged,
  filter: HealthFilter,
  now: number,
  problems: readonly Problem[] = [],
): boolean {
  switch (filter) {
    case 'attention':
      return needsAttention(host, now, problems);
    case 'stale':
      // Unreachable, an unreadable time, or older than three minutes.
      return pillOf(host, now)?.stale === true;
    case 'no-report':
      return pillOf(host, now) === null;
    default:
      return true;
  }
}

export function healthCounts(
  hosts: readonly Judged[],
  now: number,
  problems: readonly Problem[] = [],
): HealthCounts {
  const count = (filter: HealthFilter) =>
    hosts.filter((host) => inFilter(host, filter, now, problems)).length;
  return {
    all: hosts.length,
    attention: count('attention'),
    stale: count('stale'),
    'no-report': count('no-report'),
  };
}

/** The hosts a filter shows. With All it is the same array, so nothing downstream re-renders for it. */
export function hostsFor<T extends Judged>(
  hosts: readonly T[],
  filter: HealthFilter,
  now: number,
  problems: readonly Problem[] = [],
): readonly T[] {
  if (filter === 'all') return hosts;
  return hosts.filter((host) => inFilter(host, filter, now, problems));
}

/** The line under the chips while a filter is on, or nothing for All. Written for a screen reader as much as for the eye. */
export function filterSentence(filter: HealthFilter, shown: number, total: number): string {
  const note = HEALTH_FILTERS.find((option) => option.value === filter)?.note ?? '';
  return note === '' ? '' : `Showing ${shown} of ${pluralise(total, 'host')}: ${note}`;
}

/**
 * What the band's "Need attention" figure says when it is hovered or focused.
 *
 * Zero beside hosts that have said nothing is not a clean bill of health, and a
 * figure that read "0" with the usual line beside it would be the false calm the
 * filter exists to avoid. So at zero it says how many have no current report.
 */
export function attentionDetail(counts: HealthCounts): string {
  const silent = counts.stale + counts['no-report'];
  if (counts.attention === 0 && silent > 0) return `${silent} without a current OS report`;
  return 'A warning or an error, an OS setting below the recommendation, or a reboot pending';
}

/** What the page says when a filter matches nothing. */
export function emptyCopy(
  filter: HealthBucket,
  counts: HealthCounts,
): { title: string; description: string } {
  const silent = counts.stale + counts['no-report'];
  const has = (n: number) => (n === 1 ? 'has' : 'have');
  if (filter === 'attention') {
    return {
      title: 'No host needs attention',
      description:
        'No host has a warning or an error of its own. A warning about several hosts at once, such as an older agent release, is in the problems list. Every host with a current report is within what Zoomies recommends, and none is waiting for a reboot.' +
        (silent > 0
          ? ` ${pluralise(silent, 'host')} ${has(silent)} no current report, so nothing is known about ${silent === 1 ? 'it' : 'them'} yet.`
          : ''),
    };
  }
  if (filter === 'stale') {
    const none = counts['no-report'];
    return {
      title: 'No stale reports',
      description:
        'Every OS report that has arrived is less than three minutes old, and every host that sent one is connected.' +
        (none > 0 ? ` ${pluralise(none, 'host')} ${has(none)} not reported at all.` : ''),
    };
  }
  return {
    title: 'Every host has reported',
    description:
      'Each host has sent at least one OS report. A host that never does is an agent from before OS reports, or one that has only just joined.',
  };
}
