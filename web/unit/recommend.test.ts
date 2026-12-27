import { test } from 'node:test';
import assert from 'node:assert/strict';
import type { Host } from '../src/lib/api/types.ts';
import {
  DEFAULT_ASK,
  capacityCeiling,
  diskNotches,
  memoryNotches,
  overcommit,
  putBackWhen,
  recommendedCapacity,
  recommendedReserveCores,
  recommendedReserveDiskMb,
  recommendedReserveMemoryMb,
  runnerAsk,
} from '../src/lib/hosts/recommend.ts';

test('the runner ask is the largest enabled pool asks for, or the default', () => {
  assert.deepEqual(runnerAsk([]), DEFAULT_ASK);
  const ask = runnerAsk([
    { enabled: true, resources: { cpus: 2, memory_mb: 4096 } },
    { enabled: true, resources: { cpus: 4, memory_mb: 2048 } },
    { enabled: false, resources: { cpus: 16, memory_mb: 65536 } },
  ]);
  assert.deepEqual(ask, { cpus: 4, memoryMb: 4096, source: 'pools', pair: false });
});

// A docker-in-docker slot is two containers with the same limits where the
// pool typed those limits, so the ask is twice its figures. A pool that leaves
// its size to the host asks for one runner's worth: its runner and its daemon
// split the slot they land in rather than taking two.
test('a docker-in-docker pool asks for both of its containers when it sized them', () => {
  assert.deepEqual(runnerAsk([{ enabled: true, docker_mode: 'dind', resources: {} }]), {
    cpus: 2,
    memoryMb: 4096,
    source: 'default',
    pair: false,
  });
  assert.deepEqual(
    runnerAsk([{ enabled: true, docker_mode: 'dind', resources: { cpus: 2, memory_mb: 4096 } }]),
    { cpus: 4, memoryMb: 8192, source: 'pools', pair: true },
  );
  // A dind pool that is not the largest ask leaves the figure alone, and
  // says nothing about a pair: this function has no host in hand, so it
  // cannot know whether that pool places on the machine being adjusted.
  assert.deepEqual(
    runnerAsk([
      { enabled: true, resources: { cpus: 2, memory_mb: 4096 } },
      { enabled: true, docker_mode: 'dind', resources: {} },
    ]),
    { cpus: 2, memoryMb: 4096, source: 'pools', pair: false },
  );
  // Twelve cores less a core held back is room for two pairs at four cores
  // each, which is what a pool that typed two cores asks for here.
  assert.equal(
    recommendedCapacity(
      { cpus: 12, memoryMb: 32768 },
      1,
      3072,
      runnerAsk([{ enabled: true, docker_mode: 'dind', resources: { cpus: 2, memory_mb: 4096 } }]),
    ),
    2,
  );
  // The same fleet with that pool sized by its host has room for five: the
  // pair shares a slot, so a slot is one runner.
  assert.equal(
    recommendedCapacity(
      { cpus: 12, memoryMb: 32768 },
      1,
      3072,
      runnerAsk([{ enabled: true, docker_mode: 'dind', resources: {} }]),
    ),
    5,
  );
});

// The same cases as the controller's: a figure typed for the pair is split
// between the two containers, so doubling it charged the host twice.
test('a docker-in-docker pool whose size is already the pair is counted once', () => {
  assert.deepEqual(
    runnerAsk([
      {
        enabled: true,
        docker_mode: 'dind',
        resources: { cpus: 4, memory_mb: 8192, pair_size: true },
      },
    ]),
    { cpus: 4, memoryMb: 8192, source: 'pools', pair: false },
  );
});

// The CPU's pool was named for both figures, so an operator who opened it to lower
// the memory found a smaller number there.
test('an ask made of two pools names both, and a tie names the one that explains it all', () => {
  const pool = (name: string, cpus: number, memory_mb: number) => ({
    name,
    enabled: true,
    resources: { cpus, memory_mb },
  });
  const named = (...pools: ReturnType<typeof pool>[]) => runnerAsk(pools).pool;
  assert.equal(
    named(pool('cpuheavy', 6, 4096), pool('memheavy', 2, 12288)),
    'cpuheavy and memheavy',
  );
  assert.equal(
    named(pool('memheavy', 2, 12288), pool('cpuheavy', 6, 4096)),
    'cpuheavy and memheavy',
  );
  assert.equal(named(pool('a', 2, 8192), pool('b', 4, 8192)), 'b');
  assert.equal(named(pool('a', 4, 4096), pool('b', 4, 8192)), 'b');
  assert.equal(named(pool('a', 0, 8192)), 'a');
  assert.equal(named(pool('a', 4, 0)), 'a');
});

