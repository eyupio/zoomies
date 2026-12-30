import { defineConfig, devices, type PlaywrightTestConfig } from '@playwright/test';
import { browserOverride, SETUP_TOKEN_FILE } from './tests/support/fixtures';

/**
 * Playwright drives the real binary, not a mock server: the tests boot
 * `zoomies controller` against a temporary SQLite database with auth disabled
 * on loopback, so what they exercise is the same code an operator runs.
 */
/**
 * Playwright's desktop profile calls itself Windows, and Add a host now starts
 * on the command for the operating system the browser reports. The suite's
 * operator is on Linux, so the profile says so; the specs that are about
 * Windows (hosts-windows.spec.ts) set the platform they want themselves.
 */
const desktopChrome = {
  ...devices['Desktop Chrome'],
  userAgent:
    'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36',
};
const PORT = 8099;
/**
 * The first-run project gets its own controller, because it needs the opposite
 * of what the others do: authentication on, and an empty fleet. `session.boot()`
 * short-circuits to `ready` when auth is disabled, so bootstrap and sign-in are
 * literally unreachable under the shared server.
 */
const FIRST_RUN_PORT = 8098;
/**
 * The diagnostics project gets its own controller too, and for the same kind
 * of reason: the shared fixture is deliberately a fleet with nothing wrong
 * with it, so the pages that explain a fleet in trouble have nothing to show
 * there. This one seeds the same fleet and then breaks three things in it.
 */
const STUCK_PORT = 8097;
/**
 * The connect project gets its own controller and its own GitHub.
 *
 * The suite's fake GitHub is in-process, so a browser cannot reach it: the
 * connect and verify pages were tested at every layer except the one they live
 * on. This fixture runs the same fake as a program on a loopback port, beside a
 * controller with nothing seeded, and leaves its address in a file the spec
 * reads.
 */
const CONNECT_PORT = 8096;
/**
 * The status project gets its own controller: authentication on, the
 * diagnostics fleet seeded, and status.mode public. The status page is for a
 * reader with no account, and under the shared server -- authentication off --
 * every request is an administrator, so "signed out" could not be tested.
 */
const STATUS_PORT = 8095;
/**
 * The updates projects share a controller of their own, on the desktop and on a
 * phone. The binary under test is a `dev` build, which no release comparison
 * accepts, so the shared fixture can only ever say that the build is left alone;
 * this one reports a version and reads a release list of its own, and the
 * Updates page has something to show. It is also a controller on a release, so a
 * host that joins on an earlier one is behind it and can be asked to update.
 */
const UPDATES_PORT = 8094;
/**
 * The component gallery's project runs against a Vite dev server rather than a
 * controller: the gallery document is development-only and is not part of the
 * built binary. See tests/gallery.spec.ts.
 */
const GALLERY_PORT = 8092;
const FAKE_GITHUB_FILE = 'test-results/fakegithub.json';

/**
 * The projects that need each server, so a run that names its projects boots
 * only what they talk to. Every run used to boot all of them, and a CI leg of
 * 1,200 tests on a two-core runner shared it with six idle controllers and a
 * Vite that no test in the leg ever asked for anything.
 *
 * A project is listed under a server its specs reach by address as well as the
 * one its baseURL names: ui-style.spec.ts opens the first-run controller, and
 * status-page.spec.ts the diagnostics one.
 */
const SERVERS_FOR: Record<string, string[]> = {
  chromium: ['shared', 'first-run'],
  mobile: ['shared', 'first-run'],
  gallery: ['gallery'],
  transfer: ['transfer'],
  'transfer-mobile': ['transfer'],
  'first-run': ['first-run'],
  diagnostics: ['stuck'],
  status: ['status', 'stuck'],
  connect: ['connect'],
  updates: ['updates'],
  'updates-mobile': ['updates'],
};
// Only `--project=name` is understood. Any other spelling, a wildcard or a name
// this list does not hold boots everything, which is slower and never wrong.
const named = process.argv
  .filter((arg) => arg.startsWith('--project'))
  .map((arg) => SERVERS_FOR[arg.slice('--project='.length)]);
const servers = named.length > 0 && named.every(Boolean) ? new Set(named.flat()) : null;

type Server = Exclude<PlaywrightTestConfig['webServer'], readonly unknown[] | undefined>;

/** The server, or nothing when no project in this run needs it. */
function server(name: string, config: Server): Server[] {
  return !servers || servers.has(name) ? [config] : [];
}

