/**
 * One shared connection to /api/v1/events for the whole application.
 *
 * This, and not the refresh button, is what stands between the operator and a
 * stale screen: refreshing is a thing somebody chooses to do, and a dashboard
 * on a second monitor has nobody choosing anything. It therefore never throws:
 * a dead connection is a state the top bar renders, not an exception a page has
 * to catch.
 *
 * Reconnection has two paths, deliberately:
 *
 *  * The browser's own EventSource retry, which resends `Last-Event-ID` and so
 *    lets the server replay what it buffered. We leave that alone and just
 *    report `reconnecting` while it happens.
 *  * Our own backoff, for when the browser gives up (a non-2xx response closes
 *    an EventSource for good). Because a fresh EventSource has no last id to
 *    send, we carry it in the query string instead.
 *
 * Either way, regaining focus or coming back online retries immediately rather
 * than waiting out the backoff -- an operator who has just opened the laptop
 * lid should not stare at "reconnecting" for fifteen seconds.
 *
 * A tab nobody can see holds no connection (`sight.ts` says why). It reads
 * `connecting` meanwhile, not a fault: nothing was lost, and coming back resumes
 * from the last event and fetches once, as any reconnect does.
 */
import { api, apiBase } from './client';
import { isHidden, onSight } from './sight';
import type { EventKind, EventPayloads } from './types';

/**
 * `slow` is an attempt with no answer yet, neither taken nor refused: what is on
 * screen may be old, but nothing says the controller has gone.
 */
export type SseStatus = 'connecting' | 'slow' | 'live' | 'reconnecting' | 'offline';

type AnyListener = (data: unknown, id: string | undefined) => void;
type StatusListener = (status: SseStatus) => void;

const BACKOFF_BASE = 500;
const BACKOFF_CAP = 15_000;
/** Server heartbeat is every 20s; three missed ones means something is wrong. */
const WATCHDOG_MS = 70_000;
/** How long an unanswered attempt is only `connecting`, before the page says so. */
const SLOW_MS = 3000;

class EventStream {
  #source: EventSource | null = null;
  #status: SseStatus = 'offline';
  #lastEventId: string | null = null;
  #attempt = 0;
  #retryTimer: ReturnType<typeof setTimeout> | null = null;
  #watchdog: ReturnType<typeof setTimeout> | null = null;
  #slow: ReturnType<typeof setTimeout> | null = null;
  #heartbeats = false;
  #heardAt: number | null = null;
  #started = false;
  /** The stream has been closed, or put off, since it was last open. */
  #missed = false;
  #bound = false;

  readonly #listeners = new Map<EventKind, Set<AnyListener>>();
  readonly #statusListeners = new Set<StatusListener>();

  get status(): SseStatus {
    return this.#status;
  }

  get lastEventId(): string | null {
    return this.#lastEventId;
  }

  /**
   * When the stream last said anything: a frame, a heartbeat or the opening
   * of a connection. A stream can go quiet well before anything notices (a
   * proxy holding a dead socket is only found out by the watchdog), so a page
   * that says how long ago it last heard counts from here, not from the
   * moment the status changed. Not reactive: it is read when the status
   * changes, which is the moment it matters.
   */
  get heardAt(): number | null {
    return this.#heardAt;
  }

