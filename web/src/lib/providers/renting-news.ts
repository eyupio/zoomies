import { getProviderRenting } from '$lib/api/client';
import { events } from '$lib/api/sse';
import type { ProviderRenting } from '$lib/api/types';

/**
 * Reads whether and why anything is rented, for a page that says so. Only the
 * newest answer is kept, so a slow one cannot overwrite a later one, and a read
 * that fails leaves the last answer standing: not knowing is not "switched on".
 */
export function rentingReader(keep: (view: ProviderRenting) => void): () => Promise<void> {
  let asked = 0;
  return async () => {
    const ask = ++asked;
    try {
      const view = await getProviderRenting();
      if (ask === asked) keep(view);
    } catch {
      /* The last answer stands. */
    }
  };
}

/**
 * Calls `read` when the verdicts may have changed; returns the teardown. They
 * are the machine pass's, and no event carries them. These three kinds are what
 * moves when a pass decides something new, and half a second gathers the burst
 * one pass sends into one request.
 */
export function onRentingNews(read: () => void): () => void {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const soon = () => {
    clearTimeout(timer);
    timer = setTimeout(read, 500);
  };
  const stop = [
    events.subscribe('provider.updated', soon),
    events.subscribe('machine.updated', soon),
    events.subscribe(['problems.updated', 'resync'], soon),
  ];
  return () => {
    clearTimeout(timer);
    for (const off of stop) off();
  };
}
