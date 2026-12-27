/**
 * The Workflows page: one row per workflow run, opening to the jobs inside.
 *
 * What GitHub's Actions tab lists, in this fleet's terms. The rows are runs
 * rather than jobs, each summing up the jobs GitHub reported under it, and
 * a run opens in place to those jobs and how each is getting on -- so an
 * operator who arrives with a run number from a pull request finds it, and
 * then finds what this fleet did with it, without leaving the page.
 */
import { expect, test, type Page } from '@playwright/test';
import {
  dataRows,
  facetTrigger,
  FIXTURE,
  goto,
  grid,
  openFilters,
  pageHeading,
  rowCount,
  withoutTheStream,
} from './support/fixtures';

const runs = (page: Page) => grid(page, 'Workflow runs');

/** The row of status chips over the grid, by the view it names. */
function view(page: Page, name: string) {
  return page.getByRole('group', { name: 'Filter jobs by status' }).getByRole('button', { name });
}

test('the page lists one row per run and opens on what is running', async ({ page }) => {
  await goto(page, '/workflows', 'Workflows');
  await expect(dataRows(runs(page)).first()).toBeVisible();

  // Three jobs are running on this fleet's runners, in two runs: the page
  // counts runs, not jobs.
  await expect(rowCount(page)).toContainText(`of ${FIXTURE.runningRuns} runs`);
  await expect(view(page, 'Running')).toHaveAttribute('aria-pressed', 'true');

  // A row is a run: it says how many jobs it holds and how they are getting on.
  const first = dataRows(runs(page)).first();
  await expect(first).toContainText('Running');
  await expect(first).toContainText(/\d+ running/);

  // Every run this fleet has a hand in, then everything GitHub reported.
  await view(page, 'All').click();
  await expect(rowCount(page)).toContainText(`of ${FIXTURE.managedRuns} runs`);
  await openFilters(page);
  await page.getByRole('switch', { name: 'Include other runners' }).click();
  await expect(rowCount(page)).toContainText(`of ${FIXTURE.totalRuns} runs`);
  await expect(page).toHaveURL(/[?&]all=true/);
});

test('the filters fold behind one summary on a wide page, and open into one row', async ({
  page,
}) => {
  // The search and the date range stay in view; the facet menus and the
  // switches sit behind Filters (n). Opening it puts the menus on one row and
  // the switches on the next, which is the layout the old one-row test was
  // protecting.
  await page.setViewportSize({ width: 1280, height: 900 });
  await goto(page, '/workflows', 'Workflows');
  await page.evaluate(() => document.fonts.ready);
  await expect(page.getByTestId('band-workflows').getByTestId('band-in-flight')).toBeVisible();

  const search = page.getByRole('searchbox', { name: 'Search jobs' });
  const summary = page.locator('details.advanced > summary');
  await expect(summary).toBeVisible();
  await expect(facetTrigger(page, 'Repository')).toBeHidden();

  await openFilters(page);
  await expect(facetTrigger(page, 'Repository')).toBeVisible();

  const handles = await Promise.all(
    [
      search,
      ...['Repository', 'Workflow', 'Pool', 'Label', 'Outcome'].map((label) =>
        facetTrigger(page, label),
      ),
      page.getByRole('switch', { name: 'Unmatched only' }),
    ].map((locator) => locator.elementHandle()),
  );
  const boxes = await page.evaluate(
    (elements) =>
      elements.map((element) => {
        if (!element) return null;
        const { x, y, width, height } = element.getBoundingClientRect();
        return { x, y, width, height };
      }),
    handles,
  );
  const [searchBox, ...rest] = boxes;
  const unmatched = rest.pop();
  const menus = rest;
  if (!searchBox || !unmatched) throw new Error('the search and the switches are on the page');

  for (const menu of menus) {
    if (!menu) throw new Error('every menu is on the page');
    expect(Math.abs(menu.y - menus[0]!.y), 'the menus share one row').toBeLessThan(2);
    expect(
      Math.abs(menu.height - searchBox.height),
      'a menu is the height of the search',
    ).toBeLessThan(2);
  }
  expect(unmatched.y, 'the switches start on a line of their own').toBeGreaterThan(
    menus[0]!.y + menus[0]!.height,
  );
});

