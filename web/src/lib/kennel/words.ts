/**
 * What Kennel Club's pages say, as functions of what the API answered.
 *
 * Kept out of the components so that the sentences an operator reads -- how many
 * of what are open, whether a number is a floor or a total -- are tested once
 * and the same on every page.
 */
import type {
  KennelCounts,
  KennelFile,
  KennelFinding,
  KennelFleetScore,
  KennelOverview,
  KennelScore,
  Severity,
} from '../api/types';
import { joinWords, pluralise } from '../format';
import { REASON_MAX, REASON_MIN, reasonHint, reasonLength } from '../reason';

/** The worst severity that is open, or nothing when nothing is. */
export function worstSeverity(
  counts: Pick<KennelCounts, 'error' | 'warning' | 'info'>,
): Severity | undefined {
  if (counts.error > 0) return 'error';
  if (counts.warning > 0) return 'warning';
  if (counts.info > 0) return 'info';
  return undefined;
}

/**
 * What is open, in the words the rest of the product uses: an info finding is a
 * "note", as it is in the problems drawer.
 */
export function openFindingsText(counts: Pick<KennelCounts, 'error' | 'warning' | 'info'>): string {
  const parts: string[] = [];
  if (counts.error > 0) parts.push(pluralise(counts.error, 'error'));
  if (counts.warning > 0) parts.push(pluralise(counts.warning, 'warning'));
  if (counts.info > 0) parts.push(pluralise(counts.info, 'note'));
  return parts.length > 0 ? joinWords(parts) : 'No open findings';
}

/** A repository's score, as the number it is out of. */
export function scoreText(score: Pick<KennelScore, 'value'>): string {
  return `${score.value} of 100`;
}

/**
 * What a score is of. It is of the checks that could be read, and the sentence
 * says so whenever some could not, so the number is never taken for a total.
 */
export function scoreBasis(score: Pick<KennelScore, 'checked' | 'unread'>): string {
  if (score.unread === 0) return `Of ${pluralise(score.checked, 'check')}.`;
  return `Of the ${pluralise(score.checked, 'check')} that could be read; ${score.unread} more could not be.`;
}

/**
 * The fleet's figure beside the number: how many it covers, the lowest and who
 * has it, and how many are under 60, which is what stops a good median hiding a
 * repository with an open error.
 */
export function fleetScoreDetail(score: KennelFleetScore): string {
  const parts = [
    `Median of ${pluralise(score.scored, 'repository', 'repositories')}`,
    `Lowest ${score.lowest} (${score.lowest_name})`,
    `${score.under_60} under 60`,
  ];
  if (score.unread > 0) parts.push(`${score.unread} not fully read`);
  return `${parts.join('. ')}.`;
}

/**
 * Whether the Overview's counts are a floor and not a total. A repository that
 * could not be read in full, or has not been looked at yet, may have findings
 * nobody has seen, and an installation whose reads are not getting through may
 * hold repositories there is no row for at all. The page says "at least" then,
 * because a count that reads as a total is the one thing it must not do.
 */
export function countsAreAFloor(overview: Pick<KennelOverview, 'states' | 'unavailable'>): boolean {
  return (
    overview.states.partial > 0 || overview.states.pending > 0 || overview.unavailable.length > 0
  );
}

/**
 * Why the counts are a floor, said once, above them. Empty when they are not.
 */
export function floorSentence(overview: Pick<KennelOverview, 'states' | 'unavailable'>): string {
  const { partial, pending } = overview.states;
  const parts: string[] = [];
  if (partial > 0) {
    parts.push(
      `${pluralise(partial, 'repository', 'repositories')} ${partial === 1 ? 'is' : 'are'} only partly checked`,
    );
  }
  if (pending > 0) {
    parts.push(
      `${pluralise(pending, 'repository', 'repositories')} ${pending === 1 ? 'has' : 'have'} not been looked at yet`,
    );
  }
  if (overview.unavailable.length > 0) {
    const where = joinWords(overview.unavailable.map((note) => note.target));
    parts.push(
      `reads from ${where} are not getting through, so some repositories may not be listed`,
    );
  }
  return parts.length > 0 ? `These counts are a minimum: ${joinWords(parts)}.` : '';
}

/**
 * How the repositories stand for one source of facts, as a sentence: "3 read,
 * 1 not granted". The order is the order of the worst news first, because a
 * panel that opens on "40 read" hides the one that was not.
 */