  /** Open the stream. Safe to call more than once. */
  start(): void {
    if (this.#started) return;
    this.#started = true;
    this.#bindWindow();
    this.#openAfterLoad();
  }

  /**
   * Open once the page has finished loading, not while it is.
   *
   * A stream that never ends and is opened during load keeps the tab's spinner
   * going for as long as it stays open -- Firefox and Safari count it as part of
   * the page still loading. The shell starts us from an effect that runs well
   * before `load` on a cold open, so wait for it, then one more task so the
   * browser has settled before the connection goes out.
   */
  #openAfterLoad(): void {
    if (typeof document === 'undefined' || document.readyState === 'complete') {
      this.#open();
      return;
    }
    window.addEventListener(
      'load',
      () => {
        setTimeout(() => {
          // stop() or reconnectNow() may have run while we waited.
          if (this.#started && !this.#source && !this.#retryTimer) this.#open();
        }, 0);
      },
      { once: true },
    );
  }

  /** Close the stream and stop retrying. Used on sign-out. */
  stop(): void {
    this.#started = false;
    this.#clearTimers();
    this.#close();
    this.#lastEventId = null;
    this.#missed = false;
    this.#setStatus('offline');
  }

  /** Drop the current connection and open a new one now, resetting the backoff. */
  reconnectNow(): void {
    if (!this.#started) return;
    this.#clearTimers();
    this.#close();
    this.#attempt = 0;
    this.#open();
  }

  /**
   * Listen for one or more event kinds. Returns the unsubscribe function; call
   * it from an `$effect` teardown.
   */
  subscribe<K extends EventKind>(
    kinds: K | readonly K[],
    handler: (data: EventPayloads[K], id: string | undefined) => void,
  ): () => void {
    const list = (Array.isArray(kinds) ? kinds : [kinds]) as readonly K[];
    const wrapped: AnyListener = (data, id) => handler(data as EventPayloads[K], id);
    for (const kind of list) {
      let set = this.#listeners.get(kind);
      if (!set) {
        set = new Set();
        this.#listeners.set(kind, set);
      }
      set.add(wrapped);
      if (this.#source) this.#attachKind(this.#source, kind);
    }
    return () => {
      for (const kind of list) this.#listeners.get(kind)?.delete(wrapped);
    };
  }

  /** Listen for connection-state changes. Fires immediately with the current one. */
  onStatus(handler: StatusListener): () => void {
    this.#statusListeners.add(handler);
    handler(this.#status);
    return () => this.#statusListeners.delete(handler);
  }

  /* -- internals --------------------------------------------------------- */

  #bindWindow(): void {
    if (this.#bound || typeof window === 'undefined') return;
    this.#bound = true;
    const wake = () => {
      if (!this.#started) return;
      if (this.#status === 'live') return;
      this.reconnectNow();
    };
    window.addEventListener('online', wake);
    window.addEventListener('focus', wake);
    window.addEventListener('offline', () => {
      if (this.#started) this.#setStatus('offline');
    });
    onSight(() => this.#rest(), wake);
  }

  /** Let the connection go while nobody is looking. `wake` opens the next one. */
  #rest(): void {
    if (!this.#started) return;
    this.#clearTimers();
    this.#close();
    this.#attempt = 0;
    this.#setStatus('connecting');
  }

  #open(): void {
    if (typeof EventSource === 'undefined') return;
    if (isHidden()) {
      // Never `live` with nothing behind it: `wake` leaves a live stream alone.
      this.#missed = true;
      this.#setStatus('connecting');
      return;
    }
    if (typeof navigator !== 'undefined' && navigator.onLine === false) {
      this.#setStatus('offline');
      return;
    }
    // An outage goes on reading as one when a focus or a watchdog tries again.
    const failing = this.#attempt > 0 || this.#status === 'reconnecting';
    if (failing) this.#setStatus('reconnecting');
    else if (this.#status !== 'slow') this.#setStatus('connecting');
    if (this.#slow) clearTimeout(this.#slow);
    this.#slow = setTimeout(() => {
      if (this.#status === 'connecting') this.#setStatus('slow');
    }, SLOW_MS);

    // A fresh EventSource cannot send the Last-Event-ID header, so the id
    // travels in the query string on a manual reconnect. Servers that only
    // read the header ignore it, which costs nothing.
    const query = this.#lastEventId
      ? `?last_event_id=${encodeURIComponent(this.#lastEventId)}`
      : '';
    let source: EventSource;
    try {
      source = new EventSource(`${apiBase}/events${query}`);
    } catch {
      this.#scheduleRetry();
      return;
    }
    this.#source = source;

    source.onopen = () => {
      this.#heardAt = Date.now();
      this.#attempt = 0;
      this.#setStatus('live');
      this.#armWatchdog();
      // Without an id there was nothing to ask the server to replay from, so it
      // cannot say what was missed either.
      if (this.#missed && !this.#lastEventId) this.#emit('resync', undefined, undefined);
      this.#missed = false;
    };
    source.onmessage = (e) => this.#dispatch('heartbeat', e);
    // The controller saying "stop": the credential this stream was opened with
    // has been signed out, revoked, disabled or has expired. Without this the
    // stream still ends -- the response closes and the retry's session probe
    // eventually asks -- but the tab spends a reconnect cycle looking merely
    // unlucky first, and the probe is what has to notice. Acting on the frame
    // asks straight away, and stops the retry that would otherwise reopen a
    // stream the server has just refused.
    source.addEventListener('end', () => {
      this.#close();
      this.#setStatus('reconnecting');
      void this.#probeSession();
    });
    source.onerror = () => {
      // readyState CONNECTING means the browser is retrying by itself and will
      // resend Last-Event-ID; leave it to do that and just report the state.
      if (source.readyState === EventSource.CONNECTING) {
        this.#setStatus('reconnecting');
        return;
      }
      this.#close();
      this.#scheduleRetry();
    };
    for (const kind of this.#listeners.keys()) this.#attachKind(source, kind);
    // Heartbeats are always listened for: they drive the stall watchdog.
    this.#attachKind(source, 'heartbeat');
  }

  #attachKind(source: EventSource, kind: EventKind): void {
    const flag = `zoomies:${kind}`;
    const marked = source as EventSource & { [key: string]: unknown };
    if (marked[flag]) return;
    marked[flag] = true;
    source.addEventListener(kind, (e) => this.#dispatch(kind, e as MessageEvent<string>));
  }

  #dispatch(kind: EventKind, e: MessageEvent<string>): void {
    this.#heardAt = Date.now();
    if (e.lastEventId) this.#lastEventId = e.lastEventId;
    if (kind === 'heartbeat') {
      this.#heartbeats = true;
      this.#armWatchdog();
    } else {
      this.#armWatchdog();
    }
    const listeners = this.#listeners.get(kind);
    if (!listeners || listeners.size === 0) return;
    let data: unknown;
    try {
      data = e.data ? JSON.parse(e.data) : undefined;
    } catch {
      // A malformed frame is the server's problem, not something a page should
      // ever see as an exception. Drop it and keep the stream alive.
      return;
    }
    this.#emit(kind, data, e.lastEventId || undefined);
  }

  #emit(kind: EventKind, data: unknown, id: string | undefined): void {
    for (const fn of this.#listeners.get(kind) ?? []) {
      try {
        fn(data, id);
      } catch {
        // A broken subscriber must not take the connection down with it.
      }
    }
  }

  /**
   * Guards against the connection that is open but silent -- a proxy holding a
   * dead socket. Only armed once we have actually seen a heartbeat event, so a
   * server that heartbeats with comment frames does not get reconnected every
   * seventy seconds for no reason.
   */
  #armWatchdog(): void {
    if (this.#watchdog) clearTimeout(this.#watchdog);
    if (!this.#heartbeats) return;
    this.#watchdog = setTimeout(() => {
      if (this.#started) this.reconnectNow();
    }, WATCHDOG_MS);
  }

  /**
   * Find out whether the server is refusing us rather than merely absent.
   *
   * EventSource cannot see why a connection was closed, and a 401 -- the
   * session expiring while the Overview sat on a second monitor -- looks
   * exactly like a controller restart from here: "Reconnecting" for ever
   * over numbers that have quietly stopped moving. One ordinary request per
   * retry answers the question. A 401 runs the client's sign-out hook, which
   * takes the operator to the login page; anything else is left to the retry.
   */
  async #probeSession(): Promise<void> {
    if (typeof navigator !== 'undefined' && navigator.onLine === false) return;
    try {
      await api.get('/auth/session');
    } catch {
      // Either the 401 hook has already acted, or the controller is not
      // answering at all, which the retry is for.
    }
  }

  #scheduleRetry(): void {
    if (!this.#started) return;
    this.#setStatus(navigator?.onLine === false ? 'offline' : 'reconnecting');
    void this.#probeSession();
    const delay = Math.min(BACKOFF_CAP, BACKOFF_BASE * 2 ** this.#attempt);
    // A little jitter so a controller restart does not bring every open dashboard
    // back at exactly the same instant.
    const jittered = delay * (0.75 + Math.random() * 0.5);
    this.#attempt += 1;
    if (this.#retryTimer) clearTimeout(this.#retryTimer);
    this.#retryTimer = setTimeout(() => this.#open(), jittered);
  }

  #close(): void {
    if (this.#source) {
      this.#source.onopen = null;
      this.#source.onerror = null;
      this.#source.onmessage = null;
      this.#source.close();
      this.#source = null;
      this.#missed = true;
    }
  }

  #clearTimers(): void {
    if (this.#retryTimer) clearTimeout(this.#retryTimer);
    if (this.#watchdog) clearTimeout(this.#watchdog);
    if (this.#slow) clearTimeout(this.#slow);
    this.#retryTimer = null;
    this.#watchdog = null;
    this.#slow = null;
  }

  #setStatus(next: SseStatus): void {
    if (this.#status === next) return;
    this.#status = next;
    for (const fn of this.#statusListeners) {
      try {
        fn(next);
      } catch {
        // Same reasoning as above.
      }
    }
  }
}

/** The one stream. Started by the shell once the visitor is authenticated. */
export const events = new EventStream();
