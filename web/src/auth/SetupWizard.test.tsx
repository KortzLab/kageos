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
  hostname: 'vps-1',
  session_timeout_minutes: 15,
  session_max_hours: 24,
};
const codes = ['aaaa-bbbb-cccc-dddd', 'eeee-ffff-gggg-hhhh'];

/** Fills step 1 and moves on. */
function fillAccount(password = 'correct horse battery', confirm = password) {
  fireEvent.change(screen.getByLabelText('Username'), { target: { value: 'admin' } });
  fireEvent.change(screen.getByLabelText('Password'), { target: { value: password } });
  fireEvent.change(screen.getByLabelText('Confirm password'), { target: { value: confirm } });
  fireEvent.click(screen.getByRole('button', { name: 'Continue' }));
}

/** Accepts step 2 as it is. */
function acceptAccess() {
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

  it('creates the account in four steps and shows the recovery codes', async () => {
    const requests = fakeServer({
      'POST /api/setup/start': () => ({ status: 200, body: enrolment }),
      'POST /api/setup/complete': () => ({ status: 200, body: { recovery_codes: codes } }),
    });
    const onDone = vi.fn();
    renderWithQuery(<SetupWizard token="t0ken" onDone={onDone} />);

    // Step 1 says which server is being set up.
    expect(await screen.findByText(/Step 1 of 4/)).toBeDefined();
    expect(screen.getByText('vps-1')).toBeDefined();
    fillAccount();

    // Step 2: root and the configured idle timeout are preselected.
    expect(screen.getByText(/Step 2 of 4/)).toBeDefined();
    const linuxUser = screen.getByLabelText<HTMLSelectElement>('Linux user');
    expect(linuxUser.value).toBe('root');
    fireEvent.change(linuxUser, { target: { value: 'alice' } });
    const timeout = screen.getByLabelText<HTMLSelectElement>('Sign out after inactivity');
    expect(timeout.value).toBe('15');
    expect(screen.getByRole('option', { name: '24 hours' })).toBeDefined();
    fireEvent.change(timeout, { target: { value: '30' } });
    acceptAccess();

    // Step 3 sums up what is being created.
    expect(screen.getByRole('img', { name: 'QR code for your authenticator app' })).toBeDefined();
    expect(screen.getByLabelText('Secret key').textContent).toBe('JBSW Y3DP EHPK 3PXP JBSW Y3DP EHPK 3PXP');
    expect(screen.getByText('30 minutes without activity')).toBeDefined();
    submitCode();

    expect(await screen.findByText('aaaa-bbbb-cccc-dddd')).toBeDefined();
    expect(requests).toContainEqual({
      route: 'POST /api/setup/complete',
      body: {
        token: 't0ken',
        username: 'admin',
        password: 'correct horse battery',
        linux_user: 'alice',
        code: '123456',
        session_timeout_minutes: 30,
      },
    });

    const next = screen.getByRole<HTMLButtonElement>('button', { name: 'Open the desktop' });
    expect(next.disabled).toBe(true);
    fireEvent.click(screen.getByLabelText('I have stored these codes somewhere safe'));
    fireEvent.click(next);
    expect(onDone).toHaveBeenCalledOnce();
  });

  it('checks the account form before moving on', async () => {
    fakeServer({ 'POST /api/setup/start': () => ({ status: 200, body: enrolment }) });
    renderWithQuery(<SetupWizard token="t0ken" onDone={vi.fn()} />);
    await screen.findByLabelText('Username');

    fillAccount('short', 'other');

    expect(screen.getByText('Use at least 12 characters.')).toBeDefined();
    expect(screen.getByText('The passwords do not match.')).toBeDefined();
    expect(screen.queryByLabelText('Linux user')).toBeNull();
  });

  it('says what root means while root is chosen', async () => {
    fakeServer({ 'POST /api/setup/start': () => ({ status: 200, body: enrolment }) });
    renderWithQuery(<SetupWizard token="t0ken" onDone={vi.fn()} />);
    await screen.findByLabelText('Username');
    fillAccount();

    const select = screen.getByLabelText('Linux user');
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
    await screen.findByLabelText('Username');
    fillAccount();
    acceptAccess();

    submitCode('000000');

    expect(await screen.findByText('The code is not correct.')).toBeDefined();
    expect(screen.getByLabelText('Authentication code')).toBeDefined();
  });

  it('returns to the step with the field the server rejects', async () => {
    fakeServer({
      'POST /api/setup/start': () => ({ status: 200, body: enrolment }),
      'POST /api/setup/complete': () => ({
        status: 422,
        body: { error: { code: 'invalid_input', message: 'Choose one of the listed Linux users.', field: 'linux_user' } },
      }),
    });
    renderWithQuery(<SetupWizard token="t0ken" onDone={vi.fn()} />);
    await screen.findByLabelText('Username');
    fillAccount();
    acceptAccess();

    submitCode();

    expect(await screen.findByText('Choose one of the listed Linux users.')).toBeDefined();
    expect(screen.getByText(/Step 2 of 4/)).toBeDefined();

    // Going back keeps what was typed.
    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    expect(screen.getByLabelText<HTMLInputElement>('Username').value).toBe('admin');
  });
});
