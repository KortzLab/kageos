import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { fakeServer, renderWithQuery } from '../../test/render';
import { Backups } from './Backups';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const props = { state: undefined, onStateChange: vi.fn(), setUnsaved: vi.fn() };
const nightly = {
  name: 'nightly',
  paths: ['/etc', '/var/www'],
  databases: true,
  target: {
    kind: 'sftp',
    path: '/srv/b',
    endpoint: '',
    bucket: '',
    access_key: '',
    host: 'backup.example.com',
    port: 22,
    user: 'kage',
  },
  schedule: 'daily',
  at: '03:30',
  weekday: 0,
  keep_daily: 7,
  keep_weekly: 4,
  keep_monthly: 0,
  last_run_at: '2026-12-13T03:30:00Z',
  last_snapshot: '0123456789abcdef',
  last_error: '',
  has_secret: false,
  created_at: '2026-12-01T00:00:00Z',
  next_run: '2026-12-14T03:30:00Z',
};
const snapshots = [{ id: '0123456789abcdef', time: '2026-12-13T03:30:00Z', paths: ['/etc', '/var/www'], size: 5 << 20 }];

describe('Backups', () => {
  it('shows a plan and restores one path of a snapshot', async () => {
    const requests = fakeServer({
      'GET /api/backups': () => ({ status: 200, body: { restic: 'restic 0.18.1', plans: [nightly] } }),
      'GET /api/backups/nightly/snapshots': () => ({ status: 200, body: snapshots }),
      'POST /api/backups/nightly/restore': () => ({ status: 202, body: { job: 'j1' } }),
    });
    const openWindow = vi.fn();
    renderWithQuery(<Backups {...props} openWindow={openWindow} />);

    fireEvent.click(await screen.findByText('nightly'));
    const detail = screen.getByRole('region', { name: 'Plan nightly' });
    expect(within(detail).getByText('SFTP: kage@backup.example.com:/srv/b')).toBeDefined();
    expect(within(detail).getByText(/Every day at 03:30/)).toBeDefined();
    expect(within(detail).getByText('7 daily, 4 weekly, and always the newest')).toBeDefined();
    expect(within(detail).getByText(/all MariaDB and PostgreSQL databases/)).toBeDefined();
    expect(await within(detail).findByText('01234567')).toBeDefined();
    expect(within(detail).getByText('5.0 MB')).toBeDefined();

    fireEvent.click(within(detail).getByRole('button', { name: 'Restore' }));
    const dialog = screen.getByRole('form', { name: 'Restore a snapshot' });
    fireEvent.change(within(dialog).getByLabelText('Only this path'), { target: { value: ' /var/www/index.html ' } });
    fireEvent.click(within(dialog).getByRole('button', { name: 'Restore' }));
    await waitFor(() => {
      expect(openWindow).toHaveBeenCalledWith('jobs');
    });
    expect(requests.find((r) => r.route === 'POST /api/backups/nightly/restore')?.body).toEqual({
      snapshot: '0123456789abcdef',
      path: '/var/www/index.html',
    });
  });

  it('adds a plan and shows its password once', async () => {
    const requests = fakeServer({
      'GET /api/backups': () => ({ status: 200, body: { restic: '', plans: [] } }),
      'POST /api/backups': () => ({ status: 200, body: { password: 'f'.repeat(64) } }),
      'GET /api/backups/offsite/snapshots': () => ({ status: 200, body: [] }),
    });
    renderWithQuery(<Backups {...props} openWindow={vi.fn()} />);

    // Without restic, the app offers to install it.
    expect(await screen.findByRole('button', { name: 'Install restic' })).toBeDefined();
    fireEvent.click(screen.getByRole('button', { name: /Add a plan/ }));
    const form = screen.getByRole('form', { name: 'Add a plan' });
    fireEvent.change(within(form).getByLabelText('Name'), { target: { value: 'offsite' } });
    fireEvent.change(within(form).getByLabelText('Back up to'), { target: { value: 's3' } });
    fireEvent.change(within(form).getByLabelText('Endpoint'), { target: { value: 's3.example.com' } });
    fireEvent.change(within(form).getByLabelText('Bucket'), { target: { value: 'backups' } });
    fireEvent.change(within(form).getByLabelText('Access key'), { target: { value: 'AKIA' } });
    fireEvent.change(within(form).getByLabelText('Secret key'), { target: { value: 'secret' } });
    fireEvent.change(within(form).getByLabelText('Runs'), { target: { value: 'weekly' } });
    fireEvent.change(within(form).getByLabelText('On'), { target: { value: '3' } });
    fireEvent.click(within(form).getByRole('button', { name: 'Add plan' }));

    const shown = await screen.findByRole('region', { name: 'Repository password' });
    expect(within(shown).getByText('f'.repeat(64))).toBeDefined();
    expect(requests.find((r) => r.route === 'POST /api/backups')?.body).toMatchObject({
      name: 'offsite',
      paths: ['/etc', '/var/www'],
      databases: true,
      target: { kind: 's3', endpoint: 's3.example.com', bucket: 'backups', access_key: 'AKIA', secret_key: 'secret' },
      schedule: 'weekly',
      weekday: 3,
      keep_daily: 7,
    });
  });

  it('shows the SSH key for SFTP targets', async () => {
    fakeServer({
      'GET /api/backups': () => ({ status: 200, body: { restic: 'restic 0.18.1', plans: [] } }),
      'GET /api/backups/ssh-key': () => ({ status: 200, body: { public_key: 'ssh-ed25519 AAAA kageos-backup@web' } }),
    });
    renderWithQuery(<Backups {...props} openWindow={vi.fn()} />);
    fireEvent.click(await screen.findByRole('button', { name: /Add a plan/ }));
    fireEvent.change(screen.getByLabelText('Back up to'), { target: { value: 'sftp' } });
    expect(await screen.findByText('ssh-ed25519 AAAA kageos-backup@web')).toBeDefined();
  });

  it('hides editing from accounts without terminal access', async () => {
    fakeServer({
      'GET /api/backups': () => ({ status: 200, body: { restic: 'restic 0.18.1', plans: [nightly] } }),
      'GET /api/backups/nightly/snapshots': () => ({ status: 200, body: [] }),
    });
    renderWithQuery(<Backups {...props} openWindow={vi.fn()} />, { backups: 'write' });
    fireEvent.click(await screen.findByText('nightly'));
    expect(screen.queryByRole('button', { name: /Add a plan/ })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Back up now' })).toBeDefined();
  });
});
