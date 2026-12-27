/**
 * Windows high contrast mode, which draws every background and shadow in the page's
 * own colour. A state that was only one of those is then not there at all, and nothing
 * about the page looks broken.
 *
 * The colours are read off the screen: a computed style still gives the one the rule
 * asked for.
 */
import { expect, test, type Locator, type Page } from '@playwright/test';
import { dataRows, goto, grid, nav } from './support/fixtures';

test.use({ forcedColors: 'active', colorScheme: 'dark' });

/** The colours of a control as it is drawn, most common first; `words` reads only the text's box. */
async function colours(page: Page, target: Locator, words = false): Promise<string[]> {
  await target.scrollIntoViewIfNeeded();
  const clip = await target.evaluate((el, inside) => {
    const range = document.createRange();
    range.selectNodeContents(el);
    const { x, y, width, height } = (inside ? range : el).getBoundingClientRect();
    return { x, y, width, height };
  }, words);
  const shot = (await page.screenshot({ clip })).toString('base64');
  return page.evaluate(async (data) => {
    const bytes = Uint8Array.from(atob(data), (c) => c.charCodeAt(0));
    const image = await createImageBitmap(new Blob([bytes], { type: 'image/png' }));
    const ink = new OffscreenCanvas(image.width, image.height).getContext('2d')!;
    ink.drawImage(image, 0, 0);
    const { data: px } = ink.getImageData(0, 0, image.width, image.height);
    const count = new Map<string, number>();
    for (let i = 0; i < px.length; i += 4) {
      const key = `${px[i]},${px[i + 1]},${px[i + 2]}`;
      count.set(key, (count.get(key) ?? 0) + 1);
    }
    return [...count].sort((a, b) => b[1] - a[1]).map(([key]) => key);
  }, shot);
}

test('a switch that is on, the choice in force and the current page are filled in', async ({
  page,
}) => {
  await goto(page, '/settings/appearance', 'Appearance');

  const toggle = page.getByRole('switch', { name: 'Runners band picture' });
  await expect(toggle).toHaveAttribute('aria-checked', 'true');
  const on = (await colours(page, toggle))[0];
  await toggle.click();
  await expect(toggle).toHaveAttribute('aria-checked', 'false');
  await expect.poll(async () => (await colours(page, toggle))[0]).not.toBe(on);
  // Off, it still shows which side its thumb is on.
  expect((await colours(page, toggle.locator('.thumb')))[0]).not.toBe(
    (await colours(page, toggle))[0],
  );

  const theme = page.getByRole('group', { name: 'Theme' });
  const [chosen, other] = [
    theme.locator('button[aria-pressed="true"]'),
    theme.locator('button[aria-pressed="false"]').first(),
  ];
  expect((await colours(page, chosen))[0]).not.toBe((await colours(page, other))[0]);

  // A phone lists neither menu; its More button has a test of its own below.
  const menus =
    (page.viewportSize()?.width ?? 0) < 769
      ? []
      : [nav(page), page.getByRole('navigation', { name: 'Settings' })];
  for (const links of menus) {
    const here = links.locator('a[aria-current]').first();
    const elsewhere = links.locator('a:not([aria-current])').first();
    const fill = (await colours(page, here))[0];
    expect(fill).not.toBe((await colours(page, elsewhere))[0]);
    // The mode stands words on a box of the page's colour, and these are that colour.
    expect((await colours(page, here.locator('.label'), true))[0], 'its name can be read').toBe(
      fill,
    );
  }
});

test('the squares in Runners by host keep the colours their legend gives them', async ({
  page,
}) => {
  test.skip((page.viewportSize()?.width ?? 0) < 769, 'a phone does not draw the band picture');
  await goto(page, '/runners', 'Runners');
  const map = page.getByTestId('band-slot-map');
  const [busy, idle] = [
    map.locator('.slots .sq[data-kind="busy"]').first(),
    map.locator('.legend .sq[data-kind="idle"]').first(),
  ];
  await expect(busy).toBeVisible();
  const ground = (await colours(page, map))[0];
  const drawn = [(await colours(page, busy))[0], (await colours(page, idle))[0], ground];
  expect(new Set(drawn).size, drawn.join(' | ')).toBe(3);
});

test('the keyboard can be seen on the command centre and in a row of choices', async ({ page }) => {
  await goto(page, '/settings/appearance', 'Appearance');
  const choice = page.getByRole('group', { name: 'Theme' }).locator('button').first();
  const still = await colours(page, choice);
  // Reached with Tab, so the browser counts it as the keyboard.
  await page
    .locator('main')
    .getByRole('button', { name: /^Reset visual style/ })
    .focus();
  await page.keyboard.press('Tab');
  await expect(choice).toBeFocused();
  expect(await colours(page, choice)).not.toEqual(still);

  await page.goto('/command');
  const lane = page.locator('#main a.tile, .deck a').first();
  await expect(lane).toBeVisible();
  await page.keyboard.press('Tab');
  await lane.focus();
  const ring = await lane.evaluate((el) => {
    const s = getComputedStyle(el);
    return { style: s.outlineStyle, width: Number.parseFloat(s.outlineWidth) };
  });
  expect(ring).toEqual({ style: 'solid', width: 2 });
});

