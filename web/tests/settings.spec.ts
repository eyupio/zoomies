/**
 * Settings: the accounts and the API tokens, and the section they live in.
 *
 * These are the two places in the product where a mistake is expensive and
 * irreversible, so the protections are the point: deleting an account demands
 * its name typed out, a minted token is shown once and says so, and a revoked
 * token stops working immediately. None of it had a test.
 *
 * The seeded fixture has neither users nor tokens -- the demo seed refuses to
 * run at all on an instance that already has an account -- so each test makes
 * what it needs and takes it away again.
 */
import { randomBytes } from 'node:crypto';
import { expect, test, type Page } from '@playwright/test';
import {
  dialog,
  goto,
  openAccountMenu,
  openEventsFeed,
  pageHeading,
  readThrough,
  reload,
  useSystemTheme,
} from './support/fixtures';

/**
 * A name nothing else in the suite will collide with. Random bytes rather than
 * Math.random(): these names become account usernames, and a scanner cannot
 * tell a test fixture from a credential.
 */
function unique(prefix: string): string {
  return `${prefix}-${randomBytes(4).toString('hex')}`;
}

/**
 * The page's own create button.
 *
 * An empty page carries two of them -- one in its header, one inside the
 * empty state, which is the guidelines' rule that an empty state names the
 * next step with the action inline. The first in document order is the
 * header's, and it is there whether the page is empty or not.
 */
const create = (page: Page, label: string) => page.getByRole('button', { name: label }).first();

/**
 * The section's own navigation: a rail beside the page on a desktop, a strip
 * above it on a tablet, and on a phone the list `/settings` itself shows.
 * Either way, every page is a link in a landmark named for the section.
 */
const settingsNav = (page: Page) => page.getByRole('navigation', { name: 'Settings' });

test('an account can be created, given a different role, and deleted by name', async ({ page }) => {
  const username = unique('spec-user');
  await goto(page, '/settings/users', 'Users');

  await create(page, 'Add an account').click();
  const form = dialog(page, 'Add an account');
  await form.getByRole('textbox', { name: 'Username' }).fill(username);
  await form.getByRole('textbox', { name: 'Display name' }).fill('A Spec Account');
  await form.getByRole('radio', { name: /Viewer/ }).check();
  await form.getByRole('textbox', { name: 'Password' }).fill('a-long-enough-password');
  await form.getByRole('button', { name: 'Add account' }).click();
  await expect(form).toBeHidden();

  const row = page.getByRole('row', { name: new RegExp(username) });
  await expect(row).toBeVisible();
  await expect(row).toContainText('Viewer');

  // Edited in place, and the table shows the label rather than the raw id.
  await row.getByRole('button', { name: new RegExp(`Actions for ${username}`) }).click();
  await page.getByRole('menuitem', { name: 'Edit role and details' }).click();
  const edit = dialog(page, new RegExp(`Edit ${username}`));
  await edit.getByRole('radio', { name: /Operator/ }).check();
  await edit.getByRole('button', { name: 'Save changes' }).click();
  await expect(edit).toBeHidden();
  await expect(row).toContainText('Operator');

  // Deleting demands the name typed out: this is the irreversible one.
  await row.getByRole('button', { name: new RegExp(`Actions for ${username}`) }).click();
  await page.getByRole('menuitem', { name: 'Delete this account' }).click();
  const confirm = dialog(page, 'Delete account');
  const go = confirm.getByRole('button', { name: 'Delete account' });
  await expect(go, 'the button is dead until the name is typed').toBeDisabled();
  await confirm.getByRole('textbox', { name: `Type ${username} to confirm` }).fill('not-the-name');
  await expect(go).toBeDisabled();
  await confirm.getByRole('textbox', { name: `Type ${username} to confirm` }).fill(username);
  await expect(go).toBeEnabled();
  await go.click();

  await expect(confirm).toBeHidden();
  await expect(row).toHaveCount(0);
});

test('the account count treats a platform account as one that can administer', async ({ page }) => {
  // Platform outranks administrator, and the server's last-administrator rule
  // counts it. A count of `admin` only said "0 enabled administrators" beside
  // the one account that could do everything. Mocked because deleting the last
  // platform account is refused, by design, and a fixture cannot leave one
  // behind for the tests that follow.
  await page.route('**/api/v1/users*', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        items: [
          {
            id: 'usr_platform_spec',
            username: 'platform-owner',
            role: 'platform',
            disabled: false,
            created_at: new Date().toISOString(),
          },
        ],
        total: 1,
      }),
    }),
  );
  await goto(page, '/settings/users', 'Users');
  await expect(page.locator('.admins')).toContainText(
    'One enabled account can administer this instance.',
  );
});

