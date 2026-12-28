// Captures the screenshots docs/ and README.md embed.
//
// They are taken from the real binary, not a mock or a design file: the same
// controller the Playwright suite drives, with the demo fleet seeded,
// authentication on and an administrator signed in. A screenshot therefore
// cannot show a page the product does not have, and refreshing them after a
// UI change is one command:
//
//   make screenshots                                 writes docs/screenshots/*.webp
//   node tests/support/screenshots.mjs DIR           writes them somewhere else
//   node tests/support/screenshots.mjs DIR hosts,usage  only the shots named
//
// Set ZOOMIES_SCREENSHOT_STYLE=mission-control to capture Mission Control, into
// docs/screenshots/mission-control; without it the pass is Classic, into
// docs/screenshots. Either way each pass stores the look it is photographing
// (support/look.mjs) and stops if a page opens on any other: an empty browser is
// dark Mission Control whatever the system says, so emulating a colour scheme and
// leaving the rest to the defaults would file the wrong pictures under each name.
//
// Each theme gets a controller of its own. The fixture is placed relative to
// the moment it is seeded and the scheduler starts working on it at once --
// idle runners drain, silent hosts turn unhealthy -- so every page is captured
// in the first seconds of a controller's life, while the fleet still looks like
// the morning the seed describes.
//
// The files are lossless WebP at under half the size of the PNGs Playwright
// takes, so a page weighs about as much as a photograph rather than a small
// binary. The encoding is Pillow's (`pip install pillow`): the browser can write
// lossless WebP itself but compresses it six times worse, and the site already
// needs a Python environment to build.