// The wordmark is a shape cut from a background, which this mode takes away, and the
// paw followed the chosen theme: white on white once the system's own ground was light.
for (const colorScheme of ['light', 'dark'] as const) {
  test(`the logo is on the page when the system's ground is ${colorScheme}`, async ({ page }) => {
    test.skip((page.viewportSize()?.width ?? 0) < 769, 'a phone has no side menu to carry it');
    await page.emulateMedia({ colorScheme, forcedColors: 'active' });
    await goto(page, '/runners', 'Runners');
    const logo = page.locator('.sidebar, nav').locator('.logo').first();
    for (const part of [logo.locator('.art'), logo.locator('.wordmark')]) {
      // The picture's edges are soft, so what matters is ink that is far from the ground.
      const reds = (await colours(page, part)).map((colour) => Number.parseInt(colour));
      expect(Math.max(...reds) - Math.min(...reds)).toBeGreaterThan(200);
    }
  });
}

test('a ticked row, and the theme in force in the account menu, show the keyboard', async ({
  page,
}) => {
  await goto(page, '/runners', 'Runners');
  const rows = dataRows(grid(page, 'Runners'));
  await rows.first().getByRole('checkbox').check();
  await rows.first().focus();
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('ArrowUp');
  await expect(rows.first()).toBeFocused();
  const outline = (el: Locator) => el.evaluate((node) => getComputedStyle(node).outlineColor);
  const ticked = await outline(rows.first());
  await page.keyboard.press('ArrowDown');
  expect(ticked, 'as an unticked row is ringed').toBe(await outline(rows.nth(1)));

  await page.getByRole('button', { name: /^Account menu|^Authentication disabled/ }).click();
  const themes = page.getByRole('menuitemradio');
  await expect(themes.first()).toBeVisible();
  const chosen = page.locator('[role="menuitemradio"][aria-checked="true"]').first();
  const other = page.locator('[role="menuitemradio"][aria-checked="false"]').first();
  expect((await colours(page, chosen))[0]).not.toBe((await colours(page, other))[0]);
});

test('a pressed series keeps the colour of its line in sight', async ({ page }) => {
  await goto(page, '/usage', 'Usage');
  const chip = page
    .locator('[aria-pressed="true"]')
    .filter({ has: page.locator('svg.stroke') })
    .first();
  const key = chip.locator('svg.stroke');
  await expect(key).toBeVisible();
  // On the page's own ground, and not on the fill that says the chip is pressed.
  expect((await colours(page, key))[0]).not.toBe((await colours(page, chip))[0]);
});

test('a pool shows how far it is from its ceiling', async ({ page }) => {
  test.skip((page.viewportSize()?.width ?? 0) < 769, 'a phone does not draw the band picture');
  await goto(page, '/pools', 'Pools');
  const track = page.getByTestId('band-pools').locator('.track').last();
  await expect(track).toBeVisible();
  const ends = await track.evaluate((el) => {
    const s = getComputedStyle(el);
    return Number.parseFloat(s.outlineWidth) > 0 && s.outlineStyle === 'solid';
  });
  expect(ends).toBe(true);
});

test('the way to the rest of the page is filled when that is where you are', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 800 });
  await goto(page, '/hosts', 'Hosts');
  const more = nav(page).getByRole('button', { name: 'More' });
  const elsewhere = nav(page).locator('a').first();
  expect((await colours(page, more))[0]).not.toBe((await colours(page, elsewhere))[0]);
});

test.describe('with a light system and the dark theme', () => {
  test.use({ colorScheme: 'light' });
  test.beforeEach(({ page }) =>
    page.addInitScript(() => localStorage.setItem('zoomies.theme', 'dark')),
  );

  test('a free slot is the quietest mark, and a bar shows what is busy', async ({ page }) => {
    test.skip((page.viewportSize()?.width ?? 0) < 769, 'a phone does not draw the band picture');
    await goto(page, '/hosts', 'Hosts');
    const map = page.getByTestId('band-slot-map');
    const free = map.locator('.slots .sq[data-kind="free"]').first();
    await expect(free).toBeVisible();
    expect((await colours(page, free))[0]).toBe((await colours(page, map))[0]);

    const live = page.locator('main .track .live').first();
    await expect(live).toBeAttached();
    expect(await live.evaluate((el) => getComputedStyle(el).backgroundColor)).toBe(
      'rgba(0, 0, 0, 0)',
    );
  });

  test('the words on a chart are the colour of the other words', async ({ page }) => {
    await goto(page, '/usage', 'Usage');
    const word = page.locator('main svg text').first();
    await expect(word).toBeVisible();
    const [chart, page_] = [
      await word.evaluate((el) => getComputedStyle(el).fill),
      await page.getByRole('heading', { level: 1 }).evaluate((el) => getComputedStyle(el).color),
    ];
    expect(chart).toBe(page_);
  });
});
