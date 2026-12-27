/**
 * Adding a host, from the page that does it.
 *
 * The page's promise is that an operator never has to leave it: it comes
 * filled in, hands over one command, and says when the machine has joined.
 * The join itself is made the way an agent makes it -- a POST to the agent
 * route carrying the token the page showed -- so what is proved is the real
 * hand-off, against the real binary, rather than a mock of either half.
 */
import { expect, test, type Page } from '@playwright/test';
import {
  clearStoredPreferences,
  closeHostCard,
  expectNoReload,
  FIXTURE,
  goto,
  openHostCapacityMap,
  openHostCard,
  pageHeading,
  plantMarker,
  readThrough,
  reload,
} from './support/fixtures';

/**
 * The install command. A <pre> carries no role of its own, so it is reached
 * inside the named hand-off panel by the installer it invokes. The credential
 * is shell-quoted, and should stay that way even when this test reads it back.
 */
function installCommand(page: Page) {
  return page
    .getByRole('region', { name: 'Run this on the new host' })
    .locator('pre', { hasText: 'zoomies.sh/install.sh' });
}

/** Read the one argument after --join-token, quoted or not. */
async function joinToken(page: Page): Promise<string | undefined> {
  const command = await installCommand(page).innerText();
  return /--join-token\s+['"]?(zoojoin_[^'"\s]+)/.exec(command)?.[1];
}

/**
 * Keep a joined host at the capacity it joined with.
 *
 * The controller keeps a host at its recommended size unless the host says
 * otherwise, and a host that reports a machine with no memory to spare has a
 * recommendation of one runner. The pass that applies it runs every few
 * seconds, so on a fast machine a test finishes first and on a slow runner the
 * capacity it asserts has already been changed under it: "throttled to 1 of 1"
 * and "throttled from 1" for a host that joined with two or four. These tests
 * are about the throttle and what the card says of it, so the host is set to be
 * left alone. The capacity travels with the setting and the host is read back,
 * so a pass that got in between the join and this request is undone rather than
 * left for the test to find.
 */
async function keepCapacity(page: Page, hostId: string, capacity: number): Promise<void> {
  const kept = await page.request.patch(`/api/v1/hosts/${hostId}`, {
    data: { auto_adjust: 'off', capacity },
  });
  expect(kept.ok(), 'the host was set to be left alone').toBeTruthy();
  const host = (await kept.json()) as { capacity: number; auto_adjust: string };
  expect(host.auto_adjust, 'the host keeps its own capacity').toBe('off');
  expect(host.capacity, 'the host has the capacity it joined with').toBe(capacity);
}

/** The chips offering the labels the seeded pools select hosts by. */
function labelOffers(page: Page) {
  return page.getByRole('group', { name: 'Labels pools here select hosts by' });
}

test('the page comes filled in and hands over a command carrying the token', async ({ page }) => {
  await goto(page, '/hosts/new', 'Add a host');
  const origin = new URL(page.url()).origin;

  // The address this browser reached the controller on, since the test
  // server has no external URL of its own.
  await expect(page.getByRole('textbox', { name: 'Controller address' })).toHaveValue(origin);
  // Capacity is the agent's to decide unless told otherwise.
  await expect(page.getByRole('textbox', { name: 'Capacity' })).toHaveValue('');
  await expect(page.getByRole('textbox', { name: 'Capacity' })).toHaveAttribute(
    'placeholder',
    'Automatic',
  );

  // The seeded pools select hosts by architecture, so both values are on
  // offer; taking one puts it in the editor and takes it off the offer.
  const offers = labelOffers(page);
  await expect(offers.getByRole('button', { name: 'arch=amd64' })).toBeVisible();
  await offers.getByRole('button', { name: 'arch=arm64' }).click();
  await expect(page.getByRole('textbox', { name: 'Label 1 key' })).toHaveValue('arch');
  await expect(page.getByRole('textbox', { name: 'Label 1 value' })).toHaveValue('arm64');
  await expect(offers.getByRole('button', { name: 'arch=arm64' })).toHaveCount(0);
  // A host carries one value per key, so the other offer replaces rather than adds.
  await offers.getByRole('button', { name: 'arch=amd64' }).click();
  await expect(page.getByRole('textbox', { name: 'Label 1 value' })).toHaveValue('amd64');
  await expect(page.getByRole('textbox', { name: 'Label 2 key' })).toHaveCount(0);

  await page.getByRole('button', { name: 'Get the command' }).click();
  await expect(page.getByRole('heading', { name: 'Run this on the new host' })).toBeVisible();
  const command = installCommand(page);
  // The address is a loopback one, so the command only works on this machine.
  // The first step says so beside the field; the screen it is copied from says it too.
  await expect(
    page.getByText(/which only the controller's own machine can reach/).first(),
  ).toBeVisible();
  // The command is shown in the window the operator will run it in: the
  // terminal on the dark stage, with the copy control inside it.
  const terminal = page
    .getByRole('region', { name: 'Run this on the new host' })
    .locator('.terminal')
    .first();
  await expect(terminal).toBeVisible();
  await expect(terminal.locator('pre').first()).toContainText('zoomies');
  await expect(terminal.getByRole('button', { name: 'Copy the install command' })).toBeVisible();
  await expect(command).toContainText('--mode agent');
  await expect(command).toContainText(`--controller '${origin}'`);
  await expect(command).toContainText('--version dev');
  await expect(page.getByText('Host install channel').locator('..')).toContainText(':dev');
  // The version facts are the window's own record: the full width of the
  // command, under it and above the copy control, never beside the control
  // in the fine print.
  const geometry = await terminal.evaluate((el) => {
    const r = (q: string) => el.querySelector(q)!.getBoundingClientRect();
    const pre = r('pre');
    const facts = r('.facts-panel');
    const copy = r('.foot button');
    return { pre, facts, copy };
  });
  expect(geometry.facts.top).toBeGreaterThanOrEqual(geometry.pre.bottom);
  expect(geometry.copy.top).toBeGreaterThanOrEqual(geometry.facts.bottom);
  expect(Math.abs(geometry.facts.width - geometry.pre.width)).toBeLessThan(2);
  // What the agent will own on that machine is one click from the command
  // that hands it over, before anybody runs it.
  await expect(
    page
      .getByRole('region', { name: 'Run this on the new host' })
      .getByRole('link', { name: 'written down in the security guide' }),
  ).toHaveAttribute('href', 'https://zoomies.sh/security/#what-the-agent-owns-on-a-host');
  // The page has other live regions -- the connection, the problems count --
  // so the waiting view is reached inside the panel that holds it, which also
  // says that this test's own address answers only on this machine.
  await expect(
    page
      .getByRole('region', { name: 'Run this on the new host' })
      .getByRole('status')
      .filter({ hasText: 'Waiting for the host to join' }),
  ).toBeVisible();

  // Going back keeps what was typed and revokes the token, so the settings
  // cost one click to fix and no credential is left lying about.
  await page.getByRole('button', { name: 'Discard this token and change the settings' }).click();
  await expect(page.getByRole('heading', { name: 'Describe the host' })).toBeVisible();
  await expect(page.getByRole('textbox', { name: 'Label 1 value' })).toHaveValue('amd64');
});

test('the page says so the moment the host joins, without a reload', async ({ page }) => {
  await goto(page, '/hosts/new', 'Add a host');
  await labelOffers(page).getByRole('button', { name: 'arch=arm64' }).click();
  await page.getByRole('button', { name: 'Get the command' }).click();

  const token = await joinToken(page);
  expect(token, 'the command carries the token').toBeTruthy();
  await plantMarker(page);

  // Unique, because a host that joins under an existing name takes over its
  // row, and a retry must not inherit a leftover from a failed run.
  const name = `e2e-host-${Date.now()}`;
  let hostId = '';
  try {
    const join = await page.request.post('/api/v1/agent/join', {
      data: {
        protocol_version: 1,
        join_token: token,
        name,
        capacity: 3,
        os: 'linux',
        arch: 'arm64',
        version: 'e2e',
        backends: [{ kind: 'docker', available: true }],
      },
    });
    expect(join.ok(), 'the agent join succeeded').toBeTruthy();
    hostId = ((await join.json()) as { host_id: string }).host_id;

    await expect(page.getByRole('heading', { name: `${name} joined` })).toBeVisible();
    await expect(page.getByText('linux/arm64')).toBeVisible();
    // The token's labels reached the host, and the agent's own capacity stood
    // because the page left it blank.
    await expect(page.locator('dd', { hasText: 'arch=arm64' })).toBeVisible();
    await expect(page.locator('dd', { hasText: '3 runners at once' })).toBeVisible();
    // The arm pool selects arch=arm64 and runs on Docker, which this host offers.
    await expect(page.getByText(`can place runners here: ${FIXTURE.armPool}`)).toBeVisible();
    await expectNoReload(page);
  } finally {
    if (hostId) await page.request.delete(`/api/v1/hosts/${hostId}?force=true`);
  }
});

test('the Hosts page leads here', async ({ page }) => {
  await goto(page, '/hosts', 'Hosts');
  await page.getByRole('link', { name: 'Add a host' }).first().click();
  await expect(pageHeading(page, 'Add a host')).toBeVisible();
});

/**
 * A host that reports no memory left is held and, since the same measurement
 * is what overwhelms it, throttled on the same heartbeat. The card shows the
 * throttle's sentence rather than the hold's, because it says everything the
 * hold's does and what happens next. The memory figure recovers on the next
 * beat; the throttle stays a rung until the host has been calm for five
 * minutes, which is the fleet's promise rather than this test's.
 *
 * The same host's runtime then fails. That used to be a log line on the host
 * and nothing else; one beat puts it on the card, with when the recovery
 * attempt is due and how old the report is, and in the drawer, and the next
 * beat without it clears both. It rides on this host rather than joining one
 * of its own because joins are rate limited per address, and both projects
 * share one controller.
 */
test('host usage distinguishes a connected agent from held new starts and recovers', async ({
  page,
}, testInfo) => {
  await goto(page, '/hosts/new', 'Add a host');
  await page.getByRole('button', { name: 'Get the command' }).click();
  const token = await joinToken(page);
  const name = `usage-host-${Date.now()}`;
  let hostId = '';
  try {
    const join = await page.request.post('/api/v1/agent/join', {
      data: {
        protocol_version: 1,
        join_token: token,
        name,
        capacity: 2,
        os: 'linux',
        arch: 'amd64',
        cpus: 8,
        memory_mb: 16384,
        version: 'dev',
        backends: [{ kind: 'docker', available: true }],
      },
    });
    expect(join.ok()).toBeTruthy();
    const credentials = (await join.json()) as { host_id: string; agent_token: string };
    hostId = credentials.host_id;
    await keepCapacity(page, hostId, 2);
    const heartbeat = async (memory: number, runtime?: object) => {
      const response = await page.request.post('/api/v1/agent/heartbeat', {
        headers: { Authorization: `Bearer ${credentials.agent_token}` },
        data: {
          protocol_version: 1,
          usage: { cpu_percent: 20, memory_available_mb: memory },
          ...(runtime ? { runtime } : {}),
        },
      });
      expect(response.ok()).toBeTruthy();
    };
    await heartbeat(0);
    await goto(page, '/hosts', 'Hosts');
    const card = page.getByRole('article', { name, exact: true });
    // Two slots stepped to one: the controller's sentence names the rung,
    // the measurement and what the running work is doing. It is why this host
    // takes less work, so it is on the card before anything is opened.
    await expect(card.getByRole('button', { name: /^Details for / })).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    await expect(card).toContainText(
      "throttled to 1 of 2 slots (step 1 of 3) after sustained pressure: available memory is at or below the host's reserve",
    );
    await expect(card).toContainText('running jobs continue');
    await expect(card).toContainText(/0 of 1 slots in use\s*· throttled from 2/);
    // The slots line is the way into the runners holding them, and it names
    // this host rather than the list of every host.
    await expect(card.getByRole('link', { name: /slots in use/ })).toHaveAttribute(
      'href',
      `/runners?host_id=${hostId}`,
    );
    // The heartbeat and the usage lines are detail, and are behind Details.
    await openHostCard(card);
    await expect(card).toContainText('Agent connected');
    await expect(card).toContainText('CPU usage 20%');
    await expect(card).toContainText('0 B memory available');
    await testInfo.attach('host-pressure-hold', {
      body: await card.screenshot(),
      contentType: 'image/png',
    });
    await heartbeat(8192);
    await expect(card).toContainText('8.0 GB memory available');
    // Still on its rung: calm has to last before a step is given back.
    await expect(card).toContainText('throttled from 2');

    // A runtime that is cooling down is a reason too, so it is looked for with
    // the fold shut. retry_in is a Go duration on the wire: nanoseconds.
    await closeHostCard(card);
    await heartbeat(8192, {
      failures: 3,
      kind: 'unavailable',
      error: 'backend: not available on this host: no socket at /var/run/docker.sock',
      retry_in: 40_000_000_000,
    });
    const recovering = card.getByTestId('host-runtime-recovering');
    await expect(recovering).toContainText('Runtime recovering: third failure in a row');
    await expect(recovering).toContainText(/Retrying in \d+s/);
    await expect(recovering).toContainText(/Reported (just now|\d+s ago)/);
    await testInfo.attach('host-runtime-recovering', {
      body: await card.screenshot(),
      contentType: 'image/png',
    });
    const problems = (await page.request.get('/api/v1/problems').then((r) => r.json())) as {
      items?: { code?: string; target_id?: string; fix?: string; since?: string }[];
    };
    const entry = (problems.items ?? []).find(
      (p) => p.code === 'host.runtime_recovering' && p.target_id === hostId,
    );
    expect(entry, 'the drawer carries the runtime cooldown').toBeTruthy();
    expect(entry?.fix).toContain('systemctl start docker');
    expect(entry?.since).toBeTruthy();

    // A beat with no report is a runtime that works again.
    await heartbeat(8192);
    await expect(recovering).toHaveCount(0);
  } finally {
    if (hostId) await page.request.delete(`/api/v1/hosts/${hostId}?force=true`);
  }
});

/**
 * A throttle is the fleet's answer to a host that has stopped keeping up, and
 * the card has to carry all of it: that it happened, how far, why, what it
 * costs the running jobs, and how it ends -- plus the one thing an operator
 * can do about it early, once the cause is known and gone.
 */
test('a host under sustained pressure is throttled, says why, and an operator can lift it', async ({
  page,
}, testInfo) => {
  await goto(page, '/hosts/new', 'Add a host');
  await page.getByRole('button', { name: 'Get the command' }).click();
  const token = await joinToken(page);
  const name = `throttle-host-${Date.now()}`;
  let hostId = '';
  try {
    const join = await page.request.post('/api/v1/agent/join', {
      data: {
        protocol_version: 1,
        join_token: token,
        name,
        capacity: 4,
        os: 'linux',
        arch: 'amd64',
        cpus: 8,
        memory_mb: 16384,
        version: 'dev',
        backends: [{ kind: 'docker', available: true }],
      },
    });
    expect(join.ok()).toBeTruthy();
    const credentials = (await join.json()) as { host_id: string; agent_token: string };
    hostId = credentials.host_id;
    await keepCapacity(page, hostId, 4);
    // A load average of twenty on eight CPUs is a runnable queue the machine
    // is not draining, and it steps the throttle up on the first beat: memory
    // is left healthy so the sentence names the load and nothing else. The CPU
    // is busy behind it, because the load line counts only then: a machine
    // whose load is processes waiting on a disk or a pull, with the cores
    // idle, is not one that fewer runners would help.
    const beat = await page.request.post('/api/v1/agent/heartbeat', {
      headers: { Authorization: `Bearer ${credentials.agent_token}` },
      data: {
        protocol_version: 1,
        usage: { cpu_percent: 92, memory_available_mb: 8192, load_average_1m: 20 },
      },
    });
    expect(beat.ok()).toBeTruthy();

    await goto(page, '/hosts', 'Hosts');
    const card = page.getByRole('article', { name, exact: true });
    // All of this is why the host takes less work than it was given, so it is
    // on the card as it opens, with Details still shut.
    await expect(card.getByRole('button', { name: /^Details for / })).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    // The badge carries the step in its tooltip, so hovering answers "how bad".
    await card.getByText('Throttled', { exact: true }).hover();
    await expect(page.locator('.bubble:popover-open')).toContainText(/^Throttled, step 1 of 3/);
    await expect(card).toContainText(
      "throttled to 3 of 4 slots (step 1 of 3) after sustained pressure: the 1-minute load average is 20.0, at least twice the host's 8 CPUs",
    );
    await expect(card).toContainText('the throttle lifts one step after 5m of calm');
    await expect(card).toContainText(/0 of 3 slots in use\s*· throttled from 4/);
    // The load average is a figure about the machine, and is behind Details.
    await openHostCard(card);
    await expect(card).toContainText('load 20');
    await testInfo.attach('host-throttled', {
      body: await card.screenshot(),
      contentType: 'image/png',
    });

    // Lifting it is a menu action, and the card follows without a reload.
    await plantMarker(page);
    await card.getByRole('button', { name: /Actions for/ }).click();
    await page.getByRole('menuitem', { name: 'Lift the throttle' }).click();
    await expect(card).toContainText(/0 of 4 slots in use/);
    await expect(card).not.toContainText('throttled from');
    await expect(card.getByText(/^Throttled, step/)).toHaveCount(0);
    await expect(page.getByText(`Throttle lifted on ${name}`)).toBeVisible();
    await expectNoReload(page);

    // And the controller agrees: the row is clear, not just the card.
    const read = await page.request.get(`/api/v1/hosts/${hostId}`);
    const host = (await read.json()) as { throttle?: unknown; effective_capacity: number };
    expect(host.throttle).toBeUndefined();
    expect(host.effective_capacity).toBe(4);
  } finally {
    if (hostId) await page.request.delete(`/api/v1/hosts/${hostId}?force=true`);
  }
});

/**
 * Cordoning is the one thing an operator does to a host that the page must get
 * right in both directions: a card that claims a host is cordoned when the
 * controller refused would have somebody reboot a machine a job can still land
 * on. The card menu and the host page's Next step panel share one action, so
 * this is the test that pins what that action does -- the same words, the same
 * optimism, and the same walk back on a refusal.
 */
test('a host is cordoned and uncordoned from its card menu, and a refusal puts it back', async ({
  page,
}) => {
  await goto(page, '/hosts/new', 'Add a host');
  await page.getByRole('button', { name: 'Get the command' }).click();
  const token = await joinToken(page);
  // Never a demo host: demo-arm-1 is cordoned in the seed, and every other spec
  // on this shared server reads the demo fleet as it was seeded.
  const name = `cordon-host-${Date.now()}`;
  let hostId = '';
  try {
    const join = await page.request.post('/api/v1/agent/join', {
      data: {
        protocol_version: 1,
        join_token: token,
        name,
        capacity: 1,
        os: 'linux',
        arch: 'amd64',
        cpus: 4,
        memory_mb: 8192,
        version: 'dev',
        backends: [{ kind: 'docker', available: true }],
      },
    });
    expect(join.ok()).toBeTruthy();
    const credentials = (await join.json()) as { host_id: string; agent_token: string };
    hostId = credentials.host_id;
    const beat = await page.request.post('/api/v1/agent/heartbeat', {
      headers: { Authorization: `Bearer ${credentials.agent_token}` },
      data: { protocol_version: 1 },
    });
    expect(beat.ok()).toBeTruthy();
    const cordoned = async (): Promise<boolean | undefined> =>
      (
        (await page.request.get(`/api/v1/hosts/${hostId}`).then((r) => r.json())) as {
          cordoned?: boolean;
        }
      ).cordoned;

    await goto(page, '/hosts', 'Hosts');
    const card = page.getByRole('article', { name, exact: true });
    await expect(card).toBeVisible();
    await expect(card).not.toContainText('Cordoned.');
    await plantMarker(page);

    await card.getByRole('button', { name: /Actions for/ }).click();
    await page.getByRole('menuitem', { name: 'Cordon this host', exact: true }).click();
    // Exact, because the card's own status pill reads "<name> Cordoned" in its
    // accessible text and a substring match would find the card as well as the toast.
    await expect(page.getByText(`${name} cordoned`, { exact: true })).toBeVisible();
    await expect(card).toContainText('Cordoned.');
    await expectNoReload(page);
    expect(await cordoned()).toBe(true);

    // A refusal is reported, and the card is what the controller says it is
    // rather than what the click hoped for.
    await page.route('**/api/v1/hosts/*/cordon', (route) =>
      route.fulfill({
        status: 409,
        contentType: 'application/json',
        body: JSON.stringify({
          error: { code: 'conflict', message: 'That host changed underneath you.' },
        }),
      }),
    );
    await card.getByRole('button', { name: /Actions for/ }).click();
    await page.getByRole('menuitem', { name: 'Uncordon this host', exact: true }).click();
    await expect(page.locator('.toast[data-tone="error"]')).toContainText(
      `${name} was not uncordoned`,
    );
    await expect(card, 'the card rolled back').toContainText('Cordoned.');
    expect(await cordoned(), 'and the controller never saw it').toBe(true);
    await page.unroute('**/api/v1/hosts/*/cordon');

    // Now for real: the same menu item, and the card follows.
    await card.getByRole('button', { name: /Actions for/ }).click();
    await page.getByRole('menuitem', { name: 'Uncordon this host', exact: true }).click();
    await expect(page.getByText(`${name} uncordoned`, { exact: true })).toBeVisible();
    await expect(card).not.toContainText('Cordoned.');
    await expectNoReload(page);
    expect(await cordoned()).toBe(false);
  } finally {
    if (hostId) await page.request.delete(`/api/v1/hosts/${hostId}?force=true`);
  }
});

test('runner capacity is adjustable from the host card without opening the full editor', async ({
  page,
}) => {
  await goto(page, '/hosts', 'Hosts');
  const card = page.getByRole('article', { name: 'demo-builder-1', exact: true });
  let patched: Record<string, unknown> | null = null;
  await page.route('**/api/v1/hosts/*', async (route) => {
    if (route.request().method() !== 'PATCH') {
      await route.continue();
      return;
    }
    patched = route.request().postDataJSON() as Record<string, unknown>;
    await route.fulfill({ status: 200, contentType: 'application/json', body: '{}' });
  });

  await card.getByRole('button', { name: 'Adjust', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'Adjust demo-builder-1' });
  await dialog.getByRole('spinbutton', { name: 'Maximum runners on this host' }).fill('7');
  // The slider is the same setting: it followed the typed figure.
  await expect(dialog.getByRole('slider', { name: 'Runner slots' })).toHaveAttribute(
    'aria-valuetext',
    '7 runners',
  );
  await dialog.getByRole('button', { name: 'Save changes' }).click();

  await expect(dialog).toBeHidden();
  // The reserve travels with the capacity, because the host reports both
  // figures and the dialog offers both. Its value is whatever the host had
  // -- another spec on this shared server may have set it -- so only the
  // figure this test typed is pinned.
  await expect.poll(() => patched).toMatchObject({ capacity: 7 });
  expect(Object.keys(patched ?? {}).sort()).toEqual([
    'capacity',
    'reserve_cpus',
    'reserve_disk_mb',
    'reserve_memory_mb',
  ]);
});

test('a refused capacity is withdrawn when the figure is changed, and only that figure', async ({
  page,
}) => {
  await goto(page, '/hosts', 'Hosts');
  const card = page.getByRole('article', { name: 'demo-builder-1', exact: true });
  await page.route('**/api/v1/hosts/*', async (route) => {
    if (route.request().method() !== 'PATCH') return route.fallback();
    await route.fulfill({
      status: 422,
      contentType: 'application/json',
      body: JSON.stringify({
        error: { code: 'validation_failed', message: 'that capacity is refused' },
        errors: [
          { field: 'capacity', message: 'This host cannot hold that many.' },
          { field: 'reserve_cpus', message: 'That reserve leaves nothing for runners.' },
        ],
      }),
    });
  });

  await card.getByRole('button', { name: 'Adjust', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'Adjust demo-builder-1' });
  const capacity = dialog.getByRole('spinbutton', { name: 'Maximum runners on this host' });
  const save = dialog.getByRole('button', { name: 'Save changes' });
  await capacity.fill('6');
  await save.click();
  await expect(dialog).toContainText('This host cannot hold that many.');
  await expect(save).toBeDisabled();

  await capacity.fill('5');
  await expect(dialog).not.toContainText('This host cannot hold that many.');
  // Only the answer about the capacity is withdrawn; the one about the reserve
  // is about something the operator has not touched.
  await expect(dialog).toContainText('That reserve leaves nothing for runners.');
  await expect(save).toBeEnabled();
});

/*
 * The adjust dialog says what fits and marks it on each slider. Past that
 * mark it warns rather than refuses -- the operator who knows the jobs are
 * light is right to go past it -- and one press puts everything back on the
 * recommendation.
 */
test('the adjust dialog recommends, warns past the recommendation and can set itself to it', async ({
  page,
}) => {
  await goto(page, '/hosts', 'Hosts');
  // demo-builder-1: 16 cores, 32 GB. The number is the one the controller would
  // set this host to, read from it rather than worked out again here: another
  // spec can leave a pool on this shared server that asks for more and can never
  // run on this host, and the dialog used to be sized by that one.
  const builder = await page.request
    .get('/api/v1/hosts')
    .then((r) => r.json() as Promise<{ items: Record<string, number | string>[] }>)
    .then((page) => page.items.find((h) => h.name === 'demo-builder-1'));
  if (!builder) throw new Error('demo-builder-1 is not in the fixture');
  const { capacity: recommended, ask_cpus: askCpus } = await page.request
    .get(`/api/v1/hosts/${builder.id}/recommendation`)
    .then((r) => r.json() as Promise<{ capacity: number; ask_cpus: number }>);
  // With the recommended core held back, which is where the button below puts it.
  expect(recommended).toBeLessThanOrEqual(Math.floor((16 - 1) / askCpus));
  const card = page.getByRole('article', { name: 'demo-builder-1', exact: true });
  await card.getByRole('button', { name: 'Adjust', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'Adjust demo-builder-1' });
  await expect(dialog).toContainText(`room for ${recommended} runner`);

  const slots = dialog.getByRole('slider', { name: 'Runner slots' });
  const cores = dialog.getByRole('slider', { name: 'Cores held back' });
  const memory = dialog.getByRole('slider', { name: 'Memory held back' });
  await expect(slots).toHaveAttribute('aria-valuetext', `${builder.capacity} runners`);

  // Past the recommendation on slots: the callout says by how much.
  await dialog.getByRole('spinbutton', { name: 'Maximum runners on this host' }).fill('12');
  const warning = dialog.getByRole('status').filter({ hasText: 'Above the recommendation' });
  await expect(warning).toContainText(`12 runners would ask for ${12 * askCpus} cores`);

  // Too much held back: a different sentence, on the reserve. End is the
  // last notch, all but one core.
  await cores.focus();
  await page.keyboard.press('End');
  await expect(cores).toHaveAttribute('aria-valuetext', '15 cores');
  await expect(
    dialog.getByRole('status').filter({ hasText: 'More cores held back than recommended' }),
  ).toBeVisible();

  // One press: everything back on the mark, and the warnings gone.
  await dialog.getByRole('button', { name: 'Set to recommendations' }).click();
  await expect(dialog).toContainText(`room for ${recommended} runner`);
  await expect(slots).toHaveAttribute(
    'aria-valuetext',
    recommended === 1 ? '1 runner' : `${recommended} runners`,
  );
  await expect(cores).toHaveAttribute('aria-valuetext', '1 core');
  await expect(memory).toHaveAttribute('aria-valuetext', '3 GB');
  await expect(dialog.getByRole('status')).toHaveCount(0);
  await expect(dialog.getByRole('button', { name: 'Set to recommendations' })).toBeDisabled();
  // A step past it re-enables the button: the recommendation is a place to
  // come back to, not a lock.
  await memory.focus();
  await page.keyboard.press('ArrowRight');
  await expect(memory).toHaveAttribute('aria-valuetext', '4 GB');
  await expect(dialog.getByRole('button', { name: 'Set to recommendations' })).toBeEnabled();
});

/*
 * The capacity map is one chart of every host, and the operator chooses
 * which hosts and which figures are on it. The choice survives a reload:
 * somebody watching two machines out of forty wants them there tomorrow.
 */
test('the host capacity map toggles hosts and measurements, and remembers the choice', async ({
  page,
}) => {
  await goto(page, '/hosts', 'Hosts');
  const map = await openHostCapacityMap(page);
  const chart = map.getByRole('img').first();
  // Two measurements on by default, across every host the fixture has: the
  // demo fleet and whatever the diagnostics fixture adds beside it.
  const hostList = await page.request
    .get('/api/v1/hosts')
    .then((r) => r.json() as Promise<{ items: { id: string }[] }>);
  const n = hostList.items.length;
  expect(n).toBeGreaterThanOrEqual(3);
  await expect(chart).toHaveAttribute(
    'aria-label',
    new RegExp(`^${2 * n} lines across ${n} of ${n} hosts`),
  );

  // History came from the samples route: a series for every host, and the
  // demo hosts' measured CPU on it.
  const samples = await page.request
    .get('/api/v1/hosts/samples?window=1h')
    .then((r) => r.json() as Promise<{ items: { host_id: string; cpu_percent?: number }[] }>);
  // Every host now in the fleet has a series; a host another spec deleted
  // keeps its rows until the prune, and is not a host on this chart.
  const sampled = new Set(samples.items.map((s) => s.host_id));
  for (const host of hostList.items) expect(sampled.has(host.id)).toBe(true);
  expect(samples.items.some((s) => typeof s.cpu_percent === 'number')).toBe(true);

  const measurements = map.getByRole('group', { name: 'Measurements shown' });
  await measurements.getByRole('button', { name: 'Memory used' }).click();
  await expect(chart).toHaveAttribute(
    'aria-label',
    new RegExp(`^${3 * n} lines across ${n} of ${n} hosts`),
  );
  await measurements.getByRole('button', { name: 'CPU used' }).click();
  await expect(chart).toHaveAttribute(
    'aria-label',
    new RegExp(`^${2 * n} lines across ${n} of ${n} hosts`),
  );

  const hosts = map.getByRole('group', { name: 'Hosts shown' });
  const arm = hosts.getByRole('button', { name: /^demo-arm-1/ });
  await arm.click();
  await expect(arm).toHaveAttribute('aria-pressed', 'false');
  await expect(chart).toHaveAttribute(
    'aria-label',
    new RegExp(`^${2 * (n - 1)} lines across ${n - 1} of ${n} hosts`),
  );
  // "Only" narrows the chart to one host.
  await hosts.getByRole('button', { name: 'Only' }).first().click();
  await expect(chart).toHaveAttribute('aria-label', new RegExp(`across 1 of ${n} hosts`));

  // The window is a control of the panel too.
  await map.getByRole('button', { name: 'The last hour, minute by minute' }).click();
  await expect(chart).toHaveAttribute('aria-label', /the last hour, minute by minute/);

  await page.reload();
  await page.getByRole('heading', { level: 1, name: 'Hosts' }).waitFor();
  await expect(map.getByRole('img').first()).toHaveAttribute(
    'aria-label',
    new RegExp(`^2 lines across 1 of ${n} hosts, the last hour, minute by minute`),
  );
  // The legend row says which host is on, in words as well as in colour:
  // the first row is demo-arm-1, the hosts being listed by name.
  await expect(hosts.getByRole('button', { name: /^demo-arm-1/ })).toHaveAttribute(
    'aria-pressed',
    'true',
  );
  await expect(hosts.getByRole('button', { name: /^demo-builder-1/ })).toHaveAttribute(
    'aria-pressed',
    'false',
  );
});

/**
 * A host's disk is the resource that runs out first and says nothing when it
 * does.
 *
 * Every slot on the machine still reads as free, so the fleet keeps placing
 * work there, and the job fails part-way through a checkout or a cache
 * restore -- which reads as a flaky build rather than as a full disk. The
 * agent has measured it since ZF-103; until now it was stored and never shown.
 */
test('a host says how much disk its runners have, and marks the one that is nearly out', async ({
  page,
}) => {
  await goto(page, '/hosts', 'Hosts');

  const roomy = page.getByRole('article', { name: 'demo-builder-1', exact: true });
  await openHostCard(roomy);
  await expect(roomy).toContainText('GB free of');
  // 717 GB of 1024: the figure is the work directory's filesystem, in the
  // same units the rest of the card uses.
  await expect(roomy).toContainText(/717 GB free of 1,024/);

  // The one at six percent is marked, because "31 GB free" beside "512" is
  // not something anybody reads as urgent on its own.
  const tight = page.getByRole('article', { name: 'demo-builder-2', exact: true });
  await openHostCard(tight);
  const low = tight.locator('.low');
  await expect(low).toHaveText(/31 GB free of 512/);

  // And the roomy one is not marked, or the mark says nothing.
  await expect(roomy.locator('.low')).toHaveCount(0);
});

/**
 * Slots say whether the fleet will place another runner here; the committed
 * figures say whether the machine can carry it.
 *
 * They are different questions, and only the second one explains a host with
 * free slots taking nothing. The reservation has decided placement since
 * ZF-103b and appeared nowhere: an operator could see what a machine was and
 * what it had left, but not what the fleet had already promised away on it.
 */
test('a host shows what the fleet has committed on it, and lets an operator hold some back', async ({
  page,
}) => {
  await goto(page, '/hosts', 'Hosts');

  const card = page.getByRole('article', { name: 'demo-builder-1', exact: true });
  await openHostCard(card);
  const committed = card.getByRole('region', { name: /Resources committed/ });
  await expect(committed).toBeVisible();
  // 16 CPUs and 32 GB, less the floors, against what the runners on it hold:
  // 14.2 CPUs rather than 16. The scheduler keeps a twentieth of the machine
  // back for the daemon and the agent, and this is the demo's embedded host --
  // the controller runs on it -- so it keeps a core back for the controller too.
  await expect(committed).toContainText('CPU');
  await expect(committed).toContainText('Memory');
  await expect(committed).toContainText(/of 14\.2/);

  // And the reserve is settable from the same card, in Adjust -- the one place
  // that owns this host's resources -- against the figures it has reported.
  await plantMarker(page);
  await card.getByRole('button', { name: 'Adjust', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'Adjust demo-builder-1' });
  await expect(dialog).toBeVisible();
  const memory = dialog.getByRole('slider', { name: 'Memory held back' });
  await expect(memory).toBeVisible();
  // 8 GB is a notch on a 32 GB machine; the slider is driven by the keyboard
  // because that is what an operator without a mouse has.
  await memory.focus();
  await page.keyboard.press('Home');
  for (let i = 0; i < 20 && (await memory.getAttribute('aria-valuetext')) !== '8 GB'; i++) {
    await page.keyboard.press('ArrowRight');
  }
  await expect(memory).toHaveAttribute('aria-valuetext', '8 GB');
  await dialog.getByRole('button', { name: 'Save changes' }).click();
  await expect(dialog).not.toBeVisible();

  // 32 GB less the 8 GB held back: the bar is drawn against what may actually
  // be placed on, not against the machine.
  await expect(committed).toContainText(/of 24 GB/);
  await expectNoReload(page);
});

/**
 * A reserve larger than the machine leaves nothing placeable, and is what
 * typing megabytes where you meant gigabytes looks like.
 *
 * The sliders cannot reach it -- their last notch leaves room to place on --
 * so this is pinned where a hand-written request still arrives: the API
 * refuses it, and the refusal says what is wrong rather than clamping.
 */
test('a reserve that would leave nothing to place on is refused', async ({ page }) => {
  const hosts = await page.request
    .get('/api/v1/hosts')
    .then((r) => r.json() as Promise<{ items: Record<string, unknown>[] }>);
  const host = hosts.items.find((h) => h.name === 'demo-builder-2');
  expect(host, 'demo-builder-2 is in the fixture').toBeTruthy();
  const refused = await page.request.patch(`/api/v1/hosts/${String(host?.id)}`, {
    data: { reserve_memory_mb: Number(host?.memory_mb ?? 0) },
  });
  expect(refused.status()).toBe(422);
  expect(await refused.text()).toContain('nothing to place on');
});

/**
 * The two settings a host has, each reached from the thing it describes: the
 * resources from Adjust beside the slot bar, and the tags from the block
 * that lists them. Capacity was on both once, with two different ideas of a
 * good number, and only one of them knew what a runner in this fleet asks for.
 * A tag is a label stored on the host, so what is sent is still `labels`.
 */
test('the tags dialog edits tags and nothing else', async ({ page }) => {
  await goto(page, '/hosts', 'Hosts');
  const card = page.getByRole('article', { name: 'demo-builder-1', exact: true });
  let patched: Record<string, unknown> | null = null;
  await page.route('**/api/v1/hosts/*', async (route) => {
    if (route.request().method() !== 'PATCH') {
      await route.continue();
      return;
    }
    patched = route.request().postDataJSON() as Record<string, unknown>;
    await route.fulfill({ status: 200, contentType: 'application/json', body: '{}' });
  });

  await card.getByRole('button', { name: /Actions for/ }).click();
  await page.getByRole('menuitem', { name: 'Edit tags' }).click();
  const dialog = page.getByRole('dialog', { name: 'Tags on demo-builder-1' });
  await expect(dialog).toBeVisible();
  // No resource setting in here at all: that is Adjust's, and the dialog says so.
  await expect(dialog).toContainText('Capacity and the reserve are under Adjust');
  await expect(dialog.getByRole('slider')).toHaveCount(0);
  await expect(dialog.getByRole('spinbutton')).toHaveCount(0);

  await dialog.getByRole('button', { name: 'Save changes' }).click();
  await expect(dialog).toBeHidden();
  expect(Object.keys(patched ?? {})).toEqual(['labels']);
});

/**
 * The three ways a join is refused, at the route an agent calls.
 *
 * A token is single-use and lasts an hour by default, so "already used" is an
 * ordinary failure rather than an edge case -- and the page that mints the
 * token is where an operator comes back to when it happens. Each refusal is a
 * sentence rather than a status code.
 *
 * Expiry is pinned at the API tier instead: making a token old enough means
 * forging the row, since `CreateJoinToken` reads a non-positive TTL as "use the
 * default", and a browser has no way to do that.
 */
test('a token that is spent or nonsense is refused with a reason', async ({ page }) => {
  await goto(page, '/hosts/new', 'Add a host');
  await page.getByRole('button', { name: 'Get the command' }).click();
  const token = await joinToken(page);
  expect(token, 'the command carries the token').toBeTruthy();

  const join = (joinToken: string, name: string) =>
    page.request.post('/api/v1/agent/join', {
      data: {
        protocol_version: 1,
        join_token: joinToken,
        name,
        capacity: 1,
        os: 'linux',
        arch: 'amd64',
        version: 'e2e',
        backends: [{ kind: 'docker', available: true }],
      },
    });

  const name = `e2e-refusal-${Date.now()}`;
  let hostId = '';
  try {
    // Nonsense first, so nothing has been spent: a truncated paste, or the
    // token id from the Hosts page rather than the secret shown once beside it.
    const garbage = await join('zoojoin_notatoken', `${name}-garbage`);
    expect(garbage.status(), 'a token that never existed').toBe(422);
    expect(JSON.stringify(await garbage.json())).toMatch(/join token/i);

    // Then the real one, which works exactly once.
    const first = await join(token as string, name);
    expect(first.ok(), 'the first join succeeded').toBeTruthy();
    hostId = ((await first.json()) as { host_id: string }).host_id;

    const second = await join(token as string, `${name}-second`);
    expect(second.status(), 'the same token twice').toBe(422);
    expect(JSON.stringify(await second.json())).toMatch(/join token/i);
  } finally {
    if (hostId) await page.request.delete(`/api/v1/hosts/${hostId}?force=true`);
  }
});

test('an older remote agent offers a copyable upgrade command without a join token', async ({
  page,
}) => {
  const command =
    "curl -fsSL https://zoomies.sh/install.sh | sh -s -- --upgrade --mode agent --version 'v1.2.3'";
  await page.addInitScript(() => {
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: {
        writeText: async (value: string) => sessionStorage.setItem('copied-upgrade', value),
      },
    });
  });
  await page.route(/\/api\/v1\/hosts(?:\?.*)?$/, async (route) => {
    const read = await readThrough(route);
    if (!read) return;
    const { body } = read;
    body.items = body.items.map((host: { name: string }) =>
      host.name === 'demo-builder-1'
        ? {
            ...host,
            embedded: false,
            version: '1.0',
            version_skew: 'behind',
            upgrade_version: '1.2.3',
            upgrade_command: command,
            upgrade_note: 'Run this on the host. Its existing credentials are kept.',
          }
        : host,
    );
    await route.fulfill({ json: body });
  });
  // And no stream: the host this test invents is a rewritten list response,
  // and the demo fleet's own heartbeat publishes the real one every thirty
  // seconds. A `host.updated` frame landing between the page and the click
  // takes the upgrade notice off the card for good, which is a test that
  // passes or fails on when in the half-minute it happened to run.
  await page.route('**/api/v1/events*', (route) =>
    route.fulfill({
      status: 200,
      headers: { 'content-type': 'text/event-stream', 'cache-control': 'no-store' },
      body: '',
    }),
  );
  await goto(page, '/hosts', 'Hosts');
  const card = page.getByRole('article', { name: 'demo-builder-1', exact: true });
  // Folded away until it is asked for, so that a fleet due an upgrade is still
  // a grid of comparable cards rather than a page of repeated instructions.
  const reveal = card.getByText('Update this agent to 1.2.3');
  await expect(card.getByText(command)).toBeHidden();
  await reveal.click();
  await expect(card.getByText(command)).toBeVisible();
  await card.getByRole('button', { name: 'Copy the upgrade command' }).click();
  await expect
    .poll(() => page.evaluate(() => sessionStorage.getItem('copied-upgrade')))
    .toBe(command);
  await expect(card).not.toContainText('--join-token');
});

