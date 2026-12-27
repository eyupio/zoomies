/**
 * Whether somebody can see this tab, for the connections it holds open.
 *
 * Over plain HTTP a browser allows six connections to one address and shares
 * them between every tab. A stream takes one for as long as it is open, so a few
 * forgotten tabs left none for the one in front, which then never loaded.
 */

/** Long enough that a glance at another tab does not cost a reconnect. */
export const LET_GO_MS = 5000;

export function isHidden(): boolean {
  return typeof document !== 'undefined' && document.visibilityState === 'hidden';
}

/**
 * Run `away` once the tab has been hidden for a few seconds, and `back` whenever
 * it can be seen again, including after a glance too short for `away` to run.
 */
export function onSight(away: () => void, back: () => void): () => void {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const check = () => {
    clearTimeout(timer);
    if (isHidden()) timer = setTimeout(away, LET_GO_MS);
    else back();
  };
  document.addEventListener('visibilitychange', check);
  return () => {
    clearTimeout(timer);
    document.removeEventListener('visibilitychange', check);
  };
}

/** HTTP/2 and later carry every stream on one connection, so none is scarce. */
export function connectionsAreShared(): boolean {
  const [page] = performance.getEntriesByType('navigation') as PerformanceNavigationTiming[];
  return /^h[23]/.test(page?.nextHopProtocol ?? '');
}
