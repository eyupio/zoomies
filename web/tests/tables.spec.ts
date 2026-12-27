/**
 * Every default table fits the window it is shown in.
 *
 * A table that scrolls sideways hides the column somebody is looking for behind
 * a gesture they have no reason to try, and takes the row's name off the left
 * edge the moment they do -- so the value they scrolled to belongs to a row they
 * can no longer name. The grids therefore divide whatever width there is and
 * truncate, and on a phone each row becomes a card and reads down instead.
 *
 * This is the file that holds that to be true, at the widths the product claims
 * to support: the reference desktop, the two documented breakpoints and either
 * side of them, and the two phone widths the mobile project uses.
 *
 * Two layouts are exempt, and say so where they are measured: a phone whose grids
 * are in the row layout scrolls its table inside the grid's own frame, because
 * ten columns do not divide 360 pixels. That is the trade the layout exists to
 * make and the reason Cards is one press away; what is never exempt is the page,
 * which is measured here in both layouts, each pressed rather than assumed, since
 * which of the two a fresh grid starts in depends on the visual style. The other
 * is a desktop layout the operator deliberately widened: that table scrolls in
 * its frame rather than silently shrinking some other column behind the
 * resize handle.
 */
import { expect, test, type Page } from '@playwright/test';
import {
  dataRows,
  openColumnPanel,
  goto,
  grid,
  rowCount,
  SECTIONS,
  sectionHeading,
  waitForRows,
  layoutChoice,
} from './support/fixtures';

/** Every page whose main content is a grid, with the name its table carries. */
const GRIDS = [
  { path: '/runners', heading: 'Runners', label: 'Runners' },
  { path: '/workflows?state=completed', heading: 'Workflows', label: 'Workflow runs' },
  { path: '/jobs?state=completed', heading: 'Jobs', label: 'Jobs' },
  { path: '/pools', heading: 'Pools', label: 'Pools' },
  { path: '/queue', heading: 'Queue', label: 'Queued jobs' },
  { path: '/audit', heading: 'Audit', label: 'Audit log' },
] as const;

/**
 * The widths that matter: the reference desktop the screenshots are taken at,
 * `--z-bp-lg` and just below it, `--z-bp-md`, and the two phone widths.
 */
const WIDTHS = [1440, 1180, 1179, 768, 412, 360] as const;

/** `--z-bp-md`, as a `max-width`: at this width and below, a row can be a card. */
const PHONE_BREAKPOINT = 768;

/** The two of those the mobile project runs at. */
const PHONES = [412, 360] as const;

/**
 * Put a phone-width grid into one of its two layouts, the way an operator does.
 *
 * A fresh grid is Cards under Mission Control, the default, and Rows under
 * Classic, so neither can be assumed as the start. The promise this file holds
 * -- a table that fits its frame -- is the card layout's below the phone
 * threshold, and the row layout's is that the page holds still around it.
 * Pressed rather than written into storage, because a preference set behind
 * the UI's back is a preference this suite would keep passing on after the
 * control that sets it broke.
 */
async function chooseLayout(page: Page, name: 'Cards' | 'Rows'): Promise<void> {
  const layout = layoutChoice(page, name);
  await layout.click();
  await expect(layout).toHaveAttribute('aria-pressed', 'true');
}

const chooseCards = (page: Page) => chooseLayout(page, 'Cards');
const chooseRows = (page: Page) => chooseLayout(page, 'Rows');

/**
 * How far the table overflows the frame around it, and how far the document
 * overflows the window.
 *
 * Both, because they fail separately: a table can stay inside a frame that is
 * itself too wide for the page, and a page can hold together while the table in
 * it is quietly cut off.
 */
async function overflow(page: Page, label: string): Promise<{ table: number; document: number }> {
  return grid(page, label).evaluate((table) => {
    const frame = table.parentElement as HTMLElement;
    return {
      table: table.scrollWidth - frame.clientWidth,
      document: document.documentElement.scrollWidth - document.documentElement.clientWidth,
    };
  });
}