/*
 * The memory a host may lend is the answer to "why was my job not given more?",
 * and its ledger is behind the figure. A ledger that only hover reaches is one a
 * keyboard and a finger cannot read, so the figure is a button: focus opens what
 * hover does, and a tap leaves it open until the next tap elsewhere.
 */
test("a host's memory to lend opens its ledger from the keyboard and from a tap", async ({
  page,
  isMobile,
}) => {
  const pool = {
    supported: true,
    capacity_mb: 9000,
    lent_mb: 1536,
    pool_mb: 7464,
    floor_mb: 2662,
    committed_mb: 12288,
    idle_reserve_mb: 4096,
    start_reserve_mb: 0,
    binding: 'ledger',
    observing: 0,
    enforcing: 3,
    at: new Date().toISOString(),
  };
  await page.route(/\/api\/v1\/hosts(?:\?.*)?$/, async (route) => {
    const read = await readThrough(route);
    if (!read) return;
    const { body } = read;
    body.items = body.items.map((host: { name: string }) =>
      host.name === 'demo-builder-1' ? { ...host, memory_pool: pool } : host,
    );
    await route.fulfill({ json: body });
  });
  // No stream, for the reason the upgrade test gives: a `host.updated` frame
  // from the demo fleet's own heartbeat would replace the host this test wrote.
  await page.route('**/api/v1/events*', (route) =>
    route.fulfill({
      status: 200,
      headers: { 'content-type': 'text/event-stream', 'cache-control': 'no-store' },
      body: '',
    }),
  );
  await goto(page, '/hosts', 'Hosts');
  const card = page.getByRole('article', { name: 'demo-builder-1', exact: true });
  await openHostCard(card, 'keyboard');
  const figure = card.getByTestId('host-memory-pool');
  const ledger = page.locator('.host-pool-tip .bubble:popover-open');

  // A button, so it is in the tab order, and its sentence is its description.
  await expect(figure).toHaveJSProperty('tagName', 'BUTTON');
  await expect(figure).toHaveAccessibleDescription(/this host may lend in all/);
  await figure.scrollIntoViewIfNeeded();
  await expect(ledger).toHaveCount(0);

  await figure.focus();
  await expect(figure).toBeFocused();
  await expect(ledger).toBeVisible();
  await expect(ledger).toContainText('Kept free for the host');
  await expect(ledger).toContainText('Lent so far');
  await expect(figure).toHaveAttribute('aria-expanded', 'true');
  await page.keyboard.press('Escape');
  await expect(ledger).toHaveCount(0);
  await expect(figure).toHaveAttribute('aria-expanded', 'false');

  // A tap, where there is no hover to do it: open, and still open once the
  // finger is off it.
  if (isMobile) await figure.tap();
  else await figure.click();
  await expect(ledger).toBeVisible();
  await expect(ledger).toContainText('May be lent, by the ledger');
});

