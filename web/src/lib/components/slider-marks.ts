/** A slider notch worth naming. */
export interface SliderMark {
  value: number;
  label: string;
  /** The notch the recommendation sits on, drawn with a ring. */
  recommended?: boolean;
}

export interface PlacedMark extends SliderMark {
  /** How far along the slider, as a percentage. */
  at: number;
  row: 0 | 1;
  /** Which part of the words stands at the notch. */
  anchor: 'start' | 'middle' | 'end';
  /** Whether the words are drawn. The notch always is. */
  text: boolean;
}

/** What a letter of a label is worth. shortcut: measured 5.9 to 7.6 in the
    product's font, measure the words themselves if another one makes them touch. */
const CHAR_PX = 7;
const GAP_PX = 4;

/** How far along the notches the `i`th of `count` is, as a percentage. */
export const share = (i: number, count: number): number =>
  count > 1 ? (100 * i) / (count - 1) : 0;

/**
 * Where each mark's words go on a slider `width` pixels wide: the first row, or
 * the second when they would print over the ones before, or nowhere when
 * neither has room. The value beside the control always says it in full.
 */
export function placeMarks(
  marks: readonly SliderMark[],
  values: readonly number[],
  width: number,
): PlacedMark[] {
  /** Where the last words on each row end. */
  const ends = [-Infinity, -Infinity];
  return [...marks]
    .sort((a, b) => a.value - b.value)
    .flatMap((mark) => {
      const i = values.indexOf(mark.value);
      if (i === -1) return [];
      const at = share(i, values.length);
      const words = mark.label.length * CHAR_PX;
      const notch = (at / 100) * width;
      // Centred words near an end would hang out of the control, over whatever holds it.
      const anchor = notch < words / 2 ? 'start' : notch + words / 2 > width ? 'end' : 'middle';
      const left = { start: notch, middle: notch - words / 2, end: notch - words }[anchor];
      const free = ends.findIndex((end) => end + GAP_PX <= left);
      if (free !== -1) ends[free] = left + words;
      return [{ ...mark, at, anchor, row: free === 1 ? 1 : 0, text: free !== -1 }];
    });
}
