import { expect, test, type Page } from '@playwright/test';
import {
  goto,
  readThrough,
  reload,
  signedInAs,
  useClassic,
  layoutChoice,
} from './support/fixtures';

/** Whether the named layout is the one pressed, read where the choice lives: the grid's toolbar. */
async function expectLayout(page: Page, name: 'Cards' | 'Rows'): Promise<void> {
  const choice = layoutChoice(page, name);
  // Brought up the screen, as pressing Columns did when the choice was in
  // its panel (the press scrolled the button clear of the bottom bar): the
  // tests after this measure the first record from the grid's toolbar down,
  // not from the top of the page.
  await choice.evaluate((node) => node.scrollIntoView({ block: 'center' }));
  await expect(choice).toHaveAttribute('aria-pressed', 'true');
}

async function mission(page: Page, prefs?: Record<string, unknown>) {
  await page.setViewportSize({ width: 375, height: 900 });
  await page.addInitScript((prefs) => {
    if (sessionStorage.getItem('layout-seeded')) return;
    localStorage.setItem('zoomies.ui-style', 'mission-control');
    if (prefs) localStorage.setItem('zoomies.prefs', JSON.stringify(prefs));
    sessionStorage.setItem('layout-seeded', '1');
  }, prefs);
}

test('Mission Control shows current work before activity history and retains timing detail', async ({
  page,
}) => {
  await mission(page);
  await page.setViewportSize({ width: 1440, height: 900 });
  await goto(page, '/', 'Overview');
  const pools = page.getByRole('heading', { name: 'Pools', exact: true });
  const history = page.locator('#history > summary');
  expect(await pools.evaluate((node) => node.getBoundingClientRect().top)).toBeLessThan(1000);
  expect(await history.evaluate((node) => node.getBoundingClientRect().top)).toBeGreaterThan(
    await pools.evaluate((node) => node.getBoundingClientRect().top),
  );
  const timing = page.locator('details.performance');
  await expect(timing).not.toHaveAttribute('open');
  await timing.locator('summary').click();
  await expect(page.getByRole('link', { name: /^Runner startup p50:/ })).toBeVisible();
  await expect(page.getByRole('link', { name: /^Registration p50:/ })).toBeVisible();
  await page.setViewportSize({ width: 375, height: 900 });
  const active = page.getByRole('heading', { name: 'Active jobs', exact: true });
  const events = page.getByRole('heading', { name: 'Recent events', exact: true });
  expect(await active.evaluate((node) => node.getBoundingClientRect().top)).toBeLessThan(
    await events.evaluate((node) => node.getBoundingClientRect().top),
  );
});

test('a fresh Mission Control phone shows job identity and Inspect before supplementary analytics', async ({
  page,
}) => {
  await mission(page);
  await goto(page, '/jobs', 'Jobs');
  await expectLayout(page, 'Cards');
  const identity = page
    .locator('table[aria-label="Jobs"] tbody tr')
    .first()
    .locator('[data-label="Job"]');
  await expect(identity).toBeVisible();
  expect(await identity.evaluate((node) => node.getBoundingClientRect().bottom)).toBeLessThan(900);
  await expect(page.locator('details.fleet-context')).not.toHaveAttribute('open');
  await expect(page.locator('details.advanced')).not.toHaveAttribute('open');
  await identity.getByRole('button', { name: /^Inspect/ }).click();
  await expect(page.getByRole('dialog')).toBeVisible();
});

for (const [label, prefs, chosen] of [
  ['global Rows', { gridView: 'rows' }, 'Rows'],
  [
    'per-grid Rows over global Cards',
    { gridView: 'cards', grids: { jobs: { view: 'rows' } } },
    'Rows',
  ],
  [
    'per-grid Cards over global Rows',
    { gridView: 'rows', grids: { jobs: { view: 'cards' } } },
    'Cards',
  ],
] as const) {
  test(`Mission Control preserves ${label}`, async ({ page }) => {
    await mission(page, prefs);
    await goto(page, '/jobs', 'Jobs');
    await expectLayout(page, chosen as 'Cards' | 'Rows');
    await page.reload();
    await expectLayout(page, chosen as 'Cards' | 'Rows');
  });
}

