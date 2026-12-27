import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
import { join } from 'node:path';
import test from 'node:test';

const src = join(import.meta.dirname, '..', 'src');
const components = readdirSync(src, { recursive: true, encoding: 'utf8' }).filter((file) =>
  file.endsWith('.svelte'),
);

// A summary that is a flex box loses the browser's triangle, and with it the
// only sign that a line of text opens. Each of them has to draw its own.
test('every summary laid out as a flex box shows that it opens', () => {
  const bare: string[] = [];
  let checked = 0;
  for (const file of components) {
    const text = readFileSync(join(src, file), 'utf8');
    const styleAt = text.lastIndexOf('<style');
    if (styleAt < 0) continue;
    const style = text.slice(styleAt);
    // The class each flex rule is written under, or nothing when it is every summary's.
    const rules = [
      ...style.matchAll(
        /(?:\.([\w-]+)[\s>]+)?(?<![\w.-])summary\s*\{[^}]*display:\s*(?:inline-)?flex/g,
      ),
    ].map((rule) => rule[1] ?? '');
    const drawn = /summary::after\s*\{[^}]*content/.test(style);
    for (const found of text.matchAll(/<summary[^>]*>([\s\S]*?)<\/summary>/g)) {
      const details = text.slice(text.lastIndexOf('<details', found.index), found.index);
      if (!rules.some((name) => details.includes(name))) continue;
      checked += 1;
      if (!drawn && !/Chevron(Right|Down)/.test(found[1]!)) {
        bare.push(`${file}: ${found[1]!.replace(/\s+/g, ' ').trim()}`);
      }
    }
  }
  assert.ok(checked > 10, 'the scan found the summaries it is about');
  assert.deepEqual(bare, []);
});
