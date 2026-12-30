/**
 * The Overview.
 *
 * This is the page an operator leaves open on a second monitor, so what it
 * protects is the promise that looking at it is enough: four numbers with an
 * hour of shape behind them, everything that needs a person listed with the
 * fix beside it, which pools cannot grow, and the scheduler's own words for
 * why runners appeared. The refresh button is here too, but what is protected
 * about it is that it is never load-bearing: the numbers arrive on their own,
 * and pressing it changes nothing about what the page says.
 */
import { expect, test, type Locator, type Page } from '@playwright/test';
import {
  FIXTURE,
  goto,
  readThrough,
  reload,
  useClassic,
  withoutTheStream,
} from './support/fixtures';

test.beforeEach(async ({ page }) => {
  // These checks exercise the detailed panels. Default disclosure state and
  // the compact monitoring layout have their own Calm operations tests.
  await page.addInitScript(() => {
    for (const id of ['attention', 'history', 'failures'])
      localStorage.setItem(`zoomies.overview.${id}.open`, 'true');
    localStorage.setItem('zoomies.overview.events.expanded', 'true');
  });
  await goto(page, '/', 'Overview');
});

/**
 * Widen the activity matrix to the year.
 *
 * The matrix opens on today, by the hour, like every other range control; the
 * tests below are about the calendar of days, so they ask for it.
 */
async function yearOfDays(page: Page) {
  const matrix = page.getByRole('region', { name: 'Activity matrix', exact: true });
  await matrix
    .getByRole('group', { name: 'Range' })
    .getByRole('button', { name: 'The last year' })
    .click();
  await expect(matrix.getByRole('grid')).toHaveAccessibleName(/one square per day/);
}

/** A count. The tile's value paragraph is the only text that is only digits. */
const COUNT = /^\d[\d,]*$/;
/** What formatDuration produces: "820ms", "9.4s", "35m 00s", "2h 05m", or "--". */
const DURATION = /^(--|[\d.]+(ms|s)|\d+[mhd] \d{2}[smh])$/;

// A square that has jobs, however they went: "38 jobs finished, 2 failed" or
// "6 jobs queued, none finished". Both halves matter -- for the twenty minutes
// after midnight the newest day is all queue and no completions, because the
// demo fleet's most recent finished job is twenty minutes old and lands on
// yesterday, and a square that says "none finished" is still a square with
// jobs on it.
const WITH_JOBS = /\d[\d,]* jobs? (finished|queued)/;

test('the four metric tiles carry the numbers the fleet is judged on', async ({ page }) => {
  for (const label of ['Queued jobs', 'Running jobs', 'Live runners']) {
    const tile = page.getByRole('link', { name: new RegExp(`^${label}`) });
    await expect(tile, `${label} is on the Overview`).toBeVisible();
    await expect(tile.getByText(COUNT), `${label} shows a number`).toBeVisible();
  }

  const wait = page.getByRole('link', { name: /^Median queue wait/ });
  await expect(wait).toBeVisible();
  await expect(wait.getByText(DURATION)).toBeVisible();

  // Each figure lands on the rows it counted. The live figure is the five live
  // states and not the removed history a bare /runners would include, and a
  // queue wait is only measured on a job that finished, so the wait figure asks
  // for the completed ones in the window the controller reported.
  await expect(page.getByRole('link', { name: /^Live runners/ })).toHaveAttribute(
    'href',
    /^\/runners\?state=provisioning&state=registering&state=idle&state=busy&state=draining#runners-list$/,
  );
  await expect(wait).toHaveAttribute('href', /^\/jobs\?state=completed&since=/);
  // The p95 is the reason the median is worth showing: one of them moving
  // without the other is the whole story of a fleet that is nearly coping.
  await expect(wait).toContainText(/p95/);
});

/**
 * The tiles are the first numbers anybody reads, and until now they counted
 * every job GitHub reported.
 *
 * On an organisation that also uses hosted runners -- which the fixture is --
 * that made "Queued jobs" and "Running jobs" partly somebody else's, so the
 * headline answer to "why is my fleet slow?" was a number nobody here could
 * act on. The tiles now default to this fleet's own work, like the panels
 * below them, and the same switch widens all of it.
 */
test("the metric tiles are this fleet's work, and the switch widens them", async ({ page }) => {
  const running = page.getByRole('link', { name: /^Running jobs/ });
  // The page header's own switch, not one of the panels': it governs the whole
  // page, and the tiles are the part of it nothing else controls.
  const header = page.locator('header').filter({ has: page.getByRole('heading', { level: 1 }) });
  const toggle = header.getByRole('combobox', { name: 'Overview scope' });

  await expect(toggle, 'the Overview carries the toggle its panels have').toBeVisible();
  await expect(toggle).toHaveValue('fleet');

  const ours = Number((await running.getByText(COUNT).innerText()).replace(/,/g, ''));

  // The fixture has one job running on a hosted-runner vendor. With the switch
  // off it is not in the tile; with it on it is.
  await toggle.selectOption('all');
  await expect(toggle).toHaveValue('all');
  await expect
    .poll(async () => Number((await running.getByText(COUNT).innerText()).replace(/,/g, '')), {
      message: "the tile did not widen to include somebody else's running job",
    })
    .toBeGreaterThan(ours);

  // Somebody else's running job is not on a busy runner of this fleet, so the
  // wider figure opens the jobs themselves; the fleet's own opens its runners.
  await expect(running).toHaveAttribute('href', '/jobs?state=in_progress&all=true');

  // The single page scope controls the list and the headline together.
  await expect(page.getByRole('region', { name: 'Active jobs', exact: true })).toContainText(
    'Wherever it is running.',
  );

  await toggle.selectOption('fleet');
  await expect(toggle).toHaveValue('fleet');
  await expect(running).toHaveAttribute('href', '/runners?state=busy#runners-list');
  await expect
    .poll(async () => Number((await running.getByText(COUNT).innerText()).replace(/,/g, '')))
    .toBe(ours);
});

/**
 * The queued tile leads to the Queue, not to the Jobs page, and that is
 * deliberate.
 *
 * It counts this fleet's queued work less whatever an operator has removed
 * from the queue, which is exactly the Queue's default view. The Jobs page is
 * history: it has no provisioning filter, so a job removed from the queue sits
 * in it looking like any other queued one, and the tile and the list behind it
 * would disagree the moment somebody cleared a queue. With other runners on
 * the tile is counting queues this fleet does not own, which the Queue has
 * nothing to say about, so that view goes to the Jobs page as the others do.
 */
test('the queued tile leads to the queue it just counted', async ({ page }) => {
  const queued = page.getByRole('link', { name: /^Queued jobs/ });
  await expect(queued).toHaveAttribute('href', '/queue');

  const header = page.locator('header').filter({ has: page.getByRole('heading', { level: 1 }) });
  const toggle = header.getByRole('combobox', { name: 'Overview scope' });
  await toggle.selectOption('all');
  await expect(toggle).toHaveValue('all');
  await expect(queued).toHaveAttribute('href', '/jobs?state=queued&all=true');

  await toggle.selectOption('fleet');
  await expect(toggle).toHaveValue('fleet');
  await expect(queued).toHaveAttribute('href', '/queue');
});

/**
 * The running tile is a shortcut into the rows it counted, not a trip to the
 * top of the Runners page.
 *
 * Landing at the top leaves the reader to scroll past a band of figures and a
 * provisioning strip to reach the busy runners the number was counting, which
 * is the one thing they came for; the anchor means the list arrives already
 * under the eye and holding the keyboard. The Runners band's own Running
 * figure has always worked that way on its own page.
 */
