/**
 * The one sentence for "does anything need me", said by the bell, the drawer,
 * the Overview and the command palette.
 *
 * It is written once because it has two ways to be false and each of those
 * places had found one. A note asks for nothing, so it is mentioned and never
 * counted. A dismissed error is still an error, so it takes the all-clear away;
 * a dismissed warning does not, or one setting chosen on purpose would cost an
 * operator the all-clear for good.
 */
import type { Severity } from '../api/types';
import { joinWords, pluralise } from '../format';
import { SEVERITY_NOUN, SEVERITY_ORDER } from './dismissals';

interface Rated {
  severity?: Severity;
}

/** Errors and warnings. A note is something to read, not something to do. */
export function needsSomeone(problem: Rated): boolean {
  return problem.severity === 'error' || problem.severity === 'warning';
}

export function countErrors(problems: readonly Rated[]): number {
  return problems.filter((p) => p.severity === 'error').length;
}

/** "1 error and 2 warnings", worst first. */
function counted(problems: readonly Rated[]): string {
  return joinWords(
    SEVERITY_ORDER.map((s) => [s, problems.filter((p) => p.severity === s).length] as const)
      .filter(([, n]) => n > 0)
      .map(([s, n]) => pluralise(n, SEVERITY_NOUN[s])),
  );
}

/** "18 problems are dismissed, 2 of them errors." */
export function dismissedSentence(dismissed: readonly Rated[]): string {
  const errors = countErrors(dismissed);
  const verb = dismissed.length === 1 ? 'is' : 'are';
  if (errors === dismissed.length) return `${pluralise(errors, 'error')} ${verb} dismissed.`;
  return `${pluralise(dismissed.length, 'problem')} ${verb} dismissed${
    errors > 0 ? `, ${errors} of them ${errors === 1 ? 'an error' : 'errors'}` : ''
  }.`;
}

export function attentionSentence(active: readonly Rated[], dismissed: readonly Rated[]): string {
  const needed = active.filter(needsSomeone);
  const notes = active.length - needed.length;
  if (needed.length > 0) {
    const verb = needed.length === 1 ? 'needs' : 'need';
    const plus = notes > 0 ? `, plus ${pluralise(notes, 'note')}` : '';
    return `${counted(needed)} ${verb} your attention${plus}.`;
  }
  const clear =
    countErrors(dismissed) > 0
      ? `Nothing new needs your attention. ${dismissedSentence(dismissed)}`
      : 'Nothing needs your attention.';
  return notes > 0 ? `${clear} ${pluralise(notes, 'note')} to read.` : clear;
}
