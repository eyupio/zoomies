/**
 * A tab holds its live connection only while somebody can see it.
 *
 * Over plain HTTP a browser allows six connections to one address, shared by
 * every tab, so six tabs that each kept one for as long as they were open left
 * none for anything else: the next tab never loaded.
 */
import assert from 'node:assert/strict';
import { beforeEach, mock, test } from 'node:test';

class FakeSource extends EventTarget {
  static readonly CONNECTING = 0;
  static readonly OPEN = 1;
  static readonly CLOSED = 2;
  static all: FakeSource[] = [];
  readyState = 0;
  onopen: (() => void) | null = null;
  onerror: (() => void) | null = null;
  onmessage: (() => void) | null = null;
  url: string;
  constructor(url: string) {
    super();
    this.url = url;
    FakeSource.all.push(this);
  }
  open(): void {
    this.readyState = 1;
    this.onopen?.();
  }
  close(): void {
    this.readyState = 2;
  }
}

const doc = Object.assign(new EventTarget(), {
  visibilityState: 'visible',
  readyState: 'complete',
});
Object.assign(globalThis, { document: doc, window: new EventTarget(), EventSource: FakeSource });

const { events } = await import('../src/lib/api/sse.ts');

function look(state: 'visible' | 'hidden'): void {
  doc.visibilityState = state;
  doc.dispatchEvent(new Event('visibilitychange'));
}
const held = () => FakeSource.all.filter((s) => s.readyState !== FakeSource.CLOSED);

beforeEach(() => {
  events.stop();
  mock.timers.reset();
  mock.timers.enable({ apis: ['setTimeout'] });
  FakeSource.all = [];
  doc.visibilityState = 'visible';
});

test('a tab hidden for a few seconds lets go of its connection', () => {
  events.start();
  held()[0]?.open();
  look('hidden');
  mock.timers.tick(4000);
  assert.equal(held().length, 1, 'a glance at another tab costs nothing');
  mock.timers.tick(2000);
  assert.equal(held().length, 0);
});

test('a tab that comes back before then keeps the connection it had', () => {
  events.start();
  held()[0]?.open();
  look('hidden');
  mock.timers.tick(3000);
  look('visible');
  mock.timers.tick(60_000);
  assert.equal(FakeSource.all.length, 1);
  assert.equal(events.status, 'live');
});

test('letting go does not read as losing the controller', () => {
  // The Updates page takes a stream that was up and is now reconnecting or
  // offline for the controller restarting.
  const seen: string[] = [];
  events.start();
  held()[0]?.open();
  const off = events.onStatus((s) => seen.push(s));
  look('hidden');
  mock.timers.tick(6000);
  look('visible');
  held()[0]?.open();
  off();
  assert.deepEqual(seen, ['live', 'connecting', 'live']);
});

test('coming back resumes from the last event heard', () => {
  events.start();
  const first = held()[0];
  first?.open();
  first?.dispatchEvent(new MessageEvent('heartbeat', { data: '{}', lastEventId: 'e1-42' }));
  look('hidden');
  mock.timers.tick(6000);
  look('visible');
  assert.equal(held().length, 1);
  assert.match(held()[0]?.url ?? '', /last_event_id=e1-42/);
});

test('a tab opened in the background waits to be looked at', () => {
  doc.visibilityState = 'hidden';
  events.start();
  assert.equal(FakeSource.all.length, 0);
  look('visible');
  assert.equal(held().length, 1);
});

test('a hidden tab does not reconnect because the network came back', () => {
  events.start();
  held()[0]?.open();
  look('hidden');
  mock.timers.tick(6000);
  window.dispatchEvent(new Event('online'));
  mock.timers.tick(60_000);
  assert.equal(held().length, 0);
});

test('a connection that gets no answer stops being called connecting, but is not called lost', () => {
  // The Updates page takes `reconnecting` for the controller having gone, and a
  // controller that is only slow has not.
  events.start();
  assert.equal(events.status, 'connecting');
  mock.timers.tick(4000);
  assert.equal(events.status, 'slow');
  held()[0]?.open();
  assert.equal(events.status, 'live');
});

test('a tab that loses its connection just as it is hidden does not go on saying it is live', () => {
  events.start();
  held()[0]?.open();
  held()[0]?.dispatchEvent(new MessageEvent('heartbeat', { data: '{}' }));
  mock.timers.tick(68_000);
  look('hidden');
  // The watchdog finds the silence before the tab would have let go.
  mock.timers.tick(3000);
  assert.notEqual(events.status, 'live');
  look('visible');
  assert.equal(held().length, 1);
});

test('a tab that has no event to resume from is told it may have missed some', () => {
  let missed = 0;
  const off = events.subscribe('resync', () => (missed += 1));
  doc.visibilityState = 'hidden';
  events.start();
  look('visible');
  held()[0]?.open();
  off();
  assert.equal(missed, 1);
});

test('a first connection has missed nothing', () => {
  let missed = 0;
  const off = events.subscribe('resync', () => (missed += 1));
  events.start();
  held()[0]?.open();
  off();
  assert.equal(missed, 0);
});

test('a tab that comes back to a controller that is down says so', () => {
  events.start();
  held()[0]?.open();
  look('hidden');
  mock.timers.tick(6000);
  look('visible');
  // A refused connection: the browser goes on trying by itself.
  held()[0]?.onerror?.();
  assert.equal(events.status, 'reconnecting');
});