/*
 * The map's shortest windows are drawn finer than the controller's minute
 * samples, ten seconds to a point, so an operator watching a job land can
 * see each heartbeat rather than the last of every two. The history behind
 * them is still the samples route, asked for the same span.
 */
test('the host capacity map has windows down to the last minute, drawn ten seconds to a point', async ({
  page,
}) => {
  await goto(page, '/hosts', 'Hosts');
  const map = await openHostCapacityMap(page);
  const chart = map.getByRole('img').first();
  const windows = map.getByRole('group', { name: 'Window' });
  await expect(windows.getByRole('button')).toHaveText([
    '1m',
    '5m',
    '10m',
    '1h',
    '6h',
    '24h',
    '7d',
  ]);

  const fetched = page.waitForRequest((r) => r.url().includes('/api/v1/hosts/samples?window=5m'));
  await windows.getByRole('button', { name: 'The last 5 minutes, in 10-second points' }).click();
  await fetched;
  await expect(chart).toHaveAttribute('aria-label', /the last 5 minutes, in 10-second points/);
  // Thirty points across five minutes, and the timeline control steps through them.
  await expect(map.getByRole('slider', { name: 'Inspect a moment' })).toHaveAttribute('max', '29');
  // A moment in a sub-minute window is named to the second.
  await expect(map.locator('output')).toHaveText(/^\d{1,2}:\d{2}:\d{2}/);

  await windows.getByRole('button', { name: 'The last minute, in 10-second points' }).click();
  await expect(map.getByRole('slider', { name: 'Inspect a moment' })).toHaveAttribute('max', '5');
  await expect(chart).toHaveAttribute('aria-label', /the last minute, in 10-second points/);
});

