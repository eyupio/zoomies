import { test } from 'node:test';
import assert from 'node:assert/strict';
import type { Host, Problem } from '../src/lib/api/types.ts';
import { healthSummary, type DoctorReport, type DoctorResult } from '../src/lib/hosts/health.ts';
import {
  HEALTH_FILTERS,
  attentionDetail,
  emptyCopy,
  filterSentence,
  healthCounts,
  healthFilterFrom,
  hostsFor,
  inFilter,
  needsAttention,
  type HealthCounts,
} from '../src/lib/hosts/health-filter.ts';

const now = Date.parse('2026-10-04T10:00:00Z');
const MINUTE = 60_000;

function result(id: string, status: DoctorResult['status']): DoctorResult {
  return {
    id,
    title: id,
    tier: 'safe',
    status,
    current: '',
    recommended: '',
    rationale: '',
    actionable: false,
  };
}

/**
 * The controller's count of a report, written out as a stand-in for the real one
 * (hosttune.Report.Summary), because the bucket reads `summary` through the pill
 * and a fixture without one would be "No report" every time. That this agrees
 * with a real controller is the host-health Playwright spec's to prove.
 */
function summaryOf(results: DoctorResult[], reboot: boolean): DoctorReport['summary'] {
  const out = { counted: 0, warnings: 0, errors: 0, skipped: 0, suggestions: 0, accepted: 0 };
  for (const r of results) {
    if (reboot && r.id === 'kernel.pending' && r.status === 'warn') continue;
    out.counted++;
    if (r.status === 'warn') out.warnings++;
    if (r.status === 'error') out.errors++;
    if (r.status === 'skip') out.skipped++;
  }
  return out;
}

function report(
  results: DoctorResult[],
  { reboot = false, container = false, age = 0 } = {},
): DoctorReport {
  return {
    checked_at: new Date(now - age).toISOString(),
    os: 'linux',
    distro: 'ubuntu 24.04',
    container,
    reboot_pending: reboot,
    results,
    summary: summaryOf(results, reboot),
  };
}

// `healthy` has no default on purpose: a default parameter would turn an explicit
// `undefined` into `true`, and "the payload left it out" is a case worth testing.
function host(doctor: DoctorReport | undefined, healthy?: boolean) {
  return { doctor, healthy } satisfies Pick<Host, 'doctor' | 'healthy'>;
}

/** A host whose agent is connected, which is what nearly every case wants. */
function connected(doctor: DoctorReport | undefined) {
  return host(doctor, true);
}

/** The filters a host is in, All aside. */
function filtersOf(h: Parameters<typeof needsAttention>[0]): string[] {
  return HEALTH_FILTERS.map((o) => o.value).filter((v) => v !== 'all' && inFilter(h, v, now));
}

const ok = [result('disk.space', 'ok')];

test('a host that has sent no OS report is in No report', () => {
  assert.equal(inFilter(connected(undefined), 'no-report', now), true);
});

// The pill calls a report that arrived without the controller's count "Health
// unavailable", and healthSummary also calls a missing report stale. If the
// stale test ran first, both would land in Report stale and the chip called No
// report would be empty for the one host it exists to find.
test('a report that arrived without the controller’s count is No report, not stale', () => {
  const r = report(ok);
  delete (r as Partial<DoctorReport>).summary;
  assert.equal(inFilter(connected(r), 'no-report', now), true);
});

test('a fresh report with an error, a warning or only a pending reboot needs attention', () => {
  assert.equal(needsAttention(connected(report([result('disk.space', 'error')])), now), true);
  assert.equal(needsAttention(connected(report([result('disk.space', 'warn')])), now), true);
  assert.equal(needsAttention(connected(report(ok, { reboot: true })), now), true);
});

test('a fresh report with nothing to do, or nothing it can say, is in no bucket at all', () => {
  assert.deepEqual(filtersOf(connected(report(ok))), []);
  // Every check skipped is "Checks unavailable", which is not a finding.
  assert.deepEqual(filtersOf(connected(report([result('disk.space', 'skip')]))), []);
  assert.deepEqual(filtersOf(connected(report([]))), []);
});

// The pill ignores a container's findings and its reboot flag, because the
// controller raises nothing for them. A filter that counted them would put a
// host in "Need attention" that nothing else on the page, or in the problems
// drawer, says needs it.
test('a container’s partial report is never counted, whatever it found', () => {
  const partial = report([result('environment', 'warn'), result('disk.space', 'error')], {
    reboot: true,
    container: true,
  });
  assert.deepEqual(filtersOf(connected(partial)), []);
});

// Mirrors the strict `>` in healthSummary. If the threshold moves, this fails,
// and so do the "three minutes" strings in the chip titles and the empty state,
// which is the point: they are written for this number.
test('a report is stale only once it is older than three minutes', () => {
  const errored = [result('disk.space', 'error')];
  assert.equal(needsAttention(connected(report(errored, { age: 3 * MINUTE })), now), true);
  assert.equal(inFilter(connected(report(errored, { age: 3 * MINUTE + 1 })), 'stale', now), true);
});

