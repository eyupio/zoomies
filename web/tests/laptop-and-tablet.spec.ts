/**
 * The widths between a monitor and a phone: the common laptops, a tablet either way
 * up, and the 768 pixels an upright one has.
 *
 * Most of this suite runs at one desktop size and one phone, and what breaks between
 * them breaks quietly: nothing overflows and nothing throws, a picture is simply half a
 * pixel wide or a word is cut in two.
 */
import { expect, test, type Page } from '@playwright/test';
import { dataRows, goto, grid, nav, readThrough, withoutTheStream } from './support/fixtures';

test.beforeEach(() => {
  test.skip(!!test.info().project.use.isMobile, 'these are the widths a phone does not have');
});

/** How far one element's far edges run past another's, across and down. */
const past = (inner: string, outer: string) => (page: Page) =>
  page.evaluate(
    ([inner, outer]) =>
      Math.max(
        ...[...document.querySelectorAll(outer!)].flatMap((box) => {
          const edge = box.getBoundingClientRect();
          return [...box.querySelectorAll(inner!)].map((el) => {
            const at = el.getBoundingClientRect();
            return Math.max(at.right - edge.right, at.bottom - edge.bottom);
          });
        }),
      ),
    [inner, outer],
  );

// Settings and Audit are what somebody goes looking for, and on a common laptop they
// were below the fold of a column that does not look as though it scrolls.
test('Settings and Audit stay in view on a laptop, and Tab never stops under them', async ({
  page,
}) => {
  await page.setViewportSize({ width: 1366, height: 600 });
  await goto(page, '/pools', 'Pools');
  const pinned = nav(page).getByRole('link', { name: /^(Audit|Settings)/ });
  await expect(pinned).toHaveCount(2);
  // They sit on the edge of what scrolls, which a machine's fonts can put on part of a pixel.
  for (const link of await pinned.all()) await expect(link).toBeInViewport({ ratio: 0.99 });

  await nav(page)
    .getByRole('link', { name: /^Overview/ })
    .focus();
  for (let i = 0; i < 12; i++) {
    await page.keyboard.press('Tab');
    const covered = await page.evaluate(() => {
      const link = document.activeElement!;
      if (!link.closest('.groups')) return false;
      const at = link.getBoundingClientRect();
      const top = document.elementFromPoint(at.x + at.width / 2, at.bottom - 2);
      return !link.contains(top);
    });
    expect(covered, `entry ${i + 2}`).toBe(false);
  }
});

// Its notes are as long as its picture. Side by side on every laptop between 1001 and
// 1550 pixels, the squares were left less than one across.
test('the Runners band keeps squares that can be seen beside its notes', async ({ page }) => {
  await goto(page, '/runners', 'Runners');
  const squares = page.getByTestId('band-slot-map').locator('.slots > *');
  for (const width of [1024, 1280, 1440, 1920]) {
    await page.setViewportSize({ width, height: 900 });
    await expect
      .poll(
        () =>
          squares.evaluateAll((all) =>
            Math.min(...all.map((square) => square.getBoundingClientRect().width)),
          ),
        { message: `${width} pixels` },
      )
      .toBeGreaterThanOrEqual(8);
  }
});

test('a Command centre tile holds its bar, and an event keeps its headline', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await goto(page, '/command', 'Command centre');
  await expect(page.getByTestId('command-tile').first()).toBeVisible();
  expect(await past('.bar-row', '[data-testid=command-tile]')(page)).toBeLessThanOrEqual(0);

  // The target is somebody else's text and may be cut; what happened to it may not.
  const headlines = page.locator('.ticker .what');
  await expect(headlines.first()).toBeAttached();
  expect(
    await headlines.evaluateAll((all) =>
      all.filter((el) => el.scrollWidth > el.clientWidth).map((el) => el.textContent),
    ),
  ).toEqual([]);
});

test('the Command centre on a tablet on its side shows two rows of a host', async ({ page }) => {
  await page.setViewportSize({ width: 1024, height: 768 });
  await goto(page, '/command', 'Command centre');
  await expect(page.getByTestId('command-tile').first()).toBeVisible();
  const deck = (await page.locator('.deck').boundingBox())!;
  expect(deck.height).toBeGreaterThanOrEqual(240);
});