test('an administrator is not offered changes to an account that outranks them', async ({
  page,
}) => {
  // The platform role sits above administrator for the instances one team
  // runs for another: on a hosted one it is the hosting team's automation,
  // and the API answers 403 to an administrator who touches it. The menu has
  // to say so up front rather than offer a click that can only fail.
  //
  // The shared fixture runs with authentication switched off, which the UI
  // reads as holding the platform role itself, so the meta and session
  // answers are what a customer administrator's browser would hear. And the
  // platform account cannot be created -- an administrator minting one is the
  // very thing the role refuses -- so the row is added to the list response.
  await page.route(/\/api\/v1\/meta(\?.*)?$/, async (route) => {
    const read = await readThrough<Record<string, unknown>>(route);
    if (!read) return;
    const { response, body: meta } = read;
    await route.fulfill({
      response,
      json: { ...meta, auth_disabled: false, bootstrap_required: false },
    });
  });
  await page.route(/\/api\/v1\/auth\/session(\?.*)?$/, async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        kind: 'user',
        id: 'usr_admin',
        name: 'spec-admin',
        role: 'admin',
        scopes: [],
        must_change_password: false,
      }),
    });
  });
  let deletes = 0;
  await page.route(/\/api\/v1\/users(\?.*)?$/, async (route) => {
    if (route.request().method() !== 'GET') return route.continue();
    const read = await readThrough<{ items: Record<string, unknown>[] }>(route);
    if (!read) return;
    const { response, body: list } = read;
    list.items.push({
      id: 'usr_platform',
      username: 'platform',
      role: 'platform',
      disabled: false,
      must_change_password: false,
      created_at: new Date().toISOString(),
    });
    await route.fulfill({ response, json: list });
  });
  await page.route(/\/api\/v1\/users\/usr_platform$/, async (route) => {
    if (route.request().method() === 'DELETE') deletes += 1;
    await route.continue();
  });
  await goto(page, '/settings/users', 'Users');

  // The row is found by its actions button: on a phone the rows are cards and
  // the accessible name leads with the column label, not the username.
  const row = page
    .getByRole('row')
    .filter({ has: page.getByRole('button', { name: 'Actions for platform' }) });
  await row.getByRole('button', { name: 'Actions for platform' }).click();
  for (const action of [
    'Edit role and details',
    'Reset password',
    'Reset two-step verification',
    'Disable this account',
    'Delete this account',
  ]) {
    await expect(page.getByRole('menuitem', { name: action })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
  }

  // Refused rather than hidden: the reason is the point, and it is a permission.
  const del = page.getByRole('menuitem', { name: 'Delete this account' });
  await del.hover();
  await expect(page.locator('.bubble:popover-open')).toContainText(
    /only a platform account can change this one/i,
  );

  // A click is nothing at all: no confirm opens, and the API is never asked.
  // Playwright itself refuses to click an aria-disabled control, so the click
  // is forced -- the point is that the menu swallows even that.
  await del.click({ force: true });
  await expect(dialog(page, 'Delete account')).toHaveCount(0);
  expect(deletes).toBe(0);
});

test('a duplicate username is refused inside the dialog, not as an administrator warning', async ({
  page,
}) => {
  // The refusal used to surface on the page behind the modal, in words about
  // administrators, after the operator had closed the dialog that raised it.
  const username = unique('spec-dupe');
  await goto(page, '/settings/users', 'Users');

  const add = async () => {
    await create(page, 'Add an account').click();
    const form = dialog(page, 'Add an account');
    await form.getByRole('textbox', { name: 'Username' }).fill(username);
    await form.getByRole('textbox', { name: 'Password' }).fill('a-long-enough-password');
    await form.getByRole('button', { name: 'Add account' }).click();
    return form;
  };

  const first = await add();
  await expect(first).toBeHidden();

  const second = await add();
  await expect(second).toBeVisible();
  await expect(second.getByRole('alert')).toContainText(/already exists/);
  await expect(page.getByText('Zoomies keeps at least one enabled administrator')).toHaveCount(0);

  await second.getByRole('button', { name: 'Cancel' }).click();
  const row = page.getByRole('row', { name: new RegExp(username) });
  await row.getByRole('button', { name: new RegExp(`Actions for ${username}`) }).click();
  await page.getByRole('menuitem', { name: 'Delete this account' }).click();
  const confirm = dialog(page, 'Delete account');
  await confirm.getByRole('textbox', { name: `Type ${username} to confirm` }).fill(username);
  await confirm.getByRole('button', { name: 'Delete account' }).click();
  await expect(row).toHaveCount(0);
});