/*
 * The map has two layouts. Every host on one plot is for asking which
 * machine is the busy one; a plot per host is for asking what one machine
 * has been doing, and the plots share one x axis and one crosshair so a
 * moment is still read across the fleet. The choice is remembered.
 */
test('the host capacity map can draw a chart per host, sharing one crosshair', async ({ page }) => {
  await goto(page, '/hosts', 'Hosts');
  const map = await openHostCapacityMap(page);
  const n = await page.request
    .get('/api/v1/hosts')
    .then((r) => r.json() as Promise<{ items: { id: string }[] }>)
    .then((h) => h.items.length);
  const layout = map.getByRole('group', { name: 'Layout' });
  await expect(layout.getByRole('button', { name: /^Overlay/ })).toHaveAttribute(
    'aria-pressed',
    'true',
  );

  await layout.getByRole('button', { name: /^Per host/ }).click();
  // One chart for each host, named for it, and the overlay's chart is gone.
  const charts = map.getByRole('img', { name: /lines, the last 24 hours/ });
  await expect(charts).toHaveCount(n);
  await expect(map.getByRole('img', { name: /^demo-arm-1: 2 lines/ })).toBeVisible();
  await expect(map.getByRole('img', { name: /lines across/ })).toHaveCount(0);

  // Hovering one chart draws the crosshair on all of them, at the same moment.
  const first = charts.first();
  const box = await first.boundingBox();
  await first.hover({ position: { x: box!.width * 0.4, y: box!.height * 0.5 } });
  await expect(map.locator('.cursor')).toHaveCount(n);
  const xs = await map
    .locator('.cursor')
    .evaluateAll((els) => els.map((e) => e.getAttribute('x1')));
  expect(new Set(xs).size).toBe(1);
  await expect(map.locator('output')).toContainText(/\d{1,2}:\d{2}/);
  await page.mouse.move(0, 0);

  // The rows still head their charts, and switching a host off takes its chart.
  const hosts = map.getByRole('group', { name: 'Hosts shown' });
  await hosts.getByRole('button', { name: /^demo-arm-1/ }).click();
  await expect(charts).toHaveCount(n - 1);
  await hosts.getByRole('button', { name: /^demo-arm-1/ }).click();
  await expect(charts).toHaveCount(n);

  await page.reload();
  await page.getByRole('heading', { level: 1, name: 'Hosts' }).waitFor();
  await expect(layout.getByRole('button', { name: /^Per host/ })).toHaveAttribute(
    'aria-pressed',
    'true',
  );
  await expect(charts).toHaveCount(n);
  await layout.getByRole('button', { name: /^Overlay/ }).click();
  await expect(map.getByRole('img', { name: /lines across/ })).toHaveCount(1);
});

