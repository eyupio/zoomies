import { test } from 'node:test';
import assert from 'node:assert/strict';
import type { Host } from '../src/lib/api/types.ts';
import { holdOn, openSlots } from '../src/lib/hosts/slots.ts';
import { lanes } from '../src/lib/command/lanes.ts';
import { hostTip } from '../src/lib/command/tips.ts';
import { slotMap } from '../src/lib/bands/slot-map.ts';

const reason = 'new starts held because available memory is at or below the host reserve';

/** Every reason a host can hold back at once, the first one said first. */
const steps: [Partial<Host>, string | undefined, string, string, string][] = [
  [{ healthy: false }, 'unreachable', 'not answering', 'Not answering', 'not heard from'],
  [{ incompatible: true }, 'incompatible', 'agent too old', 'Agent too old', 'agent too old'],
  [{ cordoned: true }, 'cordoned', 'cordoned', 'Cordoned', 'cordoned'],
  [{ throttle: { level: 2 } }, 'throttled', 'throttled', 'Throttled, step 2 of 3', 'throttled'],
  [{ admission_reason: reason }, 'held', 'starts held', 'Starts held', 'starts held'],
];

// The wall, its card and the picture on Hosts each had an order of their own, so
// one host was "throttled" on one and "cordoned" on the next, and an incompatible
// one read "full" beside "Healthy".
test('a host with several reasons to hold back gives the same first one everywhere', () => {
  for (const [i, [, hold, note, status, row]] of steps.entries()) {
    const host: Host = Object.assign(
      { id: 'a', name: 'a', slots: 4, capacity: 4, effective_capacity: 2, healthy: true },
      ...steps.slice(i).map(([change]) => change),
    );
    const [lane] = lanes([host], [{ id: 'r', host_id: 'a', state: 'busy', pool_name: 'p' }], []);
    assert.equal(holdOn(host), hold);
    assert.equal(lane!.note, note);
    assert.equal(hostTip(lane!).rows.find((r) => r.label === 'Status')?.value, status);
    assert.equal(slotMap([host], [], 'occupancy').rows[0]!.note, `0 of 4 in use · ${row}`);
    assert.equal(openSlots(host, 1), 0, `${hold} has no open slot`);
  }
  assert.equal(holdOn({ healthy: true, throttle: { level: 0 } }), undefined);
});

// The scheduler refuses every new start while a hold is on, and the Queue band
// said "3 open slots" beside the jobs that were waiting for it to lift.
test('a host holding new starts under pressure has no open slot, throttled or not', () => {
  assert.equal(openSlots({ slots: 4, admission_reason: reason }, 1), 0);
  const both = {
    slots: 4,
    admission_reason: reason,
    throttle: { level: 1 },
    effective_capacity: 3,
  };
  assert.equal(openSlots(both, 1), 0);
  assert.equal(openSlots({ slots: 4 }, 1), 3);
});