test('a refused account edit says why inside the open dialog and keeps what was typed', async ({
  page,
}) => {
  const username = unique('spec-edit');
  await goto(page, '/settings/users', 'Users');
  await create(page, 'Add an account').click();
  const form = dialog(page, 'Add an account');
  await form.getByRole('textbox', { name: 'Username' }).fill(username);
  await form.getByRole('textbox', { name: 'Password' }).fill('a-long-enough-password');
  await form.getByRole('button', { name: 'Add account' }).click();
  await expect(form).toBeHidden();

  const refusal =
    'this is the last enabled administrator; give another account the admin role before changing this one';
  await page.route('**/api/v1/users/*', async (route) => {
    if (route.request().method() !== 'PATCH') return route.fallback();
    await route.fulfill({
      status: 409,
      contentType: 'application/json',
      body: JSON.stringify({ error: { code: 'conflict', message: refusal } }),
    });
  });

  const row = page.getByRole('row', { name: new RegExp(username) });
  await row.getByRole('button', { name: new RegExp(`Actions for ${username}`) }).click();
  await page.getByRole('menuitem', { name: 'Edit role and details' }).click();
  const edit = dialog(page, new RegExp(`Edit ${username}`));
  await edit.getByRole('textbox', { name: 'Display name' }).fill('Typed and kept');
  await edit.getByRole('button', { name: 'Save changes' }).click();

  await expect(edit.getByRole('alert')).toContainText('last enabled administrator');
  await expect(edit.getByRole('textbox', { name: 'Display name' })).toHaveValue('Typed and kept');

  await page.unroute('**/api/v1/users/*');
  await edit.getByRole('button', { name: 'Cancel' }).click();
  await row.getByRole('button', { name: new RegExp(`Actions for ${username}`) }).click();
  await page.getByRole('menuitem', { name: 'Delete this account' }).click();
  const confirm = dialog(page, 'Delete account');
  await confirm.getByRole('textbox', { name: `Type ${username} to confirm` }).fill(username);
  await confirm.getByRole('button', { name: 'Delete account' }).click();
  await expect(row).toHaveCount(0);
});

test('Enter submits a dialog with text fields, and a typed-name confirmation only once the name matches', async ({
  page,
}) => {
  // Every one of these was a bare <div> with a click handler on its footer
  // button, so Enter in a field did nothing and a password manager saw no form.
  const username = unique('spec-enter');
  await goto(page, '/settings/users', 'Users');

  await create(page, 'Add an account').click();
  const add = dialog(page, 'Add an account');
  await add.getByRole('textbox', { name: 'Username' }).fill(username);
  await add.getByRole('textbox', { name: 'Password' }).fill('a-long-enough-password');
  await add.getByRole('textbox', { name: 'Password' }).press('Enter');
  await expect(add).toBeHidden();

  const row = page.getByRole('row', { name: new RegExp(username) });
  await expect(row).toBeVisible();
  const menu = () =>
    row.getByRole('button', { name: new RegExp(`Actions for ${username}`) }).click();

  await menu();
  await page.getByRole('menuitem', { name: 'Edit role and details' }).click();
  const edit = dialog(page, new RegExp(`Edit ${username}`));
  await edit.getByRole('textbox', { name: 'Display name' }).fill('Saved with Enter');
  await edit.getByRole('textbox', { name: 'Display name' }).press('Enter');
  await expect(edit).toBeHidden();
  await expect(row).toContainText('Saved with Enter');

  await menu();
  await page.getByRole('menuitem', { name: 'Reset password' }).click();
  const reset = dialog(page, new RegExp(`Reset password for ${username}`));
  await reset.getByLabel('New password').fill('another-long-enough-password');
  await reset.getByRole('checkbox', { name: 'Also revoke their API tokens' }).check();
  const sent = page.waitForRequest((r) => /\/users\/[^/]+\/password$/.test(r.url()));
  await reset.getByLabel('New password').press('Enter');
  expect((await sent).postDataJSON()).toMatchObject({ revoke_api_tokens: true });
  await expect(reset).toBeHidden();

  // The irreversible one. Enter with the wrong name is nothing at all; with
  // the right one it is the same as pressing the button that is now enabled.
  await menu();
  await page.getByRole('menuitem', { name: 'Delete this account' }).click();
  const confirm = dialog(page, 'Delete account');
  const typed = confirm.getByRole('textbox', { name: `Type ${username} to confirm` });
  await typed.fill('not-the-name');
  await typed.press('Enter');
  await expect(confirm).toBeVisible();
  await expect(row).toBeVisible();
  await typed.fill(username);
  await typed.press('Enter');
  await expect(confirm).toBeHidden();
  await expect(row).toHaveCount(0);

  const name = unique('spec-enter-token');
  await goto(page, '/settings/tokens', 'API tokens');
  await create(page, 'Create a token').click();
  const mint = dialog(page, 'Create an API token');
  await mint.getByRole('textbox', { name: 'Name' }).fill(name);
  await mint.getByRole('textbox', { name: 'Name' }).press('Enter');
  await expect(mint).toContainText('This is the only time it exists in plain text');
  await mint.getByRole('button', { name: 'Done' }).click();
});