import { spawn, spawnSync } from 'node:child_process';
import { controllerEnv } from './controller.mjs';
import { encodeWebp } from './webp.mjs';
import { assertLook, rememberLook, storedLook } from './look.mjs';
import { createHmac, randomUUID } from 'node:crypto';
import { existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { chromium, devices } from '@playwright/test';

const PORT = 8097;
const root = resolve(import.meta.dirname, '..', '..', '..');
const binary = join(root, 'zoomies');
const screenshotStyle =
  process.env.ZOOMIES_SCREENSHOT_STYLE === 'mission-control' ? 'mission-control' : 'classic';
const outDir = resolve(
  process.argv[2] ??
    join(root, 'docs', 'screenshots', ...(screenshotStyle === 'classic' ? [] : [screenshotStyle])),
);
/** Shot names to capture, for a change to one page; empty means every shot. */
const only = (process.argv[3] ?? '').split(',').filter(Boolean);

/** The administrator every shot is signed in as. The database is thrown away. */
const ADMIN = { username: 'alice', password: 'screenshots-only-not-a-secret' };

/** A common laptop, at retina density so the text survives being scaled down. */
const DESKTOP = { width: 1440, height: 900 };
const SCALE = 2;
/** Long enough for the event stream to fill the panels the first fetch does not. */
const SETTLE_MS = 750;

/** Identifiers from internal/controller/seed.go, so a shot can open a detail page. */
const FIXTURE = {
  linuxPool: 'pool_demolinux',
  busyRunner: 'run_demo00',
  // The machine still on its way, rather than the one that finished: a
  // timeline whose last row is still counting is what that page is for.
  buildingMachine: 'mach_demo02',
  installationID: 7654321,
  org: 'acme',
  webhookSecret: 'demo-webhook-secret',
};

/**
 * What is captured. `heading` is the <h1> that proves the route rendered;
 * `prepare` puts the page into the state worth showing after it has settled;
 * `kennel` marks a shot of Kennel Club, which is off until it is turned on and
 * has nothing to show until it has made its first pass, so those are taken last,
 * after everything else, once it has (see `turnOnKennelClub`);
 * `path` may be a function of the signed-in request context, for a page whose
 * address is only known once the fleet has been read; `clip` names a region to
 * photograph instead of the whole page, or finds the element when it is not a
 * named region; `device`
 * gives the shot a browser context of its own -- a phone, or a desktop whose
 * `prepare` changes a per-operator preference that must not follow the shots
 * captured after it; `signedOut` keeps the session cookie out of that
 * context, for the one page that is only shown to nobody; `updates` takes the
 * shot from a controller that says it is a release behind two others (see
 * `updatesEnv`); `stub` puts routes on the page before it loads, for a state
 * the seeded fleet cannot be in (an empty list, a failed fetch, a first run);
 * `noRows` says the grid in the shot is empty on purpose, so `settle` does not
 * wait for a row that will never arrive.
 */
const SHOTS = [
  { name: 'appearance', path: '/settings/appearance', heading: 'Appearance' },
  {
    name: 'appearance-mobile',
    path: '/settings/appearance',
    heading: 'Appearance',
    device: {
      viewport: { width: 375, height: 900 },
      isMobile: true,
      hasTouch: true,
      deviceScaleFactor: SCALE,
    },
  },
  { name: 'overview', path: '/', heading: 'Overview' },
  {
    name: 'overview-phone-375',
    path: '/',
    heading: 'Overview',
    device: {
      viewport: { width: 375, height: 900 },
      isMobile: true,
      hasTouch: true,
      deviceScaleFactor: SCALE,
    },
  },
  // The command centre is an immersive page, so the shot is the whole screen
  // it would fill on a second monitor, bar included. `noRows` because it has no
  // table: its hosts are lanes. A little taller than a laptop, because at 900
  // pixels the rail's foot cuts the link under its last problem in half.
  {
    name: 'command',
    path: '/command',
    heading: 'Command centre',
    noRows: true,
    device: { viewport: { width: DESKTOP.width, height: 960 }, deviceScaleFactor: SCALE },
  },
  {
    name: 'command-phone-375',
    path: '/command',
    heading: 'Command centre',
    noRows: true,
    device: {
      viewport: { width: 375, height: 900 },
      isMobile: true,
      hasTouch: true,
      deviceScaleFactor: SCALE,
    },
  },
  // States the seeded fleet is never in, and the theme has to survive: a fleet
  // that has run nothing, a fetch that has not answered, a fetch that failed,
  // and lists with nothing in them. Each stubs only what the state needs, so
  // the rest of the page is still the real product.
  {
    name: 'overview-first-run',
    path: '/',
    heading: 'Overview',
    noRows: true,
    // Its own context: the checklist retires for good in a browser that has
    // seen a job of this fleet's, and the shared one has by now.
    device: { viewport: DESKTOP, deviceScaleFactor: SCALE },
    // No job in the counters and none on record, because the checklist asks both
    // before it says a fleet has run nothing. The stream is held rather than
    // refused: nothing arrives to retire the checklist, and the page does not
    // add that its live updates are interrupted.
    stub: async (page) => {
      await page.route('**/api/v1/events*', () => {});
      await page.route('**/api/v1/jobs?*', (route) =>
        route.fulfill({ json: { items: [], total: 0 } }),
      );
      await page.route('**/api/v1/stats*', async (route) => {
        const response = await route.fetch();
        const stats = await response.json();
        await route.fulfill({
          response,
          json: {
            ...stats,
            fleet: { ...stats.fleet, queued_jobs: 0, running_jobs: 0, completed: 0 },
            // The Overview's running figure is this fleet's busy runners.
            runners: { ...stats.runners, busy: 0 },
            hosts: {
              ...stats.hosts,
              used: Math.max(0, stats.hosts.used - stats.runners.busy),
            },
          },
        });
      });
    },
    // The ordinary Overview has the same <h1>, so without this the shot goes
    // wrong and nothing says so.
    async prepare(page) {
      await page.getByRole('heading', { name: 'Finish setting up', exact: true }).waitFor();
    },
  },
  {
    name: 'overview-loading',
    path: '/',
    heading: 'Overview',
    noRows: true,
    // The first fetch never answers, which is the loading state. Nothing is
    // refused: this is what the page looks like before the fleet arrives.
    stub: async (page) => {
      await page.route('**/api/v1/events*', () => {});
      await page.route('**/api/v1/stats*', () => {});
    },
  },
  {
    name: 'overview-error',
    path: '/',
    heading: 'Overview',
    noRows: true,
    // The fleet fetch fails. This is a different state from a stream that has
    // gone quiet: the page says it could not read the fleet rather than
    // showing a stale figure as though it were current.
    stub: async (page) => {
      await page.route('**/api/v1/events*', (route) => route.abort());
      await page.route('**/api/v1/stats*', (route) =>
        route.fulfill({
          status: 500,
          contentType: 'application/json',
          body: JSON.stringify({
            error: { code: 'internal_error', message: 'the fleet could not be read' },
          }),
        }),
      );
    },
  },
  {
    name: 'pools-empty',
    path: '/pools',
    heading: 'Pools',
    noRows: true,
    // Tall enough for the whole of the button the empty state offers.
    device: { viewport: { width: DESKTOP.width, height: 1000 }, deviceScaleFactor: SCALE },
    // No pools at all: the state a new fleet is in, and the one the empty
    // state's own words are written for.
    stub: async (page) => {
      await page.route('**/api/v1/pools*', (route) =>
        route.request().method() === 'GET'
          ? route.fulfill({ json: { items: [] } })
          : route.continue(),
      );
    },
  },
  {
    name: 'jobs-no-results',
    path: '/jobs?repo=acme%2Fnothing-here',
    heading: 'Jobs',
    noRows: true,
    // A filter that matches nothing is not an empty fleet, and says so. Tall
    // enough for the sentence saying what to do next: scrolled to it, the page's
    // black band showed through the top bar as a smear.
    device: { viewport: { width: DESKTOP.width, height: 1100 }, deviceScaleFactor: SCALE },
  },
  {
    name: 'activity',
    path: '/',
    heading: 'Overview',
    // Its own context: this shot widens the matrix, and the range is a
    // per-operator preference, so on the shared one the two Overview shots
    // taken after it would be photographed showing a year.
    device: { viewport: DESKTOP, deviceScaleFactor: SCALE },
    async prepare(page) {
      // The matrix lives in the History disclosure, which opens closed: the
      // page is a calm first screen and history is a thing an operator asks for.
      await page.locator('#history > summary').click();
      const matrix = page.getByRole('region', { name: 'Activity matrix', exact: true });
      // The matrix opens on today, hour by hour, and this shot is of a day
      // and the hours inside it -- so it takes the range that draws days.
      await matrix.getByRole('button', { name: /^1y/ }).click();
      // A square named for a weekday is the year's grid having arrived; the
      // hourly one it replaces names a time of day.
      await matrix
        .getByRole('gridcell', { name: /^\w+day,? \d/ })
        .first()
        .waitFor();
      // The newest square with jobs in it is the one tab stop; selecting it
      // opens the day under the grid, hour by hour.
      await matrix.locator('[role="gridcell"][tabindex="0"]').click();
      await matrix.getByRole('img', { name: /^Hour by hour:/ }).waitFor();
      // The pointer is still on the square, and its tooltip would cover the
      // header; the detail under the grid is what this shot is of.
      await page.mouse.move(0, 0);
    },
    clip: 'Activity matrix',
  },
  {
    name: 'problems',
    path: '/',
    heading: 'Overview',
    async prepare(page) {
      await page.getByRole('button', { name: /^Problems\./ }).click();
      await page.getByRole('dialog', { name: 'Problems' }).waitFor();
    },
  },
  {
    name: 'command-palette',
    path: '/',
    heading: 'Overview',
    async prepare(page) {
      await page.keyboard.press('Control+k');
      const palette = page.getByRole('dialog', { name: 'Command palette' });
      await palette.waitFor();
      await palette.getByRole('combobox').fill('demo');
    },
  },
  {
    name: 'pools',
    path: '/pools',
    heading: 'Pools',
    // A little taller, so the folded box at the foot is not sliced through its words.
    device: { viewport: { width: DESKTOP.width, height: 940 }, deviceScaleFactor: SCALE },
  },
  { name: 'pool', path: `/pools/${FIXTURE.linuxPool}` },
  { name: 'runners', path: '/runners', heading: 'Runners' },
  {
    // A runner that was lent memory, and the card its pill opens: the figures, the
    // bar, and the sentence that says why. The pointer is left on the pill because
    // the card is what the shot is of.
    name: 'runners-memory',
    path: '/runners',
    heading: 'Runners',
    async prepare(page) {
      const pill = page.getByRole('button', { name: /Lent .* of memory/ }).first();
      await pill.scrollIntoViewIfNeeded();
      // The page redraws a row when a live-update frame lands, and a pill that is
      // redrawn under a pointer that has not moved gets no new hover, so its card
      // stays shut. A full run is long enough to meet one, which is how this shot
      // failed now and then. Taking the pointer off and putting it back is what a
      // person would do, so that is what is retried.
      const card = page.locator('.memory-badge-tip .bubble:popover-open');
      for (let attempt = 0; attempt < 4; attempt++) {
        await pill.hover();
        try {
          await card.waitFor({ timeout: 5000 });
          return;
        } catch {
          await page.mouse.move(0, 0);
        }
      }
      await pill.hover();
      await card.waitFor();
    },
  },
  {
    name: 'runner-history',
    path: '/runners',
    heading: 'Runners',
    async prepare(page) {
      // The activity chart is folded inside Fleet context, so open the outer
      // fold first; the inner summary is not clickable while it is shut.
      await page.locator('details.fleet-context > summary').click();
      await page
        .getByText('Explore fleet activity over the last 24 hours', { exact: true })
        .click();
      await page
        .getByRole('region', { name: 'Fleet activity', exact: true })
        .scrollIntoViewIfNeeded();
      // Scrolling brings a legend row under the pointer that opened the
      // panel, and a row under the pointer singles its figure out and steps
      // the others back. The shot is of the chart at rest.
      await page.mouse.move(0, 0);
    },
  },
  { name: 'queue', path: '/queue', heading: 'Queue' },
  { name: 'runner', path: `/runners/${FIXTURE.busyRunner}` },
  { name: 'jobs', path: '/jobs', heading: 'Jobs' },
  { name: 'workflows', path: '/workflows', heading: 'Workflows' },
  {
    name: 'jobs-mobile',
    path: '/jobs',
    heading: 'Jobs',
    device: {
      viewport: { width: 375, height: 900 },
      isMobile: true,
      hasTouch: true,
      deviceScaleFactor: SCALE,
    },
  },
  {
    name: 'job',
    path: '/jobs?failed=true',
    heading: 'Jobs',
    async prepare(page) {
      // A job that failed on a step of its own, rather than the one whose
      // runner died under it: the drawer names the step and links its log.
      const rows = page.getByRole('grid', { name: 'Jobs' }).locator('tbody tr[data-row]');
      await rows
        .filter({ hasText: 'Failure' })
        .filter({ hasNotText: 'Runner lost' })
        .first()
        .click();
      await page.getByRole('dialog').waitFor();
    },
  },
  { name: 'usage', path: '/usage', heading: 'Usage' },
  {
    name: 'hosts',
    path: '/hosts',
    heading: 'Hosts',
    // Its own context, and the map open: the page folds it away until it is
    // asked for, the choice is remembered per browser, and a shot of a Hosts
    // page without it would not show what the captions beside it describe.
    // The shared context must not inherit that, or the host-runner-sizes shot
    // after this one would be taken with the map open.
    device: { viewport: DESKTOP, deviceScaleFactor: SCALE },
    async prepare(page) {
      await page.getByRole('button', { name: 'Host capacity map', exact: true }).click();
      await page.getByRole('region', { name: 'Host capacity map', exact: true }).waitFor();
      // The cards sit below the map, off the first screen, so the pill link, its
      // chevron and the line naming what is wrong would never be in the picture.
      // Scrolled so that the list's heading and each card's header are on screen,
      // with the heading clear of the translucent top bar. The pointer is parked on the top bar: wherever
      // it was left lands on a card after the scroll and opens its tooltip.
      await page.getByRole('article', { name: 'demo-builder-1', exact: true }).evaluate((el) => {
        window.scrollBy(0, el.getBoundingClientRect().top - 150);
      });
      // Cards open closed. One is opened so that the picture shows both what a
      // card says at a glance and what is behind its Details button; it is the
      // middle one, so the closed cards on either side show what the rest look
      // like beside it.
      await page.getByRole('button', { name: 'Details for demo-builder-1' }).click();
      await page.getByRole('region', { name: 'Tags on demo-builder-1' }).waitFor();
      // The detail fades in, and a picture taken mid-fade is half a picture.
      await page.waitForTimeout(400);
      await page.mouse.move(700, 40);
    },
  },
  { name: 'providers', path: '/providers', heading: 'Providers' },
  {
    name: 'machine',
    path: `/machines/${FIXTURE.buildingMachine}`,
    // The seed's last step begins some seconds after the controller does, and until
    // then the timeline ends in the future.
    async prepare(page) {
      await page.getByText('0ms', { exact: true }).waitFor({ state: 'detached', timeout: 90_000 });
    },
  },
  { name: 'installations', path: '/installations', heading: 'Installations' },
  {
    name: 'migrate',
    path: '/migrate',
    heading: 'Migrate repositories',
    // The demo's App was not made with the migration option, and the notice
    // saying so is tall enough to push either the diff or the step list out.
    stub: async (page) => {
      await page.route('**/api/v1/migrations/plan', async (route) => {
        const response = await route.fetch();
        const plan = await response.json();
        await route.fulfill({ response, json: { ...plan, missing_permissions: [] } });
      });
    },
    async prepare(page) {
      // The review step: the exact diff, and the jobs it will not touch.
      await page.getByRole('radio', { name: 'acme', exact: false }).waitFor();
      for (let step = 0; step < 4; step++) {
        await page.getByRole('button', { name: 'Next' }).click();
      }
      await page.getByRole('heading', { level: 2, name: 'Review' }).waitFor();
      // Scrolled so that the step list, the count, the whole of the first diff
      // and the job left alone under it are in view.
      await page
        .getByText(/left alone in this repository/)
        .first()
        .click();
      await page.getByText(/jobs\s+across/).evaluate((el) => {
        window.scrollBy(0, el.getBoundingClientRect().top - 66);
      });
      await page.mouse.move(0, 0);
    },
  },
  {
    name: 'ai-context',
    path: '/ai-context',
    heading: 'AI Context',
    async prepare(page) {
      // Two saved drafts, so the page shows what an installation's list looks
      // like before anything is published. Created through the same API the
      // wizard uses; a repeat in the second colour scheme is a fresh database.
      await seedAIContextDrafts(page, ['acme/widgets', 'acme/api']);
      await page.reload({ waitUntil: 'domcontentloaded' });
      await page.getByRole('heading', { level: 2, name: 'acme/widgets' }).waitFor();
    },
  },
  {
    name: 'ai-context-wizard',
    path: '/ai-context/setup',
    heading: 'Enable repositories',
    async prepare(page) {
      // The review step: what will be saved, and every path setup will touch.
      await page.getByLabel('GitHub installation').selectOption({ label: FIXTURE.org });
      await page.getByRole('checkbox', { name: 'acme/site', exact: true }).check();
      await page.getByRole('checkbox', { name: 'acme/docs', exact: true }).check();
      for (let step = 0; step < 5; step++) {
        await page.getByRole('button', { name: 'Next', exact: true }).click();
      }
      await page.getByRole('heading', { name: 'Repository setup paths' }).waitFor();
    },
  },
  {
    name: 'ai-context-owners',
    path: '/ai-context',
    heading: 'AI Context',
    async prepare(page) {
      // Somebody to delegate to who is not an administrator.
      const made = await page.request.post('/api/v1/users', {
        headers: { Origin: new URL(page.url()).origin },
        data: {
          username: 'bob',
          display_name: 'Bob Chen',
          password: 'screenshots-only-not-a-secret',
          role: 'viewer',
        },
      });
      if (made.status() !== 201 && made.status() !== 409) {
        throw new Error(`creating the owner returned ${made.status()}: ${await made.text()}`);
      }
      await page.getByText('Installation owners', { exact: true }).click();
      await page.getByRole('button', { name: `Owners of ${FIXTURE.org}` }).click();
      const dialog = page.getByRole('dialog', { name: 'Installation owners' });
      await dialog.getByRole('checkbox', { name: /Bob Chen/ }).check();
    },
  },
  { name: 'audit', path: '/audit', heading: 'Audit' },
  // The section's rail beside the page that has a table on it.
  { name: 'settings', path: '/settings/users', heading: 'Users' },
  { name: 'eli-providers', path: '/settings/assistant', heading: 'Eli assistant' },
  {
    name: 'eli-chat',
    path: '/',
    heading: 'Overview',
    device: { viewport: DESKTOP, deviceScaleFactor: SCALE },
    async prepare(page) {
      const { items } = await (
        await page.request.get('/api/v1/assistant/personal/providers')
      ).json();
      const demo = items.find((provider) => provider.kind === 'fake');
      if (!demo) throw new Error('The demo model is missing');
      const enabled = await page.request.patch(`/api/v1/assistant/personal/providers/${demo.id}`, {
        headers: { Origin: BASE_URL },
        data: { fleet_access: true },
      });
      if (!enabled.ok()) throw new Error(`enabling fleet access returned ${enabled.status()}`);
      await page.getByRole('button', { name: 'Ask Eli', exact: true }).click();
      const panel = page.getByRole('dialog', { name: 'Eli assistant' });
      await panel.getByRole('button', { name: 'Expanded', exact: true }).click();
      const message = panel.getByRole('textbox', { name: 'Message' });
      await message.fill('How is the fleet doing right now?');
      await message.press('Enter');
      await panel
        .getByRole('article', { name: 'Eli', exact: true })
        .getByRole('list', { name: 'What Eli looked at' })
        .waitFor();
      await panel.getByText('Fleet summary', { exact: true }).waitFor();
      await panel.getByText('Next step', { exact: true }).waitFor();
    },
  },
  {
    // The hub as it opens: what needs the person, over the two sections that stay
    // one line each until they are asked for.
    name: 'eli-repairs',
    path: '/repairs',
    heading: 'Eli repairs',
    repairs: true,
    device: { viewport: { width: DESKTOP.width, height: 1200 }, deviceScaleFactor: SCALE },
    async prepare(page) {
      await page.getByRole('region', { name: 'Needs you' }).waitFor();
      await page.getByRole('region', { name: 'Automatic repairs' }).waitFor();
    },
  },
  {
    // A repair the repository's own policy started: how it ended, and the card that says
    // where that policy stands and stops it.
    name: 'eli-repair-automatic',
    path: (api) => repairAttemptPath(api, 109),
    heading: 'Cap the retry budget in the gateway client',
    repairs: true,
    device: { viewport: { width: DESKTOP.width, height: 1300 }, deviceScaleFactor: SCALE },
    async prepare(page) {
      await page
        .getByRole('region', { name: 'Automatic repairs on acme/gateway' })
        .getByText('Automatic repairs are on.')
        .waitFor();
    },
  },
  {
    // The repair page for a failure Eli cannot yet act on: the failure it is about,
    // what stands in the way, and what to do about it.
    name: 'eli-repair-readiness',
    path: '/repairs/new?repo=acme/widgets&pull=42',
    heading: 'Repair a failed check',
    repairs: true,
    device: { viewport: { width: DESKTOP.width, height: 1200 }, deviceScaleFactor: SCALE },
    async prepare(page) {
      await page
        .getByRole('region', { name: 'Can Eli act on this?' })
        .getByText('Link and confirm your GitHub account in repair settings.', { exact: true })
        .waitFor();
    },
  },
  {
    // One repair, after it has ended: how, what to try next and what Eli used.
    name: 'eli-repair-attempt',
    path: (api) => repairAttemptPath(api, 44),
    heading: 'Show the retention window on the Usage page',
    repairs: true,
    device: { viewport: { width: DESKTOP.width, height: 1500 }, deviceScaleFactor: SCALE },
    async prepare(page) {
      await page.getByRole('region', { name: 'What to try next' }).waitFor();
    },
  },
  {
    name: 'eli-repair-setup',
    path: '/repairs/setup',
    heading: 'Repair settings',
    repairs: true,
    device: { viewport: { width: DESKTOP.width, height: 1200 }, deviceScaleFactor: SCALE },
    async prepare(page) {
      // Shut to begin with, since the sample repairs come with set-up repositories.
      await page.getByRole('heading', { name: 'Add repository repairs' }).click();
      await page
        .getByRole('group', { name: 'Select repositories', exact: true })
        .getByRole('checkbox', { name: 'acme/widgets', exact: true })
        .check();
      // The connection field is only drawn when more than one installation is
      // connected; with one it is a sentence. Either way the form heading is
      // in the same place, so scroll to whichever is there.
      await page
        .locator('#policy-installation, #policy-form-heading')
        .first()
        .evaluate((el) => {
          window.scrollBy(0, el.getBoundingClientRect().top - 220);
        });
      await page.mouse.move(0, 0);
    },
  },
  {
    // The hand-off from the Overview: a pull request Eli can take, with its
    // button, above a push it cannot. Both are stubbed, because the demo's jobs
    // record no trigger and its GitHub App can confirm no pull request.
    name: 'eli-mobile-overview',
    path: '/',
    heading: 'Overview',
    // Taller than a phone, so the bar along its foot stays clear of the card.
    device: {
      viewport: { width: 375, height: 1400 },
      isMobile: true,
      hasTouch: true,
      deviceScaleFactor: SCALE,
    },
    stub: async (page) => {
      const job = (id, run, branch, run_event, job_name) => ({
        id,
        repo: 'acme/widgets',
        github_run_id: run,
        run_number: run,
        workflow: 'CI',
        job_name,
        head_branch: branch,
        run_event,
        state: 'completed',
        conclusion: 'failure',
        fault_domain: 'workflow',
        completed_at: new Date(Date.now() - (run === 482 ? 14 : 52) * 60_000).toISOString(),
      });
      const items = [
        job('job_pr_test', 482, 'fix/registry-retry', 'pull_request', 'Go (api-2)'),
        job('job_pr_lint', 482, 'fix/registry-retry', 'pull_request', 'Lint'),
        job('job_push', 479, 'main', 'push', 'package'),
      ];
      await page.route('**/api/v1/jobs?*attention=true*', (route) =>
        route.fulfill({ json: { items, total: items.length } }),
      );
      await page.route('**/api/v1/assistant/repairs/readiness?*', (route) =>
        route.fulfill({
          json: { ready: true, repo: 'acme/widgets', pull_number: 17, blockers: [], checks: [] },
        }),
      );
    },
    async prepare(page) {
      await page.locator('#failures > summary').click();
      await page.getByRole('link', { name: 'Review with Eli' }).waitFor();
      // Off the row it pressed, which is filled while it is pointed at.
      await page.mouse.move(0, 0);
    },
    clip: (page) => page.locator('#failures'),
  },
  {
    // A failure whose pull request has gone since it was listed. Only GitHub can
    // say so, and the demo has none, so readiness is stubbed with the
    // controller's own words for it (internal/github/eli_repairs.go).
    name: 'eli-stale-failure',
    path: '/repairs/new?repo=acme/widgets&run=482',
    heading: 'Repair a failed check',
    // Taller than a phone for the same bar.
    device: {
      viewport: { width: 375, height: 1400 },
      isMobile: true,
      hasTouch: true,
      deviceScaleFactor: SCALE,
    },
    stub: async (page) => {
      const closed = {
        code: 'closed',
        message:
          'PR #17 is closed or merged. This failure no longer needs a PR repair. You can still inspect the original run on GitHub.',
      };
      await page.route('**/api/v1/assistant/repairs/readiness?*', (route) =>
        route.fulfill({
          json: {
            ready: false,
            repo: 'acme/widgets',
            pull_number: 17,
            pull: {
              number: 17,
              title: 'Retry transient 502s',
              author: 'dana',
              branch: 'fix/registry-retry',
              base: 'main',
              url: 'https://github.com/acme/widgets/pull/17',
              open: false,
            },
            blockers: [closed],
            checks: [{ ...closed, code: 'pull', status: 'blocked', blocker: 'closed' }],
          },
        }),
      );
    },
    async prepare(page) {
      await page.getByRole('link', { name: /View the original run on GitHub/ }).waitFor();
    },
    clip: (page) => page.getByRole('complementary', { name: 'Next step' }),
  },
  {
    // What an administrator is offered on the page of a failure Eli is not set up
    // for. This is the seeded fleet as it is: nobody has linked a GitHub account,
    // so the one save links it too. The name is typed and nothing is saved.
    name: 'eli-failure-setup',
    // The run of demoTimedOutJobID in internal/controller/seed.go.
    path: '/repairs/new?repo=acme/widgets&run=40045',
    heading: 'Repair a failed check',
    // Narrower than a laptop, so the form is not mostly empty field.
    device: { viewport: { width: 1024, height: 1400 }, deviceScaleFactor: SCALE },
    async prepare(page) {
      const username = page.getByRole('textbox', { name: 'Your GitHub username' });
      await username.fill(ADMIN.username);
      await username.blur();
    },
    clip: 'Set up repairs for this failure',
  },
  {
    // The model calls behind a repair that failed, with the reply Eli refused and
    // why, which the page keeps folded until somebody asks.
    name: 'eli-repair-response',
    path: (api) => repairAttemptPath(api, 44),
    heading: 'Show the retention window on the Usage page',
    repairs: true,
    device: { viewport: { width: 1024, height: 1500 }, deviceScaleFactor: SCALE },
    async prepare(page) {
      await page.getByRole('heading', { name: 'Technical details' }).click();
      await page.getByText('Model response 1', { exact: true }).click();
      await page.getByRole('button', { name: 'Copy model response 1' }).waitFor();
      await page.mouse.move(0, 0);
    },
    clip: (page) =>
      page.locator('details', { has: page.getByRole('heading', { name: 'Technical details' }) }),
  },
  // The pool editor and the provider wizard. The docs discuss both at length
  // and photographed neither, so the only way to know what "the labels preview
  // the runs-on line" looks like was to install Zoomies and find out.
  {
    // The editor as a first pool meets it: the one section it needs, open --
    // a name, the label workflows ask for, whether jobs build images -- and
    // under it every other section as a row that already says its answer.
    name: 'pool-editor',
    path: '/pools/new',
    heading: 'Create a pool',
    // Tall enough for the whole page. At the usual 900 pixels the open section
    // is cut off below its name and the bar lies across the last row, which is
    // the opposite of what the shot is for: one section to read, six rows that
    // already say their answer.
    device: { viewport: { width: DESKTOP.width, height: 2250 }, deviceScaleFactor: SCALE },
  },
  {
    name: 'add-host',
    path: '/hosts/new',
    heading: 'Add a host',
  },
  {
    // The Speed-ups section of the pool editor with the scratch space in memory
    // turned on: the one place that says what the setting costs. It is a fixed
    // size because only a typed limit can be compared with what the folder may
    // take, and 6 GB with the default 4 GB work folder is the case where the
    // editor has something to propose.
    name: 'pool-size-memory',
    path: '/pools/new',
    heading: 'Create a pool',
    // Tall enough to show the section from its heading to the controller's
    // note about what the setting cost, which is the sentence the shot is of.
    device: { viewport: { width: DESKTOP.width, height: 1790 }, deviceScaleFactor: SCALE },
    async prepare(page) {
      const row = (id) =>
        page.locator(`#pool-${id}`).getByRole('heading', { level: 2 }).getByRole('button');
      // The label follows the name, so naming the pool is all it needs.
      await page.getByRole('textbox', { name: 'Pool name' }).fill('zoomies-6gb-ubuntu-2404');
      await page.getByRole('textbox', { name: 'Pool name' }).blur();
      await row('size').click();
      await page.getByRole('radio', { name: 'A fixed size on every host' }).check();
      const memory = page.getByRole('textbox', { name: 'Memory per runner', exact: true });
      await memory.fill('6g');
      await memory.press('Enter');
      await row('speed').click();
      // Auto is the default placement and is what the shot shows: on a 6 GB runner
      // the work folder would come out too small to be useful, so it stays on disk
      // there rather than failing jobs, and the editor says so.
      await page.getByRole('checkbox', { name: 'Keep the work folder in memory' }).check();
      await page.getByRole('radio', { name: /^Auto/ }).waitFor();
      // The controller's note first: the page grows by it, and the shot is of it.
      await page.getByText(/in-memory folders were fitted to a small memory limit/).waitFor();
      // The section's own scroll margin keeps its heading clear of the top bar.
      await page.locator('#pool-speed').evaluate((el) => el.scrollIntoView({ block: 'start' }));
    },
  },
  {
    // The Size section's memory valve, switched on with a ceiling and a little
    // swap: the one place that says what the valve is allowed to do for a pool.
    name: 'pool-elastic-memory',
    path: '/pools/new',
    heading: 'Create a pool',
    device: { viewport: { width: DESKTOP.width, height: 1500 }, deviceScaleFactor: SCALE },
    async prepare(page) {
      const row = (id) =>
        page.locator(`#pool-${id}`).getByRole('heading', { level: 2 }).getByRole('button');
      await page.getByRole('textbox', { name: 'Pool name' }).fill('zoomies-6gb-ubuntu-2404');
      await page.getByRole('textbox', { name: 'Pool name' }).blur();
      await row('size').click();
      await page.getByRole('radio', { name: 'A fixed size on every host' }).check();
      const memory = page.getByRole('textbox', { name: 'Memory per runner', exact: true });
      await memory.fill('6g');
      await memory.press('Enter');
      const valve = page.getByRole('group', { name: 'Elastic memory' });
      await valve.getByRole('radio', { name: /^Lend memory/ }).check();
      const ceiling = valve.getByRole('textbox', { name: 'Memory ceiling', exact: true });
      await ceiling.fill('9g');
      await ceiling.press('Enter');
      const swap = valve.getByRole('textbox', { name: 'Swap as the last resort', exact: true });
      await swap.fill('2g');
      await swap.press('Enter');
      await swap.blur();
      await valve.evaluate((el) => el.scrollIntoView({ block: 'center' }));
    },
  },
  {
    // How a slot is divided between the runner and its Docker sidecar: CPU and
    // memory are two shares, the presets are priced on the fleet's hosts, and one is
    // already chosen. Nothing is typed beyond the pool's name.
    name: 'pool-size-split',
    path: '/pools/new',
    heading: 'Create a pool',
    device: { viewport: { width: DESKTOP.width, height: 1500 }, deviceScaleFactor: SCALE },
    async prepare(page) {
      const row = (id) =>
        page.locator(`#pool-${id}`).getByRole('heading', { level: 2 }).getByRole('button');
      await page.getByRole('textbox', { name: 'Pool name' }).fill('zoomies-dind-builds');
      await page.getByRole('textbox', { name: 'Pool name' }).blur();
      await page.getByRole('radio', { name: /Yes, give each runner a Docker daemon/ }).check();
      await row('size').click();
      const split = page.getByTestId('pool-split');
      await split.waitFor();
      await split.getByRole('radio', { checked: true }).waitFor();
      // The section's own scroll margin keeps its heading clear of the top bar.
      await page.locator('#pool-size').evaluate((el) => el.scrollIntoView({ block: 'start' }));
    },
  },
  {
    // The host's runner sizes, scrolled to the in-memory folders: the host's
    // owner has the last word on what a pool may ask of the machine. Nothing is
    // saved; a work folder size and a ceiling are typed so the section is shown in use.
    name: 'host-runner-sizes',
    path: '/hosts',
    heading: 'Hosts',
    async prepare(page) {
      await page
        .getByRole('article', { name: 'demo-builder-1', exact: true })
        .getByRole('button', { name: /Actions for/ })
        .click();
      await page.getByRole('menuitem', { name: 'Set runner sizes' }).click();
      const dialog = page.getByRole('dialog', { name: 'Runner sizes on demo-builder-1' });
      await dialog.waitFor();
      await dialog.getByRole('textbox', { name: 'Work folder size (MB)' }).fill('16384');
      await dialog.getByRole('textbox', { name: 'Largest folder (MB)' }).fill('20000');
      await dialog.getByRole('textbox', { name: 'Largest folder (MB)' }).blur();
      // The section's heading at the top of the dialog: from there the last size
      // typed into still fits above its foot.
      await dialog
        .locator('legend', { hasText: 'In-memory folders' })
        .evaluate((el) => el.scrollIntoView({ block: 'start' }));
    },
  },
  {
    // The first step as it opens: the kind of provider and the ways to connect
    // it, with automatic setup chosen. Nothing is typed: a screenshot of a
    // half-filled form teaches the answers rather than the questions.
    name: 'provider-wizard',
    path: '/providers/new',
    heading: 'Add a provider',
  },
  {
    name: 'private-host',
    path: '/hosts/new',
    heading: 'Add a host',
    async prepare(page) {
      await page.getByRole('radio', { name: /Private connection/ }).check();
    },
  },
  // Sign-in, as anyone arriving at the address meets it. The shot has a
  // context of its own that is never handed the administrator's cookie, so the
  // controller that serves every other page answers this one signed out.
  {
    name: 'sign-in',
    path: '/login',
    heading: 'Sign in to Zoomies',
    signedOut: true,
    device: { viewport: DESKTOP, deviceScaleFactor: SCALE },
  },
  {
    name: 'sign-in-phone',
    path: '/login',
    heading: 'Sign in to Zoomies',
    signedOut: true,
    // Tall enough for the whole of the panel under the form.
    device: {
      ...devices['Pixel 7'],
      viewport: { width: devices['Pixel 7'].viewport.width, height: 984 },
    },
  },
  // Read-only monitoring on a phone is a stated requirement, so it is shown.
  { name: 'overview-phone', path: '/', heading: 'Overview', device: devices['Pixel 7'] },

  // Kennel Club, in the order that keeps the later shots true: the pages first,
  // then a dialog opened and left unsent, and last the repository that was let go,
  // which changes the counts the earlier shots show.
  { name: 'kennel', path: '/kennel', heading: 'Kennel Club', kennel: true },
  {
    name: 'kennel-repositories',
    path: '/kennel/repositories',
    heading: 'Repositories',
    kennel: true,
  },
  {
    // The repository with an error open, on its CI tab: what is wrong, what to
    // change, and the pools and runs it is about.
    name: 'kennel-repository',
    path: async (api) => `${await kennelRepositoryPath(api, 'attention')}/ci`,
    kennel: true,
  },
  {
    // The same finding with the dialog that waives it open and filled in, which
    // is the form that asks for a reason, an end and the role to do it.
    name: 'kennel-waive',
    path: async (api) => `${await kennelRepositoryPath(api, 'attention')}/ci`,
    kennel: true,
    async prepare(page) {
      await page
        .getByRole('button', { name: /^Waive: / })
        .first()
        .click();
      const dialog = page.getByRole('dialog', { name: 'Waive this finding' });
      await dialog.waitFor();
      await dialog
        .getByRole('textbox', { name: /Why this is acceptable here/ })
        .fill('The pool is rebuilt from a clean image every night, and this is a docs site.');
      await dialog.getByLabel('Waive for').selectOption({ label: '30 days' });
    },
  },
  {
    // A repository with nothing open, and the dialog an administrator is asked
    // before Kennel Club stops looking at it, with its reason written.
    name: 'kennel-stop-tracking',
    path: (api) => kennelRepositoryPath(api, 'best_in_show'),
    kennel: true,
    async prepare(page) {
      await page.getByRole('switch', { name: 'Track this repository' }).click();
      const dialog = page.getByRole('dialog', { name: 'Stop tracking this repository' });
      await dialog.waitFor();
      await dialog
        .getByRole('textbox', { name: /Why Kennel Club should not look at it/ })
        .fill('A scratch repository we try workflows in; nothing in it is kept.');
    },
  },
  {
    // The repository after it has been let go: the notice that says who, when
    // and why, and the switch that starts it again.
    name: 'kennel-not-tracked',
    path: async (api) => {
      const path = await kennelRepositoryPath(api, 'best_in_show');
      const id = path.split('/').pop();
      const res = await api.put(`/api/v1/kennel/repositories/${id}/tracking`, {
        headers: { Origin: BASE_URL },
        data: {
          tracked: false,
          reason: 'A scratch repository we try workflows in; nothing in it is kept.',
        },
      });
      if (!res.ok())
        throw new Error(`stopping tracking returned ${res.status()}: ${await res.text()}`);
      return path;
    },
    kennel: true,
  },

  // Updating, from a controller of its own (see `capture`): the binary
  // photographed is not a release, and every other shot shows what it really
  // runs, so only these two are told they run 1.3.0 behind v1.3.1 and v1.3.2.
  {
    name: 'settings-updates',
    path: '/settings/updates',
    heading: 'Updates',
    updates: true,
  },
  {
    // A host that can update itself beside one that cannot, so the card's
    // button, the reason a card has none to press and the command that stays
    // beneath both are in one picture. The header's button is waited for
    // because it is counted from the cards' own answers, and its arriving says
    // they have been read.
    name: 'hosts-update',
    path: '/hosts',
    heading: 'Hosts',
    updates: true,
    async prepare(page) {
      await page.getByRole('button', { name: 'Update 1 host', exact: true }).waitFor();
      await page.getByRole('article', { name: UPDATE_HOSTS.helper, exact: true }).evaluate((el) => {
        window.scrollBy(0, el.getBoundingClientRect().top - 120);
      });
      await page.mouse.move(700, 40);
    },
  },
];

/**
 * The two hosts the Hosts shot of updating joins, on a release behind the one the
 * updates controller says it runs. Only the first says its update helper is
 * installed, which is what its agent's `self-update` feature means.
 */
const UPDATE_HOSTS = { helper: 'edge-builder-1', noHelper: 'edge-builder-2', version: '1.2.0' };

/**
 * Join the updating hosts through a join token, as `zoomies agent join` does, and
 * send each one heartbeat. A host is behind only once it has said what it runs,
 * and the shots are taken within the ninety seconds a beat keeps it connected.
 */
async function joinHostsBehind(api) {
  for (const [name, features] of [
    [UPDATE_HOSTS.helper, ['self-update']],
    [UPDATE_HOSTS.noHelper, []],
  ]) {
    const minted = await api.post('/api/v1/join-tokens', {
      headers: { Origin: BASE_URL },
      data: { capacity: 2 },
    });
    if (!minted.ok())
      throw new Error(`minting a join token returned ${minted.status()}: ${await minted.text()}`);
    const { token } = await minted.json();
    const joined = await api.post('/api/v1/agent/join', {
      data: {
        protocol_version: 1,
        join_token: token,
        name,
        capacity: 2,
        os: 'linux',
        arch: 'amd64',
        version: UPDATE_HOSTS.version,
        backends: [{ kind: 'docker', available: true }],
      },
    });
    if (!joined.ok())
      throw new Error(`joining ${name} returned ${joined.status()}: ${await joined.text()}`);
    const { agent_token } = await joined.json();
    const beat = await api.post('/api/v1/agent/heartbeat', {
      headers: { Authorization: `Bearer ${agent_token}` },
      data: { protocol_version: 1, version: UPDATE_HOSTS.version, features },
    });
    if (!beat.ok())
      throw new Error(`${name}'s heartbeat returned ${beat.status()}: ${await beat.text()}`);
  }
}

/**
 * A browser override for sandboxes where Playwright's own Chromium download is
 * absent and a compatible build sits somewhere else. Same variable as the
 * suite's fixtures.ts.
 *
 * LANGUAGE is what a native date input takes its order from on Linux. It is
 * drawn in the browser's own language, which neither a context's `locale` nor
 * `--lang` changes.
 */
const launchOptions = {
  ...(process.env.PLAYWRIGHT_CHROMIUM && { executablePath: process.env.PLAYWRIGHT_CHROMIUM }),
  env: { ...process.env, LANGUAGE: 'en_GB' },
};

/**
 * Saved AI Context drafts for the named demo repositories, through the API the
 * wizard calls. A draft that already exists answers 409 and is left alone.
 */
async function seedAIContextDrafts(page, names) {
  const { items } = await (await page.request.get('/api/v1/ai-context/installations')).json();
  const installation = items[0].id;
  const discovery = await (
    await page.request.get(`/api/v1/ai-context/discovery?installation_id=${installation}`)
  ).json();
  for (const name of names) {
    const repository = discovery.repositories.find((r) => r.full_name === name);
    const res = await page.request.post('/api/v1/ai-context/repositories', {
      // A cookie-authenticated write has to show it came from the UI.
      headers: { Origin: new URL(page.url()).origin },
      data: { installation_id: installation, repository_id: repository.id },
    });
    if (res.status() !== 201 && res.status() !== 409) {
      throw new Error(`creating the ${name} draft returned ${res.status()}: ${await res.text()}`);
    }
  }
}

/** The origin every shot is taken at, which a write from the API client has to name. */
const BASE_URL = `http://127.0.0.1:${PORT}`;

/**
 * The address of the first repository Kennel Club has put in a standing. The
 * seeded fleet's repositories are not named here, so a shot asks for one by what
 * it concluded, which is also what the shot is of.
 */
/** The page of the sample repair made for a pull request, whose id is not known until the fixture is seeded. */
async function repairAttemptPath(api, pull) {
  const { items } = await (await api.get('/api/v1/assistant/repairs?limit=50')).json();
  const row = items?.find((repair) => repair.pull_number === pull);
  if (!row) throw new Error(`there is no sample repair for pull request ${pull} to photograph`);
  return `/repairs/${row.id}`;
}

async function kennelRepositoryPath(api, state) {
  const { items } = await (await api.get(`/api/v1/kennel/repositories?state=${state}`)).json();
  if (!items?.length) {
    throw new Error(`Kennel Club has no repository in the ${state} standing to photograph`);
  }
  return `/kennel/repositories/${items[0].id}`;
}

/**
 * Kennel Club is off until an administrator turns it on, and what it concludes
 * comes from the controller's loop, which makes its first pass a little after
 * that. So its shots are taken last: this turns it on, and waits until every
 * repository it knows has been evaluated, so no page is photographed saying that
 * nothing has looked yet. The seeded fleet needs no help to give it something
 * to say.
 */
async function turnOnKennelClub(context) {
  const on = await context.request.patch('/api/v1/settings', {
    headers: { Origin: BASE_URL },
    data: { 'kennel.enabled': true },
  });
  if (!on.ok())
    throw new Error(`turning Kennel Club on returned ${on.status()}: ${await on.text()}`);
  const deadline = Date.now() + 180_000;
  while (Date.now() < deadline) {
    const overview = await (await context.request.get('/api/v1/kennel')).json();
    if (overview.repositories > 0 && overview.states.pending === 0) return;
    await new Promise((resolve) => setTimeout(resolve, 2000));
  }
  throw new Error('Kennel Club had not evaluated the seeded repositories within three minutes');
}

/**
 * Boot a seeded controller with authentication on, and wait until it answers.
 * `extraEnv` is the updates fixture for the shots of updating, and empty for
 * every other shot.
 */
async function bootController(dir, extraEnv = {}, expectSetup = true) {
  const child = spawn(binary, ['controller'], {
    // stdout is piped rather than ignored because the setup token is printed
    // there and nowhere else: the bootstrap route asks for it as proof that
    // whoever creates the first administrator can read the controller's log,
    // and this harness is in the same position as an operator. It is echoed on,
    // so a controller that fails to boot is still readable.
    stdio: ['ignore', 'pipe', 'inherit'],
    env: {
      ...process.env,
      ...controllerEnv(dir, PORT),
      // Configured the way a finished install is, so the problems drawer
      // shows the fleet's problems and not this harness's: an external URL
      // (loopback, so the session cookie is not marked Secure and a plain-http
      // page can hold it) and the poller left on. The poller skips the demo
      // installation, so nothing reaches for GitHub.
      ZOOMIES_EXTERNAL_URL: `http://127.0.0.1:${PORT}`,
      ZOOMIES_POLL_FALLBACK: 'true',
      ZOOMIES_SEED_DEMO: 'true',
      ...extraEnv,
    },
  });
  // Scoped to this controller, not to the module: each colour scheme gets a
  // fresh database and therefore a fresh token, and the second boot carrying
  // the first one over is a 422 that reads like a broken form.
  let setupToken = '';
  child.stdout.on('data', (chunk) => {
    process.stdout.write(chunk);
    if (setupToken !== '') return;
    const match = /setup token\s+(\S+)/.exec(String(chunk));
    if (match) setupToken = match[1];
  });
  const deadline = Date.now() + 30_000;
  while (Date.now() < deadline) {
    if (child.exitCode !== null) {
      throw new Error(`the controller exited with ${child.exitCode} before it was ready`);
    }
    try {
      const res = await fetch(`http://127.0.0.1:${PORT}/healthz`);
      // Answering /healthz does not mean the token line has been flushed, so
      // both are waited for: bootstrapping without one is a 422 that reads
      // like a bug in the form rather than a race in this script.
      if (res.ok && (!expectSetup || setupToken !== '')) return { child, setupToken };
    } catch {
      /* not listening yet */
    }
    await new Promise((r) => setTimeout(r, 200));
  }
  child.kill('SIGKILL');
  throw new Error(
    setupToken === ''
      ? 'the controller never printed a setup token'
      : 'the controller did not answer /healthz within 30s',
  );
}

function stopController(child) {
  return new Promise((done) => {
    if (child.exitCode !== null) return done();
    const hard = setTimeout(() => child.kill('SIGKILL'), 5_000);
    child.once('exit', () => {
      clearTimeout(hard);
      done();
    });
    child.kill('SIGTERM');
  });
}

/**
 * Deliver GitHub's ping, signed with the demo installation's secret.
 *
 * A verified delivery is what tells the controller that webhooks reach it; until
 * one has, every page carries a warning that scaling is running on the poller,
 * which is true of this harness and not of the fleet the screenshots show.
 */
async function pingWebhook(baseURL) {
  const body = JSON.stringify({
    zen: 'Keep it logically awesome.',
    hook_id: 1,
    organization: { login: FIXTURE.org },
    installation: { id: FIXTURE.installationID },
  });
  const signature = createHmac('sha256', FIXTURE.webhookSecret).update(body).digest('hex');
  const res = await fetch(`${baseURL}/webhooks/github`, {
    method: 'POST',
    headers: {
      'content-type': 'application/json',
      'x-github-event': 'ping',
      'x-github-delivery': randomUUID(),
      'x-hub-signature-256': `sha256=${signature}`,
    },
    body,
  });
  if (!res.ok) {
    throw new Error(`the ping was not accepted: ${res.status} ${await res.text()}`);
  }
}

/** Wait for the page itself, never for the network: the event stream never idles. */
async function settle(page, shot) {
  const heading = shot.heading
    ? page.getByRole('heading', { level: 1, name: shot.heading, exact: true })
    : page.getByRole('heading', { level: 1 }).first();
  await heading.waitFor();
  await page.evaluate(() => document.fonts.ready);
  // The table kind of grid, whose rows arrive after the page does. The
  // activity matrix is a grid too, and has no rows to wait for.
  // A shot that is deliberately of an empty grid has no row to wait for.
  const grid = page.locator('table[role="grid"]').first();
  if (!shot.noRows && (await grid.count())) {
    await grid.locator('tbody tr[data-row]').first().waitFor();
  }
  await page.waitForTimeout(SETTLE_MS);
}

/**
 * The updates fixture the browser suite's Updates project uses
 * (`internal/controller/seed_updates.go`): the controller says it runs 1.3.0,
 * reads a release list holding v1.3.1 and v1.3.2, and finds the marker an
 * installed update helper leaves in the folder named here. The mode is manual,
 * whose sentences do not move with the clock the way a soak's would.
 */
function updatesEnv(dir) {
  const folder = join(dir, 'update');
  mkdirSync(folder, { mode: 0o700 });
  return { ZOOMIES_UPDATE_MODE: 'manual', ZOOMIES_SEED_UPDATES: folder };
}

/**
 * The zone where it is the middle of the afternoon now. The pages draw today by the
 * hour, and a set taken just after midnight showed one bar and twenty-three gaps.
 */
function afternoon() {
  let offset = 15 - new Date().getUTCHours();
  if (offset > 14) offset -= 24;
  // The names count west of Greenwich, so the sign is the other way round.
  return offset === 0 ? 'Etc/GMT' : `Etc/GMT${offset > 0 ? '-' : '+'}${Math.abs(offset)}`;
}

/**
 * Photograph `shots` in one colour scheme from a controller of their own. The
 * shots of updating are taken from a second one, since what it is told it runs
 * would otherwise show on every page.
 */
async function capture(browser, scheme, pngDir, shots, { updates = false, repairFixture } = {}) {
  const dir = mkdtempSync(join(tmpdir(), 'zoomies-screenshots-'));
  let { child, setupToken } = await bootController(dir, updates ? updatesEnv(dir) : {});
  const baseURL = `http://127.0.0.1:${PORT}`;
  // en-GB, and a fixed one: a runner with none set takes the machine's, and
  // this project's prose is British throughout. It settles the dates the page
  // writes; the ones in a native date input are settled by `launchOptions`. The
  // timezone is chosen for the same reason: see `afternoon`.
  const common = {
    baseURL,
    colorScheme: scheme,
    reducedMotion: 'reduce',
    locale: 'en-GB',
    timezoneId: afternoon(),
  };
  // The emulated scheme above no longer reaches a browser that has chosen
  // nothing, and an empty one is Mission Control, so the look is stored.
  const look = storedLook(scheme, screenshotStyle);
  try {
    const desktop = await browser.newContext({
      ...common,
      viewport: DESKTOP,
      deviceScaleFactor: SCALE,
    });
    await desktop.addInitScript(rememberLook, look);
    // The first administrator, created the way the first-run form does it.
    // The 201 sets the session cookie on this context.
    const created = await desktop.request.post('/api/v1/auth/bootstrap', {
      data: { ...ADMIN, setup_token: setupToken },
    });
    if (created.status() !== 201) {
      throw new Error(`bootstrap returned ${created.status()}: ${await created.text()}`);
    }
    const cookies = await desktop.cookies();
    if (shots.some((shot) => shot.name === 'eli-chat' || shot.name === 'eli-providers')) {
      // Authenticated chat uses a personal provider. The demo's seeded
      // installation provider remains available for the auth-disabled demo.
      const made = await desktop.request.post('/api/v1/assistant/personal/providers', {
        headers: { Origin: BASE_URL },
        data: { name: 'Demo model (built in)', kind: 'fake', model: 'demo', fleet_access: true },
      });
      if (made.status() !== 201)
        throw new Error(
          `creating personal demo provider returned ${made.status()}: ${await made.text()}`,
        );
      const provider = await made.json();
      const chosen = await desktop.request.post(
        `/api/v1/assistant/personal/providers/${provider.id}/default`,
        {
          headers: { Origin: BASE_URL },
        },
      );
      if (!chosen.ok()) throw new Error(`choosing demo provider returned ${chosen.status()}`);
    }
    if (repairFixture) {
      // Seed only while the controller is stopped. Every sample is terminal
      // before restart, so the repair worker cannot act on it.
      await stopController(child);
      const seeded = spawnSync(repairFixture, [join(dir, 'zoomies.db')], { stdio: 'inherit' });
      if (seeded.error || seeded.status !== 0) throw new Error('seeding sample repairs failed');
      ({ child } = await bootController(dir, {}, false));
    }
    await pingWebhook(baseURL);

    if (updates) await joinHostsBehind(desktop.request);

    const shoot = async (shot) => {
      console.log(`  capturing ${shot.name}-${scheme}`);
      let context = desktop;
      if (shot.device) {
        context = await browser.newContext({ ...shot.device, ...common });
        await context.addInitScript(rememberLook, look);
        if (!shot.signedOut) await context.addCookies(cookies);
      }
      const address =
        typeof shot.path === 'function' ? await shot.path(desktop.request) : shot.path;
      const page = await context.newPage();
      // Routes and stubs go on before the document loads, so the first fetch
      // is the one the shot is about rather than a race with it.
      if (shot.stub) await shot.stub(page);
      await page.goto(address, { waitUntil: 'domcontentloaded' });
      await assertLook(page, `${shot.name}-${scheme}`, scheme, screenshotStyle);
      await settle(page, shot);
      if (shot.prepare) {
        await shot.prepare(page);
        await page.waitForTimeout(SETTLE_MS / 2);
      }
      // A shot may be one panel rather than the page, for the docs that
      // discuss that panel on its own.
      const target =
        typeof shot.clip === 'function'
          ? shot.clip(page)
          : shot.clip
            ? page.getByRole('region', { name: shot.clip, exact: true })
            : page;
      const png = await target.screenshot({ animations: 'disabled', caret: 'hide' });
      writeFileSync(join(pngDir, `${shot.name}-${scheme}.png`), png);
      await page.close();
      if (shot.device) await context.close();
    };
    for (const shot of shots) if (!shot.kennel) await shoot(shot);
    const kennelShots = shots.filter((shot) => shot.kennel);
    if (kennelShots.length > 0) {
      await turnOnKennelClub(desktop);
      for (const shot of kennelShots) await shoot(shot);
    }
    await desktop.close();
  } finally {
    await stopController(child);
    rmSync(dir, { recursive: true, force: true });
  }
}

if (!existsSync(binary)) {
  console.error(`zoomies binary not found at ${binary}.\nBuild it first:  make build`);
  process.exit(1);
}
mkdirSync(outDir, { recursive: true });

const pngDir = mkdtempSync(join(tmpdir(), 'zoomies-screenshots-png-'));
const browser = await chromium.launch(launchOptions);
try {
  const wanted = SHOTS.filter((shot) => only.length === 0 || only.includes(shot.name));
  const fleet = wanted.filter((shot) => !shot.updates && !shot.repairs);
  const updating = wanted.filter((shot) => shot.updates);
  const repairing = wanted.filter((shot) => shot.repairs);
  const repairFixture = join(pngDir, 'repair-fixture');
  if (repairing.length > 0) {
    const compiled = spawnSync(
      process.env.GO ?? 'go',
      ['build', '-o', repairFixture, './web/tests/support/repair-fixture'],
      { cwd: root, stdio: 'inherit' },
    );
    if (compiled.error || compiled.status !== 0)
      throw new Error('building the repair fixture failed');
  }
  for (const scheme of ['dark', 'light']) {
    console.log(`capturing ${scheme}`);
    if (fleet.length > 0) await capture(browser, scheme, pngDir, fleet);
    if (updating.length > 0) await capture(browser, scheme, pngDir, updating, { updates: true });
    if (repairing.length > 0) await capture(browser, scheme, pngDir, repairing, { repairFixture });
  }
  console.log(`encoding into ${outDir}`);
  encodeWebp(pngDir, outDir);
} finally {
  await browser.close();
  rmSync(pngDir, { recursive: true, force: true });
}
console.log(`wrote ${(only.length > 0 ? only.length : SHOTS.length) * 2} screenshots to ${outDir}`);
