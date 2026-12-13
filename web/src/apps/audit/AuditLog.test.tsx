import { cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { fakeServer, renderWithQuery } from '../../test/render';
import { pageSize } from './api';
import { AuditLog } from './AuditLog';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function entry(id: number, overrides: Record<string, unknown> = {}) {
  return {
    id,
    time: '2026-12-13T09:00:00Z',
    actor: 'admin',
    ip: '192.0.2.10',
    module: 'files',
    action: 'save',
    target: `/etc/file-${String(id)}`,
    result: 'ok',
    detail: '',
    via: '',
    ...overrides,
  };
}

describe('AuditLog', () => {
  it('shows entries with their result and reason', async () => {
    fakeServer({
      'GET /api/audit?limit=100': () => ({
        status: 200,
        body: [
          entry(3, { module: 'auth', action: 'sign-in', actor: 'root', ip: '198.51.100.9', target: '', result: 'denied', detail: 'invalid username, password or code' }),
          entry(2, { action: 'chmod', result: 'failed', detail: 'Permission denied' }),
          entry(1, { module: 'auth', action: 'reset password', actor: 'root', ip: '', via: 'cli', target: 'account admin' }),
        ],
      }),
    });
    renderWithQuery(<AuditLog />);

    expect(await screen.findByText('/etc/file-2')).toBeDefined();
    expect(screen.getByText('Denied')).toBeDefined();
    expect(screen.getByText('Failed')).toBeDefined();
    expect(screen.getByText('Permission denied')).toBeDefined();
    expect(screen.getByText('(kage)')).toBeDefined();
    expect(screen.queryByText('Load older entries')).toBeNull();
  });

  it('filters by module and pages back', async () => {
    const full = Array.from({ length: pageSize }, (_, i) => entry(500 - i));
    const requests = fakeServer({
      'GET /api/audit?limit=100': () => ({ status: 200, body: [] }),
      'GET /api/audit?limit=100&module=files': () => ({ status: 200, body: full }),
      'GET /api/audit?limit=100&module=files&before=401': () => ({ status: 200, body: [entry(7)] }),
    });
    renderWithQuery(<AuditLog />);
    expect(await screen.findByText('No entries yet.')).toBeDefined();

    fireEvent.change(screen.getByLabelText('Module'), { target: { value: 'files' } });
    fireEvent.click(await screen.findByRole('button', { name: 'Load older entries' }));

    expect(await screen.findByText('/etc/file-7')).toBeDefined();
    await waitFor(() => {
      expect(screen.queryByRole('button', { name: 'Load older entries' })).toBeNull();
    });
    expect(requests.map((r) => r.route)).toContain('GET /api/audit?limit=100&module=files&before=401');
  });
});