test('a scope breaks between its words and never inside one', async ({ page, isMobile }) => {
  test.skip(!!isMobile, 'a phone draws each token as a card');
  const token = (id: string, scopes: string[]) => ({
    id,
    name: id,
    prefix: 'zmt_a1b2c3',
    role: 'admin',
    scopes,
    created_at: new Date().toISOString(),
    // Old enough to be a whole date, which wants more room than "4m ago".
    last_used_at: new Date(Date.now() - 10 * 86_400_000).toISOString(),
  });
  await page.route('**/api/v1/tokens', (route) =>
    route.fulfill({
      json: {
        items: [
          token('prometheus', ['pools:read', 'runners:drain', 'hosts:cordon']),
          token('ci', ['optimisations:publish']),
        ],
      },
    }),
  );
  for (const width of [1440, 1280]) {
    await page.setViewportSize({ width, height: 900 });
    await goto(page, '/settings/tokens', 'API tokens');
    // The font is whichever the machine has, so there has to be room for a wider one.
    await page.addStyleTag({ content: 'td.scopes { letter-spacing: 0.5px }' });
    const cells = page.locator('td.scopes');
    await expect(cells).toHaveCount(2);
    await expect(cells.first()).toHaveText('pools:read runners:drain hosts:cordon');
    const broken = await cells.evaluateAll((all) =>
      all.flatMap((cell) => {
        const out: string[] = [];
        const walker = document.createTreeWalker(cell, NodeFilter.SHOW_TEXT);
        for (let node = walker.nextNode(); node; node = walker.nextNode()) {
          for (const word of (node.textContent ?? '').matchAll(/[^\s:]+:?/g)) {
            const range = document.createRange();
            range.setStart(node, word.index);
            range.setEnd(node, word.index + word[0].length);
            if (new Set([...range.getClientRects()].map((r) => Math.round(r.top))).size > 1)
              out.push(word[0]);
          }
        }
        return out;
      }),
    );
    expect(broken, `at ${width}`).toEqual([]);
    // Nor is the button at the end cut by the edge of the table.
    const cut = await page
      .getByRole('button', { name: 'Revoke ci' })
      .evaluate(
        (node) =>
          node.getBoundingClientRect().right - node.closest('table')!.getBoundingClientRect().right,
      );
    expect(cut, `at ${width}`).toBeLessThanOrEqual(0.5);
  }
});

test('a token is shown once, in plain text, and says so', async ({ page }) => {
  const name = unique('spec-token');
  await goto(page, '/settings/tokens', 'API tokens');

  await create(page, 'Create a token').click();
  const form = dialog(page, 'Create an API token');
  await form.getByRole('textbox', { name: 'Name' }).fill(name);
  await form.getByRole('radio', { name: /Operator/ }).check();
  await form.getByRole('button', { name: 'Create token' }).click();

  // The one moment it exists in plain text, and the dialog is explicit that
  // this is the only one.
  await expect(form).toContainText('This is the only time it exists in plain text');
  await expect(form.getByRole('button', { name: 'Copy the token' })).toBeVisible();

  // ...and a stray click must not be what ends it: the scrim and the corner
  // icon are gone, so only Done (or Escape, which is deliberate) closes it.
  await expect(form.getByRole('button', { name: 'Close' })).toHaveCount(0);
  await page.mouse.click(5, 5);
  await expect(form).toBeVisible();
  await expect(form.getByRole('button', { name: 'Copy the token' })).toBeVisible();
  await form.getByRole('button', { name: 'Done' }).click();
  await expect(form).toBeHidden();

  const row = page.getByRole('row', { name: new RegExp(name) });
  await expect(row).toBeVisible();
  await expect(row).toContainText('Operator');

  // Revoking needs a confirmation, but not the name: it is undoable by
  // minting another, unlike deleting the account that owns it.
  await row.getByRole('button', { name: 'Revoke' }).click();
  const confirm = dialog(page, 'Revoke token');
  await expect(confirm).toContainText('stops working immediately');
  await confirm.getByRole('button', { name: 'Revoke' }).click();
  await expect(confirm).toBeHidden();
  await expect(row.getByRole('button', { name: 'Revoke' })).toHaveCount(0);
});

