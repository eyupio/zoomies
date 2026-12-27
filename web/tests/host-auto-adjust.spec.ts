import { expect, test } from '@playwright/test';
import { goto, readThrough } from './support/fixtures';

// The Adjust dialog shows the controller's own recommendation, which counts the
// disk as well as the cores and memory, and lets an operator choose whether the
// controller keeps the host there. The recommendation and the save are served by
// the test so the numbers are the test's own and the demo host is not changed.
const recommendation = {
  available: true,
  capacity: 3,
  reserve_cpus: 1,
  reserve_memory_mb: 3072,
  reserve_disk_mb: 4096,
  limited_by: 'disk',
  ask_cpus: 2,
  ask_memory_mb: 4096,
  reason: '3 runners fit after the reserve, and disk is the tightest',
};

test('the dialog uses the controller recommendation, says when the disk sets it, and saves the choice', async ({
  page,
}) => {
  await page.route('**/api/v1/hosts/*/recommendation', (route) =>
    route.fulfill({ json: recommendation }),
  );
  let patched: Record<string, unknown> | undefined;
  await page.route('**/api/v1/hosts/*?*', (route) => route.fallback());
  await page.route(/\/api\/v1\/hosts\/[^/?]+$/, async (route) => {
    if (route.request().method() !== 'PATCH') return route.fallback();
    patched = route.request().postDataJSON();
    const read = await readThrough(route, { method: 'GET' });
    if (!read) return;
    return route.fulfill({ response: read.response });
  });
  await goto(page, '/hosts', 'Hosts');
  const card = page.getByRole('article', { name: 'demo-builder-1', exact: true });
  await card.getByRole('button', { name: 'Adjust', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'Adjust demo-builder-1' });

  await expect(dialog.getByTestId('capacity-disk-note')).toContainText('The disk sets this');
  await dialog.getByRole('button', { name: 'Set to recommendations' }).click();
  await expect(dialog.getByRole('slider', { name: 'Runner slots' })).toHaveAttribute(
    'aria-valuetext',
    '3 runners',
  );

  const keep = dialog.getByLabel('Keep at the recommendation');
  await expect(keep).toHaveValue('');
  await keep.selectOption('on');
  await expect(dialog).toContainText('put back within minutes');
  await dialog.getByRole('button', { name: 'Save changes' }).click();
  await expect.poll(() => patched).toBeTruthy();
  expect(patched?.auto_adjust).toBe('on');
  expect(patched?.capacity).toBe(3);
  // The save is answered after it is recorded, and a test that ends in between
  // takes the page from under the handler still answering it.
  await expect(dialog).toBeHidden();
});

test('the words under a slider do not run into each other on a phone', async ({ page }) => {
  await page.setViewportSize({ width: 412, height: 915 });
  await goto(page, '/hosts', 'Hosts');
  const card = page.getByRole('article', { name: 'demo-builder-1', exact: true });
  await card.getByRole('button', { name: 'Adjust', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'Adjust demo-builder-1' });
  await expect(dialog.locator('.marks').first()).toBeAttached();
  const touching = () =>
    dialog.evaluate((node) =>
      [...node.querySelectorAll('.marks')].flatMap((marks) => {
        const words = [...marks.querySelectorAll('.text')].map((text) => ({
          said: text.textContent,
          box: text.getBoundingClientRect(),
        }));
        return words.flatMap((a, i) =>
          words
            .slice(i + 1)
            .filter(
              (b) =>
                a.box.left < b.box.right &&
                b.box.left < a.box.right &&
                a.box.top < b.box.bottom &&
                b.box.top < a.box.bottom,
            )
            .map((b) => `${a.said} over ${b.said}`),
        );
      }),
    );
  await expect.poll(touching).toEqual([]);
});