/** Every table on the page, against the box each one is drawn in. */
async function expectTablesFit(page: Page, where: string): Promise<void> {
  const measured = await page.evaluate(() =>
    [...document.querySelectorAll('table')].map((table) => ({
      caption: (table.caption?.textContent ?? table.getAttribute('aria-label') ?? '?').trim(),
      over: table.scrollWidth - (table.parentElement as HTMLElement).clientWidth,
    })),
  );
  expect(measured.length, `${where} has a table to measure`).toBeGreaterThan(0);
  for (const { caption, over } of measured) {
    expect(over, `${caption} is wider than its frame, in ${where}`).toBeLessThanOrEqual(1);
  }
}

/**
 * A host's name is whatever its agent called itself, up to 128 characters, and the
 * agent is the actor of its own join in the audit log. The seeded fleet's names are
 * short, so a card that cannot hold a long one passes every width above and fails
 * the first operator whose hosts are named after their cloud's addresses.
 */
test('a long actor name is cut short in the Audit card instead of widening it', async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 900 });
  const minted = await page.request.post('/api/v1/join-tokens', {
    data: { ttl: '15m', capacity: 1 },
  });
  expect(minted.ok(), 'a join token was minted').toBeTruthy();
  const { token } = (await minted.json()) as { token: string };
  const name = `ip-10-0-12-34.eu-west-1.compute.internal-${'a'.repeat(60)}`;
  const join = await page.request.post('/api/v1/agent/join', {
    data: {
      protocol_version: 1,
      join_token: token,
      name,
      capacity: 1,
      os: 'linux',
      arch: 'amd64',
      version: 'dev',
      backends: [{ kind: 'docker', available: true }],
    },
  });
  expect(join.ok(), 'the agent joined under its long name').toBeTruthy();
  const { host_id: hostId } = (await join.json()) as { host_id: string };
  try {
    await goto(page, '/audit', 'Audit');
    await waitForRows(grid(page, 'Audit log'));
    await chooseCards(page);
    // The row is on the page, so the measure below is of a card that holds the name.
    const actor = page.locator('.actor-name', { hasText: name }).first();
    await expect(actor).toBeVisible();
    const measured = await overflow(page, 'Audit log');
    expect(measured.table, 'the Audit card is wider than its frame').toBeLessThanOrEqual(1);
    expect(measured.document, 'the Audit page scrolls sideways').toBeLessThanOrEqual(1);
    // Cut short rather than dropped: the full name is still the cell's text.
    expect(
      await actor.evaluate((el) => el.scrollWidth > el.clientWidth),
      'the name is ellipsised',
    ).toBe(true);
  } finally {
    await page.request.delete(`/api/v1/hosts/${hostId}`);
  }
});

for (const width of WIDTHS) {
  test(`no grid scrolls sideways at ${width}px`, async ({ page }) => {
    // This walks every grid in both row and card layouts on the shared runner.
    test.slow();
    await page.setViewportSize({ width, height: 900 });

    // `--z-bp-md` is a `max-width`, so 768 is itself a phone: the card layout
    // is offered at every width in this list up to and including it.
    const phone = width <= PHONE_BREAKPOINT;

    for (const { path, heading, label } of GRIDS) {
      await goto(page, path, heading);
      await waitForRows(grid(page, label));

      // The page is measured in the table layout first: a grid that scrolls
      // inside its own frame must not take the document with it. On a phone that
      // is the row layout, pressed, because a fresh grid starts as Cards under
      // Mission Control. Above the threshold every grid is the table already.
      if (phone) await chooseRows(page);
      const rows = await overflow(page, label);
      expect(rows.document, `the ${heading} page scrolls sideways`).toBeLessThanOrEqual(1);

      // Then the card layout, whose table is the one that has to fit its frame.
      if (phone) await chooseCards(page);

      // A pixel of slack: the columns are shared out by arithmetic, and a
      // fractional width rounded up is not a table anybody can scroll.
      const measured = await overflow(page, label);
      expect(measured.table, `the ${heading} table is wider than its frame`).toBeLessThanOrEqual(1);
      expect(measured.document, `the ${heading} page scrolls sideways`).toBeLessThanOrEqual(1);
    }
  });
}

