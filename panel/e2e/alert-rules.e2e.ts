import { test, expect, uniqueName } from './fixtures';
import { env } from './env';

// AlertRulesConfig is mounted on the workspace edit page.
const editPath = `/workspaces/${env.workspaceId}/edit`;
const rulesApi = `/workspaces/${env.workspaceId}/alert-rules`;

test.describe('alert rules', () => {
  let name = '';

  test.afterEach(async ({ api }) => {
    const res = await api.get(rulesApi);
    if (!res.ok()) return;
    const { data = [] } = await res.json();
    for (const r of data) {
      if (r.name === name || String(r.name).startsWith('e2e alert ')) await api.delete(`${rulesApi}/${r.id}`);
    }
  });

  test('create a rule through the form and delete it via the confirm dialog', async ({ page }) => {
    name = uniqueName('alert');
    await page.goto(editPath);
    await page.getByRole('button', { name: /Add Rule|Create your first rule/ }).first().click();
    await page.getByPlaceholder('e.g., High Packet Loss Alert').fill(name);
    await page.getByRole('button', { name: 'Create Rule' }).click();

    const card = page.locator('.rule-card').filter({ hasText: name });
    await expect(card).toBeVisible();

    await card.locator('button[title="Delete"]').click();
    const dialog = page.getByTestId('confirm-dialog');
    await expect(dialog).toContainText(name);
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
    await expect(card).toBeVisible();

    await card.locator('button[title="Delete"]').click();
    await page.getByTestId('confirm-dialog-confirm').click();
    await expect(card).toHaveCount(0);
  });
});
