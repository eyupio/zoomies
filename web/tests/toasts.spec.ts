/**
 * The notification queue, and the one promise it makes.
 *
 * "Successes dismiss themselves, errors and warnings do not" is the whole
 * contract: an operator who looked away should still find out that something was
 * refused, and one that can be undone waits for whoever is reaching for it.
 * The queue is capped, though, so the interesting case is a refusal followed by
 * a run of successes -- which is exactly what a bad afternoon looks like.
 */
import { expect, test, type APIRequestContext, type Page, type Route } from '@playwright/test';
import { dataRows, FIXTURE, goto, grid } from './support/fixtures';

// Five round trips through the grid, and the queue's own dismissal timers in
// between. Comfortable on a laptop and not on a shared CI runner, where the
// first version of this spent its whole budget on the body and timed out in
// its own cleanup -- leaving the fleet disabled for every spec that followed.
test.slow();

const errorToasts = (page: Page) => page.locator('.toast[data-tone="error"]');
const successToasts = (page: Page) => page.locator('.toast[data-tone="success"]');

/** Tick one pool and press one of the bulk buttons. */
async function bulkAction(page: Page, label: 'Enable' | 'Disable'): Promise<void> {
  const row = dataRows(grid(page, 'Pools')).filter({ hasText: FIXTURE.linuxPool });
  const checkbox = row.getByRole('checkbox', { name: `Select ${FIXTURE.linuxPool}` });
  await checkbox.check();
  await page
    .getByRole('group', { name: /Actions for the selected/ })
    .getByRole('button', { name: label })
    .click();
  await expect(checkbox).not.toBeChecked();
}

/**
 * Put the fleet back.
 *
 * In a hook rather than a `finally`, so that restoring it is not competing for
 * what is left of the test's own timeout: the suite shares one controller, and
 * a pool left disabled here is a pool that cannot place a runner in somebody
 * else's spec -- a failure a long way from its cause.
 */
async function enableEveryPool(request: APIRequestContext): Promise<void> {
  const pools = await request.get('/api/v1/pools');
  for (const pool of ((await pools.json()).items ?? []) as { id?: string }[]) {
    if (pool.id) await request.post(`/api/v1/pools/${pool.id}/enable`);
  }
}

test.afterEach(async ({ request }) => {
  await enableEveryPool(request);
});

test('a refusal is not pushed off the screen by the successes that follow it', async ({ page }) => {
  await goto(page, '/pools', 'Pools');
  await expect(dataRows(grid(page, 'Pools')).first()).toBeVisible();

  // One refusal, from the controller's point of view: the request is made and
  // comes back 500, which is the path an operator meets when a pool's host has
  // gone away underneath it.
  await page.route('**/api/v1/pools/*/disable', (route) =>
    route.fulfill({
      status: 500,
      contentType: 'application/json',
      body: JSON.stringify({ code: 'internal', message: 'The pool could not be reached.' }),
    }),
  );
  await bulkAction(page, 'Disable');
  await expect(errorToasts(page)).toHaveCount(1);
  await page.unroute('**/api/v1/pools/*/disable');

  // Four things that went fine. The queue shows four at a time, so under the
  // old rule -- evict the oldest, whatever it is -- the fourth success pushed
  // the refusal off the screen before anybody had read it.
  for (const label of ['Disable', 'Enable', 'Disable', 'Enable'] as const) {
    await bulkAction(page, label);
  }
  await expect(successToasts(page).first()).toBeVisible();
  await expect(errorToasts(page)).toHaveCount(1);
  await expect(errorToasts(page)).toContainText('could not be disabled');

  // And it goes when it is dismissed, not before.
  await errorToasts(page).getByRole('button', { name: 'Dismiss' }).click();
  await expect(errorToasts(page)).toHaveCount(0);
});

/** Put the one problem this fleet has away, which raises a toast with an Undo and writes nothing. */
async function raiseUndo(page: Page) {
  await page.route('**/api/v1/events*', (route) => route.abort('connectionfailed'));
  await page.route(/\/api\/v1\/problems$/, (route) =>
    route.fulfill({
      json: {
        ok: false,
        items: [{ code: 'x.odd', severity: 'error', title: 'it is odd', audience: 'fleet' }],
      },
    }),
  );
  await page.clock.install();
  await goto(page, '/runners', 'Runners');
  await page.getByRole('button', { name: /^Problems\./ }).click();
  await page
    .getByRole('dialog', { name: 'Problems' })
    .getByRole('button', { name: 'Dismiss all' })
    .click();
  await page.getByRole('menuitem', { name: 'Dismiss all until resolved' }).click();
  const toast = successToasts(page);
  await expect(toast).toBeVisible();
  return { toast, undo: toast.getByRole('button', { name: 'Undo' }) };
}