/*
 * The chart says a machine was busy at a moment, and the next question is what it
 * was running. The link carries the whole span the point covers, and the list it
 * opens is held to it: not narrowed to what is running now, and not widened by the
 * next filter somebody touches.
 */
test('a moment on the capacity map opens the jobs that were running on that host then', async ({
  page,
  isMobile,
}) => {
  // The moment is taken from a job, so the list it opens is known to hold one.
  const ran = await page.request
    .get('/api/v1/jobs?state=completed&managed=true&limit=200')
    .then((r) => r.json() as Promise<{ items: { host_id?: string; started_at?: string }[] }>)
    .then((body) =>
      body.items.find(
        (j) => j.host_id && Date.now() - new Date(j.started_at!).getTime() > 3_600_000,
      ),
    );
  if (!ran) throw new Error('expected a job that ran on a host over an hour ago');
  const name = await page.request
    .get(`/api/v1/hosts/${ran.host_id}`)
    .then((r) => r.json() as Promise<{ name: string }>)
    .then((host) => host.name);

  // A minute turning over part-way through would move the chosen moment.
  await page.clock.setFixedTime(new Date());
  await goto(page, '/hosts', 'Hosts');
  const map = await openHostCapacityMap(page);
  const link = map.getByRole('link', { name: new RegExp(`^Jobs on ${name}`) });
  // Nothing chosen: what is running there now.
  await expect(link).toHaveAccessibleName(`Jobs on ${name} now`);
  await expect(link).toHaveAttribute('href', `/jobs?host_id=${ran.host_id}&state=in_progress`);

  // The 24-hour window draws a quarter of an hour to a point. Where its last one ends
  // is read from the page, whose clock may be a minute behind this one.
  const slider = map.getByRole('slider', { name: 'Inspect a moment' });
  const last = Number(await slider.getAttribute('max'));
  await slider.fill(String(last));
  await expect(link).toHaveAttribute('href', /running_until=/);
  const newest = new URL((await link.getAttribute('href'))!, 'http://x');
  const edge = new Date(newest.searchParams.get('running_until')!).getTime();
  const back = Math.floor((edge - new Date(ran.started_at!).getTime()) / 900_000);
  await slider.fill(String(last - back));
  await expect(link).toHaveAccessibleName(new RegExp(`^Jobs on ${name} at `));
  const href = new URL((await link.getAttribute('href'))!, 'http://x');
  const since = new Date(href.searchParams.get('running_since')!).getTime();
  const until = new Date(href.searchParams.get('running_until')!).getTime();
  expect(until - since, 'the whole point, not the minute it is named for').toBe(900_000);
  expect(href.searchParams.has('state'), 'a past moment asks for no status').toBe(false);

  if (isMobile) {
    const box = await link.boundingBox();
    expect(box!.height, 'tall enough for a finger').toBeGreaterThanOrEqual(44);
  }
  // Every control of the row stays on the row, and the row on the screen.
  for (const width of isMobile ? [390] : [834, 1024, 1440]) {
    await page.setViewportSize({ width, height: 900 });
    const over = await map
      .getByRole('group', { name: 'Hosts shown' })
      .evaluate((el) => el.scrollWidth - el.clientWidth);
    expect(over, `the rows fit at ${width}`).toBeLessThanOrEqual(0);
  }

  const asked = page.waitForRequest((r) => new URL(r.url()).pathname === '/api/v1/jobs');
  await link.focus();
  await page.keyboard.press('Enter');
  const sent = new URL((await asked).url()).searchParams;
  expect(sent.get('host_id')).toBe(ran.host_id);
  expect(new Date(sent.get('running_since')!).getTime()).toBe(since);
  expect(new Date(sent.get('running_until')!).getTime()).toBe(until);
  expect(sent.has('state'), 'the page does not add its own status').toBe(false);

  await expect(pageHeading(page, 'Jobs')).toBeVisible();
  const { total } = await page.request
    .get(`/api/v1/jobs?managed=true&${href.searchParams}`)
    .then((r) => r.json() as Promise<{ total: number }>);
  expect(total, 'the job the moment was taken from ran in it').toBeGreaterThan(0);
  await expect(page.locator('section.list-card .eyebrow')).toHaveText(
    `${total} ${total === 1 ? 'job' : 'jobs'}`,
  );
  const chips = page.getByRole('group', { name: 'Filters in effect' });
  const running = chips.getByRole('button', { name: /^Remove the Running filter .+ to / });
  await expect(running).toHaveCount(1);
  await expect(chips).toContainText(name);

  // Another filter leaves it in force, and the status with it.
  await page.getByRole('searchbox', { name: 'Search jobs' }).fill('a');
  await expect(page).toHaveURL(/[?&]q=a/);
  expect(new URL(page.url()).searchParams.get('running_since')).toBe(
    href.searchParams.get('running_since'),
  );
  await expect(running).toHaveCount(1);
  // One chip, so one press takes both ends off.
  await running.click();
  await expect(running).toHaveCount(0);
  await expect(page).not.toHaveURL(/running_/);
  await goto(page, `${href.pathname}${href.search}`, 'Jobs');
  await expect(running).toHaveCount(1);
  await chips.getByRole('button', { name: 'Clear all' }).click();
  await expect(page).not.toHaveURL(/running_|host_id/);
});

