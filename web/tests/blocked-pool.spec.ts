/*
 * A pool that has work and cannot run it, everywhere it is listed.
 *
 * The problems drawer always knew. The pool's own row said a green "Enabled",
 * its page put the error under "No runners right now. That is normal", and the
 * queue called every one of its jobs "Waiting", the same word as for a job about
 * to start.
 */
import { expect, test, type Page } from '@playwright/test';
import { dataRows, goto, grid, readThrough, withoutTheStream } from './support/fixtures';

const REASON = 'No host matches the selector zone=eu.';

/** Say that the pool some queued job waits for has no host, and return that pool. */
async function blockAPool(page: Page): Promise<{ id: string; name: string }> {
  await withoutTheStream(page);
  const { items } = (await (await page.request.get('/api/v1/provisioning?limit=100')).json()) as {
    items: { pool_id?: string; pool_name?: string }[];
  };
  const job = items.find((row) => row.pool_id);
  expect(job, 'the fixture has a queued job a pool claims').toBeTruthy();
  const pool = { id: job?.pool_id ?? '', name: job?.pool_name ?? '' };
  await page.route('**/api/v1/problems', async (route) => {
    const read = await readThrough(route);
    if (!read) return;
    const planted = {
      code: 'pool.no_capacity',
      severity: 'error',
      audience: 'fleet',
      title: `Pool ${pool.name} has jobs waiting and nowhere to run them`,
      detail: REASON,
      fix: 'Clear the host selector, or label a host.',
      target_kind: 'pool',
      target_id: pool.id,
    };
    // The fleet's other pool can really be blocked by now, which would leave no job merely waiting.
    const others = (read.body.items as { target_kind?: string }[]).filter(
      (item) => item.target_kind !== 'pool',
    );
    return route.fulfill({
      response: read.response,
      json: { ...read.body, items: [planted, ...others] },
    });
  });
  // Nor a runner to spare: a pool with one idle or starting is not stopped.
  await page.route(/\/api\/v1\/runners(?:\?.*)?$/, async (route) => {
    const read = await readThrough(route);
    if (!read) return;
    const items = (read.body.items as { pool_id: string; state: string }[]).filter(
      (row) =>
        row.pool_id !== pool.id || !['provisioning', 'registering', 'idle'].includes(row.state),
    );
    return route.fulfill({ response: read.response, json: { ...read.body, items } });
  });
  return pool;
}

test('a pool that cannot run its work is Blocked in the list, not Enabled', async ({ page }) => {
  const pool = await blockAPool(page);
  await goto(page, '/pools', 'Pools');
  const row = dataRows(grid(page, 'Pools')).filter({
    has: page.locator(`a[href="/pools/${pool.id}"]`),
  });
  const status = row.getByText('Blocked', { exact: true });
  await expect(status).toBeVisible();
  await expect(row.getByText('Enabled', { exact: true })).toHaveCount(0);
  await status.hover();
  await expect(page.locator('.bubble:popover-open')).toContainText(REASON);
});

test('a blocked pool opens on what is stopping it', async ({ page }) => {
  const pool = await blockAPool(page);
  await goto(page, `/pools/${pool.id}`, pool.name);
  const panel = page.getByRole('region', { name: 'What is stopping this pool' });
  await expect(panel).toContainText(REASON);
  await expect(panel).toBeInViewport();
});

test('the queue tells a job that cannot start from one that is about to', async ({ page }) => {
  await blockAPool(page);
  await goto(page, '/queue', 'Queue');
  const rows = dataRows(page.getByRole('grid').first());
  const blocked = rows.filter({ hasText: 'Pool blocked' }).first();
  await expect(blocked).toContainText('No host can run it');
  // The seeded job that asks for labels no pool answers.
  await expect(rows.filter({ hasText: 'Unclaimed' }).first()).toContainText('No matching pool');
  await expect(rows.filter({ hasText: 'Waiting' }).first()).toBeVisible();
});
