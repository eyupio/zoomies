/**
 * What to suggest for a host's capacity and reserve, from what the machine is
 * and what a runner in this fleet asks for.
 *
 * Pure, and imported by a unit test. The numbers are a starting point an
 * operator can see the reasoning of, not a promise: the scheduler still
 * places by fit, and a host above its recommendation is one where jobs can
 * wait on slots that read as free.
 */
import type { Host, Pool } from '../api/types';
import { hostMatchesSelector } from '../pools/hostSelector';

/** The machine, as the host reported it. Zero means it has not said. */
export interface HostShape {
  cpus: number;
  memoryMb: number;
}

/** What one runner asks for: the largest ask across the enabled pools that can run on the host. */
export interface RunnerAsk {
  cpus: number;
  memoryMb: number;
  /** Where the ask came from, for the sentence under the slider. */
  source: 'pools' | 'default';
  /**
   * The pool whose figures won, when one did, or the two joined with "and" when
   * one set the cores and the other the memory. It is the other half of the
   * sentence: an operator told a runner here asks for eight cores can go and
   * look at the pool that says so.
   */
  pool?: string;
  /**
   * Whether the ask was doubled because a slot is a pair. It is the figure
   * that needs explaining: an operator who typed 2 cores on the pool and
   * reads 4 here has to be told which of the two is wrong, and neither is.
   */
  pair: boolean;
}

/**
 * The default a pool created today gets, where the fleet has not said.
 *
 * It is the same pair of figures `runners.default_cpus` and
 * `runners.default_memory_mb` start at, and it stands in only until those have
 * been read -- on the first paint, or where the call for them failed. Passing
 * the fleet's own is what keeps this page's recommendation and the pool
 * wizard's sliders describing the same fleet.
 */
export const DEFAULT_ASK: RunnerAsk = { cpus: 2, memoryMb: 4096, source: 'default', pair: false };

/**
 * The ask for one host. The controller works out the same thing and its answer
 * wins once it arrives (HostCapacityDialog); this is the first paint, and what
 * stands where that call failed. Like the controller it leaves out a pool whose
 * selector rules the host out. The platform a pool's image is built for, and
 * whether the machine is big enough for the pool at all, are the controller's
 * alone to judge: both follow rules (its names for a platform, a pool's and the
 * fleet's minimum size) this would have to say a second time. So a pool too big
 * for the host is counted here until the controller answers.
 */
export function runnerAsk(
  // Only what the ask is made of, so a caller (and a test) hands over those
  // fields and not a whole pool it would have to invent a priority for.
  pools: readonly Pick<Pool, 'name' | 'enabled' | 'docker_mode' | 'resources' | 'host_selector'>[],
  fleetDefault?: { cpus?: number; memory_mb?: number } | null,
  host?: Host | null,
): RunnerAsk {
  const fallbackCPUs =
    fleetDefault?.cpus && fleetDefault.cpus > 0 ? fleetDefault.cpus : DEFAULT_ASK.cpus;
  const fallbackMemoryMb =
    fleetDefault?.memory_mb && fleetDefault.memory_mb > 0
      ? fleetDefault.memory_mb
      : DEFAULT_ASK.memoryMb;
  let cpus = 0;
  let memoryMb = 0;
  let cpuPool = '';
  let memoryPool = '';
  // Whether the figure that won is a pair's, which is the only thing the
  // sentence has to explain. A dind pool that does not win says nothing here.
  let cpuPair = false;
  let memoryPair = false;
  let anyPair = false;
  for (const pool of pools) {
    if (pool.enabled !== true) continue;
    if (host && !hostMatchesSelector(host, pool.host_selector ?? {})) continue;
    // A docker-in-docker slot is two containers where the pool typed its own
    // limits: the daemon runs the build, so it is given what the job was
    // promised and the machine carries both. A pool that leaves its size to
    // the host, or typed a figure that is already the pair's (pair_size), puts
    // the pair in one slot between them and asks for no more than anybody else.
    const typed = (pool.resources?.cpus ?? 0) > 0 || (pool.resources?.memory_mb ?? 0) > 0;
    const containers =
      pool.docker_mode === 'dind' && typed && pool.resources?.pair_size !== true ? 2 : 1;
    anyPair = anyPair || containers > 1;
    const wantCpus = (pool.resources?.cpus ?? 0) * containers;
    const wantMemoryMb = (pool.resources?.memory_mb ?? 0) * containers;
    // A tie goes to the pool that sets the other figure, so a pool that explains
    // both is named alone.
    const moreCpus = wantCpus > cpus || (wantCpus === cpus && wantMemoryMb > memoryMb);
    const moreMemory = wantMemoryMb > memoryMb || (wantMemoryMb === memoryMb && wantCpus > cpus);
    if (moreCpus) {
      cpus = wantCpus;
      cpuPair = containers > 1;
      cpuPool = pool.name ?? '';
    }
    if (moreMemory) {
      memoryMb = wantMemoryMb;
      memoryPair = containers > 1;
      memoryPool = pool.name ?? '';
    }
  }
  if (cpus <= 0 && memoryMb <= 0) {
    // Nothing was set anywhere, so the fleet's default answers -- twice over
    // only where a pool typed a daemon's worth beside it, which nothing here
    // did. A pool that leaves its size to the host puts its runner and its
    // daemon in one slot, so its ask is one runner's like everybody else's.
    if (!anyPair)
      return { cpus: fallbackCPUs, memoryMb: fallbackMemoryMb, source: 'default', pair: false };
    return {
      cpus: fallbackCPUs * 2,
      memoryMb: fallbackMemoryMb * 2,
      source: 'default',
      pair: true,
    };
  }
  const ask: RunnerAsk = {
    cpus: cpus > 0 ? cpus : fallbackCPUs,
    memoryMb: memoryMb > 0 ? memoryMb : fallbackMemoryMb,
    source: 'pools',
    pair: cpuPair || memoryPair,
  };
  const named = [...new Set([cpuPool, memoryPool])].filter(Boolean);
  if (named.length > 0) ask.pool = named.join(' and ');
  return ask;
}