// A client ID is in the table for as long as the client is. Told it was shown
// once, a person would revoke a working client to get a new one.
test('a new MCP client says its secret is shown once, and never says it of the ID', async ({
  page,
}) => {
  await page.route('**/api/v1/mcp-clients', async (route) => {
    if (route.request().method() !== 'POST') return route.fulfill({ json: { items: [] } });
    const { name, confidential } = route.request().postDataJSON();
    return route.fulfill({
      status: 201,
      json: {
        id: 'oac_1',
        client_id: 'oac_1',
        kind: 'admin',
        name,
        redirect_uris: [],
        confidential,
        created_at: '2026-12-01T09:00:00Z',
        connections: 0,
        client_secret: confidential ? 'zoocs_not-a-real-secret' : undefined,
      },
    });
  });
  await goto(page, '/settings/mcp-clients', 'MCP clients');
  for (const [name, confidential] of [
    ['Public app', false],
    ['Secret app', true],
  ] as const) {
    await page.getByRole('button', { name: 'Create a client' }).first().click();
    const form = dialog(page, 'Create an MCP client');
    await form.getByRole('textbox', { name: 'Name' }).fill(name);
    await form.getByRole('switch').setChecked(confidential);
    await form.getByRole('button', { name: 'Create client' }).click();

    const made = dialog(page, name);
    await expect(made.getByText('oac_1', { exact: true })).toBeVisible();
    await expect(made.getByRole('button', { name: 'Copy the client ID' })).toBeVisible();
    await expect(made.getByText(/is shown once/)).toHaveCount(confidential ? 1 : 0);
    await made.getByRole('button', { name: 'Done' }).click();
  }
});

// An administrator deciding whether to revoke a token needs to know whose work
// stops, and the document has always carried the account it belongs to.
test("everybody's tokens say whose each one is", async ({ page }) => {
  const token = (id: string, user_id?: string) => ({
    id,
    name: `ci-${id}`,
    role: 'operator',
    scopes: [],
    prefix: 'zmt_abcd',
    revoked: false,
    created_at: '2026-12-01T09:00:00Z',
    expires_at: null,
    last_used_at: null,
    user_id,
  });
  await page.route('**/api/v1/tokens', (route) =>
    route.fulfill({
      json: { items: [token('one', 'usr_sam'), token('two'), token('three', 'usr_gone')] },
    }),
  );
  await page.route('**/api/v1/users', (route) =>
    route.fulfill({ json: { items: [{ id: 'usr_sam', username: 'sam', role: 'admin' }] } }),
  );
  const owner = (name: string) =>
    page.getByRole('row', { name: new RegExp(name) }).locator('[data-label="Owner"]');

  await goto(page, '/settings/tokens', 'API tokens');
  await expect(owner('ci-one')).toHaveText('sam');
  await expect(owner('ci-two')).toHaveText('No owner');
  await expect(owner('ci-three')).toHaveText('usr_gone');

  // The accounts not answering costs the names and not the tokens.
  await page.route('**/api/v1/users', (route) => route.fulfill({ status: 500, json: {} }));
  await reload(page, 'API tokens');
  await expect(owner('ci-one')).toHaveText('usr_sam');
});

test('a revoked token is deleted from the list, and the bulk action takes only spent ones', async ({
  page,
}) => {
  const gone = unique('spec-gone');
  const kept = unique('spec-kept');
  await goto(page, '/settings/tokens', 'API tokens');

  for (const name of [gone, kept]) {
    await create(page, 'Create a token').click();
    const form = dialog(page, 'Create an API token');
    await form.getByRole('textbox', { name: 'Name' }).fill(name);
    await form.getByRole('button', { name: 'Create token' }).click();
    await form.getByRole('button', { name: 'Done' }).click();
  }

  // A live token offers Revoke and never Delete: a credential that vanished
  // from the list while it still worked would be one nobody knows to revoke.
  const row = page.getByRole('row', { name: new RegExp(gone) });
  await expect(row.getByRole('button', { name: `Delete ${gone}` })).toHaveCount(0);
  await row.getByRole('button', { name: `Revoke ${gone}` }).click();
  await dialog(page, 'Revoke token').getByRole('button', { name: 'Revoke' }).click();
  await expect(dialog(page, 'Revoke token')).toBeHidden();

  await row.getByRole('button', { name: `Delete ${gone}` }).click();
  const confirm = dialog(page, 'Delete token');
  await expect(confirm).toContainText(gone);
  await confirm.getByRole('button', { name: 'Delete' }).click();
  await expect(confirm).toBeHidden();
  await expect(page.getByRole('row', { name: new RegExp(gone) })).toHaveCount(0);

  // Revoke the other and purge: it goes, and nothing that still works does.
  const other = page.getByRole('row', { name: new RegExp(kept) });
  await other.getByRole('button', { name: `Revoke ${kept}` }).click();
  await dialog(page, 'Revoke token').getByRole('button', { name: 'Revoke' }).click();
  await expect(dialog(page, 'Revoke token')).toBeHidden();
  // The table is a skeleton while it reads the list again, and counting does
  // not wait: a count taken then is nought whatever is still live.
  await expect(other.getByRole('button', { name: `Delete ${kept}` })).toBeVisible();
  const live = await page.getByRole('button', { name: /^Revoke / }).count();

  await page.getByRole('button', { name: 'Delete revoked and expired' }).click();
  const bulk = dialog(page, 'Delete revoked and expired tokens');
  await expect(bulk).toContainText('Tokens that still work are left alone');
  await bulk.getByRole('button', { name: 'Delete them' }).click();
  await expect(bulk).toBeHidden();
  await expect(page.getByRole('row', { name: new RegExp(kept) })).toHaveCount(0);
  await expect(page.getByRole('button', { name: /^Revoke / })).toHaveCount(live);
  await expect(page.getByRole('button', { name: 'Delete revoked and expired' })).toHaveCount(0);
});

