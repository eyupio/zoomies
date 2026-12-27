/**
 * A public view, read by somebody who is not signed in. They may read the
 * fleet and its problems; none of it is theirs to answer for or to put away.
 */
import { expect, test, type Page } from '@playwright/test';
import { asVisitor, goto, pageHeading, readThrough, withoutTheStream } from './support/fixtures';

const PROBLEM = {
  code: 'controller.odd',
  severity: 'error',
  title: 'the controller is odd',
  fix: 'restart it',
  audience: 'fleet',
};

async function visit(page: Page): Promise<void> {
  await withoutTheStream(page);
  await asVisitor(page);
  await page.route(/\/api\/v1\/problems$/, (route) =>
    route.fulfill({ json: { ok: false, items: [PROBLEM] } }),
  );
}

test('a visitor reads the problems, and is neither asked for anything nor offered to hide them', async ({
  page,
}) => {
  await visit(page);
  await goto(page, '/', 'Overview');
  const bell = page.getByRole('button', { name: 'Problems. 1 error is open.' });
  await expect(bell).toBeVisible();
  await expect(page.locator('main')).not.toContainText(/needs? you\b|your attention/i);
  const putAway = page.getByRole('button', { name: /^(Dismiss|Snooze)( or snooze:| all)/ });
  await expect(putAway).toHaveCount(0);

  await bell.click();
  const drawer = page.getByRole('dialog', { name: 'Problems' });
  await expect(drawer).toContainText(PROBLEM.title);
  await expect(drawer).toContainText(PROBLEM.fix);
  await expect(drawer).not.toContainText(/dismiss/i);
  await expect(putAway).toHaveCount(0);
});

// Put away in this browser by somebody who has since signed out. Nothing else in the
// drawer has a button for the keyboard to go to once it is back.
test('a visitor can bring back what this browser put away, and keeps their place', async ({
  page,
}) => {
  await page.route(/\/api\/v1\/problems$/, (route) =>
    route.fulfill({ json: { ok: false, items: [PROBLEM] } }),
  );
  await withoutTheStream(page);
  await goto(page, '/', 'Overview');
  const bell = page.getByRole('button', { name: /^Problems\./ });
  const drawer = page.getByRole('dialog', { name: 'Problems' });
  await bell.click();
  await drawer.getByRole('button', { name: `Dismiss or snooze: ${PROBLEM.title}` }).click();
  await page.getByRole('menuitem', { name: 'Dismiss until resolved' }).click();

  await asVisitor(page);
  await goto(page, '/pools', 'Pools');
  await bell.press('Enter');
  await drawer.getByRole('button', { name: 'Show 1 dismissed problem' }).press('Enter');
  await drawer.getByRole('button', { name: `Restore: ${PROBLEM.title}` }).press('Enter');
  await expect(drawer).toContainText(PROBLEM.fix);
  await expect(drawer).toBeFocused();
});

// Each of these pages is about the people who run the fleet, and the server refuses a
// visitor what is on it.
test('a visitor who types the address of a page for the people who run it is asked to sign in', async ({
  page,
}) => {
  await visit(page);
  for (const [path, title] of [
    ['/settings', 'Settings'],
    ['/settings/users', 'Settings'],
    ['/settings/github/setup?code=x', 'Connecting GitHub'],
    ['/repairs', 'Eli repairs'],
    ['/comparisons', 'Comparisons'],
  ] as const) {
    await goto(page, path, title);
    await expect(page.getByText('Sign in to open this page.')).toBeVisible();
    await expect(page.locator('main')).not.toContainText(/signed in (as|with)|needs you/i);
    await expect(page.getByRole('navigation', { name: 'Settings' })).toHaveCount(0);
  }
});

test('nothing on the fleet pages is called theirs, or said to wait on them', async ({ page }) => {
  await visit(page);
  await page.route(/\/api\/v1\/(jobs|workflow-runs|workflows)(\/runs)?\?/, (route) =>
    route.fulfill({ json: { items: [], total: 0 } }),
  );
  for (const [path, title, says] of [
    ['/', 'Overview', 'No failure is waiting to be looked at'],
    ['/jobs?attention=true', 'Jobs', 'No failure is waiting to be looked at'],
    ['/workflows?attention=true', 'Workflows', 'No run is waiting to be looked at'],
    ['/pools', 'Pools', 'what labels its runners answer to'],
    ['/usage', 'Usage', 'does not know what the machines cost'],
    ['/kennel', 'Kennel Club', 'the repositories this fleet has run jobs for'],
  ] as const) {
    await goto(page, path, title);
    await expect(page.locator('main')).toContainText(says);
    // The sidebar's own words too, which are there to be heard.
    await expect(page.locator('body')).not.toContainText(/\byours?\b|waiting on you/i);
  }
});

test('a visitor to a fleet with no job yet is not walked through setting it up', async ({
  page,
}) => {
  await visit(page);
  await page.route(/\/api\/v1\/stats(\?|$)/, async (route) => {
    const read = await readThrough(route);
    if (!read) return;
    Object.assign(read.body.fleet as object, { running_jobs: 0, completed: 0 });
    await route.fulfill({ response: read.response, json: read.body });
  });
  await page.route(/\/api\/v1\/jobs\?/, (route) =>
    route.fulfill({ json: { items: [], total: 0 } }),
  );
  await goto(page, '/', 'Overview');
  await expect(page.locator('main')).toContainText('1 problem is open.');
  await expect(page.locator('main')).not.toContainText(/steps|signed in as|your/i);
});

test('signing in from a page of a public view comes back to that page', async ({ page }) => {
  await visit(page);
  await page.route('**/api/v1/auth/login', (route) =>
    route.fulfill({ json: { kind: 'token', id: 'tok_x', name: 'a token', role: 'admin' } }),
  );
  await goto(page, '/runners?q=demo', 'Runners');
  const signIn = page.getByRole('note').getByRole('button', { name: 'Sign in' });

  await signIn.click();
  await page.getByRole('button', { name: 'Continue without signing in' }).click();
  await expect(page).toHaveURL(/\/runners\?q=demo$/);

  await signIn.click();
  await page.fill('input[name="username"]', 'ada');
  await page.fill('input[name="password"]', 'correct horse battery');
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await expect(pageHeading(page, 'Runners')).toBeVisible();
  await expect(page).toHaveURL(/\/runners\?q=demo$/);
});
