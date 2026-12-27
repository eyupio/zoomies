import assert from 'node:assert/strict';
import { readdirSync, statSync } from 'node:fs';
import { test } from 'node:test';

const brand = new URL('../public/brand/', import.meta.url);
const kilobytes = (name: string): number => statSync(new URL(name, brand)).size / 1024;

// The pictures were kept as they came, at 1,254 pixels: 2.2 MB on a first visit, about
// ten times the app itself, for a glow drawn 300 pixels wide and a paw drawn 32.
test('the pictures every first visit fetches are the size they are drawn', () => {
  for (const name of ['paw-swish-black.png', 'paw-swish-white.png']) {
    assert.ok(kilobytes(name) < 10, `${name} is ${Math.round(kilobytes(name))} KB`);
  }
  const backdrops = readdirSync(new URL('backdrops/', brand)).filter((f) => f.endsWith('.webp'));
  assert.equal(backdrops.length, 3);
  for (const name of backdrops) {
    const size = kilobytes(`backdrops/${name}`);
    assert.ok(size < 160, `${name} is ${Math.round(size)} KB`);
  }
});