test('cancelling a destructive confirmation changes nothing', async ({ page }) => {
  const name = unique('spec-keep');
  await goto(page, '/settings/tokens', 'API tokens');

  await create(page, 'Create a token').click();
  const form = dialog(page, 'Create an API token');
  await form.getByRole('textbox', { name: 'Name' }).fill(name);
  await form.getByRole('button', { name: 'Create token' }).click();
  await form.getByRole('button', { name: 'Done' }).click();

  const row = page.getByRole('row', { name: new RegExp(name) });
  await row.getByRole('button', { name: 'Revoke' }).click();
  await dialog(page, 'Revoke token').getByRole('button', { name: 'Cancel' }).click();

  await expect(dialog(page, 'Revoke token')).toBeHidden();
  await expect(row.getByRole('button', { name: 'Revoke' }), 'still revocable').toBeVisible();

  // Tidy up so the next spec sees the page it expects.
  await row.getByRole('button', { name: 'Revoke' }).click();
  await dialog(page, 'Revoke token').getByRole('button', { name: 'Revoke' }).click();
  await expect(dialog(page, 'Revoke token')).toBeHidden();
});

/*
 * Settings is a section of pages rather than one page of tabs: each has an
 * address, the section's own navigation lists them all, and the one being
 * read is marked. On a desktop `/settings` alone goes straight to the first
 * page; on a phone it is the list of them.
 */
test('every settings page has an address of its own, and the section lists them', async ({
  page,
}) => {
  await goto(page, '/settings', /^(Account|Settings)$/);
  const phone = !!test.info().project.use.isMobile;
  if (phone) {
    await expect(page).toHaveURL(/\/settings$/);
  } else {
    await expect(page).toHaveURL(/\/settings\/account$/);
  }

  const pages = [
    ['account', 'Account'],
    ['appearance', 'Appearance'],
    ['users', 'Users'],
    ['tokens', 'API tokens'],
    ['configuration', 'Configuration'],
    ['backups', 'Backups'],
    ['updates', 'Updates'],
    ['about', 'About'],
  ] as const;

  for (const [id, label] of pages) {
    // On a phone the section's list is the page `/settings` shows, and each
    // page carries a way back to it; on a desktop the rail is beside the page.
    // A row in the list is named by its label and its description, a rail
    // entry by its label alone.
    if (phone) await goto(page, '/settings', 'Settings');
    await page
      .getByRole(
        'link',
        phone ? { name: new RegExp(`^${label}(?:,| )`) } : { name: label, exact: true },
      )
      .first()
      .click();
    await expect(page).toHaveURL(new RegExp(`/settings/${id}$`));
    await expect(pageHeading(page, label)).toBeVisible();
    if (!phone) {
      const current = settingsNav(page).locator('[aria-current="page"]');
      await expect(current).toHaveCount(1);
      await expect(current).toHaveText(label);
    }
  }

  // A page survives a reload, which is what an address is for.
  await goto(page, '/settings/appearance', 'Appearance');
  await page.reload();
  await expect(pageHeading(page, 'Appearance')).toBeVisible();
  await expect(page).toHaveURL(/\/settings\/appearance$/);
});

/**
 * Between the rail and the phone list the section's navigation is a horizontal
 * strip. It used to keep the vertical rail's sticky offset after it became
 * relatively positioned, which moved the whole strip down over the page's own
 * heading: the title and its rule sat half-hidden under the tabs.
 */
