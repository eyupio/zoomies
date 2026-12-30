/**
 * Finding one job, and handing somebody else the way to it.
 *
 * A job used to be somewhere only by luck: a copied address showed the list and
 * not the job that was open over it, Back from the runner a job ran on returned
 * to the top of the list with the drawer shut, and the search knew none of the
 * three things a person actually has in their hand, which are a branch, a run
 * number and an ID.
 */
import { expect, test, type Page } from '@playwright/test';
import {
  dataRows,
  facetTrigger,
  goto,
  grid,
  isFocused,
  openFilters,
  pageHeading,
  withoutTheStream,
} from './support/fixtures';

const jobs = (page: Page) => grid(page, 'Jobs');
const drawer = (page: Page) => page.getByRole('dialog');

interface Row {
  id: string;
  job_name: string;
  repo: string;
  head_branch: string;
  run_number: number;
  github_job_id: number;
  runner_id?: string;
}

/** Finished jobs, newest first, in the order the page lists them. */
async function finished(page: Page): Promise<Row[]> {
  const response = await page.request.get(
    '/api/v1/jobs?state=completed&managed=true&limit=50&sort=queued_at&order=desc',
  );
  return ((await response.json()) as { items: Row[] }).items;
}

test('an open job is in the address, and the address opens it', async ({ page, context }) => {
  await goto(page, '/jobs?state=completed', 'Jobs');
  await dataRows(jobs(page)).nth(2).click();
  await expect(drawer(page)).toBeVisible();
  const name = await drawer(page).getByRole('heading', { level: 2 }).innerText();
  await expect(page).toHaveURL(/[?&]job=job_/);

  const second = await context.newPage();
  await second.goto(page.url());
  await expect(drawer(second)).toBeVisible();
  await expect(drawer(second).getByRole('heading', { level: 2 })).toHaveText(name);
  await second.close();

  // Closed, it leaves the address, so a reload does not bring it back.
  await page.keyboard.press('Escape');
  await expect(drawer(page)).toBeHidden();
  await expect(page).toHaveURL(/\/jobs\?state=completed$/);
});

