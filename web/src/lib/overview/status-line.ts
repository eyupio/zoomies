/**
 * What the Overview's stage says: one answer to "is anything wrong", in words,
 * from the numbers the page already has.
 *
 * It is a plain function and not a template so the sentence can be held to the
 * numbers by a test. A stage that said "Everything is running" over a fleet with
 * an unhealthy host would be worse than no stage, and that is a mistake a
 * layout change is very good at making without anyone seeing it.
 */

import type { Severity } from '../api/types';
import {
  attentionSentence,
  countErrors,
  dismissedSentence,
  needsSomeone,
} from '../problems/attention';

export interface StatusInput {
  /** The problems a person has not put away, worst first. */
  problems: readonly { severity?: Severity }[];
  /** The ones they have. An error among them is still an error. */
  dismissed: readonly { severity?: Severity }[];
  running: number;
  slotsUsed: number;
  slots: number;
  /** Nothing is configured yet: no installation, no pool, no host. */
  setupPending: boolean;
}

export interface StatusLine {
  headline: string;
  accent: string;
  lede: string;
  /** Whether there is something to review, and so a way into it to offer. */
  needsYou: boolean;
}

const jobs = (n: number): string => `${n} ${n === 1 ? 'job is' : 'jobs are'} running.`;

export function statusLine(input: StatusInput): StatusLine {
  if (input.setupPending) {
    return {
      headline: 'Your fleet is empty.',
      accent: 'Three steps fill it.',
      lede: 'Connect GitHub, give Zoomies a machine to run on, and say which jobs it should pick up.',
      needsYou: false,
    };
  }
  const n = input.problems.filter(needsSomeone).length;
  if (n > 0) {
    return {
      headline: `${n} ${n === 1 ? 'thing needs' : 'things need'} you.`,
      accent: jobs(input.running),
      // Counts and no more: what each one is, and what to do about it, is the
      // drawer behind the Review button. The page keeps to a sentence and a way
      // in, and never quotes a problem.
      lede: attentionSentence(input.problems, input.dismissed),
      needsYou: true,
    };
  }
  // Dismissing an error says it has been read, not that it has been mended.
  if (countErrors(input.dismissed) > 0) {
    return {
      headline: 'Nothing new needs you.',
      accent: jobs(input.running),
      lede: dismissedSentence(input.dismissed),
      needsYou: true,
    };
  }
  return {
    headline: 'Everything is running.',
    accent: jobs(input.running),
    lede: `${input.slotsUsed} of ${input.slots} usable slots are in use. ${attentionSentence(input.problems, input.dismissed)}`,
    needsYou: false,
  };
}
