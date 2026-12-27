/**
 * Clearing the attention list from the keyboard.
 *
 * Marking a failure as known took a Tab along the row to its tick and lost the
 * keyboard's place when the row left, so a morning's failures were a press and a
 * hunt each. M marks the row that has the focus and moves on. It has to be safe
 * to press quickly: each press acts on the row somebody can see is focused, and
 * a refusal gives them back the row it was about.
 *
 * The list and its writes are the test's own, so nothing is marked on the
 * controller the other specs share.
 */
import { expect, test, type Page, type Route } from '@playwright/test';
import { dataRows, goto, grid, signedInAs, withoutTheStream } from './support/fixtures';

const rows = (page: Page) => dataRows(grid(page, 'Jobs'));
const hint = (page: Page) => page.getByTestId('triage-keys');

interface List {
  /** Every write, in order: `POST job_a`, `DELETE job_a`. */
  writes: string[];
  /** The failures the list still holds. */
  waiting: Set<string>;
  /** Answers one write in the controller's place. */
  answer: (route: Route, id: string) => Promise<void>;
}

/** The attention list with `names` on it, which the page may mark and put back. */
async function failures(page: Page, names: string[]): Promise<List> {
  const list: List = {
    writes: [],
    waiting: new Set(names),
    answer: (route) => route.fulfill({ json: {} }),
  };
  await withoutTheStream(page);
  await page.route(/\/api\/v1\/jobs\?/, (route) => {
    const query = new URL(route.request().url()).searchParams;
    const left = names.filter((n) => query.get('attention') !== 'true' || list.waiting.has(n));
    const offset = Number(query.get('offset') ?? 0);
    return route.fulfill({
      json: {
        total: left.length,
        items: left.slice(offset, offset + Number(query.get('limit') ?? 50)).map((name) => ({
          id: `job_${name}`,
          job_name: name,
          repo: 'acme/widgets',
          workflow: 'CI',
          state: 'completed',
          conclusion: 'failure',
          labels: ['zoomies'],
          queued_at: '2026-10-02T05:12:00Z',
        })),
      },
    });
  });
  await page.route(/\/api\/v1\/jobs\/[^/]+\/acknowledge$/, async (route) => {
    const method = route.request().method();
    const name = /job_(\w+)\/acknowledge$/.exec(route.request().url())![1]!;
    list.writes.push(`${method} ${name}`);
    if (method === 'DELETE') {
      list.waiting.add(name);
      return route.fulfill({ json: {} });
    }
    await list.answer(route, name);
    return undefined;
  });
  return list;
}

/** Marks for real, on the test's own list. */
function accept(list: List): void {
  list.answer = async (route, name) => {
    list.waiting.delete(name);
    await route.fulfill({ json: {} });
  };
}

async function openList(page: Page, first: string, path = '/jobs?attention=true'): Promise<void> {
  await goto(page, path, 'Jobs');
  await expect(rows(page).first()).toContainText(first);
  await rows(page).first().focus();
}

test('M marks the focused failure as known and moves to the next, with the same message and Undo as the tick', async ({
  page,
}) => {
  const list = await failures(page, ['ant', 'bee', 'cat']);
  accept(list);
  await openList(page, 'ant');
  await page.keyboard.press('ArrowDown');
  await expect(rows(page).nth(1)).toBeFocused();

  await page.keyboard.press('m');
  await expect(rows(page).filter({ hasText: 'cat' })).toBeFocused();
  await expect(rows(page).filter({ hasText: 'bee' })).toHaveCount(0);
  await expect(page.getByText('acme/widgets / bee stays in the Failed view')).toBeVisible();
  expect(list.writes).toEqual(['POST bee']);

  await page.getByRole('button', { name: 'Undo' }).click();
  await expect(rows(page).nth(1)).toContainText('bee');
  expect(list.writes).toEqual(['POST bee', 'DELETE bee']);

  // The tick sends the same request, and still takes the row off the list.
  await rows(page)
    .nth(1)
    .getByRole('button', { name: /^Mark as known/ })
    .click();
  await expect(rows(page)).toHaveCount(2);
  await expect(page.getByText('acme/widgets / bee stays in the Failed view').first()).toBeVisible();
  expect(list.writes).toEqual(['POST bee', 'DELETE bee', 'POST bee']);
});

test('quick presses each mark the row that had the focus, however slowly the controller answers', async ({
  page,
}) => {
  const list = await failures(page, ['ant', 'bee', 'cat', 'dog', 'eel']);
  let release = (): void => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  list.answer = async (route, name) => {
    await held;
    list.waiting.delete(name);
    await route.fulfill({ json: {} });
  };
  await openList(page, 'ant');
  for (const next of ['bee', 'cat', 'dog']) {
    await page.keyboard.press('m');
    await expect(page.locator(':focus')).toContainText(next, { timeout: 500 });
  }
  // The marked rows have gone while their answers are still out.
  await expect(rows(page)).toHaveCount(2);
  expect(list.writes).toEqual(['POST ant', 'POST bee', 'POST cat']);
  release();
  await expect.poll(() => list.waiting.size).toBe(2);
  await expect(page.getByRole('navigation', { name: 'Pagination' })).toContainText('of 2');
  await expect(rows(page).filter({ hasText: 'dog' })).toBeFocused();
});