test('the running tile lands on the busy runners themselves', async ({ page }) => {
  await page.getByRole('link', { name: /^Running jobs/ }).click();
  await expect(page).toHaveURL(/\/runners\?state=busy#runners-list$/);
  await expect(page.getByRole('heading', { name: 'Runners', level: 1 })).toBeVisible();
  await expect(page.locator('#runners-list')).toBeFocused();
});

/*
 * The four figures are the band's own figures, as on every other page that
 * opens on one, and not a second row of numbers under the hero. Moving them
 * there gives the page back a row of height, and a figure in a band is a way
 * into the records it counts rather than a card that happens to be a link. A
 * phone never draws the band, so it gets the same figures as a plain panel.
 */
test('the Overview carries the four figures in one strip, each a way into its records', async ({
  page,
}) => {
  const figures = page.getByRole('list', { name: 'Key figures' });
  for (const label of ['Queued jobs', 'Running jobs', 'Live runners', 'Median queue wait']) {
    await expect(
      figures.getByRole('link', { name: new RegExp(`^${label}`) }),
      `${label} is in the Overview figures`,
    ).toBeVisible();
  }
  // The p95 and the capacity are context the figure cannot carry in its number,
  // and they are on the page rather than only in the tooltip.
  await expect(figures).toContainText(/p95/);
  await expect(figures).toContainText(/\d+ of \d+ usable slots/);
});

/** Open the problems drawer the way an operator does: from the top bar. */
async function openProblems(page: import('@playwright/test').Page) {
  await page.getByRole('button', { name: /^Problems\./ }).click();
  const drawer = page.getByRole('dialog', { name: 'Problems' });
  await expect(drawer).toBeVisible();
  return drawer;
}

/**
 * A problem that was put away is among the active ones again: its own row offers to
 * put it away once more, and nothing is left in the drawer to restore.
 *
 * The drawer's length cannot say this. The seeded fleet's own problems come and go
 * while a run goes on (a pool whose runners will not start raises and clears its
 * errors every few minutes, and the lost-runner job leaves the hour the drawer
 * looks back over forty minutes after the controller starts), so the count read
 * before a click is not the count after it, and a spec that compares the two fails
 * whenever a change lands between them.
 */
async function expectBackAmongTheActive(problems: Locator, entry: Locator): Promise<void> {
  await expect(entry.getByRole('button', { name: /^Dismiss or snooze:/ })).toBeVisible();
  await expect(problems.getByRole('button', { name: /^Restore:/ })).toHaveCount(0);
}

test('the Overview says what needs a person in three rows at most, and the rest is one click away', async ({
  page,
}) => {
  // The card lists the worst three with the fix beside each, as the mock
  // draws it; everything past three is the drawer's, so a settled
  // configuration warning never pushes the fleet below the fold.
  // A phone has no band and keeps the pools on its first screen, so it keeps
  // the one-line summary with its way into the drawer; the card is for the
  // screens with room for it.
  if ((page.viewportSize()?.width ?? 0) < 769) {
    await expect(
      page.getByText(/needs? your attention(, plus \d+ notes?)?\.$/).first(),
    ).toBeVisible();
    await expect(page.getByRole('region', { name: 'Needs attention', exact: true })).toHaveCount(0);
    // The band's own Review and the summary line's both open the drawer.
    await page.getByRole('button', { name: 'Review' }).first().click();
    await expect(page.getByRole('dialog', { name: 'Problems' })).toBeVisible();
    return;
  }
  const card = page.getByRole('region', { name: 'Needs attention', exact: true });
  await expect(card).toBeVisible();
  const rows = card.getByRole('listitem');
  await expect(rows.first()).toBeVisible();
  expect(await rows.count()).toBeLessThanOrEqual(3);
  // The worst first: the fixture seeds errors, so the first row is one.
  await expect(rows.first()).toContainText('Error');
  // The fix is on the row now, where the drawer had it alone.
  await expect(rows.first().locator('.fix')).not.toBeEmpty();
  // The rest are behind the drawer, which the card's own action opens.
  const action = page.locator('#attention').getByRole('button', { name: 'Open the drawer' });
  await expect(action).toBeVisible();
  await action.click();
  await expect(page.getByRole('dialog', { name: 'Problems' })).toBeVisible();
  await page.keyboard.press('Escape');
  const viewport = page.viewportSize();
  if ((viewport?.width ?? 0) >= 1180) {
    const box = await page.getByRole('button', { name: 'Review' }).boundingBox();
    expect(box?.y ?? Infinity, 'the way in is within the first screen').toBeLessThan(
      viewport?.height ?? 0,
    );
  }
});

test('a problem row opens the page that holds the thing', async ({ page }) => {
  test.skip((page.viewportSize()?.width ?? 0) < 769, 'a phone keeps the summary line, held above');
  const card = page.getByRole('region', { name: 'Needs attention', exact: true });
  const open = card.getByRole('link', { name: /^Open/ }).first();
  await expect(open).toBeVisible();
  await expect(open).toHaveAttribute('href', /^\//);
});

test('the top bar carries the count on every page and opens the list', async ({ page }) => {
  const bell = page.getByRole('button', { name: /^Problems\./ });
  // The label spells the counts out, because colour and a badge alone are not
  // information anyone can read aloud.
  await expect(bell).toHaveAccessibleName(/(error|warning|note)s? .*need/);

  await page.goto('/runners');
  await expect(bell, 'the count follows the operator off the Overview').toBeVisible();
  await openProblems(page);
});

// One number in the colour of the worst made two errors and seven warnings a red nine.
test('the bell counts errors and warnings apart', async ({ page }) => {
  const counts = page.getByRole('button', { name: /^Problems\./ }).locator('.count');
  await withProblems(page, [ODD, SETTING_A, SETTING_C]);
  await expect(counts).toHaveText(['1', '2']);
  await withProblems(page, [SETTING_A, SETTING_C]);
  await expect(counts).toHaveText(['2']);
});

test('the problems drawer names the seeded faults, with a fix for each', async ({ page }) => {
  const problems = await openProblems(page);

  // Four the seeded fleet always has: a controller that cannot be told about
  // queued work, a pool that weakens isolation two different ways, and a job
  // no pool will ever claim. Host heartbeats are deliberately not asserted on:
  // the fixture hosts have no agent behind them, so they fall silent 90s after
  // the controller starts and that entry appears part-way through a run.
  await expect(problems).toContainText('no webhook has ever arrived');
  await expect(problems).toContainText('authentication is disabled');
  await expect(problems).toContainText(
    `pool ${FIXTURE.armPool}: docker-in-docker sidecar: runners get a privileged container`,
  );
  await expect(problems).toContainText(
    `pool ${FIXTURE.armPool}: persistent runners: job state and credentials leak between workflow runs`,
  );
  await expect(problems).toContainText(/no enabled pool here claims \d+ queued jobs?/);

  // Errors are listed before warnings, so the worst thing is the first thing.
  await expect(problems.getByRole('heading', { level: 3 }).first()).toContainText(/error/);

  // Every entry says what is true, why it matters and what to change. Those
  // three lines have no roles that tell them apart, so they are read by class.
  const entries = problems.getByRole('listitem');
  await expect(entries.first()).toBeVisible();
  const lines = await entries.evaluateAll((items) =>
    items.map((item) => ({
      title: (item.querySelector('.title') as HTMLElement | null)?.innerText.trim() ?? '',
      detail: (item.querySelector('.detail') as HTMLElement | null)?.innerText.trim() ?? '',
      fix: (item.querySelector('.fix') as HTMLElement | null)?.innerText.trim() ?? '',
    })),
  );
  expect(lines.length).toBeGreaterThanOrEqual(5);
  for (const line of lines) {
    expect(line.title, 'every problem says what is wrong').not.toBe('');
    expect(line.detail, `"${line.title}" says why it matters`).not.toBe('');
    expect(line.fix, `"${line.title}" says what to change`).not.toBe('');
  }
});

test('a dismissed problem stops asking, and can be brought back', async ({ page }) => {
  const problems = await openProblems(page);

  const entry = problems.getByRole('listitem').filter({ hasText: 'authentication is disabled' });
  await entry.getByRole('button', { name: /^Dismiss or snooze:/ }).click();
  await page.getByRole('menuitem', { name: 'Dismiss until resolved' }).click();

  // Gone from the list, and off the count in the top bar.
  await expect(entry).toHaveCount(0);
  await expect(problems).not.toContainText('authentication is disabled');

  // Never deleted, though: a dismissal is a decision, and a decision can be
  // undone. It is dated where it is listed.
  await problems.getByRole('button', { name: /Show 1 dismissed problem/ }).click();
  const dismissed = problems
    .getByRole('listitem')
    .filter({ hasText: 'authentication is disabled' });
  await expect(dismissed).toContainText('dismissed');
  await dismissed.getByRole('button', { name: /^Restore:/ }).click();
  await expectBackAmongTheActive(problems, entry);

  // The controller is untouched by any of this: what an operator has read belongs
  // to their account, never to the fleet, so an alerting rule still sees it.
  const api = await page.request.get('/api/v1/problems').then((r) => r.json());
  expect(
    (api.items ?? []).some((p: { code?: string }) => p.code === 'auth.disabled'),
    'the API still reports everything',
  ).toBe(true);
});

test('a problem can be snoozed for a fixed while instead of dismissed outright', async ({
  page,
}) => {
  const problems = await openProblems(page);

  const entry = problems.getByRole('listitem').filter({ hasText: 'authentication is disabled' });
  await entry.getByRole('button', { name: /^Dismiss or snooze:/ }).click();
  // Several durations are offered, not just one: an operator who knows this
  // will resolve itself in an hour should not have to pick "until resolved".
  await expect(page.getByRole('menuitem', { name: 'Snooze for 15 minutes' })).toBeVisible();
  await expect(page.getByRole('menuitem', { name: 'Snooze for 1 hour' })).toBeVisible();
  await expect(page.getByRole('menuitem', { name: 'Snooze for 4 hours' })).toBeVisible();
  await page.getByRole('menuitem', { name: 'Snooze for 24 hours' }).click();

  // Gone from the active list, same as an outright dismissal.
  await expect(entry).toHaveCount(0);
  await expect(problems).not.toContainText('authentication is disabled');

  // Filed under dismissed, but it says when it comes back rather than just
  // when it was put away -- a snooze is a dated decision with a deadline.
  await problems.getByRole('button', { name: /Show 1 dismissed problem/ }).click();
  const snoozed = problems.getByRole('listitem').filter({ hasText: 'authentication is disabled' });
  await expect(snoozed).toContainText('dismissed');
  await expect(snoozed).toContainText(/back in/i);

  await snoozed.getByRole('button', { name: /^Restore:/ }).click();
  await expectBackAmongTheActive(problems, entry);
});

test('a snooze can cover every problem of the same kind, not just the one', async ({ page }) => {
  const problems = await openProblems(page);

  const entry = problems.getByRole('listitem').filter({ hasText: 'authentication is disabled' });
  await entry.getByRole('button', { name: /^Dismiss or snooze:/ }).click();
  // Both scopes, for every duration: a planned outage that makes every pool
  // short of capacity should be put away once, not once per pool.
  await expect(page.getByRole('menuitem', { name: 'Snooze for 1 hour' })).toBeVisible();
  await page.getByRole('menuitem', { name: 'Snooze all like this for 1 hour' }).click();

  await expect(entry).toHaveCount(0);
  await problems.getByRole('button', { name: /Show 1 dismissed problem/ }).click();
  const snoozed = problems.getByRole('listitem').filter({ hasText: 'authentication is disabled' });
  await expect(snoozed).toContainText('snoozed with all like it');
  await expect(snoozed).toContainText(/back in/i);

  await snoozed.getByRole('button', { name: /^Restore:/ }).click();
  await expectBackAmongTheActive(problems, entry);
});

// The one dismissed takes the button that was pressed with it. Focus went to the top
// of the drawer, twenty-six presses from the next problem.
test('dismissing by keyboard moves on to the problem that took its place', async ({ page }) => {
  await withProblems(page, [ODD, SETTING_A, { ...SETTING_C, title: 'another setting is odd' }]);
  const problems = await openProblems(page);
  const buttons = problems.getByRole('button', { name: /^Dismiss or snooze:/ });
  await expect(buttons).toHaveCount(3);
  const names = await buttons.evaluateAll((all) => all.map((el) => el.getAttribute('aria-label')));

  const putAway = async (name: string) => {
    await problems.getByRole('button', { name, exact: true }).press('Enter');
    await page.getByRole('menuitem', { name: 'Dismiss until resolved' }).press('Enter');
    await expect(problems.getByRole('button', { name, exact: true })).toHaveCount(0);
  };
  await putAway(names[1]!);
  await expect(problems.getByRole('button', { name: names[2]!, exact: true })).toBeFocused();
  // The last in the list has nothing after it, so the one before it.
  await putAway(names[2]!);
  await expect(problems.getByRole('button', { name: names[0]!, exact: true })).toBeFocused();
  // With none left the drawer has nothing to stay open for.
  await putAway(names[0]!);
  await expect(problems).toHaveCount(0);
});

// A network fault over many hosts is a card for each of them, all alike, and the one
// different thing wrong was after the last.
test('many problems of a kind are one entry that opens', async ({ page }) => {
  const silent = Array.from({ length: 57 }, (_, i) => ({
    ...ODD,
    code: 'host.unhealthy',
    title: `host h${i} is silent`,
    target_kind: 'host',
    target_id: `h${i}`,
  }));
  await withProblems(page, [...silent, ODD]);
  if ((page.viewportSize()?.width ?? 0) >= 769) {
    const card = page.getByRole('region', { name: 'Needs attention', exact: true });
    await expect(card.getByRole('listitem')).toHaveCount(2);
    await expect(card).toContainText('and 56 more like this');
    await expect(card).toContainText('the controller is odd');
  }
  const problems = await openProblems(page);
  await expect(problems.getByRole('heading', { name: '58 errors' })).toBeVisible();
  const dismiss = (title: string) =>
    problems.getByRole('button', { name: `Dismiss or snooze: ${title}`, exact: true });
  await expect(dismiss('host h0 is silent')).toBeVisible();
  await expect(dismiss('host h1 is silent')).toBeHidden();
  await expect(dismiss('the controller is odd')).toBeVisible();

  // The next of the kind takes the first one's place, and the keyboard goes to it
  // rather than to one nobody can see.
  await dismiss('host h0 is silent').press('Enter');
  await page.getByRole('menuitem', { name: 'Dismiss until resolved' }).press('Enter');
  await expect(dismiss('host h1 is silent')).toBeFocused();

  // Opened, it stays open while it is worked through.
  await problems.getByText('and 55 more like this').click();
  await dismiss('host h1 is silent').press('Enter');
  await page.getByRole('menuitem', { name: 'Dismiss until resolved' }).press('Enter');
  await expect(dismiss('host h2 is silent')).toBeFocused();
  await dismiss('host h30 is silent').press('Enter');
  await page.getByRole('menuitem', { name: 'Dismiss until resolved' }).press('Enter');
  await expect(dismiss('host h31 is silent')).toBeFocused();
});

// Two are too few to fold, so every row is drawn again and none of the old buttons is left.
test('dismissing one that takes a fold apart moves on to the one after it', async ({ page }) => {
  const silent = [0, 1, 2].map((i) => ({
    ...ODD,
    code: 'host.unhealthy',
    title: `host h${i} is silent`,
    target_kind: 'host',
    target_id: `h${i}`,
  }));
  await withProblems(page, [silent[0]!, ODD, silent[1]!, silent[2]!]);
  const problems = await openProblems(page);
  const dismiss = (title: string) =>
    problems.getByRole('button', { name: `Dismiss or snooze: ${title}`, exact: true });
  await problems.getByText('and 2 more like this').click();
  await dismiss('host h1 is silent').press('Enter');
  await page.getByRole('menuitem', { name: 'Dismiss until resolved' }).press('Enter');
  await expect(dismiss('host h1 is silent')).toHaveCount(0);
  await expect(dismiss('host h2 is silent')).toBeFocused();
});

test('putting a whole kind away by keyboard skips none of the problems left', async ({ page }) => {
  const odd = (n: number) => ({
    ...SETTING_C,
    title: `odd one ${n}`,
    code: `odd_${n}`,
  });
  await withProblems(page, [SETTING_A, { ...SETTING_A, title: 'the same again' }, odd(1), odd(2)]);
  const problems = await openProblems(page);
  const buttons = problems.getByRole('button', { name: /^Dismiss or snooze:/ });
  await expect(buttons).toHaveCount(4);
  const names = await buttons.evaluateAll((all) => all.map((el) => el.getAttribute('aria-label')!));
  const same = [SETTING_A.title, 'the same again'];
  const second = names.filter((name) => same.some((title) => name.endsWith(title)))[1]!;
  const next = names[names.indexOf(second) + 1]!;

  await problems.getByRole('button', { name: second, exact: true }).press('Enter');
  await page.getByRole('menuitem', { name: 'Snooze all like this for 1 hour' }).press('Enter');
  await expect(buttons).toHaveCount(2);
  await expect(problems.getByRole('button', { name: next, exact: true })).toBeFocused();

  // Brought back, there is no dismissed problem left to move on to.
  await problems.getByRole('button', { name: /^Show \d dismissed problem/ }).press('Enter');
  await problems
    .getByRole('button', { name: /^Restore:/ })
    .first()
    .press('Enter');
  await expect(problems.getByRole('button', { name: /^Restore:/ })).toHaveCount(0);
  await expect(buttons.first()).toBeFocused();
});

// Its problem had cleared, so the snooze was on no list: nothing said it was still
// keeping the next one off the bell, and nothing could lift it.
test('a snooze whose problem has cleared is still listed, and can be ended', async ({ page }) => {
  await withProblems(page, [ODD, SETTING_A]);
  const problems = await openProblems(page);
  await problems.getByRole('button', { name: 'Dismiss or snooze: the controller is odd' }).click();
  await page.getByRole('menuitem', { name: 'Snooze all like this for 4 hours' }).click();
  // While it hides something it is listed with what it hides.
  await expect(problems.getByRole('button', { name: /Show 1 dismissed problem/ })).toBeVisible();
  await expect(problems.getByRole('region', { name: /still running/ })).toHaveCount(0);

  await withProblems(page, [SETTING_A]);
  await openProblems(page);
  const running = problems.getByRole('region', { name: '1 snooze still running' });
  await expect(running.getByRole('listitem')).toContainText('Every controller.odd problem');
  await expect(running.getByRole('listitem')).toContainText(/ends in/);
  await running.getByRole('button', { name: 'End the snooze: controller.odd' }).click();
  await expect(running).toHaveCount(0);

  await withProblems(page, [ODD, SETTING_A]);
  await openProblems(page);
  await expect(problems).toContainText('the controller is odd');
});

// With the fleet clear, ending the first of several snoozes shut the drawer that
// lists the others.
test('ending a snooze leaves the drawer open when nothing else is active', async ({ page }) => {
  await withProblems(page, [ODD]);
  const problems = await openProblems(page);
  await problems.getByRole('button', { name: 'Dismiss or snooze: the controller is odd' }).click();
  await page.getByRole('menuitem', { name: 'Snooze all like this for 4 hours' }).click();

  await withProblems(page, []);
  await openProblems(page);
  await problems.getByRole('button', { name: 'End the snooze: controller.odd' }).click();
  await expect(problems.getByRole('region', { name: /still running/ })).toHaveCount(0);
  await expect(problems).toBeVisible();
});

// Nobody had a browser open when the fault cleared, so the list never lost it. The
// controller did see it, and says that this is another time.
test('a dismissed problem that cleared and came back is listed again', async ({ page }) => {
  const first = { ...ODD, key: 'controller.odd||||', raised_at: '2026-01-01T10:00:00Z' };
  await withProblems(page, [first, SETTING_A]);
  const problems = await openProblems(page);
  await problems.getByRole('button', { name: 'Dismiss or snooze: the controller is odd' }).click();
  await page.getByRole('menuitem', { name: 'Dismiss until resolved' }).click();
  await expect(problems).not.toContainText('the controller is odd');

  await withProblems(page, [first, SETTING_A]);
  await openProblems(page);
  await expect(problems.getByRole('button', { name: /Show 1 dismissed problem/ })).toBeVisible();

  await withProblems(page, [{ ...first, raised_at: '2026-01-08T10:00:00Z' }, SETTING_A]);
  await openProblems(page);
  await expect(problems).toContainText('the controller is odd');
});

test('dismissing the last problem closes the drawer', async ({ page }) => {
  const problems = await openProblems(page);

  // "Dismiss all until resolved" clears every active entry in one action, so
  // there is nothing left the drawer needs to keep the operator looking at.
  await problems.getByRole('button', { name: 'Dismiss all' }).click();
  await page.getByRole('menuitem', { name: 'Dismiss all until resolved' }).click();
  await expect(page.getByRole('dialog', { name: 'Problems' })).not.toBeVisible();
});

test('everything listed can be snoozed at once from the drawer, and comes back on its own', async ({
  page,
}) => {
  const problems = await openProblems(page);
  const before = await problems.getByRole('listitem').count();
  expect(before).toBeGreaterThan(1);
  await problems.getByRole('button', { name: 'Dismiss all' }).click();
  const menu = page.getByRole('menu');
  // How long, as each problem's own menu offers it, then outright.
  for (const label of ['15 minutes', '1 hour', '4 hours', '24 hours']) {
    await expect(menu.getByRole('menuitem', { name: `Snooze all for ${label}` })).toBeVisible();
  }
  await menu.getByRole('menuitem', { name: 'Snooze all for 1 hour' }).click();
  // Every one is put away, the drawer has nothing left to hold open, and the
  // Overview says what became of them.
  await expect(page.getByRole('dialog', { name: 'Problems' })).not.toBeVisible();
  await expect(page.getByText('No new fleet problems need your attention.')).toBeVisible();
  await expect(page.getByRole('button', { name: `${before} problems dismissed` })).toBeVisible();
  // Each is a snooze, not a dismissal: it carries its own end.
  await page.getByRole('button', { name: `${before} problems dismissed` }).click();
  const dismissed = page.getByRole('dialog', { name: 'Problems' });
  await dismissed.getByRole('button', { name: /dismissed problem/ }).click();
  await expect(dismissed.getByText(/back in/i).first()).toBeVisible();
});

// Everything went at a press with nothing said, and the one way back brought back
// what had been put away on purpose before it.
test('putting everything away says what went, and Undo brings back only that', async ({ page }) => {
  await withProblems(page, [ODD, SETTING_A, { ...SETTING_C, title: 'another setting is odd' }]);
  const problems = await openProblems(page);
  await problems.getByRole('button', { name: 'Dismiss or snooze: a setting is odd' }).click();
  await page.getByRole('menuitem', { name: 'Dismiss until resolved' }).click();
  await problems.getByRole('button', { name: 'Dismiss all' }).click();
  await page.getByRole('menuitem', { name: 'Dismiss all until resolved' }).click();
  await expect(problems).toHaveCount(0);

  const toast = page.locator('.toast');
  await expect(toast).toContainText('Dismissed 2 problems');
  // The error is named: it is the one that must not go unnoticed.
  await expect(toast).toContainText('1 error: the controller is odd. Hidden only for you.');
  await toast.getByRole('button', { name: 'Undo' }).click();

  await openProblems(page);
  await expect(problems.getByRole('button', { name: /^Dismiss or snooze:/ })).toHaveCount(2);
  await expect(problems.getByRole('button', { name: /Show 1 dismissed problem/ })).toBeVisible();
});

test('per-pool utilisation shows both pools and marks the one at its ceiling', async ({ page }) => {
  const pools = page.getByRole('region', { name: 'Pools' });
  await expect(pools).toBeVisible();
  await expect(pools.getByRole('link', { name: FIXTURE.linuxPool })).toBeVisible();
  await expect(pools.getByRole('link', { name: FIXTURE.armPool })).toBeVisible();

  const row = pools.getByRole('listitem').filter({ hasText: FIXTURE.linuxPool });
  // The floor and the ceiling are always on the row, so a full pool can be
  // told from a pool with room.
  await expect(row).toContainText('1–8 runners');

  // zoomies-demo-linux-x64 is seeded with eight live runners against a maximum of
  // eight and a job still queued for it: it cannot grow, and saying so is the
  // one thing this section exists for. It is asserted against the controller's
  // own numbers rather than against the fixture, because after about five
  // minutes the controller gives up on the two runners no agent ever collected
  // and the pool is then genuinely no longer at its ceiling. Either way the
  // page must agree with the server.
  const stats = await page.request.get('/api/v1/stats').then((response) => response.json());
  const pool = (stats.pools ?? []).find(
    (entry: { pool_name?: string }) => entry.pool_name === FIXTURE.linuxPool,
  );
  expect(pool, 'the controller knows this pool').toBeTruthy();
  const atCeiling = pool.max > 0 && pool.live >= pool.max && pool.queued > 0;

  if (atCeiling) {
    await expect(row).toContainText('At its ceiling');
    // Said again in the panel's own header, so it survives a glance.
    await expect(pools).toContainText('at the ceiling');
  } else {
    await expect(row).not.toContainText('At its ceiling');
  }
  // A card says its runners and its waiting work as a pair of facts, so the
  // one at its ceiling can say where the waiting work stands.
  await expect(row).toContainText(/Runners\s*\d+ of \d+/);
  await expect(row).toContainText(atCeiling ? /Waiting\s*\d+ and nowhere to run/ : /Waiting\s*\d+/);
});

test('the pool cards fit a phone with a long name and never widen the page', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 800 });
  const pools = page.getByRole('region', { name: 'Pools', exact: true });
  await expect(pools.getByRole('listitem').first()).toBeVisible();
  const [display, columns] = await pools
    .locator('ul')
    .first()
    .evaluate((el) => {
      const s = getComputedStyle(el);
      return [s.display, s.gridTemplateColumns.split(' ').length];
    });
  expect(display).toBe('grid');
  expect(columns).toBe(1);
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth - innerWidth),
  ).toBeLessThanOrEqual(0);
});

