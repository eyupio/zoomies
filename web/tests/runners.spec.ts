/**
 * The Runners grid.
 *
 * This is where an operator spends an incident, so it protects the things
 * that make a grid trustworthy: the rows say what state each runner is in, a
 * narrowed view is a URL somebody can paste to a colleague and reload, the
 * columns an operator chose stay chosen, the keyboard alone can drive it, and
 * anything destructive names the runner it is about and does nothing at all
 * when you change your mind.
 */
import { expect, test, type Locator, type Page } from '@playwright/test';
import {
  cellUnder,
  dataRows,
  FIXTURE,
  goto,
  grid,
  pageHeading,
  readThrough,
  reload,
  rowCount,
  waitForRows,
  withoutTheStream,
} from './support/fixtures';

/**
 * Every state badge the grid can draw, from web/src/lib/status.ts, in the plain
 * words a browser that has not chosen the kennel's vocabulary is shown.
 */
const STATES = ['Provisioning', 'Registering', 'Idle', 'Busy', 'Draining', 'Failed', 'Removed'];

const runners = (page: Page) => grid(page, 'Runners');
const stateChips = (page: Page) => page.getByRole('group', { name: 'Filter by runner state' });

/** Wait for the first page of rows rather than for the network to go quiet. */
async function runnerRows(page: Page): Promise<Locator> {
  return waitForRows(runners(page));
}

/** The name in a row, read from the row rather than assumed: rows are sorted. */
async function nameOf(row: Locator): Promise<string> {
  return (await row.getByRole('link').first().innerText()).trim();
}

test('the grid lists the seeded runners with their states', async ({ page }) => {
  await goto(page, '/runners', 'Runners');
  const rows = await runnerRows(page);

  // The seed writes twelve runners; the terminal ones are hidden by default,
  // and the scheduler works on the rest as it catches up -- draining the idle
  // ones, giving up on the ones no agent ever collects -- so the count is a
  // floor rather than an exact number. Three busy, three draining and one idle
  // survive indefinitely, because nothing is there to finish their jobs.
  expect(await rows.count()).toBeGreaterThanOrEqual(6);
  await expect(rowCount(page)).toContainText(/of \d+\s+runners/);

  const gridLocator = runners(page);
  await expect(await cellUnder(gridLocator, rows.first(), 'Status')).toBeVisible();

  const states = await gridLocator.locator('[data-runner-status] .label').allTextContents();
  expect(states.length).toBe(await rows.count());
  for (const label of states) {
    expect(STATES, `"${label.trim()}" is one of the states the product defines`).toContain(
      label.trim(),
    );
  }

  const busy = rows.filter({ hasText: FIXTURE.busyRunner });
  await expect(busy).toHaveCount(1);
  await expect(busy).toContainText('Busy');
  await expect(busy).toContainText(FIXTURE.linuxPool);
});

test('a filter no chip can say is still said above the list', async ({ page }) => {
  const inEffect = page.getByRole('group', { name: 'Filters in effect' });
  await goto(page, '/runners?state=removed', 'Runners');
  await expect(inEffect.getByRole('button', { name: /^Remove the State filter/ })).toBeVisible();
  // Nor is a pool out of use, on a fleet with none: its chip is not drawn.
  await goto(page, '/pools?status=unused', 'Pools');
  await expect(inEffect.getByRole('button', { name: /^Remove the Status filter/ })).toBeVisible();
});

