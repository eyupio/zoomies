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
import { dataRows, FIXTURE, goto, grid } from './support/fixtures';

async function see(page: Page, state: 'visible' | 'hidden'): Promise<void> {
  await page.evaluate((next) => {
    Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => next });
    document.dispatchEvent(new Event('visibilitychange'));
  }, state);
}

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

test('a log let go in the background is attached again, once', async ({ page }) => {
  const open = openStreams(page);
  await goto(page, RUNNER, FIXTURE.busyRunner);
  await expect.poll(() => [...open].sort()).toEqual(STREAMS);
  await see(page, 'hidden');
  await expect.poll(() => [...open], letGo).toEqual([]);

  let logs = 0;
  page.on('request', (r) => {
    if (r.url().includes('/logs?')) logs += 1;
  });
  await see(page, 'visible');
  await expect.poll(() => [...open].sort()).toEqual(STREAMS);
  await see(page, 'visible');
  await expect(page.getByText('Waiting for build output', { exact: true })).toBeVisible();
  expect(logs).toBe(1);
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