test('the map says which moment its Jobs links open, and a host off the chart is all now', async ({
  page,
}) => {
  // A minute turning over part-way through would move the chosen moment.
  await page.clock.setFixedTime(new Date());
  await goto(page, '/hosts', 'Hosts');
  const map = await openHostCapacityMap(page);
  const said = map.getByText(/^Figures and Jobs links are for /);
  await expect(said).toHaveText('Figures and Jobs links are for now.');
  await map.getByRole('slider', { name: 'Inspect a moment' }).fill('10');
  const at = (await map.locator('output').textContent())!.trim();
  await expect(said).toHaveText(`Figures and Jobs links are for ${at}.`);

  const row = map.getByRole('group', { name: 'Hosts shown' }).locator('.host').first();
  const link = row.getByRole('link', { name: /^Jobs on / });
  await expect(link).toHaveAttribute('href', /running_since=/);
  await row.locator('button.toggle').click();
  await expect(link).toHaveAttribute('href', /state=in_progress$/);
  await expect(link).toHaveAccessibleName(/ now$/);
  await expect(said).toHaveText(
    `Figures and Jobs links are for ${at}. A host off the chart shows now.`,
  );
});

test('the chosen moment is never written over the slider, however narrow the map', async ({
  page,
  isMobile,
}) => {
  await goto(page, '/hosts', 'Hosts');
  const map = await openHostCapacityMap(page);
  const slider = map.getByRole('slider', { name: 'Inspect a moment' });
  // The longest label is a day and a time together.
  await map.getByRole('button', { name: /^7d,/ }).click();
  await slider.fill('10');
  const back = map.getByRole('button', { name: 'Back to now' });
  await expect(back).toBeVisible();
  for (const width of isMobile ? [390, 320, 360, 430] : [600, 834, 1024, 1440]) {
    await page.setViewportSize({ width, height: 900 });
    const [a, ...rest] = await Promise.all(
      [slider, map.locator('output'), back].map(async (l) => (await l.boundingBox())!),
    );
    expect(a!.width, `room to drag at ${width}`).toBeGreaterThanOrEqual(100);
    for (const b of rest) {
      const apart = b.x >= a!.x + a!.width || b.y >= a!.y + a!.height || b.y + b.height <= a!.y;
      expect(apart, `clear of the slider at ${width}`).toBe(true);
    }
  }
});