test('filtering by state narrows the rows and puts the filter in the URL', async ({ page }) => {
  await goto(page, '/runners', 'Runners');
  await runnerRows(page);
  const before = await dataRows(runners(page)).count();

  // On the page and not in the window, which the click may scroll to reach the chip.
  const top = () =>
    stateChips(page).evaluate((node) => node.getBoundingClientRect().top + window.scrollY);
  const unmoved = await top();
  await stateChips(page).getByRole('button', { name: /^Busy/ }).click();

  await expect(page).toHaveURL(/[?&]state=busy/);
  // The pressed chip says it, so nothing is put above the list to push the chips down.
  await expect(stateChips(page).getByRole('button', { name: /^Busy/ })).toHaveAttribute(
    'aria-pressed',
    'true',
  );
  expect(await top()).toBeCloseTo(unmoved, 0);
  await expect(page.getByRole('group', { name: 'Filters in effect' })).toHaveCount(0);

  const filtered = dataRows(runners(page));
  await expect(filtered.first()).toBeVisible();
  await expect(filtered).not.toHaveCount(before);
  for (const label of await runners(page)
    .locator('[data-runner-status] .label')
    .allTextContents()) {
    expect(label.trim(), 'every remaining row matches the filter').toBe('Busy');
  }
  const narrowed = await filtered.count();

  // The whole point of keeping filters in the URL: paste it, get the same view.
  await reload(page, 'Runners');
  await expect(page).toHaveURL(/[?&]state=busy/);
  await expect(dataRows(runners(page))).toHaveCount(narrowed);
  await expect(stateChips(page).getByRole('button', { name: /^Busy/ })).toHaveAttribute(
    'aria-pressed',
    'true',
  );
});

test("the card's eyebrow counts the runners the stats know and the ones that are live", async ({
  page,
}) => {
  await goto(page, '/runners', 'Runners');
  await runnerRows(page);
  const stats = (await (await page.request.get('/api/v1/stats')).json()) as {
    runners: Record<string, number>;
  };
  const r = stats.runners;
  const live =
    (r.provisioning ?? 0) +
    (r.registering ?? 0) +
    (r.idle ?? 0) +
    (r.busy ?? 0) +
    (r.draining ?? 0);
  await expect(page.locator('.list-card header .eyebrow')).toHaveText(
    `${r.total} known, ${live} live`,
  );
});

test('the Include removed switch keeps its sentence in the card head', async ({ page }) => {
  await goto(page, '/runners', 'Runners');
  await runnerRows(page);
  await expect(page.locator('.list-card').getByText('Kept for a while as history.')).toBeVisible();
});

test('a layout saved before Age was hidden by default keeps Age on the screen', async ({
  page,
}) => {
  test.skip(
    (page.viewportSize()?.width ?? 1000) < 1181,
    'a narrow window folds wide columns anyway',
  );
  // An operator who arranged this grid before the default changed sees no
  // change: a record with a layout and no `shown` list is one from before.
  await page.addInitScript(() => {
    localStorage.setItem(
      'zoomies.prefs',
      JSON.stringify({ grids: { runners: { hidden: ['host'] } } }),
    );
  });
  await goto(page, '/runners', 'Runners');
  await runnerRows(page);
  await expect(runners(page).getByRole('columnheader', { name: /\bAge\b/ })).toBeVisible();
  await expect(runners(page).getByRole('columnheader', { name: /\bHost\b/ })).toHaveCount(0);
});

test('two chips are two states in the address, and All clears them', async ({ page }) => {
  await goto(page, '/runners', 'Runners');
  await runnerRows(page);
  await stateChips(page).getByRole('button', { name: /^Busy/ }).click();
  await stateChips(page)
    .getByRole('button', { name: /^Draining/ })
    .click();
  await expect(page).toHaveURL(/state=busy/);
  await expect(page).toHaveURL(/state=draining/);
  await stateChips(page).getByRole('button', { name: /^All/ }).click();
  await expect(page).not.toHaveURL(/state=/);
  await expect(stateChips(page).getByRole('button', { name: /^All/ })).toHaveAttribute(
    'aria-pressed',
    'true',
  );
});

test('a state the product does not have is ignored, with All pressed', async ({ page }) => {
  // The questions are compared, not the rows: another spec's runner can leave between the two.
  // The table's own, by its sort: the sidebar asks for the fleet's at the same moment.
  const asked: string[] = [];
  page.on('request', (request) => {
    const url = new URL(request.url());
    if (url.pathname === '/api/v1/runners' && url.searchParams.has('sort')) asked.push(url.search);
  });
  await goto(page, '/runners', 'Runners');
  await runnerRows(page);
  const plain = asked[0];
  expect(plain).toBeTruthy();
  asked.length = 0;
  await goto(page, '/runners?state=bogus', 'Runners');
  await runnerRows(page);
  expect(asked[0]).toBe(plain);
  await expect(stateChips(page).getByRole('button', { name: /^All/ })).toHaveAttribute(
    'aria-pressed',
    'true',
  );
});

