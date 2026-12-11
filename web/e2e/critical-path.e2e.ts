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

test('set up, use the terminal, sign out and sign in again', async ({ page }) => {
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
    // A regular user is preselected rather than root.
    await expect(page.getByLabel('Linux user')).toHaveValue('ubuntu');
    await page.getByRole('button', { name: 'Continue' }).click();

    const secret = await page.getByLabel('Secret key').innerText();
    await page.getByLabel('Authentication code').fill(totp(secret));
    await page.getByRole('button', { name: 'Create account' }).click();

    const codes = page.getByRole('list', { name: 'Recovery codes' }).getByRole('listitem');
    await expect(codes).toHaveCount(10);
    recoveryCodes = await codes.allInnerTexts();
    await page.getByLabel('I have stored these codes somewhere safe').check();
    await page.getByRole('button', { name: 'Continue' }).click();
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

  expect(cspErrors, 'content security policy violations').toEqual([]);
});
