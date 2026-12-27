/**
 * How the reads a refresh set off went.
 *
 * The refresh button is the one thing that has to know. A page refreshes by
 * asking its lists to load again, and they report a failure in their own place
 * and never throw it, so the button could not tell an outage from a refresh and
 * said "Refreshed just now" over both. Asking the client instead means a page
 * added tomorrow cannot forget to say so.
 */
export interface ReadTally {
  /** Reads that were answered, or that failed. An abandoned one is neither. */
  finished: number;
  /** What each read the controller did not answer failed with. */
  failures: unknown[];
}

interface Watch extends ReadTally {
  /** Grows while it is waited on: a read that was to come adds itself. */
  pending: Promise<void>[];
}

/** The watches a read begun now belongs to. */
let open: ReadonlySet<Watch> = new Set();

/** A refusal is an answer. No answer, or a server that failed to make one, is not. */
function unanswered(cause: unknown): boolean {
  const status = (cause as { status?: unknown } | null)?.status;
  return typeof status !== 'number' || status === 0 || status >= 500;
}

/** Called by the client for every GET it sends. */
export function noteRead(read: Promise<unknown>): void {
  for (const watch of open) {
    watch.pending.push(
      read.then(
        () => {
          watch.finished += 1;
        },
        (cause: unknown) => {
          if (cause instanceof DOMException && cause.name === 'AbortError') return;
          watch.finished += 1;
          if (unanswered(cause)) watch.failures.push(cause);
        },
      ),
    );
  }
}

/**
 * For a read a page can do without, and whose failure is not the controller's:
 * GitHub's quota for an App whose key was revoked fails on every press, and
 * would leave a page that had just been read again saying it had not been.
 */
export function unwatched<T>(start: () => Promise<T>): Promise<T> {
  const before = open;
  open = new Set();
  try {
    return start();
  } finally {
    open = before;
  }
}

/**
 * Start watching. The function returned stops taking reads in and waits for the
 * ones it has. It has to stop: a busy fleet's own reads never do, and following
 * them would leave the button turning for as long as the page was open.
 */
export function watchReads(): () => Promise<ReadTally> {
  const watch: Watch = { finished: 0, failures: [], pending: [] };
  open = new Set([...open, watch]);
  return async () => {
    open = new Set([...open].filter((other) => other !== watch));
    for (let i = 0; i < watch.pending.length; i += 1) await watch.pending[i];
    return watch;
  };
}

/**
 * For a list that waits a moment before it reads again, so that a burst of
 * changes costs one request. A refresh would otherwise be over before the read
 * it asked for had gone out. `ask` when the list is asked, and `send` when the
 * read goes out, or with nothing when it is not going to.
 */
export function laterRead(): { ask: () => void; send: (read?: () => void) => void } {
  let held: { watch: Watch; release: () => void }[] = [];
  return {
    ask() {
      for (const watch of open) {
        watch.pending.push(new Promise((release) => held.push({ watch, release })));
      }
    },
    send(read) {
      const mine = held;
      const before = open;
      held = [];
      open = new Set([...before, ...mine.map(({ watch }) => watch)]);
      read?.();
      open = before;
      for (const { release } of mine) release();
    },
  };
}