// The bar wraps at this width. It was held to one line's height, so its second line,
// which is the way out, was drawn over the ring.
test('the Command centre keeps its way out clear of the page on a phone on its side', async ({
  page,
}) => {
  await page.setViewportSize({ width: 844, height: 390 });
  await goto(page, '/command', 'Command centre');
  await expect(page.locator('.hero')).toBeVisible();
  const exit = (await page.getByRole('link', { name: 'Exit', exact: true }).boundingBox())!;
  const hero = (await page.locator('.hero').boundingBox())!;
  expect(exit.y + exit.height).toBeLessThanOrEqual(hero.y);

  // The page scrolls here, so the round button would sit on whatever is behind it.
  const eli = page.getByRole('button', { name: 'Ask Eli', exact: true });
  await expect(eli.filter({ visible: true })).toHaveCount(1);
  await expect(page.locator('.eli-bar').getByRole('button', { name: 'Ask Eli' })).toBeVisible();
});

test('a list on a phone on its side opens with the sentence, and keeps its figures', async ({
  page,
}) => {
  await page.setViewportSize({ width: 844, height: 390 });
  await goto(page, '/runners', 'Runners');
  const band = page.getByTestId('band-runners');
  await expect(band).toBeVisible();
  await expect(band.locator('.aside')).toHaveCount(0);
  expect((await band.boundingBox())!.height).toBeLessThan(195);
  await expect(page.locator('.alone').getByText('Jobs queued')).toBeVisible();
});

// 1181 is where the sidebar opens beside the list, so it has less room than at 1180.
for (const width of [820, 1181, 1280]) {
  test(`the Workflows list keeps the state and the run number whole, ${width} pixels wide`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 1100 });
    await goto(page, '/workflows?state=queued&state=in_progress&state=completed', 'Workflows');
    const runs = grid(page, 'Workflow runs');
    await expect(dataRows(runs).first()).toBeVisible();

    for (const state of ['Queued', 'Running', 'Success']) {
      const word = dataRows(runs).getByText(state, { exact: true }).first();
      const lines = await word.evaluate((el) => {
        const range = document.createRange();
        range.selectNodeContents(el);
        return new Set([...range.getClientRects()].map((r) => Math.round(r.top))).size;
      });
      expect(lines, state).toBe(1);
    }
    expect(await past('.run *', 'td:has(> .run), td:has(.run)')(page)).toBeLessThanOrEqual(0);
  });
}

for (const width of [820, 1024]) {
  test(`Settings opened from a link shows which page it is, ${width} pixels wide`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 768 });
    for (const id of ['about', 'account', 'backups']) {
      await page.goto(`/settings/${id}`);
      const here = page.getByRole('navigation', { name: 'Settings' }).locator('[aria-current]');
      await expect(here).toHaveAttribute('href', `/settings/${id}`);
      await expect(here).toBeInViewport({ ratio: 0.99 });
      expect(await page.evaluate(() => scrollY)).toBe(0);
    }
  });
}

// 768 pixels is a phone to the rest of the page and was one pixel too many for two
// parts of it: Eli opened as a floating panel over the phone's own layout.
test('Eli and the queue agree with the page that 768 pixels is a phone', async ({ page }) => {
  await page.setViewportSize({ width: 768, height: 1024 });
  await goto(page, '/queue', 'Queue');
  await page.getByRole('button', { name: 'Select all matching', exact: true }).click();
  await expect(page.locator('.selection-bar')).toHaveCSS('position', 'static');

  await page.getByRole('button', { name: 'Ask Eli', exact: true }).click();
  await expect(page.getByRole('dialog', { name: 'Eli assistant' })).toHaveAttribute(
    'aria-modal',
    'true',
  );
});

// The search box and the two menus beside it left "All runners" 19 pixels, so it was a
// word to a line and the list started a hand lower.
test("a list's name has room beside its search, 1280 pixels wide", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await goto(page, '/runners', 'Runners');
  const name = page.getByRole('heading', { name: 'All runners' });
  await expect(name).toBeVisible();
  const lines = await name.evaluate(
    (el) => el.getBoundingClientRect().height / Number.parseFloat(getComputedStyle(el).lineHeight),
  );
  expect(lines).toBeLessThan(1.5);
});

