/**
 * The Jobs grid.
 *
 * The page answers two operator questions, and this protects both. "Why is
 * this slow?" needs the queue wait and the run duration on every row. "Why has
 * this not started?" needs the unmatched filter to find the job no pool claims
 * and, more importantly, to say in full what that means -- an unmatched job is
 * not slow, nothing in this fleet is going to start it, and that is the one
 * thing the row itself cannot tell you.
 *
 * The same warning must stay off every job that already ran. A repository still
 * on a hosted-runner vendor produces jobs with labels no pool here claims, and
 * they run perfectly well; flagging them turned the page into a wall of red
 * during exactly the migration this fleet exists to make.
 */
import { expect, test, type Page } from '@playwright/test';
import {
  cellUnder,
  columnTexts,
  dataRows,
  facetTrigger,
  FIXTURE,
  goto,
  grid,
  openFilters,
  rowCount,
  withoutTheStream,
} from './support/fixtures';

/**
 * What formatDuration produces: "820ms", "9.4s", "35m 00s", "2h 05m". Not
 * anchored, because toContainText compares raw text and the cell markup puts
 * whitespace around the value.
 */
const DURATION = /(\d+(\.\d+)?(ms|s)\b|\d+[mhd] \d{2}[smh])/;

const jobs = (page: Page) => grid(page, 'Jobs');

/** The row of status buttons above the grid. */
const statusFilter = (page: Page) => page.getByRole('group', { name: 'Filter jobs by status' });

/**
 * Every State cell, once the grid has answered the question just asked of it.
 *
 * The grid refetches on a short debounce, so reading the column the instant the
 * URL changes reads the page before it: polled rather than sampled once.
 */
async function statesSettle(page: Page, matches: RegExp): Promise<void> {
  await expect
    .poll(async () => {
      const states = (await columnTexts(jobs(page), 'State')).map((state) => state.trim());
      return states.length > 0 && states.every((state) => matches.test(state));
    })
    .toBe(true);
}

/**
 * Press "All" in the status row.
 *
 * The page opens on what is running, which is the question an operator opens it
 * with and is not the question most of these tests ask: they are about the
 * grid, the facets and the drawer, and those want the whole history in front of
 * them.
 */
async function everyStatus(page: Page): Promise<void> {
  await statusFilter(page).getByRole('button', { name: 'All', exact: true }).click();
  await expect(rowCount(page)).toContainText(`of ${FIXTURE.managedJobs} jobs`);
}

