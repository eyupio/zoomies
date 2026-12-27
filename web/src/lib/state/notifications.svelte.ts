/**
 * What the fleet wants a person to know, and what that person has already read.
 *
 * The controller reports problems; it has no opinion about whether an operator
 * has seen them. That opinion lives here, per account, because the two useful
 * answers are different for every operator: "I know about the privileged pool,
 * I chose it" is a settled decision, while an unhealthy host is news. Without
 * somewhere to put the first kind, a panel that is never clear stops being
 * read, which costs the operator the second kind too.
 *
 * Three rules keep a dismissal from becoming a way to hide a real fault:
 *
 *  * A plain dismissal covers the problem as it was raised that time. The
 *    controller says when each one was raised, and it is watching when nobody
 *    is, so the same fault happening again is news again. A gap of a few minutes
 *    is not a new one, and neither is a list the controller could not finish.
 *  * A dismissal only covers the severity it was made at. A warning that
 *    becomes an error comes back, because it is not the thing that was read.
 *  * A snooze is a dismissal with an expiry the operator picks -- 15 minutes,
 *    an hour, a day -- rather than "until resolved". It returns to the active
 *    list on its own once the clock passes that time, with no further click,
 *    and not before: a problem that clears for a pass and comes back inside
 *    the window is still snoozed. A snooze can cover the one problem or every
 *    problem of its kind, so a planned outage that makes every pool short of
 *    capacity is put away once -- including a pool that runs short after the
 *    snooze was made.
 *
 * Dismissals are the operator's own reading of the fleet, not fleet state, so
 * nothing here changes what `GET /api/v1/problems`, `zoomies status` or an
 * alerting rule sees. They are kept on the account, in the database, so a
 * snooze made on a laptop holds on a phone and survives cleared site data and
 * a second tab. The browser keeps a copy as well: it is what shows instantly
 * on load, and it is the whole store for an identity with no account behind it
 * (an auth-disabled instance), which is how every browser kept them before.
 */
import { getProblemDismissals, patchProblemDismissals } from '../api/client';
import type { Problem, ProblemDismissal, Severity } from '../api/types';
import { onClockTick } from '../format';
import { attentionSentence } from '../problems/attention';
import {
  carriedOver,
  covers,
  fromServer,
  rank,
  severityOf as severity,
  SEVERITY_NOUN,
  SEVERITY_ORDER,
  standingSnoozes,
  swept,
  takenIn,
  toServer,
  type Dismissals,
  type StandingSnooze,
} from '../problems/dismissals';
import { problemKey, problemTypeKey, targetKey } from '../problems/identity';
import { fleet } from './fleet.svelte';
import { storage } from './prefs.svelte';
import { session } from './session.svelte';

// One definition of "the same fault", shared with the Overview's feed, which
// reports a problem the first time it is raised.
export { problemKey, SEVERITY_NOUN, SEVERITY_ORDER };

const DISMISSED_KEY = 'zoomies.problems.dismissals';
// Where the UI before this one keeps them, and may still be doing so in a tab left
// open across the upgrade, and when this browser last looked at it.
const PREVIOUS_KEY = 'zoomies.problems.dismissed';
const PREVIOUS_SEEN_KEY = 'zoomies.problems.dismissed.seen';
// Which account the local copy was last reconciled with. A copy that belongs to
// somebody else is never uploaded into this account.
const ACCOUNT_KEY = 'zoomies.problems.dismissed.account';

export interface SnoozeOption {
  id: string;
  /** What the menu item reads: "Snooze for 15 minutes". */
  label: string;
  ms: number;
}

/** The durations offered on every problem. Fixed and short, on purpose: a
 * custom picker is one more decision on the way to putting a fault down. */