// Long names left a big host's squares nothing at all, and the picture was words alone.
test('the Hosts band keeps the squares of a big host with a long name', async ({ page }) => {
  await withoutTheStream(page);
  await page.route(/\/api\/v1\/hosts(\?|$)/, async (route) => {
    const read = await readThrough<{ items: { name: string; capacity: number; slots: number }[] }>(
      route,
    );
    if (!read) return;
    const items = read.body.items.map((host, i) => ({
      ...host,
      name: `build-host-number-${i}-eu-west`,
      capacity: 32,
      slots: 32,
    }));
    await route.fulfill({ response: read.response, json: { ...read.body, items } });
  });
  await page.setViewportSize({ width: 1024, height: 900 });
  await goto(page, '/hosts', 'Hosts');
  const squares = page.getByTestId('band-slot-map').locator('.slots > *');
  await expect(squares.nth(32)).toBeAttached();
  await expect
    .poll(() =>
      squares.evaluateAll((all) =>
        Math.min(...all.map((square) => square.getBoundingClientRect().width)),
      ),
    )
    .toBeGreaterThanOrEqual(6);
});

// The pinned Administration group stood over the entry for the page being looked at.
for (const [width, height] of [
  [1366, 768],
  [1280, 720],
] as const) {
  test(`the sidebar shows the page it is on, ${width} by ${height}`, async ({ page }) => {
    await page.setViewportSize({ width, height });
    await goto(page, '/kennel', 'Kennel Club');
    const here = nav(page).locator('a[aria-current="page"]');
    await expect
      .poll(() =>
        here.evaluate((el) => {
          const { x, y, width, height } = el.getBoundingClientRect();
          return el.contains(document.elementFromPoint(x + width / 2, y + height - 4));
        }),
      )
      .toBe(true);
    expect(await page.evaluate(() => scrollY)).toBe(0);
  });
}

test('Settings still shows which page it is after the tablet is turned', async ({ page }) => {
  await page.setViewportSize({ width: 1194, height: 834 });
  await page.goto('/settings/about');
  const here = page.getByRole('navigation', { name: 'Settings' }).locator('[aria-current]');
  await expect(here).toBeInViewport();
  await page.setViewportSize({ width: 834, height: 1194 });
  await expect(here).toBeInViewport({ ratio: 0.99 });
});

// A state cut to "Awaiting revie" is still guessed at; one cut to its icon is not.
for (const width of [1181, 1440]) {
  test(`a job held for review says so whole in the Jobs list, ${width} pixels wide`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 900 });
    await withoutTheStream(page);
    await page.route('**/api/v1/jobs?*', async (route) => {
      const read = await readThrough(route);
      if (!read) return;
      Object.assign(read.body.items[0] ?? {}, { state: 'waiting', conclusion: '' });
      await route.fulfill({ response: read.response, json: read.body });
    });
    await goto(page, '/jobs', 'Jobs');
    const words = dataRows(grid(page, 'Jobs')).getByText('Awaiting review', { exact: true });
    await expect(words).toBeVisible();
    const past = await words.evaluate((el) => {
      const range = document.createRange();
      range.selectNodeContents(el);
      return range.getBoundingClientRect().right - el.closest('td')!.getBoundingClientRect().right;
    });
    expect(past).toBeLessThanOrEqual(0);
  });
}

// A card is the phone's, and a tablet upright is twice a phone's width: with the
// label at one edge and the value at the other, the eye lost the line between.
test('a card on a tablet keeps each value beside its name', async ({ page }) => {
  await page.setViewportSize({ width: 768, height: 1024 });
  await goto(page, '/runners', 'Runners');
  const cell = dataRows(grid(page, 'Runners')).first().locator('td[data-label="Pool"]');
  await expect(cell).toBeVisible();
  const gap = await cell.evaluate((td) => {
    const words = document.createRange();
    words.selectNodeContents(td);
    return words.getBoundingClientRect().left - td.getBoundingClientRect().left;
  });
  expect(gap).toBeLessThan(200);
});

test("a page's buttons sit beside its name, not under its description", async ({ page }) => {
  for (const width of [1280, 1024]) {
    await page.setViewportSize({ width, height: 800 });
    await goto(page, '/pools', 'Pools');
    const button = await page.locator('.page-header .actions :is(button, a)').first().boundingBox();
    const name = await page.getByRole('heading', { level: 1 }).boundingBox();
    expect(button!.y, `at ${width} pixels`).toBeLessThan(name!.y + name!.height);
  }
});
