/**
 * The longest end the controller writes: a host's name (naming.MaxHostSegment,
 * 20), the token's 8 characters and two hyphens. Longer is somebody's own text.
 */
const TAIL_MAX = 30;

/**
 * A runner's name in two: its pool's shape, and the last two parts.
 *
 * Every runner of a pool starts the same way and only `-banjo-k3f9` differs, so
 * a name cut at its end read as the same runner on every row. The first half is
 * the one to cut.
 */
export function splitRunnerName(name: string): [head: string, tail: string] {
  const tail = /^.+?(-[^-]+-[^-]+)$/.exec(name)?.[1] ?? '';
  return tail === '' || tail.length > TAIL_MAX ? [name, ''] : [name.slice(0, -tail.length), tail];
}