test('a run opens in place to the jobs inside it, and closes again from the keyboard', async ({
  page,
}) => {
  // The runs with a failure this fleet caused, newest first: the lost
  // runner's row says so, and so does the job under it.
  await goto(page, '/workflows?faulted=true', 'Workflows');
  const row = dataRows(runs(page)).first();
  await expect(row).toBeVisible();
  await expect(dataRows(runs(page))).toHaveCount(FIXTURE.faultedRuns);
  await expect(row).toContainText(`#${FIXTURE.faultedRun}`);
  await expect(row).toContainText('Runner lost');
  await expect(row).toContainText('1 succeeded · 1 failed');

  await row.getByRole('button', { name: 'Show jobs' }).click();
  const jobs = page.getByRole('table', { name: `Jobs in run #${FIXTURE.faultedRun}` });
  await expect(jobs).toBeVisible();
  await expect(jobs.locator('tbody tr')).toHaveCount(2);
  // Each job with its state and what went wrong, in the same words the Jobs
  // page uses: the fleet's own category rather than "failure" twice over.
  await expect(jobs).toContainText('Success');
  await expect(jobs).toContainText('Failure');
  await expect(jobs).toContainText('Out of memory');
  await expect(jobs).toContainText(FIXTURE.linuxPool);

  // A job opens the same drawer the Jobs page opens.
  const job = jobs.getByRole('button', { name: /^(build|test|lint|package)$/ }).first();
  await job.click();
  const drawer = page.getByRole('dialog');
  await expect(drawer).toBeVisible();
  await expect(drawer.getByRole('list', { name: 'Timeline' })).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(drawer).toBeHidden();
  // Closing it hands focus back to the job, a frame after the drawer has
  // gone -- the page has to lift its inert first. Waited for, because a row
  // focused inside that frame has focus taken back from it, and the arrow
  // below then lands on the job's button, which the grid rightly leaves
  // alone -- which failed a full-suite run, the table still open.
  await expect(job).toBeFocused();

  // The arrows a tree uses close and open the run again.
  await row.focus();
  await page.keyboard.press('ArrowLeft');
  await expect(jobs).toBeHidden();
  await expect(row).toHaveAttribute('aria-expanded', 'false');
  await page.keyboard.press('ArrowRight');
  await expect(jobs).toBeVisible();
  await expect(row).toHaveAttribute('aria-expanded', 'true');
});

// A search that matches nothing is not an idle fleet, whatever the status view says.
test('a search that matches nothing says so and clears back to the default view', async ({
  page,
}) => {
  await goto(page, '/workflows?q=nothing-is-called-this', 'Workflows');

  await expect(page.getByText('No runs match these filters')).toBeVisible();
  await expect(page.getByText('Nothing is running right now')).toHaveCount(0);

  await page.getByRole('button', { name: 'Clear filters', exact: true }).last().click();
  await expect(page).not.toHaveURL(/[?&]q=/);
  await expect(dataRows(runs(page)).first()).toBeVisible();
});

test('a re-run counts its latest attempt and still lists the earlier one', async ({ page }) => {
  await goto(page, '/workflows?state=completed&repo=acme%2Fwidgets', 'Workflows');
  const row = dataRows(runs(page))
    .filter({ hasText: `#${FIXTURE.rerunRun}` })
    .first();
  await expect(row).toBeVisible();
  await expect(row).toContainText('attempt 2');

  await row.getByRole('button', { name: 'Show jobs' }).click();
  const jobs = page.getByRole('table', { name: `Jobs in run #${FIXTURE.rerunRun}` });
  await expect(jobs).toContainText('attempt 2');
  await expect(jobs).toContainText('attempt 1');
  // The bars are the latest attempt's alone, so the earlier one keeps its figures in the table.
  await expect(
    page.getByRole('list', { name: `Time in attempt 2 of run #${FIXTURE.rerunRun}` }),
  ).toBeVisible();
  await expect(jobs.locator('td[data-label="Queue wait"]').first()).toBeVisible();
});

