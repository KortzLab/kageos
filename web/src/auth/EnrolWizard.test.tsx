import { cleanup, fireEvent, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { fakeServer, renderWithQuery } from '../test/render';
import { EnrolWizard } from './EnrolWizard';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe('EnrolWizard', () => {
  it('creates the invited account in three steps', async () => {
    const requests = fakeServer({
      'POST /api/enrol/start': () => ({
        status: 200,
        body: {
          username: 'vic',
          linux_user: 'vic',
          role: 'viewer',
          totp_secret: 'JBSWY3DPEHPK3PXP',
          totp_url: 'otpauth://totp/KageOS:vic@vps-1?secret=JBSWY3DPEHPK3PXP',
          hostname: 'vps-1',
          session_timeout_minutes: 15,
          session_max_hours: 24,
        },
      }),
      'POST /api/enrol/complete': () => ({ status: 200, body: { recovery_codes: ['aaaa-bbbb-cccc-dddd'] } }),
    });
    const onDone = vi.fn();
    renderWithQuery(<EnrolWizard token="inv1te" onDone={onDone} />);

    expect(await screen.findByText('Welcome, vic')).toBeDefined();
    expect(screen.getByText(/as a viewer/)).toBeDefined();
    fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'another long password' } });
    fireEvent.change(screen.getByLabelText('Confirm password'), { target: { value: 'another long password' } });
    fireEvent.change(screen.getByLabelText('Sign out after inactivity'), { target: { value: '30' } });
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));

    expect(screen.getByText(/Step 2 of 3/)).toBeDefined();
    fireEvent.change(screen.getByLabelText('Authentication code'), { target: { value: '123456' } });
    fireEvent.click(screen.getByRole('button', { name: 'Create account' }));

    expect(await screen.findByText('aaaa-bbbb-cccc-dddd')).toBeDefined();
    expect(screen.getByText(/Step 3 of 3/)).toBeDefined();
    expect(requests).toContainEqual({
      route: 'POST /api/enrol/complete',
      body: { token: 'inv1te', password: 'another long password', code: '123456', session_timeout_minutes: 30 },
    });
    fireEvent.click(screen.getByLabelText('I have stored these codes somewhere safe'));
    fireEvent.click(screen.getByRole('button', { name: 'Open the desktop' }));
    expect(onDone).toHaveBeenCalledOnce();
  });

  it('explains a link that no longer works', async () => {
    fakeServer({
      'POST /api/enrol/start': () => ({
        status: 403,
        body: { error: { code: 'invalid_invitation', message: 'This invitation link is not valid.' } },
      }),
    });
    renderWithQuery(<EnrolWizard token="old" onDone={vi.fn()} />);
    expect(await screen.findByText('This invitation link is not valid.')).toBeDefined();
  });
});