test('the chips drop their counts while a pool filter is in force', async ({ page }) => {
  // The counts are the fleet's; beside one pool's rows they would be wrong.
  await goto(page, '/runners', 'Runners');
  await runnerRows(page);
  await expect(stateChips(page).locator('.count').first()).toBeVisible();
  await page.getByRole('combobox', { name: 'Filter by pool' }).selectOption({ index: 1 });
  await expect(page).toHaveURL(/pool_id=/);
  await expect(stateChips(page).locator('.count')).toHaveCount(0);

  // A search narrows the rows just as much.
  await goto(page, '/runners?q=no-such-runner', 'Runners');
  await expect(stateChips(page)).toBeVisible();
  await expect(stateChips(page).locator('.count')).toHaveCount(0);
});

test('All drops its count while removed runners are in the rows, and the states keep theirs', async ({
  page,
}) => {
  // The fleet's total leaves removed runners out; its states do not change.
  await goto(page, '/runners?include_removed=1', 'Runners');
  await runnerRows(page);
  await expect(stateChips(page).locator('.count').first()).toBeVisible();
  await expect(
    stateChips(page).getByRole('button', { name: /^All/ }).locator('.count'),
  ).toHaveCount(0);
});

test('with the stats failed the card still draws, without an eyebrow or counts', async ({
  page,
}) => {
  // The stream carries a stats frame every half minute, which would put the
  // figures back mid-test, so it is taken away first (web/AGENTS.md).
  await withoutTheStream(page);
  await page.route('**/api/v1/stats*', (route) => route.fulfill({ status: 500, body: 'no' }));
  await goto(page, '/runners', 'Runners');
  await runnerRows(page);
  await expect(page.locator('.list-card header .eyebrow')).toHaveCount(0);
  await expect(stateChips(page)).toBeVisible();
  await expect(stateChips(page).locator('.count')).toHaveCount(0);
  expect(await page.locator('.list-card').innerText()).not.toMatch(/undefined|NaN/);
});

test('the lifecycle is behind Fleet context, under the list', async ({ page }) => {
  await goto(page, '/runners', 'Runners');
  await runnerRows(page);
  await expect(page.getByRole('list', { name: 'Runner lifecycle, in order' })).toHaveCount(0);
  const context = page.locator('details.fleet-context');
  const card = page.locator('.list-card');
  expect((await context.boundingBox())!.y).toBeGreaterThan((await card.boundingBox())!.y);
  await context.getByText('Fleet context', { exact: true }).click();
  await expect(page.getByRole('list', { name: 'Runner lifecycle, in order' })).toBeVisible();
  await expect(context.getByText('Explore fleet activity over the last 24 hours')).toBeVisible();
});

test('Age and CPU are a click away rather than on by default, and a choice to show Age survives a reload', async ({
  page,
}) => {
  test.skip(
    (page.viewportSize()?.width ?? 1000) < 1181,
    'a narrow window folds wide columns anyway',
  );
  await goto(page, '/runners', 'Runners');
  await runnerRows(page);
  // A header's name starts with its reposition button, so the column's own
  // word is matched as a word, not at the start; "page" in the select-all
  // label is why the match is case-sensitive.
  await expect(runners(page).getByRole('columnheader', { name: /\bAge\b|\bCPU\b/ })).toHaveCount(0);
  await expect(runners(page).getByRole('columnheader', { name: /\bMemory\b/ })).toHaveCount(1);
  // The list is in order of age all the same, with no heading to say so. The arrow
  // is the one the heading would draw: the youngest is first, so age goes up.
  await expect(page.locator('.list-card').getByText('Sorted by Age ↑')).toBeVisible();
  await page.getByRole('button', { name: 'Columns' }).click();
  await page
    .getByRole('group', { name: 'Column layout' })
    .getByRole('checkbox', { name: 'Age' })
    .check();
  await page.keyboard.press('Escape');
  await expect(runners(page).getByRole('columnheader', { name: /\bAge\b/ })).toBeVisible();
  await expect(page.getByText('Sorted by Age')).toHaveCount(0);
  await reload(page, 'Runners');
  await runnerRows(page);
  await expect(runners(page).getByRole('columnheader', { name: /\bAge\b/ })).toBeVisible();
});

