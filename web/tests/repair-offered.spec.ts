/**
 * Which failures are offered to Eli at all.
 *
 * Eli pushes one commit to an existing pull request's branch and never raises a
 * pull request, so a failed push, merge or scheduled run has nothing it could
 * repair. The Overview's failures panel and a job's own drawer used to offer
 * "Fix with Eli" on every failure and let the repair page explain, one click
 * later, that there was no pull request. The controller now records what
 * started each run (`run_event`), and the button is simply not there for one
 * that no pull request started.
 */
import { expect, test, type Page } from '@playwright/test';
import { failedJob, lintJob, readiness } from './support/repairs';
import { goto, readThrough, signedInAs } from './support/fixtures';

/** The real failures the fixture holds, with the trigger of each chosen by position. */
async function triggeredBy(page: Page, events: (index: number) => string | undefined) {
  await page.route('**/api/v1/assistant/repairs/readiness?*', (route) =>
    route.fulfill({ json: readiness() }),
  );
  await page.route('**/api/v1/jobs?*', async (route) => {
    const read = await readThrough<{ items: Record<string, unknown>[] }>(route);
    if (!read) return;
    const { response, body } = read;
    body.items.forEach((job, index) => {
      job.github_run_id = 9000 + index;
      job.fault_domain = 'workflow';
      delete job.runner_fault;
      delete job.fault_kind;
      job.repo = job.repo || 'acme/site';
      const event = events(index);
      if (event === undefined) delete job.run_event;
      else job.run_event = event;
    });
    return route.fulfill({ response, json: body });
  });
}

/** Open the panel with its rows on the screen: whether Eli could help is only asked for those. */
async function openFailures(page: Page): Promise<void> {
  await page.locator('#failures > summary > .title').click();
  await page.locator('#failures').getByRole('listitem').first().scrollIntoViewIfNeeded();
}

test('a failure of a push run is not offered to Eli, and a pull request failure is', async ({
  page,
}) => {
  await signedInAs(page, 'operator');
  await triggeredBy(page, (i) => (i % 2 === 0 ? 'push' : 'pull_request'));
  await goto(page, '/', 'Overview');
  await openFailures(page);

  const failures = page.getByRole('region', { name: 'Recent failures', exact: true });
  const rows = failures.getByRole('listitem');
  await expect(rows.nth(1)).toBeVisible();
  await expect(rows.nth(0).getByRole('link', { name: 'Review with Eli' })).toHaveCount(0);
  await expect(rows.nth(1).getByRole('link', { name: 'Review with Eli' })).toBeVisible();
});

test('a failure whose trigger is not known yet stays visible without a repair action', async ({
  page,
}) => {
  await signedInAs(page, 'operator');
  await triggeredBy(page, () => undefined);
  await goto(page, '/', 'Overview');
  await openFailures(page);

  const failures = page.getByRole('region', { name: 'Recent failures', exact: true });
  await expect(failures.getByRole('listitem').first()).toBeVisible();
  await expect(failures.getByRole('link', { name: 'Review with Eli' })).toHaveCount(0);
});

test("a push failure's own drawer does not offer Eli either, where a pull request failure's does", async ({
  page,
}) => {
  await signedInAs(page, 'operator');
  await triggeredBy(page, (i) => (i % 2 === 0 ? 'push' : 'pull_request'));
  await goto(page, '/', 'Overview');
  await openFailures(page);

  const rows = page
    .getByRole('region', { name: 'Recent failures', exact: true })
    .getByRole('listitem');
  await expect(rows.nth(1)).toBeVisible();
  const open = async (index: number) => {
    await rows
      .nth(index)
      .getByRole('button', { name: /^Inspect/ })
      .click();
    const drawer = page.getByRole('dialog');
    await expect(drawer).toBeVisible();
    return drawer;
  };

  const pr = await open(1);
  await expect(pr.getByRole('link', { name: 'Review with Eli' })).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(pr).toBeHidden();

  const push = await open(0);
  await expect(push.getByRole('link', { name: 'Review with Eli' })).toHaveCount(0);
});

test('a blocked PR stays visible without a review action', async ({ page }) => {
  await signedInAs(page, 'operator');
  await triggeredBy(page, () => 'pull_request');
  await page.route('**/api/v1/assistant/repairs/readiness?*', (route) =>
    route.fulfill({ json: readiness({ ready: false, pull_number: 0 }) }),
  );
  await goto(page, '/', 'Overview');
  const checked = page.waitForResponse((response) =>
    response.url().includes('/repairs/readiness?'),
  );
  await openFailures(page);
  await checked;
  await expect(
    page.locator('#failures').getByRole('link', { name: 'Review with Eli' }),
  ).toHaveCount(0);
});

test('two jobs in one run share a row and a review action', async ({ page }) => {
  await signedInAs(page, 'operator');
  await page.route('**/api/v1/jobs?*', async (route) => {
    if (!new URL(route.request().url()).searchParams.has('attention')) return route.continue();
    await route.fulfill({ json: { items: [failedJob(), lintJob()], total: 2 } });
  });
  await page.route('**/api/v1/assistant/repairs/readiness?*', (route) =>
    route.fulfill({ json: readiness() }),
  );
  await goto(page, '/', 'Overview');
  await openFailures(page);
  const panel = page.locator('#failures');
  await expect(panel.getByRole('listitem')).toHaveCount(1);
  await expect(panel.getByRole('listitem')).toContainText('2 failed jobs');
  await expect(panel.getByRole('link', { name: 'Review with Eli' })).toHaveCount(1);
  await panel.getByText('View details').click();
  await expect(panel.getByRole('button', { name: /^Inspect/ })).toHaveCount(2);
});