test('opening and closing Filters preserves a query and its active chip', async ({ page }) => {
  await mission(page);
  await goto(page, '/jobs?repo=acme%2Fapi', 'Jobs');
  const disclosure = page.locator('details.advanced');
  await expect(disclosure).not.toHaveAttribute('open');
  await expect(disclosure.locator('summary')).toContainText('1');
  await expect(page.getByRole('group', { name: 'Filters in effect' })).toContainText('acme/api');
  await disclosure.locator('summary').click();
  await expect(disclosure).toHaveAttribute('open');
  await disclosure.locator('summary').click();
  await expect(disclosure).not.toHaveAttribute('open');
  await expect(page).toHaveURL(/repo=acme%2Fapi/);
  await expect(page.getByRole('group', { name: 'Filters in effect' })).toContainText('acme/api');
});

test('saving vocabulary does not turn a fresh style default into an explicit global table choice', async ({
  page,
}) => {
  await mission(page);
  await goto(page, '/settings/appearance', 'Appearance');
  await page
    .getByRole('group', { name: 'Zoomies vocabulary', exact: true })
    .getByRole('button', { name: /^Cute/ })
    .click();
  expect(
    await page.evaluate(() => JSON.parse(localStorage.getItem('zoomies.prefs') || '{}').gridView),
  ).toBeUndefined();
  await goto(page, '/jobs', 'Jobs');
  await expectLayout(page, 'Cards');
});

test('Classic shares the current-work-first overview, retains its Rows fallback and folds its filters on a phone', async ({
  page,
}) => {
  await useClassic(page);
  await page.setViewportSize({ width: 375, height: 900 });
  await goto(page, '/jobs', 'Jobs');
  await expectLayout(page, 'Rows');
  // The fold follows the viewport now, not the visual style.
  await expect(page.locator('details.advanced')).not.toHaveAttribute('open');
  await goto(page, '/', 'Overview');
  const history = page.locator('#history > summary');
  const pools = page.getByRole('heading', { name: 'Pools', exact: true });
  expect(await history.evaluate((node) => node.getBoundingClientRect().top)).toBeGreaterThan(
    await pools.evaluate((node) => node.getBoundingClientRect().top),
  );
});

test('saved column order and widths survive the Mission Control defaults and a style change', async ({
  page,
}) => {
  // Every column, as a move saves them: one left out is drawn where the page declares it.
  const moved = ['state', 'job_name', 'repo'];
  const rest =
    'workflow labels pool class runner controller_version queue_wait duration queued_at triage';
  await mission(page, {
    grids: {
      jobs: { view: 'rows', order: [...moved, ...rest.split(' ')], widths: { job_name: 240 } },
    },
  });
  await goto(page, '/jobs', 'Jobs');
  const order = () =>
    page
      .locator('table[aria-label="Jobs"] thead th[data-table-column]')
      .evaluateAll((nodes) =>
        nodes.slice(0, 3).map((node) => node.getAttribute('data-table-column')),
      );
  await expect.poll(order).toEqual(moved);
  await goto(page, '/settings/appearance', 'Appearance');
  await page.getByRole('radio', { name: /^Classic/ }).check();
  await goto(page, '/jobs', 'Jobs');
  await expect.poll(order).toEqual(moved);
  expect(
    await page.evaluate(
      () => JSON.parse(localStorage.getItem('zoomies.prefs') || '{}').grids.jobs.widths.job_name,
    ),
  ).toBe(240);
});

/** The fixture's fleet when its counters' hour holds no job. */
async function nothingRanThisHour(page: Page): Promise<void> {
  await page.route('**/api/v1/stats*', async (route) => {
    const read = await readThrough(route);
    if (!read) return;
    const { response, body: stats } = read;
    await route.fulfill({
      response,
      json: {
        ...stats,
        fleet: { ...stats.fleet, running_jobs: 0, completed: 0 },
        // The Overview's running figure is this fleet's busy runners, so a
        // fleet that has run nothing has none of those either.
        runners: { ...stats.runners, busy: 0 },
      },
    });
  });
}

/** The fixture's fleet as it was before its first job. */
async function nothingHasRun(page: Page): Promise<void> {
  await nothingRanThisHour(page);
  await page.route(/\/api\/v1\/jobs\?/, (route) =>
    route.fulfill({ json: { items: [], total: 0 } }),
  );
}

