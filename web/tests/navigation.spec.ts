/**
 * Getting around.
 *
 * The navigation is the one part of the product an operator uses on every
 * visit, so this protects the things that make it feel like software rather
 * than a set of pages: every section reachable and marked as current, the
 * browser's own back button working, the two preferences that survive a
 * reload (a collapsed nav and a chosen theme), and a wrong address landing on
 * something that explains itself instead of a blank screen.
 */
import { expect, test } from '@playwright/test';
import { keptCase, mockRepairApi, repairRow } from './support/repairs';
import {
  chooseTheme,
  clearStoredPreferences,
  expectCurrentSection,
  goto,
  nav,
  navEntry,
  openAccountMenu,
  openSection,
  pageHeading,
  readTheme,
  readThrough,
  reload,
  sectionHeading,
  sectionLanding,
  SECTIONS,
  signedInAs,
  withoutTheStream,
  FIXTURE,
} from './support/fixtures';

// These run in both projects: the phone's navigation is a bar at the bottom
// rather than a column at the side, but every one of these is a question about
// routing, history or the theme, and the answer has to be the same at both
// widths. The one exception is marked where it is.

test('every navigation entry routes to its page and is marked as current', async ({ page }) => {
  await goto(page, '/', 'Overview');

  for (const section of SECTIONS) {
    // Whichever way this width offers the section: the sidebar lists all
    // twelve, the phone's bar lists four and the sheet holds the rest.
    await openSection(page, section.path);

    await expect(page).toHaveURL(sectionLanding(section));
    await expect(pageHeading(page, sectionHeading(section))).toBeVisible();
    if ('immersive' in section) {
      // Its own chrome: nothing to mark current, and Exit is the way out.
      await expect(nav(page)).toHaveCount(0);
      await page.getByRole('link', { name: 'Exit', exact: true }).click();
      await expect(nav(page)).toBeVisible();
      continue;
    }
    await expectCurrentSection(page, section.path);
  }
});

/*
 * A page says where it is once. A detail page draws the trail in its own
 * header, with the link back to its section; the top bar used to repeat it, so
 * a provider's page named the provider twice before a fact about it, and on a
 * phone it was the top bar's copy that had to be cut to "Providers › de...".
 * Settings has no breadcrumb of its own, so there the top bar keeps it.
 */
test('a detail page says where it is once, and Settings still says it in the bar', async ({
  page,
}) => {
  await goto(page, `/providers/${FIXTURE.providerId}`, FIXTURE.provider);
  await expect(page.getByRole('navigation', { name: 'Breadcrumb' })).toHaveCount(1);
  await expect(page.getByRole('navigation', { name: 'Breadcrumb' })).toContainText('Providers');
  await expect(page.locator('.topbar .crumb')).toHaveCount(0);
  // The name is still in the bar, which is what an operator reads to know which
  // of several open tabs this is.
  await expect(page.locator('.topbar .page')).toContainText(FIXTURE.provider);

  await goto(page, '/settings/appearance', 'Appearance');
  await expect(page.locator('.topbar .crumb')).toHaveText('Settings');
});

test('every page ends in a footer that says which product this is and who makes it', async ({
  page,
}) => {
  // A signed-in screenshot is usually the first anyone outside the team sees
  // of Zoomies, and the footer is the one line on it that says what it is,
  // where the docs are and who builds it. docs/ui-guidelines.md promises all
  // three, and promises that the credit is the one link in the shell that
  // leaves the product -- so it opens a new tab and hands over no referrer.
  await goto(page, '/runners', 'Runners');

  const footer = page.getByRole('contentinfo');
  await expect(footer.getByText('Zoomies', { exact: true })).toBeVisible();
  await expect(footer.getByRole('link', { name: 'Docs' })).toHaveAttribute(
    'href',
    'https://zoomies.sh/quickstart/',
  );

  const credit = footer.getByRole('link', { name: 'EyUp.io' });
  await expect(credit).toBeVisible();
  await expect(footer.getByText(/Developed by/)).toBeVisible();
  await expect(credit).toHaveAttribute('href', 'https://eyup.io');
  await expect(credit).toHaveAttribute('target', '_blank');
  await expect(credit).toHaveAttribute('rel', /noopener/);
});

test('the browser back button returns to the previous page', async ({ page }) => {
  await goto(page, '/', 'Overview');
  await openSection(page, '/runners');
  await expect(pageHeading(page, 'Runners')).toBeVisible();

  await openSection(page, '/workflows');
  await expect(pageHeading(page, 'Workflows')).toBeVisible();

  await page.goBack();
  await expect(pageHeading(page, 'Runners')).toBeVisible();
  await expect(page).toHaveURL(/\/runners$/);

  await page.goBack();
  await expect(pageHeading(page, 'Overview')).toBeVisible();
  await expect(page).toHaveURL(/127\.0\.0\.1:\d+\/$/);
});