test('a host whose agent is not connected is stale, even with a fresh report', () => {
  const fresh = report([result('disk.space', 'error')]);
  assert.equal(inFilter(host(fresh, false), 'stale', now), true);
  // A payload that leaves `healthy` out (the generated type makes it optional)
  // reads as reachable, as the card's pill does. If the bucket ever read
  // `healthy === true` instead, this host would land in Report stale while its
  // pill still said warnings, and the tile and the pill would disagree.
  assert.equal(host(fresh).healthy, undefined, 'the fixture must really omit it');
  assert.equal(needsAttention(host(fresh), now), true);
});

// Its pill is the neutral "Report stale", not the amber one, so the
// chip that says "Need attention" must not hold it.
test('a stale host that is also waiting for a reboot is stale, not attention', () => {
  const waiting = report(ok, { reboot: true, age: 4 * MINUTE });
  assert.equal(healthSummary(waiting, now).label, 'Report stale');
  assert.equal(inFilter(connected(waiting), 'stale', now), true);
});

// The tile, the chip and the card's pill must agree, and the only way to be sure
// they always do is to ask the pill. This walks every shape of report the page
// can meet and checks the bucket against the pill's own words.
test('with no problem filed, a host needs attention exactly when it is gone or its pill is amber or red and current', () => {
  const shapes: Array<[string, Pick<Host, 'doctor' | 'healthy'>]> = [
    ['no report', connected(undefined)],
    ['clean', connected(report(ok))],
    ['warning', connected(report([result('a', 'warn')]))],
    ['error', connected(report([result('a', 'error')]))],
    ['reboot only', connected(report(ok, { reboot: true }))],
    ['error and reboot', connected(report([result('a', 'error')], { reboot: true }))],
    ['skipped', connected(report([result('a', 'skip')]))],
    ['empty', connected(report([]))],
    ['container', connected(report([result('a', 'warn')], { reboot: true, container: true }))],
    ['old error', connected(report([result('a', 'error')], { age: 10 * MINUTE }))],
    ['old reboot', connected(report(ok, { reboot: true, age: 10 * MINUTE }))],
    ['unknown reachability error', host(report([result('a', 'error')]))],
    ['unreachable error', host(report([result('a', 'error')]), false)],
    ['unreachable clean', host(report(ok), false)],
  ];
  for (const [name, h] of shapes) {
    const pill = h.doctor?.summary ? healthSummary(h.doctor, now, h.healthy) : undefined;
    const expected =
      h.healthy === false ||
      (pill !== undefined && !pill.stale && ['danger', 'pending'].includes(pill.tone));
    assert.equal(needsAttention(h, now), expected, name);
  }
});

// The shortfall is the point: a clean host is in none of the three, and the
// page says so rather than letting the chips look as though they sum to All.
test('the filters do not add up to All, because a clean host is in none of them', () => {
  const hosts = [
    connected(undefined),
    connected(report(ok)),
    connected(report([result('a', 'warn')])),
    connected(report(ok, { reboot: true })),
    connected(report(ok, { age: 5 * MINUTE })),
    host(report(ok), false),
    connected(report([], { container: true })),
  ];
  const counts = healthCounts(hosts, now);
  assert.equal(counts.all, hosts.length);
  assert.deepEqual(
    [counts.attention, counts.stale, counts['no-report']],
    [3, 2, 1],
    'a host whose agent has gone needs attention, and its last report is stale',
  );
});

test('filtering by All hands back the same array, and a bucket keeps only its hosts', () => {
  const warned = { ...connected(report([result('a', 'warn')])), id: 'warned' };
  const clean = { ...connected(report(ok)), id: 'clean' };
  const silent = { ...connected(undefined), id: 'silent' };
  const hosts = [warned, clean, silent];
  assert.equal(hostsFor(hosts, 'all', now), hosts);
  assert.deepEqual(
    hostsFor(hosts, 'attention', now).map((h) => h.id),
    ['warned'],
  );
  assert.deepEqual(
    hostsFor(hosts, 'no-report', now).map((h) => h.id),
    ['silent'],
  );
  assert.deepEqual(hostsFor(hosts, 'stale', now), []);
});

// An unknown value in the address is what somebody typed or an old bookmark
// carried. Showing every host is what no filter means; an empty page would look
// like good news about a fleet nobody had checked.
test('an address that names no filter shows every host', () => {
  for (const raw of ['bogus', '', 'Attention', 'ATTENTION', 'none', 'all ']) {
    assert.equal(healthFilterFrom(raw), 'all', JSON.stringify(raw));
  }
  for (const option of HEALTH_FILTERS) assert.equal(healthFilterFrom(option.value), option.value);
});

test('the chips are named as the page promises, in order', () => {
  assert.deepEqual(
    HEALTH_FILTERS.map((option) => option.label),
    ['All', 'Need attention', 'Report stale', 'No report'],
  );
});

