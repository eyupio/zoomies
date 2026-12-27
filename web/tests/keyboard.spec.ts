/**
 * The shortcuts the guidelines promise, from the keyboard alone.
 *
 * These are the ones an operator learns and then relies on: `g` then a letter
 * to reach any page, `/` to get into the search on whatever page they are on,
 * `?` to be reminded of the rest. They are also the ones most easily broken by
 * a change somewhere else, because they are global listeners on a window that
 * every page shares -- and, until this file, nothing tested them at all.
 *
 * The chord's refusals matter as much as the chord: `g r` typed into an open
 * confirmation must not navigate away from the thing being confirmed, and `g`
 * typed into a search box is a letter, not a shortcut.
 */
import { expect, test, type Page } from '@playwright/test';
import {
  dataRows,
  FIXTURE,
  goto,
  grid,
  isFocused,
  openColumnPanel,
  pageHeading,
  waitForRows,
} from './support/fixtures';

/** `g` then a letter, with the pause an operator actually leaves between them. */
async function chord(page: Page, letter: string): Promise<void> {
  await page.keyboard.press('g');
  await page.keyboard.press(letter);
}

// The whole list, from docs/ui-guidelines.md section 4. Each is checked from
// the Overview so a failure names the destination rather than the starting
// point, and the headings are the pages' own <h1>s.
const JUMPS = [
  { key: 'd', path: '/command', heading: 'Command centre' },
  { key: 'p', path: '/pools', heading: 'Pools' },
  { key: 'r', path: '/runners', heading: 'Runners' },
  { key: 'w', path: '/workflows', heading: 'Workflows' },
  // Out of the navigation, still one chord away: the page every link that
  // names a job lands on.
  { key: 'j', path: '/jobs', heading: 'Jobs' },
  { key: 'u', path: '/usage', heading: 'Usage' },
  { key: 'h', path: '/hosts', heading: 'Hosts' },
  { key: 'v', path: '/providers', heading: 'Providers' },
  { key: 'i', path: '/installations', heading: 'Installations' },
  { key: 'e', path: '/repairs', heading: 'Eli repairs' },
  { key: 'm', path: '/migrate', heading: 'Migrate repositories' },
  { key: 'a', path: '/audit', heading: 'Audit' },
  // Settings is a section: on a desktop its address goes straight to the
  // first page, on a phone it is the list of them.
  {
    key: 's',
    path: '/settings',
    heading: /^(Account|Settings)$/,
    lands: /\/settings(\/account)?$/,
    /** What the shortcut sheet calls it, where the heading is a pattern. */
    label: 'Settings',
  },
] as const;

test('g then a letter reaches every page in the navigation', async ({ page }) => {
  await goto(page, '/', 'Overview');

  for (const jump of JUMPS) {
    await chord(page, jump.key);
    await expect(
      pageHeading(page, jump.heading),
      `g ${jump.key} reaches ${jump.path}`,
    ).toBeVisible();
    await expect(page).toHaveURL('lands' in jump ? jump.lands : new RegExp(`${jump.path}$`));

    // Back to the Overview by its own chord, which checks `g o` nine times
    // over without a test of its own.
    await chord(page, 'o');
    await expect(pageHeading(page, 'Overview')).toBeVisible();
  }
});

test('a chord typed into a field is text, and one typed under a dialog goes nowhere', async ({
  page,
}) => {
  await goto(page, '/runners', 'Runners');
  const search = page.getByRole('searchbox', { name: 'Search runners' });

  // Into a text field, `g` is the letter g: the chord never fires, so the page
  // does not change under somebody in the middle of typing a runner's name.
  //
  // And the field keeps the keyboard while it does. The search writes itself
  // into the query string, which used to re-run the shell's post-navigation
  // focus move and hand the keyboard to the page heading -- so the second
  // character of every search was swallowed, on every page that has one.
  await search.click();
  await chord(page, 'r');
  await expect(page).toHaveURL(/\/runners/);
  await expect(search).toHaveValue('gr');
  expect(await isFocused(search), 'the search still has the keyboard').toBe(true);
  await search.fill('');

  // Under an open dialog the keyboard belongs to the dialog: a jump typed
  // there must not navigate away from the thing waiting for an answer.
  await goto(page, `/runners/${FIXTURE.busyRunnerId}`, FIXTURE.busyRunner);
  await page.getByRole('button', { name: 'Drain', exact: true }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog).toBeVisible();

  await chord(page, 'p');
  await expect(dialog, 'the dialog is still waiting').toBeVisible();
  await expect(page).not.toHaveURL(/\/pools/);

  // Escape is the one shortcut an overlay still lets through.
  await page.keyboard.press('Escape');
  await expect(dialog).toBeHidden();
});

