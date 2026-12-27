import assert from 'node:assert/strict';
import test from 'node:test';
import { placeMarks, type SliderMark } from '../src/lib/components/slider-marks.ts';

const CH = 7;

/** Where a mark's words start and end, as the stylesheet anchors them. */
function span(mark: { at: number; label: string }, width: number): [number, number] {
  const words = mark.label.length * CH;
  const left =
    mark.at === 0 ? 0 : mark.at === 100 ? width - words : (mark.at / 100) * width - words / 2;
  return [left, left + words];
}

// The Adjust dialog's own sliders. On a phone the control is 148 pixels wide,
// and a rule that only asked how far apart two notches were printed "half the
// machine" across "7 of 8".
const CORES = [0, 1, 2, 3, 4, 5, 6, 7, 8];
const cases: { name: string; values: number[]; marks: SliderMark[] }[] = [
  {
    name: 'runners on a machine',
    values: CORES,
    marks: [
      { value: 0, label: 'none' },
      { value: 4, label: 'half the machine' },
      { value: 7, label: '7 of 8' },
    ],
  },
  {
    name: 'memory held back',
    values: CORES,
    marks: [
      { value: 0, label: 'none' },
      { value: 1, label: 'recommended', recommended: true },
      { value: 8, label: '128 GB' },
    ],
  },
  {
    name: 'a recommendation just past the old rule',
    values: Array.from({ length: 101 }, (_, i) => i),
    marks: [
      { value: 0, label: 'none' },
      { value: 19, label: 'recommended', recommended: true },
      { value: 82, label: 'one per core' },
      { value: 100, label: 'all of it' },
    ],
  },
];

for (const width of [148, 320]) {
  for (const { name, values, marks } of cases) {
    test(`no two labels run into each other, ${name}, ${width} pixels wide`, () => {
      const placed = placeMarks(marks, values, width);
      assert.equal(placed.length, marks.length, 'every notch is kept');
      for (const row of [0, 1]) {
        const spans = placed.filter((m) => m.text && m.row === row).map((m) => span(m, width));
        for (let i = 1; i < spans.length; i++) {
          assert.ok(spans[i]![0] >= spans[i - 1]![1], `row ${row}: ${JSON.stringify(spans)}`);
        }
      }
    });
  }
}

test('with room for them all, every label is on the first row', () => {
  const placed = placeMarks(cases[0]!.marks, CORES, 900);
  assert.deepEqual(
    placed.map((m) => [m.row, m.text]),
    [
      [0, true],
      [0, true],
      [0, true],
    ],
  );
});