test('the events feed quotes the scheduler verbatim', async ({ page }) => {
  const feed = page.getByRole('region', { name: 'Recent events' });
  await expect(feed).toBeVisible();
  // Paraphrasing the one sentence that explains why a runner exists is how a
  // dashboard stops being trustworthy, so the reason string is matched as the
  // scheduler writes it.
  //
  // The newest three rather than the panel's whole length: the feed carries
  // every kind of news now, so a decision and a runner that failed compete for
  // the same dozen lines, and the seeded decisions older than an hour are
  // legitimately below the fold.
  const response = await page.request.get('/api/v1/scaling-events?limit=3');
  expect(response.ok()).toBe(true);
  const events = (await response.json()).items as Array<{ reason?: string }>;
  expect(events.length).toBeGreaterThan(0);
  for (const event of events) {
    expect(event.reason, "every scaling event carries the scheduler's sentence").toBeTruthy();
    await expect(feed).toContainText(event.reason!);
  }
  await expect(feed.getByRole('listitem').first()).toBeVisible();
});

test('the events feed carries the fleet’s other news, not only the scheduler’s', async ({
  page,
}) => {
  // The panel used to be the scheduler's decisions and nothing else, with how
  // the last jobs ended in a second list across the bottom of the page. Both
  // are this one list now: a job ending is news like anything else.
  //
  // Asserted with the decisions switched off, because a fleet that is scaling
  // writes a line every few minutes and the newest fifteen lines are the
  // panel's whole length: what is being tested is that the other kinds are
  // there at all, not where an hour-old job sits in a list that keeps moving.
  // That the switch works is the Events page's own test.
  await goto(page, '/settings/events', 'Event feed');
  await page.getByRole('switch', { name: 'Scaling decisions' }).click();
  await goto(page, '/', 'Overview');

  const feed = page.getByRole('region', { name: 'Recent events', exact: true });
  await expect(feed.getByRole('listitem').first()).toBeVisible();
  await expect(feed).not.toContainText('scaled zoomies-demo-');

  // The recent past is where "is CI broken?" gets answered, and it has to be
  // answered without a click: how the job ended, where it went wrong, and
  // whether the fleet or the workflow is to blame.
  await expect(feed, 'the jobs that went well are here too').toContainText('A job succeeded');
  await expect(feed).toContainText('A job failed');
  await expect(feed.getByText(/^at .+ · /).first(), 'a step failure names its step').toBeVisible();
  // And the line the outcomes panel carried: where it came from, and how long
  // it took. The shape rather than a particular repository and branch: the
  // seed hands those out by run, and which runs are among the newest fifteen
  // lines is the seed's business rather than this test's.
  await expect(feed.getByText(/ · acme\/[a-z]+ · [\w./-]+ · \d/).first()).toBeVisible();
  // The fleet owning up to its own failure: the runner died under the job, so
  // the failure is not the workflow's, and GitHub records both the same way.
  await expect(feed).toContainText(/A job.s runner stopped under it/);
});