test('a collapsed navigation is still collapsed after a reload', async ({ page }) => {
  // The exception: a phone's navigation is a bar at the bottom with nothing to
  // collapse, and mobile.spec.ts asserts that the control is absent there.
  test.skip(!!test.info().project.use.isMobile, 'there is no collapse control on a phone');

  await goto(page, '/', 'Overview');
  await expect(page.locator('html')).not.toHaveAttribute('data-nav', 'collapsed');

  await page.getByRole('button', { name: 'Collapse the navigation' }).click();
  await expect(page.locator('html')).toHaveAttribute('data-nav', 'collapsed');
  await expect(page.getByRole('button', { name: 'Expand the navigation' })).toBeVisible();

  await reload(page, 'Overview');
  // The attribute is applied by the inline script in index.html before first
  // paint, so a collapsed nav must never flash open on the way back.
  await expect(page.locator('html')).toHaveAttribute('data-nav', 'collapsed');
  await expect(page.getByRole('button', { name: 'Expand the navigation' })).toBeVisible();
  // Collapsed or not, every section is still reachable and still named.
  for (const section of SECTIONS) {
    await expect(navEntry(page, section.path)).toHaveCount(1);
  }
});

test('the theme defaults to dark, and a choice survives a reload', async ({ page }) => {
  await goto(page, '/', 'Overview');
  const first = await readTheme(page);
  expect(first.attribute, 'dark is the default').toBe('dark');
  expect(first.stored, 'a default is not a stored choice').toBeNull();

  await chooseTheme(page, 'light');
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
  expect((await readTheme(page)).stored).toBe('light');

  await reload(page, 'Overview');
  const after = await readTheme(page);
  expect(after.attribute).toBe('light');
  expect(after.stored).toBe('light');

  // Following the system is a choice too, so it has to be remembered: it is
  // no longer what an empty browser gets.
  await chooseTheme(page, 'system');
  expect((await readTheme(page)).stored).toBe('system');
  await reload(page, 'Overview');
  expect((await readTheme(page)).attribute).toBeNull();

  // And with nothing stored it is the default again.
  await clearStoredPreferences(page);
  await reload(page, 'Overview');
  expect((await readTheme(page)).attribute).toBe('dark');
});

test('an unknown address renders the not-found page, not a blank screen', async ({ page }) => {
  await goto(page, '/nowhere/at/all', 'Page not found');

  await expect(page.getByText('That address does not exist')).toBeVisible();
  // Exact: the brand mark is "Zoomies, go to the overview".
  await expect(page.getByRole('link', { name: 'Go to the overview', exact: true })).toBeVisible();
  await expect(page).toHaveTitle(/Page not found/);
  // The shell is still there, so the operator is not stranded.
  await expect(nav(page)).toBeVisible();

  await page.getByRole('link', { name: 'Go to the overview', exact: true }).click();
  await expect(pageHeading(page, 'Overview')).toBeVisible();
});

test('a page whose code does not arrive recovers without the operator doing anything', async ({
  page,
}) => {
  await goto(page, '/', 'Overview');

  // A phone on a flaky link loses the request for the route's chunk; an
  // upgraded controller answers 404 for it. Both look like this, and neither
  // should leave "That page could not be loaded" on the screen when the very
  // next attempt would have worked.
  // Reached with openSection rather than navEntry: the phone's bottom bar
  // carries only the four primary sections, and Hosts is not one of them, so
  // clicking the bar entry directly waits for a link that is in the side menu.
  let dropped = 0;
  await page.route(/\/assets\/Hosts\.[^/]*\.js$/, async (route) => {
    if (dropped === 0) {
      dropped += 1;
      await route.abort('connectionfailed');
      return;
    }
    await route.fallback();
  });

  await openSection(page, '/hosts');

  await expect(pageHeading(page, 'Hosts')).toBeVisible();
  expect(dropped, 'the chunk request really was dropped once').toBe(1);
  await expect(page.getByText('That page could not be loaded')).toHaveCount(0);
});

test('a page whose code never arrives says so rather than reloading forever', async ({ page }) => {
  await goto(page, '/', 'Overview');

  // Every attempt fails, including the ones after a recovery reload. The
  // operator gets an explanation and a button, not a tab that reloads itself
  // in a loop.
  await page.route(/\/assets\/Hosts\.[^/]*\.js$/, (route) => route.abort('connectionfailed'));

  await openSection(page, '/hosts');

  await expect(page.getByText('That page could not be loaded')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByRole('button', { name: 'Try again' })).toBeVisible();
  // The shell survives, so the rest of the fleet is still one click away.
  await expect(nav(page)).toBeVisible();
});