/*
 * Twenty lines on one chart are only readable if one can be singled out.
 * Pointing at a host's row brings its lines forward and steps the rest
 * back; pointing at a measurement's chip does the same for that
 * measurement across every host; and the newest value of the lead
 * measurement is written at the end of every line, so the chart can be read
 * from its right-hand edge alone.
 */
test('the host capacity map singles out a host or a measurement under the pointer, and labels every line end', async ({
  page,
}) => {
  await goto(page, '/hosts', 'Hosts');
  const map = await openHostCapacityMap(page);
  const n = await page.request
    .get('/api/v1/hosts')
    .then((r) => r.json() as Promise<{ items: { id: string }[] }>)
    .then((h) => h.items.length);
  const hosts = map.getByRole('group', { name: 'Hosts shown' });
  const dim = map.locator('.series.dim');
  const lit = map.locator('.series:not(.dim)');
  await expect(lit).toHaveCount(2 * n);
  await expect(dim).toHaveCount(0);

  await hosts.getByRole('button', { name: /^demo-builder-1/ }).hover();
  await expect(lit).toHaveCount(2);
  await expect(dim).toHaveCount(2 * (n - 1));

  const chips = map.getByRole('group', { name: 'Measurements shown' });
  await chips.getByRole('button', { name: 'Runner slots' }).hover();
  await expect(lit).toHaveCount(n);
  // A chip that is not on the chart singles out nothing.
  await chips.getByRole('button', { name: 'Disk used' }).hover();
  await expect(dim).toHaveCount(0);
  await page.mouse.move(0, 0);
  await expect(dim).toHaveCount(0);

  // The end labels say what each host's lead figure is right now, and they
  // agree with the rows beneath, which read the same moment.
  const ends = map.locator('svg text.end');
  await expect(ends).toHaveCount(n);
  // SVG text has no innerText, so the labels are read as content.
  const labels = await ends.evaluateAll((els) => els.map((e) => e.textContent?.trim()));
  const meters = await hosts
    .locator('.meter strong')
    .evaluateAll((els) => els.map((e) => e.textContent?.trim()));
  for (let k = 0; k < n; k++) {
    expect(labels[k]).toMatch(/^\d+%$/);
    // Two meters a row -- CPU then slots -- so the CPU one is every other.
    expect(labels[k]).toBe(meters[2 * k]);
  }

  // Reading a moment from the timeline moves the rows and the headline to it.
  await expect(map.getByText(/hosts? past 85% now/)).toBeVisible();
  await map.getByRole('slider', { name: 'Inspect a moment' }).fill('0');
  await expect(map.getByText(/hosts? past 85% at \d{1,2}:\d{2}/)).toBeVisible();
  await map.getByRole('button', { name: 'Back to now' }).click();
  await expect(map.getByText(/hosts? past 85% now/)).toBeVisible();
});

/*
 * The capacity map is a chart for asking which machine is the busy one, and above
 * the cards it put every host's controls a screen and a half down the page. It is
 * folded behind a button, and the browser remembers whether it was opened.
 *
 * The samples request is the proof that folding saves work and not only space:
 * the map fetches a day of samples and runs a timer for as long as it exists, so
 * a map that is merely hidden would cost the same as one on show. Counting the
 * requests before the page loads, and seeing one arrive once the map opens, is
 * what makes "none while folded" mean something.
 */