// The controller leaves a host alone while it is out of service, so "within
// minutes" was untrue of one cordoned to be resized.
test('figures are put back within minutes only on a host that is taking work', () => {
  assert.equal(putBackWhen({ healthy: true }), 'within minutes');
  assert.equal(putBackWhen(null), 'within minutes');
  for (const out of [{ cordoned: true }, { incompatible: true }, { healthy: false }])
    assert.equal(putBackWhen(out), 'once it is taking work again', JSON.stringify(out));
});

test('a host is sized only by the pools that can run on it', () => {
  const host = { os: 'linux', arch: 'amd64', size_class: { class: 'small' } } as Host;
  const small = { name: 'small', enabled: true, resources: { cpus: 2, memory_mb: 4096 } };
  const big = { enabled: true, resources: { cpus: 8, memory_mb: 32768 } };
  const arm = { ...big, name: 'arm', host_selector: { arch: 'arm64' } };
  assert.equal(runnerAsk([small, arm], null, host).pool, 'small');
  assert.equal(runnerAsk([small, arm], null, host).cpus, 2);
  // The size class is an answer the controller matches on as well.
  const sized = { ...big, name: 'sized', host_selector: { size: 'small' } };
  assert.equal(runnerAsk([small, sized], null, host).pool, 'sized');
  assert.equal(runnerAsk([arm], { cpus: 3, memory_mb: 6144 }, host).cpus, 3);
});

test('the reserve keeps a core and a tenth of memory, and never the whole machine', () => {
  assert.equal(recommendedReserveCores(1), 0);
  assert.equal(recommendedReserveCores(2), 1);
  assert.equal(recommendedReserveCores(16), 1);
  assert.equal(recommendedReserveCores(48), 3);
  assert.equal(recommendedReserveMemoryMb(1024), 0);
  assert.equal(recommendedReserveMemoryMb(1536), 1024);
  assert.equal(recommendedReserveMemoryMb(32768), 3072);
  // A tenth of sixteen gigabytes is between two notches; the next one up.
  assert.equal(recommendedReserveMemoryMb(16384), 2048);
  assert.equal(recommendedReserveMemoryMb(262144), 8192);
});

test('the disk reserve is a tenth of the filesystem, on a notch the slider stops at', () => {
  // Nothing worth holding back on a disk barely larger than the floor.
  assert.equal(recommendedReserveDiskMb(4096), 0);
  assert.deepEqual(diskNotches(4096), [0]);
  // 100 GB: a tenth is 10 GB, and 8 GB is the notch nearest it.
  assert.equal(recommendedReserveDiskMb(102_400), 8192);
  // Capped, so a terabyte does not hold back a hundred gigabytes.
  assert.equal(recommendedReserveDiskMb(1_048_576), 65_536);
  // The notches double from the scheduler's own floor, and never reach the
  // whole disk -- a reserve that leaves nothing to place on is refused.
  assert.deepEqual(diskNotches(65_536), [0, 2048, 4096, 8192, 16_384, 32_768]);
  assert.ok((diskNotches(65_536).at(-1) ?? 0) < 65_536);
});

test('capacity is what fits after the reserve, on the tighter of CPU and memory', () => {
  const host = { cpus: 16, memoryMb: 32768 };
  // 15 cores / 2 = 7; 29.7 GB / 4 GB = 7.
  assert.equal(recommendedCapacity(host, 1, 3072, DEFAULT_ASK), 7);
  // Memory is the tighter one here.
  assert.equal(
    recommendedCapacity(host, 1, 3072, { cpus: 1, memoryMb: 8192, source: 'pools', pair: false }),
    3,
  );
  // A host that has said nothing about itself gets no recommendation.
  assert.equal(recommendedCapacity({ cpus: 0, memoryMb: 0 }, 0, 0, DEFAULT_ASK), 0);
  // Never zero on a machine, however small: one runner is what a host is for.
  assert.equal(recommendedCapacity({ cpus: 2, memoryMb: 2048 }, 1, 1024, DEFAULT_ASK), 1);
});

test('the sliders reach far enough to include what is set today', () => {
  assert.equal(capacityCeiling({ cpus: 16, memoryMb: 32768 }, 7, 6), 16);
  assert.equal(capacityCeiling({ cpus: 16, memoryMb: 32768 }, 7, 20), 20);
  assert.equal(capacityCeiling({ cpus: 0, memoryMb: 0 }, 0, 3), 8);
  assert.deepEqual(memoryNotches(4096), [0, 512, 1024, 2048, 3072]);
  assert.equal(memoryNotches(65536).at(-1), 49152);
});

test('overcommit says how far past the room the runners would reach', () => {
  const host = { cpus: 8, memoryMb: 16384 };
  assert.deepEqual(overcommit(host, 3, 1, 1024, DEFAULT_ASK), { cpus: 0, memoryMb: 0 });
  assert.deepEqual(overcommit(host, 6, 1, 1024, DEFAULT_ASK), { cpus: 5, memoryMb: 9216 });
});
