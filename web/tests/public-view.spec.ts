/**
 * A public view, read by somebody who is not signed in. They may read the
 * fleet and its problems; none of it is theirs to answer for or to put away.
 */
import { expect, test, type Page } from '@playwright/test';
import { asVisitor, goto, pageHeading, withoutTheStream } from './support/fixtures';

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

test('a visitor who types a settings address is asked to sign in, not told of a role', async ({
  page,
}) => {
  await visit(page);
  for (const path of ['/settings', '/settings/users']) {
    await goto(page, path, 'Settings');
    await expect(page.getByText('Sign in to open the settings.')).toBeVisible();
    await expect(page.locator('main')).not.toContainText(/signed in (as|with)/);
    await expect(page.getByRole('navigation', { name: 'Settings' })).toHaveCount(0);
  }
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
