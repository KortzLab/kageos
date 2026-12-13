import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { fakeServer, renderWithQuery } from '../../test/render';
import { Accounts } from './Accounts';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const operatorDefaults = {
  files: 'write',
  terminal: 'write',
  processes: 'write',
  packages: 'write',
  services: 'write',
  docker: 'write',
  sites: 'write',
  databases: 'write',
  backups: 'write',
  assistant: 'write',
  audit: 'read',
  accounts: 'none',
};
const data = {
  accounts: [
    { id: 1, username: 'admin', linux_user: 'root', role: 'admin', changes: {}, permissions: { ...operatorDefaults, accounts: 'write' }, disabled: false, created_at: '2026-12-12T09:00:00Z', last_seen: '2026-12-13T09:00:00Z' },
    { id: 2, username: 'olga', linux_user: 'olga', role: 'operator', changes: {}, permissions: operatorDefaults, disabled: false, created_at: '2026-12-12T09:00:00Z', last_seen: null },
  ],
  invitations: [{ id: 7, username: 'vic', linux_user: 'vic', role: 'viewer', expires_at: '2099-01-01T00:00:00Z' }],
  roles: {
    admin: { ...operatorDefaults, accounts: 'write' },
    operator: operatorDefaults,
    viewer: { files: 'read', processes: 'read', packages: 'read', services: 'read', docker: 'read', sites: 'read', backups: 'read' },
  },
  modules: Object.keys(operatorDefaults),
  linux_users: ['root', 'olga', 'vic'],
};

describe('Accounts', () => {
  it('invites someone and shows the link once', async () => {
    const requests = fakeServer({
      'GET /api/accounts': () => ({ status: 200, body: data }),
      'POST /api/accounts/invitations': () => ({ status: 201, body: { token: 'tok3n', expires_at: '2099-01-01T00:00:00Z' } }),
    });
    renderWithQuery(<Accounts />);

    fireEvent.click(await screen.findByRole('button', { name: /Invite someone/ }));
    const form = screen.getByRole('form', { name: 'Invite someone' });
    fireEvent.change(within(form).getByLabelText('Username'), { target: { value: 'carol' } });
    fireEvent.change(within(form).getByLabelText('Role'), { target: { value: 'viewer' } });
    fireEvent.click(within(form).getByText('Adjust permissions'));
    fireEvent.click(within(form).getByLabelText('Files: none'));
    fireEvent.click(within(form).getByRole('button', { name: 'Create invitation' }));

    expect(await screen.findByText(`${window.location.origin}/enrol#tok3n`)).toBeDefined();
    expect(requests).toContainEqual({
      route: 'POST /api/accounts/invitations',
      body: { username: 'carol', linux_user: 'olga', role: 'viewer', permissions: { files: 'none' } },
    });
  });

  it('changes an account and sends only what differs from its role', async () => {
    const requests = fakeServer({
      'GET /api/accounts': () => ({ status: 200, body: data }),
      'PATCH /api/accounts/2': () => ({ status: 204 }),
    });
    renderWithQuery(<Accounts />);

    fireEvent.click(await screen.findByText('olga'));
    const panel = screen.getByRole('region', { name: 'olga' });
    const save = within(panel).getByRole<HTMLButtonElement>('button', { name: 'Save changes' });
    expect(save.disabled).toBe(true);
    fireEvent.click(within(panel).getByLabelText('Terminal: none'));
    expect(within(panel).getByText('(changed)')).toBeDefined();
    fireEvent.click(save);

    await waitFor(() => {
      expect(requests).toContainEqual({
        route: 'PATCH /api/accounts/2',
        body: { role: 'operator', linux_user: 'olga', permissions: { terminal: 'none' } },
      });
    });
    // Terminals have no read-only level.
    expect(within(panel).getByLabelText<HTMLInputElement>('Terminal: read').disabled).toBe(true);
  });

  it('shows accounts without controls to an account that may only read them', async () => {
    fakeServer({ 'GET /api/accounts': () => ({ status: 200, body: data }) });
    renderWithQuery(<Accounts />, { accounts: 'read' });

    fireEvent.click(await screen.findByText('olga'));
    expect(screen.queryByRole('button', { name: /Invite someone/ })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Save changes' })).toBeNull();
    expect(screen.getByLabelText<HTMLSelectElement>('Role').disabled).toBe(true);
  });
});
