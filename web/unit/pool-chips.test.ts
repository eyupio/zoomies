import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  parseStatus,
  pickStatus,
  poolStatusChips,
  poolsEyebrow,
} from '../src/lib/pools/status-chips.ts';
import { poolStatus } from '../src/lib/status.ts';
import type { Pool } from '../src/lib/api/types.ts';

const pools = [{ enabled: true }, { enabled: false }, {}, { enabled: true }];

test('the chips are Enabled and Paused, counted from the pools, a pool with no flag enabled', () => {
  assert.deepEqual(poolStatusChips(pools, true), [
    { value: 'enabled', label: 'Enabled', count: 3 },
    { value: 'disabled', label: 'Paused', count: 1 },
  ]);
});

test('an automatic pool its hosts left is Out of use, not Paused: nobody paused it, and Resume would not help', () => {
  const auto: NonNullable<Pool['auto']> = {
    key: 'medium-amd64',
    arch: 'amd64',
    class: 'medium',
    slots: 0,
    warm: 0,
    cap: 0,
    paused: false,
    kept: true,
    hosts: [],
    summary: '',
  };
  const left = { enabled: false, auto };
  const held = { enabled: false, auto: { ...auto, paused: true } };
  assert.equal(poolStatus(left).label, 'Out of use');
  assert.equal(poolStatus(held).label, 'Paused');
  assert.equal(poolStatus({ enabled: false }).label, 'Paused');
  // With automatic pools off, nobody is looking at its hosts, so no return is promised.
  const leftover = { enabled: false, auto: { ...auto, kept: false } };
  assert.equal(poolStatus(leftover).label, 'Out of use');
  assert.match(poolStatus(left).hint ?? '', /It comes back by itself/);
  assert.doesNotMatch(poolStatus(leftover).hint ?? '', /It comes back by itself|keeps this pool/);
  assert.deepEqual(poolStatusChips([...pools, left, held], true), [
    { value: 'enabled', label: 'Enabled', count: 3 },
    { value: 'disabled', label: 'Paused', count: 2 },
    { value: 'unused', label: 'Out of use', count: 1 },
  ]);
});

test('until the fleet cache has loaded the chips carry no count and the card no eyebrow', () => {
  // The grid's own fetch usually answers first and warms the cache with the
  // filtered page, so a count read then would describe the page, not the fleet.
  assert.deepEqual(
    poolStatusChips(pools, false).map((chip) => chip.count),
    [undefined, undefined],
  );
  assert.equal(poolsEyebrow(pools, false), undefined);
});

test('a status the address bar spells that the product lacks is no filter', () => {
  assert.equal(parseStatus('enabled'), 'enabled');
  assert.equal(parseStatus('disabled'), 'disabled');
  assert.equal(parseStatus('unused'), 'unused');
  assert.equal(parseStatus(''), '');
  assert.equal(parseStatus('bogus'), '');
  assert.equal(parseStatus('Enabled'), '');
});

test('the eyebrow is how many pools there are and how many are enabled, or nothing with none', () => {
  assert.equal(poolsEyebrow(pools, true), '4 pools, 3 enabled');
  assert.equal(poolsEyebrow([{ enabled: true }], true), '1 pool, 1 enabled');
  assert.equal(poolsEyebrow([], true), undefined);
});

test('the status is one value: pressing a chip takes it, pressing it again or All clears it', () => {
  // The chips toggle a selection; the page's status parameter holds one value
  // and never two, so the press is read as "the chip that changed".
  assert.equal(pickStatus('', ['enabled']), 'enabled');
  assert.equal(pickStatus('enabled', ['enabled', 'disabled']), 'disabled');
  assert.equal(pickStatus('enabled', []), '');
  assert.equal(pickStatus('disabled', ['disabled', 'enabled']), 'enabled');
});