export const COVERAGE_STATE_ORDER = [
  'error',
  'held',
  'denied',
  'unavailable',
  'partial',
  'not_read',
  'ok',
] as const;

const COVERAGE_WORDS: Record<(typeof COVERAGE_STATE_ORDER)[number], string> = {
  error: 'could not be read',
  held: 'held for a rate limit',
  denied: 'not granted',
  unavailable: 'unavailable',
  partial: 'partly read',
  not_read: 'not read',
  ok: 'read',
};

export function coverageStatesText(states: Readonly<Record<string, number>>): string {
  const parts: string[] = [];
  for (const state of COVERAGE_STATE_ORDER) {
    const n = states[state] ?? 0;
    if (n > 0) parts.push(`${n} ${COVERAGE_WORDS[state]}`);
  }
  return parts.length > 0 ? parts.join(', ') : 'none read yet';
}

/** The state of a source that is worth drawing it by: the worst one any repository is in. */
export function worstCoverageState(
  states: Readonly<Record<string, number>>,
): (typeof COVERAGE_STATE_ORDER)[number] | undefined {
  return COVERAGE_STATE_ORDER.find((state) => (states[state] ?? 0) > 0);
}

/* -- waivers ------------------------------------------------------------------ */

/** The reason's bounds are the shared ones; the names stay for the pages that already say waiver. */
export { reasonHint, reasonLength } from '../reason';
export const WAIVER_REASON_MIN = REASON_MIN;
export const WAIVER_REASON_MAX = REASON_MAX;

/**
 * How long a waiver can run. The longest is a day short of the 365 the
 * controller allows, so that a browser whose clock is a little ahead of the
 * controller's does not turn the longest choice into a refusal.
 */
export const WAIVER_EXPIRY_CHOICES = [
  { value: '30', label: '30 days' },
  { value: '90', label: '90 days' },
  { value: '180', label: '6 months' },
  { value: '364', label: 'A year' },
] as const;

/** A waiver is a decision to be made again, and a quarter is the default for that. */
export const WAIVER_DEFAULT_DAYS = '90';

/** When a waiver of `days` days ends, if it is made at `now`. */
export function waiverEndsAt(days: number, now: Date): string {
  return new Date(now.getTime() + days * 24 * 60 * 60 * 1000).toISOString();
}

/**
 * The role a finding's waiver needs. An error is an administrator's decision;
 * a warning or a note is an operator's. It is the controller's rule, drawn here
 * so that a person who cannot make the decision is told so instead of being
 * handed a form the controller will refuse.
 */
export function waiverRole(severity: Severity): 'admin' | 'operator' {
  return severity === 'error' ? 'admin' : 'operator';
}

export const ERROR_WAIVER_SENTENCE =
  'Only an administrator can waive an error. An operator can waive a warning or a note.';

/* -- tracking ------------------------------------------------------------------ */

/** What the switch on a repository is called. */
export const TRACK_SWITCH_LABEL = 'Track this repository';

/**
 * What a stopped repository's reason is asked to say. It is read by whoever finds
 * the repository quiet, which can be a year on and not the person who stopped it.
 */
export const TRACKING_REASON_ADVICE =
  'say why Kennel Club should not look at this repository, for whoever finds it quiet in a year';

// The same advice for a reason that will stand beside several repositories: each
// page says it, so "this repository" would be wrong on all of them.
const TRACKING_REASON_ADVICE_MANY =
  'say why Kennel Club should not look at these repositories, for whoever finds them quiet in a year';

/**
 * What the reason field says about itself when stopping tracking: the rule in this
 * form's own words while it is unmet, and the shared count once it is met. The
 * shared rule finishes "say why this is ...", which is a waiver's question, and
 * asking it here would ask the wrong thing.
 */
export function trackingReasonHint(reason: string, several = false): string {
  if (reasonLength(reason) >= REASON_MIN) return reasonHint(reason);
  return `At least ${REASON_MIN} characters: ${several ? TRACKING_REASON_ADVICE_MANY : TRACKING_REASON_ADVICE}.`;
}

/**
 * The line under the switch: which state the repository is in, and, to somebody
 * who cannot change it, who can. Stopping is an administrator's decision, because
 * it silences errors; starting again is an operator's, because it only makes Kennel
 * Club stricter. A switch that would answer 403 is not offered: the sentence says so.
 */
