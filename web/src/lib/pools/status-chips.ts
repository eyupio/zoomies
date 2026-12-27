/**
 * The pool statuses as the Pools page's filter chips, and the card's eyebrow.
 * Pure, so the counts and the words are held by unit tests. Every pool is in
 * the fleet cache, so the page counts the ones its search left, and the
 * eyebrow counts them all; both are withheld until the cache has loaded,
 * because the grid's own fetch usually answers first and warms the cache with
 * the filtered page.
 */
import type { Pool } from '$lib/api/types';
import { pluralise } from '$lib/format';
import { isOutOfUse } from './auto';

/** `disabled` is a paused pool: the API's word, kept so an address saved earlier still works. */
export type PoolStatusValue = 'enabled' | 'disabled' | 'unused';
export type PoolStatusFilter = '' | PoolStatusValue;

export const POOL_STATUS_LABELS: Record<PoolStatusValue, string> = {
  enabled: 'Enabled',
  disabled: 'Paused',
  unused: 'Out of use',
};

export interface PoolChip {
  value: PoolStatusValue;
  label: string;
  count?: number;
}

type Flagged = Pick<Pool, 'enabled' | 'auto'>;

/** A pool with no flag is enabled: the API leaves the field out when it is true. */
function isEnabled(pool: Flagged): boolean {
  return pool.enabled !== false;
}

/** The filter value a pool answers to. */
export function poolStatusValue(pool: Flagged): PoolStatusValue {
  if (isEnabled(pool)) return 'enabled';
  return isOutOfUse(pool) ? 'unused' : 'disabled';
}

/** The address bar's word for the status, or no filter when it is not one the product has. */
export function parseStatus(raw: string): PoolStatusFilter {
  return raw === 'enabled' || raw === 'disabled' || raw === 'unused' ? raw : '';
}

export function poolStatusChips(pools: readonly Flagged[], loaded: boolean): PoolChip[] {
  const values: PoolStatusValue[] = ['enabled', 'disabled'];
  // Only an automatic pool can be out of use, so most fleets never need the third chip.
  if (pools.some(isOutOfUse)) values.push('unused');
  return values.map((value) => ({
    value,
    label: POOL_STATUS_LABELS[value],
    ...(loaded ? { count: pools.filter((pool) => poolStatusValue(pool) === value).length } : {}),
  }));
}

/** The card's eyebrow, or nothing until the cache has loaded and has pools to count. */
export function poolsEyebrow(pools: readonly Flagged[], loaded: boolean): string | undefined {
  if (!loaded || pools.length === 0) return undefined;
  return `${pluralise(pools.length, 'pool')}, ${pools.filter(isEnabled).length} enabled`;
}

/**
 * The one status the page's parameter holds, read from a chip press. The
 * chips toggle a selection, so a press lands as the value that was not in
 * force before, and a selection emptied by All or by pressing the chip again
 * is no filter.
 */
export function pickStatus(
  current: PoolStatusFilter,
  next: readonly PoolStatusValue[],
): PoolStatusFilter {
  return next.find((value) => value !== current) ?? '';
}