test('slash focuses the search on a page that has one, and the palette on a page that does not', async ({
  page,
}) => {
  await goto(page, '/runners', 'Runners');
  const search = page.getByRole('searchbox', { name: 'Search runners' });
  await expect(search).not.toBeFocused();

  await page.keyboard.press('/');
  expect(await isFocused(search), 'slash lands in the page search').toBe(true);

  // Typed again from inside the field it is a slash, not a shortcut -- a
  // runner name can contain one.
  await page.keyboard.press('/');
  await expect(search).toHaveValue('/');
  await search.fill('');

  // The Overview has nothing of its own to search, so it falls back to the
  // palette, which can search everything.
  await goto(page, '/', 'Overview');
  await page.keyboard.press('/');
  await expect(page.getByRole('dialog', { name: 'Command palette' })).toBeVisible();
});

test('question mark opens the shortcut list, and it agrees with the keys themselves', async ({
  page,
}) => {
  await goto(page, '/', 'Overview');
  await page.keyboard.press('?');

  const sheet = page.getByRole('dialog', { name: 'Keyboard shortcuts' });
  await expect(sheet).toBeVisible();

  // Lower case, because that is the key an operator presses and what the
  // navigation shows beside each entry.
  await expect(sheet.getByText('Focus the search on this page')).toBeVisible();
  for (const jump of JUMPS) {
    const row = sheet
      .locator('.row', { hasText: 'label' in jump ? jump.label : jump.heading })
      .first();
    await expect(row.locator('kbd').first(), `${jump.heading} is reached with g`).toHaveText('g');
    await expect(row.locator('kbd').nth(1)).toHaveText(jump.key);
  }

  await page.keyboard.press('Escape');
  await expect(sheet).toBeHidden();
});

test('Home and End move tab focus together with the selected panel', async ({ page }) => {
  // A provider's page is the one in the navigation's reach that still keeps
  // its sections behind tabs.
  await goto(page, `/providers/${FIXTURE.providerId}`, FIXTURE.provider);
  const tabs = page.getByRole('tablist', { name: 'Provider sections' });
  await tabs.getByRole('tab', { name: 'Machines' }).focus();
  await page.keyboard.press('End');
  await expect(tabs.getByRole('tab', { name: 'Orphan review' })).toBeFocused();
  await expect(tabs.getByRole('tab', { name: 'Orphan review' })).toHaveAttribute(
    'aria-selected',
    'true',
  );
  await page.keyboard.press('Home');
  await expect(tabs.getByRole('tab', { name: 'Machines', exact: true })).toBeFocused();
  await expect(tabs.getByRole('tab', { name: 'Machines', exact: true })).toHaveAttribute(
    'aria-selected',
    'true',
  );
});

/*
 * A wall display is driven from a keyboard as often as a mouse: whoever walks
 * up to it has one and no pointer. Every kind of item on the command centre is
 * reached by Tab, and each one shows where the keyboard is when it gets there.
 */
test('every item on the command centre is reached by Tab, and shows its focus', async ({
  page,
}) => {
  test.skip(!!test.info().project.use.isMobile, 'Tab is the desktop keyboard');
  // A hundred and fifty presses, each read back from the page, is five to
  // seven seconds on a quick machine and past the thirty-second limit on the
  // fleet's slowest runners, where the whole suite takes two and a half times
  // as long. Nothing here waits on anything, so the limit only measured the
  // machine: it failed twice running on one class of runner and never on the
  // others.
  test.slow();
  await goto(page, '/command', 'Command centre');
  await expect(page.getByTestId('command-lane').first()).toBeVisible();
  await expect(page.getByRole('region', { name: /^Waiting/ })).toHaveAttribute(
    'aria-busy',
    'false',
  );

  const kinds = new Set<string>();
  const unringed: string[] = [];
  // More presses than the fixture's page has stops, so every one is visited;
  // focus wraps round the document and the set of kinds stops growing.
  for (let press = 0; press < 150; press++) {
    await page.keyboard.press('Tab');
    const seen = await page.evaluate(() => {
      const el = document.activeElement as HTMLElement | null;
      if (!el || el === document.body) return null;
      const kind =
        el.dataset.testid ??
        (el.closest('.hero .figures') ? 'figure' : null) ??
        (el.closest('[data-testid="command-lane"]') && el.classList.contains('head')
          ? 'lane'
          : null) ??
        (el.closest('.rail') && el.tagName === 'BUTTON' ? 'job' : null) ??
        (el.closest('.ticker') && el.tagName === 'A' ? 'event' : null) ??
        (el.textContent ?? '').trim();
      // Shown means changed by focus: a tile or a card can carry a shadow at
      // rest, which a check for "any shadow" would take for a ring. The same
      // element is read focused and unfocused, then focused again so the next
      // Tab carries on from it, and with transitions off so neither reading
      // catches a ring halfway in.
      const look = () => {
        const style = getComputedStyle(el);
        return [style.boxShadow, style.outlineStyle, style.outlineWidth, style.outlineColor].join(
          '|',
        );
      };
      const still = document.createElement('style');
      still.textContent = '*, *::before, *::after { transition: none !important; }';
      document.head.append(still);
      const focused = look();
      el.blur();
      const resting = look();
      el.focus();
      still.remove();
      return { kind, ringed: focused !== resting, inMain: !!el.closest('.command') };
    });
    if (!seen) continue;
    if (seen.inMain) {
      kinds.add(seen.kind);
      if (!seen.ringed) unringed.push(seen.kind);
    }
  }

  for (const kind of [
    'command-ring',
    'figure',
    'lane',
    'command-tile',
    'command-free',
    'job',
    'Exit',
  ]) {
    expect(kinds, `${kind} is reached by Tab`).toContain(kind);
  }
  expect(unringed, 'items that took focus without showing it').toEqual([]);
});