export function trackSentence(
  tracked: boolean,
  can: { admin: boolean; operator: boolean },
): string {
  if (tracked) {
    const state = 'Kennel Club reads this repository from GitHub.';
    return can.admin ? state : `${state} An administrator can stop that.`;
  }
  const state = 'Kennel Club is not looking at this repository.';
  return can.operator ? state : `${state} An operator can start it again.`;
}

/** What stopping does, said before it is done. Starting again needs no such warning. */
export const TRACKING_STOP = {
  title: 'Stop tracking this repository',
  description:
    'Kennel Club stops looking at it, and says so on its page, with your name and your reason.',
  consequences: [
    'It is not read from GitHub, and nothing is evaluated for it.',
    'Its findings are cleared, and it raises no finding and no problem.',
    'It is counted apart, as not tracked, and stays in the list.',
    'Its waivers are kept, and do nothing until it is tracked again.',
  ],
} as const;

/**
 * What the Overview's summary of Kennel Club says about a repository it has been
 * told not to look at. The row stopping resets reads as "pending, no findings", and
 * a summary built from it would say so under a notice that says nothing is evaluated.
 */
export const TRACKING_OVERVIEW = {
  description: 'Somebody told it not to look at this repository.',
  detail: 'Nothing is read for it, so it has no findings, and that is not an all clear.',
} as const;

export const TRACKING_NOW_STOPPED = {
  title: 'Repository no longer tracked',
  detail: 'Kennel Club has stopped looking at it. It stays in the list as not tracked.',
} as const;

export const TRACKING_NOW_STARTED = {
  title: 'Repository tracked again',
  detail: 'Kennel Club reads it on its next pass.',
} as const;

/* -- stopping several at once ---------------------------------------------- */

/**
 * What stopping a selection comes to. A selection is ids, and the page knows the
 * rows it last loaded, so each ticked repository is one of three things: one to
 * stop, one that is already not tracked (which is left as it is, not stopped again
 * under a new reason), or one the page holds no row for.
 */
export interface StopPlan<T> {
  /** What to stop, in the order it was ticked, which is the order it is stopped and named. */
  stop: T[];
  alreadyStopped: number;
  unknown: number;
}

export function planStop<T extends { tracking: { tracked: boolean } }>(
  ids: readonly string[],
  known: ReadonlyMap<string, T>,
): StopPlan<T> {
  const plan: StopPlan<T> = { stop: [], alreadyStopped: 0, unknown: 0 };
  for (const id of new Set(ids)) {
    const row = known.get(id);
    if (!row) plan.unknown += 1;
    else if (row.tracking.tracked) plan.stop.push(row);
    else plan.alreadyStopped += 1;
  }
  return plan;
}

/**
 * The prompts for everything open on the ticked repositories, as one text to hand
 * a coding agent: each repository's name as a heading, then its findings' prompts
 * whole, as the controller wrote them. Nothing here is composed by the page, so
 * what an agent reads for several repositories is what it would read for one. A
 * repository with nothing to fix, or that the page no longer holds, is left out.
 */
export function fixPrompts(
  ids: readonly string[],
  known: ReadonlyMap<string, { name: string; findings: readonly { prompt?: string }[] }>,
): { text: string; repositories: number; findings: number } {
  const sections: string[] = [];
  let findings = 0;
  for (const id of new Set(ids)) {
    const row = known.get(id);
    const prompts = (row?.findings ?? []).flatMap((finding) => finding.prompt ?? []);
    if (!row || prompts.length === 0) continue;
    findings += prompts.length;
    sections.push(`# ${row.name}\n\n${prompts.join('\n')}`);
  }
  return { text: sections.join('\n'), repositories: sections.length, findings };
}

const repositoriesCount = (count: number): string =>
  count === 1 ? '1 repository' : `${count} repositories`;

/**
 * What the dialog says before several are stopped: the single repository's words
 * in the plural. One repository keeps its own, which already say "it".
 */
export function trackingStopMany(count: number): {
  readonly title: string;
  readonly description: string;
  readonly consequences: readonly string[];
} {
  if (count === 1) return TRACKING_STOP;
  return {
    title: `Stop tracking ${count} repositories`,
    description:
      'Kennel Club stops looking at them, and says so on each page, with your name and your reason.',
    consequences: [
      'They are not read from GitHub, and nothing is evaluated for them.',
      'Their findings are cleared, and they raise no finding and no problem.',
      'They are counted apart, as not tracked, and stay in the list.',
      'Their waivers are kept, and do nothing until they are tracked again.',
    ],
  };
}