test('every chip fits on a phone with no horizontal overflow', async ({ page }) => {
  test.skip((page.viewportSize()?.width ?? 1000) >= 500, 'a phone test');
  await goto(page, '/runners', 'Runners');
  await runnerRows(page);
  await expect(stateChips(page).getByRole('button')).toHaveCount(7);
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth - innerWidth),
  ).toBeLessThanOrEqual(0);
});

test('a hidden column stays hidden after a reload', async ({ page }) => {
  await goto(page, '/runners', 'Runners');
  await runnerRows(page);
  await expect(runners(page).getByRole('columnheader', { name: 'Host' })).toBeVisible();

  await page.getByRole('button', { name: 'Columns' }).click();
  await page
    .getByRole('group', { name: 'Column layout' })
    .getByRole('checkbox', { name: 'Host' })
    .uncheck();
  await expect(runners(page).getByRole('columnheader', { name: 'Host' })).toHaveCount(0);

  await reload(page, 'Runners');
  await runnerRows(page);
  await expect(runners(page).getByRole('columnheader', { name: 'Host' })).toHaveCount(0);
  // Only that column went: hiding one must not quietly hide others.
  await expect(runners(page).getByRole('columnheader', { name: 'Status' })).toBeVisible();
  await expect(runners(page).getByRole('columnheader', { name: 'Name' })).toBeVisible();
});

/*
 * The column chooser is a panel of checkboxes, not a menu, and closing it with
 * Escape from inside it must not strand the keyboard: the checkbox focus was on
 * is unmounted with the panel, and focus that falls to the document sends the
 * next Tab back to the top of the page. It returns to the button that opened it.
 */
test('escape closes the column chooser and returns focus to its button', async ({ page }) => {
  await goto(page, '/runners', 'Runners');
  await runnerRows(page);

  const columns = page.getByRole('button', { name: 'Columns' });
  // A panel of checkboxes, so it is announced as a dialog rather than as a
  // menu whose arrow keys do nothing.
  await expect(columns).toHaveAttribute('aria-haspopup', 'dialog');

  await columns.click();
  const checkbox = page
    .getByRole('group', { name: 'Column layout' })
    .getByRole('checkbox', { name: 'Host' });
  await checkbox.focus();
  await expect(checkbox).toBeFocused();

  await page.keyboard.press('Escape');
  await expect(page.getByRole('group', { name: 'Column layout' })).toHaveCount(0);
  await expect(columns).toBeFocused();
});

test('selecting rows reveals the bulk bar with the number selected', async ({ page }) => {
  await goto(page, '/runners', 'Runners');
  const rows = await runnerRows(page);
  const total = await rows.count();

  const bulk = page.getByRole('group', { name: /Actions for the selected/ });
  await expect(bulk).toHaveCount(0);

  await page.getByRole('checkbox', { name: /^Select all/ }).check();
  await expect(bulk).toBeVisible();
  await expect(bulk).toContainText(`${total} selected`);
  await expect(bulk.getByRole('button', { name: 'Drain' })).toBeVisible();
  await expect(bulk.getByRole('button', { name: 'Remove' })).toBeVisible();

  await bulk.getByRole('button', { name: 'Clear selection' }).click();
  await expect(bulk).toHaveCount(0);

  // One row, chosen from the keyboard, is counted the same way.
  await rows.first().focus();
  await page.keyboard.press(' ');
  await expect(bulk).toContainText('1 selected');
  await expect(page).toHaveURL(/\/runners$/);
});