test('Mission Control keeps first-run guidance first when this fleet has not run a job', async ({
  page,
}) => {
  await mission(page);
  await page.route('**/api/v1/events*', (route) => route.abort());
  await nothingHasRun(page);
  await goto(page, '/', 'Overview');
  const setup = page.getByRole('heading', { name: 'Finish setting up', exact: true });
  await expect(setup).toBeVisible();
  // The band's figures are the page's hero, so the thing the checklist has to
  // come before is the work under it, not the answer above it.
  const pools = page.getByRole('heading', { name: 'Pools', exact: true }).first();
  expect(await setup.evaluate((node) => node.getBoundingClientRect().top)).toBeLessThan(
    await pools.evaluate((node) => node.getBoundingClientRect().top),
  );
});

// The counters cover an hour, so a new browser on a fleet that had been quiet for
// longer read that it had never run a job, and lost its problems, failures and history.
test('a fleet that has only been quiet is not told that its setup is unfinished', async ({
  page,
}) => {
  await page.route('**/api/v1/events*', (route) => route.abort());
  await nothingRanThisHour(page);
  await goto(page, '/', 'Overview');
  await expect(page.locator('#history')).toBeVisible();
  await expect(page.getByText('Setup is not finished.')).toHaveCount(0);
  await expect(page.getByRole('region', { name: 'Finish setting up' })).toHaveCount(0);
  // Nor is a job from last week announced as its first.
  await expect(page.getByRole('heading', { name: /first job/ })).toHaveCount(0);
  await expect
    .poll(() => page.evaluate(() => localStorage.getItem('zoomies.firstrun.dismissed')))
    .toBe('1');
});

// The address belongs to whoever runs the controller, so an administrator who does not
// was offered a button to a setting the server would not let them change.
test('an administrator who cannot set the address is offered the connection instead', async ({
  page,
}) => {
  await page.route('**/api/v1/events*', (route) => route.abort());
  await nothingHasRun(page);
  await signedInAs(page, 'admin');
  await page.route(/\/api\/v1\/installations(\?|$)/, (route) =>
    route.fulfill({ json: { items: [], total: 0 } }),
  );
  await goto(page, '/', 'Overview');
  const steps = page.getByRole('region', { name: 'Finish setting up' });
  await expect(steps.getByRole('link', { name: 'Connect GitHub' })).toHaveAttribute(
    'href',
    '/installations?connect=1',
  );
  await expect(steps).toContainText('Whoever runs this controller has to set it');
  await expect(steps.getByRole('link', { name: 'Set the external URL' })).toHaveCount(0);
});

// The X was for good: a browser that had pressed it was never told again that the
// fleet was not set up, nor how to finish.
test('the setup steps can be hidden, and brought back', async ({ page }) => {
  await page.route('**/api/v1/events*', (route) => route.abort());
  await nothingHasRun(page);
  await goto(page, '/', 'Overview');
  const steps = page.getByRole('region', { name: 'Finish setting up' });
  const hidden = page.getByRole('region', { name: 'Setup', exact: true });
  await steps.getByRole('button', { name: 'Hide this checklist' }).press('Enter');
  await expect(steps).toHaveCount(0);
  await expect(hidden).toContainText('Setup is not finished.');
  // The keyboard is not left on a button that has gone.
  const show = hidden.getByRole('button', { name: 'Show the steps' });
  await expect(show).toBeFocused();

  await reload(page, 'Overview');
  await expect(show).toBeVisible();
  await expect(steps).toHaveCount(0);
  await show.press('Enter');
  await expect(steps).toBeVisible();
  await expect(hidden).toHaveCount(0);
  await expect(steps.getByRole('button', { name: 'Hide this checklist' })).toBeFocused();
  await reload(page, 'Overview');
  await expect(steps).toBeVisible();
});

test.describe('touch phone', () => {
  test.use({ viewport: { width: 375, height: 900 }, hasTouch: true, isMobile: true });
  test('the first Inspect action is visible with a full-size touch target', async ({ page }) => {
    await mission(page);
    await goto(page, '/jobs', 'Jobs');
    const inspect = page
      .locator('table[aria-label="Jobs"] tbody tr')
      .first()
      .getByRole('button', { name: /^Inspect/ });
    await expect(inspect).toBeVisible();
    const box = await inspect.boundingBox();
    expect(box!.height).toBeGreaterThanOrEqual(44);
    expect(box!.width).toBeGreaterThanOrEqual(44);
    // A phone draws the slim band that carries the day by the hour (decision
    // 0015's addendum), so the first row begins under it, within the second
    // screen: one scroll away, not hidden under a long page.
    expect(box!.y + box!.height).toBeLessThan(1300);
  });
});
