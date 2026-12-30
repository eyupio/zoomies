import type { Pool, Stats } from '../api/types';
import type { PoolCounts } from './consequences';

/**
 * What a pool has live, busy and queued now.
 *
 * All three come from the pool's row in the live stats, or all three from the
 * pool's own copy where that row has not arrived. The copy is sent again only
 * when somebody changes the pool, so one figure from each disagree on one line.
 */
export function poolFigures(
  pool: Pick<Pool, 'id' | 'counts' | 'queued_jobs'> | undefined | null,
  pools?: readonly Pick<
    NonNullable<Stats['pools']>[number],
    'pool_id' | 'live' | 'busy' | 'queued'
  >[],
): Required<PoolCounts> {
  const now = pools?.find((row) => row.pool_id === pool?.id) ?? {
    live: pool?.counts?.live,
    busy: pool?.counts?.busy,
    queued: pool?.queued_jobs,
  };
  return { live: now.live ?? 0, busy: now.busy ?? 0, queued: now.queued ?? 0 };
}
