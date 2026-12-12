import { cleanup, fireEvent, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { fakeServer, renderWithQuery } from '../test/render';
import { SetupWizard } from './SetupWizard';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const enrolment = {
  totp_secret: 'JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP',
  totp_url: 'otpauth://totp/KageOS:vps-1?secret=JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP&issuer=KageOS',
  linux_users: [
    { name: 'root', uid: 0, home: '/root' },
    { name: 'alice', uid: 1000, home: '/home/alice' },
  ],
};
const codes = ['aaaa-bbbb-cccc-dddd', 'eeee-ffff-gggg-hhhh'];

function fillAccount(password = 'correct horse battery', confirm = password) {
  fireEvent.change(screen.getByLabelText('Username'), { target: { value: 'admin' } });
  fireEvent.change(screen.getByLabelText('Password'), { target: { value: password } });
  fireEvent.change(screen.getByLabelText('Confirm password'), { target: { value: confirm } });
  fireEvent.click(screen.getByRole('button', { name: 'Continue' }));
}

function submitCode(code = '123456') {
  fireEvent.change(screen.getByLabelText('Authentication code'), { target: { value: code } });
  fireEvent.click(screen.getByRole('button', { name: 'Create account' }));
}

describe('SetupWizard', () => {
  it('asks for the setup link when there is no token', () => {
    fakeServer({});
    renderWithQuery(<SetupWizard token="" onDone={vi.fn()} />);
    expect(screen.getByText(/Open the setup link/)).toBeDefined();
  });

  it('shows why the token was refused', async () => {
    fakeServer({
      'POST /api/setup/start': () => ({
        status: 403,
        body: { error: { code: 'invalid_setup_token', message: 'This setup link is invalid or has expired.' } },
      }),
    });
    renderWithQuery(<SetupWizard token="old" onDone={vi.fn()} />);
    expect((await screen.findByRole('alert')).textContent).toBe('This setup link is invalid or has expired.');
  });

  it('creates the account and shows the recovery codes', async () => {
    const requests = fakeServer({
      'POST /api/setup/start': () => ({ status: 200, body: enrolment }),
      'POST /api/setup/complete': () => ({ status: 200, body: { recovery_codes: codes } }),
    });
    const onDone = vi.fn();
    renderWithQuery(<SetupWizard token="t0ken" onDone={onDone} />);

    // Root is preselected; this test maps to a regular user instead.
    const select = await screen.findByLabelText<HTMLSelectElement>('Linux user');
    expect(select.value).toBe('root');
    fireEvent.change(select, { target: { value: 'alice' } });

    fillAccount();
    expect(screen.getByRole('img', { name: 'QR code for your authenticator app' })).toBeDefined();
    expect(screen.getByLabelText('Secret key').textContent).toBe('JBSW Y3DP EHPK 3PXP JBSW Y3DP EHPK 3PXP');

    submitCode();
    expect(await screen.findByText('aaaa-bbbb-cccc-dddd')).toBeDefined();
    expect(requests).toContainEqual({
      route: 'POST /api/setup/complete',
      body: { token: 't0ken', username: 'admin', password: 'correct horse battery', linux_user: 'alice', code: '123456' },
    });

    const next = screen.getByRole<HTMLButtonElement>('button', { name: 'Continue' });
    expect(next.disabled).toBe(true);
    fireEvent.click(screen.getByLabelText('I have stored these codes somewhere safe'));
    fireEvent.click(next);
    expect(onDone).toHaveBeenCalledOnce();
  });

  it('checks the account form before moving on', async () => {
    fakeServer({ 'POST /api/setup/start': () => ({ status: 200, body: enrolment }) });
    renderWithQuery(<SetupWizard token="t0ken" onDone={vi.fn()} />);
    await screen.findByLabelText('Linux user');

    fillAccount('short', 'other');

    expect(screen.getByText('Use at least 12 characters.')).toBeDefined();
    expect(screen.getByText('The passwords do not match.')).toBeDefined();
    expect(screen.queryByLabelText('Authentication code')).toBeNull();
  });

  it('says what root means while root is chosen', async () => {
    fakeServer({ 'POST /api/setup/start': () => ({ status: 200, body: enrolment }) });
    renderWithQuery(<SetupWizard token="t0ken" onDone={vi.fn()} />);

    const select = await screen.findByLabelText('Linux user');
    expect(screen.getByText(/full control/)).toBeDefined();

    fireEvent.change(select, { target: { value: 'alice' } });
    expect(screen.queryByText(/full control/)).toBeNull();
  });

  it('keeps a wrong code on the authenticator step', async () => {
    fakeServer({
      'POST /api/setup/start': () => ({ status: 200, body: enrolment }),
      'POST /api/setup/complete': () => ({
        status: 422,
        body: { error: { code: 'invalid_input', message: 'The code is not correct.', field: 'code' } },
      }),
    });
    renderWithQuery(<SetupWizard token="t0ken" onDone={vi.fn()} />);
    await screen.findByLabelText('Linux user');
    fillAccount();

    submitCode('000000');

    expect(await screen.findByText('The code is not correct.')).toBeDefined();
    expect(screen.getByLabelText('Authentication code')).toBeDefined();
  });

  it('returns to the account step when the server rejects an account field', async () => {
    fakeServer({
      'POST /api/setup/start': () => ({ status: 200, body: enrolment }),
      'POST /api/setup/complete': () => ({
        status: 422,
        body: { error: { code: 'invalid_input', message: 'Choose one of the listed Linux users.', field: 'linux_user' } },
      }),
    });
    renderWithQuery(<SetupWizard token="t0ken" onDone={vi.fn()} />);
    await screen.findByLabelText('Linux user');
    fillAccount();

    submitCode();

    expect(await screen.findByText('Choose one of the listed Linux users.')).toBeDefined();
    // What was typed is kept.
    expect(screen.getByLabelText<HTMLInputElement>('Username').value).toBe('admin');
  });
});