test('an empty feed says when it is the operator’s own choices that emptied it', async ({
  page,
}) => {
  // The other half of the first-run spec's "blames no filter": here the fleet
  // has plenty to say and every kind is switched off, so the panel is empty
  // for exactly the reason it gives, and says how many lines it is holding
  // back so that "empty" and "silenced" cannot be mistaken for each other.
  await goto(page, '/settings/events', 'Event feed');
  const switches = page.getByRole('switch');
  const count = await switches.count();
  expect(count, 'the Events page lists the kinds').toBeGreaterThan(0);
  for (let i = 0; i < count; i++) {
    const kind = switches.nth(i);
    if (await kind.isChecked()) await kind.click();
  }
  await goto(page, '/', 'Overview');

  const feed = page.getByRole('region', { name: 'Recent events', exact: true });
  await expect(feed).toContainText('Nothing in the kinds you are watching');
  await expect(feed.getByRole('link', { name: 'Choose' })).toBeVisible();
  // Every kind, counted from the page rather than written down: how many a
  // release ships is not what this is about.
  await expect(feed).toContainText(
    new RegExp(
      `\\d+ events? (is|are) not shown, because ${count} kinds of event are switched off for this browser`,
    ),
  );
  await expect(feed).not.toContainText('Nothing has happened yet');
});

test('the events feed sits beside the pools and the running jobs, never under them', async ({
  page,
}) => {
  // A fleet with one pool and ten decisions used to show the pools, then a
  // screen of blank space, then the running jobs: the feed set the height of
  // the row it shared with the pools. Now the jobs share the pools' column
  // and the feed is cut to that column's height, scrolling inside itself for
  // the rest. A phone stacks the panels, so there is nothing to assert there.
  const viewport = page.viewportSize();
  test.skip((viewport?.width ?? 0) < 1180, 'the panels stack on a narrow screen');

  const pools = page.getByRole('region', { name: 'Pools', exact: true });
  const jobs = page.getByRole('region', { name: 'Active jobs', exact: true });
  const feed = page.getByRole('region', { name: 'Recent events', exact: true });
  // Both lists load after the page does; measure them full, not as skeletons.
  await expect(jobs.getByRole('listitem').first()).toBeVisible();
  await expect(feed.getByRole('listitem').first()).toBeVisible();

  const poolsBox = await pools.boundingBox();
  const jobsBox = await jobs.boundingBox();
  const feedBox = await feed.boundingBox();
  expect(poolsBox).not.toBeNull();
  expect(jobsBox).not.toBeNull();
  expect(feedBox).not.toBeNull();
  if (!poolsBox || !jobsBox || !feedBox) return;

  // The jobs are under the pools and beside the feed.
  expect(jobsBox.y, 'the jobs come after the pools').toBeGreaterThan(poolsBox.y + poolsBox.height);
  expect(jobsBox.x + jobsBox.width, "the jobs share the pools' column").toBeLessThanOrEqual(
    feedBox.x,
  );
  await feed.getByRole('button', { name: 'Show fewer events' }).click();
  await expect(feed.getByRole('listitem')).toHaveCount(3);
  await feed.getByRole('button', { name: 'Expand events' }).click();
  await expect.poll(() => feed.getByRole('listitem').count()).toBeGreaterThan(3);
  await feed.getByRole('listitem').last().scrollIntoViewIfNeeded();
});

test('refreshing the Overview leaves it saying exactly what it said', async ({ page }) => {
  // The gesture exists for the operator who wants to be sure, so the thing
  // worth protecting is that it is not how the page keeps up: a press must not
  // blank the tiles, re-run their skeletons, or change a single number that
  // the stream had already put there.
  const live = page.getByRole('link', { name: /^Live runners/ });
  await expect(live).toBeVisible();
  const before = await live.textContent();

  const refresh = page.getByRole('button', { name: 'Refresh' });
  await expect(refresh).toBeVisible();
  await refresh.click();

  // Nothing goes behind a skeleton on the way through: the last known truth
  // stays on screen while the reconcile is in flight.
  await expect(live).toBeVisible();
  await expect(refresh).not.toHaveAttribute('aria-busy', 'true');
  await expect(live).toHaveText(before ?? '');
});

/*
 * Whose jobs these are.
 *
 * GitHub reports every job in the repositories an installation covers, so an
 * organisation part-way through a migration -- or one that keeps a hosted or
 * vendor runner for a couple of workflows -- has jobs on this page that no
 * runner here has ever seen. The panels used to list them under "what the
 * fleet is running", which is a claim about somebody else's machine.
 */
test("the job panels are this fleet's work, and say so when they are not", async ({ page }) => {
  const active = page.getByRole('region', { name: 'Active jobs', exact: true });
  const feed = page.getByRole('region', { name: 'Recent events', exact: true });
  await expect(active.getByRole('listitem').first()).toBeVisible();

  // By default both panels are the fleet's own work: the fixture's two vendor
  // jobs, one running and one finished, are not on the page at all.
  await expect(page.getByRole('combobox', { name: 'Overview scope' })).toHaveValue('fleet');
  await expect(active).not.toContainText('blacksmith');
  await expect(
    feed,
    'the feed carries the finished ones, and holds to the same rule',
  ).not.toContainText('blacksmith');
  await expect(active.getByText('Elsewhere')).toHaveCount(0);

  // One switch, shared: flipping it on either panel widens both.
  await page.getByRole('combobox', { name: 'Overview scope' }).selectOption('all');

  await expect(active).toContainText('Wherever it is running');
  const vendor = active.getByRole('listitem').filter({ hasText: 'blacksmith' });
  await expect(vendor).toHaveCount(1);
  // And it is marked, because the row above it is this fleet's and looks the
  // same otherwise.
  await expect(vendor.getByText('Elsewhere')).toBeVisible();

  // The choice is the operator's, and it survives a reload.
  await page.reload();
  await expect(page.getByRole('heading', { name: 'Overview' })).toBeVisible();
  await expect(page.getByRole('combobox', { name: 'Overview scope' })).toHaveValue('all');
  await page.getByRole('combobox', { name: 'Overview scope' }).selectOption('fleet');
  await expect(page.getByRole('region', { name: 'Active jobs', exact: true })).not.toContainText(
    'blacksmith',
  );
});

test('a phone keeps refresh, arrange and the scope on one row', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 800 });
  await reload(page, 'Overview');

  const header = page.locator('header').filter({ has: page.getByRole('heading', { level: 1 }) });
  const refresh = header.getByRole('button', { name: 'Refresh' });
  const arrange = header.getByRole('button', { name: 'Arrange' });
  const scope = header.getByRole('combobox', { name: 'Overview scope' });

  const boxes = await Promise.all([
    refresh.boundingBox(),
    arrange.boundingBox(),
    scope.boundingBox(),
  ]);
  expect(boxes.every(Boolean)).toBe(true);
  const centres = boxes.map((box) => box!.y + box!.height / 2);
  expect(
    Math.max(...centres) - Math.min(...centres),
    'the three controls share one line instead of pushing the band down',
  ).toBeLessThan(6);

  // The tagline costs the first live figure its place above the fold.
  await expect(header.locator('.subtitle')).toBeHidden();
});

