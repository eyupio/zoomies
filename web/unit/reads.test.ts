import { test } from 'node:test';
import assert from 'node:assert/strict';
import { laterRead, noteRead, unwatched, watchReads } from '../src/lib/api/reads.ts';

const failed = (status: number) => Promise.reject(Object.assign(new Error('no'), { status }));

// With the controller stopped, the refresh button said "Refreshed just now".
test('a read nobody answered is counted as a failure', async () => {
  const settle = watchReads();
  noteRead(Promise.resolve({}));
  noteRead(failed(0));
  noteRead(failed(503));
  const { finished, failures } = await settle();
  assert.equal(finished, 3);
  assert.equal(failures.length, 2);
});

// A viewer's page asks for things only an administrator may read, and a refusal
// is the controller answering.
test('a refusal is an answer, and an abandoned read is not counted at all', async () => {
  const settle = watchReads();
  noteRead(failed(403));
  noteRead(Promise.reject(new DOMException('gone', 'AbortError')));
  const { finished, failures } = await settle();
  assert.equal(finished, 1);
  assert.equal(failures.length, 0);
});

// GitHub answers for an App's quota, and one revoked key failed every refresh.
test('a read the page can do without is not counted, and the ones beside it are', async () => {
  const settle = watchReads();
  void unwatched(() => {
    const read = failed(502);
    noteRead(read);
    return read;
  }).catch(() => {});
  noteRead(Promise.resolve({}));
  const { finished, failures } = await settle();
  assert.equal(finished, 1);
  assert.equal(failures.length, 0);
});

// Every table waits a moment before it reads again. A refresh that did not wait
// with it finished first, saw no failure and said the page was refreshed.
test('a read that is still to come is waited for', async () => {
  const later = laterRead();
  const settle = watchReads();
  later.ask();
  setTimeout(() => later.send(() => noteRead(failed(0))), 20);
  const { finished, failures } = await settle();
  assert.equal(finished, 1);
  assert.equal(failures.length, 1);
});

test('a read that is not going to come does not hold the refresh open', async () => {
  const later = laterRead();
  const settle = watchReads();
  later.ask();
  later.send();
  const { finished } = await settle();
  assert.equal(finished, 0);
});

// A busy fleet's stream asks its lists to read again for as long as the page is
// open, and a refresh that followed those reads would never end.
test('reads begun after the refresh has asked for its own are not followed', async () => {
  const later = laterRead();
  const settle = watchReads();
  noteRead(Promise.resolve({}));
  const settled = settle();
  later.ask();
  noteRead(new Promise(() => {}));
  const { finished } = await settled;
  assert.equal(finished, 1);
  later.send();
});
