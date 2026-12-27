import { expect, test } from '@playwright/test';
import { goto } from './support/fixtures';

test('repair settings discovers repositories and saves a manual policy without a shared payer', async ({
  page,
}) => {
  await goto(page, '/repairs/setup', 'Repair settings');
  // The three behaviours are the front of the form; a manual policy and the
  // switches beside it are behind the fold, because they are the exceptions.
  const fold = page.getByText('When Eli acts, and what it may edit');
  // The phone's run follows the desktop's on one controller, whose repositories shut the form.
  const add = page.getByRole('heading', { name: 'Add repository repairs' });
  const configured = page.getByRole('heading', { name: 'Configured repositories' });
  await expect(page.locator('details[open]', { has: add }).or(configured)).toBeVisible();
  if (await configured.isVisible()) await add.click();
  await fold.click();
  await page.locator('#repair-mode').selectOption('manual');
  const repositories = page.getByRole('group', { name: 'Select repositories', exact: true });
  await repositories.getByRole('checkbox', { name: 'acme/site', exact: true }).check();
  await repositories.getByRole('checkbox', { name: 'acme/widgets', exact: true }).check();
  await expect(page.locator('#policy-provider')).toHaveCount(0);
  await page.getByRole('button', { name: 'Save in 2 repositories' }).click();
  await expect(page.getByText('acme/site: saved', { exact: true })).toBeVisible();
  await expect(page.getByText('acme/widgets: saved', { exact: true })).toBeVisible();
  const response = await page.request.get('/api/v1/assistant/repairs/settings');
  const settings = await response.json();
  for (const repo of ['acme/site', 'acme/widgets']) {
    const policy = settings.policies.find((p: { repo: string }) => p.repo === repo);
    expect(policy.provider_id).toBe('');
    expect(policy.automatic).toBe(false);
    expect(policy.ask_first).toBe(false);
  }
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});

// Setup is a page of its own, listed ahead of the page that opens one repair by its
// id, or "setup" would be looked up as a repair that does not exist.
test('the setup page holds the account card, the repository policies and the link form', async ({
  page,
}) => {
  await goto(page, '/repairs/setup', 'Repair settings');
  await expect(page.getByRole('heading', { name: 'Choose repositories' })).toBeVisible();
  await page.getByText('Personal repair requests (optional)', { exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Your GitHub account' })).toBeVisible();
  await expect(page.getByText('Link a GitHub account', { exact: true })).toBeVisible();
  await expect(page.getByText('This repair is not in your history')).toHaveCount(0);
  // The way back to the hub is the breadcrumb, and the hub's own list is not here.
  await expect(
    page.locator('.page-header').getByRole('link', { name: 'Eli repairs' }),
  ).toHaveAttribute('href', '/repairs');
  await expect(page.getByRole('region', { name: 'History' })).toHaveCount(0);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});

test('the setup page has an in-page navigation for its sections', async ({ page }) => {
  await goto(page, '/repairs/setup', 'Repair settings');
  const nav = page.getByRole('navigation', { name: 'On this page' });
  if (!(await nav.getByRole('link', { name: 'Personal requests', exact: true }).isVisible()))
    await nav.locator('details.more > summary').click();
  await expect(nav.getByRole('link', { name: 'Personal requests', exact: true })).toHaveAttribute(
    'href',
    '#access',
  );
  await expect(nav.getByRole('link', { name: 'Repositories', exact: true })).toHaveAttribute(
    'href',
    '#repositories',
  );
});

// Settings keeps what is about the model, and sends repairs to the pages that are about them.
test('Settings, Eli assistant links to the hub and to setup and no longer lists repairs', async ({
  page,
}) => {
  await goto(page, '/settings/assistant', 'Eli assistant');
  const card = page.getByRole('region', { name: 'PR repairs' });
  await expect(card.getByRole('link', { name: 'Open Eli repairs' })).toHaveAttribute(
    'href',
    '/repairs',
  );
  await expect(card.getByRole('link', { name: 'Repair settings' })).toHaveAttribute(
    'href',
    '/repairs/setup',
  );
  await expect(page.getByRole('region', { name: 'History' })).toHaveCount(0);
  await expect(page.getByText('Repairs in these repositories')).toHaveCount(0);
  await expect(page.getByText('Link a GitHub account', { exact: true })).toHaveCount(0);
});

// Arriving from a failure names a repository, and the forms start with it chosen, so
// the person fixes that one and does not have to find it again. Use a repository
// the earlier test has not configured: a configured one correctly opens in edit
// mode, which has no repository picker to check.
test('a repository named in the address is ready in the policy and link forms', async ({
  page,
}) => {
  await goto(page, '/repairs/setup?repo=acme%2Fapi', 'Repair settings');
  const repositories = page.getByRole('group', { name: 'Select repositories', exact: true });
  await expect(repositories.getByRole('checkbox', { name: 'acme/api', exact: true })).toBeChecked();
  await expect(
    repositories.getByRole('checkbox', { name: 'acme/widgets', exact: true }),
  ).not.toBeChecked();
  await expect(page.getByRole('button', { name: 'Save in 1 repository' })).toBeVisible();
});