test('the horizontal settings strip ends above the page heading it names', async ({ page }) => {
  await page.setViewportSize({ width: 1000, height: 900 });
  await goto(page, '/settings/account', 'Account');

  const strip = await settingsNav(page).boundingBox();
  const heading = await pageHeading(page, 'Account').boundingBox();
  expect(strip, 'the settings strip is on screen').not.toBeNull();
  expect(heading, 'the page heading is on screen').not.toBeNull();
  expect(
    (strip?.y ?? 0) + (strip?.height ?? 0),
    'the strip does not overlap the page heading',
  ).toBeLessThanOrEqual(heading?.y ?? 0);
});

test('the old tab addresses still land on their page', async ({ page }) => {
  // Bookmarks and the links in problem entries were written as `?tab=`, and a
  // setting a link named is still the row it lands on.
  await page.goto('/settings?tab=configuration&setting=scheduler.provision_timeout');
  await expect(pageHeading(page, 'Configuration')).toBeVisible();
  await expect(page).toHaveURL(/\/settings\/configuration\?setting=scheduler\.provision_timeout$/);
  await expect(page.locator('.row.sought')).toBeVisible();

  await page.goto('/settings?tab=about');
  await expect(pageHeading(page, 'About')).toBeVisible();
  await expect(page).toHaveURL(/\/settings\/about$/);
});

test('the account menu leads to the pages that are about the person', async ({ page }) => {
  await goto(page, '/', 'Overview');

  const menu = await openAccountMenu(page);
  // The identity first, then the theme as a choice with the one in force
  // marked, then the pages, then the way out.
  await expect(menu.getByRole('menuitemradio', { name: 'Dark' })).toHaveAttribute(
    'aria-checked',
    'true',
  );
  await expect(menu.getByRole('menuitem', { name: 'Sign out' })).toBeVisible();

  await menu.getByRole('menuitem', { name: 'Your account' }).click();
  await expect(pageHeading(page, 'Account')).toBeVisible();
  await expect(page).toHaveURL(/\/settings\/account$/);
  await expect(page.getByText(/^Signed in as /)).toBeVisible();
});

/**
 * The About page is the product's own identity card, and the two things it
 * says about the product itself are easy to get wrong in opposite directions.
 *
 * The mark: the brand guide ranks the original standalone dog above every other
 * standalone mark, and the paw/swish stops at 64px, so anything else here is
 * the wrong artwork. 128px is the guide's minimum for the circular mark and
 * the reason this is the slot that carries it.
 *
 * The description: most people meet a controller somebody else installed, and
 * the page header says what the page is rather than what Zoomies is.
 */
test('the About page carries the primary mark and says what Zoomies is', async ({ page }) => {
  await goto(page, '/settings/about', 'About');

  // The mark is decorative, so nothing in the accessibility tree names it and
  // the served file is the only observable that distinguishes one from another.
  const mark = page.locator('.identity img:visible');
  await expect(mark).toHaveAttribute('src', /\/brand\/mark-(black|white)-transparent\.svg/);
  await expect(mark).toHaveJSProperty('naturalWidth', 1254);

  await expect(
    page.getByText(/lightweight fleet controller for GitHub Actions runners/),
  ).toBeVisible();
});

/**
 * The Events page is the one setting that changes another page, so what it
 * protects is that the switch means what it says: the Overview's feed carries
 * exactly the kinds left on, it says how many are off rather than quietly
 * omitting them, and the choice survives leaving the page.
 */
test('the Events page decides what the Overview’s feed carries', async ({ page }) => {
  await goto(page, '/settings/events', 'Event feed');
  // Counted rather than written down, so the assertion below is about the
  // switch rather than about how many kinds this release happens to ship.
  const kinds = await page.getByRole('switch').count();
  const on = await page.getByRole('switch', { checked: true }).count();
  const scaling = page.getByRole('switch', { name: 'Scaling decisions' });
  await expect(scaling, 'the scheduler’s decisions are on by default').toHaveAttribute(
    'aria-checked',
    'true',
  );
  await scaling.click();
  await expect(scaling).toHaveAttribute('aria-checked', 'false');

  await goto(page, '/', 'Overview');
  const feed = await openEventsFeed(page);
  await expect(feed.getByRole('listitem').first()).toBeVisible();
  await expect(feed, 'the decisions are gone').not.toContainText('scaled zoomies-demo-');
  // Counted out loud rather than omitted silently: a panel that quietly left
  // things out would be worse than one that shows too much.
  await expect(feed).toContainText(`${on - 1} of ${kinds} kinds`);
  // What was not switched off is still there -- and it is not a scaling
  // decision, which is the whole point of the feed being a feed.
  await expect(feed).toContainText(/A job/);

  // And the choice is this browser's, remembered across the navigation back.
  await goto(page, '/settings/events', 'Event feed');
  const again = page.getByRole('switch', { name: 'Scaling decisions' });
  await expect(again).toHaveAttribute('aria-checked', 'false');
  await again.click();

  await goto(page, '/', 'Overview');
  await openEventsFeed(page);
  await expect(feed).toContainText(/scaled zoomies-demo-/);
  await expect(feed).toContainText(`${on} of ${kinds} kinds`);
});