test('an opened run shows how long each job waited and ran, and what was not the fleet', async ({
  page,
}) => {
  await withoutTheStream(page);
  const start = Date.now() - 14 * 60_000;
  const at = (minutes: number) => new Date(start + minutes * 60_000).toISOString();
  await page.route(/\/api\/v1\/jobs\?.*run_id=/, async (route) => {
    const answer = await (await route.fetch()).json();
    const one = { ...answer.items[0], run_attempt: 1, provisioning: '', matched: true };
    const items = Array.from({ length: 14 }, (_, i) => ({
      ...one,
      id: `job_bar${i}`,
      job_name: `shard ${i + 1}`,
      state: 'completed',
      conclusion: 'success',
      queued_at: at(0),
      eligible_at: at(0),
      started_at: at(2),
      completed_at: at(5),
    }));
    items[1] = {
      ...items[1],
      state: 'queued',
      provisioning: 'paused',
      conclusion: undefined,
      started_at: undefined,
      completed_at: undefined,
    };
    await route.fulfill({ json: { items, total: items.length } });
  });
  await goto(page, '/workflows?faulted=true', 'Workflows');
  await dataRows(runs(page)).first().getByRole('button', { name: 'Show jobs' }).click();

  const bars = page.getByRole('list', { name: `Time in run #${FIXTURE.faultedRun}` });
  await expect(bars.getByRole('listitem')).toHaveCount(12);
  await expect(bars.getByRole('listitem').first()).toHaveText(
    /shard 1\s*2m 00s waiting, 3m 00s running/,
  );
  await expect(bars.getByRole('listitem').first().locator('strong')).toHaveText([
    '2m 00s',
    '3m 00s',
  ]);
  await expect(bars.getByRole('listitem').nth(1)).toContainText('paused by an operator');
  const jobs = page.getByRole('table', { name: `Jobs in run #${FIXTURE.faultedRun}` });
  await expect(jobs.locator('td[data-label="Queue wait"]')).toHaveCount(0);

  const more = page.getByRole('button', { name: 'Show all 14 jobs' });
  const [button, key] = [
    await more.boundingBox(),
    await page.getByText('Not waiting for a runner', { exact: true }).boundingBox(),
  ];
  expect(button!.y, 'the button is under the key').toBeGreaterThan(key!.y + key!.height - 1);
  await more.click();
  await expect(bars.getByRole('listitem')).toHaveCount(14);
  // The keyboard goes on from where it was, and not from the top of the page.
  await expect(bars.getByRole('button', { name: 'shard 13' })).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(page.getByRole('dialog')).toBeVisible();
});

// The chart keeps the time it last ticked at, and a job that arrived between two ticks
// was measured against that: no wait, no axis and no key for up to ten seconds.
test('a job that joins an opened run is measured from when it arrives', async ({ page }) => {
  await page.addInitScript(() => {
    const Real = window.EventSource;
    const streams: EventSource[] = [];
    (window as unknown as { __streams: EventSource[] }).__streams = streams;
    window.EventSource = class extends Real {
      constructor(url: string | URL, init?: EventSourceInit) {
        super(url, init);
        streams.push(this);
      }
    };
  });
  const opened = new Date();
  await page.clock.setFixedTime(opened);
  const read = page.waitForResponse(/\/api\/v1\/jobs\?.*run_id=/);
  await goto(page, '/workflows?faulted=true', 'Workflows');
  await dataRows(runs(page)).first().getByRole('button', { name: 'Show jobs' }).click();
  await expect(page.getByRole('list', { name: /^Time in / })).toBeVisible();
  const {
    completed_at: _done,
    started_at: _started,
    ...job
  } = (await (await read).json()).items[0];

  // Somebody runs it again half an hour later, and it has been queued for three minutes.
  const minutes = (n: number) => new Date(opened.getTime() + n * 60_000);
  await page.clock.setFixedTime(minutes(33));
  await page.evaluate(
    (data) => {
      for (const stream of (window as unknown as { __streams: EventSource[] }).__streams)
        stream.dispatchEvent(new MessageEvent('job.updated', { data }));
    },
    JSON.stringify({
      ...job,
      id: 'job_again',
      state: 'queued',
      conclusion: '',
      matched: true,
      run_attempt: 2,
      queued_at: minutes(30).toISOString(),
      eligible_at: minutes(30).toISOString(),
    }),
  );
  // Before the clock next ticks, which it does every ten seconds.
  await expect(page.getByRole('list', { name: /^Time in / })).toHaveText(
    /^\S+\s*3m 00s waiting so far$/,
    { timeout: 3_000 },
  );
});