export default defineConfig({
  testDir: './tests',
  fullyParallel: false,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  workers: 1,
  reporter: process.env.CI ? [['html'], ['github']] : 'list',
  timeout: 30_000,
  expect: { timeout: 7_000 },
  use: {
    baseURL: `http://127.0.0.1:${PORT}`,
    // Recording every test's trace to disk filled the runner during the
    // hour-long mobile leg (ENOSPC), failing unrelated tests; trace only the
    // retry of a failure, which is the run worth debugging.
    trace: 'on-first-retry',
    screenshot: 'only-on-failure',
    ...browserOverride,
  },
  projects: [
    {
      name: 'chromium',
      use: { ...desktopChrome },
      testIgnore:
        /(^|\/)(gallery|first-run|two-step|mcp-oauth|diagnostics|connect|ai-context|status-page|updates|host-update|transfer)\.spec\.ts/,
    },
    // Read-only monitoring on a phone is a stated requirement, so it is tested.
    {
      name: 'mobile',
      use: { ...devices['Pixel 7'] },
      testIgnore:
        /(^|\/)(gallery|first-run|two-step|mcp-oauth|diagnostics|connect|ai-context|status-page|updates|host-update|transfer)\.spec\.ts/,
    },
    {
      name: 'gallery',
      testMatch: /(^|\/)gallery\.spec\.ts/,
      use: { ...desktopChrome, baseURL: `http://127.0.0.1:${GALLERY_PORT}` },
    },
    {
      name: 'transfer',
      testMatch: /(^|\/)transfer\.spec\.ts/,
      use: { ...desktopChrome, baseURL: 'http://127.0.0.1:8093' },
    },
    {
      name: 'transfer-mobile',
      testMatch: /(^|\/)transfer\.spec\.ts/,
      use: { ...devices['Pixel 7'], baseURL: 'http://127.0.0.1:8093' },
    },
    {
      name: 'first-run',
      // Two-step verification and the MCP consent screen need authentication
      // on and a real account, so they ride on this controller, after the
      // spec that creates the account.
      testMatch: /(first-run|two-step|mcp-oauth)\.spec\.ts/,
      use: { ...desktopChrome, baseURL: `http://127.0.0.1:${FIRST_RUN_PORT}` },
    },
    {
      name: 'diagnostics',
      testMatch: /diagnostics\.spec\.ts/,
      use: { ...desktopChrome, baseURL: `http://127.0.0.1:${STUCK_PORT}` },
    },
    {
      name: 'status',
      testMatch: /status-page\.spec\.ts/,
      use: { ...desktopChrome, baseURL: `http://127.0.0.1:${STATUS_PORT}` },
    },
    {
      name: 'connect',
      testMatch: /(connect|ai-context)\.spec\.ts/,
      use: { ...desktopChrome, baseURL: `http://127.0.0.1:${CONNECT_PORT}` },
    },
    {
      name: 'updates',
      testMatch: /(updates|host-update)\.spec\.ts/,
      use: { ...desktopChrome, baseURL: `http://127.0.0.1:${UPDATES_PORT}` },
    },
    {
      name: 'updates-mobile',
      testMatch: /(updates|host-update)\.spec\.ts/,
      use: { ...devices['Pixel 7'], baseURL: `http://127.0.0.1:${UPDATES_PORT}` },
    },
  ],
  webServer: [
    ...server('transfer', {
      command: 'node tests/support/serve-transfer.mjs 8093',
      url: 'http://127.0.0.1:8093/healthz',
      reuseExistingServer: false,
      timeout: 60_000,
      stdout: 'pipe',
      stderr: 'pipe',
    }),
    ...server('shared', {
      command: `node tests/support/serve.mjs ${PORT}`,
      url: `http://127.0.0.1:${PORT}/healthz`,
      // Meet a second Vite on the same port; never in CI, where a stale server
      // would be the one from an earlier job.
      reuseExistingServer: !process.env.CI,
      // Longer than the controllers get, deliberately. A cold checkout has no
      // Vite dependency cache, so the first start pre-bundles the whole
      // application's dependencies before it answers anything; on the CI pool
      // that outlasted the minute the controllers are given. Once the cache
      // exists the server answers in about a second.
      timeout: 300_000,
      stdout: 'pipe',
      stderr: 'pipe',
    }),
    ...server('first-run', {
      command: `node tests/support/serve-firstrun.mjs ${FIRST_RUN_PORT} ${SETUP_TOKEN_FILE}`,
      url: `http://127.0.0.1:${FIRST_RUN_PORT}/healthz`,
      // Never reused: the bootstrap route closes for ever once an account
      // exists, so this suite needs a database nobody has touched.
      reuseExistingServer: false,
      timeout: 60_000,
      stdout: 'pipe',
      stderr: 'pipe',
    }),
    ...server('connect', {
      command: `node tests/support/serve-connect.mjs ${CONNECT_PORT} ${FAKE_GITHUB_FILE}`,
      url: `http://127.0.0.1:${CONNECT_PORT}/healthz`,
      // Never reused: the spec connects an installation, and a database that
      // already has one answers the question the spec is asking.
      reuseExistingServer: false,
      // The fake GitHub runs with `go run`, so a cold module cache downloads
      // its dependencies before the first address is printed. That took longer
      // than the minute the controllers get and failed the mobile project,
      // which does not run the connect spec but still waits for this server.
      timeout: 180_000,
      stdout: 'pipe',
      stderr: 'pipe',
    }),
    ...server('status', {
      command: `node tests/support/serve-status.mjs ${STATUS_PORT}`,
      url: `http://127.0.0.1:${STATUS_PORT}/healthz`,
      reuseExistingServer: !process.env.CI,
      timeout: 60_000,
      stdout: 'pipe',
      stderr: 'pipe',
    }),
    ...server('stuck', {
      command: `node tests/support/serve-stuck.mjs ${STUCK_PORT}`,
      url: `http://127.0.0.1:${STUCK_PORT}/healthz`,
      reuseExistingServer: !process.env.CI,
      timeout: 60_000,
      stdout: 'pipe',
      stderr: 'pipe',
    }),
    ...server('updates', {
      command: `node tests/support/serve-updates.mjs ${UPDATES_PORT}`,
      url: `http://127.0.0.1:${UPDATES_PORT}/healthz`,
      // Never reused: one spec moves the soak and puts it back, and a controller
      // that a run which died in between left at the other value would answer
      // the first test with a number it did not start from.
      reuseExistingServer: false,
      timeout: 60_000,
      stdout: 'pipe',
      stderr: 'pipe',
    }),
    ...server('gallery', {
      command: `node tests/support/serve-gallery.mjs ${GALLERY_PORT}`,
      url: `http://127.0.0.1:${GALLERY_PORT}/gallery.html`,
      // Reused locally so a developer already running `npm run dev` does not
      // meet a second Vite on the same port; never in CI, where a stale server
      // would be the one from an earlier job.
      reuseExistingServer: !process.env.CI,
      timeout: 60_000,
      stdout: 'pipe',
      stderr: 'pipe',
    }),
  ],
});