test('the subtitle names the window the figures actually cover', async ({ page }) => {
  // The page used to promise that "trends and waits cover the last hour". The
  // waits and the outcomes are computed over the controller's stats window, a
  // day by default, so the sentence described a figure the page was not
  // showing. It comes from the payload now, which is the only way it stays true
  // when the window is not the default.
  const stats = (await page.request.get('/api/v1/stats').then((r) => r.json())) as Record<
    string,
    unknown
  >;
  await page.route('**/api/v1/stats*', (route) =>
    route.fulfill({
      status: 200,
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ ...stats, window: '6h0m0s' }),
    }),
  );
  // And no stream, so the controller's own window cannot arrive and overwrite
  // the one under test a second later.
  await page.route('**/api/v1/events*', (route) =>
    route.fulfill({
      status: 200,
      headers: { 'content-type': 'text/event-stream', 'cache-control': 'no-store' },
      body: '',
    }),
  );

  await goto(page, '/', 'Overview');
  const subtitle = page.locator('.coverage');
  await expect(subtitle).toContainText('Waits and outcomes cover the last 6 hours');
});

/*
 * The activity matrix: a year of the fleet's days as one band of squares at
 * the top of the page. What it protects is that the band is data and not
 * decoration -- every square says its figures in words, the keyboard can
 * walk it, and selecting a day leads to that day's jobs -- and that it sits
 * above the numbers, where the operator asked for it.
 */
