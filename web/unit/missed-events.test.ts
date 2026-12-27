/**
 * Whoever follows the event stream reads again when it has missed some of it.
 *
 * The controller keeps a few hundred events for a tab that comes back, and says
 * `resync` when that was not enough. A tab lets its stream go while it is hidden,
 * so that is an ordinary thing to be told, and a page that ignored it went on
 * showing a finished job as running, with the top bar saying Live.
 */
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { test } from 'node:test';

const SRC = join(import.meta.dirname, '../src');

/** Follow the stream for what it says next, and hold nothing that could go stale. */
const HOLDS_NOTHING = new Set(['lib/state/feed.svelte.ts']);

test('every follower of the stream reads again after a gap', () => {
  const deaf = readdirSync(SRC, { recursive: true, encoding: 'utf8' })
    .filter((file) => /\.(svelte|ts)$/.test(file) && !HOLDS_NOTHING.has(file))
    .filter((file) => {
      const source = readFileSync(join(SRC, file), 'utf8');
      return (
        source.includes('events.subscribe(') &&
        // `fleet.connection` is the other way to hear of it: a panel that loads
        // again whenever the stream comes back.
        !/'resync'|fleet\.connection/.test(source)
      );
    });
  assert.deepEqual(deaf, []);
});
