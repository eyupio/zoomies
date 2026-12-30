/**
 * The scrollbar is a control an operator has to be able to find and take hold
 * of, which docs/ui-guidelines.md section 1.8 fixes at a token's width on a
 * pointer device and leaves to the browser's overlay bar on a phone.
 *
 * A file of its own because headless Chromium hides every scrollbar unless
 * told not to, and a hidden scrollbar measures exactly like a thin one --
 * nothing -- so the browser here is launched with that flag dropped, and a
 * launch option cannot change inside a describe block.
 */
import { expect, test } from '@playwright/test';
import { browserOverride, goto, grid, waitForRows } from './support/fixtures';

test.use({
  launchOptions: {
    ...('launchOptions' in browserOverride ? browserOverride.launchOptions : {}),
    ignoreDefaultArgs: ['--hide-scrollbars'],
  },
});

test('the scrollbar is wide enough to take hold of, and out of the way on a phone', async ({
  page,
  isMobile,
}) => {
  // The finished jobs are more rows than the grid shows at once, so on a desktop
  // the frame around the table scrolls. Asked for by name rather than left to the page's
  // own view, which opens on what is running and on a quiet fleet is three
  // rows -- not enough to scroll, and the scrollbar is the whole subject here.
  // Reached structurally: nothing in the accessibility tree names a scroll
  // frame, and the grid is the element inside it.
  await goto(page, '/jobs?state=completed', 'Jobs');
  const jobs = grid(page, 'Jobs');
  await waitForRows(jobs);

  const measured = await jobs.evaluate((table) => {
    const frame = table.parentElement as HTMLElement;
    const style = getComputedStyle(frame);
    const borders = parseFloat(style.borderLeftWidth) + parseFloat(style.borderRightWidth);
    return {
      overflows: frame.scrollHeight > frame.clientHeight,
      // What the scrollbar takes out of the frame's width, which is its whole
      // hit target -- or nothing, for an overlay scrollbar.
      gutter: frame.offsetWidth - frame.clientWidth - borders,
      size: parseFloat(
        getComputedStyle(document.documentElement).getPropertyValue('--z-scrollbar-size'),
      ),
    };
  });
  if (isMobile) {
    // The cards flow and the page scrolls them: a window of their own showed two.
    expect(measured.overflows, 'the page scrolls the cards, not a frame').toBe(false);
    // A finger scrolls the content, never the bar, so the phone keeps the
    // browser's overlay scrollbar and no column is reserved for one.
    expect(measured.gutter, 'no column is reserved on a phone').toBe(0);
  } else {
    expect(measured.overflows, 'the jobs grid has something to scroll').toBe(true);
    // The column is drawn at the token's width, and all of it is the target.
    // This is the regression guard: set `scrollbar-width` beside the
    // `::-webkit-scrollbar` rules and Chromium ignores them, draws its own
    // thin bar, and this stops being equal.
    expect(measured.gutter, 'the scrollbar column is the token width').toBe(measured.size);
  }
});