test('the grid lists jobs with their queue wait and duration', async ({ page }) => {
  await goto(page, '/jobs', 'Jobs');
  const rows = dataRows(jobs(page));
  await expect(rows.first()).toBeVisible();

  // The seed writes a fixed set of jobs and nothing adds more: no webhook ever
  // arrives. Three of them ran on a hosted-runner vendor, and the default view
  // leaves those out.
  await everyStatus(page);
  await expect(jobs(page).getByRole('columnheader', { name: 'Queue wait' })).toBeVisible();
  await expect(jobs(page).getByRole('columnheader', { name: 'Duration' })).toBeVisible();

  // A finished job has both numbers, which is what makes the two columns worth
  // sorting by.
  const finished = rows.filter({ hasText: 'Success' }).first();
  await expect(finished).toBeVisible();
  await expect(await cellUnder(jobs(page), finished, 'Queue wait')).toContainText(DURATION);
  await expect(await cellUnder(jobs(page), finished, 'Duration')).toContainText(DURATION);
  await expect(await cellUnder(jobs(page), finished, 'Repository')).toContainText(/acme\//);

  // A job still waiting counts its wait up rather than pretending to know it.
  const queued = rows.filter({ hasText: 'Queued' }).first();
  await expect(await cellUnder(jobs(page), queued, 'Queue wait')).toContainText('so far');
});

test('a repository facet narrows the rows and is shareable', async ({ page }) => {
  await goto(page, '/jobs', 'Jobs');
  await openFilters(page);
  await expect(dataRows(jobs(page)).first()).toBeVisible();
  await everyStatus(page);

  await facetTrigger(page, 'Repository').click();
  const menu = page.getByRole('group', { name: 'Filter by repository' });
  // The menu is built from GET /jobs/facets, so it lists what the database
  // holds rather than what happens to be on this page.
  for (const repo of FIXTURE.repos) {
    await expect(menu.getByRole('checkbox', { name: repo })).toBeVisible();
  }
  await menu.getByRole('checkbox', { name: 'acme/api' }).check();
  await page.keyboard.press('Escape');

  await expect(rowCount(page)).toContainText(`of ${FIXTURE.apiJobs} jobs`);
  await expect(page).toHaveURL(/[?&]repo=acme%2Fapi/);
  await expect(page.getByRole('group', { name: 'Filters in effect' })).toContainText('acme/api');
  for (const repo of await columnTexts(jobs(page), 'Repository')) {
    expect(repo.trim()).toBe('acme/api');
  }

  // Removing the chip puts every job back. The status row is untouched by a
  // facet, so the view is still every status.
  await page.getByRole('button', { name: 'Remove the Repository filter acme/api' }).click();
  await expect(rowCount(page)).toContainText(`of ${FIXTURE.managedJobs} jobs`);
});

test('a host facet narrows the jobs to the ones that ran there, and agrees with the API', async ({
  page,
}) => {
  await goto(page, '/jobs', 'Jobs');
  await openFilters(page);
  await expect(dataRows(jobs(page)).first()).toBeVisible();
  await everyStatus(page);

  // The host is chosen by what the API says it ran, not by a name written into
  // this test: what matters is that the page and the API count the same jobs.
  const { items: hosts } = (await page.request.get('/api/v1/hosts').then((r) => r.json())) as {
    items: { id: string; name: string }[];
  };
  let chosen: { id: string; name: string; jobs: number } | undefined;
  for (const host of hosts) {
    const { total } = (await page.request
      .get(`/api/v1/jobs?managed=true&limit=1&host_id=${encodeURIComponent(host.id)}`)
      .then((r) => r.json())) as { total: number };
    if (total > 0 && total < FIXTURE.managedJobs) {
      chosen = { ...host, jobs: total };
      break;
    }
  }
  expect(chosen, 'the demo fleet has a host that ran some of its jobs, but not all').toBeTruthy();
  const host = chosen!;

  await facetTrigger(page, 'Host').click();
  await page
    .getByRole('group', { name: 'Filter by host' })
    .getByRole('checkbox', { name: host.name })
    .check();
  await page.keyboard.press('Escape');

  await expect(rowCount(page)).toContainText(`of ${host.jobs} jobs`);
  await expect(page).toHaveURL(new RegExp(`[?&]host_id=${host.id}`));
  await expect(page.getByRole('group', { name: 'Filters in effect' })).toContainText(host.name);

  await page.getByRole('button', { name: `Remove the Host filter ${host.name}` }).click();
  await expect(rowCount(page)).toContainText(`of ${FIXTURE.managedJobs} jobs`);

  // A link that carries only a host has asked the page something, so it must
  // not fall back to the bare visit's "what is running" and hide the rest.
  await goto(page, `/jobs?host_id=${encodeURIComponent(host.id)}`, 'Jobs');
  await expect(rowCount(page)).toContainText(`of ${host.jobs} jobs`);

  // A queued job has not run anywhere, so the Queue offers no host to filter by.
  await goto(page, '/queue');
  await openFilters(page);
  await expect(facetTrigger(page, 'Pool')).toBeVisible();
  await expect(facetTrigger(page, 'Host')).toHaveCount(0);
});

test('leaving out hosted runners counts what the API counts, and a link can ask for it', async ({
  page,
}) => {
  // The Overview counts the jobs that did not run on somebody else's hosted
  // runners, so a link from it has to list exactly those. The totals come from
  // the API's own filter, not from the page.
  const total = async (query: string) =>
    (
      (await page.request.get(`/api/v1/jobs?limit=1&${query}`).then((r) => r.json())) as {
        total: number;
      }
    ).total;
  const everything = await total('');
  const notHosted = await total('hosted=false');
  expect(notHosted, 'the seed has jobs on a hosted-runner vendor').toBeLessThan(everything);
  expect(notHosted).toBeGreaterThan(0);

  // Every runner, so the page's own "ours only" default cannot narrow it further.
  await goto(page, '/jobs?all=true&hosted=false', 'Jobs');
  await expect(rowCount(page)).toContainText(`of ${notHosted} jobs`);
  await expect(page.getByRole('group', { name: 'Filters in effect' })).toContainText(
    'jobs on hosted runners',
  );

  await page
    .getByRole('button', { name: 'Remove the Leaving out filter jobs on hosted runners' })
    .click();
  await expect(rowCount(page)).toContainText(`of ${everything} jobs`);

  // A link that carries only this has asked the page something, so it shows every
  // status rather than falling back to what is running.
  const ours = await total('hosted=false&managed=true');
  await goto(page, '/jobs?hosted=false', 'Jobs');
  await expect(rowCount(page)).toContainText(`of ${ours} jobs`);

  // Anything but `false` is no filter, where the API would answer 400.
  await goto(page, '/jobs?all=true&hosted=maybe', 'Jobs');
  await expect(rowCount(page)).toContainText(`of ${everything} jobs`);
});

test('a start with a time of day keeps the jobs from that minute and shows it', async ({
  page,
}) => {
  // Every job the page can list, from the API, so the expected count is worked
  // out here and not by the helper under test.
  const { items } = (await page.request
    .get('/api/v1/jobs?managed=true&limit=500&sort=queued_at&order=asc')
    .then((r) => r.json())) as { items: { queued_at: string }[] };
  expect(items.length).toBe(FIXTURE.managedJobs);

  // The middle job's own minute, so the cut falls inside the seed's span and not
  // at a day boundary: a page that rounded to the day would keep every job.
  const middle = new Date(items[Math.floor(items.length / 2)]!.queued_at);
  middle.setSeconds(0, 0);
  const kept = items.filter((job) => Date.parse(job.queued_at) >= middle.getTime()).length;
  expect(kept, 'the cut has to fall inside the seed').toBeGreaterThan(0);
  expect(kept).toBeLessThan(items.length);

  const pad = (n: number) => String(n).padStart(2, '0');
  const local = `${middle.getFullYear()}-${pad(middle.getMonth() + 1)}-${pad(middle.getDate())}T${pad(middle.getHours())}:${pad(middle.getMinutes())}`;
  await goto(page, `/jobs?since=${encodeURIComponent(local)}`, 'Jobs');
  await openFilters(page);
  await expect(rowCount(page)).toContainText(`of ${kept} jobs`);

  // The bound is shown where it can be read and changed: a date input given a
  // time shows nothing, and the chip would then name a filter the field hides.
  const range = page.getByRole('group', { name: 'Queued between' });
  await expect(range.getByLabel('From')).toHaveValue(local);
  await expect(page.getByRole('group', { name: 'Filters in effect' })).toContainText(
    local.replace('T', ' '),
  );

  // An end at a minute takes the whole of that minute, as an end on a day takes
  // the whole of that day, so a job queued at 17:00:40 is inside "to 17:00".
  const keptByEnd = items.filter((job) => Date.parse(job.queued_at) < middle.getTime() + 60_000);
  await goto(page, `/jobs?until=${encodeURIComponent(local)}`, 'Jobs');
  await openFilters(page);
  await expect(rowCount(page)).toContainText(`of ${keptByEnd.length} jobs`);
  await expect(range.getByLabel('to', { exact: true })).toHaveValue(local);
  await expect(page.getByRole('group', { name: 'Filters in effect' })).toContainText(
    local.replace('T', ' '),
  );

  // Clearing it puts every job back, and a bare date still means the whole day.
  await goto(page, `/jobs?since=${encodeURIComponent(local)}`, 'Jobs');
  await page
    .getByRole('button', { name: `Remove the From filter ${local.replace('T', ' ')}` })
    .click();
  await expect(rowCount(page)).toContainText(`of ${FIXTURE.managedJobs} jobs`);
  await goto(page, `/jobs?since=${local.slice(0, 10)}`, 'Jobs');
  await openFilters(page);
  await expect(range.getByLabel('From')).toHaveValue(local.slice(0, 10));
});

test('the unmatched filter finds the job no pool claims and explains it', async ({ page }) => {
  await goto(page, '/jobs', 'Jobs');
  await openFilters(page);
  await expect(dataRows(jobs(page)).first()).toBeVisible();

  await page.getByRole('switch', { name: 'Unmatched only' }).click();

  await expect(page).toHaveURL(/[?&]unmatched=true/);
  await expect(rowCount(page)).toContainText('of 1 job');

  const row = dataRows(jobs(page)).first();
  await expect(row).toContainText('Unmatched');
  // Told apart by eye, not only in the markup: the column used to be too
  // narrow for its own badge, and none of it showed.
  const badge = row.getByText('Unmatched', { exact: true });
  const shown = await badge.boundingBox();
  const cell = await badge.locator('xpath=ancestor::td').boundingBox();
  expect((shown?.x ?? 0) + (shown?.width ?? 0), 'the badge is inside its cell').toBeLessThanOrEqual(
    (cell?.x ?? 0) + (cell?.width ?? 0),
  );
  // The seeded job asks for labels no pool answers, so nothing claims it.
  await expect(row).toContainText('Unclaimed');

  // And the explanation, which is the part an operator cannot infer.
  const note = page.getByRole('note');
  await expect(note).toBeVisible();
  await expect(note).toContainText('1 queued job has no pool here');
  await expect(note).toContainText('No enabled pool here answers');
  // Both readings are given: the fleet's own fault, or another provider's job.
  await expect(note).toContainText('typo in');
  await expect(note).toContainText('another runner provider');
  await expect(note.getByRole('link', { name: 'Check the pools and their labels' })).toBeVisible();

  // The labels that went unanswered are in the drawer, one click away, rather
  // than a column every job on the list pays for.
  await row.click();
  await expect(page.getByRole('dialog')).toContainText('cuda12');
});

/*
 * Status is the filter this page is opened for, and it used to be three clicks
 * down a menu. It is a row of buttons now, and a page nobody has asked anything
 * of answers the question it is opened with -- what is running -- rather than
 * listing six months of finished work first.
 *
 * The default is for a bare visit only. Every link into this page from the
 * Overview, the insights and the problems panel already says what it wants, and
 * a default that overrode those would answer a different question than the one
 * the sender asked; that half matters more than the default itself, so it is
 * checked here rather than left to the tests that happen to use those links.
 */
test('the page opens on what is running, and the status row moves between views', async ({
  page,
}) => {
  await goto(page, '/jobs', 'Jobs');
  const running = statusFilter(page).getByRole('button', { name: /^Running/ });
  await expect(running).toHaveAttribute('aria-pressed', 'true');
  await expect(rowCount(page)).toContainText(`of ${FIXTURE.runningJobs} jobs`);
  await statesSettle(page, /^Running$/);

  // The status is already on the row, so it is not repeated as a chip -- and a
  // chip for the default could not be removed, since removing it is what puts
  // the default back.
  await expect(page.getByRole('group', { name: 'Filters in effect' })).toHaveCount(0);

  // Another view is one press, and it is a link somebody else can open.
  await statusFilter(page)
    .getByRole('button', { name: /^Queued/ })
    .click();
  await expect(page).toHaveURL(/[?&]state=queued/);
  await expect(running).toHaveAttribute('aria-pressed', 'false');
  await statesSettle(page, /Queued/);

  // "Failed" is not a state at all -- it is the server's own reckoning of a job
  // that went wrong, runner faults included -- so pressing it has to clear the
  // state it replaces rather than stack on top of it and match nothing.
  await statusFilter(page).getByRole('button', { name: 'Failed', exact: true }).click();
  await expect(page).toHaveURL(/[?&]failed=true/);
  await expect(page).not.toHaveURL(/[?&]state=/);
  await statesSettle(page, /Failure|Timed out|Runner lost/);

  // And "All" is written out rather than left absent, because an absent status
  // is what the default reads as "running".
  await everyStatus(page);
  await expect(page).toHaveURL(/[?&]state=in_progress/);
  await expect(page).not.toHaveURL(/[?&]failed=true/);
});

/*
 * A narrower filter must not quietly widen the status. Typing in the search box
 * puts something in the address bar, and the default only holds while nothing is
 * there -- so without carrying the status along, one keystroke would take an
 * operator from "what is running" to every job the fleet has ever run.
 */
test('narrowing something else keeps the status the page is showing', async ({ page }) => {
  await goto(page, '/jobs', 'Jobs');
  await openFilters(page);
  await expect(dataRows(jobs(page)).first()).toBeVisible();

  await facetTrigger(page, 'Repository').click();
  await page
    .getByRole('group', { name: 'Filter by repository' })
    .getByRole('checkbox', { name: FIXTURE.repos[0] })
    .check();
  await page.keyboard.press('Escape');

  await expect(page).toHaveURL(/[?&]state=in_progress/);
  await expect(statusFilter(page).getByRole('button', { name: /^Running/ })).toHaveAttribute(
    'aria-pressed',
    'true',
  );
});

/*
 * An idle fleet is the ordinary state of a small one, and the page it opens on
 * is then empty. What it must not do is say something false about it: "no jobs
 * have run on this fleet" is the sentence the empty state exists to avoid, and
 * the way out is the same page without this one filter.
 */
test('an empty running view says the fleet is idle and offers the way out', async ({ page }) => {
  // A window nothing ran in, so the view is honestly empty whatever the fleet
  // is doing while the suite runs.
  await goto(page, '/jobs?state=in_progress&since=2020-01-01&until=2020-01-02', 'Jobs');

  await expect(page.getByText('Nothing is running right now')).toBeVisible();
  await page.getByRole('button', { name: 'Show every status', exact: true }).click();

  // The dates the operator chose are still theirs; only the status widened.
  await expect(page).toHaveURL(/since=2020-01-01/);
  await expect(
    statusFilter(page).getByRole('button', { name: 'All', exact: true }),
  ).toHaveAttribute('aria-pressed', 'true');
});

/*
 * A search that matches nothing is not an idle fleet. The page used to answer
 * it with "Nothing is running right now" -- false while other jobs run -- or
 * with "No jobs have run on this fleet", and offered a switch that cannot fix a
 * search.
 */
test('a search that matches nothing says so and clears back to the default view', async ({
  page,
}) => {
  await goto(page, '/jobs?q=nothing-is-called-this', 'Jobs');

  await expect(page.getByText('No jobs match these filters')).toBeVisible();
  await expect(page.getByText('Nothing is running right now')).toHaveCount(0);
  await expect(page.getByText('No jobs have run on this fleet')).toHaveCount(0);

  await page.getByRole('button', { name: 'Clear filters', exact: true }).last().click();
  await expect(page).not.toHaveURL(/[?&]q=/);
  await expect(dataRows(jobs(page)).first()).toBeVisible();
});

// Taking the host off a link from the capacity map leaves the window alone, and a
// quiet quarter of an hour is not a fleet that has never run a job.
// The same of an hour pressed on the activity squares, which no control here widens.
for (const window of ['running', 'completed']) {
  test(`an empty window of ${window} jobs is said to be the filter, on both levels`, async ({
    page,
  }) => {
    const query = `${window}_since=2020-01-01T00:00&${window}_until=2020-01-01T00:15`;
    await goto(page, `/jobs?${query}`, 'Jobs');
    await expect(page.getByText('No jobs match these filters')).toBeVisible();
    await goto(page, `/workflows?${query}`, 'Workflows');
    await expect(page.getByText('No runs match these filters')).toBeVisible();
  });
}

// GitHub gives such a job a start, the time it was queued, so the drawer said it had
// started and the table that it ran for as long as it waited.
test('a job cancelled in the queue is shown as one that waited and never ran', async ({ page }) => {
  await withoutTheStream(page);
  const never = {
    id: 'job_never',
    job_name: 'never',
    repo: 'acme/widgets',
    workflow: 'CI',
    state: 'completed',
    conclusion: 'cancelled',
    matched: true,
    labels: ['zoomies'],
    queued_at: '2026-10-02T05:12:00Z',
    started_at: '2026-10-02T05:12:00Z',
    completed_at: '2026-10-02T05:21:00Z',
    queue_wait_ms: 540_000,
    duration_ms: 0,
  };
  await page.route(/\/api\/v1\/jobs\?/, (route) =>
    route.fulfill({ json: { total: 1, items: [never] } }),
  );
  await goto(page, '/jobs?state=completed', 'Jobs');
  await dataRows(jobs(page)).first().click();
  const fact = (name: string) =>
    page.getByRole('dialog').locator('dt', { hasText: name }).locator('+ dd');
  await expect(fact('Queue wait')).toHaveText('9m 00s');
  await expect(fact('Duration')).toHaveText('--');
  await expect(fact('Started')).toHaveText('Not started');
  await expect(fact('Runner')).toHaveText('No runner took it');
});

test('a job that already ran is never called unmatched, whatever its labels say', async ({
  page,
}) => {
  // The seed has one finished job on a hosted-runner vendor's label. It is
  // exactly as unclaimed as the queued one, and it plainly did run -- so it
  // takes the "other runners" view to see it at all.
  await goto(page, '/jobs?label=blacksmith-4vcpu-ubuntu-2404&all=true', 'Jobs');

  const vendor = dataRows(jobs(page)).first();
  await expect(vendor).toBeVisible();
  await expect(vendor).toContainText('Unclaimed');
  await expect(vendor).not.toContainText('Unmatched');

  // No banner either: it speaks for queued work, and there is none here.
  await expect(page.getByRole('note')).toHaveCount(0);
});

/*
 * An organisation that also rents runners elsewhere queues jobs this fleet has
 * no pool for all day long. They are listed by default because nothing here
 * ran them, but a warning above the grid about somebody else's work is a red
 * banner an operator can never clear -- and after a while stops reading, which
 * costs them the one that is theirs. The explanation is kept for the operator
 * who went looking: the unmatched filter, or the problems panel's link into it.
 */
test('the unmatched explanation waits to be asked for', async ({ page }) => {
  await goto(page, '/jobs', 'Jobs');
  await openFilters(page);
  await expect(dataRows(jobs(page)).first()).toBeVisible();
  await everyStatus(page);

  // The job is listed, and its row says what it is.
  await expect(jobs(page)).toContainText('Unmatched');
  await expect(page.getByRole('note')).toHaveCount(0);

  await page.getByRole('switch', { name: 'Unmatched only' }).click();
  await expect(page).toHaveURL(/[?&]unmatched=true/);
  await expect(page.getByRole('note')).toContainText('1 queued job has no pool here');

  // One job, and it is the fleet's own. The vendor's queued job is unclaimed
  // for the same reason and is not one of these: "nothing will run this" is
  // false about it, and it is the sentence this view exists to say.
  await expect(rowCount(page)).toContainText('of 1 job');
  await expect(jobs(page).getByText('blacksmith-4vcpu-ubuntu-2404')).toHaveCount(0);

  // The problems panel links straight here with the filter already on, which
  // is how an operator who has not gone looking still finds it. A link that
  // carries a filter keeps it: the page's own default is for a bare visit.
  await goto(page, '/jobs?unmatched=true', 'Jobs');
  await expect(page.getByRole('note')).toContainText('1 queued job has no pool here');
});

/*
 * The default view is this fleet's own work. GitHub tells the controller about
 * every job in an installed repository, and a page that mixes a migration's
 * leftover hosted-runner jobs into the fleet's own history answers "how is my
 * fleet doing?" with somebody else's numbers. Seeing them is a deliberate act,
 * and it survives a copied link.
 */
test('other runners are hidden by default and one switch brings them back', async ({ page }) => {
  await goto(page, '/jobs', 'Jobs');
  await openFilters(page);
  await expect(dataRows(jobs(page)).first()).toBeVisible();
  await everyStatus(page);
  // The default row count is the fleet's own work; the vendor's job is not in
  // it. Labels and runner are columns a click away, so the count is what says
  // the row is absent.
  await expect(rowCount(page)).toContainText(`of ${FIXTURE.managedJobs} jobs`);

  await page.getByRole('switch', { name: 'Include other runners' }).click();

  await expect(rowCount(page)).toContainText(`of ${FIXTURE.totalJobs} jobs`);
  await expect(page).toHaveURL(/[?&]all=true/);
  await expect(page.getByRole('group', { name: 'Filters in effect' })).toContainText(
    'jobs from every runner',
  );

  // Including the one still queued, which is what the switch being off used to
  // fail to hide: GitHub reports a vendor's job the moment it is queued, and
  // "nothing here has run it" is true of it for a few seconds.
  const vendorQueued = dataRows(jobs(page))
    .filter({ hasText: 'Hosted elsewhere' })
    .filter({ hasText: 'Queued' });
  await expect(vendorQueued).toHaveCount(1);

  // A queued job nothing claims is listed whichever runners are shown: nothing
  // ran it, so it is this fleet's problem to see. The row is how it is seen --
  // the explanation above the grid waits for the filter.
  await goto(page, '/jobs?state=queued', 'Jobs');
  await expect(jobs(page)).toContainText('Unmatched');
});

/*
 * The drawer is where "what happened to my job?" gets answered without leaving
 * for GitHub: which step it failed at, and the story of how it got there, in
 * sentences. A job whose runner died under it says so first, because GitHub
 * records that as an ordinary failure and the workflow's owner would otherwise
 * go looking for a bug that is not there.
 */
test('opening a failed job names the step and tells the story', async ({ page }) => {
  await goto(page, '/jobs?failed=true', 'Jobs');
  const rows = dataRows(jobs(page));
  await expect(rows.first()).toBeVisible();

  // Every row in the failed view says where it went wrong, on the row itself.
  const stepFailure = rows
    .filter({ hasText: 'Failure' })
    .filter({ hasNotText: 'Runner lost' })
    .first();
  await expect(stepFailure).toBeVisible();
  await expect(await cellUnder(jobs(page), stepFailure, 'Failed at')).not.toContainText('--');

  await stepFailure.click();
  const drawer = page.getByRole('dialog');
  await expect(drawer).toBeVisible();

  // Why, first.
  const why = drawer.getByRole('note', { name: 'Why this job went wrong' });
  await expect(why).toContainText(/Failure at step \d+, /);
  await expect(why.getByRole('link', { name: /Open the failed step's log/ })).toBeVisible();

  // The steps, with the failed one among them.
  const steps = drawer.getByRole('list', { name: 'Steps' });
  await expect(steps.getByRole('listitem')).toHaveCount(6);
  await expect(steps).toContainText('Set up job');

  // And the timeline, oldest first, ending with how it ended.
  const timeline = drawer.getByRole('list', { name: 'Timeline' });
  const entries = timeline.getByRole('listitem');
  await expect(entries.first()).toContainText('GitHub queued');
  await expect(entries.first()).toContainText('via webhook');
  await expect(entries.last()).toContainText(/failed at step \d+/);
  await expect(timeline).toContainText('started on runner');
});

test('a rerun asks before it runs the job again', async ({ page }) => {
  await goto(page, '/jobs?failed=true', 'Jobs');
  const rows = dataRows(jobs(page));
  await expect(rows.first()).toBeVisible();
  const row = rows.filter({ hasText: 'Failure' }).filter({ hasNotText: 'Runner lost' }).first();
  await row.click();

  const drawer = page.getByRole('dialog');
  await drawer.getByRole('button', { name: 'Run it again' }).click();
  // The seeded job has a GitHub job ID, so this is GitHub's job-level re-run:
  // the job and whatever needs it, not every failure in the run.
  const confirm = page.getByRole('dialog', { name: 'Run this job again' });
  await expect(confirm).toBeVisible();
  await expect(confirm).toContainText('together with any job that needs it');
  await confirm.getByRole('button', { name: 'Cancel' }).click();
  await expect(confirm).toBeHidden();
  // Nothing was asked of GitHub; the drawer is still where the operator was.
  await expect(drawer).toBeVisible();
});

test("a job whose runner died under it is called the fleet's failure", async ({ page }) => {
  await goto(page, '/jobs?failed=true', 'Jobs');
  const lost = dataRows(jobs(page)).filter({ hasText: 'Runner lost' }).first();
  await expect(lost).toBeVisible();
  // The category rather than "Runner lost" repeated down the column: a list
  // where every row says the same two words says only that the fleet is
  // unwell, and one that says "Out of memory" says what to do on Monday.
  await expect(await cellUnder(jobs(page), lost, 'Failed at')).toContainText('Out of memory');

  await lost.click();
  const drawer = page.getByRole('dialog');
  const why = drawer.getByRole('note', { name: 'Why this job went wrong' });
  await expect(why).toContainText('Out of memory');
  await expect(why).toContainText('the workflow did nothing wrong');
  // And the remedy, which is the half somebody opened the page for. It comes
  // from the server, so the UI, the CLI and the problems drawer cannot offer
  // three different answers.
  await expect(why).toContainText("raise the pool's memory limit");
  await expect(why.getByRole('link', { name: 'Open the runner' })).toBeVisible();
  // The class, which is what a skill matches on and the CLI prints: the same
  // word here as `zoomies why` gives, because both read the same explanation.
  await expect(why).toContainText(/\boom\b/);

  const timeline = drawer.getByRole('list', { name: 'Timeline' });
  await expect(timeline).toContainText('Runner lost');
  await expect(timeline).toContainText('via agent');

  // The problems drawer says the same thing, and sends the operator here.
  await page.keyboard.press('Escape');
  await expect(drawer).toBeHidden();
  await page.getByRole('button', { name: /^Problems\./ }).click();
  const problems = page.getByRole('dialog', { name: 'Problems' });
  await expect(problems).toContainText('was killed for memory');
  await expect(problems.getByRole('link', { name: 'Open failed jobs' })).toBeVisible();
});

test("the fleet's own failures are one click from everything that failed", async ({ page }) => {
  // The question an operator arrives with is not "what failed" but "is this
  // us". GitHub records both halves as "failure", so this view is the only
  // place the difference can be asked for.
  await goto(page, '/jobs?failed=true', 'Jobs');
  // Counted after the first row arrives: a count taken while the grid is still
  // loading is zero, and every comparison against it passes for the wrong
  // reason.
  await expect(dataRows(jobs(page)).first()).toBeVisible();
  const everything = await dataRows(jobs(page)).count();

  await statusFilter(page)
    .getByRole('button', { name: /^Our failures/ })
    .click();
  await expect(page).toHaveURL(/faulted=true/);
  // Polled rather than counted once: the rows already on the page are the
  // previous view's until the refetch lands, and a count taken before it does
  // passes by comparing the old list with itself.
  const ours = dataRows(jobs(page));
  await expect.poll(() => ours.count()).toBeLessThan(everything);
  // Every row in this view is the fleet's, so every one of them carries the
  // badge that says so.
  for (const row of await ours.all()) {
    await expect(row).toContainText('Runner lost');
  }
  // And the view says how each one failed. Its rows are all failures, so it
  // gets the column the Failed view does; without it this list said that the
  // fleet had broken jobs and not where.
  await expect(await cellUnder(jobs(page), ours.first(), 'Failed at')).not.toBeEmpty();

  // A copied link reproduces it, which is how this gets sent to somebody.
  await page.reload();
  await expect(statusFilter(page).getByRole('button', { name: /^Our failures/ })).toHaveAttribute(
    'aria-pressed',
    'true',
  );
});

test('the failed filter is one switch and survives a copied link', async ({ page }) => {
  await goto(page, '/jobs', 'Jobs');
  await openFilters(page);
  await expect(dataRows(jobs(page)).first()).toBeVisible();
  await everyStatus(page);

  await page.getByRole('switch', { name: 'Failed only' }).click();
  await expect(page).toHaveURL(/[?&]failed=true/);
  // The status row is what says which view is in force, so the switch presses
  // the Failed button rather than adding a chip that repeats it.
  await expect(
    statusFilter(page).getByRole('button', { name: 'Failed', exact: true }),
  ).toHaveAttribute('aria-pressed', 'true');
  // Fewer than everything, and every one of them a failure of some kind. The
  // grid keeps the old count until the narrowed page lands, so wait for it.
  await expect(rowCount(page)).not.toContainText(`of ${FIXTURE.managedJobs} jobs`);
  const total = await rowCount(page).innerText();
  const shown = Number(/of (\d+) jobs?/.exec(total)?.[1] ?? '0');
  expect(shown).toBeGreaterThan(0);
  expect(shown).toBeLessThan(FIXTURE.managedJobs);
  for (const state of await columnTexts(jobs(page), 'State')) {
    expect(state).toMatch(/Failure|Timed out|Runner lost/);
  }
});

test('a queued job says what the fleet is doing about it', async ({ page }) => {
  await goto(page, '/jobs?state=queued', 'Jobs');
  // The queued job a pool claims, not the unmatched one: that one has its own note.
  const waiting = dataRows(jobs(page)).filter({ hasNotText: 'Unmatched' }).first();
  await expect(waiting).toBeVisible();
  await waiting.click();

  const drawer = page.getByRole('dialog');
  const status = drawer.getByRole('status', { name: 'What is happening to this job' });
  // Either lead word answers the question this test asks. Which one appears is
  // not about the page: the drawer says "Blocked" once the job's pool carries a
  // pool.no_capacity problem, and the demo fleet's pool genuinely cannot place
  // -- one host cordoned, one the wrong OS, one short of memory -- so the word
  // turns over the moment the scheduler has counted the seeded job as queued
  // and matched. Asserting one of them raced a background pass and lost on any
  // slow run: it failed twice in one morning, on two pull requests, one of
  // which changed nothing but Go files under test/drill.
  //
  // The substance is below -- the pool it is waiting on, and the live counts
  // that give the wait a reason -- and that holds either way.
  await expect(status).toContainText(/Waiting|Blocked/);
  await expect(status).toContainText(/zoomies-demo-linux-(x64|arm64)/);
  // The pool's live counts, so the wait has a reason next to it.
  await expect(status).toContainText('Starting');
  await expect(status).toContainText('Idle');
});

/**
 * A job an operator has taken out of the queue is not queued work, and the
 * page has to say so in both directions.
 *
 * GitHub goes on calling it `queued`, because Zoomies cannot unqueue a job, so
 * the Queued view used to list it beside work the fleet was about to pick up --
 * and beside its own "Queued now" figure, which stopped counting it. The view
 * now narrows to what is actually waiting, says so in a chip, and the job is
 * still in the history under All, badged for what it is.
 *
 * Rows are counted by the badge rather than found by name: the fixture runs
 * the same job names on several workflows, and a filter on one of them matches
 * work that has nothing to do with this.
 */
test('removing a job from the queue takes it out of Queued and badges it under All', async ({
  page,
  request,
}) => {
  const queue = await (
    await request.get('/api/v1/provisioning?limit=1&sort=queued_at&order=asc')
  ).json();
  const job = queue.items[0];
  expect(job, 'the fixture has queued work to remove').toBeTruthy();
  const removed = (p: Page) => dataRows(jobs(p)).filter({ hasText: 'Removed' });

  try {
    await request.post('/api/v1/provisioning/bulk', {
      data: { ids: [job.id], action: 'delete' },
    });

    await goto(page, '/jobs?state=queued', 'Jobs');
    // The filter the view applies on its own behalf is visible, so a shorter
    // list never looks like rows that went missing.
    await expect(page.getByText('Queue status')).toBeVisible();
    await expect(removed(page)).toHaveCount(0);

    // Still in the history, and called what it is.
    await everyStatus(page);
    await expect(removed(page)).toHaveCount(1);

    // And reachable on its own, which is what the chip's filter names.
    await goto(page, '/jobs?state=queued&provisioning=deleted', 'Jobs');
    await expect(dataRows(jobs(page))).toHaveCount(1);
    await expect(removed(page)).toHaveCount(1);
  } finally {
    await request.post('/api/v1/provisioning/bulk', {
      data: { ids: [job.id], action: 'resume' },
    });
  }
});

/*
 * A job says which release claimed it, so a slow or failed one can be placed on
 * a build. The demo fleet's most recent job was run by v1.3.3; the column that
 * shows the same thing on every row is off until an operator asks for it,
 * because most of the time it is one value repeated down the page.
 */
test('the drawer shows the controller version, and the column waits to be switched on', async ({
  page,
}) => {
  await goto(page, '/jobs?failed=true', 'Jobs');
  const lost = dataRows(jobs(page)).filter({ hasText: 'Runner lost' }).first();
  await expect(lost).toBeVisible();

  // Off by default: no column of that name until it is chosen.
  await expect(jobs(page).getByRole('columnheader', { name: 'Controller version' })).toHaveCount(0);

  await lost.click();
  const drawer = page.getByRole('dialog');
  await expect(drawer).toBeVisible();
  await expect(drawer.getByTestId('job-controller-version')).toContainText('v1.3.3');
  await expect(drawer.getByTestId('job-controller-version')).toContainText('stable');
  await page.keyboard.press('Escape');
  await expect(drawer).toBeHidden();

  await page.getByRole('button', { name: /Columns/ }).click();
  await page.getByRole('checkbox', { name: 'Controller version' }).check();
  await page.keyboard.press('Escape');
  await expect(jobs(page).getByRole('columnheader', { name: 'Controller version' })).toBeVisible();
  await expect(await columnTexts(jobs(page), 'Controller version')).toContain('v1.3.3');

  // The choice is remembered, like any other column's.
  await page.reload();
  await expect(jobs(page).getByRole('columnheader', { name: 'Controller version' })).toBeVisible();
});

test('a job recorded before releases were stamped says so instead of showing a blank', async ({
  page,
}) => {
  // The oldest of the demo jobs predate the stamp.
  await goto(page, '/jobs?state=completed&sort=queued_at&order=asc', 'Jobs');
  const first = dataRows(jobs(page)).first();
  await expect(first).toBeVisible();
  await first.click();
  await expect(page.getByRole('dialog').getByTestId('job-controller-version')).toContainText(
    'Not recorded',
  );
});

/*
 * A job records the size of the runner that took it, copied when it took it, so
 * "it ran out of memory" can be read against what the runner was given rather
 * than against what the pool says today. The drawer says the figures and why
 * the runner was that size; a job from before sizes were recorded has none to
 * show, and shows no row rather than a row of blanks.
 */
test('the drawer says what size of runner the job ran on, and why', async ({ page }) => {
  await goto(page, '/jobs?failed=true', 'Jobs');
  const lost = dataRows(jobs(page)).filter({ hasText: 'Runner lost' }).first();
  await expect(lost).toBeVisible();
  await lost.click();
  await expect(page.getByRole('dialog').getByTestId('job-granted-size')).toContainText(
    /[34] CPU · 8\.0 GB, (the host's default share|the standard size set for its host)/,
  );
});

test('a job from before sizes were recorded shows no size rather than a blank one', async ({
  page,
}) => {
  await goto(page, '/jobs?state=completed&sort=queued_at&order=asc', 'Jobs');
  const first = dataRows(jobs(page)).first();
  await expect(first).toBeVisible();
  await first.click();
  const drawer = page.getByRole('dialog');
  await expect(drawer.getByTestId('job-controller-version')).toBeVisible();
  await expect(drawer.getByTestId('job-granted-size')).toHaveCount(0);
});

/*
 * The one question GitHub cannot answer: which failures has anybody looked at.
 * "Failed" is a fact the server derives; "read" is a decision, and it is the
 * fleet's rather than one reader's, so one person marking a failure as known
 * stops it being news to everybody. The view, the Overview's panel and the
 * drawer write the same record through the same route, and both directions are
 * reversible: an acknowledgement nobody can take back is one people learn not
 * to make.
 */
test('a failure can be marked as known and put back, from the row or the drawer', async ({
  page,
}) => {
  await goto(page, '/jobs?attention=true', 'Jobs');
  await expect(
    statusFilter(page).getByRole('button', { name: /^Needs attention/ }),
  ).toHaveAttribute('aria-pressed', 'true');

  const rows = dataRows(jobs(page));
  await expect(rows.first()).toBeVisible();
  const before = await rows.count();
  expect(before, 'the fixture has failures nobody has read').toBeGreaterThan(0);

  // The row's own action: the failure leaves the list, and the toast is the
  // undo.
  await rows
    .first()
    .getByRole('button', { name: /^Mark as known/ })
    .click();
  await expect(rows).toHaveCount(before - 1);
  await page.getByRole('button', { name: 'Undo' }).click();
  await expect(rows).toHaveCount(before);

  // The drawer writes the same record and says so, and can put it back.
  await rows.first().click();
  const drawer = page.getByRole('dialog');
  await expect(drawer).toBeVisible();
  await drawer.getByRole('button', { name: 'Mark as known' }).click();
  await expect(drawer.getByText('Known', { exact: true })).toBeVisible();
  // Nobody is signed in on this fixture, so no name was recorded, and the drawer
  // says what it can rather than a placeholder that looks like somebody.
  await expect(drawer.getByTestId('job-acknowledged')).toContainText('by an operator');
  await expect(drawer.getByTestId('job-acknowledged')).not.toContainText('auth-disabled');
  await drawer.getByRole('button', { name: 'Needs attention again' }).click();
  await expect(drawer.getByText('Known', { exact: true })).toHaveCount(0);
  await page.keyboard.press('Escape');
  await expect(rows).toHaveCount(before);
});

/*
 * The list card. The Jobs page is band, the shared job filters, the card and
 * one fold under it: the card has the workflows' tile, a count over its
 * title, the level switch opposite, the status views as chips pressed one at
 * a time, and the grid bare inside. The chips read and write the same keys
 * the row of buttons did.
 */
test('the card counts the jobs the view leaves, and the view chips press one at a time', async ({
  page,
}) => {
  await goto(page, '/jobs', 'Jobs');
  const card = page.locator('section.list-card');
  await expect(card.getByRole('heading', { name: 'All jobs' })).toBeVisible();
  await expect(card.locator('.eyebrow')).toHaveText(`${FIXTURE.runningJobs} jobs`);
  await expect(card.locator('.grid.bare')).toHaveCount(1);
  const chips = statusFilter(page);
  const running = chips.getByRole('button', { name: /^Running/ });
  await expect(running).toHaveAttribute('aria-pressed', 'true');
  // Running and Queued carry the band's figures; the rest have no count the
  // fleet keeps.
  await expect(running.locator('.count')).toHaveText(String(FIXTURE.runningJobs));
  await expect(chips.getByRole('button', { name: /^Failed/ }).locator('.count')).toHaveCount(0);

  // A second view replaces the first rather than joining it.
  await chips.getByRole('button', { name: /^Finished/ }).click();
  await expect(page).toHaveURL(/[?&]state=completed/);
  await expect(page).not.toHaveURL(/state=in_progress/);
  await expect(running).toHaveAttribute('aria-pressed', 'false');

  // The pressed chip again is All, written out in full as the All view is.
  await chips.getByRole('button', { name: /^Finished/ }).click();
  await expect(page).toHaveURL(/state=queued.*state=completed|state=completed.*state=queued/);
  await expect(chips.getByRole('button', { name: /^All/ })).toHaveAttribute('aria-pressed', 'true');
});

test('a filter no view says leaves every chip unpressed, and a chip explains itself on hover', async ({
  page,
}) => {
  test.skip(Boolean(test.info().project.use.isMobile), 'a hover has no finger');
  // Two states at once is nothing a button ever said.
  await goto(page, '/jobs?state=queued&state=in_progress', 'Jobs');
  for (const button of await statusFilter(page).getByRole('button').all())
    await expect(button).toHaveAttribute('aria-pressed', 'false');
  await statusFilter(page)
    .getByRole('button', { name: /^Our failures/ })
    .hover();
  await expect(page.locator('.bubble:popover-open')).toContainText('Failures this fleet caused');
});

test("anything that narrows the rows takes the counts off the chips, since the figures are the fleet's", async ({
  page,
}) => {
  // Every key that leaves the rows narrower than the fleet, the completion
  // window a pressed hour on the band writes included.
  const narrowing = [
    `repo=${encodeURIComponent(FIXTURE.repos[0])}`,
    'hosted=false',
    'all=true',
    'unmatched=true',
    'since=2026-01-01',
    'completed_since=2026-01-01T00:00&completed_until=2026-01-01T01:00',
    'running_since=2026-01-01T00:00&running_until=2026-01-01T01:00',
    'state=queued&provisioning=deleted',
  ];
  for (const query of narrowing) {
    await goto(page, `/jobs?${query}`, 'Jobs');
    await expect(statusFilter(page).getByRole('button', { name: /^Running/ })).toBeVisible();
    await expect(statusFilter(page).locator('.count'), query).toHaveCount(0);
  }
});

test('the eyebrow is not left standing over an error', async ({ page }) => {
  await goto(page, '/jobs', 'Jobs');
  const eyebrow = page.locator('section.list-card .eyebrow');
  await expect(eyebrow).toContainText(/\d+ jobs?/);
  await page.route('**/api/v1/jobs?*', (route) => route.abort('connectionfailed'));
  await statusFilter(page)
    .getByRole('button', { name: /^Finished/ })
    .click();
  await expect(page.locator('section.list-card').getByRole('alert')).toBeVisible();
  await expect(eyebrow).toHaveCount(0);
});