// Long names and long sentences beside them left the bars 8rem of a tablet.
test('the bars of an opened run have most of a tablet, whatever the names beside them', async ({
  page,
  isMobile,
}) => {
  test.skip(isMobile, 'a phone gives each bar a line of its own already');
  await withoutTheStream(page);
  await page.route(/\/api\/v1\/jobs\?.*run_id=/, async (route) => {
    const answer = await (await route.fetch()).json();
    const now = Date.now();
    const item = {
      ...answer.items[0],
      job_name: 'Browser tests (ubuntu-24.04, chromium, shard 3 of 8)',
      run_attempt: 1,
      state: 'completed',
      conclusion: 'success',
      matched: true,
      runner_name: 'one',
      queued_at: new Date(now - 900_000).toISOString(),
      eligible_at: new Date(now - 600_000).toISOString(),
      started_at: new Date(now - 300_000).toISOString(),
      completed_at: new Date(now).toISOString(),
    };
    await route.fulfill({ json: { items: [item], total: 1 } });
  });
  await page.setViewportSize({ width: 820, height: 1180 });
  await goto(page, '/workflows?faulted=true', 'Workflows');
  await dataRows(runs(page)).first().getByRole('button', { name: 'Show jobs' }).click();
  const row = page.getByRole('list', { name: /^Time in run/ }).getByRole('listitem');
  const [bar, whole] = [await row.locator('.track').boundingBox(), await row.boundingBox()];
  expect(bar!.width / whole!.width).toBeGreaterThan(0.5);
});

test('leaving out hosted runners leaves the runs all on them out of the list, as its chip says', async ({
  page,
}) => {
  const total = async (query: string): Promise<number> =>
    (
      (await page.request.get(`/api/v1/workflow-runs?limit=1&${query}`).then((r) => r.json())) as {
        total: number;
      }
    ).total;
  const left = await total('hosted=false');
  expect(left, 'the seed has a run on hosted runners alone').toBeLessThan(await total(''));
  await goto(page, '/workflows?all=true&hosted=false', 'Workflows');
  await expect(rowCount(page)).toContainText(`of ${left} runs`);
  await expect(page.getByRole('group', { name: 'Filters in effect' })).toContainText(
    'jobs on hosted runners',
  );
});

test('a run links to the same run on GitHub, and the filters travel to the Jobs page', async ({
  page,
}) => {
  await goto(page, '/workflows?state=completed&repo=acme%2Fapi', 'Workflows');
  const row = dataRows(runs(page)).first();
  await expect(row).toBeVisible();
  await expect(row.getByRole('link', { name: /^Open run \d+ of/ })).toHaveAttribute(
    'href',
    /github\.com\/acme\/api\/actions\/runs\/\d+$/,
  );

  // The repository is a place the run came from, and the cell names it as one:
  // the Jobs page narrowed to it, which is the question "has this repository
  // gone wrong" rather than "what is this one run doing".
  await expect(row.getByRole('link', { name: 'acme/api', exact: true })).toHaveAttribute(
    'href',
    '/jobs?repo=acme%2Fapi',
  );

  // The same history one step down, narrowed the same way.
  await page.getByRole('link', { name: 'Every job' }).click();
  await expect(pageHeading(page, 'Jobs')).toBeVisible();
  await expect(page).toHaveURL(/\/jobs\?/);
  await expect(page).toHaveURL(/state=completed/);
  await expect(page).toHaveURL(/repo=acme%2Fapi/);
  await expect(rowCount(page)).toContainText('jobs');

  // And back up.
  await page.getByRole('link', { name: 'Workflow runs' }).click();
  await expect(pageHeading(page, 'Workflows')).toBeVisible();
  await expect(page).toHaveURL(/\/workflows\?/);
  await expect(page).toHaveURL(/repo=acme%2Fapi/);
});