/** Those ticked that were already not tracked, said so the person knows they were not touched. */
export function alreadyStoppedSentence(count: number): string {
  if (count <= 0) return '';
  return count === 1
    ? '1 repository that is already not tracked is left as it is.'
    : `${count} repositories that are already not tracked are left as they are.`;
}

export interface StopFailure {
  name: string;
  /** The controller's own sentence, which says what to do about it. */
  message: string;
}

export interface StopOutcome {
  failed: boolean;
  title: string;
  detail: string;
}

/**
 * One sentence for the whole batch. When some were not stopped it says that the
 * rest were, because that is what somebody reading a red message wants to know
 * first, and gives the first reason the controller gave.
 */
export function stopOutcome(total: number, failures: readonly StopFailure[]): StopOutcome {
  const first = failures[0];
  if (!first) {
    return {
      failed: false,
      title: `${repositoriesCount(total)} no longer tracked`,
      detail:
        total === 1
          ? TRACKING_NOW_STOPPED.detail
          : 'Kennel Club has stopped looking at them. They stay in the list as not tracked.',
    };
  }
  const reason = `${first.name}: ${first.message}`;
  if (failures.length >= total) {
    return {
      failed: true,
      title:
        total === 1
          ? 'That repository could not be stopped'
          : `None of the ${total} could be stopped`,
      detail: reason,
    };
  }
  const stopped = total - failures.length;
  return {
    failed: true,
    title: `${failures.length} of ${total} could not be stopped`,
    detail: `The other ${stopped} ${stopped === 1 ? 'was' : 'were'} stopped. ${reason}`,
  };
}

/* -- the on/off switch ----------------------------------------------------- */

/** The setting an administrator changes to turn Kennel Club on or off. */
export const KENNEL_ENABLED_KEY = 'kennel.enabled';

/** What the switch is called: the setting's own label, so the two read as one thing. */
export const KENNEL_SWITCH_LABEL = 'Check repository standards';

/**
 * The line under the switch: what state Kennel Club is in, and, to someone who
 * cannot change it, who can. Empty until the state is known, so that a switch
 * that has not heard yet does not say it is off.
 */
export function kennelSwitchSentence(enabled: boolean | null, canAdmin: boolean): string {
  if (enabled === null) return '';
  const state = enabled
    ? 'Kennel Club is on and reading from GitHub.'
    : 'Kennel Club is off and reads nothing.';
  return canAdmin ? state : `${state} An administrator can change that.`;
}

/**
 * What turning it off does, said before it is done. Turning it on needs no such
 * warning: its page already says what it reads and what it never does.
 */
export const KENNEL_TURN_OFF = {
  title: 'Turn off Kennel Club',
  description: 'Kennel Club stops checking the repositories this fleet serves.',
  consequences: [
    'It stops reading from GitHub.',
    'Its problem leaves the problems list, and its pages say it is off.',
    'What it found is kept, and shown again when you turn it back on.',
    'AI Context is not affected.',
  ],
} as const;

/** What the toast says once it has been turned on or off, wherever it was done from. */
export const KENNEL_NOW_ON = {
  title: 'Kennel Club is on',
  detail: 'It reads from GitHub on its next pass, and its pages fill in as it does.',
} as const;

export const KENNEL_NOW_OFF = {
  title: 'Kennel Club is off',
  detail: 'It has stopped reading from GitHub.',
} as const;

/** The variable that overrides the setting, when the controller did not name it. */
const KENNEL_ENABLED_ENV = 'ZOOMIES_KENNEL_ENABLED';

/**
 * What a change to the switch came to, from the setting as the controller now
 * reports it. The setting as it stands is the truth, and what was asked for is
 * not: a value the database accepted can still lose to the environment. With no
 * setting in the answer, the request is taken at its word.
 */
export function kennelSwitchOutcome(
  requested: boolean,
  setting: { value?: unknown; env?: string } | undefined,
): { holds: boolean; message: string } {
  const holds = setting ? setting.value === true : requested;
  if (holds === requested) return { holds, message: '' };
  return { holds, message: kennelPinnedSentence(setting?.env || KENNEL_ENABLED_ENV, holds) };
}

