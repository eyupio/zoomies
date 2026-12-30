/**
 * What a closed host card says about the CPU and memory its runners have
 * already promised away.
 *
 * The Committed bars are detail and stay behind Details. What they explain is
 * not: a host whose idle runners have reserved all its allocatable memory takes
 * nothing, yet its slot line counts slots only ("2 of 8 slots in use · 6 free")
 * and the Memory bar beside it is usage, not reservations. Folded, nothing on
 * the card says why the free slots stay empty, which is the one thing the card
 * exists to say.
 *
 * Route-only, like vitals.ts: the host card, its Committed bars and the host's
 * own page are the only callers.
 */
import type { Host } from '../api/types';
import { formatMegabytes, formatNumber } from '../format';

/**
 * The share of what may be placed that is already promised, from which the next
 * runner is the one that may not fit. ResourceBar draws its bar and figure amber
 * from the same line, so the bars and the sentence can never disagree about it.
 */
export const COMMITTED_TIGHT = 0.9;

/** One resource's row of the Committed block, as the card builds it from the host. */
export interface CommittedRow {
  /** "CPU" or "Memory". */
  label: string;
  /** What the live runners have promised away. */
  used: number;
  /** What the scheduler may place onto: the machine less its reserve. */
  total: number;
  /** The two figures as the block prints them: "8 of 14.2", "19.5 GB of 29.4 GB". */
  text: string;
}

/** One decimal at most: a CPU share of 3.75 is a fact, 3.7500000001 is not. */
export function round(n: number): string {
  return formatNumber(Math.round(n * 10) / 10);
}

/**
 * What this host has already promised away, against what may be placed on it.
 *
 * Slots answer "will the fleet take another runner here"; this answers
 * "can the machine carry it", and they are different questions: a host with
 * three slots free and no memory left takes nothing, and its slot bar cannot say
 * why. The figures are the scheduler's own, as of its last pass: a number here
 * that disagreed with the one it placed against would be worse than none,
 * because it would be believed.
 */
export function committedRows(host: Host): (CommittedRow & { hint: string })[] | null {
  if (!host.resources_known || !host.reserved_known) return null;
  const rows: (CommittedRow & { hint: string })[] = [];
  const cpuTotal = host.allocatable_cpus ?? 0;
  if (cpuTotal > 0) {
    const used = host.reserved_cpus ?? 0;
    rows.push({
      label: 'CPU',
      used,
      total: cpuTotal,
      text: `${round(used)} of ${round(cpuTotal)}`,
      hint: host.reserve_cpus ? `${formatNumber(host.reserve_cpus)} held back for the machine` : '',
    });
  }
  const memTotal = host.allocatable_memory_mb ?? 0;
  if (memTotal > 0) {
    const used = host.reserved_memory_mb ?? 0;
    rows.push({
      label: 'Memory',
      used,
      total: memTotal,
      text: `${formatMegabytes(used)} of ${formatMegabytes(memTotal)}`,
      hint: host.reserve_memory_mb
        ? `${formatMegabytes(host.reserve_memory_mb)} held back for the machine`
        : '',
    });
  }
  return rows.length > 0 ? rows : null;
}

/** Whether a resource is close enough to fully promised to be worth a sentence. */
export function isCommittedTight(row: Pick<CommittedRow, 'used' | 'total'>): boolean {
  return row.total > 0 && row.used / row.total >= COMMITTED_TIGHT;
}

/**
 * The sentence for a host whose free slots a nearly promised resource may leave
 * empty, or an empty string where there is nothing to explain.
 *
 * It needs a free slot to be about anything. A full host has everything
 * promised away by design, so without that condition the sentence would be on
 * every busy card and explain none of them: the slot line already says why a
 * host with no slot left takes nothing.
 */
export function committedNotice(rows: readonly CommittedRow[] | null, free: number): string {
  if (!rows || free <= 0) return '';
  const tight = rows.filter(isCommittedTight);
  if (tight.length === 0) return '';
  const named = tight.map(
    (row) => `${row.label === 'CPU' ? row.label : row.label.toLowerCase()} ${row.text}`,
  );
  return `Committed to runners already: ${named.join(', ')}. A free slot here may not take another runner until one finishes.`;
}
