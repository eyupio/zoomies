/**
 * What makes two reports of a problem the same problem.
 *
 * It lives apart from the two features that ask -- the drawer, which remembers
 * which problems an operator has read, and the Overview's feed, which reports
 * one the first time it is raised -- because a second definition of "the same
 * fault" is how those two would come to disagree about it, and because this
 * one is plain enough to test in Node.
 */
import type { Problem } from '../api/types';

/**
 * The identity of a problem across refreshes: the controller's own `key`.
 *
 * It is built there from what the problem is about rather than from its prose, so
 * "5 webhook deliveries were rejected" becoming "6" is the same fault; see
 * problemKey in internal/controller/problem_spells.go. The fallback is for the
 * problems it does not name, which are a pool's own warnings.
 */
export function problemKey(problem: Problem): string {
  return problem.key || targetKey(problem);
}

/**
 * The name made of the target alone, which is what a problem went by before the
 * controller named it. It named some of them after what they are about, where the
 * target is only the newest example, so a dismissal from before then is under this.
 */
export function targetKey(problem: Problem): string {
  const { code, target_kind = '', target_id = '', setting = '' } = problem;
  return [code, target_kind, target_id, setting, ''].join('|');
}

/**
 * The identity of every problem of one kind, whatever it is about: what a
 * snooze of "all like this" is kept under. An operator who knows every pool
 * will be short of capacity through a planned outage wants to put that away
 * once, not once per pool -- and a pool that runs short during the outage is
 * covered too, which a per-problem snooze could never do. It is prefixed so
 * it can never equal a problemKey.
 */
export function problemTypeKey(problem: Problem): string {
  return `type:${problem.code}`;
}

/**
 * Keys for drawing a list of problems: each problem's identity, numbered where
 * two in the list share one. Svelte stops drawing a whole list on a repeated
 * key, so two problems nobody foresaw being raised together would otherwise be
 * a bell that opens nothing at exactly the moment several things are wrong.
 */
export function rowKeys(problems: readonly Problem[]): string[] {
  const seen = new Map<string, number>();
  return problems.map((problem) => {
    const key = problemKey(problem);
    const n = (seen.get(key) ?? 0) + 1;
    seen.set(key, n);
    return n === 1 ? key : `${key}|#${n}`;
  });
}

/** Two of a kind are read faster than they are opened. */
const FOLD_AT = 3;

/**
 * A list with the problems that are alike put together: three or more of one
 * severity and code become one entry, where the first of them stood. For the
 * lists people read only. Each keeps its own identity and dismissal, and the
 * counts stay whole, because fifty-seven silent hosts really are fifty-seven.
 */
export function foldLike(problems: readonly Problem[]): Problem[][] {
  const kinds = new Map<string, Problem[]>();
  const kindOf = (problem: Problem) => `${problem.severity}|${problem.code}`;
  for (const problem of problems) {
    const like = kinds.get(kindOf(problem));
    if (like) like.push(problem);
    else kinds.set(kindOf(problem), [problem]);
  }
  return problems.flatMap((problem) => {
    const like = kinds.get(kindOf(problem)) ?? [];
    if (like.length < FOLD_AT) return [[problem]];
    return like[0] === problem ? [like] : [];
  });
}