test('Back from the runner a job ran on returns to that job and its row', async ({ page }) => {
  const rows = await finished(page);
  // Far enough down that a list drawn from its top would not show it.
  const at = rows.findIndex((job, index) => index >= 15 && Boolean(job.runner_id));
  expect(at, 'the fixture has a finished job with a runner well down the list').toBeGreaterThan(0);
  const target = rows[at]!;

  await goto(page, '/jobs?state=completed&limit=50', 'Jobs');
  const row = jobs(page).locator(`tr[data-row="${at}"]`);
  await row.scrollIntoViewIfNeeded();
  await row.focus();
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(new RegExp(`[?&]job=${target.id}`));
  await drawer(page).locator(`a[href="/runners/${target.runner_id}"]`).first().click();
  await expect(page).toHaveURL(/\/runners\//);

  await page.goBack();
  await expect(drawer(page)).toBeVisible();
  await expect(drawer(page)).toContainText(target.id);

  await page.keyboard.press('Escape');
  await expect(drawer(page)).toBeHidden();
  await expect(row).toBeInViewport();
  await expect.poll(() => isFocused(row), 'the keyboard is back on the row').toBe(true);
});

test('a job closed before its list has come still gets its row back', async ({ page }) => {
  const at = 16;
  const target = (await finished(page))[at]!;
  let answer = () => {};
  const held = new Promise<void>((done) => (answer = done));
  await page.route(/\/api\/v1\/jobs\?/, async (route) => {
    await held;
    await route.continue().catch(() => undefined);
  });
  await page.goto(`/jobs?state=completed&limit=50&job=${target.id}`);
  await expect(drawer(page)).toContainText(target.id);
  await page.keyboard.press('Escape');
  await expect(drawer(page)).toBeHidden();

  answer();
  const row = jobs(page).locator(`tr[data-row="${at}"]`);
  await expect(row).toBeInViewport();
  await expect.poll(() => isFocused(row), 'the keyboard is on the row').toBe(true);
});

test('an address for a job that is gone says so and leaves the list usable', async ({ page }) => {
  await goto(page, '/jobs?state=completed&job=job_nothing', 'Jobs');
  await expect(page.getByText('That job is not here')).toBeVisible();
  await expect(drawer(page)).toBeHidden();
  await expect(page).not.toHaveURL(/job=/);
  await expect(dataRows(jobs(page)).first()).toBeVisible();
});

test('a job is found by its branch, its run number and its ID', async ({ page }) => {
  const target = (await finished(page)).find((job) => job.head_branch !== 'main')!;
  await goto(page, '/jobs?state=completed', 'Jobs');
  const search = page.getByRole('searchbox', { name: 'Search jobs' });

  for (const typed of [target.head_branch, `#${target.run_number}`, target.id]) {
    await search.fill(typed);
    const wanted = await page.request.get(
      `/api/v1/jobs?state=completed&managed=true&q=${encodeURIComponent(typed)}`,
    );
    const { total } = (await wanted.json()) as { total: number };
    expect(total, `the fleet has a job for ${typed}`).toBeGreaterThan(0);
    await expect(dataRows(jobs(page))).toHaveCount(total);
  }
});

test('an ID searched for from the default view leads to a job that has finished', async ({
  page,
}) => {
  const target = (await finished(page))[0]!;
  await goto(page, '/jobs', 'Jobs');
  await page.getByRole('searchbox', { name: 'Search jobs' }).fill(target.id);
  // The page opens on what is running, and most jobs anybody looks for are not.
  await page.getByRole('button', { name: 'Search every status' }).click();
  await expect(dataRows(jobs(page))).toHaveCount(1);
});

test('a branch narrows the list, from the menu or from the job on it', async ({ page }) => {
  const target = (await finished(page)).find((job) => job.head_branch !== 'main')!;
  await goto(page, '/jobs?state=completed', 'Jobs');
  await openFilters(page);
  await facetTrigger(page, 'Branch').click();
  await page
    .getByRole('group', { name: 'Filter by branch' })
    .getByRole('checkbox', { name: target.head_branch, exact: true })
    .check();
  await page.keyboard.press('Escape');
  await expect(page.getByRole('group', { name: 'Filters in effect' })).toContainText(
    target.head_branch,
  );

  await dataRows(jobs(page)).first().click();
  await expect(drawer(page)).toContainText(target.head_branch);
  await drawer(page).getByRole('link', { name: target.head_branch, exact: true }).click();
  await expect(drawer(page)).toBeHidden();
  await expect(pageHeading(page, 'Jobs')).toBeVisible();
  const asked = new URL(page.url()).searchParams;
  expect(asked.get('branch')).toBe(target.head_branch);
  expect(asked.get('repo')).toBe(target.repo);
  await expect(dataRows(jobs(page)).first()).toBeVisible();
});

test('Workflows narrows to a branch and is found by a run number', async ({ page }) => {
  const target = (await finished(page)).find((job) => job.head_branch !== 'main')!;
  await goto(page, `/workflows?branch=${encodeURIComponent(target.head_branch)}`, 'Workflows');
  const runs = dataRows(grid(page, 'Workflow runs'));
  // The branch is a column nobody sees until they ask for it, so it is the runs
  // the API gives for it that say the list is the right one.
  const answer = await page.request.get(
    `/api/v1/workflow-runs?limit=50&managed=true&branch=${encodeURIComponent(target.head_branch)}`,
  );
  const { items } = (await answer.json()) as { items: { run_number: number }[] };
  expect(items.length).toBeGreaterThan(0);
  await expect(runs).toHaveCount(items.length);
  for (const run of items) {
    await expect(runs.filter({ hasText: `#${run.run_number}` }).first()).toBeVisible();
  }

  await goto(page, `/workflows?q=${target.run_number}`, 'Workflows');
  await expect(runs.first()).toContainText(String(target.run_number));
});

// The address changes when a job is opened and closed, and the list is not asked
// for again because of it: that announced a loading page to a screen reader and
// put the keyboard back at the top of the list.
test('opening and closing a job does not ask for the list again', async ({ page }) => {
  await withoutTheStream(page);
  await goto(page, '/jobs?state=completed', 'Jobs');
  await expect(dataRows(jobs(page)).first()).toBeVisible();
  let asked = 0;
  page.on('request', (r) => {
    if (new URL(r.url()).pathname === '/api/v1/jobs') asked += 1;
  });
  await dataRows(jobs(page)).nth(3).click();
  await expect(drawer(page)).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(drawer(page)).toBeHidden();
  // Longer than the grid waits before it asks.
  await page.waitForTimeout(400);
  expect(asked).toBe(0);
});

test('a linked job that has been closed does not move the page when its row turns up later', async ({
  page,
}) => {
  await withoutTheStream(page);
  // Below the fold of the finished list, and nowhere on the running one the
  // link opens over.
  const low = (await finished(page)).at(-1)!;
  await goto(page, `/jobs?job=${low.id}`, 'Jobs');
  await expect(drawer(page)).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(drawer(page)).toBeHidden();

  const rows = await finished(page);
  await page
    .getByRole('group', { name: 'Filter jobs by status' })
    .getByRole('button', { name: /^Finished/ })
    .click();
  const row = jobs(page).locator(`tr[data-row="${rows.length - 1}"]`);
  await expect(row).toContainText(low.job_name);
  await page.waitForTimeout(200);
  await expect(row).not.toBeInViewport();
});