test('clicking a row checkbox selects that row instead of opening the runner', async ({ page }) => {
  // This caught a bug that made mouse selection impossible: every cell holding
  // a control stopped the row's click from reaching the row -- the name cell
  // and the actions cell both did -- except the selection checkbox, so ticking
  // a row navigated to it and selected nothing. The keyboard path (Space on a
  // focused row) was unaffected, which is why the test above passed throughout.

  await goto(page, '/runners', 'Runners');
  const rows = await runnerRows(page);

  await rows.first().getByRole('checkbox').click();

  await expect(page, 'ticking a row must not navigate').toHaveURL(/\/runners$/);
  await expect(page.getByRole('group', { name: /Actions for the selected/ })).toContainText(
    '1 selected',
  );
});

test('draining a runner asks first, names it, and cancelling changes nothing', async ({ page }) => {
  await goto(page, '/runners', 'Runners');
  const rows = await runnerRows(page);
  const row = rows.filter({ hasText: FIXTURE.busyRunner }).first();
  const name = await nameOf(row);
  expect(name).toBe(FIXTURE.busyRunner);

  const trigger = page.getByRole('button', { name: `Actions for ${name}` });
  await trigger.click();
  await page.getByRole('menuitem', { name: 'Drain', exact: true }).click();

  const dialog = page.getByRole('dialog');
  await expect(dialog).toBeVisible();
  // Named, and counted: a destructive action must say what it is about.
  await expect(dialog.getByRole('heading', { name: 'Drain runner' })).toBeVisible();
  await expect(dialog).toContainText(name);
  // This expectation moved deliberately. The dialog used to say draining never
  // interrupts work in progress, which was not true: the stop task carries a
  // five-minute timeout and the runner is killed after it. The dialog now says
  // what it costs, and this asserts the honest sentence rather than the
  // comfortable one.
  await expect(dialog).toContainText(
    'The job it is running now has the drain grace (five minutes by default) to finish. If it takes longer, the runner is stopped and GitHub marks that job failed.',
  );

  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await expect(dialog).toBeHidden();

  // Nothing was asked of the controller, so the runner is exactly as it was.
  await expect(row).toContainText('Busy');
  await expect(page).toHaveURL(/\/runners$/);
  await reload(page, 'Runners');
  await expect(dataRows(runners(page)).filter({ hasText: FIXTURE.busyRunner })).toContainText(
    'Busy',
  );
});

test('opening a runner shows its detail page and its state timeline', async ({ page }) => {
  await goto(page, '/runners', 'Runners');
  const rows = await runnerRows(page);
  const row = rows.filter({ hasText: FIXTURE.busyRunner }).first();

  await row.getByRole('link', { name: FIXTURE.busyRunner }).click();

  await expect(pageHeading(page, FIXTURE.busyRunner)).toBeVisible();
  await expect(page).toHaveURL(/\/runners\/run_demo\d+$/);

  const timeline = page.getByRole('region', { name: 'Timeline' });
  await expect(timeline).toBeVisible();
  await expect(timeline.getByRole('listitem').first()).toBeVisible();
  // The states this runner passed through on the way to being busy.
  await expect(timeline).toContainText('Provisioning');
  await expect(timeline).toContainText('Registering');
  await expect(timeline).toContainText('Busy');
  // And the way back to the list is a breadcrumb, not the browser's button.
  await expect(page.getByRole('navigation', { name: 'Breadcrumb' })).toContainText('Runners');
  // The header says when it was made as words, not as "createdjust now": Svelte
  // trims whitespace at the end of a block, so the space after the prefix has to
  // be written rather than left to a line break.
  await expect(page.locator('time', { hasText: /^created \S/ })).toBeVisible();
  // The host it is on is one click away, and the click goes to that host rather
  // than to the list of every host: the question after "which host" is always
  // "is that host healthy", and the answer is on the host's own page.
  const host = page.getByRole('link', { name: FIXTURE.busyRunnerHost, exact: true }).first();
  await expect(host).toHaveAttribute('href', /^\/hosts\/host_demo\w+$/);
  await host.click();
  await expect(page).toHaveURL(/\/hosts\/host_demo\w+$/);
  await expect(pageHeading(page, FIXTURE.busyRunnerHost)).toBeVisible();
});