test('the host capacity map is folded away until it is asked for, and the choice is remembered', async ({
  page,
  isMobile,
}, testInfo) => {
  const sampleRequests: string[] = [];
  page.on('request', (request) => {
    if (request.url().includes('/api/v1/hosts/samples')) sampleRequests.push(request.url());
  });
  await goto(page, '/hosts', 'Hosts');
  const toggle = page.getByRole('button', { name: 'Host capacity map', exact: true });
  const map = page.getByRole('region', { name: 'Host capacity map', exact: true });
  await expect(toggle).toHaveAttribute('aria-expanded', 'false');
  await expect(map).toHaveCount(0);
  expect(sampleRequests, 'a folded map asks for nothing').toEqual([]);

  // From the keyboard: Enter opens it, and focus stays on the button.
  await toggle.focus();
  await page.keyboard.press('Enter');
  await expect(toggle).toHaveAttribute('aria-expanded', 'true');
  await expect(map).toBeVisible();
  await expect(toggle).toBeFocused();
  await expect.poll(() => sampleRequests.length, 'an open map does ask').toBeGreaterThan(0);
  // Space closes it, and Enter opens it again.
  await page.keyboard.press('Space');
  await expect(toggle).toHaveAttribute('aria-expanded', 'false');
  await expect(map).toHaveCount(0);
  await expect(toggle).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(map).toBeVisible();

  // Remembered per browser: a reload finds it as it was left, and a browser
  // with nothing stored finds it folded again.
  await reload(page, 'Hosts');
  await expect(toggle).toHaveAttribute('aria-expanded', 'true');
  await expect(map).toBeVisible();
  await clearStoredPreferences(page);
  await reload(page, 'Hosts');
  await expect(toggle).toHaveAttribute('aria-expanded', 'false');
  await expect(map).toHaveCount(0);

  if (isMobile) {
    // A finger-sized target, and a tap opens it.
    const box = await toggle.boundingBox();
    expect(box!.height, 'the toggle is tall enough to hit').toBeGreaterThanOrEqual(44);
    await toggle.tap();
    await expect(map).toBeVisible();
    return;
  }

  // Where the first host's controls start, folded: the number the audit quotes.
  // Measured on the demo fleet and written to the report, never guessed.
  const first = page.getByRole('article').first().getByRole('heading', { level: 3 });
  for (const [width, height] of [
    [1440, 900],
    [375, 812],
  ] as const) {
    await page.setViewportSize({ width, height });
    await expect(first).toBeVisible();
    const box = await first.boundingBox();
    testInfo.annotations.push({
      type: `first card heading y at ${width}x${height}`,
      description: String(Math.round(box!.y)),
    });
    // Measured on the demo fleet: 1,323px before the fold and about 690px after,
    // against a 900px screen. A phone's two columns of tiles keep the cards
    // below its first screen either way, so only the desktop is held to it. The page opens
    // on a band (about 220px, switchable off in Appearance), so the first card may start
    // that far under the fold with it showing and must still start on the screen without.
    if (width === 1440) {
      expect(box!.y, 'the first host card starts within a band of the first screen').toBeLessThan(
        height + 220,
      );
    }
  }
});

/*
 * A filter that matches nothing is the one state where the page could look
 * broken: the cards are gone and the reason is a count. It says what it found,
 * what that does and does not mean, and offers every host back with focus
 * landing somewhere that still exists.
 */
test('a health filter that matches nothing says so, and offers every host back', async ({
  page,
}) => {
  // Every host without an OS report and nothing in the problems list, so no host
  // can need attention and the page has to say why that is not good news. The
  // responses are rewritten rather than the fleet changed, because the demo
  // fleet is shared.
  await page.route(/\/api\/v1\/problems(?:\?.*)?$/, (route) =>
    route.fulfill({ json: { ok: true, items: [] } }),
  );
  await page.route(/\/api\/v1\/hosts(?:\?.*)?$/, async (route) => {
    const read = await readThrough(route);
    if (!read) return;
    const { body } = read;
    body.items = body.items.map(({ doctor: _doctor, ...host }: { doctor?: unknown }) => host);
    await route.fulfill({ json: body });
  });
  // And no stream, or a heartbeat's host frame would put a report back.
  await page.route('**/api/v1/events*', (route) =>
    route.fulfill({
      status: 200,
      headers: { 'content-type': 'text/event-stream', 'cache-control': 'no-store' },
      body: '',
    }),
  );
  const total = await page.request
    .get('/api/v1/hosts')
    .then((r) => r.json() as Promise<{ items: unknown[] }>)
    .then((body) => body.items.length);

  await goto(page, '/hosts?health=attention', 'Hosts');
  const chips = page.getByRole('group', { name: 'Show hosts by OS health' });
  await expect(page.getByText('No host needs attention', { exact: true })).toBeVisible();
  await expect(page.getByText(/no current report/)).toBeVisible();
  await expect(page.getByRole('article')).toHaveCount(0);
  await expect(chips.getByRole('button', { name: /^Need attention \d+$/ })).toHaveAttribute(
    'aria-pressed',
    'true',
  );
  await expect(chips.getByRole('button', { name: /^All \d+$/ })).toHaveAttribute(
    'aria-pressed',
    'false',
  );
  await expect(page.getByRole('status').filter({ hasText: 'Showing 0 of' })).toBeVisible();

  await page.getByRole('button', { name: 'Show all hosts' }).click();
  await expect(page).not.toHaveURL(/health=/);
  await expect(chips.getByRole('button', { name: /^All \d+$/ })).toBeFocused();
  await expect(chips.getByRole('button', { name: /^All \d+$/ })).toHaveAttribute(
    'aria-pressed',
    'true',
  );
  await expect(page.getByRole('article')).toHaveCount(total);

  // A chip pressed again lets go, as on every other list.
  const silent = chips.getByRole('button', { name: /^No report \d+$/ });
  await silent.click();
  await expect(silent).toHaveAttribute('aria-pressed', 'true');
  await silent.click();
  await expect(silent).toHaveAttribute('aria-pressed', 'false');
  await expect(page).not.toHaveURL(/health=/);

  // An address that names no filter is every host, not an empty page.
  await goto(page, '/hosts?health=bogus', 'Hosts');
  await expect(page.getByRole('article')).toHaveCount(total);
  await expect(chips.getByRole('button', { name: /^All \d+$/ })).toHaveAttribute(
    'aria-pressed',
    'true',
  );
});

test('a host whose agent cannot lend CPU says so, until its agent can', async ({ page }) => {
  // Elastic CPU moves a live runner's quota through the agent on its host,
  // and an agent too old to advertise that it can leaves every runner of an
  // elastic pool at its share -- silently, unless the host says so. This
  // joins as such an agent does, claiming nothing, then heartbeats as an
  // upgraded one would.
  await goto(page, '/hosts/new', 'Add a host');
  await page.getByRole('button', { name: 'Get the command' }).click();
  const token = await joinToken(page);
  const name = `old-agent-${Date.now()}`;
  let hostId = '';
  try {
    const join = await page.request.post('/api/v1/agent/join', {
      data: {
        protocol_version: 1,
        join_token: token,
        name,
        capacity: 2,
        os: 'linux',
        arch: 'amd64',
        cpus: 8,
        memory_mb: 16384,
        version: 'dev',
        backends: [{ kind: 'docker', available: true }],
      },
    });
    expect(join.ok()).toBeTruthy();
    const credentials = (await join.json()) as { host_id: string; agent_token: string };
    hostId = credentials.host_id;

    await goto(page, '/hosts', 'Hosts');
    const card = page.getByRole('article', { name, exact: true });
    await openHostCard(card);
    await expect(card.getByText('Cannot lend CPU')).toBeVisible();

    const beat = await page.request.post('/api/v1/agent/heartbeat', {
      headers: { Authorization: `Bearer ${credentials.agent_token}` },
      data: { protocol_version: 1, features: ['elastic-cpu'] },
    });
    expect(beat.ok()).toBeTruthy();
    await reload(page, 'Hosts');
    await expect(card).toBeVisible();
    await expect(card.getByText('Cannot lend CPU')).toBeHidden();
  } finally {
    if (hostId) await page.request.delete(`/api/v1/hosts/${hostId}?force=true`);
  }
});

test('a join token that leaves the runner count to the agent says Automatic, not 0', async ({
  page,
}) => {
  await page.route('**/api/v1/join-tokens', async (route) => {
    if (route.request().method() !== 'GET') return route.abort();
    const read = await readThrough(route);
    if (!read) return;
    const token = { prefix: 'zoojoin_auto', created_by: 'ops', labels: {}, usable: true };
    const expires_at = new Date(Date.now() + 900_000).toISOString();
    await route.fulfill({
      response: read.response,
      json: {
        items: [
          { ...token, id: 'join_auto', capacity: 0, expires_at },
          { ...token, id: 'join_four', prefix: 'zoojoin_four', capacity: 4, expires_at },
        ],
      },
    });
  });
  await goto(page, '/hosts', 'Hosts');
  const capacity = (prefix: string) =>
    page.getByRole('row').filter({ hasText: prefix }).locator('td[data-label="Capacity"]');
  await expect(capacity('zoojoin_auto')).toHaveText('Automatic');
  await expect(capacity('zoojoin_four')).toHaveText('4');
});