// Five seconds was gone before a hand reached the corner of the screen, and it went
// with the pointer already on the button.
test('a toast with an Undo waits for the pointer or the focus that is on it', async ({ page }) => {
  const { toast, undo } = await raiseUndo(page);
  await page.clock.fastForward(8_000);
  await expect(toast).toBeVisible();

  await toast.getByText('Dismissed 1 problem').hover();
  await page.clock.fastForward(11_000);
  await expect(toast).toBeVisible();

  // Off it with the pointer and on it with the keyboard is still on it.
  await undo.focus();
  await page.mouse.move(5, 5);
  await page.clock.fastForward(11_000);
  await expect(toast).toBeVisible();

  await undo.blur();
  await page.clock.fastForward(8_000);
  await expect(toast).toBeVisible();
  await page.clock.fastForward(3_000);
  await expect(toast).toHaveCount(0);
});

test('a used Undo takes its toast with it, so it cannot be pressed twice', async ({ page }) => {
  const { toast, undo } = await raiseUndo(page);
  await undo.click();
  // Sooner than any toast leaves by itself.
  await expect(toast).toHaveCount(0, { timeout: 2_000 });
  await expect(page.getByRole('button', { name: /^Problems\. 1 error needs/ })).toBeVisible();
});

// The button pressed goes with its toast, and the keyboard was left on the page's body.
test('a toast closed by keyboard gives the focus back to where it came from', async ({ page }) => {
  const { toast, undo } = await raiseUndo(page);
  const bell = page.getByRole('button', { name: /^Problems\./ });
  await bell.focus();
  await undo.focus();
  await page.keyboard.press('Enter');
  await expect(toast).toHaveCount(0);
  await expect(bell).toBeFocused();

  // Where that place has gone, the page's heading, as when a drawer closes.
  await page.reload();
  const again = await raiseUndo(page);
  await page.getByRole('searchbox').first().focus();
  await again.toast.getByRole('button', { name: 'Dismiss' }).focus();
  await page
    .getByRole('searchbox')
    .first()
    .evaluate((el) => el.remove());
  await page.keyboard.press('Enter');
  await expect(again.toast).toHaveCount(0);
  await expect(page.locator('#page-heading')).toBeFocused();
});

// A finger never leaves, so a toast it had touched stayed until the next tap elsewhere.
test('a tap does not hold a toast', async ({ page, isMobile }) => {
  test.skip(!isMobile, 'a desktop here has no touch screen');
  const { toast } = await raiseUndo(page);
  await toast.getByText('Dismissed 1 problem').tap();
  await page.clock.fastForward(11_000);
  await expect(toast).toHaveCount(0);
});

/**
 * The server writes its refusals for a log line: lowercase, no full stop. Under
 * a sentence-case title they read as raw output, so the toast and the error
 * panel capitalise and stop them -- and change nothing else, because a 403's
 * words are the ones that name the role required.
 */
const REFUSAL = 'your account is not allowed to do that';
const forbidden = (route: Route) =>
  route.fulfill({
    status: 403,
    contentType: 'application/json',
    body: JSON.stringify({ error: { code: 'forbidden', message: REFUSAL } }),
  });

test('a refused action explains itself in a sentence, in the server words', async ({ page }) => {
  const pools = (await page.request.get('/api/v1/pools').then((r) => r.json())) as {
    items: { id: string; name: string }[];
  };
  const pool = pools.items.find((p) => p.name === FIXTURE.linuxPool);
  expect(pool).toBeDefined();
  await page.route(`**/api/v1/pools/${pool!.id}/prewarm`, forbidden);
  await goto(page, `/pools/${pool!.id}`, FIXTURE.linuxPool);
  await page.getByRole('button', { name: 'Prewarm image' }).click();
  await expect(errorToasts(page)).toHaveCount(1);
  await expect(errorToasts(page)).toContainText('Your account is not allowed to do that.');
  await expect(errorToasts(page)).not.toContainText(REFUSAL);
});

test('a report that failed to load shows the refusal as a sentence', async ({ page }) => {
  await page.route('**/api/v1/usage?**', forbidden);
  await page.goto('/usage', { waitUntil: 'domcontentloaded' });
  await expect(page.getByRole('alert').filter({ hasText: 'not allowed' }).first()).toContainText(
    'Your account is not allowed to do that.',
  );
});
