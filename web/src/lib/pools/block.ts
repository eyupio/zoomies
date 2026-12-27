/**
 * Why a pool is starting nothing, from the problems the fleet cache keeps live.
 *
 * A pool's own `warnings` carry the same sentences, but a pool is only sent
 * again when somebody changes it, so a row read from them would keep saying a
 * pool is stuck after the host came back.
 */
import type { Problem, Runner } from '../api/types';

/** Nearest cause first: a pool with nowhere to run has no runner to fail. */
const BLOCKS: Record<string, string> = {
  'pool.no_capacity': 'No host can run it',
  'pool.runners_failing': 'Runners are failing to start',
  'pool.github_rate_limited': "Waiting on GitHub's rate limit",
};

/** The states of a runner that can still take a waiting job. */
const COMING: readonly string[] = ['provisioning', 'registering', 'idle'];

type Block = Pick<Problem, 'code' | 'severity'>;

/**
 * `runners` is the fleet's live ones. A pool with a runner idle or on its way is
 * not stopped, so its error is eased to a warning: one arm64 job that no host can
 * serve used to turn every x64 job of the pool red while their runners started. A
 * draining runner is live too, and takes no other job.
 */
export function poolBlock(
  poolId: string | undefined,
  problems: readonly Problem[],
  runners: readonly Pick<Runner, 'pool_id' | 'state'>[] = [],
): Problem | undefined {
  if (!poolId) return undefined;
  const own = problems.filter((p) => p.target_kind === 'pool' && p.target_id === poolId);
  for (const code of Object.keys(BLOCKS)) {
    const found = own.find((p) => p.code === code);
    if (!found) continue;
    const coming = runners.some((r) => r.pool_id === poolId && COMING.includes(r.state ?? ''));
    return coming && found.severity === 'error' ? { ...found, severity: 'warning' } : found;
  }
  return undefined;
}

/**
 * Whether the pool has work it cannot start at all. The controller raises these
 * as errors only with jobs waiting, and as a warning when the fleet is merely
 * full, which the next finished job clears.
 */
export function isBlocked(block: Block | undefined): boolean {
  return block?.severity === 'error';
}

/** The reason in the few words a table cell has room for. */
export function blockSummary(block: Block): string {
  if (block.code === 'pool.no_capacity' && !isBlocked(block)) return 'No host can take it now';
  return BLOCKS[block.code ?? ''] ?? '';
}