/*
 * A list is reached and worked without a mouse. Every heading used to be three
 * Tab stops, so ten columns were thirty presses before the first row; the rows
 * have keys of their own, and what moves and sizes a column is in one menu.
 */
test('J and K go to the rows and walk them, and a chord is still a chord', async ({ page }) => {
  await goto(page, '/runners', 'Runners');
  const rows = dataRows(grid(page, 'Runners'));
  await waitForRows(grid(page, 'Runners'));

  await page.keyboard.press('j');
  await expect(rows.nth(0)).toBeFocused();
  await page.keyboard.press('j');
  await expect(rows.nth(1)).toBeFocused();
  await page.keyboard.press('k');
  await expect(rows.nth(0)).toBeFocused();
  // The first row is the top: K there stays put rather than losing the place.
  await page.keyboard.press('k');
  await expect(rows.nth(0)).toBeFocused();

  // In a field it is a letter.
  const search = page.getByRole('searchbox', { name: 'Search runners' });
  await search.focus();
  await page.keyboard.press('j');
  await expect(search).toHaveValue('j');
  await search.fill('');
  await search.blur();

  await page.keyboard.press('j');
  await expect(rows.nth(0)).toBeFocused();
  await chord(page, 'j');
  await expect(pageHeading(page, 'Jobs')).toBeVisible();
});

test('the grip and the resize edge are not Tab stops, and the Columns menu does both', async ({
  page,
  isMobile,
}) => {
  test.skip(!!isMobile, 'Tab is the desktop keyboard');
  await goto(page, '/runners', 'Runners');
  const runners = grid(page, 'Runners');
  await waitForRows(runners);
  const stops = await runners
    .locator('thead')
    .evaluate((head) =>
      [...head.querySelectorAll<HTMLElement>('.move, .resizer')].filter((b) => b.tabIndex >= 0),
    );
  expect(stops).toHaveLength(0);

  // Everything the headings could do from the keyboard, for every column the
  // headings had it for: the ones that cannot be hidden are in the menu too.
  const panel = await openColumnPanel(page);
  const headings = await runners.locator('thead th[data-table-column]').count();
  await expect(panel.getByRole('button', { name: /^Make .* wider$/ })).not.toHaveCount(0);
  expect(
    await panel.getByRole('button', { name: /^Move .* left$/ }).count(),
  ).toBeGreaterThanOrEqual(headings);
  await expect(panel.getByRole('checkbox', { name: 'Name' })).toBeDisabled();

  const name = runners.locator('thead th[data-table-column="name"]');
  const width = async () => (await name.boundingBox())!.width;
  const before = await width();
  const wider = panel.getByRole('button', { name: 'Make Name wider' });
  await wider.focus();
  await page.keyboard.press('Enter');
  await page.keyboard.press('Enter');
  await expect.poll(width).toBeCloseTo(before + 16, 0);
  await panel.getByRole('button', { name: 'Make Name narrower' }).press('Enter');
  await expect.poll(width).toBeCloseTo(before + 8, 0);

  const place = () => name.evaluate((th) => [...th.parentElement!.children].indexOf(th));
  const from = await place();
  const right = panel.getByRole('button', { name: 'Move Name right' });
  await right.focus();
  await page.keyboard.press('Enter');
  await expect.poll(place).toBe(from + 1);
  await expect(right, 'the button keeps the keyboard, to be pressed again').toBeFocused();
  await page.keyboard.press('Enter');
  await expect.poll(place).toBe(from + 2);
});

test('a hidden column says why it cannot be sized, to a reader and to a mouse', async ({
  page,
  isMobile,
}) => {
  test.skip(!!isMobile, 'a card has no columns to size');
  await goto(page, '/runners', 'Runners');
  await waitForRows(grid(page, 'Runners'));
  const panel = await openColumnPanel(page);
  const host = panel.getByRole('checkbox', { name: 'Host', exact: true });
  const wider = panel.getByRole('button', { name: 'Make Host wider' });
  await expect(wider).toBeEnabled();
  await host.uncheck();

  await expect(wider).toBeDisabled();
  await expect(wider).toHaveAccessibleDescription('Hidden. Show the column to size it.');
  await wider.hover();
  await expect(page.locator('.bubble:popover-open')).toContainText(
    'Hidden. Show the column to size it.',
  );
  // It can be reached, so it has to refuse for itself.
  await wider.press('Enter');
  await host.check();
  await expect(wider).toBeEnabled();
  await expect(wider).not.toHaveAccessibleDescription(/.+/);
});