/**
 * When the controller puts back a figure typed on a host it keeps at its
 * recommendation. It leaves a host alone while that host is out of service.
 */
export function putBackWhen(
  host: Pick<Host, 'cordoned' | 'incompatible' | 'healthy'> | null,
): string {
  return host?.cordoned || host?.incompatible || host?.healthy === false
    ? 'once it is taking work again'
    : 'within minutes';
}

/**
 * Cores to hold back for the machine itself: one on anything up to sixteen,
 * then one more for every sixteen. Never the whole machine.
 */
export function recommendedReserveCores(cpus: number): number {
  if (cpus <= 1) return 0;
  return Math.min(cpus - 1, Math.max(1, Math.ceil(cpus / 16)));
}

/**
 * Memory to hold back: a tenth of the machine, between one and eight
 * gigabytes, on the nearest notch of the slider -- so the recommendation is
 * somewhere the slider can actually stop.
 */
export function recommendedReserveMemoryMb(memoryMb: number): number {
  if (memoryMb <= 1024) return 0;
  const tenth = Math.min(memoryMb - 512, Math.max(1024, Math.min(8192, memoryMb * 0.1)));
  let best = 0;
  for (const n of memoryNotches(memoryMb)) {
    if (Math.abs(n - tenth) <= Math.abs(best - tenth)) best = n;
  }
  return best;
}

/**
 * Disk to hold back for the machine: a tenth of the filesystem, between the
 * scheduler's own two-gigabyte floor and sixty-four gigabytes, on the nearest
 * notch of the slider. Runner checkouts and caches land here, so the reserve
 * is what stops a full disk turning into a job that fails part-way through.
 */
export function recommendedReserveDiskMb(diskTotalMb: number): number {
  if (diskTotalMb <= 4096) return 0;
  const tenth = Math.min(diskTotalMb - 2048, Math.max(2048, Math.min(65536, diskTotalMb * 0.1)));
  let best = 0;
  for (const n of diskNotches(diskTotalMb)) {
    if (Math.abs(n - tenth) <= Math.abs(best - tenth)) best = n;
  }
  return best;
}

/** How many runners of this ask fit on what is left after the reserve. At least one. */
export function recommendedCapacity(
  host: HostShape,
  reserveCores: number,
  reserveMb: number,
  ask: RunnerAsk,
): number {
  const byCpu = host.cpus > 0 ? Math.floor((host.cpus - reserveCores) / ask.cpus) : Infinity;
  const byMemory =
    host.memoryMb > 0 ? Math.floor((host.memoryMb - reserveMb) / ask.memoryMb) : Infinity;
  const fit = Math.min(byCpu, byMemory);
  return Number.isFinite(fit) ? Math.max(1, fit) : 0;
}

/** The notches of the capacity slider: every count up to a ceiling worth seeing. */
export function capacityCeiling(host: HostShape, recommended: number, current: number): number {
  const sized = host.cpus > 0 ? Math.max(host.cpus, recommended * 2) : Math.max(8, current * 2);
  return Math.max(4, sized, current);
}

/** The notches of the memory slider: half a gigabyte, then doubling-ish steps, then gigabytes. */
export function memoryNotches(memoryMb: number): number[] {
  if (memoryMb <= 512) return [0];
  const top = memoryMb - 512;
  const out = [0];
  const steps = [512, 1024, 2048, 3072, 4096, 6144, 8192, 12288, 16384, 24576, 32768];
  for (const s of steps) if (s <= top) out.push(s);
  let next = 49152;
  while (next <= top) {
    out.push(next);
    next += 16384;
  }
  return out;
}

/**
 * The notches of the disk slider: two gigabytes -- the scheduler's floor --
 * and then doublings. A disk is two orders of magnitude larger than memory,
 * and a slider that stepped it in gigabytes would be a thousand notches long.
 */
export function diskNotches(diskTotalMb: number): number[] {
  if (diskTotalMb <= 4096) return [0];
  const top = diskTotalMb - 2048;
  const out = [0];
  for (let step = 2048; step <= top; step *= 2) out.push(step);
  return out;
}

/** "4 GB", "512 MB". */
export function memoryLabel(mb: number): string {
  if (mb === 0) return 'none';
  if (mb < 1024) return `${mb} MB`;
  return `${(mb / 1024).toLocaleString(undefined, { maximumFractionDigits: 1 })} GB`;
}

export interface Overcommit {
  /** Cores the runners would ask for, over what is placeable. Zero when they fit. */
  cpus: number;
  memoryMb: number;
}

/** What `capacity` runners of the ask would take beyond the room the reserve leaves. */
export function overcommit(
  host: HostShape,
  capacity: number,
  reserveCores: number,
  reserveMb: number,
  ask: RunnerAsk,
): Overcommit {
  return {
    cpus: host.cpus > 0 ? Math.max(0, capacity * ask.cpus - (host.cpus - reserveCores)) : 0,
    memoryMb:
      host.memoryMb > 0 ? Math.max(0, capacity * ask.memoryMb - (host.memoryMb - reserveMb)) : 0,
  };
}
