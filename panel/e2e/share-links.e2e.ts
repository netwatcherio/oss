import { test, expect, type Page } from './fixtures';
import { env } from './env';

const linksApi = `/workspaces/${env.workspaceId}/agents/${env.onlineAgentId}/share-links`;

async function openShareModalAndCreateLink(page: Page) {
  await page.goto(`/workspaces/${env.workspaceId}/agents/${env.onlineAgentId}`);
  await page.getByRole('button', { name: /Share/ }).first().click();
  await expect(page.getByText('Share Agent')).toBeVisible();

  await page.getByRole('button', { name: /Create Share Link/ }).click();
  const linkInput = page.locator('.link-input');
  await expect(linkInput).toHaveValue(/\/shared\/.+/);
  const token = (await linkInput.inputValue()).split('/shared/')[1];

  const item = page.locator('.share-link-item').filter({ hasText: token.substring(0, 12) });
  await expect(item).toBeVisible();
  // Icon-only button: its accessible name is empty (the icon glyph wins over
  // `title`), so target it by title.
  const revoke = item.locator('button[title="Revoke this link"]');
  return { token, item, revoke, linkInput };
}

test.describe('share links', () => {
  let token = '';

  test.afterEach(async ({ api }) => {
    if (!token) return;
    const res = await api.get(linksApi);
    if (!res.ok()) return;
    const { items = [] } = await res.json();
    for (const l of items) if (l.token === token) await api.delete(`${linksApi}/${l.id}`);
    token = '';
  });

  test('create a share link, cancel revoke, then revoke (keyboard)', async ({ page }) => {
    const created = await openShareModalAndCreateLink(page);
    token = created.token;
    const { item, revoke, linkInput } = created;

    await revoke.click();
    const dialog = page.getByTestId('confirm-dialog');
    await expect(dialog).toBeVisible();
    await expect(dialog).toContainText('Revoke share link?');
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
    await expect(item).toBeVisible();

    // Destructive dialogs focus Cancel; Tab moves to the confirm button.
    // Keyboard is used because the dialog renders *behind* the share modal
    // (see the fixme test below), so it can't be clicked.
    await revoke.click();
    await expect(dialog).toBeVisible();
    await page.keyboard.press('Tab');
    await expect(page.getByTestId('confirm-dialog-confirm')).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(dialog).toBeHidden();
    await expect(item).toHaveCount(0);
    await expect(linkInput).toHaveCount(0);
    await expect(page.getByText('Share link revoked successfully')).toBeVisible();
  });

  // Regression: the confirm dialog must stack above the share modal (z-index 9999).
  test('revoke confirm dialog is clickable above the share modal', async ({ page }) => {
    const created = await openShareModalAndCreateLink(page);
    token = created.token;
    await created.revoke.click();
    await page.getByTestId('confirm-dialog-confirm').click({ timeout: 5_000 });
    await expect(created.item).toHaveCount(0);
  });
});
