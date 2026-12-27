/**
 * Several tabs of one fleet over plain HTTP.
 *
 * A browser allows six connections to one address and every tab shares them. A
 * live stream holds one for as long as it is open, and a runner's page holds a
 * second for its log, so tabs left open in the background used to leave none for
 * the one in front: it never loaded, with nothing on screen to say why.
 *
 * A headless browser calls every tab visible, so these tests say which is not.
 */
import { expect, test, type Page } from '@playwright/test';
import { dataRows, FIXTURE, goto, grid, readThrough, see } from './support/fixtures';

/** The streams this page has open: asked for, and neither finished nor let go. */
function openStreams(page: Page): Set<string> {
  const open = new Set<string>();
  const path = (url: string) => new URL(url).pathname;
  const isStream = (url: string) => /\/(events|logs)$/.test(path(url));
  page.on('request', (r) => isStream(r.url()) && open.add(path(r.url())));
  page.on('requestfailed', (r) => open.delete(path(r.url())));
  page.on('requestfinished', (r) => open.delete(path(r.url())));
  return open;
}

const RUNNER = `/runners/${FIXTURE.busyRunnerId}`;
const STREAMS = ['/api/v1/events', `/api/v1${RUNNER}/logs`];
const letGo = { timeout: 10_000 };

test('tabs left in the background do not stop the next one loading', async ({ context }) => {
  // Three runner tabs hold two streams each, which is every connection there is.
  const tabs: Page[] = [];
  for (let i = 0; i < 3; i++) {
    const tab = await context.newPage();
    const open = openStreams(tab);
    await goto(tab, RUNNER, FIXTURE.busyRunner);
    await expect.poll(() => [...open].sort()).toEqual(STREAMS);
    tabs.push(tab);
  }
  for (const tab of tabs) await see(tab, 'hidden');

  const front = await context.newPage();
  await goto(front, RUNNER, FIXTURE.busyRunner);
  await expect(front.locator('.connection')).toHaveAttribute('data-state', 'live');
});

test('a tab picks up its streams again when it is looked at, and raises no alarm about it', async ({
  page,
}) => {
  const open = openStreams(page);
  await goto(page, '/', 'Overview');
  await expect(page.locator('.connection')).toHaveAttribute('data-state', 'live');
  await see(page, 'hidden');
  await expect.poll(() => [...open], letGo).toEqual([]);

  // Everything the page says while it comes back, however briefly.
  await page.evaluate(() => {
    const said = ((window as unknown as { said: string[] }).said = []) as string[];
    const note = () => said.push(document.body.innerText);
    new MutationObserver(note).observe(document.body, {
      subtree: true,
      childList: true,
      characterData: true,
    });
  });
  await see(page, 'visible');
  await expect(page.locator('.connection')).toHaveAttribute('data-state', 'live');
  const said = await page.evaluate(() => (window as unknown as { said: string[] }).said.join('\n'));
  expect(said).toContain('Connecting');
  expect(said).not.toMatch(/interrupted|Reconnecting|Offline/);
});

// A tab in the background is a word in a row of tabs, and it holds no stream, so a
// fault raised after it was left was not on it until somebody looked.
test('a tab in the background goes on counting errors, in its title', async ({ page }) => {
  let reads = 0;
  let errors = 1;
  await page.route(/\/api\/v1\/problems$/, (route) => {
    reads += 1;
    const items = Array.from({ length: errors }, (_, i) => ({
      code: `x.${i}`,
      severity: 'error',
      title: `it is odd ${i}`,
      audience: 'fleet',
    }));
    return route.fulfill({ json: { ok: false, items } });
  });
  await silence(page);
  await page.clock.install();
  await goto(page, '/runners', 'Runners');
  await expect(page).toHaveTitle('(1) Runners · Zoomies');

  // One that can be seen has the stream for this.
  const before = reads;
  await page.clock.fastForward(61_000);

  await see(page, 'hidden');
  errors = 3;
  await page.clock.fastForward(61_000);
  await expect(page).toHaveTitle('(3) Runners · Zoomies');
  // A read made while it could be seen would have arrived by now.
  expect(reads).toBe(before + 1);
  // Not an answer to forget what was known.
  await page.route(/\/api\/v1\/problems$/, (route) => route.abort('connectionfailed'));
  await page.clock.fastForward(61_000);
  await expect(page).toHaveTitle('(3) Runners · Zoomies');
});

