/**
 * How many runners a host takes before any throttle.
 *
 * `slots` is the controller's count: the host's capacity, or -- where the
 * operator has given the host a standard runner size -- as many runners of that
 * size as its machine holds, never more than the capacity. `capacity` on its
 * own is only the operator's ceiling, and over-counts on a host that is sized
 * by a profile, so nothing that counts runners reads it directly. A host held
 * by a cached or older response has no `slots` to say, and its capacity is what
 * it always was.
 */
import type { Host } from '../api/types';
import { throttled } from '../status';

export function slotsOf(host: Pick<Host, 'slots' | 'capacity'>): number {
  return host.slots ?? host.capacity ?? 0;
}

type Placing = Pick<
  Host,
  | 'slots'
  | 'capacity'
  | 'effective_capacity'
  | 'throttle'
  | 'healthy'
  | 'cordoned'
  | 'incompatible'
  | 'retired'
  | 'admission_reason'
>;

export type Hold = 'unreachable' | 'incompatible' | 'cordoned' | 'throttled' | 'held';

/**
 * The first reason a host is holding back. A host can have several at once, and
 * the pages that name one ask this, so they all name the same one: what somebody
 * has to mend first, then what lifts by itself.
 */
export function holdOn(host: Placing): Hold | undefined {
  if (host.healthy === false) return 'unreachable';
  if (host.incompatible) return 'incompatible';
  if (host.cordoned) return 'cordoned';
  if (throttled(host.throttle)) return 'throttled';
  if (host.admission_reason) return 'held';
  return undefined;
}

/**
 * How many slots a runner could have here now: none on a host that is taking no
 * work, or none until the pressure on it lifts, and what the throttle left on one
 * that has been stepped down.
 */
export function usableSlots(host: Placing): number {
  if (
    host.healthy === false ||
    host.cordoned ||
    host.incompatible ||
    host.retired ||
    host.admission_reason
  )
    return 0;
  const slots = slotsOf(host);
  return throttled(host.throttle) ? (host.effective_capacity ?? slots) : slots;
}

/**
 * The slots with room for another runner. Everything that offers a slot as free
 * asks this, because a slot on a cordoned or throttled host is not one: a wall
 * that counted it said "Busy and healthy" over jobs with nowhere to go.
 *
 * `held` is what the caller counts as holding a slot, for a picture drawn from
 * the runners it has; without it the controller's own count answers.
 */
export function openSlots(host: Placing & Pick<Host, 'active_runners'>, held?: number): number {
  return Math.max(0, usableSlots(host) - (held ?? host.active_runners ?? 0));
}
