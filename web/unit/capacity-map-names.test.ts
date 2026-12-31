/**
 * A host's row on the capacity map prints "CPU rsv" where the full words would
 * not fit. The full words were an `aria-label` on a plain span, a role ARIA does
 * not let carry a name, so a screen reader could be left with the abbreviation.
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

test('a capacity meter reads its full name, not its abbreviation', () => {
  assert.match(source, /<span class="key" aria-hidden="true">\{metric\.short\}<\/span>/);
  assert.match(source, /<span class="sr-only">\{metric\.label\}<\/span>/);
});