test('a log let go in the background is attached again, once', async ({ page }) => {
  const open = openStreams(page);
  const logs: string[] = [];
  page.on('request', (r) => {
    if (r.url().includes('/logs?')) logs.push(r.url());
  });
  await goto(page, RUNNER, FIXTURE.busyRunner);
  await expect.poll(() => [...open].sort()).toEqual(STREAMS);
  await see(page, 'hidden');
  await expect.poll(() => [...open], letGo).toEqual([]);

  await see(page, 'visible');
  await expect.poll(() => [...open].sort()).toEqual(STREAMS);
  await see(page, 'visible');
  await expect(page.getByText('Waiting for build output', { exact: true })).toBeVisible();
  // The same request both times: one that asked for more on the way back would be
  // sent lines from before anything on screen, and show them all again.
  expect(logs).toHaveLength(2);
  expect(logs[1]).toBe(logs[0]);
});

test('a tab opened in the background and looked at later reads its lists again', async ({
  page,
}) => {
  // It heard nothing while it was hidden, so it has no event to resume from and
  // the list it loaded may be hours old.
  await page.addInitScript(() => {
    Object.defineProperty(document, 'visibilityState', {
      configurable: true,
      get: () => 'hidden',
    });
  });
  let lists = 0;
  let details = 0;
  page.on('request', (r) => {
    const { pathname } = new URL(r.url());
    if (pathname === '/api/v1/jobs') lists += 1;
    if (/^\/api\/v1\/jobs\/job_[^/]+$/.test(pathname)) details += 1;
  });
  const open = openStreams(page);
  await goto(page, '/jobs', 'Jobs');
  await dataRows(grid(page, 'Jobs')).first().click();
  await expect(page.getByRole('dialog')).toBeVisible();
  expect([...open]).toEqual([]);
  const before = lists;
  expect(details).toBe(0);

  await see(page, 'visible');
  await expect.poll(() => lists).toBeGreaterThan(before);
  await expect.poll(() => details).toBe(1);
});

test('a runner deleted while the tab was away keeps its page, and says it has gone', async ({
  page,
}) => {
  // Its log exists nowhere else by then, so an error in place of the page would
  // take away the one copy.
  await page.route('**/api/v1/events*', (route) => route.abort('connectionfailed'));
  await goto(page, RUNNER, FIXTURE.busyRunner);
  await expect(page.getByText('Waiting for build output', { exact: true })).toBeVisible();
  await page.route(`**/api/v1${RUNNER}`, (route) =>
    route.fulfill({
      status: 404,
      contentType: 'application/json',
      body: JSON.stringify({ error: { code: 'not_found', message: 'No such runner.' } }),
    }),
  );
  await page.unroute('**/api/v1/events*');
  await page.evaluate(() => window.dispatchEvent(new Event('focus')));
  await expect(page.getByText('This runner has been removed')).toBeVisible({ timeout: 15_000 });
  await expect(page.getByText('Waiting for build output', { exact: true })).toBeVisible();
});

let wakings = 0;

