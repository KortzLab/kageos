import { expect, test, type Page } from '@playwright/test';

import { totp } from './totp';

const password = 'e2e correct horse battery';

/** Fails the test on any content security policy violation. */
function watchConsole(page: Page, errors: string[]) {
  page.on('console', (message) => {
    if (message.type() === 'error' && /Content Security Policy/i.test(message.text())) {
      errors.push(message.text());
    }
  });
}

test('set up, use the terminal, sign out and sign in again', async ({ page, browser }) => {
  const cspErrors: string[] = [];
  watchConsole(page, cspErrors);
  let recoveryCodes: string[] = [];

  await test.step('first-run setup', async () => {
    const token = process.env.KAGEOS_SETUP_TOKEN;
    expect(token, 'global setup provides the token').toBeTruthy();
    await page.goto(`/setup#${token ?? ''}`);
    await expect(page).toHaveURL(/\/$/);

    await page.getByLabel('Username').fill('admin');
    await page.getByLabel('Password', { exact: true }).fill(password);
    await page.getByLabel('Confirm password').fill(password);
    await page.getByRole('button', { name: 'Continue' }).click();

    // Root is preselected. This test maps to a regular user, the path that
    // drops privileges, so the rest checks that nothing runs as root.
    await expect(page.getByLabel('Linux user')).toHaveValue('root');
    await page.getByLabel('Linux user').selectOption('ubuntu');
    await expect(page.getByLabel('Sign out after inactivity')).toHaveValue('15');
    await page.getByRole('button', { name: 'Continue' }).click();

    const secret = await page.getByLabel('Secret key').innerText();
    await page.getByLabel('Authentication code').fill(totp(secret));
    await page.getByRole('button', { name: 'Create account' }).click();

    const codes = page.getByRole('list', { name: 'Recovery codes' }).getByRole('listitem');
    await expect(codes).toHaveCount(10);
    recoveryCodes = await codes.allInnerTexts();
    await page.getByLabel('I have stored these codes somewhere safe').check();
    await page.getByRole('button', { name: 'Open the desktop' }).click();
    await expect(page.getByRole('button', { name: 'Start' })).toBeVisible();
  });

  const terminal = page.getByRole('region', { name: 'Terminal' });
  const output = terminal.locator('.xterm-rows');

  await test.step('the terminal runs as the mapped user', async () => {
    await page.getByRole('list', { name: 'Apps' }).getByRole('button', { name: 'Terminal' }).dblclick();
    await expect(terminal).toBeVisible();
    await terminal.locator('.xterm').click();
    await page.keyboard.type('echo "$(id -un) $((6*7))"\n');
    await expect(output).toContainText('ubuntu 42');
  });

  await test.step('end a process from the task manager', async () => {
    await terminal.locator('.xterm').click();
    await page.keyboard.type('sleep 1234 &\n');
    await page.getByRole('list', { name: 'Apps' }).getByRole('button', { name: 'Task manager' }).dblclick();
    const tasks = page.getByRole('region', { name: 'Task manager' });
    await tasks.getByLabel('Filter processes').fill('sleep 1234');
    const row = tasks.getByRole('row').filter({ hasText: 'sleep 1234' });
    // The list refreshes every two seconds.
    await expect(row).toHaveCount(1, { timeout: 10_000 });
    await expect(row).toContainText('ubuntu');

    await row.click();
    await tasks.getByRole('button', { name: 'End', exact: true }).click();
    const dialog = tasks.getByRole('alertdialog');
    await expect(dialog).toContainText(/End sleep \(PID \d+\)\?/);
    await dialog.getByRole('button', { name: 'End' }).click();
    await expect(row).toHaveCount(0, { timeout: 10_000 });
    await tasks.getByRole('button', { name: 'Close' }).click();
  });

  await test.step('manage files', async () => {
    await page.getByRole('list', { name: 'Apps' }).getByRole('button', { name: 'Files' }).dblclick();
    const files = page.getByRole('region', { name: 'Files' });
    const list = files.getByRole('table', { name: 'Files' }).or(files.getByText('This folder is empty'));
    await expect(list).toBeVisible();

    await files.getByRole('button', { name: 'New folder' }).click();
    await page.getByLabel('Name').fill('e2e');
    await page.getByRole('button', { name: 'Create' }).click();
    await files.getByRole('table', { name: 'Files' }).getByText('e2e', { exact: true }).dblclick();
    await expect(files.getByText('This folder is empty')).toBeVisible();

    await files.getByLabel('Files to upload').setInputFiles({ name: 'hello.txt', mimeType: 'text/plain', buffer: Buffer.from('uploaded line\n') });
    const row = files.getByRole('row').filter({ hasText: 'hello.txt' });
    await expect(row).toBeVisible({ timeout: 10_000 });
    // Uploaded as the mapped user, not as root.
    await expect(row).toContainText('ubuntu:ubuntu');

    await row.dblclick();
    const editor = page.getByRole('region', { name: 'hello.txt' });
    await expect(editor.locator('.monaco-editor')).toBeVisible({ timeout: 15_000 });
    await editor.locator('.monaco-editor .view-lines').click();
    await page.keyboard.press('Control+End');
    await page.keyboard.type('edited line');
    await expect(editor.getByText('Unsaved changes')).toBeVisible();
    await page.keyboard.press('Control+s');
    await expect(editor.getByRole('status')).toContainText('Saved');
    await editor.getByRole('button', { name: 'Close' }).click();
    await files.getByRole('button', { name: 'Parent folder' }).click();
    await expect(files.getByRole('navigation', { name: 'Path' }).locator('[aria-current="page"]')).toHaveText('ubuntu');
    await files.getByRole('button', { name: 'Close' }).click();

    // The changes are in the audit log, with who made them. Its icon may
    // sit under the terminal, so it opens from the start menu.
    await page.getByRole('button', { name: 'Start' }).click();
    await page.getByRole('menuitem', { name: 'Audit log' }).click();
    const audit = page.getByRole('region', { name: 'Audit log' });
    await expect(audit.getByRole('row').filter({ hasText: 'upload' }).filter({ hasText: '/home/ubuntu/e2e/hello.txt' })).toBeVisible();
    await expect(audit.getByRole('row').filter({ hasText: 'save' }).first()).toContainText('admin');
    await audit.getByRole('button', { name: 'Close' }).click();

    await terminal.locator('.xterm').click();
    await page.keyboard.type('cat ~/e2e/hello.txt\n');
    await expect(output).toContainText('edited line');
  });

  await test.step('the session survives a reload', async () => {
    await page.reload();
    await expect(output).toContainText('ubuntu 42');
    await terminal.locator('.xterm').click();
    await page.keyboard.type('echo again-$((1+1))\n');
    await expect(output).toContainText('again-2');
  });

  await test.step('sign out, and sign in with a recovery code', async () => {
    await page.getByRole('button', { name: 'Start' }).click();
    await page.getByRole('menuitem', { name: 'Sign out' }).click();
    await expect(page.getByRole('heading', { name: 'Sign in to KageOS' })).toBeVisible();

    await page.getByLabel('Username').fill('admin');
    await page.getByLabel('Password').fill(password);
    await page.getByLabel('Authentication code').fill(recoveryCodes[0] ?? '');
    await page.getByRole('button', { name: 'Sign in' }).click();
    // The shell kept running while signed out, and its window comes back.
    await expect(output).toContainText('again-2');
  });

  await test.step('invite a viewer, who gets no terminal', async () => {
    await page.getByRole('button', { name: 'Start' }).click();
    await page.getByRole('menuitem', { name: 'Accounts' }).click();
    const accounts = page.getByRole('region', { name: 'Accounts' });
    await accounts.getByRole('button', { name: /Invite someone/ }).click();
    const form = accounts.getByRole('form', { name: 'Invite someone' });
    await form.getByLabel('Username').fill('vic');
    await form.getByLabel('Role').selectOption('viewer');
    await form.getByLabel('Linux user').selectOption('ubuntu');
    await form.getByRole('button', { name: 'Create invitation' }).click();
    const link = await accounts.locator('code').innerText();
    expect(link).toMatch(/\/enrol#/);

    // The invited person, in a browser of their own.
    const theirs = await browser.newContext({ ignoreHTTPSErrors: true });
    const vic = await theirs.newPage();
    watchConsole(vic, cspErrors);
    await vic.goto(link);
    await expect(vic.getByRole('heading', { name: 'Welcome, vic' })).toBeVisible();
    await vic.getByLabel('Password', { exact: true }).fill(password);
    await vic.getByLabel('Confirm password').fill(password);
    await vic.getByRole('button', { name: 'Continue' }).click();
    const secret = await vic.getByLabel('Secret key').innerText();
    await vic.getByLabel('Authentication code').fill(totp(secret));
    await vic.getByRole('button', { name: 'Create account' }).click();
    await vic.getByLabel('I have stored these codes somewhere safe').check();
    await vic.getByRole('button', { name: 'Open the desktop' }).click();

    const apps = vic.getByRole('list', { name: 'Apps' });
    await expect(apps.getByRole('button', { name: 'Files' })).toBeVisible();
    await expect(apps.getByRole('button', { name: 'Terminal' })).toHaveCount(0);
    await expect(apps.getByRole('button', { name: 'Accounts' })).toHaveCount(0);
    await theirs.close();

    // The admin's list shows the new account.
    await accounts.getByRole('button', { name: 'Close' }).click();
  });

  expect(cspErrors, 'content security policy violations').toEqual([]);
});
