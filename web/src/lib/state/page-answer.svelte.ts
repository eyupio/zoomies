/**
 * A page's answer, held for the top bar.
 *
 * A band opens its page on one figure, and on a phone it is the first thing to
 * scroll away: by the third row of a list the count the page led with is a
 * screen behind. The band leaves its answer here and says when its sentence has
 * gone under the top bar, and the top bar carries it from then on, in the room
 * the page's name already had. Nothing else writes to it, and a page with no
 * band leaves it empty.
 */
export const pageAnswer = $state({
  /** The band's accent line, or its headline when it has none; no full stop. */
  text: '',
  /** True while the band's sentence is above the top bar. */
  away: false,
});