test('the keyboard alone moves through the rows and opens one', async ({ page }) => {
  await goto(page, '/runners', 'Runners');
  const rows = await runnerRows(page);

  await rows.first().focus();
  await expect(rows.first()).toBeFocused();

  await page.keyboard.press('ArrowDown');
  await expect(rows.nth(1)).toBeFocused();
  await page.keyboard.press('ArrowDown');
  await expect(rows.nth(2)).toBeFocused();
  await page.keyboard.press('ArrowUp');
  await expect(rows.nth(1)).toBeFocused();

  const expected = await nameOf(rows.nth(1));
  const href = await rows.nth(1).getByRole('link').first().getAttribute('href');
  expect(href, 'the focused runner has a detail link').toMatch(/^\/runners\/.+/);
  await page.keyboard.press('Enter');
  await expect(pageHeading(page, expected)).toBeVisible();
  await expect(page).toHaveURL(new URL(href!, page.url()).href);
});

// The list refreshes under somebody's hands, and a row that leaves moves every
// row after it up by one. Space then acted on the row below the outlined one,
// so an operator ticked, and could delete, a runner they had not chosen.
test('the keyboard acts on the outlined row after a row above it has gone', async ({ page }) => {
  await withoutTheStream(page);
  let gone = false;
  await page.route('**/api/v1/runners?*', async (route) => {
    const read = await readThrough(route);
    if (!read) return;
    if (gone) read.body.items = read.body.items.slice(1);
    await route.fulfill({ response: read.response, json: read.body });
  });
  await goto(page, '/runners', 'Runners');
  const rows = await runnerRows(page);
  const before = await rows.count();
  const name = await nameOf(rows.nth(2));
  await rows.nth(2).focus();

  gone = true;
  await page.keyboard.press('r');
  await expect(rows).toHaveCount(before - 1);
  await expect(rows.nth(1)).toBeFocused();
  expect(await nameOf(rows.nth(1))).toBe(name);
  await page.keyboard.press(' ');
  await expect(rows.nth(1).getByRole('checkbox')).toBeChecked();
  await expect(page.getByRole('group', { name: /Actions for the selected/ })).toContainText(
    '1 selected',
  );
});

test('Tab returns near the row that has gone, not to the top of the list', async ({ page }) => {
  await withoutTheStream(page);
  let gone = '';
  await page.route('**/api/v1/runners?*', async (route) => {
    const read = await readThrough(route);
    if (!read) return;
    read.body.items = read.body.items.filter((r: { name?: string }) => r.name !== gone);
    await route.fulfill({ response: read.response, json: read.body });
  });
  await goto(page, '/runners', 'Runners');
  const rows = await runnerRows(page);
  const before = await rows.count();
  const name = await nameOf(rows.nth(2));
  await rows.nth(2).focus();
  gone = name;
  await page.keyboard.press('r');
  await expect(rows).toHaveCount(before - 1);
  await expect(rows.nth(2)).toHaveAttribute('tabindex', '0');
  await expect(rows.nth(0)).toHaveAttribute('tabindex', '-1');
});

test('a sticky table heading scrolls under the top bar and not over it', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 420 });
  await goto(page, '/runners', 'Runners');
  await runnerRows(page);
  const bar = page.getByRole('banner');
  const box = await bar.boundingBox();
  expect(box, 'the top bar has a box').not.toBeNull();
  // Put a heading exactly where the bar is, then ask which of the two is on top.
  await runners(page)
    .locator('thead th')
    .last()
    .evaluate((th) => window.scrollBy(0, th.getBoundingClientRect().top));
  const covered = await runners(page)
    .locator('thead th')
    .evaluateAll(
      (cells, y) =>
        cells.filter((th) => {
          const at = th.getBoundingClientRect();
          const hit = document.elementFromPoint(at.left + at.width / 2, y);
          return hit !== null && th.contains(hit);
        }).length,
      box!.y + box!.height / 2,
    );
  expect(covered, 'headings drawn over the top bar').toBe(0);
});

