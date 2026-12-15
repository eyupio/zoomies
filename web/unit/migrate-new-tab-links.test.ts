import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';

const src = join(import.meta.dirname, '..', 'src', 'lib', 'migrate');
const files = [
  'MigrateWizard.svelte',
  'StepOutcome.svelte',
  'StepRepositories.svelte',
  'StepReview.svelte',
];

// Every link the migration wizard sends to GitHub opens a new tab. The arrow
// beside it says so to a sighted reader and is hidden from a screen reader,
// so each link carries the words too, or a person using one is moved to
// another tab with no warning in the middle of a migration.
test('every new-tab link in the migration wizard says so to a screen reader', () => {
  for (const file of files) {
    const text = readFileSync(join(src, file), 'utf8');
    const links = text.match(/<a\b[^>]*target="_blank"[\s\S]*?<\/a>/g) ?? [];
    assert.ok(links.length > 0, `${file} has a new-tab link`);
    for (const link of links) {
      assert.match(
        link,
        /<span class="sr-only">\(opens in a new tab\)<\/span>/,
        `${file}: ${link}`,
      );
    }
  }
});