export const SNOOZE_OPTIONS: readonly SnoozeOption[] = [
  { id: '15m', label: '15 minutes', ms: 15 * 60_000 },
  { id: '1h', label: '1 hour', ms: 60 * 60_000 },
  { id: '4h', label: '4 hours', ms: 4 * 60 * 60_000 },
  { id: '24h', label: '24 hours', ms: 24 * 60 * 60_000 },
];

function parse(raw: string | null): Dismissals {
  if (!raw) return {};
  try {
    const parsed: unknown = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object') return {};
    return parsed as Dismissals;
  } catch {
    return {};
  }
}

function load(): Dismissals {
  const held = takenIn(
    parse(storage.get(DISMISSED_KEY)),
    parse(storage.get(PREVIOUS_KEY)),
    storage.get(PREVIOUS_SEEN_KEY),
  );
  storage.set(DISMISSED_KEY, JSON.stringify(held));
  storage.set(PREVIOUS_SEEN_KEY, new Date().toISOString());
  return held;
}

export interface ProblemGroup {
  severity: Severity;
  items: readonly Problem[];
}

class Notifications {
  #dismissals = $state<Dismissals>(load());
  #open = $state(false);
  #showDismissed = $state(false);
  // Ticks off the same shared clock every other relative time on the page
  // reads, so a snooze expiring costs nothing beyond the timer already
  // running for "4m ago" elsewhere on screen.
  #now = $state(Date.now());
  // Whether decisions are also kept on the account. False until a sync has
  // found an account to keep them on, and for good on an identity with none.
  #remote = false;
  #account: string | null = null;
  // The browser's copy as this tab last read or wrote it, to know another tab's.
  #copy: string | null = null;
  // Writes to the server go one at a time, in the order they were made, so a
  // restore can never overtake the dismissal it undoes.
  #queue: Promise<void> = Promise.resolve();
  #syncedAt = 0;
  // Counts local decisions, so a read of the account that started before one
  // can be told from one that did not.
  #revision = 0;
  // Counts the syncs begun and the accounts disconnected, so a read that is
  // overtaken by a sign-out, or by another account's sign-in, is dropped
  // instead of being applied to whoever is there now.
  #syncGen = 0;

