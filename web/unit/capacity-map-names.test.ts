/**
 * A host's row on the capacity map prints "CPU rsv 40%" where the full words
 * would not fit. A screen reader was given that, and then the tooltip's sentence
 * as well, which left out the share. It reads one sentence with both.
 *
 * The component is not mounted here; its source is read.
 */
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { test } from 'node:test';

const source = readFileSync(
  join(import.meta.dirname, '../src/lib/insights/HostCapacityMap.svelte'),
  'utf8',
);

test('a capacity meter reads one sentence, not its abbreviation and its tooltip too', () => {
  assert.match(source, /<span class="key" aria-hidden="true">\{metric\.short\}<\/span>/);
  assert.match(source, /<Tooltip bare describe=\{false\} text=\{`\$\{at\}: /);
  assert.match(source, /<span class="sr-only"\s*>\{at\}: /);
  assert.match(source, /<strong\s+aria-hidden="true">\{percent\}<\/strong/);
});
