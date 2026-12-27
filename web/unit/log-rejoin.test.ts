/**
 * What a log shows when its stream reopens.
 *
 * The relay sends the end of the log again each time, so a viewer that lets
 * go while its tab is hidden would repeat them on every visit, and one that
 * started again would lose the reader's place and everything older.
 */
import assert from 'node:assert/strict';
import { test } from 'node:test';

import { RECONNECT_NOTICE, Rejoin } from '../src/lib/logs/build-log.ts';

const lines = (from: number, to: number) =>
  Array.from({ length: to - from }, (_, i) => `line ${from + i}\n`).join('');

test('only what is new is shown after the lines already on screen', () => {
  assert.equal(new Rejoin(lines(0, 5)).take(lines(0, 8)), lines(5, 8));
});

test('the replay may begin part of the way through what is on screen', () => {
  assert.equal(new Rejoin(lines(0, 3000)).take(lines(2100, 3100)), lines(3000, 3100));
});

test('the join is found however the replay is cut into chunks', () => {
  const fresh = lines(2, 9);
  for (const size of [1, 3, 7, 20]) {
    const join = new Rejoin(lines(0, 5));
    let shown = '';
    for (let i = 0; i < fresh.length; i += size) shown += join.take(fresh.slice(i, i + size));
    assert.equal(shown, lines(5, 9), `chunks of ${size}`);
  }
});

test('a line that was cut off when the stream was let go is finished, not repeated', () => {
  assert.equal(new Rejoin('one\ntwo\nthr').take('one\ntwo\nthree\nfour\n'), 'ee\nfour\n');
});

test('windows line endings join too, even when a chunk ends between the two characters', () => {
  const join = new Rejoin('one\ntwo\n');
  assert.equal(join.take('one\r'), '');
  assert.equal(join.take('\ntwo\r\nthree\r\n'), 'three\n');
});

test('nothing new shows nothing, and no notice about it', () => {
  assert.equal(new Rejoin(lines(0, 5)).take(lines(0, 5)), '');
});

test('when more was written than the replay holds, the gap is marked and nothing is hidden', () => {
  assert.equal(new Rejoin(lines(0, 5)).take(lines(50, 60)), RECONNECT_NOTICE + lines(50, 60));
});

test('a replay that parts from what is on screen is shown whole from where it began', () => {
  const join = new Rejoin('one\ntwo\nthree\n');
  assert.equal(join.take('one\ntw'), '');
  assert.equal(join.take('elve\n'), `${RECONNECT_NOTICE}one\ntwelve\n`);
});

test('with nothing on screen there is nothing to join and no notice', () => {
  assert.equal(new Rejoin('').take(lines(0, 3)), lines(0, 3));
});

test('one line in common is a coincidence, and the gap is still marked', () => {
  const replay = `\n${lines(500, 503)}`;
  assert.equal(new Rejoin(`${lines(0, 20)}\n`).take(replay), RECONNECT_NOTICE + replay);
});

test('a log of one repeated line joins without hanging the tab', () => {
  const same = 'waiting\n'.repeat(10_000);
  const from = performance.now();
  new Rejoin(same).take(`${same}done\n`);
  assert.ok(performance.now() - from < 3000);
});

test('a log of one repeated line that ends in another does not hang the tab either', () => {
  // Every line of it is somewhere the replay could begin, until the last says not.
  const same = `${'waiting for the database '.repeat(6)}\n`.repeat(10_000);
  const replay = `${same}ready\n`;
  const from = performance.now();
  assert.equal(new Rejoin(`${same}failed\n`).take(replay), RECONNECT_NOTICE + replay);
  assert.ok(performance.now() - from < 1500);
});

test('a long replay that arrives a line at a time does not hold the page up', () => {
  // The relay cuts a backlog much as the job wrote it, often a line to a chunk.
  const long = (n: number) => `${String(n).padStart(6, '0')} ${'x'.repeat(140)}\n`;
  const all = Array.from({ length: 10_000 }, (_, i) => long(i));
  const join = new Rejoin(all.join(''));
  const from = performance.now();
  let shown = '';
  for (const line of [...all, long(10_000)]) shown += join.take(line);
  assert.equal(shown, long(10_000));
  assert.ok(performance.now() - from < 2000);
});

test('a line that a progress bar writes over is still written over at the seam', () => {
  assert.equal(new Rejoin(lines(0, 5)).take('10%\r'), `${RECONNECT_NOTICE}10%\r`);
  assert.equal(new Rejoin('one\n').take('one\n10%\r'), '10%\r');
});