/**
 * Why a change that was accepted did nothing: the environment has the last word
 * over the database, so a controller started with the variable set keeps its value.
 */
export function kennelPinnedSentence(variable: string, holds: boolean): string {
  return `${variable} is set in this controller's environment, and the environment has the last word, so Kennel Club stays ${holds ? 'on' : 'off'} until that is changed there.`;
}

/**
 * Where a workflow finding points, as a person reads it: the path with the
 * line, and the job counted from one. A path the gate did not let through is
 * said to be unusual rather than shown, and a finding about the whole file
 * carries no line.
 */
export function fileEvidenceText(path: string, jobIndex: number, line: number): string {
  const job = jobIndex >= 0 ? ` (job ${jobIndex + 1})` : '';
  if (!path) {
    return line > 0
      ? `a workflow with an unusual name, line ${line}${job}`
      : 'a workflow with an unusual name';
  }
  return line > 0 ? `${path}:${line}${job}` : path;
}

/** The most minutes a timeout fix may be given, as the API accepts. */
export const TIMEOUT_MINUTES_MAX = 1440;

/**
 * The minutes a person typed, or null when it is not a whole number from 1 to
 * 1440. A timeout is a fact about the job and nothing in the file says it, so the
 * page never fills one in and a fraction or a unit is a mistake to be said, not
 * rounded.
 */
export function timeoutMinutes(text: string): number | null {
  const trimmed = text.trim();
  if (!/^[0-9]{1,4}$/.test(trimmed)) return null;
  const value = Number(trimmed);
  return value >= 1 && value <= TIMEOUT_MINUTES_MAX ? value : null;
}

/** Why the minutes cannot be used yet, as a sentence, or '' when they can. */
export function timeoutMinutesHint(text: string): string {
  if (text.trim() === '') return 'Say how many minutes this job may run before it is stopped.';
  return timeoutMinutes(text) === null
    ? `Use a whole number of minutes from 1 to ${TIMEOUT_MINUTES_MAX}.`
    : '';
}

/** A change that only adds lines after some that stay: what a timeout fix is. */
export interface AppendedLines {
  context: string[];
  added: string[];
}

/**
 * Split a fix's before and after into the lines that stay and the lines that are
 * added, so the page can show a change as a change and not as two blocks to compare
 * by eye. It answers null when the after is not the before with lines added at the
 * end, and the page then shows both blocks whole rather than a diff it made up.
 */
export function appendedLines(before: string, after: string): AppendedLines | null {
  if (!after.startsWith(before)) return null;
  const lines = (text: string) => text.replace(/\r?\n$/, '').split(/\r?\n/);
  const addedText = after.slice(before.length).replace(/^\r?\n/, '');
  if (addedText === '') return null;
  return { context: before === '' ? [] : lines(before), added: lines(addedText) };
}

/** One job a timeout fix can be previewed for: the file by blob, the job by position. */
export interface TimeoutFixTarget {
  blob: string;
  job: number;
  /** Where it is, in the words the evidence uses, for the button's name. */
  label: string;
}

/**
 * The jobs a ci.no_timeout finding names, each of which a fix can be previewed
 * for. A fix needs the file's blob and the job's position, and only file
 * evidence with both carries them; anything else, and any other check, offers
 * none.
 */
export function timeoutFixTargets(
  finding: Pick<KennelFinding, 'code' | 'evidence'>,
  files: readonly Pick<KennelFile, 'sha' | 'path'>[],
): TimeoutFixTarget[] {
  if (finding.code !== 'ci.no_timeout') return [];
  const paths = new Map(files.map((file) => [file.sha, file.path]));
  const seen = new Set<string>();
  const targets: TimeoutFixTarget[] = [];
  for (const item of finding.evidence ?? []) {
    if (item.kind !== 'file' || !/^[a-f0-9]{40}$/.test(item.ref)) continue;
    const job = item.job_index ?? -1;
    if (job < 0) continue;
    const key = `${item.ref}:${job}`;
    if (seen.has(key)) continue;
    seen.add(key);
    targets.push({
      blob: item.ref,
      job,
      label: fileEvidenceText(paths.get(item.ref) ?? '', job, item.line ?? 0),
    });
  }
  return targets;
}