test('a host that has not said how big it is gets no disk note and the browser figures stand', async ({
  page,
}) => {
  await page.route('**/api/v1/hosts/*/recommendation', (route) =>
    route.fulfill({ json: { available: false } }),
  );
  await goto(page, '/hosts', 'Hosts');
  const card = page.getByRole('article', { name: 'demo-builder-1', exact: true });
  await card.getByRole('button', { name: 'Adjust', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'Adjust demo-builder-1' });
  await expect(dialog.getByTestId('capacity-disk-note')).toHaveCount(0);
  await expect(dialog.getByLabel('Keep at the recommendation')).toBeVisible();
});

// The setting that undoes a typed number sat below every slider and was on by
// default, so a capacity was typed, confirmed with a toast and then moved back a
// few minutes later with nothing on the way to say it would be.
test('a number that will be put back says so beside it, and stops once the host is never adjusted', async ({
  page,
}) => {
  await page.route('**/api/v1/hosts/*/recommendation', (route) =>
    route.fulfill({ json: { ...recommendation, fleet_auto_adjust: true } }),
  );
  await goto(page, '/hosts', 'Hosts');
  const card = page.getByRole('article', { name: 'demo-builder-1', exact: true });
  await card.getByRole('button', { name: 'Adjust', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'Adjust demo-builder-1' });
  const keep = dialog.getByLabel('Keep at the recommendation');
  const slots = dialog.getByRole('spinbutton', { name: 'Maximum runners on this host' });
  expect((await keep.boundingBox())!.y).toBeLessThan((await slots.boundingBox())!.y);

  const putBack = dialog.getByText('what you set is put back within minutes: 3 runners');
  await dialog.getByRole('button', { name: 'Set to recommendations' }).click();
  await expect(putBack).toHaveCount(0);
  await slots.fill('5');
  await expect(putBack).toBeVisible();
  // A paused host is left alone, so nothing would be put back.
  await slots.fill('0');
  await expect(putBack).toHaveCount(0);
  await slots.fill('5');
  await keep.selectOption('off');
  await expect(putBack).toHaveCount(0);
});

// The controller leaves a cordoned host alone, so "within minutes" was untrue of
// the usual way to resize one: cordon, change, uncordon.
test('a cordoned host says its number is put back once it is taking work again', async ({
  page,
}) => {
  await page.route('**/api/v1/hosts/*/recommendation', (route) =>
    route.fulfill({ json: { ...recommendation, fleet_auto_adjust: true } }),
  );
  await goto(page, '/hosts', 'Hosts');
  const card = page.getByRole('article', { name: 'demo-arm-1', exact: true });
  await card.getByRole('button', { name: 'Adjust', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'Adjust demo-arm-1' });
  await dialog.getByRole('spinbutton', { name: 'Maximum runners on this host' }).fill('5');
  await expect(dialog).toContainText(
    'what you set is put back once it is taking work again: 3 runners',
  );
  await expect(dialog).not.toContainText('within minutes');
});

test('the sentence names the number the button sets, sized by the pool the controller named', async ({
  page,
}) => {
  await page.route('**/api/v1/hosts/*/recommendation', (route) =>
    route.fulfill({
      json: {
        ...recommendation,
        capacity: 7,
        limited_by: 'cpu',
        ask_pool: 'small-builds',
        fleet_auto_adjust: false,
      },
    }),
  );
  await goto(page, '/hosts', 'Hosts');
  const card = page.getByRole('article', { name: 'demo-builder-1', exact: true });
  await card.getByRole('button', { name: 'Adjust', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'Adjust demo-builder-1' });
  await expect(dialog).toContainText(
    "the largest ask across the pools that can run here, small-builds's",
  );
  const cores = dialog.getByRole('slider', { name: 'Cores held back' });
  await cores.focus();
  await page.keyboard.press('Home');
  await expect(cores).toHaveAttribute('aria-valuetext', 'None');
  await expect(dialog).toContainText('room for 7 runners');
  await dialog.getByRole('button', { name: 'Set to recommendations' }).click();
  await expect(dialog.getByRole('slider', { name: 'Runner slots' })).toHaveAttribute(
    'aria-valuetext',
    '7 runners',
  );
  await expect(dialog).toContainText('room for 7 runners');
});