test('a held key marks one failure, not the whole list', async ({ page }) => {
  const list = await failures(page, ['ant', 'bee', 'cat']);
  accept(list);
  await openList(page, 'ant');
  await page.keyboard.down('m');
  await page.keyboard.down('m');
  await page.keyboard.down('m');
  await page.keyboard.up('m');
  await expect(rows(page).filter({ hasText: 'bee' })).toBeFocused();
  expect(list.writes).toEqual(['POST ant']);
});

test('the last row hands the focus back up, and the last failure to the empty list', async ({
  page,
}) => {
  const list = await failures(page, ['ant', 'bee']);
  accept(list);
  await openList(page, 'ant');
  await page.keyboard.press('End');
  await page.keyboard.press('m');
  await expect(rows(page).filter({ hasText: 'ant' })).toBeFocused();
  await page.keyboard.press('m');
  await expect(rows(page)).toHaveCount(0);
  await expect(page.locator(':focus')).toContainText('No failure is waiting on you');
  // Still there once the controller's own answer has replaced the page's.
  await expect(page.getByRole('navigation', { name: 'Pagination' })).toContainText(/no jobs|0/i);
  await expect(page.locator(':focus')).toContainText('No failure is waiting on you');
  expect(list.writes).toEqual(['POST bee', 'POST ant']);
});

test('the last failure on a page hands the focus to the page the list steps back to', async ({
  page,
}) => {
  const list = await failures(page, ['ant', 'bee', 'cat']);
  accept(list);
  await openList(page, 'cat', '/jobs?attention=true&limit=2&offset=2');
  await page.keyboard.press('m');
  await expect(rows(page)).toHaveCount(2);
  await expect(rows(page).first()).toBeFocused();
});

test('a refusal puts the row back where it was, with the focus on it', async ({ page }) => {
  const list = await failures(page, ['ant', 'bee', 'cat']);
  let release = (): void => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  list.answer = async (route) => {
    await held;
    await route.fulfill({
      status: 500,
      json: { error: { code: 'internal', message: 'the database is locked' } },
    });
  };
  await openList(page, 'ant');
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('m');
  await expect(rows(page)).toHaveCount(2);
  await expect(rows(page).filter({ hasText: 'cat' })).toBeFocused();
  release();
  await expect(page.getByText('Could not mark the failure as known')).toBeVisible();
  await expect(rows(page)).toHaveCount(3);
  await expect(rows(page).nth(1)).toContainText('bee');
  await expect(rows(page).nth(1)).toBeFocused();
});

test('several refusals leave the focus on the first of them, in whatever order they come', async ({
  page,
}) => {
  const list = await failures(page, ['ant', 'bee', 'cat', 'dog']);
  const held = new Map<string, () => void>();
  list.answer = async (route, name) => {
    await new Promise<void>((resolve) => held.set(name, resolve));
    await route.fulfill({ status: 500, json: { error: { code: 'internal', message: 'no' } } });
  };
  for (const order of [
    ['ant', 'bee', 'cat'],
    ['cat', 'ant', 'bee'],
  ]) {
    await openList(page, 'ant');
    for (let i = 0; i < 3; i++) await page.keyboard.press('m');
    await expect.poll(() => held.size).toBe(3);
    for (const [i, name] of order.entries()) {
      held.get(name)!();
      await expect(rows(page)).toHaveCount(2 + i);
    }
    await expect(rows(page).first()).toBeFocused();
    await expect(rows(page).first()).toContainText('ant');
    held.clear();
  }
});

// Every Undo is on a message of its own, and a phone has little room for them.
test('messages name their jobs, and take no more of a phone than one that named none', async ({
  page,
  isMobile,
}) => {
  const names = ['build', 'browser_tests_on_ubuntu_24_04_with_chromium_and_webkit_shard_3_of_8'];
  const list = await failures(page, names);
  accept(list);
  await openList(page, 'build');
  await page.keyboard.press('m');
  await page.keyboard.press('m');
  const messages = page.locator('.toast .message');
  await expect(messages).toHaveCount(2);
  // Failed is the history of failures: nothing takes one out of it.
  await expect(messages.nth(1)).toContainText('stays in the Failed view.');
  // Two jobs of a matrix can differ in the middle alone, and only a phone is short of room.
  if (!isMobile) await expect(messages.nth(1)).toContainText(`acme/widgets / ${names[1]} stays`);
  await expect(messages.nth(1)).toContainText('shard_3_of_8');
  await expect(messages.nth(1)).toBeVisible();
  await expect(messages.nth(0)).toBeVisible({ visible: !isMobile });
  const [named, before] = await messages.nth(1).evaluate((el) => {
    const height = el.getBoundingClientRect().height;
    el.textContent =
      'The failure stays in the failed view; a re-run that passes is what settles it.';
    return [height, el.getBoundingClientRect().height];
  });
  if (isMobile) expect(named).toBeLessThanOrEqual(before!);
  // The one before is under it, with its Undo.
  await page.getByRole('button', { name: 'Dismiss' }).last().click();
  await expect(messages).toHaveText(/build stays in the Failed view/);
  await expect(messages).toBeVisible();
});