/** Wake the tab, and answer the stream it opens for that with these frames, once. */
async function hear(page: Page, frames: [kind: string, data: unknown][]): Promise<void> {
  const mark = `woken=${++wakings}`;
  let said = false;
  // Laid over the rule it replaces, never after taking that one away: the page tries again
  // on its own, and in the gap it reached the real stream and was never told any of this.
  // Only the stream the waking opened is answered. One of the page's own, answered a moment
  // before, is closed by the waking with its frames unread. The mark is new each time, since
  // the browser asks again for the last one.
  await page.route('**/api/v1/events*', (route) => {
    if (said || !route.request().url().includes(mark)) return route.abort('connectionfailed');
    said = true;
    return route.fulfill({
      contentType: 'text/event-stream',
      body: frames
        .map(([kind, data]) => `event: ${kind}\ndata: ${JSON.stringify(data)}\n\n`)
        .join(''),
    });
  });
  // More than once only while nothing has asked: a stream still up is left alone.
  await expect(async () => {
    await page.evaluate((mark) => {
      const Real = window.EventSource;
      window.EventSource = class extends Real {
        constructor(url: string | URL) {
          super(`${url}${String(url).includes('?') ? '&' : '?'}${mark}`);
        }
      };
      window.dispatchEvent(new Event('focus'));
      window.EventSource = Real;
    }, mark);
    await expect.poll(() => said, { timeout: 1_000 }).toBe(true);
  }).toPass();
}

const silence = (page: Page) =>
  page.route('**/api/v1/events*', (route) => route.abort('connectionfailed'));

test('a build log on the page stays there, whatever the controller says next', async ({ page }) => {
  await silence(page);
  await goto(page, RUNNER, FIXTURE.busyRunner);
  const log = page.getByText('Waiting for build output', { exact: true });
  await expect(log).toBeVisible();
  let now = {};
  await page.route(`**/api/v1${RUNNER}`, async (route) => {
    const { current_job: _job, current_job_id: _id, ...row } = await (await route.fetch()).json();
    await route.fulfill({ json: { ...row, ...now } });
  });
  await page.route(/\/api\/v1\/runners(\?|$)/, async (route) => {
    const list = await (await route.fetch()).json();
    list.items = list.items.filter((r: { id: string }) => r.id !== FIXTURE.busyRunnerId);
    await route.fulfill({ json: list });
  });
  // The same viewer throughout: another one would start with none of the lines.
  await log.evaluate((el) => el.setAttribute('data-first', ''));

  // A runner that failed under its job can still be read; so can one whose host
  // came back after it was given up. One that has finished cannot.
  for (const [badge, answer] of [
    ['Failed', { state: 'failed', logs_available: true }],
    ['Failed', { state: 'failed', logs_available: false }],
    ['Idle', { state: 'idle', logs_available: true }],
    ['Removed', { state: 'removed', logs_available: false }],
  ] as const) {
    now = answer;
    const read = page.waitForResponse(`**/api/v1${RUNNER}`);
    await hear(page, [['resync', {}]]);
    await (await read).finished();
    await expect(page.locator('main').getByText(badge).first()).toBeVisible();
    await expect(page.locator('[data-first]')).toBeVisible();
    await expect(page.getByText('Live output is unavailable')).toHaveCount(0);
    await expect(page.getByText('Runner diagnostics', { exact: true })).toHaveCount(1);
  }
  // The log is kept, and not the job with it: it is over, and would read as running.
  await expect(page.getByText('No current job is recorded for this runner.')).toBeVisible();
});

for (const [kind, path, name] of [
  ['runner.updated', RUNNER, FIXTURE.busyRunner],
  ['machine.updated', `/machines/${FIXTURE.readyMachineId}`, FIXTURE.readyMachine],
  ['provider.updated', `/providers/${FIXTURE.providerId}`, FIXTURE.provider],
] as const) {
  test(`${kind} is not undone by the answer to an older question`, async ({ page }) => {
    await silence(page);
    await goto(page, path, name);
    const row = await (await page.request.get(`/api/v1${path}`)).json();
    await page.route(`**/api/v1${path}`, async (route) => {
      await expect(page.getByRole('heading', { level: 1, name: 'renamed-since' })).toBeVisible();
      await route.fulfill({ json: row });
    });
    const read = page.waitForResponse(`**/api/v1${path}`);
    await hear(page, [
      ['resync', {}],
      [kind, { ...row, name: 'renamed-since' }],
    ]);
    await (await read).finished();
    await page.evaluate(
      () => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))),
    );
    await expect(page.getByRole('heading', { level: 1, name: 'renamed-since' })).toBeVisible();
  });
}