/** A run's name is not a pattern: it carries slashes and dots of its own. */
function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

/*
 * The Queue page's controls, on a run and on the jobs inside it. An operator
 * who knows the run from a pull request should be able to hold or hurry all
 * of it from its row, and one job of it from the row under that, without
 * going to the Queue page and finding the same jobs there by name.
 */
test('a run and the jobs inside it take the Queue page’s controls', async ({ page, request }) => {
  // A queued run this fleet has a hand in, and its queued jobs.
  const response = await request.get(
    '/api/v1/workflow-runs?state=queued&managed=true&cancelling=false&limit=1&sort=queued_at&order=asc',
  );
  const { items } = await response.json();
  expect(items.length).toBeGreaterThan(0);
  const run = items[0];
  const number = run.run_number || run.github_run_id;
  const subject = `${run.repo} · ${run.workflow || 'workflow'} #${number}`;
  const jobsResponse = await request.get(
    `/api/v1/jobs?repo=${encodeURIComponent(run.repo)}&run_id=${run.github_run_id}&state=queued`,
  );
  const queuedJobs: { id: string; job_name: string; repo: string }[] = (await jobsResponse.json())
    .items;
  expect(queuedJobs.length).toBeGreaterThan(0);
  const ids = queuedJobs.map((job) => job.id);
  try {
    await goto(page, `/workflows?state=queued&repo=${encodeURIComponent(run.repo)}`, 'Workflows');
    const row = dataRows(runs(page))
      .filter({ hasText: `#${number}` })
      .first();
    await expect(row).toBeVisible();

    // Pause on the run's row is one press and a confirmation, and every
    // queued job of the run is paused by it. The row says so itself, and
    // pressing Pause again is refused with the reason.
    await row.getByRole('button', { name: `Pause: ${subject}`, exact: true }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Pause', exact: true }).click();
    await expect(row).toContainText(/paused/i);
    for (const id of ids) {
      const job = await (await request.get(`/api/v1/jobs/${id}`)).json();
      expect(job.state).toBe('queued');
      expect(job.provisioning).toBe('paused');
    }
    const pause = row.getByRole('button', {
      name: new RegExp(`^Pause: ${escapeRegExp(subject)}\\.`),
    });
    await expect(pause).toHaveAttribute('aria-disabled', 'true');
    await expect(pause).toHaveAccessibleName(/already paused/);

    // Inside the run, each job wears the hold, and Run now on one of them
    // lifts that job alone: the endpoint is the Queue page's own, and so is
    // the state it leaves behind.
    await row.getByRole('button', { name: 'Show jobs' }).click();
    const jobs = page.getByRole('table', { name: `Jobs in run #${number}` });
    await expect(jobs).toBeVisible();
    const first = queuedJobs[0];
    if (!first) throw new Error('expected at least one queued job');
    const jobRow = jobs.locator('tbody tr').filter({ hasText: first.job_name }).first();
    await expect(jobRow).toContainText('Paused');
    await jobRow
      .getByRole('button', { name: `Run now: ${first.job_name} in ${first.repo}`, exact: true })
      .click();
    await page.getByRole('dialog').getByRole('button', { name: 'Run now', exact: true }).click();
    await expect(jobRow).toContainText('Run now');
    const updated = await (await request.get(`/api/v1/jobs/${first.id}`)).json();
    expect(updated.state).toBe('queued');
    expect(updated.provisioning).toBe('');
    expect(updated.provision_now).toBe(true);
  } finally {
    await request.post('/api/v1/provisioning/bulk', { data: { ids, action: 'resume' } });
  }
});

/*
 * The list card. The Workflows page is band, the shared job filters and the
 * card: the workflows' tile, how many runs the view leaves over the title, the
 * level switch opposite, the status views as chips pressed one at a time, and
 * the grid bare inside. The chips carry no counts here: the band's figures
 * count jobs and the rows are runs, so a count would never be true of them.
 */
test('the card counts the runs the view leaves, the chips press one at a time and carry no count', async ({
  page,
}) => {
  await goto(page, '/workflows', 'Workflows');
  const card = page.locator('section.list-card');
  await expect(card.getByRole('heading', { name: 'All runs' })).toBeVisible();
  await expect(card.locator('.eyebrow')).toHaveText(`${FIXTURE.runningRuns} runs`);
  await expect(card.locator('.grid.bare')).toHaveCount(1);
  const chips = page.getByRole('group', { name: 'Filter jobs by status' });
  await expect(view(page, 'Running')).toHaveAttribute('aria-pressed', 'true');
  await expect(chips.locator('.count')).toHaveCount(0);

  await view(page, 'Finished').click();
  await expect(page).toHaveURL(/[?&]state=completed/);
  await expect(view(page, 'Running')).toHaveAttribute('aria-pressed', 'false');
  await view(page, 'Finished').click();
  await expect(view(page, 'All')).toHaveAttribute('aria-pressed', 'true');
  await expect(rowCount(page)).toContainText(`of ${FIXTURE.managedRuns} runs`);
});

test('the eyebrow is not left standing over an error', async ({ page }) => {
  await goto(page, '/workflows', 'Workflows');
  const eyebrow = page.locator('section.list-card .eyebrow');
  await expect(eyebrow).toContainText(/\d+ runs?/);
  await page.route('**/api/v1/workflow-runs?*', (route) => route.abort('connectionfailed'));
  await view(page, 'Finished').click();
  await expect(page.locator('section.list-card').getByRole('alert')).toBeVisible();
  await expect(eyebrow).toHaveCount(0);
});

/*
 * A re-run spends the fleet's capacity, and the drawer asks before it starts one.
 * This row sent it on the first press, under a label that promised every failed
 * job in the run when GitHub is asked for the one.
 */
test('re-running a job from its run names the job and asks first', async ({ page, request }) => {
  const failures: { items: { repo: string; job_name: string; run_number: number }[] } = await (
    await request.get('/api/v1/jobs?state=completed&conclusion=failure&limit=1')
  ).json();
  const job = failures.items[0];
  if (!job) throw new Error('expected a failed job in the demo fleet');
  let asked = 0;
  await page.route('**/api/v1/jobs/*/rerun', (route) => {
    asked += 1;
    return route.fulfill({ status: 202, json: { accepted: true, run_id: 1 } });
  });
  await goto(page, `/workflows?state=completed&repo=${encodeURIComponent(job.repo)}`, 'Workflows');
  const row = dataRows(runs(page))
    .filter({ hasText: `#${job.run_number}` })
    .first();
  await row.getByRole('button', { name: 'Show jobs' }).click();
  await page
    .getByRole('table', { name: `Jobs in run #${job.run_number}` })
    .getByRole('button', {
      name: `Run this job again: ${job.job_name} in ${job.repo}`,
      exact: true,
    })
    .first()
    .click();
  const dialog = page.getByRole('dialog', { name: 'Run this job again' });
  await expect(dialog).toContainText('together with any job that needs it');
  expect(asked, 'nothing is sent before the answer').toBe(0);
  await dialog.getByRole('button', { name: 'Run again' }).click();
  await expect(page.getByText('Re-run requested')).toBeVisible();
  expect(asked).toBe(1);
});

/*
 * Jobs and Workflows read one address, and both draw the same chips from it. A
 * chip for a filter the request leaves out says the list is narrower than it is.
 */
test('an address that asks what ran on a host at a time asks it of the runs too', async ({
  page,
}) => {
  const asked = page.waitForRequest((r) => new URL(r.url()).pathname === '/api/v1/workflow-runs');
  await goto(
    page,
    '/workflows?host_id=host_demoa&running_since=2026-01-01T00:00&running_until=2026-01-01T01:00',
    'Workflows',
  );
  const sent = new URL((await asked).url()).searchParams;
  expect(sent.get('host_id')).toBe('host_demoa');
  expect(sent.has('running_since') && sent.has('running_until')).toBe(true);
  const chips = page.getByRole('group', { name: 'Filters in effect' });
  await expect(chips).toContainText('demo-builder-1');
  await expect(chips).toContainText(/Running.* to /);
});