test('a refusal does not take the keyboard from somebody who has gone to the search', async ({
  page,
  isMobile,
}) => {
  test.skip(isMobile, 'a phone folds the search away with the other filters');
  const list = await failures(page, ['ant', 'bee']);
  let release = (): void => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  list.answer = async (route) => {
    await held;
    await route.fulfill({ status: 500, json: { error: { code: 'internal', message: 'no' } } });
  };
  await openList(page, 'ant');
  await page.keyboard.press('m');
  await page.keyboard.press('/');
  const search = page.locator('input:focus');
  await expect(search).toBeVisible();
  release();
  await expect(rows(page)).toHaveCount(2);
  await expect(search).toBeFocused();
});

test('M is a letter in a field, nothing in a menu, a dialog or with a modifier, and still half of g m', async ({
  page,
  isMobile,
}) => {
  const list = await failures(page, ['ant', 'bee']);
  await openList(page, 'ant');
  for (const chord of ['Control+m', 'Alt+m', 'Meta+m', 'Shift+M']) await page.keyboard.press(chord);
  await expect(rows(page)).toHaveCount(2);

  // A button in the row has the keyboard, not the row.
  await rows(page)
    .first()
    .getByRole('button', { name: /^Mark as known/ })
    .focus();
  await page.keyboard.press('m');

  // An open menu has it, wherever the focus has gone since.
  const columns = page.getByRole('button', { name: 'Columns' });
  await columns.click();
  await rows(page).first().focus();
  await page.keyboard.press('m');
  await columns.click();
  await expect(columns).toHaveAttribute('aria-expanded', 'false');
  await expect(rows(page)).toHaveCount(2);

  if (!isMobile) {
    await rows(page).first().focus();
    await page.keyboard.press('/');
    await page.keyboard.type('m');
    await expect(page.locator('input:focus')).toHaveValue('m');
    await page.keyboard.press('Backspace');
    await expect(rows(page).first()).toBeVisible();
  }

  await rows(page).first().focus();
  await page.keyboard.press('?');
  const sheet = page.getByRole('dialog', { name: 'Keyboard shortcuts' });
  await expect(sheet.locator('.row', { hasText: 'as known' }).locator('kbd')).toHaveText('M');
  // M works in one view, so the sheet may not promise every key everywhere.
  await expect(sheet).toContainText('from any page unless it says where');
  await page.keyboard.press('m');
  await page.keyboard.press('Escape');
  await expect(sheet).toBeHidden();
  expect(list.writes).toEqual([]);

  await rows(page).first().focus();
  await page.keyboard.press('g');
  await page.keyboard.press('m');
  await expect(page).toHaveURL(/\/migrate/);
  expect(list.writes).toEqual([]);
});

test('M does nothing in another view, and the line that names the keys is not there', async ({
  page,
}) => {
  const list = await failures(page, ['ant', 'bee']);
  await openList(page, 'ant', '/jobs?failed=true');
  await expect(hint(page)).toHaveCount(0);
  await page.keyboard.press('m');
  await expect(rows(page).first()).toBeFocused();
  expect(list.writes).toEqual([]);
});

test('M does nothing for a viewer, who is not told about it', async ({ page }) => {
  await signedInAs(page, 'viewer');
  const list = await failures(page, ['ant', 'bee']);
  await openList(page, 'ant');
  await expect(hint(page)).toHaveCount(0);
  await page.keyboard.press('m');
  await expect(rows(page).first()).toBeFocused();
  expect(list.writes).toEqual([]);
});

test('one line above the list names the keys, and a phone is spared it', async ({
  page,
  isMobile,
}) => {
  const list = await failures(page, ['ant', 'bee']);
  await openList(page, 'ant');
  if (isMobile) {
    await expect(hint(page)).toHaveCount(0);
    // Held sideways it is as wide as a small window, and still has no keys.
    await page.setViewportSize({ width: 915, height: 412 });
    await expect(rows(page).first()).toBeVisible();
    return expect(hint(page)).toBeHidden();
  }
  await expect(hint(page)).toHaveText('J and K move, M marks as known, Enter opens');
  const line = (await hint(page).boundingBox())!;
  const table = (await grid(page, 'Jobs').boundingBox())!;
  expect(line.y + line.height).toBeLessThanOrEqual(table.y);

  // Nothing to press them on, nothing to say.
  accept(list);
  await page.keyboard.press('m');
  await page.keyboard.press('m');
  await expect(hint(page)).toHaveCount(0);
});
