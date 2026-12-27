/**
 * The link from a moment on a host's capacity chart to the jobs that ran there
 * then, and the words the Jobs page's chip says it in.
 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { hostJobsHref, runningWords } from '../src/lib/jobs/running-window.ts';

const at = (h: number, m: number, s = 0, day = 27) => new Date(2026, 11, day, h, m, s);
const iso = (d: Date) => d.toISOString();
const NOW = at(18, 0).getTime();
// The browser's locale writes a clock its own way, so a test reads one from it.
const clock = (d: Date, seconds = false) =>
  d
    .toLocaleTimeString(undefined, {
      hour: 'numeric',
      minute: '2-digit',
      ...(seconds ? { second: '2-digit' } : {}),
    })
    .replace(/\s*[AP]M$/, '')
    .replace(/^0/, '');

test('a chosen moment opens the jobs of its whole span, with no status', () => {
  const url = new URL(
    hostJobsHref('h/1', { from: at(15, 24).getTime(), to: at(15, 39).getTime() }),
    'http://x',
  );
  assert.equal(url.pathname, '/jobs');
  assert.equal(url.searchParams.get('host_id'), 'h/1');
  assert.equal(url.searchParams.get('running_since'), iso(at(15, 24)));
  assert.equal(url.searchParams.get('running_until'), iso(at(15, 39)));
  assert.equal(url.searchParams.get('state'), null);
});

test('no chosen moment opens the jobs running there now', () => {
  assert.equal(hostJobsHref('h1', null), '/jobs?host_id=h1&state=in_progress');
});

test('a window today is said in the clock alone, joined by a word', () => {
  const words = runningWords(iso(at(15, 24)), iso(at(15, 39)), NOW);
  assert.match(words, new RegExp(`${clock(at(15, 24))} to ${clock(at(15, 39))}`));
  assert.doesNotMatch(words, /27|–/);
});

test('a window on another day names the day', () => {
  assert.match(runningWords(iso(at(3, 24, 0, 25)), iso(at(3, 39, 0, 25)), NOW), /25/);
  const across = runningWords(iso(at(23, 55, 0, 25)), iso(at(0, 10, 0, 26)), NOW);
  assert.match(across, /25.* to .*26/);
});

test('a window finer than a minute says its seconds', () => {
  assert.ok(
    runningWords(iso(at(15, 24, 10)), iso(at(15, 24, 20)), NOW).includes(
      clock(at(15, 24, 10), true),
    ),
  );
});

test('one bound is said alone, and an unreadable one is not said', () => {
  assert.match(runningWords(iso(at(15, 24)), '', NOW), /^since /);
  assert.match(runningWords('', iso(at(15, 24)), NOW), /^before /);
  assert.match(runningWords('nonsense', iso(at(15, 24)), NOW), /^before /);
  assert.equal(runningWords('nonsense', '', NOW), '');
  // Backwards is the server's to refuse; the chip must not take the page down first.
  assert.notEqual(runningWords(iso(at(15, 39)), iso(at(15, 24)), NOW), '');
});