// Removing drains first, so it gives a running job the same grace a drain does
// and stops it when that runs out. The dialog said nothing was interrupted.
test('removing a busy runner says its job can still be stopped', async ({ page }) => {
  await goto(page, '/runners', 'Runners');
  const rows = await runnerRows(page);
  const row = rows.filter({ hasText: FIXTURE.busyRunner }).first();
  const name = await nameOf(row);
  await page.getByRole('button', { name: `Actions for ${name}` }).click();
  await page.getByRole('menuitem', { name: 'Remove', exact: true }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog).toContainText(
    'The job it is running now has the drain grace (five minutes by default) to finish. If it takes longer, the runner is stopped and GitHub marks that job failed.',
  );
  await expect(dialog).not.toContainText('Nothing is interrupted');
  await dialog.getByRole('button', { name: 'Cancel' }).click();
});

// A confirmation dialog owns the keyboard while it is up. `g` then `o` used to
// be answered by the shell underneath it, so an operator half-way through
// confirming a drain could be moved to the Overview with the question still
// open behind them.
test('a shortcut typed into an open dialog stays in the dialog', async ({ page }) => {
  await goto(page, '/runners', 'Runners');
  const rows = await runnerRows(page);
  const row = rows.filter({ hasText: FIXTURE.busyRunner }).first();
  const name = await nameOf(row);

  await page.getByRole('button', { name: `Actions for ${name}` }).click();
  await page.getByRole('menuitem', { name: 'Drain', exact: true }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog).toBeVisible();

  // Typed at the dialog, not at a field: the chord is the shell's, and the
  // shell must decline it.
  await dialog.getByRole('heading', { name: 'Drain runner' }).click();
  await page.keyboard.press('g');
  await page.keyboard.press('o');
  await expect(dialog).toBeVisible();
  await expect(page).toHaveURL(/\/runners$/);

  // Escape closes it, and only then does the same chord go somewhere.
  await page.keyboard.press('Escape');
  await expect(dialog).toBeHidden();
  await page.keyboard.press('g');
  await page.keyboard.press('o');
  await expect(page).toHaveURL(/\/$/);
});

// Removing takes the runner out from under the detail page, so there is
// nothing left there to look at. It should return the operator to the grid
// they opened it from -- not a page loaded fresh, which has lost their place
// in the fleet.
test('removing a runner from its detail page returns to the grid it was opened from', async ({
  page,
}) => {
  await goto(page, '/runners', 'Runners');
  const rows = await runnerRows(page);
  const row = rows.filter({ hasText: FIXTURE.busyRunner }).first();
  const name = await nameOf(row);

  // A click, not a direct load, so the router has somewhere to send the
  // operator back to.
  await row.getByRole('link').first().click();
  await expect(pageHeading(page, name)).toBeVisible();

  // The removal itself is exercised elsewhere against the real controller;
  // this is about what the page does once it is told the request went
  // through, which does not depend on the runner actually being gone.
  await page.route(`**/api/v1/runners/${FIXTURE.busyRunnerId}*`, (route) =>
    route.request().method() === 'DELETE'
      ? route.fulfill({ status: 202, contentType: 'application/json', body: '{}' })
      : route.continue(),
  );

  await page.getByRole('button', { name: 'Remove', exact: true }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog).toBeVisible();
  await dialog.getByRole('button', { name: 'Remove runner' }).click();

  await expect(page).toHaveURL(/\/runners$/);
  await expect(pageHeading(page, 'Runners')).toBeVisible();
});

test('clipboard refusal is visible and does not blame HTTPS on a secure page', async ({ page }) => {
  await page.addInitScript(() => {
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText: () => Promise.reject(new DOMException('Denied', 'NotAllowedError')) },
    });
  });
  await goto(page, `/runners/${FIXTURE.busyRunnerId}`, FIXTURE.busyRunner);
  await page.getByRole('button', { name: 'Copy the runner ID', exact: true }).click();
  await expect(page.getByText('Could not copy to the clipboard', { exact: true })).toBeVisible();
  await expect(
    page.getByText(
      'Your browser did not allow clipboard access. Select the text and copy it manually.',
      { exact: true },
    ),
  ).toBeVisible();
});

