// Site administration. Needs E2E_EMAIL to be a SITE_ADMIN; skipped otherwise.
// Creates its own throwaway user and workspace and removes both.
import { test, expect, uniqueName } from './fixtures';
import { env } from './env';

test.beforeEach(async ({ api }) => {
  const me = await (await api.get('/auth/me')).json();
  test.skip(me.role !== 'SITE_ADMIN', 'E2E_EMAIL is not a site admin');
});

test('section links reach every admin page', async ({ page }) => {
  await page.goto('/admin');
  const nav = page.getByRole('navigation', { name: 'Site administration' });
  for (const [link, heading] of [
    ['Users', 'Users'], ['Workspaces', 'Workspaces'], ['Agents', 'Agents'], ['Global agents', 'Global agents'],
    ['Voice thresholds', 'Voice thresholds'], ['Connections', 'Connections'], ['Overview', 'Site administration'],
  ] as const) {
    await nav.getByRole('link', { name: link, exact: true }).click();
    await expect(page.getByRole('heading', { level: 1, name: heading, exact: true })).toBeVisible();
    await expect(nav.getByRole('link', { name: link, exact: true })).toHaveAttribute('aria-current', 'page');
  }
});

test('connections page survives a null connection list', async ({ page }) => {
  await page.route('**/admin/debug/connections', r => r.fulfill({ json: { connected_count: 0, workspace_count: 0, connections: null, by_workspace: [] } }));
  await page.goto('/admin/system');
  await expect(page.getByText('No agents connected')).toBeVisible();
});

test('own account cannot be demoted or deleted', async ({ page }) => {
  await page.goto(`/admin/users?q=${encodeURIComponent(env.email)}`);
  const row = page.getByTestId('user-row').filter({ hasText: env.email });
  await expect(row.getByText('You', { exact: true })).toBeVisible();
  await expect(row.getByRole('button', { name: /Remove site admin/ })).toBeDisabled();
  await expect(row.getByRole('button', { name: /^Delete/ })).toBeDisabled();
});

test('user: edit, change role, own a workspace, delete', async ({ page, api }) => {
  const email = `${uniqueName('admin').toLowerCase().replace(/[^a-z0-9]+/g, '-')}@example.test`;
  const wsName = uniqueName('Admin ws');
  const reg = await (await api.post('/auth/register', { data: { email, password: crypto.randomUUID(), name: 'Before' } })).json();
  const userId = reg.data.id;
  let wsId = 0;
  try {
    await page.goto('/admin/users');
    await page.getByRole('searchbox', { name: 'Search users' }).fill(email);
    const row = page.getByTestId('user-row');
    await expect(row).toHaveCount(1);
    await expect(page).toHaveURL(/q=/);

    await row.getByRole('button', { name: /^Edit/ }).click();
    const dialog = page.getByRole('dialog');
    await dialog.getByLabel('Name').fill('After');
    await dialog.getByLabel('Email verified').check();
    await dialog.getByRole('button', { name: 'Save' }).click();
    await expect(row).toContainText('After');
    await expect(row).toContainText('Verified');

    // Un-verifying used to be silently ignored.
    await row.getByRole('button', { name: /^Edit/ }).click();
    await dialog.getByLabel('Email verified').uncheck();
    await dialog.getByRole('button', { name: 'Save' }).click();
    await expect(row).toContainText('Unverified');

    // A duplicate email is explained inside the dialog.
    await row.getByRole('button', { name: /^Edit/ }).click();
    await dialog.getByLabel('Email', { exact: false }).first().fill(env.email);
    await dialog.getByRole('button', { name: 'Save' }).click();
    await expect(dialog.getByRole('alert')).toContainText('already in use');
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();

    await row.getByRole('button', { name: /^Make site admin/ }).click();
    await page.getByTestId('confirm-dialog-confirm').click();
    await expect(row).toContainText('Site admin');
    await row.getByRole('button', { name: /^Remove site admin/ }).click();
    await page.getByTestId('confirm-dialog-confirm').click();
    await expect(row).not.toContainText('Site admin');

    // Workspace: add them, hand it over, then deletion of the owner is refused.
    wsId = (await (await api.post('/workspaces', { data: { name: wsName } })).json()).id;
    await page.goto(`/admin/workspaces/${wsId}`);
    await page.getByRole('button', { name: 'Add member' }).click();
    await dialog.getByLabel('Email').fill(email);
    await dialog.getByRole('button', { name: 'Add member' }).click();
    const member = page.getByTestId('member-row').filter({ hasText: email });
    await expect(member).toContainText('Active');
    await member.getByRole('combobox').selectOption('VIEWER');
    await expect(page.getByText(/Changed the role/)).toBeVisible();
    await page.getByRole('button', { name: 'Transfer ownership' }).click();
    await dialog.getByLabel('New owner').selectOption(String(userId));
    await dialog.getByRole('button', { name: 'Transfer', exact: true }).click();
    await expect(member).toContainText('Owner');
    await expect(member.getByRole('button', { name: /^Remove/ })).toBeDisabled();

    await page.goto(`/admin/users?q=${email}`);
    await row.getByRole('button', { name: /^Delete/ }).click();
    await expect(page.getByTestId('confirm-dialog')).toContainText('still owns a workspace');
    await page.getByTestId('confirm-dialog-confirm').click();

    // Lands on their workspaces; deleting needs the name typed.
    await expect(page.getByTestId('workspace-row')).toHaveCount(1);
    await page.getByRole('button', { name: `Delete ${wsName}` }).click();
    const del = dialog.getByRole('button', { name: 'Delete workspace' });
    await expect(del).toBeDisabled();
    await dialog.getByRole('textbox').fill(wsName);
    await del.click();
    await expect(page.getByText('No workspaces match')).toBeVisible();
    wsId = 0;

    await page.goto(`/admin/users?q=${email}`);
    await row.getByRole('button', { name: /^Delete/ }).click();
    await page.getByTestId('confirm-dialog-confirm').click();
    await expect(page.getByText('No users match')).toBeVisible();
  } finally {
    if (wsId) await api.delete(`/admin/workspaces/${wsId}`);
    await api.delete(`/admin/users/${userId}`);
  }
});