/*
 * The tables are the hard half of fitting a phone, but they are not the whole
 * claim: a page that holds its tables inside the window and then puts a chart,
 * a wizard or a row of buttons through the side of it is still a page nobody
 * can read one-handed. So every section is walked at both phone widths, and
 * the document itself is measured.
 *
 * The whole document rather than a chosen element, because whatever is too wide
 * is by definition the thing nobody thought to measure -- and the failure names
 * what stuck out, so the next person does not have to go looking for it.
 */
for (const width of PHONES) {
  test(`no page scrolls sideways at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });

    for (const section of SECTIONS) {
      await goto(page, section.path, sectionHeading(section));

      // Polled, because a page settles: a grid's columns are shared out once
      // it has measured its frame, and a skeleton one frame wide is not a
      // mobile view anybody sees.
      const culprits = async (): Promise<string[]> =>
        page.evaluate(() => {
          const root = document.documentElement;
          // A pixel of slack, for the same reason the tables get one.
          if (root.scrollWidth - root.clientWidth <= 1) return [];
          return [...document.querySelectorAll<HTMLElement>('main *')]
            .filter((el) => el.getBoundingClientRect().right > root.clientWidth + 1)
            .map((el) => `${el.tagName.toLowerCase()}.${el.className?.toString().trim()}`)
            .slice(0, 5);
        });
      await expect
        .poll(culprits, { message: `${sectionHeading(section)} scrolls sideways at ${width}px` })
        .toEqual([]);
    }
  });
}

/*
 * The phone does not merely fit: it keeps everything. A grid that fitted by
 * dropping columns would answer the wrong question -- an operator woken at 3am
 * is looking at a phone, and the column they need is the one that was dropped.
 */
test('every column is still there when the rows become cards', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 780 });
  await goto(page, '/runners', 'Runners');
  const runners = grid(page, 'Runners');
  await waitForRows(runners);
  await chooseCards(page);

  // The heading row is out of the way, so each cell says what it is instead.
  const labels = await dataRows(runners)
    .first()
    .locator('td')
    .evaluateAll((cells) => cells.map((cell) => cell.getAttribute('data-label')));
  // Memory is a wide column, dropped on a narrow desktop and back in full here.
  for (const heading of ['Status', 'Name', 'Pool', 'Host', 'Job', 'Memory']) {
    expect(labels, `a card names its ${heading}`).toContain(heading);
  }

  // And the two things a heading row does that a card cannot are kept: the
  // sort, and the tick that takes every row on the page.
  await expect(runners.getByRole('checkbox', { name: /^Select all/ })).toBeVisible();
  await runners
    .getByRole('columnheader', { name: 'Jobs', exact: true })
    .getByRole('button', { name: 'Jobs', exact: true })
    .click();
  await expect(page).toHaveURL(/sort=jobs/);
});

test('column width and order survive reload', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await goto(page, '/runners', 'Runners');
  const runners = grid(page, 'Runners');
  await waitForRows(runners);

  const name = runners.getByRole('columnheader', { name: /Name/ });
  const before = await name.evaluate((heading) => heading.getBoundingClientRect().width);
  await name.getByRole('button', { name: 'Reposition Name column' }).press('ArrowLeft');
  await name.getByRole('button', { name: 'Resize Name column' }).press('ArrowRight');

  // The heading's own words. The resize edge has just been focused, so its help is
  // open inside the heading, and that is not part of what the heading says.
  const headings = async () =>
    runners.getByRole('columnheader').evaluateAll((items) =>
      items.map((item) => {
        const copy = item.cloneNode(true) as HTMLElement;
        copy.querySelectorAll('.bubble').forEach((bubble) => bubble.remove());
        return copy.textContent?.replace(/⋮/g, '').trim();
      }),
    );
  await expect.poll(headings).toEqual(expect.arrayContaining(['Name', 'Status']));
  expect((await headings()).indexOf('Name')).toBeLessThan((await headings()).indexOf('Status'));
  await expect
    .poll(() => name.evaluate((heading) => heading.getBoundingClientRect().width))
    .toBeGreaterThan(before);

  await page.reload();
  await waitForRows(grid(page, 'Runners'));
  const restored = await headings();
  expect(restored.indexOf('Name')).toBeLessThan(restored.indexOf('Status'));
  const restoredWidth = await grid(page, 'Runners')
    .getByRole('columnheader', { name: /Name/ })
    .evaluate((heading) => heading.getBoundingClientRect().width);
  expect(restoredWidth).toBeGreaterThan(before);
});

/*
 * The tables that are not grids: the usage report, and the two lists in
 * Settings. They are hand-written markup rather than `DataGrid`, so they get
 * the same treatment by hand -- and the same guarantee here, since a rule that
 * holds only where it was easy to apply is not a rule.
 *
 * Settings starts with neither an account beyond the signed-in one nor a token,
 * so each is given a row. Unique names, so a retry does not trip over a
 * leftover from a failed run.
 */
test('the tables that are not grids fit the window too', async ({ page, request }) => {
  const stamp = `${Date.now()}`;
  let userId = '';
  let tokenId = '';
  try {
    const user = await request.post('/api/v1/users', {
      data: {
        username: `e2e-tables-${stamp}`,
        password: 'correct horse battery staple',
        display_name: 'Someone With A Long Display Name',
        email: `e2e-tables-${stamp}@example.com`,
        role: 'viewer',
      },
    });
    expect(user.ok(), 'the account was created').toBeTruthy();
    userId = ((await user.json()) as { id: string }).id;
    const token = await request.post('/api/v1/tokens', {
      data: {
        name: `e2e-tables-${stamp}`,
        role: 'operator',
        scopes: ['pools:read', 'runners:read', 'jobs:read'],
        expires_in: '1h',
      },
    });
    expect(token.ok(), 'the token was created').toBeTruthy();
    tokenId = ((await token.json()) as { id: string }).id;

    for (const width of WIDTHS) {
      await page.setViewportSize({ width, height: 900 });

      await goto(page, '/usage', 'Usage');
      await expect(page.getByRole('table', { name: /^Usage by / })).toBeVisible();
      await expectTablesFit(page, `the usage report at ${width}px`);

      await goto(page, '/settings/users', 'Users');
      await expect(page.getByRole('table', { name: 'Accounts' })).toBeVisible();
      await expectTablesFit(page, `the accounts list at ${width}px`);

      await goto(page, '/settings/tokens', 'API tokens');
      await expect(page.getByRole('table', { name: 'API tokens' })).toBeVisible();
      await expectTablesFit(page, `the API tokens list at ${width}px`);
    }
  } finally {
    // A token cannot be deleted, only revoked: its row stays, marked revoked,
    // so the audit trail keeps pointing at something.
    if (tokenId) await request.delete(`/api/v1/tokens/${tokenId}`);
    if (userId) await request.delete(`/api/v1/users/${userId}`);
  }
});

/*
 * A row's menu is not cut off by the table it was opened from.
 *
 * The grid's frame scrolls, so it clips what overflows it, and the menu was
 * positioned inside that frame: on the last row of a full page an operator saw
 * the first item and a straight edge where the rest should have been. The menu
 * opens in the browser's top layer now, which is the same answer the tooltips
 * reached, so what is asserted here is the thing that was actually broken --
 * that a pointer aimed at the last item lands on it.
 */
test('a row menu opens over the table rather than inside it', async ({ page, isMobile }) => {
  test.skip(isMobile, 'the row layout and its menus; the phone gets cards');
  await goto(page, '/runners', 'Runners');
  const rows = await waitForRows(grid(page, 'Runners'));
  const last = rows.last();
  await last.scrollIntoViewIfNeeded();
  await last.getByRole('button', { name: /^Actions for/ }).click();

  const menu = page.getByRole('menu', { name: /^Actions for/ });
  await expect(menu).toBeVisible();
  const items = menu.getByRole('menuitem');
  const count = await items.count();
  expect(count, 'a runner has actions to offer').toBeGreaterThan(1);

  // A bounding box is reported whether or not an ancestor clips the paint, so
  // the question is asked of the browser the way a pointer asks it.
  for (let i = 0; i < count; i++) {
    const item = items.nth(i);
    const label = (await item.innerText()).trim();
    const box = await item.boundingBox();
    expect(box, `${label} is laid out`).not.toBeNull();
    const hit = await page.evaluate(
      ([x, y]) =>
        document
          .elementFromPoint(x as number, y as number)
          ?.closest('[role="menuitem"]')
          ?.textContent?.trim() ?? null,
      [box!.x + box!.width / 2, box!.y + box!.height / 2],
    );
    expect(hit, `${label} can be clicked where it is drawn`).toBe(label);
  }

  // And it lets go once the trigger has scrolled out of the frame it belongs
  // to: a menu left floating over rows it no longer points at is worse than
  // one that closed. The grid's scrolling frame has no role of its own -- it
  // is the div the table sits in -- so the class is how it is reached.
  await page
    .locator('.scroll')
    .first()
    .evaluate((el) => el.scrollTo({ top: 0 }));
  await expect(menu).toBeHidden();
});

/*
 * A page that no longer exists must not be reported as an empty list.
 *
 * Runners and jobs come and go, and the grid refreshes as they do, so the last
 * page emptying under an operator -- or a pasted `?offset=` from before the
 * fleet shrank -- is the ordinary case. The answer is then no rows beside a
 * total that says there are some: "No runners right now" and "51-50 of 50" on
 * one screen, and the only way out a button the operator has to think to press.
 * The grid steps back to the last page that has rows instead.
 */
test('a grid asked for a page past the end steps back to the last page with rows', async ({
  page,
}) => {
  await goto(page, '/runners?offset=1000&limit=5', 'Runners');

  const runners = grid(page, 'Runners');
  await waitForRows(runners);
  await expect(page.getByText('No runners right now')).toHaveCount(0);

  // The pager tells the truth about where the operator now is: a real range
  // that ends at the total, not a range that starts after it.
  const summary = await rowCount(page).innerText();
  const [, first, last, total] = /(\d+)\D+(\d+) of (\d+)/.exec(summary) ?? [];
  expect(Number(first), summary).toBeLessThanOrEqual(Number(last));
  expect(Number(last), summary).toBe(Number(total));

  const offset = new URL(page.url()).searchParams.get('offset');
  expect(Number(offset), 'the URL no longer points past the end').toBeLessThan(Number(total));
});

test('a grid with nothing to show still says so on its first page', async ({ page }) => {
  await goto(page, '/jobs?state=in_progress&since=2020-01-01&until=2020-01-02', 'Jobs');
  await expect(page.getByText('Nothing is running right now')).toBeVisible();
});

/*
 * A column heading cut to two or three letters is not a column name.
 *
 * The grid divides the frame it is given and truncates what does not fit, which
 * is right for a cell but wrong for a heading: "REP…" and "QUE…" ask the reader
 * to hover every column to learn what the list already knows. The reference
 * desktop is the width the screenshots and most operators use, so at 1440 every
 * heading on every list is expected to be readable without the tooltip.
 */
test('every grid heading is readable at the reference desktop', async ({ page }) => {
  // A phone project keeps a coarse pointer, and the touch-sized heading grip
  // is wider than the desktop one this check is about.
  test.skip(Boolean(test.info().project.use.isMobile), 'the reference desktop is not a phone');
  await page.setViewportSize({ width: 1440, height: 900 });

  const views = [
    ...GRIDS,
    // The failed view carries the extra "Failed at" column, so it is the
    // widest arrangement the Jobs grid asks the frame for.
    { path: '/jobs?failed=true', heading: 'Jobs', label: 'Jobs' },
  ];

  for (const { path, heading, label } of views) {
    await goto(page, path, heading);
    await waitForRows(grid(page, label));

    const cut = await grid(page, label).evaluate((table) =>
      [...table.querySelectorAll('thead th .heading-label')]
        .filter((el): el is HTMLElement => el instanceof HTMLElement)
        .filter((el) => el.scrollWidth > el.clientWidth + 1)
        .map((el) => el.textContent?.trim() ?? '?'),
    );

    expect(cut, `${heading} at ${path} has headings the reader cannot read`).toEqual([]);
  }
});

// "Select every pools on this page", and then "Select this row" for each of them.
test('a tick box says which row it picks', async ({ page }) => {
  await goto(page, '/pools', 'Pools');
  const pools = grid(page, 'Pools');
  await waitForRows(pools);
  await expect(
    pools.getByRole('checkbox', { name: 'Select all pools on this page', exact: true }),
  ).toBeAttached();
  const name = (
    await dataRows(pools).first().locator('a[href^="/pools/"]').first().innerText()
  ).trim();
  await expect(
    dataRows(pools)
      .first()
      .getByRole('checkbox', { name: `Select ${name}`, exact: true }),
  ).toBeAttached();
  await expect(pools.getByRole('checkbox', { name: 'Select this row' })).toHaveCount(0);
});

test('Reset layout brings a hidden column back', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await goto(page, '/runners', 'Runners');
  const runners = grid(page, 'Runners');
  await waitForRows(runners);
  const before = await runners.getByRole('columnheader').count();
  const panel = await openColumnPanel(page);
  await panel.getByRole('checkbox', { name: 'Pool', exact: true }).click();
  await expect(runners.getByRole('columnheader')).toHaveCount(before - 1);
  await panel.getByRole('button', { name: 'Reset layout' }).click();
  await expect(runners.getByRole('columnheader')).toHaveCount(before);
  await page.reload();
  await waitForRows(runners);
  await expect(runners.getByRole('columnheader')).toHaveCount(before);
  // The grid is still one that knows its columns can start hidden. Forgotten, the next
  // layout to arrive from the account switched every one of those on.
  const kept = await page.evaluate(() => localStorage.getItem('zoomies.prefs'));
  expect((JSON.parse(kept ?? '{}') as { grids?: Record<string, unknown> }).grids?.runners).toEqual({
    shown: [],
  });
});

/*
 * The arrow says what the eye sees. A name reads from A, so the first press on
 * one starts there, and a column of waits is sorted by the moment each began:
 * the earliest first is the longest wait first, which is falling.
 */
test('a sort starts from A on a name, and its arrow follows what is on screen', async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await goto(page, '/runners', 'Runners');
  const runners = grid(page, 'Runners');
  await waitForRows(runners);
  const name = runners.locator('th[data-table-column="name"]');
  await name.getByRole('button', { name: 'Name', exact: true }).click();
  await expect(page).toHaveURL(/sort=name&order=asc/);
  await expect(name).toHaveAttribute('aria-sort', 'ascending');
  await name.getByRole('button', { name: /^Name/ }).last().click();
  await expect(name).toHaveAttribute('aria-sort', 'descending');

  // A figure still starts with the most.
  const jobs = runners.locator('th[data-table-column="jobs"]');
  await jobs.getByRole('button', { name: 'Jobs', exact: true }).click();
  await expect(jobs).toHaveAttribute('aria-sort', 'descending');

  await goto(page, '/queue', 'Queue');
  await expect(page.locator('th[data-table-column="queued_at"]')).toHaveAttribute(
    'aria-sort',
    'descending',
  );
});