test('the sentence under the chips names the filter, and is empty for All', () => {
  assert.equal(filterSentence('all', 3, 3), '');
  assert.equal(
    filterSentence('attention', 2, 5),
    'Showing 2 of 5 hosts: a warning or an error, an OS setting below the recommendation, or a reboot pending.',
  );
  assert.equal(
    filterSentence('no-report', 0, 1),
    'Showing 0 of 1 host: no OS report has arrived from the agent yet.',
  );
});

function counted(over: Partial<HealthCounts>): HealthCounts {
  return { all: 3, attention: 0, stale: 0, 'no-report': 0, ...over };
}

const ATTENTION =
  'A warning or an error, an OS setting below the recommendation, or a reboot pending';

// Zero beside hosts that have said nothing must not read as a clean bill of
// health, which is what a bare "0" on an amber tile would be.
test('the tile says how many hosts are silent only when none needs attention', () => {
  assert.equal(
    attentionDetail(counted({ stale: 1, 'no-report': 2 })),
    '3 without a current OS report',
  );
  assert.equal(attentionDetail(counted({ attention: 1, stale: 1 })), ATTENTION);
  assert.equal(attentionDetail(counted({})), ATTENTION);
});

test('an empty Need attention view mentions silent hosts only when there are some', () => {
  const quiet = emptyCopy('attention', counted({}));
  assert.equal(quiet.title, 'No host needs attention');
  assert.doesNotMatch(quiet.description, /no current report/);
  // A warning about several hosts names none of them as its target, so it can
  // stand in the problems list beside this sentence.
  assert.match(quiet.description, /No host has a warning or an error of its own\./);
  assert.match(quiet.description, /about several hosts at once.* is in the problems list\./);

  const one = emptyCopy('attention', counted({ 'no-report': 1 }));
  assert.match(one.description, /1 host has no current report, so nothing is known about it yet\./);

  const two = emptyCopy('attention', counted({ stale: 1, 'no-report': 1 }));
  assert.match(
    two.description,
    /2 hosts have no current report, so nothing is known about them yet\./,
  );
});

test('an empty Report stale view says how many have never reported, and an empty No report view says why it matters', () => {
  assert.equal(emptyCopy('stale', counted({})).title, 'No stale reports');
  assert.doesNotMatch(emptyCopy('stale', counted({})).description, /not reported at all/);
  assert.match(
    emptyCopy('stale', counted({ 'no-report': 1 })).description,
    /1 host has not reported at all\./,
  );
  assert.match(
    emptyCopy('stale', counted({ 'no-report': 3 })).description,
    /3 hosts have not reported at all\./,
  );
  const none = emptyCopy('no-report', counted({}));
  assert.equal(none.title, 'Every host has reported');
  assert.match(none.description, /from before OS reports, or one that has only just joined/);
  // The old copy sent people to a service that a native host does not have.
  assert.doesNotMatch(none.description, /health service/);
});

// "Need attention 0" stood over a throttled host, one that had stopped
// answering and one with a disk 94% full, because only the OS report was asked.
test('a host with a warning or an error against it needs attention, whatever its OS report says', () => {
  const clean = { ...connected(report(ok)), id: 'a' };
  const problem = (over: Partial<Problem>): Problem => ({
    code: 'host.disk_reserve',
    severity: 'warning',
    audience: 'fleet',
    title: 't',
    detail: '',
    fix: '',
    target_kind: 'host',
    target_id: 'a',
    ...over,
  });
  const needs = (h: Parameters<typeof needsAttention>[0], problems: Problem[] = []) =>
    needsAttention(h, now, problems);
  assert.equal(needs(clean, [problem({})]), true);
  assert.equal(needs(clean, [problem({ severity: 'error' })]), true);
  assert.equal(needs(clean, [problem({ severity: 'info' })]), false);
  assert.equal(needs(clean, [problem({ target_id: 'b' })]), false);
  assert.equal(needs(clean, [problem({ target_kind: 'pool' })]), false);
  // A stale report has a filter of its own, and a second count of it here would
  // be every host behind a slow agent.
  assert.equal(needs(clean, [problem({ code: 'host.health_stale' })]), false);
  // The controller files one problem for several throttled hosts and names none
  // of them as its target, so the host's own throttle answers.
  assert.equal(needs({ ...clean, throttle: { level: 1 } }), true);
  assert.equal(needs({ ...clean, healthy: false }), true);
  // Nothing is placed on it until its agent is updated, and no problem is filed.
  assert.equal(needs({ ...clean, incompatible: true }), true);
  // A retired record is kept for its history, never answers again and cannot be
  // removed, so counting it would leave a number nobody can clear.
  assert.equal(needs({ ...clean, healthy: false, retired: true }, [problem({})]), false);
  const silent = { ...connected(undefined), id: 'a' };
  assert.equal(needs(silent), false);
  assert.equal(needs(silent, [problem({})]), true);
  // Both, because both are true and each filter answers its own question.
  const counts = healthCounts([silent], now, [problem({})]);
  assert.deepEqual([counts.attention, counts['no-report']], [1, 1]);
});