test('a size setting reads 8g and writes it back as 8 GB', async ({ page }) => {
  // A runner's default memory is a megabyte count in the file, and the row used
  // to be a number box that took 8192 and nothing else. It is edited and then
  // cancelled rather than saved: the database is shared by every spec running
  // at once, and nothing here is about storing a value. Not an agent.* size:
  // this controller runs no agent, so the page does not list those.
  const key = 'runners.default_memory_mb';
  await goto(page, `/settings/configuration?setting=${key}`, 'Configuration');
  const row = page.locator(`[id="setting-${key}"]`);
  await row.getByRole('button', { name: 'Change' }).click();

  const field = row.getByRole('textbox', { name: `New value for ${key}` });
  await field.fill('8g');
  await field.press('Enter');
  await expect(field).toHaveValue('8 GB');
  await expect(row.getByRole('slider', { name: `New value for ${key}` })).toHaveAttribute(
    'aria-valuetext',
    '8 GB',
  );

  await field.fill('8192 mb');
  await field.press('Enter');
  await expect(field).toHaveValue('8 GB');

  await row.getByRole('button', { name: `Cancel editing ${key}` }).click();
  await expect(field).toBeHidden();
});

test('a duration setting reads 2 weeks and writes it back as 14d', async ({ page }) => {
  // Go writes a retention period in hours, so the row used to say 720h and
  // take 336h. It is edited and cancelled rather than saved, for the same
  // shared-database reason as the size above.
  const key = 'retention.jobs';
  await goto(page, `/settings/configuration?setting=${key}`, 'Configuration');
  const row = page.locator(`[id="setting-${key}"]`);
  await expect(row.locator('.shown')).not.toHaveText(/\d+h$/);
  await row.getByRole('button', { name: 'Change' }).click();

  const field = row.getByRole('textbox', { name: `New value for ${key}` });
  await field.fill('2 weeks');
  await field.press('Enter');
  await expect(field).toHaveValue('14d');
  await expect(row.getByRole('slider', { name: `New value for ${key}` })).toHaveAttribute(
    'aria-valuetext',
    '14d',
  );
  await field.fill('36h');
  await field.press('Enter');
  await expect(field).toHaveValue('1d 12h');

  await row.getByRole('button', { name: `Cancel editing ${key}` }).click();
});

test('an unsupported saved logo style falls back to Orbital haze without losing other preferences', async ({
  page,
}) => {
  await page.addInitScript(() => {
    localStorage.setItem(
      'zoomies.prefs',
      JSON.stringify({ logoTreatment: 'retired-style', gridView: 'cards' }),
    );
  });
  await goto(page, '/settings/appearance', 'Appearance');
  await expect(page.getByRole('combobox', { name: 'Logo style' })).toHaveValue('orbital');
  await expect(page.getByRole('img', { name: 'Zoomies logo preview' })).toHaveAttribute(
    'data-treatment',
    'orbital',
  );
  await page.getByRole('combobox', { name: 'Logo style' }).selectOption('pearl');
  const stored = await page.evaluate(() =>
    JSON.parse(localStorage.getItem('zoomies.prefs') ?? '{}'),
  );
  expect(stored.logoTreatment).toBe('pearl');
  expect(stored.gridView).toBe('cards');
});

test('logo styles leave paw icons unchanged in both themes', async ({ page }) => {
  await useSystemTheme(page); // the test flips the system's colour scheme
  await goto(page, '/settings/appearance', 'Appearance');
  const choice = page.getByRole('combobox', { name: 'Logo style' });
  const paw = page.locator('.logo:not(.large) .art:visible').first();
  for (const colorScheme of ['light', 'dark'] as const) {
    await page.emulateMedia({ colorScheme });
    for (const treatment of ['starlight', 'pearl', 'orbital', 'square', 'circle']) {
      await choice.selectOption(treatment);
      await expect(paw.locator(colorScheme === 'light' ? '.black' : '.white')).toBeVisible();
      await expect(paw.locator(colorScheme === 'light' ? '.white' : '.black')).toBeHidden();
      expect(await paw.evaluate((element) => getComputedStyle(element, '::before').content)).toBe(
        'none',
      );
    }
  }
});