/*
 * The heading is read first and believed. "Runner not found" over a panel that
 * says the controller failed sent an operator looking for a runner that was
 * never gone, so only a 404 gets to say it.
 */
test('a runner that could not be loaded is only called not found when the controller says so', async ({
  page,
}) => {
  await page.route(`**/api/v1/runners/${FIXTURE.busyRunnerId}`, (route) =>
    route.fulfill({
      status: 500,
      contentType: 'application/json',
      body: JSON.stringify({ error: { code: 'internal', message: 'The controller broke.' } }),
    }),
  );
  await page.goto(`/runners/${FIXTURE.busyRunnerId}`, { waitUntil: 'domcontentloaded' });
  await expect(page.getByText('That runner could not be loaded')).toBeVisible();
  await expect(pageHeading(page, 'Runner')).toBeVisible();

  await page.goto('/runners/run_never_existed', { waitUntil: 'domcontentloaded' });
  await expect(pageHeading(page, 'Runner not found')).toBeVisible();
});

/*
 * Every runner of a pool starts the same way. Cut at the end, nine rows read as
 * one runner nine times over.
 */
test("a runner's name that does not fit keeps the end that tells it apart", async ({ page }) => {
  await goto(page, '/runners', 'Runners');
  const rows = dataRows(grid(page, 'Runners'));
  await expect(rows.first()).toBeVisible();
  const names = await page.locator('.runner-name').all();
  expect(names.length).toBeGreaterThan(1);
  const seen = new Set<string>();
  for (const name of names) {
    // What is on show at the end of the row, which is where a runner is told apart.
    const end = await name.evaluate((el) => {
      const tail = el.querySelector('.tail');
      const room = el.getBoundingClientRect().right + 1;
      return tail && tail.getBoundingClientRect().right <= room ? tail.textContent : '';
    });
    expect(end, 'the end is shown whole').not.toBe('');
    // The end has its room to within a pixel, and an ellipsis there takes a letter of it.
    await expect(name).toHaveCSS('text-overflow', 'clip');
    seen.add(end ?? '');
  }
  expect(seen.size, 'and no two rows read the same').toBe(names.length);

  // Cut on screen only: a copy, a screen reader and the tooltip have all of it.
  const link = rows.first().getByRole('link').first();
  const whole = await link.innerText();
  expect(whole).toMatch(/^\S+$/);
  await expect(link).toHaveAccessibleName(whole);
  await link.hover();
  await expect(page.locator('.bubble:popover-open')).toHaveText(whole);
});

/*
 * A failed runner is tidied away after ten minutes. Its reason used to go with
 * it, and the row read as one that had finished its work.
 */
test('a runner removed after it failed still says so, and why', async ({ page }) => {
  await withoutTheStream(page);
  const why = 'GitHub would not register it: 403 Resource not accessible by integration';
  const { items } = (await (await page.request.get('/api/v1/runners?limit=100')).json()) as {
    items: { id: string; name: string }[];
  };
  const failed = items[0];
  const gone = { state: 'removed', fault_kind: 'registration', message: why };
  await page.route('**/api/v1/runners?*', async (route) => {
    const read = await readThrough(route);
    if (!read) return;
    read.body.items = read.body.items.map((r: { id: string }) =>
      r.id === failed?.id ? { ...r, ...gone } : r,
    );
    return route.fulfill({ response: read.response, json: read.body });
  });
  await page.route(`**/api/v1/runners/${failed?.id}`, async (route) => {
    const read = await readThrough(route);
    if (!read) return;
    return route.fulfill({ response: read.response, json: { ...read.body, ...gone } });
  });
  await goto(page, '/runners?include_removed=1', 'Runners');
  const row = dataRows(grid(page, 'Runners')).filter({
    has: page.locator(`a[href="/runners/${failed?.id}"]`),
  });
  await expect(row.getByText('Had failed')).toBeVisible();
  await goto(page, `/runners/${failed?.id}`, failed?.name ?? '');
  await expect(page.getByText(why).first()).toBeVisible();
});
