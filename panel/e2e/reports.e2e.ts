import { test, expect, uniqueName } from './fixtures';
import { env } from './env';

const reportsPath = `/workspaces/${env.workspaceId}/reports`;

test.describe('reports', () => {
  let name = '';

  test.afterEach(async ({ api }) => {
    // Clean up anything this test left behind if the UI path failed part-way.
    const res = await api.get(`/workspaces/${env.workspaceId}/reports`);
    if (!res.ok()) return;
    const { reports = [] } = await res.json();
    for (const r of reports) {
      if (r.name === name || String(r.name).startsWith('e2e report ')) {
        await api.delete(`/workspaces/${env.workspaceId}/reports/${r.id}`);
      }
    }
  });

  test('create via the form, cancel delete, then delete with confirmation', async ({ page }) => {
    name = uniqueName('report');
    await page.goto(reportsPath);
    await page.getByRole('button', { name: /New Report/ }).click();
    await expect(page).toHaveURL(new RegExp(`${reportsPath}/new$`));

    await page.getByPlaceholder('Weekly Network Summary').fill(name);
    await page.getByRole('button', { name: /Create Report/ }).click();
    await expect(page).toHaveURL(new RegExp(`${reportsPath}$`));

    const row = page.getByRole('row').filter({ hasText: name });
    await expect(row).toBeVisible();

    // Cancel with Escape: dialog closes and the report remains.
    await page.getByRole('button', { name: `Delete ${name}` }).click();
    const dialog = page.getByTestId('confirm-dialog');
    await expect(dialog).toBeVisible();
    await expect(dialog).toContainText(name);
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
    await expect(row).toBeVisible();

    // Confirm.
    await page.getByRole('button', { name: `Delete ${name}` }).click();
    await page.getByTestId('confirm-dialog-confirm').click();
    await expect(page.getByTestId('toast-success')).toContainText(name);
    await expect(row).toHaveCount(0);

    await page.reload();
    await expect(page.getByText(name)).toHaveCount(0);
  });
});

test('voice report looks the same in both themes', async ({ page }) => {
  await page.goto(`/workspaces/${env.workspaceId}/agents/${env.onlineAgentId}/voice-report`);
  await expect(page.locator('.vr-page').first()).toBeVisible();
  const colours = (theme: string) => page.evaluate((t) => {
    document.documentElement.setAttribute('data-theme', t);
    document.documentElement.setAttribute('data-bs-theme', t);
    return [...document.querySelectorAll('.vr-page, .vr-page *')].map((el) => {
      const s = getComputedStyle(el);
      return `${el.tagName}.${el.getAttribute('class') ?? ''} ${s.color} ${s.backgroundColor}`;
    });
  }, theme);
  // It is a printable sheet, so the dark theme must not recolour it.
  expect(await colours('dark')).toEqual(await colours('light'));
});