/*
 * A tab left open across a deployment goes on running the build it loaded. The
 * chunk recovery below catches the loud half of that -- a route whose code is
 * gone 404s and the tab reloads -- but a tab that already holds every chunk it
 * needs never fails, so it can serve an old page for as long as it stays open.
 * On a phone, backgrounded for days rather than closed, that is the ordinary
 * case: the fleet moves on and the screen in somebody's pocket does not.
 */
test('a tab that has been open across an upgrade moves to the new build', async ({ page }) => {
  await goto(page, '/', 'Overview');

  // Something to lose, so the reload is provable rather than assumed: a
  // client-side navigation keeps this, a full page load cannot.
  await page.evaluate(() => ((window as unknown as { marker?: string }).marker = 'same-document'));

  // The controller is upgraded under the tab. Nothing has failed to load --
  // this tab holds every chunk it has asked for -- so only the build being
  // different says anything is out of date.
  // A different build every time it is asked, which is what a rollout part way
  // through looks like -- or two controllers behind one address.
  let asked = 0;
  await page.route('**/api/v1/meta', async (route) => {
    asked += 1;
    const read = await readThrough<Record<string, unknown>>(route);
    if (!read) return;
    const { response, body } = read;
    await route.fulfill({
      response,
      json: { ...body, version: `build-${asked}`, commit: `commit${asked}` },
    });
  });
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));

  await openSection(page, '/hosts');
  await expect(pageHeading(page, 'Hosts')).toBeVisible({ timeout: 20_000 });

  const marker = await page.evaluate(() => (window as unknown as { marker?: string }).marker);
  expect(
    marker,
    'the navigation stayed in the same document, so the tab is still the old build',
  ).toBeUndefined();

  // Once per tab, though. The version is still moving under it -- the stub
  // answers with a new build on every request -- so without a limit every
  // navigation from here becomes a page load, for as long as the rollout takes.
  await page.evaluate(() => ((window as unknown as { marker?: string }).marker = 'second'));
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await openSection(page, '/workflows');
  await expect(pageHeading(page, 'Workflows')).toBeVisible({ timeout: 20_000 });
  expect(
    await page.evaluate(() => (window as unknown as { marker?: string }).marker),
    'the tab reloaded a second time for the same upgrade',
  ).toBe('second');
});

// A tab with nowhere to record that it has already moved cannot know it has,
// so it must not move at all: an old page is a smaller problem than a tab that
// reloads itself on every navigation and never settles.
test('a tab that cannot remember a reload does not spend one', async ({ page }) => {
  await page.addInitScript(() => {
    Object.defineProperty(window, 'sessionStorage', {
      configurable: true,
      get() {
        throw new DOMException('denied', 'SecurityError');
      },
    });
  });
  await goto(page, '/', 'Overview');
  await page.evaluate(() => ((window as unknown as { marker?: string }).marker = 'kept'));

  await page.route('**/api/v1/meta', async (route) => {
    const read = await readThrough<Record<string, unknown>>(route);
    if (!read) return;
    const { response, body } = read;
    await route.fulfill({ response, json: { ...body, version: 'a-newer-build' } });
  });
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));

  await openSection(page, '/hosts');
  await expect(pageHeading(page, 'Hosts')).toBeVisible({ timeout: 20_000 });
  expect(
    await page.evaluate(() => (window as unknown as { marker?: string }).marker),
    'the tab reloaded with no way to record that it had',
  ).toBe('kept');
});