  constructor() {
    // A dismissal outlives nothing it was not meant to. Once its problem has been
    // raised again a plain dismissal is spent, so the fault recurring is reported
    // rather than being silently swallowed by a click somebody made last week; a
    // snooze is spent when its own clock runs out. Sweeping here, rather than at
    // dismissal time, is what makes both true without any bookkeeping at the call
    // sites.
    $effect.root(() => {
      $effect(() => onClockTick((now) => (this.#now = now)));
      $effect(() => {
        if (!fleet.loaded) return;
        this.#sweep(fleet.problems, this.#now);
      });
      // A decision made in another tab or on another device reaches this one
      // when it is looked at again, rather than waiting for a reload.
      $effect(() => {
        if (typeof document === 'undefined') return;
        const onVisible = () => {
          if (document.visibilityState === 'visible' && this.#account !== null) {
            void this.syncAccount(this.#account);
          }
        };
        document.addEventListener('visibilitychange', onVisible);
        return () => document.removeEventListener('visibilitychange', onVisible);
      });
    });
  }

  /**
   * Bring this account's dismissals into the browser after sign-in, and again
   * whenever the page becomes visible. The server's list is the truth: a
   * decision undone on another device is undone here.
   *
   * The first account to sign in on a browser that has dismissals from before
   * they were kept on the server takes them with it, so an upgrade does not
   * bring back everything an operator had put away. A browser last used by a
   * different account hands nothing over.
   */
  async syncAccount(userID: string): Promise<void> {
    const gen = ++this.#syncGen;
    // Remembered before anything can fail, so a first sync that hits an
    // unreachable controller is retried the next time the page is looked at
    // instead of leaving this tab on browser-only dismissals until a reload.
    this.#account = userID;
    const previous = storage.get(ACCOUNT_KEY);
    if (previous !== null && previous !== userID) {
      // What is in memory was read by somebody else; it must not stay on screen
      // for an account that never made those decisions, even if the controller
      // cannot be reached to say what this one did.
      this.#dismissals = {};
      this.#persist();
    }
    // Not more often than a tab can plausibly change hands: switching between
    // two windows should not be a request each time.
    if (this.#remote && Date.now() - this.#syncedAt < 5_000) return;
    try {
      // A decision made while the read is in flight would be overwritten by
      // an answer that predates it, so a read that was overtaken is thrown away
      // and taken again. Three tries is generous: a person makes decisions far
      // slower than a request returns, and the visibility handler is the retry.
      for (let attempt = 0; attempt < 3; attempt++) {
        const revision = this.#revision;
        await this.#queue;
        const now = Date.now();
        let view = await getProblemDismissals();
        if (gen !== this.#syncGen) return;
        if (!view.stored) {
          // Nothing to keep them on, so this browser is the whole store.
          this.#remote = false;
          this.#account = null;
          return;
        }
        let remote = fromServer(view.items, now);
        const carry =
          storage.get(ACCOUNT_KEY) === null ? carriedOver(this.#dismissals, remote, now) : [];
        if (carry.length > 0) {
          view = await patchProblemDismissals({ set: carry });
          if (gen !== this.#syncGen) return;
          remote = fromServer(view.items, now);
        }
        this.#remote = true;
        if (this.#revision !== revision) continue;
        const needed = this.active.length > 0;
        this.#dismissals = remote;
        this.#persist();
        storage.set(ACCOUNT_KEY, userID);
        this.#syncedAt = Date.now();
        if (needed) this.#closeIfClear();
        return;
      }
    } catch {
      // The browser's copy stands, exactly as it did before dismissals were
      // kept on the server: an unreachable controller must not make the drawer
      // forget what it was told.
    }
  }

  disconnectAccount(): void {
    this.#syncGen++;
    this.#remote = false;
    this.#account = null;
  }

  /* -- reads -------------------------------------------------------------- */

  /** Everything the controller reports, worst first, dismissed or not. */
  get all(): readonly Problem[] {
    return fleet.problems;
  }

  /** What still wants a person: the badge, the banner and the panel show these. */
  get active(): readonly Problem[] {
    return fleet.problems.filter((p) => !this.isDismissed(p));
  }

  /** What has been read and put away. Reachable, never in the way. */
  get dismissed(): readonly Problem[] {
    return fleet.problems.filter((p) => this.isDismissed(p));
  }

  /** True when there is genuinely nothing wrong -- the common case. */
  get clear(): boolean {
    return fleet.problems.length === 0 && fleet.problemsOk;
  }

  get errorCount(): number {
    return this.active.filter((p) => severity(p) === 'error').length;
  }

  /** "Does anything need me", for the bell, the drawer and the palette. Not
   * answered before the list has been read: an empty one that nobody has
   * fetched looks exactly like a fleet with nothing wrong. */
  get sentence(): string {
    if (!fleet.loaded && this.active.length === 0)
      return fleet.error ? 'The problems could not be read.' : 'Checking for problems.';
    return attentionSentence(this.active, this.dismissed, session.visitor);
  }

  /** The worst severity still active, or null when nothing is. */
  get worst(): Severity | null {
    let worst: Severity | null = null;
    for (const p of this.active) {
      const s = severity(p);
      if (worst === null || rank(s) < rank(worst)) worst = s;
    }
    return worst;
  }

  /** The active problems grouped by severity, worst group first. */
  get groups(): readonly ProblemGroup[] {
    return this.group(this.active);
  }

  /** Group any list the same way, so the drawer's two lists read alike. */
  group(items: readonly Problem[]): readonly ProblemGroup[] {
    const out: ProblemGroup[] = [];
    for (const s of SEVERITY_ORDER) {
      const group = items.filter((p) => severity(p) === s);
      if (group.length > 0) out.push({ severity: s, items: group });
    }
    return out;
  }

  isDismissed(problem: Problem): boolean {
    return this.#covering(problem) !== undefined;
  }

  dismissedAt(problem: Problem): string | undefined {
    return this.#covering(problem)?.at;
  }

  /** When a snoozed problem comes back on its own, or undefined when it was
   * dismissed outright rather than snoozed. */
  snoozedUntil(problem: Problem): string | undefined {
    return this.#covering(problem)?.until;
  }

  /** Whether what is holding this problem back is a snooze of its whole kind,
   * so the drawer can say that restoring it brings the rest back too. */
  snoozedByType(problem: Problem): boolean {
    const own = this.#live(this.#dismissals[problemKey(problem)], problem);
    return !own && this.#live(this.#dismissals[problemTypeKey(problem)], problem);
  }

  /* -- the drawer ---------------------------------------------------------- */

  get open(): boolean {
    return this.#open;
  }

  set open(value: boolean) {
    this.#open = value;
    if (!value) this.#showDismissed = false;
  }

  /** Whether the drawer is currently listing what has been put away. */
  get showDismissed(): boolean {
    return this.#showDismissed;
  }

  set showDismissed(value: boolean) {
    this.#showDismissed = value;
  }

  /* -- writes -------------------------------------------------------------- */

  dismiss(problem: Problem): void {
    const key = problemKey(problem);
    this.#apply({ [key]: this.#read(problem, new Date().toISOString()) }, []);
  }

  /** Put this one away for a fixed while rather than until it resolves. */
  snooze(problem: Problem, ms: number): void {
    this.#apply({ [problemKey(problem)]: this.#snoozed(problem, ms) }, []);
  }

  /** Put every problem of this one's kind away for a fixed while, including
   * any raised after the snooze was made. */
  snoozeType(problem: Problem, ms: number): void {
    this.#apply({ [problemTypeKey(problem)]: this.#snoozed(problem, ms) }, []);
  }

  /**
   * Put everything currently listed away for a fixed while: each problem's own
   * snooze, so one raised after it is not covered and one that gets worse
   * comes back, which is the rule a single snooze has. Not a snooze of whole
   * kinds: "everything listed" is what was in front of the operator. Returns the undo.
   */
  snoozeAll(ms: number): () => void {
    const set: Dismissals = {};
    for (const problem of this.active) set[problemKey(problem)] = this.#snoozed(problem, ms);
    return this.#applyUndoable(set);
  }

  /** Put away everything currently listed, until the controller stops reporting it.
   * Returns the undo. */
  dismissAll(): () => void {
    const at = new Date().toISOString();
    const set: Dismissals = {};
    for (const problem of this.active) {
      set[problemKey(problem)] = this.#read(problem, at);
    }
    return this.#applyUndoable(set);
  }

  /** The undo puts back what these keys held before rather than restoring the
   * problems, which would lift the decisions made before this one too. */
  #applyUndoable(set: Dismissals): () => void {
    const held = this.#held();
    const before: Dismissals = {};
    for (const key of Object.keys(set)) if (held[key]) before[key] = held[key];
    this.#apply(set, []);
    return () =>
      this.#apply(
        before,
        Object.keys(set).filter((key) => !(key in before)),
      );
  }

  /** Bring a problem back, lifting whichever decision was holding it: its
   * own, and a snooze of its kind, which brings the rest of that kind back
   * too -- a restore that left the problem hidden would be no restore. */
  restore(problem: Problem): void {
    const held = this.#held();
    // The name from before the upgrade too: left behind, it would be brought over
    // again and hide what was just restored.
    const names = new Set([problemKey(problem), problemTypeKey(problem), targetKey(problem)]);
    const keys = [...names].filter((key) => key in held);
    if (keys.length === 0) return;
    this.#apply({}, keys);
  }

  restoreAll(): void {
    this.#apply({}, Object.keys(this.#held()));
  }

  /** The snoozes that are hiding nothing just now, and would hide the next one. */
  get standing(): readonly StandingSnooze[] {
    return standingSnoozes(this.#dismissals, fleet.problems, this.#now);
  }

  /** End one of those early. */
  lift(snooze: StandingSnooze): void {
    this.#apply({}, [snooze.key]);
  }

  /* -- internals ------------------------------------------------------------ */

  /**
   * Dismissing the last problem still asking for attention closes the panel
   * that was showing it: there is nothing left for it to hold open for. Only then:
   * a drawer opened with nothing asking is being read for what is in it, such as
   * the snoozes still running, and shut on whoever ended the first of three.
   */
  #closeIfClear(): void {
    if (this.#open && this.active.length === 0) this.open = false;
  }

  /** The live dismissal covering a problem -- its own, or a snooze of its
   * kind -- or undefined when neither does. */
  #covering(problem: Problem): Dismissals[string] | undefined {
    for (const key of [problemKey(problem), problemTypeKey(problem)]) {
      const record = this.#dismissals[key];
      if (this.#live(record, problem)) return record;
    }
    return undefined;
  }

  /** A plain dismissal of a problem as it stands: this severity, this time round. */
  #read(problem: Problem, at: string): Dismissals[string] {
    return {
      severity: severity(problem),
      at,
      ...(problem.raised_at ? { raisedAt: problem.raised_at } : {}),
    };
  }

  #snoozed(problem: Problem, ms: number): Dismissals[string] {
    const now = new Date();
    return {
      severity: severity(problem),
      at: now.toISOString(),
      until: new Date(now.getTime() + ms).toISOString(),
      title: problem.title,
    };
  }

  #live(record: Dismissals[string] | undefined, problem: Problem): record is Dismissals[string] {
    return covers(record, problem, this.#now);
  }

  /**
   * What is held now. With no account the browser's copy is the whole store and
   * every tab writes all of it, so it is read again before it is changed: a tab that
   * wrote back what it had loaded lost what another had put away since.
   */
  #held(): Dismissals {
    const copy = this.#account === null ? storage.get(DISMISSED_KEY) : null;
    if (copy !== null && copy !== this.#copy) {
      this.#copy = copy;
      this.#dismissals = parse(copy);
    }
    return this.#dismissals;
  }

  /** Brings the older dismissals over and drops what has been spent, as `swept` has
   * it. In this browser only: the controller does the same for the account, and it
   * can tell a problem that is over from a list that is behind. */
  #sweep(problems: readonly Problem[], now: number): void {
    const held = this.#held();
    const next = swept(held, problems, now, this.#account !== null);
    if (next === held) return;
    this.#dismissals = next;
    this.#persist();
  }

  /** The one place a person's decision changes: in memory and in the browser at once,
   * so the drawer answers instantly, and on the account behind them. */
  #apply(set: Dismissals, remove: string[]): void {
    this.#revision++;
    const needed = this.active.length > 0;
    const next = { ...this.#held() };
    for (const key of remove) delete next[key];
    Object.assign(next, set);
    this.#dismissals = next;
    this.#persist();
    this.#push(
      Object.entries(set).map(([key, record]) => toServer(key, record)),
      remove,
    );
    if (needed) this.#closeIfClear();
  }

  #push(set: ProblemDismissal[], remove: string[]): void {
    if (!this.#remote || (set.length === 0 && remove.length === 0)) return;
    this.#queue = this.#queue
      .then(() => patchProblemDismissals({ set, remove }))
      .then(
        () => undefined,
        () => {
          // The browser's copy stands until the next sync; a dismissal should
          // never turn into an error toast.
        },
      );
  }

  #persist(): void {
    storage.set(DISMISSED_KEY, JSON.stringify(this.#dismissals));
    // Read back, because a browser that keeps nothing says nothing.
    this.#copy = storage.get(DISMISSED_KEY);
  }
}

export const notifications = new Notifications();