test('the activity matrix follows current work, and every square says what it holds', async ({
  page,
}) => {
  // Classic and Mission Control both put current work before history.
  await useClassic(page);
  await goto(page, '/', 'Overview');
  await yearOfDays(page);
  const matrix = page.getByRole('region', { name: 'Activity matrix', exact: true });
  await expect(matrix).toBeVisible();
  const grid = matrix.getByRole('grid');
  await expect(grid).toHaveAccessibleName(/weeks of this fleet's jobs, one square per day/);

  // Above the metric tiles, on every width.
  const tile = page.getByRole('link', { name: /^Queued jobs/ });
  const matrixBox = await matrix.boundingBox();
  const tileBox = await tile.boundingBox();
  expect(matrixBox).not.toBeNull();
  expect(tileBox).not.toBeNull();
  expect(matrixBox!.y, 'current figures come before history').toBeGreaterThan(tileBox!.y);

  // The seed's morning of jobs is in the newest squares. A square's
  // accessible name is the whole sentence the tooltip shows, so nothing
  // lives only in the tooltip.
  const squares = grid.getByRole('gridcell');
  expect(await squares.count()).toBeGreaterThan(7);
  const busy = grid.locator(
    '[role="gridcell"][data-kind="failing"], [role="gridcell"][data-kind="healthy"]',
  );
  await expect(busy.first()).toBeVisible();
  await expect(busy.last()).toHaveAttribute('aria-label', /\d+ jobs? finished.*succeeded.*failed/);

  // The header sums the squares on screen, and the seed has failures.
  await expect(matrix).toContainText(/\d+ jobs? finished/);
  await expect(matrix.locator('.badge')).toHaveText(/^\s*\d+ failed$/);

  // The band never widens the page: it is cut to the width it has.
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});

test('the matrix is one tab stop, walked with the arrow keys, with a tooltip on every square', async ({
  page,
}) => {
  await yearOfDays(page);
  const matrix = page.getByRole('region', { name: 'Activity matrix', exact: true });
  const grid = matrix.getByRole('grid');
  await expect(grid).toBeVisible();

  // Exactly one square is in the tab order, and it is the newest with jobs.
  const stop = grid.locator('[role="gridcell"][tabindex="0"]');
  await expect(stop).toHaveCount(1);
  await expect(stop).toHaveAttribute('aria-label', WITH_JOBS);

  // Reached the way the keyboard reaches it: a script's focus after a click is not
  // keyboard focus, and the card opens for the keyboard only.
  await stop.focus();
  await page.keyboard.press('Shift+Tab');
  await page.keyboard.press('Tab');
  await expect(stop).toBeFocused();
  const tip = page.locator('.bubble:popover-open');
  await expect(tip, 'focus opens the tooltip').toBeVisible();
  await expect(tip).toContainText(WITH_JOBS);
  await expect(tip).toContainText('Queued');
  await expect(tip).toContainText('Executing');

  // Left is the same weekday a week earlier; the tooltip follows the focus.
  const before = await stop.getAttribute('aria-label');
  await page.keyboard.press('ArrowLeft');
  const focused = grid.locator('[role="gridcell"]:focus');
  await expect(focused).toHaveCount(1);
  expect(await focused.getAttribute('aria-label')).not.toBe(before);
  await expect(page.locator('.bubble:popover-open')).toContainText(
    (await focused.getAttribute('aria-label'))!.split('.')[0]!,
  );
  // And back, so the rest of the test is about today.
  await page.keyboard.press('ArrowRight');
  await expect(grid.locator('[role="gridcell"]:focus')).toHaveAttribute('aria-label', before!);

  // Escape lets go of the tooltip and nothing else: the page is still here.
  await page.keyboard.press('Escape');
  await expect(page.locator('.bubble:popover-open')).toHaveCount(0);
  await expect(page.getByRole('heading', { name: 'Overview' })).toBeVisible();
});

test('selecting a day opens its hours and leads to its jobs', async ({ page }) => {
  await yearOfDays(page);
  const matrix = page.getByRole('region', { name: 'Activity matrix', exact: true });
  const grid = matrix.getByRole('grid');
  // The newest day that finished something and failed some of it, which is
  // what every assertion below needs: the outcome split, the hour-by-hour
  // summary and the "Failed jobs" link are all rendered from completions. It
  // is the tab stop itself for all but the twenty minutes after midnight --
  // in those the newest day is all queue, the demo fleet's most recent
  // finished job having landed on yesterday -- so a day picked by the clock
  // rather than by its contents would make this test a nightly flake.
  const failing = grid.locator('[role="gridcell"][data-kind="failing"]');
  await expect(failing.first()).toBeAttached();
  const newest = await failing.evaluateAll((cells) =>
    Math.max(...cells.map((c) => Number(c.getAttribute('data-index')))),
  );
  const day = grid.locator(`[role="gridcell"][data-index="${newest}"]`);
  await expect(day).toHaveAttribute('aria-label', WITH_JOBS);

  await day.click();
  await expect(day).toHaveAttribute('aria-selected', 'true');
  const detail = matrix.getByRole('region', { name: 'Selected day' });
  await expect(detail).toBeVisible();
  await expect(detail).toContainText(WITH_JOBS);
  await expect(detail).toContainText('Succeeded');
  await expect(detail).toContainText('Failed');

  // The hour-by-hour breakdown is fetched on demand and described in words.
  const hours = detail.getByRole('img', { name: /^Hour by hour:/ });
  await expect(hours).toBeVisible();
  // The clock is the browser's own, so it may carry a meridiem.
  await expect(hours).toHaveAccessibleName(/busiest at \d\d:\d\d( [AP]M)? with \d+ finished/);

  // The links are cut to the day, and the Jobs page honours them.
  const jobs = detail.getByRole('link', { name: 'Jobs that day' });
  await expect(jobs).toHaveAttribute(
    'href',
    /^\/jobs\?since=\d{4}-\d\d-\d\d&until=\d{4}-\d\d-\d\d$/,
  );
  await expect(detail.getByRole('link', { name: 'Failed jobs' })).toHaveAttribute(
    'href',
    /^\/jobs\?failed=true&since=/,
  );
  await expect(detail.getByRole('link', { name: 'Usage report for the day' })).toHaveAttribute(
    'href',
    /^\/usage\?since=\d{4}-\d\d-\d\d&until=\d{4}-\d\d-\d\d$/,
  );

  // Selecting the same square again lets go of it.
  await day.click();
  await expect(day).toHaveAttribute('aria-selected', 'false');
  await expect(matrix.getByRole('region', { name: 'Selected day' })).toHaveCount(0);

  await day.click();
  await jobs.click();
  await expect(page.getByRole('heading', { name: 'Jobs', level: 1 })).toBeVisible();
  await expect(page.locator('tbody tr[data-row]').first()).toBeVisible();
  await expect(page).toHaveURL(/since=/);
});

test('the matrix can be coloured by a different figure', async ({ page }) => {
  const matrix = page.getByRole('region', { name: 'Activity matrix', exact: true });
  // The demo fleet's jobs are written once, when the controller starts, over
  // the six hours before it. A suite that starts before midnight and gets here
  // after it finds today's squares empty of anything queued, so this asks for
  // a window that holds those hours whatever the clock says. The test is about
  // colouring, not about today.
  const week = matrix
    .getByRole('group', { name: 'Range' })
    .getByRole('button', { name: 'The last 7 days, by the hour' });
  await week.click();
  await expect(week).toHaveAttribute('aria-pressed', 'true');
  await expect(matrix.getByRole('grid').getByRole('gridcell')).toHaveCount(7 * 24);
  await expect(matrix).toContainText('Failures, few');

  const colour = matrix.getByLabel('Colour the matrix by');
  await colour.selectOption('queue');
  await expect(matrix.locator('.matrix')).toHaveAttribute('data-mode', 'queue');
  await expect(matrix).toContainText('Fewer queued');
  await expect(matrix).not.toContainText('Failures, few');
  // The squares are the same squares, now saying how many were queued.
  await expect(
    matrix.locator('[role="gridcell"][data-tone="pending"][data-kind="active"]').first(),
  ).toBeVisible();

  await colour.selectOption('runtime');
  await expect(matrix).toContainText('runner time');
  await expect(
    matrix.locator('[role="gridcell"][data-tone="busy"][data-kind="active"]').first(),
  ).toBeVisible();
});

test('the matrix has quick ranges, and remembers the one chosen', async ({ page }) => {
  const matrix = page.getByRole('region', { name: 'Activity matrix', exact: true });
  const ranges = matrix.getByRole('group', { name: 'Range' });
  // Today alone, until an operator asks for more: one row of twenty-four.
  await expect(ranges.getByRole('button', { name: 'Today, by the hour' })).toHaveAttribute(
    'aria-pressed',
    'true',
  );
  const grid = matrix.getByRole('grid');
  await expect(grid.getByRole('gridcell')).toHaveCount(24);

  // A week by the hour: seven rows of twenty-four squares, the newest one
  // with jobs being the tab stop, and a square is an hour.
  await ranges.getByRole('button', { name: 'The last 7 days, by the hour' }).click();
  await expect(grid).toHaveAccessibleName(/^7 days of this fleet's jobs, one square per hour$/);
  await expect(grid.getByRole('gridcell')).toHaveCount(7 * 24);
  // The newest hour with anything in it may be one where jobs are still
  // queued and nothing has finished yet; either way it is an hour.
  await expect(grid.locator('[role="gridcell"][tabindex="0"]')).toHaveAttribute(
    'aria-label',
    /, \d\d?:\d\d( [AP]M)? to \d\d?:\d\d( [AP]M)?\. \d+ jobs? (finished|queued)/,
  );

  // The choice is the operator's, and survives a reload.
  await page.reload();
  await expect(page.getByRole('heading', { name: 'Overview' })).toBeVisible();
  const again = page.getByRole('region', { name: 'Activity matrix', exact: true });
  await expect(again.getByRole('button', { name: 'The last 7 days, by the hour' })).toHaveAttribute(
    'aria-pressed',
    'true',
  );
  await expect(again.getByRole('grid').getByRole('gridcell')).toHaveCount(7 * 24);
});

/**
 * The band spends its width.
 *
 * What this protects is the thing an operator sees before they read anything:
 * a band with a stub of squares at the left, a field of white, and the key
 * pushed against the right edge. The grid takes the width it can use and the
 * figures take the rest, so there is no gap between them to explain -- and on
 * a phone that holds too, which is the half of it that was once missing: a
 * week of hours squeezed into ten-pixel squares filled half the screen and
 * left the other half white, whatever the phone was.
 */
test('the matrix spends the width on squares and figures, with the key beneath', async ({
  page,
}) => {
  const matrix = page.getByRole('region', { name: 'Activity matrix', exact: true });
  const band = matrix.locator('.band');
  // The grid itself, not the frame around it: the frame filled the band before
  // any of this, and the squares inside it were the stub.
  const grid = matrix.getByRole('grid');
  const aside = matrix.locator('.aside');
  const key = matrix.locator('.legend');

  // The figures are what the squares on screen come to, so an operator reads
  // the window without hovering every square in it. Read off the week rather
  // than today: the demo fleet's most recent finished job landed twenty
  // minutes before it was seeded, so a suite started in the twenty minutes
  // after midnight has a today with nothing finished in it, and the aside
  // says so instead -- correctly, and for the rest of the run, because no
  // demo job ever completes. The week always has the morning's work in it.
  await matrix
    .getByRole('group', { name: 'Range' })
    .getByRole('button', { name: 'The last 7 days, by the hour' })
    .click();
  await expect(grid).toBeVisible();
  await expect(aside).toContainText('Failure rate');
  await expect(aside).toContainText('Busiest hour');
  await expect(aside).toContainText(/\d[\d,]* jobs? finished/);

  const viewport = page.viewportSize();
  if ((viewport?.width ?? 0) < 900) {
    /*
      A phone is too narrow for both, so one of the two gives way -- and which
      one is the grid's to decide. A week of hours would use every pixel of the
      band, so it takes it and the figures go underneath, and so does a month,
      now that its days are six squares each rather than five week columns of
      one. A few weeks of whole days -- the Usage page's shape -- would stop
      short, and there the figures stay beside it rather than leaving the
      band's own width white. Either way the page never widens.
    */
    for (const [range, spends] of [
      ['The last 7 days, by the hour', true],
      ['The last 30 days', true],
    ] as const) {
      await matrix
        .getByRole('group', { name: 'Range' })
        .getByRole('button', { name: range })
        .click();
      await expect(grid).toBeVisible();
      const [bandBox, gridBox, asideBox] = await Promise.all([
        band.boundingBox(),
        grid.boundingBox(),
        aside.boundingBox(),
      ]);
      if (spends) {
        expect(gridBox!.width, `${range}: the squares take the band`).toBeGreaterThan(
          bandBox!.width - 16,
        );
        expect(asideBox!.y, `${range}: the figures are under them`).toBeGreaterThan(gridBox!.y);
      } else {
        expect(asideBox!.x, `${range}: the figures are beside the squares`).toBeGreaterThan(
          gridBox!.x + gridBox!.width - 1,
        );
        expect(
          gridBox!.width + asideBox!.width,
          `${range}: and the two of them are the band`,
        ).toBeGreaterThan(bandBox!.width - 32);
      }
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
        true,
      );
    }
    return;
  }

  // A day of hours has more columns than rows, so its squares grow into the
  // room, and so does a month of days cut into squares. Nothing is left over:
  // the two of them, and the one gap between, are the band.
  for (const range of ['Today, by the hour', 'The last 30 days', 'The last 90 days']) {
    await matrix.getByRole('group', { name: 'Range' }).getByRole('button', { name: range }).click();
    await expect(grid).toBeVisible();
    const [bandBox, gridBox, asideBox, keyBox] = await Promise.all([
      band.boundingBox(),
      grid.boundingBox(),
      aside.boundingBox(),
      key.boundingBox(),
    ]);
    const spent = gridBox!.width + asideBox!.width;
    expect(spent, `${range}: the squares and the figures fill the band`).toBeGreaterThan(
      bandBox!.width - 48,
    );
    // The key explains the squares, so it runs under them rather than sitting
    // in a column of its own with the white space in front of it.
    expect(keyBox!.y, `${range}: the key is beneath`).toBeGreaterThanOrEqual(
      gridBox!.y + gridBox!.height - 1,
    );
    expect(keyBox!.x, `${range}: the key starts under the grid`).toBeLessThan(gridBox!.x + 8);
  }
});

/**
 * The longer ranges fill the band with squares.
 *
 * A month of whole days was five week columns in the corner of a band with
 * the rest of it white, and a year was cut to fit a phone -- six months of it,
 * under a button that says a year. A month and a quarter now cut every day
 * into squares, and every range is drawn whole with its square sized to the
 * width, so what the button names is what is on screen.
 */
test('a month and a quarter cut their days into squares, and a year is twelve months', async ({
  page,
}) => {
  const matrix = page.getByRole('region', { name: 'Activity matrix', exact: true });
  const ranges = matrix.getByRole('group', { name: 'Range' });
  const grid = matrix.getByRole('grid');
  const frame = matrix.locator('.frame');

  for (const [range, name, squares] of [
    [
      'The last 30 days, in four-hour squares',
      /^\d weeks of this fleet's jobs, one square per 4 hours$/,
      30 * 6,
    ],
    [
      'The last 90 days, in eight-hour squares',
      /^\d+ weeks of this fleet's jobs, one square per 8 hours$/,
      90 * 3,
    ],
    ['The last year', /^52 weeks of this fleet's jobs, one square per day$/, null],
  ] as const) {
    await ranges.getByRole('button', { name: range }).click();
    await expect(grid).toHaveAccessibleName(name);
    if (squares !== null) await expect(grid.getByRole('gridcell')).toHaveCount(squares);
    // Every square of it on screen, on every width: the frame does not
    // scroll to reach the newest, and the page does not widen.
    const fits = await frame.evaluate((el) => el.scrollWidth <= el.clientWidth + 1);
    expect(fits, `${range}: the whole window fits the band`).toBe(true);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
      true,
    );
  }

  // Selecting a slice of a day opens that day's hours, and says what it is.
  await ranges.getByRole('button', { name: 'The last 30 days, in four-hour squares' }).click();
  const stop = grid.locator('[role="gridcell"][tabindex="0"]');
  await expect(stop).toHaveAttribute(
    'aria-label',
    /^\w+,? .+, \d\d?:\d\d( [AP]M)? to \d\d?:\d\d( [AP]M)?\. \d+ jobs? (finished|queued)/,
  );
  await stop.click();
  const detail = matrix.getByRole('region', { name: 'Selected hours' });
  await expect(detail).toBeVisible();
  await expect(detail.getByRole('img', { name: /^Hour by hour:/ })).toBeVisible();
  await expect(detail.getByRole('link', { name: 'Jobs that day' })).toBeVisible();
});

// The setup checklist decides whether this fleet has run a job from the
// fleet's own counters. Until those arrive "no jobs yet" is unknown, not true:
// shown in that gap, the checklist counted as seen, and a fleet with a day of
// finished jobs was then congratulated on its first one -- a banner that also
// pushed the problems line off the first screen.
test('a fleet that has run jobs is never announced its first one while its counters load', async ({
  page,
}) => {
  await page.evaluate(() => localStorage.clear());
  await page.route('**/api/v1/stats*', async (route) => {
    await new Promise((resolve) => setTimeout(resolve, 2_000));
    await route.continue();
  });
  const counters = page.waitForResponse((response) => response.url().includes('/api/v1/stats'));
  await page.reload();
  await expect(page.getByRole('heading', { level: 1, name: 'Overview' })).toBeVisible();
  await counters;
  // Once the counters have landed, whatever they would trigger has a moment
  // to render; the banner fetches its job before it shows.
  await page.waitForTimeout(1_500);
  await expect(page.getByRole('heading', { name: /^Your first job/ })).toHaveCount(0);
  // The checklist itself, by what it is. This used to look for the words its
  // opening line starts with ("No ", "One step "), and "No " is also how the
  // activity matrix opens when no job finished today. That is true of this fleet
  // when the suite starts within twenty minutes of midnight UTC: the newest job
  // it is seeded with finished twenty minutes before the start, which is then
  // yesterday. CI failed on exactly that, on the test and on its retry.
  await expect(page.getByRole('region', { name: 'Finish setting up' })).toHaveCount(0);
});

/*
 * The question GitHub cannot answer, on the page an operator leaves open:
 * which failures has anybody read. The panel lists the failures from the last
 * week that nobody has acknowledged and no later attempt has replaced, its
 * header carries the whole count rather than the two rows it shows (SHOWN in
 * RecentFailures.svelte), and a row opens the job's own drawer where the same
 * decision can be taken and taken back.
 */
test('recent failures says which failures nobody has read, and links to the rest', async ({
  page,
}) => {
  const failures = page.getByRole('region', { name: 'Recent failures', exact: true });
  await expect(failures).toBeVisible();
  // The disclosure counts jobs across all runs.
  const count = page.locator('#failures > summary > .title');
  await expect(count).toBeVisible();
  const rows = failures.getByRole('listitem');
  await expect(rows.first()).toBeVisible();

  // A row is a job, not a page away: it opens the failure's own drawer.
  await rows
    .first()
    .getByRole('button', { name: /^Inspect/ })
    .click();
  const drawer = page.getByRole('dialog');
  await expect(drawer).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(drawer).toBeHidden();

  // The panel's own action and the toast's undo: the fastest way to clear a
  // failure that has been read, from the page the operator is already on.
  const before = await count.textContent();
  await rows.first().getByRole('button', { name: 'Mark this failure as known' }).click();
  await expect(count).not.toHaveText(before ?? '');
  await page.getByRole('button', { name: 'Undo' }).click();
  await expect(count).toHaveText(before ?? '');

  // What does not fit is one link away, carrying the same question with it.
  const total = Number((await count.textContent())?.match(/\d+/)?.[0] ?? '0');
  const more = page.locator('#failures').getByRole('link', { name: 'View all' });
  if (total > (await rows.count())) {
    await expect(more).toBeVisible();
    await more.click();
    await expect(page).toHaveURL(/[?&]attention=true/);
    await expect(
      page.getByRole('button', { name: 'Needs attention', exact: true }),
    ).toHaveAttribute('aria-pressed', 'true');
  } else {
    await expect(more).toHaveCount(0);
  }
});

/*
 * The link under the panel is the rest of what the panel counted, so it has to
 * lead to the same scope. The Jobs page lists this fleet's own jobs unless it is
 * told otherwise, and the panel's switch is the same preference the tiles use:
 * with other runners on, the count includes failures elsewhere and a bare link
 * lands on a list that is shorter than the number it was reached from.
 */
test("the failures panel's link to the rest keeps the scope the panel counted", async ({
  page,
}) => {
  const more = page.locator('#failures').getByRole('link', { name: 'View all' });
  await expect(more, 'the fixture has more failures than the panel shows').toBeVisible();
  await expect(more).toHaveAttribute('href', '/jobs?attention=true');

  const header = page.locator('header').filter({ has: page.getByRole('heading', { level: 1 }) });
  const toggle = header.getByRole('combobox', { name: 'Overview scope' });
  await toggle.selectOption('all');
  await expect(toggle).toHaveValue('all');
  await expect(more).toHaveAttribute('href', '/jobs?attention=true&all=true');

  await more.click();
  await expect(page).toHaveURL(/[?&]attention=true/);
  await expect(page).toHaveURL(/[?&]all=true/);
});

// The line shown when nothing is owed links to the history, and it says nothing
// is waiting "wherever they ran" only when the switch is on. A bare link would
// land on the fleet's own failed jobs, a shorter list than the claim it was
// reached from, the same way the link under a full panel would.
test("the one-line failures panel's link to the failed view keeps the scope", async ({ page }) => {
  await page.route(/\/api\/v1\/jobs\?.*attention=true/, async (route) => {
    const read = await readThrough(route);
    if (!read) return;
    const { response, body } = read;
    await route.fulfill({ response, json: { ...body, items: [], total: 0 } });
  });
  await reload(page, 'Overview');

  const failures = page.getByRole('region', { name: 'Recent failures', exact: true });
  const history = failures.getByRole('link', { name: 'Failed view' });
  await expect(history).toHaveAttribute('href', '/jobs?failed=true');

  const header = page.locator('header').filter({ has: page.getByRole('heading', { level: 1 }) });
  const toggle = header.getByRole('combobox', { name: 'Overview scope' });
  await toggle.selectOption('all');
  await expect(toggle).toHaveValue('all');
  await expect(history).toHaveAttribute('href', '/jobs?failed=true&all=true');
});

// Marking a failure as known takes its row off the list, and the button that was
// pressed goes with it. Keyboard focus fell to the top of the document, so
// working down the list meant tabbing back to where you had been after every row.
test('marking a failure as known moves focus to the failure that takes its place', async ({
  page,
}) => {
  const failures = page.getByRole('region', { name: 'Recent failures', exact: true });
  const rows = failures.getByRole('listitem');
  const count = page.locator('#failures > summary > .title');
  await expect(rows).toHaveCount(2);
  const before = await count.textContent();
  const next = await rows
    .nth(1)
    .getByRole('button', { name: /^Inspect/ })
    .getAttribute('aria-label');

  await rows.first().getByRole('button', { name: 'Mark this failure as known' }).click();

  const inspect = rows.first().getByRole('button', { name: /^Inspect/ });
  await expect(inspect).toHaveAttribute('aria-label', next ?? '');
  await expect(inspect).toBeFocused();

  // Put it back, so the fleet the other specs share is as this one found it.
  await page.getByRole('button', { name: 'Undo' }).click();
  await expect(count).toHaveText(before ?? '');
});

// With no failure left to take the row's place, focus has nowhere on the panel to
// go, and the page heading is where the app puts it after any other change of
// place. The fleet is given one failure and the requests that mark it as known
// are answered here, so the fixture the other specs share is not touched.
test('marking the only failure as known moves focus to the page heading', async ({ page }) => {
  let acknowledged = false;
  await page.route(/\/api\/v1\/jobs\?.*attention=true/, async (route) => {
    const read = await readThrough(route);
    if (!read) return;
    const { response, body } = read;
    const items = acknowledged ? [] : (body.items ?? []).slice(0, 1);
    await route.fulfill({ response, json: { ...body, items, total: items.length } });
  });
  await page.route(/\/api\/v1\/jobs\/[^/]+\/acknowledge$/, (route) => {
    acknowledged = route.request().method() === 'POST';
    return route.fulfill({ json: {} });
  });
  await reload(page, 'Overview');

  const failures = page.getByRole('region', { name: 'Recent failures', exact: true });
  const rows = failures.getByRole('listitem');
  await expect(rows).toHaveCount(1);
  await rows.first().getByRole('button', { name: 'Mark this failure as known' }).click();

  await expect(failures.getByText('No failure is waiting on you')).toBeVisible();
  await expect(page.getByRole('heading', { level: 1, name: 'Overview' })).toBeFocused();
});

// A failure can need a person even when Eli cannot repair its trigger.
test('the overview keeps failed push and scheduled runs in its attention inbox', async ({
  page,
}) => {
  await page.route('**/api/v1/events*', (route) => route.abort('connectionfailed'));
  await page.route(/\/api\/v1\/jobs\?.*attention=true/, async (route) => {
    const read = await readThrough(route);
    if (!read) return;
    const { response, body } = read;
    const seed = body.items?.[0];
    expect(seed, 'the fixture supplies a failed job').toBeTruthy();
    const repairOnly = new URL(route.request().url()).searchParams.get('eli_repairable') === 'true';
    const items = repairOnly
      ? []
      : [
          {
            ...seed,
            id: 'job_push_failure',
            github_run_id: 100,
            job_name: 'Failed push build',
            run_event: 'push',
          },
          {
            ...seed,
            id: 'job_schedule_failure',
            github_run_id: 101,
            job_name: 'Failed scheduled build',
            run_event: 'schedule',
          },
        ];
    await route.fulfill({ response, json: { ...body, items, total: items.length } });
  });
  await reload(page, 'Overview');
  const failures = page.getByRole('region', { name: 'Recent failures', exact: true });
  await expect(failures.getByRole('button', { name: 'Inspect Failed push build' })).toBeVisible();
  await expect(
    failures.getByRole('button', { name: 'Inspect Failed scheduled build' }),
  ).toBeVisible();
  await expect(failures.getByText('No failure is waiting on you.')).toHaveCount(0);
  await expect(failures.getByRole('link', { name: 'Review with Eli' })).toHaveCount(0);
});

// The body under the band is one grid drawn from the list of panels, in its
// order, so a later change can save another order and hide some; on a phone
// it is one column in that same order.
test('the body is drawn from the registry, in its order, and one column on a phone', async ({
  page,
}) => {
  const order = await page
    .locator('[data-panel]')
    .evaluateAll((nodes) => nodes.map((n) => n.getAttribute('data-panel')));
  expect(order).toEqual([
    'attention',
    'pools',
    'failures',
    'jobs',
    'events',
    'history',
    'diagnostics',
  ]);
  await page.setViewportSize({ width: 375, height: 800 });
  const columns = await page
    .locator('.panels')
    .evaluate((el) => getComputedStyle(el).gridTemplateColumns.split(' ').length);
  expect(columns).toBe(1);
});

// The compact mark before an event is in the tone of the news, with the icon
// inside it: the shape and the icon both say what kind it is, never the
// colour alone.
test("an event's mark is compact and in its tone, with the icon inside it", async ({ page }) => {
  const feed = page.getByRole('region', { name: 'Recent events', exact: true });
  const mark = feed.getByRole('listitem').first().locator('.mark');
  await expect(mark).toBeVisible();
  const [radius, small, border] = await mark.evaluate((el) => {
    const s = getComputedStyle(el);
    return [
      s.borderTopLeftRadius,
      getComputedStyle(document.documentElement).getPropertyValue('--z-radius-sm').trim(),
      s.borderTopWidth,
    ];
  });
  expect(radius).toBe(small);
  expect(border).toBe('1px');
  await expect(mark.locator('svg')).toHaveCount(1);
});

/** The attention card drawn over problems this test chooses, with the stream away. */
async function withProblems(page: Page, items: Record<string, unknown>[]): Promise<void> {
  await page.route('**/api/v1/events*', (route) => route.abort('connectionfailed'));
  // The problems alone: the dismissals and the auto-applied changes live under
  // the same prefix and keep answering for themselves.
  await page.route(/\/api\/v1\/problems$/, (route) => route.fulfill({ json: { ok: true, items } }));
  await reload(page, 'Overview');
}

const ODD = {
  code: 'controller.odd',
  severity: 'error',
  title: 'the controller is odd',
  fix: 'restart it',
  audience: 'fleet',
};
const SETTING_A = {
  code: 'config.odd',
  severity: 'warning',
  setting: 'a.b',
  title: 'a setting is odd',
  fix: 'change it',
  audience: 'fleet',
};
const SETTING_C = { ...SETTING_A, setting: 'c.d' };
/** Of a kind of its own: a third like the two above would be folded in with them. */
const SETTING_E = { ...SETTING_A, code: 'config.strange', setting: 'e.f' };

// Two problems can share a code and a title and differ only in the setting they
// name, and a problem can be about something with no page of its own: the card
// draws both without a row going missing or an Open link going nowhere.
test('a problem with no page has no Open link, and the card names its way into the drawer', async ({
  page,
}) => {
  test.skip((page.viewportSize()?.width ?? 0) < 769, 'a phone keeps the summary line');
  await withProblems(page, [ODD, SETTING_A, SETTING_C]);
  const card = page.getByRole('region', { name: 'Needs attention', exact: true });
  const rows = card.getByRole('listitem');
  await expect(rows).toHaveCount(3);
  await expect(rows.first()).toContainText('the controller is odd');
  await expect(rows.first().getByRole('link', { name: /^Open/ })).toHaveCount(0);
  await expect(card.getByRole('link', { name: /^Open the setting/ })).toHaveCount(2);
  await expect(
    page.locator('#attention').getByRole('button', { name: 'Open the drawer' }),
  ).toBeVisible();
});

test('a fourth problem is left to the drawer, and none at all is one quiet line', async ({
  page,
}) => {
  test.skip((page.viewportSize()?.width ?? 0) < 769, 'a phone keeps the summary line');
  await withProblems(page, [ODD, SETTING_A, SETTING_C, SETTING_E]);
  const card = page.getByRole('region', { name: 'Needs attention', exact: true });
  await expect(card.getByRole('listitem')).toHaveCount(3);
  await withProblems(page, []);
  await expect(page.getByRole('region', { name: 'Needs attention', exact: true })).toHaveCount(0);
  await expect(page.getByText('No fleet problems need your attention.')).toBeVisible();
});

// The card is shut by default and its header carries the counts and the worst
// problem by name, so the page says what is wrong before anything is opened;
// a dismissal made on a row means what it means in the drawer, and the row
// goes where the drawer lists the dismissed.
test('the card opens shut with its counts and the worst problem in its header', async ({
  page,
}) => {
  test.skip((page.viewportSize()?.width ?? 0) < 769, 'a phone keeps the summary line');
  // Once, not on every load: the setup above opens the card for the other
  // tests, and this one is about what a browser with no choice made sees.
  await page.addInitScript(() => {
    if (sessionStorage.getItem('attention-spec-reset')) return;
    sessionStorage.setItem('attention-spec-reset', '1');
    localStorage.removeItem('zoomies.overview.attention.open');
  });
  await withProblems(page, [ODD, SETTING_A, SETTING_C, SETTING_E]);
  const disclosure = page.locator('#attention');
  await expect(disclosure).not.toHaveAttribute('open');
  const header = disclosure.locator('> summary');
  await expect(header).toContainText('Needs attention');
  await expect(header).toContainText('1 error and 3 warnings · the controller is odd');
  // It names one of the four, so a count of "more" beside it read as another sum.
  await expect(header).not.toContainText('more');
  // The way to the rest is in the header, so it is there shut or open, and
  // pressing it opens the drawer rather than the card.
  await header.getByRole('button', { name: 'Open the drawer' }).click();
  await expect(page.getByRole('dialog', { name: 'Problems' })).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(disclosure).not.toHaveAttribute('open');
  // The sentence is cut short at the edge for the pointer, which has the
  // bubble; a header reached from the keyboard lets it wrap instead, so the
  // whole of it can be read without a pointer.
  await header.focus();
  await page.keyboard.press('Shift+Tab');
  await page.keyboard.press('Tab');
  await expect(header).toBeFocused();
  expect(await header.locator('.context').evaluate((el) => getComputedStyle(el).whiteSpace)).toBe(
    'normal',
  );
  // The rows are behind the header until it is pressed.
  await expect(page.getByRole('region', { name: 'Needs attention', exact: true })).toBeHidden();
  await header.getByText('Needs attention').click();
  await expect(disclosure).toHaveAttribute('open');
  const card = page.getByRole('region', { name: 'Needs attention', exact: true });
  await expect(card.getByRole('listitem')).toHaveCount(3);
  // The choice is kept where the other sections keep theirs, a moment after the
  // card opens: the browser says that it has been toggled in a task of its own.
  await expect
    .poll(() => page.evaluate(() => localStorage.getItem('zoomies.overview.attention.open')))
    .toBe('true');
});

test("a row can be dismissed or snoozed from the card, and is then the drawer's dismissed one", async ({
  page,
}) => {
  test.skip((page.viewportSize()?.width ?? 0) < 769, 'a phone keeps the summary line');
  await withProblems(page, [ODD, SETTING_A, SETTING_C]);
  const card = page.getByRole('region', { name: 'Needs attention', exact: true });
  const rows = card.getByRole('listitem');
  await expect(rows).toHaveCount(3);
  // The menu is the drawer's: how long, then indefinitely.
  await card.getByRole('button', { name: 'Dismiss or snooze: the controller is odd' }).click();
  const menu = page.getByRole('menu');
  await expect(menu.getByRole('menuitem', { name: 'Snooze for 15 minutes' })).toBeVisible();
  await expect(
    menu.getByRole('menuitem', { name: 'Snooze all like this for 24 hours' }),
  ).toBeVisible();
  await menu.getByRole('menuitem', { name: 'Dismiss until resolved' }).click();
  // The row has gone, the header's counts follow, and the drawer lists it as dismissed.
  await expect(rows).toHaveCount(2);
  await expect(card).not.toContainText('the controller is odd');
  await expect(page.locator('#attention > summary')).toContainText('2 warnings · a setting is odd');
  await page.locator('#attention').getByRole('button', { name: 'Open the drawer' }).click();
  const drawer = page.getByRole('dialog', { name: 'Problems' });
  await expect(drawer).toContainText('1 dismissed problem');
  await page.keyboard.press('Escape');
  // Snoozing the last two leaves nothing: the card gives way to the quiet line.
  for (const title of ['a setting is odd', 'a setting is odd']) {
    await card
      .getByRole('button', { name: `Dismiss or snooze: ${title}` })
      .first()
      .click();
    await page.getByRole('menu').getByRole('menuitem', { name: 'Snooze for 1 hour' }).click();
  }
  await expect(page.getByRole('region', { name: 'Needs attention', exact: true })).toHaveCount(0);
  await expect(page.getByText('No new fleet problems need your attention.')).toBeVisible();
  await expect(page.getByRole('button', { name: '3 problems dismissed' })).toBeVisible();
});

test('the card puts everything on it away from its header, without opening or closing it', async ({
  page,
}) => {
  test.skip((page.viewportSize()?.width ?? 0) < 769, 'a phone keeps the summary line');
  await withProblems(page, [ODD, SETTING_A, SETTING_C, SETTING_E]);
  const disclosure = page.locator('#attention');
  const header = disclosure.locator('> summary');
  const wasOpen = await disclosure.evaluate((d: HTMLDetailsElement) => d.open);
  await header.getByRole('button', { name: 'Dismiss all' }).click();
  // The same menu as the drawer's header, and pressing it did not toggle the card.
  const menu = page.getByRole('menu');
  await expect(menu.getByRole('menuitem', { name: 'Snooze all for 15 minutes' })).toBeVisible();
  await expect(menu.getByRole('menuitem', { name: 'Dismiss all until resolved' })).toBeVisible();
  expect(await disclosure.evaluate((d: HTMLDetailsElement) => d.open)).toBe(wasOpen);
  await menu.getByRole('menuitem', { name: 'Snooze all for 4 hours' }).click();
  // All four, though the card shows three: it is everything listed.
  await expect(page.getByRole('region', { name: 'Needs attention', exact: true })).toHaveCount(0);
  await expect(page.getByText('No new fleet problems need your attention.')).toBeVisible();
  await expect(page.getByRole('button', { name: '4 problems dismissed' })).toBeVisible();
});

// The button pressed goes with its row, or with the whole card, and the focus with it.
test('the card keeps the keyboard when it puts something away', async ({ page }) => {
  test.skip((page.viewportSize()?.width ?? 0) < 769, 'a phone keeps the summary line');
  await withProblems(page, [ODD, SETTING_A, SETTING_C]);
  const card = page.locator('#attention');
  const dismiss = card.getByRole('button', { name: /^Dismiss or snooze:/ });
  await dismiss.first().press('Enter');
  await page.getByRole('menuitem', { name: 'Dismiss until resolved' }).press('Enter');
  await expect(dismiss).toHaveCount(2);
  await expect(dismiss.first()).toBeFocused();

  await card.getByRole('button', { name: 'Dismiss all' }).press('Enter');
  await page.getByRole('menuitem', { name: 'Dismiss all until resolved' }).press('Enter');
  await expect(card).toHaveCount(0);
  await expect(page.locator('#page-heading')).toBeFocused();
});

// Six cards at most: a fleet with more pools is a count and a link, and a
// disabled pool is not one of the six.
test('a seventh pool becomes a count and a link, and a disabled pool is not drawn', async ({
  page,
}) => {
  await page.route('**/api/v1/events*', (route) => route.abort('connectionfailed'));
  await page.route('**/api/v1/pools*', async (route) => {
    if (route.request().method() !== 'GET') return route.fallback();
    const read = await readThrough(route);
    if (!read) return;
    const { response, body } = read;
    const seed = body.items?.[0];
    expect(seed, 'the fixture supplies a pool').toBeTruthy();
    const items = Array.from({ length: 7 }, (_, i) => ({
      ...seed,
      id: `pool_stub${i}`,
      name: `stub-pool-${i}`,
      enabled: true,
    }));
    items.push({ ...seed, id: 'pool_stuboff', name: 'stub-pool-off', enabled: false });
    await route.fulfill({ response, json: { ...body, items, total: items.length } });
  });
  await reload(page, 'Overview');
  const pools = page.getByRole('region', { name: 'Pools', exact: true });
  await expect(pools.getByRole('listitem')).toHaveCount(6);
  await expect(pools.getByText('stub-pool-off')).toHaveCount(0);
  // The fixture's own pools come back through the stats as well, so the count
  // past six is whatever the fleet has; the shape of the line is the claim.
  await expect(pools.getByRole('link', { name: /^and \d+ more pools?$/ })).toHaveAttribute(
    'href',
    '/pools',
  );
});

// Three rows and the slim band leave the pools on the first screen of a
// 1440x900 laptop: the rule the one-line summary was cut down for still holds
// with the card in its place.
test('three problems and a slim band leave the pools on the first screen', async ({ page }) => {
  test.skip((page.viewportSize()?.width ?? 0) < 1180, 'a narrow screen stacks everything');
  await page.setViewportSize({ width: 1440, height: 900 });
  await withProblems(page, [ODD, SETTING_A, SETTING_C]);
  await expect(page.getByTestId('fleet-status')).toHaveAttribute('data-size', 'slim');
  const pools = page.getByRole('region', { name: 'Pools', exact: true });
  const heading = await pools.getByRole('heading', { name: 'Pools' }).boundingBox();
  expect(heading?.y ?? Infinity, 'the pools begin on the first screen').toBeLessThan(900);
  const card = await pools.getByRole('listitem').first().boundingBox();
  expect(card?.y ?? Infinity, 'the first pool card is within the next few lines').toBeLessThan(
    1000,
  );
});

// 1.5 MB unpacked for four hosts, on every visit, for a section that was shut.
test('a shut Host capacity section fetches nothing until it is opened', async ({ page }) => {
  let asked = 0;
  await page.route('**/api/v1/hosts/samples**', (route) => {
    asked += 1;
    return route.continue();
  });
  await goto(page, '/', 'Overview');
  await page.waitForLoadState('networkidle');
  expect(asked).toBe(0);
  await page.locator('#capacity > summary').click();
  await expect(page.locator('#capacity').getByRole('group').first()).toBeVisible();
  expect(asked).toBeGreaterThan(0);
});

test('an address for the host capacity map opens the page on it', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await goto(page, '/', 'Overview');
  await page.evaluate(() => {
    location.hash = '#capacity';
  });
  const capacity = page.locator('#capacity');
  await expect(capacity.getByRole('group').first()).toBeVisible();
  await expect.poll(async () => (await capacity.boundingBox())!.y).toBeLessThan(250);
});

// The card reads fifty and counted only those, so sixty running jobs were "50 running".
test('the active jobs card says its count is a floor when it did not fetch them all', async ({
  page,
}) => {
  await withoutTheStream(page);
  await page.route('**/api/v1/jobs?*state=in_progress*', async (route) => {
    const read = await readThrough(route);
    if (!read) return;
    const job = read.body.items[0];
    const items = Array.from({ length: 50 }, (_, i) => ({ ...job, id: `job_many${i}` }));
    await route.fulfill({ response: read.response, json: { ...read.body, items, total: 60 } });
  });
  await reload(page, 'Overview');
  const card = page.getByRole('region', { name: 'Active jobs' });
  await expect(card.getByText('50+ running', { exact: true })).toBeVisible();
  await expect(card.getByRole('link', { name: 'and 44+ more on the jobs page' })).toBeVisible();
});