test('an upgrade under an open tab reloads even just after another failure', async ({ page }) => {
  await goto(page, '/', 'Overview');

  // The cooldown exists so a chunk that is *broken* cannot loop the tab. It was
  // also stopping the one case a reload certainly fixes: the controller was
  // upgraded, so every chunk name this tab holds is gone from the new build.
  // A tab that had any failure in the previous thirty seconds -- a dropped
  // request on a train, say -- then sat on "That page could not be loaded" for
  // a page a single reload would have fixed, and went on running code the
  // fleet had moved past everywhere else.
  //
  // The controller says which build it is, so an upgrade is something the tab
  // can recognise rather than guess at.
  //
  // Nothing here stubs the route that answers with the build. An earlier
  // version of this test did, and so it went on passing while the endpoint it
  // asked -- liveness, which answers `{"ok":true}` and nothing else -- gave an
  // empty version every time, leaving the upgrade case dead in the shipped
  // binary. The identity below therefore comes from the running controller.
  await page.evaluate(() => {
    sessionStorage.setItem('zoomies.chunk-reload', String(Date.now()));
    sessionStorage.setItem('zoomies.chunk-reload-version', 'the-build-this-tab-started-on');
  });

  // The chunk is gone, the way an upgrade leaves it, until the tab reloads.
  let reloaded = false;
  page.on('request', (request) => {
    if (request.isNavigationRequest() && request.frame() === page.mainFrame()) {
      reloaded = true;
    }
  });
  await page.route(/\/assets\/Hosts\.[^/]*\.js$/, async (route) => {
    if (!reloaded) {
      await route.fulfill({ status: 404, body: 'not found' });
      return;
    }
    await route.fallback();
  });

  await openSection(page, '/hosts');

  await expect(pageHeading(page, 'Hosts')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByText('That page could not be loaded')).toHaveCount(0);

  // And the reload is spent against the build the controller actually reports,
  // so the same upgrade cannot reload the tab twice. Comparing against what the
  // server says, rather than a constant, is what makes this fail if the client
  // ever asks a route that has no build to give.
  const identity = await page.evaluate(async () => {
    const meta = (await (await fetch('/api/v1/meta')).json()) as {
      version?: string;
      commit?: string;
    };
    return [meta.version, meta.commit].filter((v) => typeof v === 'string' && v !== '').join(' ');
  });
  expect(identity, 'the controller must report a build the tab can recognise').not.toBe('');
  expect(await page.evaluate(() => sessionStorage.getItem('zoomies.chunk-reload-version'))).toBe(
    identity,
  );
});

// A bug report needs the build, and the sidebar -- or on a phone, the More
// sheet -- is the chrome that never scrolls away, so the build is said there on
// every page: a release by its tag, a build from main by its commit.
test('the navigation says which build of Zoomies is running', async ({ page }) => {
  await goto(page, '/', 'Overview');
  const meta = await page.request.get('/api/v1/meta').then((r) => r.json());
  if (test.info().project.use.isMobile) {
    await page.getByRole('button', { name: 'More', exact: true }).click();
  }
  const build = page.locator('p.build');
  await expect(build).toBeVisible();
  await expect(build).toHaveText(/^(Release|Dev|Local build)\s+\S+/);
  if (meta.commit) {
    await expect(build).toContainText(
      meta.version_channel?.startsWith('v') ? meta.version_channel : meta.commit.slice(0, 7),
    );
  }
});

// Eli repairs is one entry in the navigation and four pages: the hub, the repair
// page, setup, and one repair. Each lives under the one path, so the entry stays lit
// on all of them and the person always knows which section they are in.
test('Eli repairs stays lit on the repair page, the setup page and an attempt', async ({
  page,
}) => {
  await mockRepairApi(page, {
    attempts: {
      'rep-1': repairRow({ id: 'rep-1', details: { case: keptCase() } }),
    },
  });
  for (const [path, heading] of [
    ['/repairs', 'Eli repairs'],
    ['/repairs/new?repo=acme%2Fsite&run=9', 'CI failed on PR #17'],
    ['/repairs/setup', 'Repair settings'],
    ['/repairs/rep-1', 'Retry transient 502s'],
  ] as const) {
    await goto(page, path, heading);
    await expectCurrentSection(page, '/repairs');
  }
});

// The page went to a sign-in form with no reason given, which reads as a fault, or as
// something the person did.
test('a session that ends says so on the sign-in page, and signing out does not', async ({
  page,
}) => {
  const ended = page.getByText('Your session has ended. Sign in again to continue.');
  const admin = { kind: 'token', id: 'tok_pretend', name: 'a token', role: 'admin' };
  await withoutTheStream(page);
  await signedInAs(page, 'admin');
  await page.route('**/api/v1/auth/login', (route) => route.fulfill({ json: admin }));
  await page.route('**/api/v1/auth/logout', (route) => route.fulfill({ status: 204 }));
  await goto(page, '/runners', 'Runners');

  const refuse = (url: URL) => /^\/api\/v1\/(pools|hosts|runners|stats)$/.test(url.pathname);
  await page.route(refuse, (route) =>
    route.fulfill({ status: 401, json: { error: { code: 'unauthorized', message: 'sign in' } } }),
  );
  // The page may ask again by itself first, and a button would go with it.
  await page.keyboard.press('r');
  await expect(ended).toBeVisible();

  await page.unroute(refuse);
  await page.fill('input[name="username"]', 'ada');
  await page.fill('input[name="password"]', 'correct horse battery');
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await expect(pageHeading(page, 'Runners')).toBeVisible();

  await (await openAccountMenu(page)).getByRole('menuitem', { name: 'Sign out' }).click();
  await expect(page.getByRole('heading', { name: 'Sign in to Zoomies' })).toBeVisible();
  await expect(ended).toHaveCount(0);
});
