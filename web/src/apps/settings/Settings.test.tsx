import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { fakeServer, renderWithQuery } from '../../test/render';
import { Settings } from './Settings';

/** As src/test/setup.ts does for Testing Library queries. */
const waitOptions = { timeout: 5000 };

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  document.documentElement.removeAttribute('data-theme');
  localStorage.clear();
});

const now = new Date().toISOString();
const sessions = [
  { id: 'a', created_at: now, last_seen_at: now, ip: '192.0.2.10', user_agent: 'Firefox', current: true },
  { id: 'b', created_at: now, last_seen_at: now, ip: '198.51.100.7', user_agent: 'Chrome', current: false },
];

function server() {
  return fakeServer({
    'GET /api/auth/session': () => ({ status: 200, body: { username: 'admin', linux_user: 'alice', role: 'admin', session_timeout_minutes: 15, session_expires_at: '2026-12-13T10:00:00Z' } }),
    'GET /api/auth/sessions': () => ({ status: 200, body: sessions }),
    'DELETE /api/auth/sessions/b': () => ({ status: 204 }),
    'PUT /api/auth/session-timeout': () => ({ status: 204 }),
    'POST /api/auth/logout': () => ({ status: 204 }),
  });
}

describe('Settings', () => {
  it('shows the account', async () => {
    server();
    renderWithQuery(<Settings />);
    expect(await screen.findByText('alice')).toBeDefined();
  });

  it('changes when the account is signed out for inactivity', async () => {
    const requests = server();
    renderWithQuery(<Settings />);

    const select = await screen.findByLabelText<HTMLSelectElement>('Sign out after inactivity');
    expect(select.value).toBe('15');
    fireEvent.change(select, { target: { value: '60' } });

    await waitFor(() => {
      expect(requests).toContainEqual({ route: 'PUT /api/auth/session-timeout', body: { minutes: 60 } });
    });
  });

  it('lists sessions and revokes another browser', async () => {
    const requests = server();
    renderWithQuery(<Settings />);

    const row = (await screen.findByText('Chrome')).closest('tr');
    if (!row) {
      throw new Error('session row not found');
    }
    expect(screen.getByText('This browser')).toBeDefined();
    fireEvent.click(within(row).getByRole('button', { name: 'Revoke' }));

    await vi.waitFor(() => {
      expect(requests.map((r) => r.route)).toContain('DELETE /api/auth/sessions/b');
    }, waitOptions);
  });

  it('signs out', async () => {
    const requests = server();
    renderWithQuery(<Settings />);

    fireEvent.click(screen.getByRole('button', { name: 'Sign out' }));
    await vi.waitFor(() => {
      expect(requests.map((r) => r.route)).toContain('POST /api/auth/logout');
    }, waitOptions);
  });

  it('switches the theme', () => {
    server();
    renderWithQuery(<Settings />);

    fireEvent.click(screen.getByRole('radio', { name: 'Light' }));
    expect(document.documentElement.dataset.theme).toBe('light');
    expect(localStorage.getItem('kageos.theme')).toBe('light');
  });
});