test('a late answer about one runner does not land on the page of the next', async ({ page }) => {
  await silence(page);
  await goto(page, RUNNER, FIXTURE.busyRunner);
  let answer = () => {};
  const held = new Promise<void>((done) => (answer = done));
  let asked = false;
  await page.route(`**/api/v1${RUNNER}`, async (route) => {
    asked = true;
    await held;
    await route
      .fulfill({ status: 404, json: { error: { code: 'not_found', message: 'Gone.' } } })
      .catch(() => undefined);
  });
  await hear(page, [['resync', {}]]);
  await expect.poll(() => asked).toBe(true);
  await page.evaluate(() => {
    history.pushState({}, '', '/runners/run_demo01');
    window.dispatchEvent(new PopStateEvent('popstate'));
  });
  await expect(page.getByRole('heading', { level: 1 })).toContainText('demo01');
  answer();
  await page.waitForLoadState('networkidle');
  await expect(page.getByText('This runner has been removed')).toHaveCount(0);
});

test('a host page gets over a failed read, and says when its host has gone', async ({ page }) => {
  const path = '**/api/v1/hosts/host_demoa';
  await silence(page);
  await page.route(path, (route) =>
    route.fulfill({ status: 500, json: { error: { code: 'internal', message: 'Not just now.' } } }),
  );
  await goto(page, '/hosts/host_demoa', FIXTURE.busyRunnerHost);
  await expect(page.getByText('Not just now.')).toBeVisible();

  await page.unroute(path);
  await hear(page, [['resync', {}]]);
  await expect(page.getByText('Not just now.')).toHaveCount(0);

  await page.route(path, (route) =>
    route.fulfill({
      status: 404,
      json: { error: { code: 'not_found', message: 'No such host.' } },
    }),
  );
  await hear(page, [['resync', {}]]);
  await expect(page.getByText('No such host.')).toBeVisible();
});

/** Show the demo fleet's hosts as `change` leaves them. */
const hostsAs = (page: Page, change: (hosts: { id: string }[]) => { id: string }[]) =>
  page.route(/\/api\/v1\/hosts(\?|$)/, async (route) => {
    const read = await readThrough(route);
    if (!read) return;
    await route.fulfill({ json: { ...read.body, items: change(read.body.items) } });
  });

// The page kept its own last copy of the host, which still said Connected, with
// free slots, above the sentence that said there was no such host.
test('a host page stops describing a host that has been deleted', async ({ page }) => {
  await silence(page);
  await goto(page, '/hosts/host_demoa', FIXTURE.busyRunnerHost);
  const now = page.getByRole('region', { name: 'Taking work' });
  await expect(now).toBeVisible();

  await hostsAs(page, (hosts) => hosts.filter((h) => h.id !== 'host_demoa'));
  await page.route('**/api/v1/hosts/host_demoa', (route) =>
    route.fulfill({
      status: 404,
      json: { error: { code: 'not_found', message: 'No such host.' } },
    }),
  );
  await hear(page, [['host.deleted', { id: 'host_demoa' }]]);
  await expect(page.getByText('No such host.')).toBeVisible();
  await expect(now).toHaveCount(0);
});

// The machine was read once, so a drain pressed while the page was open left it
// promising that the host could be uncordoned.
test('a host page hears that the machine under it is on its way out', async ({ page }) => {
  await silence(page);
  await hostsAs(page, (hosts) =>
    hosts.map((h) =>
      h.id === 'host_demoa' ? { ...h, cordoned: true, machine_id: 'mach_under' } : h,
    ),
  );
  const machine = { id: 'mach_under', name: 'm', state: 'ready' };
  await page.route('**/api/v1/machines/mach_under', (route) => route.fulfill({ json: machine }));
  await goto(page, '/hosts/host_demoa', FIXTURE.busyRunnerHost);
  const now = page.getByRole('region', { name: 'Taking work' });
  await expect(now).toContainText('until it is uncordoned');

  await hear(page, [['machine.updated', { ...machine, state: 'draining' }]]);
  await expect(now).toContainText('This host is a machine Zoomies created. It is draining');
});
